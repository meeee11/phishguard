import { lazy, Suspense, useCallback, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { FileCode2, Hammer, History, Info, Layers, ShieldAlert, Wrench, X } from 'lucide-react';
import { checkMingw } from '@/api/exetools';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, PageContainer, PageHeader, PageTabs, Skeleton, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { useUnsavedChangesGuard } from '@/lib/useUnsavedChangesGuard';

import { CodeTemplatesTab } from './CodeTemplatesTab';

const BuildHistoryTab = lazy(() => import('./BuildHistoryTab').then(m => ({ default: m.BuildHistoryTab })));
const PeToolsTab = lazy(() => import('./PeToolsTab').then(m => ({ default: m.PeToolsTab })));
const PostProcessProfilesTab = lazy(() => import('./PostProcessProfilesTab').then(m => ({ default: m.PostProcessProfilesTab })));

type ExeToolsTab = 'templates' | 'postprocess' | 'petools' | 'history';
const TAB_VALUES: readonly string[] = ['templates', 'postprocess', 'petools', 'history'];
const NOTICE_KEY = 'fishtool:v3:exetools:noticeDismissed';

export function ExeToolsPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const { confirm } = useConfirm();
  const [searchParams, setSearchParams] = useSearchParams();
  const tabParam = searchParams.get('tab');
  const tab: ExeToolsTab = tabParam && TAB_VALUES.includes(tabParam) ? (tabParam as ExeToolsTab) : 'templates';

  const [editorDirty, setEditorDirty] = useState(false);
  const [editorState, setEditorState] = useState({ dirty: false, canBuild: false, busy: false });
  const [noticeDismissed, setNoticeDismissed] = useState(() => {
    try { return window.localStorage.getItem(NOTICE_KEY) === '1'; } catch { return false; }
  });
  const actionsRef = useRef<{ save: () => Promise<string | null>; build: () => Promise<void> }>({
    save: () => Promise.resolve(null), build: () => Promise.resolve(),
  });
  const confirmOpenRef = useRef(false);

  const mingwQuery = useQuery({ queryKey: queryKeys.exetools.mingw, queryFn: checkMingw, staleTime: 60_000, retry: 0 });
  const mingwOk = mingwQuery.data?.ok ?? false;
  const dirty = editorState.dirty || editorDirty;

  const setTab = (next: ExeToolsTab) => {
    if (next === tab) return;
    const commit = () => {
      setEditorDirty(false);
      setEditorState({ dirty: false, canBuild: false, busy: false });
      const sp = new URLSearchParams(searchParams);
      if (next === 'templates') sp.delete('tab');
      else { sp.set('tab', next); sp.delete('template'); }
      setSearchParams(sp, { replace: true });
    };
    if (!dirty) { commit(); return; }
    if (confirmOpenRef.current) return;
    confirmOpenRef.current = true;
    void confirm({
      title: t('exetools.tabSwitchTitle'), description: t('exetools.tabSwitchMessage'),
      confirmLabel: t('exetools.tabSwitchConfirm'), danger: true,
    }).then(ok => { if (ok) commit(); }).finally(() => { confirmOpenRef.current = false; });
  };

  useUnsavedChangesGuard({ dirty, title: t('exetools.tabSwitchTitle'), description: t('exetools.tabSwitchMessage'), confirmLabel: t('exetools.tabSwitchConfirm') });

  const registerActions = useCallback((actions: { save: () => Promise<string | null>; build: () => Promise<void> }) => { actionsRef.current = actions; }, []);
  const handleStateChange = useCallback((state: { dirty: boolean; canBuild: boolean; busy: boolean }) => { setEditorState(state); }, []);

  return (
    <PageContainer>
      <PageHeader
        title={t('exetools.title')}
        description={dirty ? t('exetools.subtitleDirty') : t('exetools.subtitle')}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {mingwQuery.isLoading ? (
              <Badge size="sm" tone="neutral">{t('exetools.mingwChecking')}</Badge>
            ) : (
              <button type="button" onClick={() => void navigate('/settings?tab=toolchain')} title={mingwOk ? (mingwQuery.data?.compiler ?? '') : undefined} className="cursor-pointer rounded-md transition-opacity hover:opacity-85 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/40">
                <Badge size="sm" tone={mingwOk ? 'success' : 'danger'} dot>{mingwOk ? t('exetools.mingwReady') : t('exetools.mingwNone')}</Badge>
              </button>
            )}
            {tab === 'templates' && (
              <>
                <Button variant="secondary" size="sm" disabled={!dirty || editorState.busy} onClick={() => void actionsRef.current.save()}>{t('common.save')}</Button>
                <Button variant="primary" size="sm" disabled={!editorState.canBuild || editorState.busy} loading={editorState.busy} title={mingwOk ? undefined : t('exetools.tpl.mingwMissing')} onClick={() => void actionsRef.current.build()}>
                  <Hammer className="h-3.5 w-3.5" />{t('exetools.compileDownload')}
                </Button>
              </>
            )}
          </div>
        }
      />

      {!noticeDismissed && (
        <div role="note" className="mb-3 flex items-center gap-2 rounded-lg border border-warning/30 bg-warning-soft/45 px-3 py-1.5 text-xs text-warning-ink">
          <ShieldAlert className="h-3.5 w-3.5 shrink-0" />
          <p className="min-w-0 flex-1 truncate"><span className="font-semibold">{t('exetools.noticeTitle')}：</span>{t('exetools.noticeBody')}</p>
          <button
            type="button" aria-label={t('common.close')}
            onClick={() => { setNoticeDismissed(true); try { window.localStorage.setItem(NOTICE_KEY, '1'); } catch { /* ignore */ } }}
            className="hit-target rounded p-0.5 text-warning-ink/80 transition-colors hover:bg-warning/15 hover:text-warning-ink"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      <PageTabs
        value={tab} onValueChange={next => setTab(next as ExeToolsTab)} className="mb-3.5"
        items={[
          { value: 'templates', label: t('exetools.tab.templates'), icon: <FileCode2 className="h-3.5 w-3.5" /> },
          { value: 'postprocess', label: t('exetools.tab.profiles'), icon: <Layers className="h-3.5 w-3.5" /> },
          { value: 'petools', label: t('exetools.tab.petools'), icon: <Wrench className="h-3.5 w-3.5" /> },
          { value: 'history', label: t('exetools.tab.audits'), icon: <History className="h-3.5 w-3.5" /> },
        ]}
      />

      <div role="tabpanel">
        <Suspense fallback={<Skeleton className="animate-delayed-reveal h-80 w-full rounded-xl" />}>
          {tab === 'templates' && (
            <CodeTemplatesTab onStateChange={handleStateChange} registerActions={registerActions} onGoProfiles={() => setTab('postprocess')} onGoLlm={() => void navigate('/settings?tab=llm')} mingwOk={mingwOk} />
          )}
          {tab === 'postprocess' && <PostProcessProfilesTab onDirtyChange={setEditorDirty} />}
          {tab === 'petools' && <PeToolsTab />}
          {tab === 'history' && <BuildHistoryTab />}
        </Suspense>
      </div>

      <footer className="mt-6 flex items-start gap-2.5 rounded-lg border border-border/70 bg-surface-muted/35 px-3.5 py-2.5 text-[11px] leading-relaxed text-ink-muted">
        <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-ink-placeholder" />
        <div className="space-y-0.5">
          <p>{t('exetools.footerVars1')} <code className="rounded bg-surface px-1 py-0.5 font-mono text-ink-secondary ring-1 ring-border">{`{{${t('exetools.footerVarName')}}}`}</code> {t('exetools.footerVars2')}</p>
          <p>{t('exetools.footerLocal')}</p>
        </div>
      </footer>
    </PageContainer>
  );
}
