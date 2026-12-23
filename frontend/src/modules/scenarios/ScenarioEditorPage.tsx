import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Background, Controls, MarkerType, MiniMap, ReactFlow, useEdgesState, useNodesState, type Connection } from '@xyflow/react';
import '@xyflow/react/dist/style.css';
import './scenario-flow.css';
import { CheckCircle2, Download, Eye, Layers, LayoutGrid, MoreHorizontal, Play, Plus, Rocket, Settings2, Workflow } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { exportScenario, getScenario, previewScenario, publishScenario, updateScenarioLayout, validateScenario, type ScenarioValidationResult, type ScenarioWithPages } from '@/api/content';
import type { ScenarioPage, ScenarioTransition } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { ActionMenu, Alert, Badge, Button, EmptyState, PageContainer, PageHeader, QueryBoundary } from '@/design-system';
import { useT } from '@/i18n';
import { useAppearance } from '@/lib/appearance';
import { downloadJsonFile } from '@/lib/jsonFile';
import { useEditorHistory } from '@/lib/useEditorHistory';
import { PageFlowNodeCard, type ScenarioFlowNode } from './PageFlowNodeCard';
import { ScenarioFlowEdge, type ScenarioFlowEdgeType } from './ScenarioFlowEdge';
import { useScenarioRunningLock, useUndoRedoShortcuts } from './scenarioEditorHooks';
import {
  STATUS_KEY, VALIDATION_ISSUE_KEY, clearSavedPositions, computeScenarioGraph, labelOf,
  newTransitionDraft, positionsEqual, readSavedPositions, statusTone, transitionToDraft, writeSavedPositions,
  type PositionMap, type TransitionDraft,
} from './scenarioFlowUtils';
import { BoundRunningAlert, UndoRedoButtons } from './scenarioUi';

const AddPageModal = lazy(() => import('./ScenarioEditorModals').then(m => ({ default: m.AddPageModal })));
const ScenarioPreviewModal = lazy(() => import('./ScenarioEditorModals').then(m => ({ default: m.ScenarioPreviewModal })));
const TransitionEditorModal = lazy(() => import('./ScenarioEditorModals').then(m => ({ default: m.TransitionEditorModal })));
const ScenarioPagesSheet = lazy(() => import('./ScenarioPagesSheet').then(m => ({ default: m.ScenarioPagesSheet })));
const ScenarioSandboxModal = lazy(() => import('./ScenarioSandboxModal').then(m => ({ default: m.ScenarioSandboxModal })));
const ScenarioSettingsSheet = lazy(() => import('./ScenarioSettingsSheet').then(m => ({ default: m.ScenarioSettingsSheet })));

const NODE_TYPES = { pageNode: PageFlowNodeCard };
const EDGE_TYPES = { scenarioEdge: ScenarioFlowEdge };
const INITIAL_MODALS = { settings: false, pagesSheet: false, addPage: false, preview: false, sandbox: false, previewEntryPath: '/', previewPageId: '' };

export function ScenarioEditorPage() {
  const { id = '' } = useParams();
  const { t } = useT();
  const { resolvedTheme } = useAppearance();
  const navigate = useNavigate();
  const qc = useQueryClient();

  const scenarioQuery = useQuery({ queryKey: queryKeys.scenarios.detail(id), queryFn: () => getScenario(id), enabled: Boolean(id), gcTime: 60_000 });
  const scenario = scenarioQuery.data?.scenario;
  const pages = useMemo(() => scenarioQuery.data?.pages ?? [], [scenarioQuery.data?.pages]);
  const { boundRunningSites, extraRunningSiteNames, hasBoundRunningSites, isSnapshotMode, editableWhileRunning, lockedByRunningSite } =
    useScenarioRunningLock(id, scenarioQuery.data);

  const [nodes, setNodes, onNodesChange] = useNodesState<ScenarioFlowNode>([]);
  const [edges, setEdges, onEdgesChange] = useEdgesState<ScenarioFlowEdgeType>([]);
  const nodesRef = useRef(nodes);
  const scenarioRef = useRef(scenario);
  useEffect(() => {
    nodesRef.current = nodes;
    scenarioRef.current = scenario;
  }, [nodes, scenario]);
  const lastLayoutSigRef = useRef('');
  const layoutSaveTimerRef = useRef<number>(0);
  const pendingLayoutSaveRef = useRef<{ id: string; snapshot: PositionMap } | null>(null);
  const [modals, setModals] = useState(INITIAL_MODALS);
  const [validationResult, setValidationResult] = useState<ScenarioValidationResult | null>(null);
  const [transitionDraft, setTransitionDraft] = useState<TransitionDraft | null>(null);

  const flushPendingLayoutSave = useCallback(() => {
    if (layoutSaveTimerRef.current) {
      window.clearTimeout(layoutSaveTimerRef.current);
      layoutSaveTimerRef.current = 0;
    }
    const pending = pendingLayoutSaveRef.current;
    pendingLayoutSaveRef.current = null;
    if (pending && typeof updateScenarioLayout === 'function') {
      void updateScenarioLayout(pending.id, pending.snapshot).catch(() => {});
    }
  }, []);

  useEffect(() => {
    setValidationResult(null);
    setTransitionDraft(null);
    setModals(INITIAL_MODALS);
    return flushPendingLayoutSave;
  }, [id, flushPendingLayoutSave]);

  const persistLayout = useCallback((snapshot: PositionMap) => {
    writeSavedPositions(id, snapshot);
    if (id) {
      qc.setQueryData<ScenarioWithPages>(queryKeys.scenarios.detail(id), prev =>
        prev ? { ...prev, scenario: { ...prev.scenario, config: { ...(prev.scenario.config ?? {}), canvas_layout: snapshot } } } : prev,
      );
    }
    if (id && !lockedByRunningSite && typeof updateScenarioLayout === 'function') {
      pendingLayoutSaveRef.current = { id, snapshot };
      window.clearTimeout(layoutSaveTimerRef.current);
      layoutSaveTimerRef.current = window.setTimeout(flushPendingLayoutSave, 300);
    }
  }, [id, lockedByRunningSite, qc, flushPendingLayoutSave]);

  const capturePositions = useCallback((): PositionMap => {
    const map: PositionMap = {};
    for (const n of nodesRef.current) map[n.id] = { x: Math.round(n.position.x), y: Math.round(n.position.y) };
    return map;
  }, []);

  const applyPositions = useCallback((snapshot: PositionMap) => {
    persistLayout(snapshot);
    setNodes(prev => prev.map(n => (snapshot[n.id] ? { ...n, position: { ...snapshot[n.id]! } } : n)));
  }, [persistLayout, setNodes]);

  const { commitNow: commitLayoutNow, resetHistory: resetLayoutHistory, undo: undoLayout, redo: redoLayout, canUndo: canUndoLayout, canRedo: canRedoLayout } =
    useEditorHistory<PositionMap>({ capture: capturePositions, apply: applyPositions, equals: positionsEqual, debounceMs: 250, limit: 40 });
  useUndoRedoShortcuts({ canUndo: canUndoLayout, canRedo: canRedoLayout, undo: undoLayout, redo: redoLayout });

  const { pagesById, pagesByPath } = useMemo(() => {
    const byId = new Map<string, ScenarioPage>(); const byPath = new Map<string, ScenarioPage>();
    for (const p of pages) { byId.set(p.id, p); byPath.set(p.path, p); }
    return { pagesById: byId, pagesByPath: byPath };
  }, [pages]);

  const openNewTransition = useCallback((fromPageId: string, defaultTargetPath = '') => {
    if (lockedByRunningSite) { toast.warning(t('scenarios.editor.boundRunningTitle')); return; }
    const targetPath = defaultTargetPath || pages.find(p => p.id !== fromPageId)?.path || '';
    setTransitionDraft(newTransitionDraft(fromPageId, targetPath, (targetPath ? pagesByPath.get(targetPath)?.id : '') ?? ''));
  }, [pages, pagesByPath, lockedByRunningSite, t]);

  const openEditTransition = useCallback((tr: ScenarioTransition) => {
    if (lockedByRunningSite) { toast.warning(t('scenarios.editor.boundRunningTitle')); return; }
    setTransitionDraft(transitionToDraft(tr));
  }, [lockedByRunningSite, t]);

  const openNewTransitionRef = useRef(openNewTransition);
  const openEditTransitionRef = useRef(openEditTransition);
  useEffect(() => {
    openNewTransitionRef.current = openNewTransition;
    openEditTransitionRef.current = openEditTransition;
  }, [openNewTransition, openEditTransition]);

  const handleEditCode = useCallback((pid: string) => { void navigate(`/scenarios/${id}/pages/${pid}`); }, [id, navigate]);
  const handleAddTransitionNode = useCallback((pid: string) => { openNewTransitionRef.current(pid); }, []);
  const handleEditEdgeTransition = useCallback((tr: ScenarioTransition) => { openEditTransitionRef.current(tr); }, []);

  // Key graph rebuilds strictly on structural scenario/page data (NOT canvas_layout
  // mutations from drag/undo/redo) so node drags never trigger full graph reconstruction.
  const scenarioId = scenario?.id ?? '';
  const entryPageId = scenario?.entry_page_id ?? '';

  const rebuildGraph = useCallback((forceAutoLayout = false) => {
    const sc = scenarioRef.current;
    if (!sc || !scenarioId) return;
    if (forceAutoLayout) clearSavedPositions(id);
    const savedPos: PositionMap = forceAutoLayout ? {} : { ...(sc.config?.canvas_layout ?? {}), ...readSavedPositions(id) };
    const { sortedPages, positions, edges: edgeSpecs } = computeScenarioGraph(sc, pages, savedPos, t);

    const flowNodes: ScenarioFlowNode[] = sortedPages.map(p => ({
      id: p.id, type: 'pageNode', position: positions[p.id] ?? { x: 60, y: 60 },
      data: { page: p, isEntry: p.id === entryPageId, onEditCode: handleEditCode, onAddTransition: handleAddTransitionNode },
    }));
    setNodes(flowNodes);
    setEdges(edgeSpecs.map(spec => ({
      id: spec.id, type: 'scenarioEdge', source: spec.source, target: spec.target,
      animated: spec.transition.trigger_type === 'auto_timer', markerEnd: { type: MarkerType.ArrowClosed },
      data: { transition: spec.transition, labelText: spec.labelText, parallelIndex: spec.parallelIndex, parallelCount: spec.parallelCount, isSelfLoop: spec.isSelfLoop, hasCondition: spec.hasCondition, onEdit: handleEditEdgeTransition },
    })));

    const nextPositions: PositionMap = {};
    for (const n of flowNodes) nextPositions[n.id] = { x: Math.round(n.position.x), y: Math.round(n.position.y) };
    const sig = `${id}:${pages.map(p => p.id).sort().join(',')}`;
    if (forceAutoLayout) { persistLayout(nextPositions); commitLayoutNow(nextPositions); lastLayoutSigRef.current = sig; }
    else if (lastLayoutSigRef.current !== sig) { lastLayoutSigRef.current = sig; resetLayoutHistory(nextPositions); }
  }, [scenarioId, entryPageId, pages, id, handleEditCode, handleAddTransitionNode, handleEditEdgeTransition, t, setNodes, setEdges, persistLayout, commitLayoutNow, resetLayoutHistory]);

  useEffect(() => { rebuildGraph(false); }, [rebuildGraph]);

  const handleConnect = useCallback((conn: Connection) => {
    if (conn.source && conn.target) openNewTransition(conn.source, pages.find(p => p.id === conn.target)?.path ?? '');
  }, [pages, openNewTransition]);

  const validateMutation = useMutation({
    mutationFn: () => validateScenario(id),
    onSuccess: res => {
      setValidationResult(res);
      if (res.valid) toast.success(t('scenarios.editor.validPassToast'));
      else toast.warning(t('scenarios.editor.validWarnToast', { count: res.issues.length }));
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const publishMutation = useMutation({
    mutationFn: () => publishScenario(id),
    onSuccess: res => { toast.success(t('scenarios.publish.toastOk', { version: res.published_version })); void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }); },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const openPreview = (entryPageId: string) =>
    void previewScenario(id)
      .then(res => {
        const norm = (p: string) => (p.startsWith('/') ? p : `/${p}`);
        const entry = pages.find(p => norm(p.path) === norm(res.entry_path)) ?? pages.find(p => p.id === entryPageId) ?? pages[0];
        setModals(s => ({ ...s, preview: true, previewEntryPath: res.entry_path || '/', previewPageId: entry?.id ?? '' }));
      })
      .catch(err => toast.error(getErrorMessage(err)));

  const renderPublishBtn = (size: 'xs' | 'sm', variant: 'primary' | 'secondary') => (
    <Button size={size} variant={variant} loading={publishMutation.isPending} onClick={() => publishMutation.mutate()}>
      <Rocket className={size === 'xs' ? 'h-3 w-3' : 'h-3.5 w-3.5'} />{t('scenarios.publish.action')}
    </Button>
  );

  return (
    <PageContainer variant="full">
      <QueryBoundary isLoading={scenarioQuery.isLoading} error={scenarioQuery.error} data={scenarioQuery.data} onRetry={() => void scenarioQuery.refetch()}>
        {({ scenario: sc }) => (
          <>
            <PageHeader
              layout="stacked"
              backTo="/scenarios"
              backLabel={t('scenarios.title')}
              title={sc.name}
              description={sc.description || t('scenarios.editor.canvasDesc')}
              badge={
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge tone={statusTone(sc.status)} dot>{labelOf(t, STATUS_KEY, sc.status)}</Badge>
                  {(sc.config?.published_version ?? 0) > 0 && (
                    <>
                      <Badge tone="info">{t('scenarios.publish.publishedBadge', { version: sc.config?.published_version ?? 1 })}</Badge>
                      {sc.config?.draft_dirty && <Badge tone="warning">{t('scenarios.publish.dirtyBadge')}</Badge>}
                    </>
                  )}
                </div>
              }
              actions={
                <>
                  {pages.length > 0 && <UndoRedoButtons canUndo={canUndoLayout} canRedo={canRedoLayout} onUndo={undoLayout} onRedo={redoLayout} />}
                  <Button size="sm" variant="secondary" disabled={!pages.length} onClick={() => setModals(s => ({ ...s, sandbox: true }))}><Play className="h-3.5 w-3.5" />{t('scenarios.sandbox.action')}</Button>
                  <Button size="sm" variant="secondary" disabled={!pages.length} onClick={() => openPreview(sc.entry_page_id)}><Eye className="h-3.5 w-3.5" />{t('scenarios.editor.previewBtn')}</Button>
                  <Button size="sm" variant="secondary" loading={validateMutation.isPending} onClick={() => validateMutation.mutate()}><CheckCircle2 className="h-3.5 w-3.5" />{t('scenarios.editor.validateFlow')}</Button>
                  {pages.length > 0 && renderPublishBtn('sm', isSnapshotMode && sc.config?.draft_dirty ? 'primary' : 'secondary')}
                  <Button size="sm" variant="secondary" onClick={() => setModals(s => ({ ...s, pagesSheet: true }))}><Layers className="h-3.5 w-3.5" />{t('scenarios.editor.pagesCountBtn', { count: pages.length })}</Button>
                  <Button size="sm" variant={isSnapshotMode && sc.config?.draft_dirty ? 'secondary' : 'primary'} disabled={lockedByRunningSite} onClick={() => setModals(s => ({ ...s, addPage: true }))}><Plus className="h-3.5 w-3.5" />{t('scenarios.addPage')}</Button>
                  <ActionMenu
                    trigger={<Button size="icon" variant="secondary" title={t('common.more')} aria-label={t('common.more')}><MoreHorizontal className="h-4 w-4" /></Button>}
                    items={[
                      ...(pages.length ? [{ label: t('scenarios.autoLayout'), icon: <LayoutGrid className="h-3.5 w-3.5" />, onSelect: () => rebuildGraph(true) }] : []),
                      { label: t('scenarios.settings'), icon: <Settings2 className="h-3.5 w-3.5" />, onSelect: () => setModals(s => ({ ...s, settings: true })) },
                      {
                        label: t('common.export'), icon: <Download className="h-3.5 w-3.5" />,
                        onSelect: () => void exportScenario(id).then(data => { downloadJsonFile(data, `scenario-${sc.name || id}.json`); toast.success(t('scenarios.exportedToast')); }).catch(err => toast.error(getErrorMessage(err))),
                      },
                    ]}
                  />
                </>
              }
            />

            {lockedByRunningSite && <BoundRunningAlert sites={boundRunningSites} extraNames={extraRunningSiteNames} action={pages.length ? renderPublishBtn('xs', 'secondary') : undefined} />}

            {hasBoundRunningSites && editableWhileRunning && isSnapshotMode && (
              <Alert tone="info" className="mb-4" title={t('scenarios.publish.snapshotBannerTitle', { version: sc.config?.published_version ?? 1 })} action={sc.config?.draft_dirty ? renderPublishBtn('xs', 'primary') : undefined}>
                {t('scenarios.publish.snapshotBannerDesc')}
              </Alert>
            )}

            {validationResult && (
              <Alert
                tone={validationResult.valid ? 'success' : 'warning'}
                className="mb-4"
                title={validationResult.valid ? t('scenarios.editor.validPassBanner', { pages: validationResult.page_count, trans: validationResult.trans_count }) : t('scenarios.editor.validFailBanner', { count: validationResult.issues.length })}
                action={<Button size="xs" variant="ghost" onClick={() => setValidationResult(null)}>{t('common.close')}</Button>}
              >
                {validationResult.issues.length > 0 && (
                  <ul className="mt-1 list-disc space-y-0.5 pl-4 text-xs">
                    {validationResult.issues.map((iss, idx) => {
                      const localized = VALIDATION_ISSUE_KEY[iss.code] ? t(VALIDATION_ISSUE_KEY[iss.code]!, iss.params) : iss.message;
                      const matched = (iss.params?.page_id ? pagesById.get(String(iss.params.page_id)) : undefined) ?? (iss.params?.path ? pagesByPath.get(String(iss.params.path)) : undefined);
                      return (
                        <li key={idx}>
                          <span className="font-medium uppercase">[{iss.level}]</span>{' '}
                          {matched ? (
                            <button type="button" onClick={() => { setNodes(prev => prev.map(n => ({ ...n, selected: n.id === matched.id }))); void navigate(`/scenarios/${id}/pages/${matched.id}`); }} className="underline decoration-dotted underline-offset-2 hover:text-ink">{localized}</button>
                          ) : localized}
                        </li>
                      );
                    })}
                  </ul>
                )}
              </Alert>
            )}

            <div className="h-[68vh] min-h-[500px] overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
              {pages.length === 0 ? (
                <div className="flex h-full items-center justify-center">
                  <EmptyState icon={<Workflow className="h-5 w-5" />} title={t('scenarios.editor.emptyTitle')} description={t('scenarios.editor.emptyDesc')} action={<Button variant="primary" size="sm" disabled={lockedByRunningSite} onClick={() => setModals(s => ({ ...s, addPage: true }))}><Plus className="h-3.5 w-3.5" />{t('scenarios.editor.addFirstPage')}</Button>} />
                </div>
              ) : (
                <ReactFlow
                  colorMode={resolvedTheme} nodes={nodes} edges={edges} nodeTypes={NODE_TYPES} edgeTypes={EDGE_TYPES}
                  nodesConnectable={!lockedByRunningSite} onNodesChange={onNodesChange} onEdgesChange={onEdgesChange} onConnect={handleConnect}
                  onNodeDragStop={(_e, node) => { const next = capturePositions(); next[node.id] = { x: Math.round(node.position.x), y: Math.round(node.position.y) }; persistLayout(next); commitLayoutNow(next); }}
                  onEdgeClick={(_e, edge) => {
                    if (lockedByRunningSite) { toast.warning(t('scenarios.editor.boundRunningTitle')); return; }
                    const tr = (edge.data as { transition?: ScenarioTransition } | undefined)?.transition;
                    if (tr) openEditTransition(tr);
                  }}
                  fitView fitViewOptions={{ padding: 0.25 }}
                >
                  <Background color="var(--border-strong)" gap={18} size={1} />
                  <Controls />
                  {pages.length >= 4 && <MiniMap pannable zoomable maskColor="var(--overlay)" nodeColor="var(--surface-hover)" />}
                </ReactFlow>
              )}
            </div>

            <Suspense fallback={null}>
              {modals.pagesSheet && <ScenarioPagesSheet open onOpenChange={v => setModals(s => ({ ...s, pagesSheet: v }))} scenarioId={id} entryPageId={sc.entry_page_id} pages={pages} lockedByRunningSite={lockedByRunningSite} onEditTransition={openEditTransition} />}
              {modals.settings && <ScenarioSettingsSheet open onOpenChange={v => setModals(s => ({ ...s, settings: v }))} scenario={sc} pages={pages} lockedByRunningSite={lockedByRunningSite} />}
              {modals.addPage && <AddPageModal open onOpenChange={v => setModals(s => ({ ...s, addPage: v }))} scenarioId={id} hasEntryPage={Boolean(sc.entry_page_id)} pageCount={pages.length} />}
              {transitionDraft !== null && <TransitionEditorModal scenarioId={id} pages={pages} draft={transitionDraft} onDraftChange={setTransitionDraft} onClose={() => setTransitionDraft(null)} />}
              {modals.preview && <ScenarioPreviewModal open onOpenChange={v => setModals(s => ({ ...s, preview: v }))} scenario={sc} pages={pages} entryPath={modals.previewEntryPath} activePageId={modals.previewPageId} onActivePageIdChange={previewPageId => setModals(s => ({ ...s, previewPageId }))} />}
              {modals.sandbox && <ScenarioSandboxModal open onOpenChange={v => setModals(s => ({ ...s, sandbox: v }))} scenarioId={id} scenarioName={sc.name} hasPublishedSnapshot={isSnapshotMode} />}
            </Suspense>
          </>
        )}
      </QueryBoundary>
    </PageContainer>
  );
}
