import { lazy, memo, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  BookOpen, Crosshair, Eye, EyeOff, FileCode2, Maximize2, MoreHorizontal, Play, Rocket, RotateCcw,
  Save, ShieldCheck, SlidersHorizontal, Star, Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { deleteScenarioPage, getScenario, publishScenario, updateScenarioPage } from '@/api/content';
import { SCENARIO_PAGE_TYPES } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  ActionMenu, Alert, Badge, Button, Card, CardContent, CardHeader, CardTitle, CodeEditor, CopyButton, DisclosurePanel, EmptyState,
  Field, Input, Modal, ModalFooter, PageContainer, PageHeader, PageTabs, QueryBoundary, SectionCard, Segmented, Select, Switch, Tooltip,
  useConfirm, type CodeEditorHandle, type TabItem,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { useDraftPersist } from '@/lib/useDraftPersist';
import { useEditorHistory } from '@/lib/useEditorHistory';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useUnsavedChangesGuard } from '@/lib/useUnsavedChangesGuard';
import { PREVIEW_CSP_POLICY } from '@/modules/templates/TemplatePreviewFrame';
import { PageTrackingConfigurator } from './PageTrackingConfigurator';
import { ScenarioPageAiBar } from './ScenarioPageAiBar';
import { useScenarioRunningLock, useUndoRedoShortcuts } from './scenarioEditorHooks';
import {
  PAGE_TYPE_KEY, SUBMIT_POLICY_KEY, buildPageConfigJson, buildPageDraftFromServer,
  composeScenarioPreviewHtml, defaultPageTrackingConfig, emptyPageDraft, isDefaultPageTrackingConfig,
  isValidPageDraft, labelOf, normalizePageDraft, pageDraftEquals, parseJsonObj, selectOpts, strRaw, supportsHtmlPageType,
  type PageDraftSnapshot, type TrackBehaviorKey,
} from './scenarioFlowUtils';
import {
  BoundRunningAlert, PageDelayFields, PageRouteTargetFields, PageSubmitPolicyFields,
  UndoRedoButtons, ViewportSegmented,
} from './scenarioUi';

const ScenarioSandboxModal = lazy(() => import('./ScenarioSandboxModal').then(m => ({ default: m.ScenarioSandboxModal })));

const PAGE_TEMPLATE_VARS = [
  '{{.target.DisplayName}}', '{{.target.Email}}', '{{.target.OrgPath}}', '{{.target.Tags}}',
  '{{.campaign.Name}}', '{{.campaign.OrgName}}', '{{.page.Title}}', '{{.page.Path}}',
  '{{.flow.email}}', '{{.flow.username}}', '{{.flow.page_submit_count}}', '{{.flow.total_submit_count}}', '{{.var.stage}}',
] as const;

const TRACKING_SNIPPETS: ReadonlyArray<{ id: string; labelKey: TranslationKey; zh: string; en: string }> = [
  { id: 'err', labelKey: 'scenarios.tracking.snippetErrorSlot', zh: '<div data-flow-error role="alert" style="display:none"></div>', en: '<div data-flow-error role="alert" style="display:none"></div>' },
  { id: 'act', labelKey: 'scenarios.tracking.snippetFlowAction', zh: '<button type="button" data-flow-action="confirm">确认继续</button>', en: '<button type="button" data-flow-action="confirm">Confirm & Continue</button>' },
  { id: 'ext', labelKey: 'scenarios.tracking.snippetExternal', zh: '<a href="https://example.com" data-track-label="查看详情">查看详情</a>', en: '<a href="https://example.com" data-track-label="View Details">View Details</a>' },
  { id: 'dl', labelKey: 'scenarios.tracking.snippetDownload', zh: '<a href="/assets/notice.pdf" download data-track-label="下载附件">下载附件</a>', en: '<a href="/assets/notice.pdf" download data-track-label="Download Attachment">Download Attachment</a>' },
  { id: 'goal', labelKey: 'scenarios.tracking.snippetGoal', zh: '<a href="https://example.com" data-track-goal="1" data-track-label="立即确认">立即确认</a>', en: '<a href="https://example.com" data-track-goal="1" data-track-label="Confirm Now">Confirm Now</a>' },
];

const GUIDE_VARS: ReadonlyArray<readonly [string, TranslationKey]> = [
  ['{{.target.DisplayName}}', 'scenarios.pageEditor.guide.varTargetName'],
  ['{{.target.Email}}', 'scenarios.pageEditor.guide.varTargetEmail'],
  ['{{.target.OrgPath}}', 'scenarios.pageEditor.guide.varTargetOrg'],
  ['{{.target.Tags}}', 'scenarios.pageEditor.guide.varTargetTags'],
  ['{{.campaign.Name}}', 'scenarios.pageEditor.guide.varCampaignName'],
  ['{{.campaign.OrgName}}', 'scenarios.pageEditor.guide.varCampaignOrg'],
  ['{{.page.Title}}', 'scenarios.pageEditor.guide.varPageTitle'],
  ['{{.page.Path}}', 'scenarios.pageEditor.guide.varPagePath'],
  ['{{.flow.email}}', 'scenarios.pageEditor.guide.varFlowInput'],
  ['{{.flow.page_submit_count}}', 'scenarios.pageEditor.guide.varFlowPageCount'],
  ['{{.flow.total_submit_count}}', 'scenarios.pageEditor.guide.varFlowTotalCount'],
  ['{{.var.stage}}', 'scenarios.pageEditor.guide.varCustomVar'],
];

const GUIDE_ATTRS: ReadonlyArray<readonly [string, string, TranslationKey]> = [
  ['data-flow-error', '<div data-flow-error role="alert" style="display:none"></div>', 'scenarios.pageEditor.guide.attrError'],
  ['data-flow-countdown', '<span data-flow-countdown>5</span>', 'scenarios.pageEditor.guide.attrCountdown'],
  ['data-flow-action="..."', '<button type="button" data-flow-action="confirm">确认继续</button>', 'scenarios.pageEditor.guide.attrAction'],
  ['data-flow-navigate="/..."', '<button type="button" data-flow-navigate="/next">下一步</button>', 'scenarios.pageEditor.guide.attrNavigate'],
  ['data-flow-form="..."', 'data-flow-form="verify"', 'scenarios.pageEditor.guide.attrForm'],
  ['data-track-label / data-track-goal / data-no-track', 'data-track-goal="1" data-track-label="关键动作"', 'scenarios.pageEditor.guide.attrTrack'],
];

const CHIP_CLS = 'inline-flex items-center gap-1.5 rounded-full border border-border bg-surface-muted/45 px-2.5 py-0.5 font-medium text-ink-secondary transition-colors hover:border-brand-border hover:bg-brand-soft/45 hover:text-brand-ink';
type PageErrKey = 'title' | 'path' | 'page_type' | 'html_content' | 'config_json' | 'track_behaviors';

const ScenarioPreviewIframe = memo(function ScenarioPreviewIframe({
  srcDoc, viewport, fullscreen,
}: {
  srcDoc: string; viewport: 'desktop' | 'tablet' | 'mobile'; fullscreen: boolean;
}) {
  return (
    <iframe
      title={fullscreen ? 'Scenario Page Fullscreen Preview' : 'Scenario Page Preview'}
      sandbox=""
      referrerPolicy="no-referrer"
      srcDoc={srcDoc ? PREVIEW_CSP_POLICY + srcDoc : ''}
      className={cn(
        'w-full rounded-lg border border-border-strong bg-white',
        fullscreen ? 'h-[calc(94vh-220px)] min-h-[480px] shadow-sm' : 'h-[clamp(440px,calc(100vh-330px),700px)] shadow-xs',
        viewport === 'mobile' ? 'max-w-[390px]' : viewport === 'tablet' ? 'max-w-[768px]' : '',
      )}
    />
  );
});

export function ScenarioPageEditorPage() {
  const { t, locale } = useT();
  const { id = '', pid = '' } = useParams();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const editorRef = useRef<CodeEditorHandle>(null);
  const pageErrs = useFieldErrors<PageErrKey>();

  const scenarioQuery = useQuery({ queryKey: queryKeys.scenarios.detail(id), queryFn: () => getScenario(id), enabled: Boolean(id) });
  const { sitesLoading, boundRunningSites, extraRunningSiteNames, isSnapshotMode, lockedByRunningSite } = useScenarioRunningLock(id, scenarioQuery.data);
  const page = scenarioQuery.data?.pages.find(p => p.id === pid);

  const [draft, setDraft] = useState<PageDraftSnapshot>(() => emptyPageDraft());
  const [stagedAiHtml, setStagedAiHtml] = useState<string | null>(null);
  const [showPreview, setShowPreview] = useState(true);
  const [previewViewport, setPreviewViewport] = useState<'desktop' | 'tablet' | 'mobile'>('desktop');
  const [fullscreenPreviewOpen, setFullscreenPreviewOpen] = useState(false);
  const [sandboxOpen, setSandboxOpen] = useState(false);
  const [guideOpen, setGuideOpen] = useState(false);
  const [activeTab, setActiveTab] = useState<'content' | 'policy'>('content');
  const [snippetKind, setSnippetKind] = useState<'vars' | 'snippets'>('vars');
  const [trackingOpenOverride, setTrackingOpenOverride] = useState<boolean | null>(null);
  const [dirty, setDirty] = useState(false);
  const [hydratedPageId, setHydratedPageId] = useState<string | null>(null);
  const hydratedPageIdRef = useRef<string | null>(null);
  const serverBaselineRef = useRef<PageDraftSnapshot | null>(null);
  const trackingConfig = draft.trackingConfig ?? defaultPageTrackingConfig();

  const { commit: commitHistory, commitNow: commitHistoryNow, resetHistory, undo, redo, canUndo, canRedo } =
    useEditorHistory<PageDraftSnapshot>({
      capture: () => draft,
      apply: snap => {
        const norm = normalizePageDraft(snap);
        setDraft(norm);
        const base = serverBaselineRef.current;
        setDirty(base ? !pageDraftEquals(norm, base) : true);
      },
      equals: pageDraftEquals, debounceMs: 600, limit: 50,
    });

  const handleDraftRestore = useCallback((restored: PageDraftSnapshot) => {
    const norm = normalizePageDraft(restored);
    setDraft(norm); setDirty(true); commitHistoryNow(norm);
  }, [commitHistoryNow]);

  const { restored: draftRestored, clear: clearDraft } = useDraftPersist<PageDraftSnapshot>(
    page ? `pg:draft:scenario-page:${page.id}` : '', draft, handleDraftRestore,
    { enabled: Boolean(page) && hydratedPageId === page?.id && !lockedByRunningSite && !sitesLoading, validate: isValidPageDraft },
  );

  useUnsavedChangesGuard({
    dirty, title: t('common.unsavedTitle'), description: t('common.unsavedDesc'), confirmLabel: t('common.discard'),
    onProceed: () => clearDraft(serverBaselineRef.current ?? undefined),
  });

  useEffect(() => {
    if (!page) return;
    const switched = hydratedPageIdRef.current !== page.id;
    if (!switched && dirty) return;
    const serverSnap = buildPageDraftFromServer(page);
    if (!switched && serverBaselineRef.current && pageDraftEquals(serverSnap, serverBaselineRef.current)) return;
    hydratedPageIdRef.current = page.id;
    pageErrs.clearAll(); serverBaselineRef.current = serverSnap;
    setStagedAiHtml(null);
    setTrackingOpenOverride(null);
    setDraft(serverSnap); resetHistory(serverSnap); setDirty(false); setHydratedPageId(page.id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [page]);

  const patchDraft = useCallback((p: Partial<PageDraftSnapshot>, clearErr?: PageErrKey) => {
    setDraft(prev => ({ ...prev, ...p }));
    setDirty(true); commitHistory();
    if (clearErr) pageErrs.clearField(clearErr);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [commitHistory]);

  const handleApplyAiHtml = useCallback((nextHtml: string) => patchDraft({ htmlContent: nextHtml }, 'html_content'), [patchDraft]);
  const handleHtmlCodeChange = useCallback((v: string) => { if (!lockedByRunningSite && stagedAiHtml === null) patchDraft({ htmlContent: v }, 'html_content'); }, [lockedByRunningSite, stagedAiHtml, patchDraft]);

  const insertSnippet = (code: string, newline = false) => {
    if (lockedByRunningSite || stagedAiHtml !== null) return;
    if (editorRef.current) editorRef.current.insertAtCursor(code);
    else setDraft(prev => ({ ...prev, htmlContent: `${prev.htmlContent}${newline ? '\n' : ''}${code}` }));
    setDirty(true); commitHistory();
  };

  const draftRef = useRef(draft);
  useEffect(() => { draftRef.current = draft; }, [draft]);

  const supportsHtml = supportsHtmlPageType(draft.pageType);
  const saveMutation = useMutation({
    mutationFn: async (snap: PageDraftSnapshot) => {
      await updateScenarioPage(id, pid, {
        title: snap.title.trim(), path: snap.path.trim(), page_type: snap.pageType,
        require_token: snap.requireToken ? 1 : 0, html_content: snap.htmlContent,
        config_json: buildPageConfigJson(snap, { existingConfigJson: page?.config_json }),
        track_behaviors: snap.customBehaviors ? JSON.stringify(snap.selectedBehaviors) : '',
      });
      return snap;
    },
    onSuccess: snap => {
      const saved: PageDraftSnapshot = { ...snap, title: snap.title.trim(), path: snap.path.trim() };
      serverBaselineRef.current = saved;
      pageErrs.clearAll();
      toast.success(t('common.saved'));
      if (pageDraftEquals(draftRef.current, snap)) {
        setDraft(saved); clearDraft(saved); resetHistory(saved); setDirty(false);
      }
      void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all });
    },
    onError: err => {
      const m = pageErrs.setFromError(err);
      if (m.track_behaviors && supportsHtml) { setActiveTab('policy'); setTrackingOpenOverride(true); }
      else if (m.config_json) setActiveTab(supportsHtml ? 'policy' : 'content');
      else if (m.html_content) setActiveTab('content');
      toast.error(getErrorMessage(err));
    },
  });

  const deletePageMutation = useMutation({
    mutationFn: () => deleteScenarioPage(id, pid),
    onSuccess: () => {
      clearDraft(); flushSync(() => setDirty(false)); toast.success(t('common.deleted'));
      void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }); void navigate(`/scenarios/${id}`);
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const publishMutation = useMutation({
    mutationFn: () => publishScenario(id),
    onSuccess: res => {
      toast.success(t('scenarios.publish.toastOk', { version: res.published_version }));
      void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all });
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const handleOpenSandbox = async () => {
    if (dirty && !lockedByRunningSite && draft.title.trim() && draft.path.trim() && !saveMutation.isPending) {
      const ok = await confirm({
        title: t('scenarios.pageEditor.sandboxDirtyTitle'),
        description: t('scenarios.pageEditor.sandboxDirtyDesc'),
        confirmLabel: t('scenarios.pageEditor.saveAndOpenSandbox'),
        cancelLabel: t('common.cancel'),
      });
      if (!ok) return;
      try {
        await saveMutation.mutateAsync(draft);
      } catch {
        return;
      }
    }
    setSandboxOpen(true);
  };

  useUndoRedoShortcuts({
    disabled: lockedByRunningSite, canUndo, canRedo, undo, redo, ignoreSelector: '.cm-editor, [contenteditable="true"]',
    onSave: () => { if (!lockedByRunningSite && draft.title.trim() && draft.path.trim() && !saveMutation.isPending) saveMutation.mutate(draft); },
  });

  const effectiveHtml = stagedAiHtml ?? draft.htmlContent;
  const [debouncedPreview, setDebouncedPreview] = useState({ html: effectiveHtml, title: draft.title, path: draft.path });
  useEffect(() => {
    const tm = window.setTimeout(() => setDebouncedPreview({ html: effectiveHtml, title: draft.title, path: draft.path }), 250);
    return () => window.clearTimeout(tm);
  }, [effectiveHtml, draft.title, draft.path]);

  const loadedScenario = scenarioQuery.data?.scenario;
  const pageTransitionHints = useMemo(() => {
    const trs = page?.transitions ?? [];
    const hasInlineFeedback = trs.some(tr => tr.action_type === 'feedback');
    const expectedActions: string[] = [];
    for (const tr of trs) {
      if (tr.trigger_type === 'button_click') {
        const act = strRaw(parseJsonObj(tr.trigger_config).action).trim();
        if (act && !expectedActions.includes(act)) expectedActions.push(act);
      }
    }
    return { hasInlineFeedback, expectedActions };
  }, [page?.transitions]);

  const pageSwitcherOptions = useMemo(
    () => [...(scenarioQuery.data?.pages ?? [])]
      .sort((a, b) => a.sort_order - b.sort_order)
      .map(p => ({ value: p.id, label: `${p.title} (${p.path})` })),
    [scenarioQuery.data?.pages],
  );

  const siblingPages = useMemo(
    () => (scenarioQuery.data?.pages ?? [])
      .filter(p => p.id !== pid)
      .map(p => ({ path: p.path, title: p.title, page_type: p.page_type })),
    [scenarioQuery.data?.pages, pid],
  );

  const previewSrcDoc = useMemo(
    () => (loadedScenario ? composeScenarioPreviewHtml(loadedScenario, { title: debouncedPreview.title, path: debouncedPreview.path, html_content: debouncedPreview.html }, true) : ''),
    [loadedScenario, debouncedPreview],
  );

  const hasCustomTracking = draft.customBehaviors || !isDefaultPageTrackingConfig(trackingConfig);
  const trackingGoalCount = trackingConfig.rules.filter(r => r.track && r.goal).length;
  const trackingPanelOpen = trackingOpenOverride ?? hasCustomTracking;
  const pageTypeOptions = useMemo(() => selectOpts(t, SCENARIO_PAGE_TYPES, PAGE_TYPE_KEY), [t]);
  const scenarioPagePaths = useMemo(() => (scenarioQuery.data?.pages ?? []).map(p => p.path), [scenarioQuery.data?.pages]);
  const editorTabs = useMemo<TabItem[]>(() => [
    { value: 'content', label: t('scenarios.pageEditor.tabContent'), icon: <FileCode2 className="h-3.5 w-3.5" /> },
    {
      value: 'policy',
      label: t('scenarios.pageEditor.tabPolicy'),
      icon: <SlidersHorizontal className="h-3.5 w-3.5" />,
      count: supportsHtml && trackingConfig.rules.length > 0 ? trackingConfig.rules.length : undefined,
    },
  ], [t, supportsHtml, trackingConfig.rules.length]);

  const routeFields = (
    <PageRouteTargetFields twoCol pageType={draft.pageType} configUrl={draft.configUrl} configSandbox={draft.configSandbox} disabled={lockedByRunningSite} error={pageErrs.errors.config_json} onUrlChange={v => patchDraft({ configUrl: v }, 'config_json')} onSandboxChange={v => patchDraft({ configSandbox: v })} />
  );

  return (
    <PageContainer variant="full">
      <QueryBoundary isLoading={scenarioQuery.isLoading} error={scenarioQuery.error} data={scenarioQuery.data} onRetry={() => void scenarioQuery.refetch()}>
        {scenarioData => {
          if (!page) {
            return (
              <>
                <PageHeader backTo={`/scenarios/${id}`} backLabel={scenarioData.scenario.name ?? t('scenarios.pageEditor.backCanvas')} title={t('scenarios.pageEditor.defaultTitle')} />
                <Card><EmptyState icon={<FileCode2 className="h-5 w-5" />} title={t('scenarios.pageEditor.notFound')} /></Card>
              </>
            );
          }

          const sc = scenarioData.scenario;
          const showPublishDirty = (sc.config?.published_version ?? 0) > 0 && Boolean(sc.config?.draft_dirty);

          return (
            <>
              <PageHeader
                backTo={`/scenarios/${id}`}
                backLabel={sc.name ?? t('scenarios.pageEditor.backCanvas')}
                title={draft.title || t('scenarios.pageEditor.defaultTitle')}
                description={t('scenarios.pageEditor.desc')}
                badge={
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge tone="neutral" size="sm" className="font-mono">{draft.path || '/'}</Badge>
                    {dirty && <Badge tone="warning" size="sm" dot>{t('scenarios.pageEditor.unsaved')}</Badge>}
                    {showPublishDirty && (
                      <Badge tone="warning" size="sm">{t('scenarios.publish.dirtyBadge')}</Badge>
                    )}
                  </div>
                }
                actions={
                  <>
                    {pageSwitcherOptions.length > 1 && (
                      <Select
                        size="sm"
                        ariaLabel={t('scenarios.pageEditor.switchPage')}
                        value={pid}
                        onValueChange={nextPid => { if (nextPid && nextPid !== pid) void navigate(`/scenarios/${id}/pages/${nextPid}`); }}
                        options={pageSwitcherOptions}
                        className="w-48"
                      />
                    )}
                    <UndoRedoButtons disabled={lockedByRunningSite} canUndo={canUndo} canRedo={canRedo} onUndo={undo} onRedo={redo} />
                    {dirty && !lockedByRunningSite && (
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={saveMutation.isPending}
                        onClick={() => {
                          const base = serverBaselineRef.current;
                          if (!base) return;
                          setDraft(base); setDirty(false); clearDraft(base); resetHistory(base); pageErrs.clearAll();
                        }}
                      >
                        <RotateCcw className="h-3.5 w-3.5" />{t('common.discard')}
                      </Button>
                    )}
                    <Button size="sm" variant="secondary" onClick={() => void handleOpenSandbox()}>
                      <Play className="h-3.5 w-3.5" />{t('scenarios.sandbox.action')}
                    </Button>
                    {showPublishDirty && (
                      <Button size="sm" variant="secondary" loading={publishMutation.isPending} onClick={() => publishMutation.mutate()}>
                        <Rocket className="h-3.5 w-3.5" />{t('scenarios.publish.action')}
                      </Button>
                    )}
                    <Button size="sm" variant="secondary" onClick={() => setGuideOpen(true)}><BookOpen className="h-3.5 w-3.5" />{t('scenarios.pageEditor.guide.btn')}</Button>
                    <Button size="sm" variant="primary" loading={saveMutation.isPending} disabled={lockedByRunningSite || !draft.title.trim() || !draft.path.trim()} onClick={() => saveMutation.mutate(draft)}><Save className="h-3.5 w-3.5" />{t('common.save')}</Button>
                    <ActionMenu
                      trigger={<Button size="icon" variant="secondary" title={t('common.more')} aria-label={t('common.more')}><MoreHorizontal className="h-4 w-4" /></Button>}
                      items={[{
                        label: t('common.delete'), icon: <Trash2 className="h-3.5 w-3.5" />, tone: 'danger', disabled: lockedByRunningSite || deletePageMutation.isPending,
                        onSelect: () => void confirm({ title: t('common.confirmDeleteTitle'), description: t('scenarios.pageEditor.deleteConfirm', { title: draft.title || draft.path }), confirmLabel: t('common.delete'), danger: true }).then(ok => { if (ok) deletePageMutation.mutate(); }),
                      }]}
                    />
                  </>
                }
              />

              {draftRestored && !lockedByRunningSite && (
                <Alert tone="info" className="mb-4" title={t('scenarios.pageEditor.draftRestoredTitle')} action={
                  <Button size="xs" variant="secondary" onClick={() => { const base = serverBaselineRef.current; if (!base) return; setDraft(base); setDirty(false); clearDraft(base); resetHistory(base); pageErrs.clearAll(); }}>
                    <RotateCcw className="h-3 w-3" />{t('scenarios.pageEditor.discardDraft')}
                  </Button>
                }>{t('scenarios.pageEditor.draftRestoredDesc')}</Alert>
              )}

              {lockedByRunningSite && <BoundRunningAlert sites={boundRunningSites} extraNames={extraRunningSiteNames} />}

              <Card className="mb-4">
                <CardContent className="space-y-3 py-3.5">
                  <div className="grid gap-3 @3xl/page:grid-cols-12">
                    <Field label={t('scenarios.pageEditor.pageTitle')} required error={pageErrs.errors.title} className="@3xl/page:col-span-5">
                      <Input value={draft.title} disabled={lockedByRunningSite} hasError={Boolean(pageErrs.errors.title)} onChange={e => patchDraft({ title: e.target.value }, 'title')} />
                    </Field>
                    <Field label={t('scenarios.pageEditor.pagePath')} required error={pageErrs.errors.path} className="@3xl/page:col-span-4">
                      <Input value={draft.path} disabled={lockedByRunningSite} hasError={Boolean(pageErrs.errors.path)} onChange={e => patchDraft({ path: e.target.value }, 'path')} className="font-mono" />
                    </Field>
                    <Field label={t('scenarios.pageEditor.pageType')} error={pageErrs.errors.page_type} className="@3xl/page:col-span-3">
                      <Select value={draft.pageType} disabled={lockedByRunningSite} hasError={Boolean(pageErrs.errors.page_type)} onValueChange={v => patchDraft({ pageType: v }, 'page_type')} options={pageTypeOptions} />
                    </Field>
                  </div>
                  <div className="flex flex-wrap items-center gap-2 border-t border-border/70 pt-2.5 text-[11px]">
                    <button type="button" onClick={() => setActiveTab('policy')} className={CHIP_CLS}><ShieldCheck className="h-3 w-3 text-brand" /><span>{t(draft.requireToken ? 'scenarios.pageEditor.tokenProtectedBadge' : 'scenarios.pageEditor.tokenPublicBadge')}</span></button>
                    {draft.pageType === 'form' && <button type="button" onClick={() => setActiveTab('policy')} className={CHIP_CLS}><SlidersHorizontal className="h-3 w-3 text-ink-muted" /><span>{labelOf(t, SUBMIT_POLICY_KEY, draft.submitPolicy)}</span></button>}
                    {supportsHtml && (
                      <button type="button" onClick={() => { setActiveTab('policy'); setTrackingOpenOverride(true); }} className={CHIP_CLS}>
                        {trackingGoalCount > 0 ? <><Star className="h-3 w-3 fill-warning text-warning" /><span>{t('scenarios.tracking.goalsBadge', { count: trackingGoalCount })}</span></>
                          : <><Crosshair className="h-3 w-3 text-info" /><span>{t(hasCustomTracking ? (trackingConfig.mode === 'only_selected' ? 'scenarios.tracking.nodeWhitelistBadge' : 'scenarios.tracking.nodeCustomBadge') : 'scenarios.tracking.inheritSiteBadge')}</span></>}
                      </button>
                    )}
                  </div>
                </CardContent>
              </Card>

              <PageTabs value={activeTab} onValueChange={v => setActiveTab(v as 'content' | 'policy')} items={editorTabs} className="mb-5" />

              {activeTab === 'content' && (
                supportsHtml ? (
                  <>
                    <ScenarioPageAiBar
                      key={page.id}
                      pageId={page.id}
                      htmlContent={draft.htmlContent}
                      stagedHtml={stagedAiHtml}
                      pageType={draft.pageType}
                      pageTitle={draft.title}
                      pagePath={draft.path}
                      submitPolicy={draft.submitPolicy}
                      hasInlineFeedback={pageTransitionHints.hasInlineFeedback}
                      expectedActions={pageTransitionHints.expectedActions}
                      scenarioName={scenarioData.scenario.name}
                      themeCss={scenarioData.scenario.theme_css || ''}
                      siblingPages={siblingPages}
                      disabled={lockedByRunningSite}
                      onApplyHtml={handleApplyAiHtml}
                      onCandidateChange={setStagedAiHtml}
                    />
                    <div className={showPreview ? 'grid gap-5 @4xl/page:grid-cols-2' : ''}>
                    <Card>
                      <CardHeader>
                        <div className="flex items-center gap-2">
                          <CardTitle>{t('scenarios.pageEditor.htmlSource')}</CardTitle>
                          {stagedAiHtml !== null && <Badge size="sm" tone="brand">{t('scenarios.ai.previewBadge')}</Badge>}
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Button size="xs" variant="secondary" onClick={() => setShowPreview(v => !v)}>{showPreview ? <EyeOff className="h-3 w-3" /> : <Eye className="h-3 w-3" />}{t(showPreview ? 'scenarios.pageEditor.hidePreview' : 'scenarios.pageEditor.showPreview')}</Button>
                          <CopyButton text={effectiveHtml} label={t('common.copy')} variant="secondary" size="xs" />
                        </div>
                      </CardHeader>
                      <CardContent className="p-0">
                        <div className="flex flex-wrap items-center gap-1.5 border-b border-border bg-surface-muted/35 px-3 py-2">
                          <Segmented<'vars' | 'snippets'>
                            size="sm"
                            value={snippetKind}
                            onChange={setSnippetKind}
                            options={[
                              { value: 'vars', label: t('scenarios.pageEditor.insertVar') },
                              { value: 'snippets', label: t('scenarios.tracking.insertSnippet').replace(/[:：]\s*$/, '') },
                            ]}
                          />
                          {snippetKind === 'vars'
                            ? PAGE_TEMPLATE_VARS.map(tok => <button key={tok} type="button" disabled={lockedByRunningSite || stagedAiHtml !== null} onClick={() => insertSnippet(tok)} className="rounded-md border border-border bg-surface px-2 py-0.5 font-mono text-[11px] text-ink-secondary transition-colors hover:border-brand hover:text-brand-ink disabled:cursor-not-allowed disabled:opacity-50">{tok}</button>)
                            : TRACKING_SNIPPETS.map(sn => <button key={sn.id} type="button" disabled={lockedByRunningSite || stagedAiHtml !== null} onClick={() => insertSnippet(locale === 'en-US' ? sn.en : sn.zh, true)} className="rounded-md border border-brand/30 bg-brand-soft/40 px-2 py-0.5 text-[11px] font-medium text-brand-ink transition-colors hover:border-brand hover:bg-brand-soft disabled:cursor-not-allowed disabled:opacity-50">+ {t(sn.labelKey)}</button>)}
                        </div>
                        {pageErrs.errors.html_content && <p className="border-b border-danger-border bg-danger-soft px-4 py-2 text-xs text-danger-ink" role="alert">{pageErrs.errors.html_content}</p>}
                        <CodeEditor ref={editorRef} value={effectiveHtml} readOnly={lockedByRunningSite || stagedAiHtml !== null} onChange={handleHtmlCodeChange} language="html" height="clamp(440px, calc(100vh - 330px), 700px)" />
                      </CardContent>
                    </Card>
                    {showPreview && (
                      <Card>
                        <CardHeader>
                          <div className="flex items-center gap-2">
                            <CardTitle>{t('scenarios.pageEditor.livePreview')}</CardTitle>
                            {stagedAiHtml !== null && <Badge size="sm" tone="brand">{t('scenarios.ai.previewBadge')}</Badge>}
                          </div>
                          <div className="flex items-center gap-2">
                            <ViewportSegmented value={previewViewport} onChange={setPreviewViewport} includeTablet />
                            <Tooltip content={t('common.fullscreenPreview')} side="bottom"><Button size="iconSm" variant="ghost" aria-label={t('common.fullscreenPreview')} onClick={() => setFullscreenPreviewOpen(true)}><Maximize2 className="h-3.5 w-3.5" /></Button></Tooltip>
                          </div>
                        </CardHeader>
                        <CardContent className="flex justify-center bg-surface-muted/45 p-3">{!fullscreenPreviewOpen && <ScenarioPreviewIframe srcDoc={previewSrcDoc} viewport={previewViewport} fullscreen={false} />}</CardContent>
                      </Card>
                    )}
                    </div>
                  </>
                ) : (
                  <SectionCard title={t('scenarios.pageEditor.routeConfigCardTitle')} description={t('scenarios.pageEditor.routeConfigCardDesc')} className="max-w-3xl" contentClassName="space-y-4">
                    {routeFields}
                    <p className="text-xs text-ink-muted">{t('scenarios.pageEditor.nonHtmlEmptyHint', { type: labelOf(t, PAGE_TYPE_KEY, draft.pageType) })}</p>
                  </SectionCard>
                )
              )}

              {activeTab === 'policy' && (
                <div className="max-w-5xl space-y-5">
                  <div className="grid gap-5 @4xl/page:grid-cols-2">
                    <SectionCard title={t('scenarios.pageEditor.accessCardTitle')} description={t('scenarios.pageEditor.accessCardDesc')}>
                      <div className="flex items-start justify-between gap-4 rounded-xl border border-border bg-surface-muted/30 p-3.5">
                        <div className="space-y-1">
                          <div className="text-sm font-medium text-ink">{t('scenarios.pageEditor.requireToken')}</div>
                          <p className="text-xs leading-relaxed text-ink-muted">{t('scenarios.pageEditor.requireTokenHint')}</p>
                        </div>
                        <Switch checked={draft.requireToken} disabled={lockedByRunningSite} aria-label={t('scenarios.pageEditor.requireToken')} onCheckedChange={v => patchDraft({ requireToken: v })} />
                      </div>
                    </SectionCard>
                    {draft.pageType === 'form' && (
                      <SectionCard title={t('scenarios.pageEditor.submitPolicyCardTitle')} description={t('scenarios.pageEditor.submitPolicyCardDesc')}>
                        <PageSubmitPolicyFields showMaxSubmitMessage submitPolicy={draft.submitPolicy} maxSubmits={draft.maxSubmits} maxSubmitMessage={draft.maxSubmitMessage} redactPasswords={draft.redactPasswords} onRedactPasswordsChange={v => patchDraft({ redactPasswords: v })} disabled={lockedByRunningSite} error={pageErrs.errors.config_json} onPolicyChange={v => patchDraft({ submitPolicy: v }, 'config_json')} onMaxSubmitsChange={v => patchDraft({ maxSubmits: v })} onMaxSubmitMessageChange={v => patchDraft({ maxSubmitMessage: v })} />
                      </SectionCard>
                    )}
                    {draft.pageType === 'delay' && (
                      <SectionCard title={t('scenarios.pageEditor.routeConfigCardTitle')} description={t('scenarios.pageEditor.routeConfigCardDesc')}>
                        <PageDelayFields seconds={draft.configDelaySeconds} message={draft.configDelayMessage} disabled={lockedByRunningSite} error={pageErrs.errors.config_json} onSecondsChange={v => patchDraft({ configDelaySeconds: v }, 'config_json')} onMessageChange={v => patchDraft({ configDelayMessage: v })} />
                      </SectionCard>
                    )}
                    {(draft.pageType === 'redirect' || draft.pageType === 'external' || draft.pageType === 'proxy') && (
                      <SectionCard title={t('scenarios.pageEditor.routeConfigCardTitle')} description={t('scenarios.pageEditor.routeConfigCardDesc')}>{routeFields}</SectionCard>
                    )}
                  </div>

                  {supportsHtml && (
                    <DisclosurePanel
                      open={trackingPanelOpen}
                      onOpenChange={setTrackingOpenOverride}
                      icon={<Crosshair className="h-4 w-4 text-brand-ink" />}
                      title={t('scenarios.pageEditor.tabTracking')}
                      summary={t(hasCustomTracking ? (trackingConfig.mode === 'only_selected' ? 'scenarios.tracking.nodeWhitelistBadge' : 'scenarios.tracking.nodeCustomBadge') : 'scenarios.tracking.inheritSiteBadge')}
                      badge={
                        <span className="inline-flex flex-wrap items-center gap-1.5">
                          {trackingConfig.rules.length > 0 && <Badge size="sm" tone="brand">{trackingConfig.rules.length}</Badge>}
                          {trackingGoalCount > 0 && <Badge size="sm" tone="warning">{t('scenarios.tracking.goalsBadge', { count: trackingGoalCount })}</Badge>}
                        </span>
                      }
                      bodyClassName="p-0 bg-transparent"
                    >
                      <PageTrackingConfigurator
                        htmlContent={draft.htmlContent} scenarioPagePaths={scenarioPagePaths} disabled={lockedByRunningSite}
                        customBehaviors={draft.customBehaviors} selectedBehaviors={draft.selectedBehaviors} trackingConfig={trackingConfig}
                        onCustomBehaviorsChange={v => patchDraft({ customBehaviors: v })}
                        onToggleBehavior={(key: TrackBehaviorKey, checked: boolean) => patchDraft({ selectedBehaviors: checked ? (draft.selectedBehaviors.includes(key) ? draft.selectedBehaviors : [...draft.selectedBehaviors, key]) : draft.selectedBehaviors.filter(k => k !== key) })}
                        onTrackingConfigChange={next => patchDraft({ trackingConfig: next })}
                      />
                    </DisclosurePanel>
                  )}
                </div>
              )}

              <Modal open={fullscreenPreviewOpen} onOpenChange={setFullscreenPreviewOpen} title={`${t('scenarios.pageEditor.livePreview')} · ${draft.title || draft.path}`} description={draft.path} size="xl" expandable defaultExpanded footer={<ModalFooter closeOnly />}>
                <div className="space-y-3">
                  <div className="flex justify-end"><ViewportSegmented value={previewViewport} onChange={setPreviewViewport} includeTablet /></div>
                  <div className="flex justify-center rounded-xl border border-border bg-surface-muted/45 p-3">{fullscreenPreviewOpen && <ScenarioPreviewIframe srcDoc={previewSrcDoc} viewport={previewViewport} fullscreen />}</div>
                </div>
              </Modal>

              <Modal open={guideOpen} onOpenChange={setGuideOpen} title={t('scenarios.pageEditor.guide.title')} description={t('scenarios.pageEditor.guide.desc')} size="xl" expandable footer={<ModalFooter closeOnly />}>
                <div className="space-y-4 text-xs leading-relaxed text-ink-secondary">
                  <div className="space-y-1.5 rounded-lg border border-border bg-surface-muted/35 p-3">
                    <div className="font-semibold text-ink">{t('scenarios.pageEditor.guide.howTitle')}</div>
                    <p>{t('scenarios.pageEditor.guide.how1')}</p><p>{t('scenarios.pageEditor.guide.how2')}</p>
                    <p>{t('scenarios.pageEditor.guide.how3')}</p><p>{t('scenarios.pageEditor.guide.how4')}</p>
                    <p>{t('scenarios.pageEditor.guide.how5')}</p>
                  </div>
                  <div className="space-y-2">
                    <div className="font-semibold text-ink">{t('scenarios.pageEditor.guide.varsTitle')}</div>
                    <div className="divide-y divide-border rounded-lg border border-border">
                      {GUIDE_VARS.map(([tag, descKey]) => (
                        <div key={tag} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                          <div className="min-w-0">
                            <code className="rounded bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] font-medium text-brand-ink">{tag}</code>
                            <div className="mt-0.5 text-[11px] text-ink-muted">{t(descKey)}</div>
                          </div>
                          <Button size="xs" variant="secondary" disabled={lockedByRunningSite} onClick={() => { insertSnippet(tag); setGuideOpen(false); }}>{t('common.insertCode')}</Button>
                        </div>
                      ))}
                    </div>
                  </div>
                  <div className="space-y-2">
                    <div className="font-semibold text-ink">{t('scenarios.pageEditor.guide.attrsTitle')}</div>
                    <div className="divide-y divide-border rounded-lg border border-border">
                      {GUIDE_ATTRS.map(([label, snippet, descKey]) => (
                        <div key={label} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                          <div className="min-w-0 flex-1">
                            <code className="rounded bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] font-medium text-brand-ink">{label}</code>
                            <div className="mt-0.5 text-[11px] text-ink-muted">{t(descKey)}</div>
                          </div>
                          <Button size="xs" variant="secondary" disabled={lockedByRunningSite} onClick={() => { insertSnippet(snippet, true); setGuideOpen(false); }}>{t('common.insertCode')}</Button>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              </Modal>
              <Suspense fallback={null}>
                {sandboxOpen && (
                  <ScenarioSandboxModal
                    open
                    onOpenChange={setSandboxOpen}
                    scenarioId={id}
                    scenarioName={sc.name}
                    hasPublishedSnapshot={isSnapshotMode}
                  />
                )}
              </Suspense>
            </>
          );
        }}
      </QueryBoundary>
    </PageContainer>
  );
}
