import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { HelpCircle, KeyRound, RefreshCw } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, CopyButton, PageContainer, PageHeader, PageTabs,
  Popover, PopoverContent, PopoverTrigger, Skeleton,
} from '@/design-system';
import { getErrorMessage } from '@/api/client';
import {
  checkMingw, createProfile, createRecipe, getBuilderCatalog, getBuilderDefaults,
  getBuilderSchema, listKeyring, listProfiles, listRecipes, listRuntimeHeaders,
  type BehaviorProfileConfig, type BuildRecipe, type PackagingProfileConfig,
  type ProfileRecord, type ResourceKind, type RuntimeHeader,
  type TransportPreset, type TransportProfileConfig,
} from '@/api/builder';
import { listListeners } from '@/api/beacon';
import { listAttachments } from '@/api/content';
import { queryKeys } from '@/api/queryKeys';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { useUnsavedChangesGuard } from '@/lib/useUnsavedChangesGuard';
import { useT } from '@/i18n';
import { useGlobalAi, useRegisterAiContext, type BuilderAiContextData } from '@/modules/ai/globalAiStore';
import { BuilderOnboardingGuide } from './BuilderOnboardingGuide';
import type { TransportOption } from './BuilderRecipePanel';
import {
  DEFAULT_BEHAVIOR_FALLBACK, DEFAULT_PACKAGING_FALLBACK,
  parseBuilderTab, type BuilderTab,
} from './builderShared';
import { builtinTransportId, useBuilderProfileEditors } from './useBuilderProfileEditors';
import { useBuilderRecipeEditor } from './useBuilderRecipeEditor';
import { normalizeBehaviorConfigClient } from './workspaceShared';

const BuilderBehaviorTab = lazy(() => import('./BuilderBehaviorTab').then(m => ({ default: m.BuilderBehaviorTab })));
const BuilderHeadersTab = lazy(() => import('./BuilderHeadersTab').then(m => ({ default: m.BuilderHeadersTab })));
const BuilderHistoryTab = lazy(() => import('./BuilderHistoryTab').then(m => ({ default: m.BuilderHistoryTab })));
const BuilderKeyringModal = lazy(() => import('./BuilderKeyringModal').then(m => ({ default: m.BuilderKeyringModal })));
const BuilderLiveDeck = lazy(() => import('./BuilderLiveDeck').then(m => ({ default: m.BuilderLiveDeck })));
const BuilderPackagingTab = lazy(() => import('./BuilderPackagingTab').then(m => ({ default: m.BuilderPackagingTab })));
const BuilderPayloadsTab = lazy(() => import('./BuilderPayloadsTab').then(m => ({ default: m.BuilderPayloadsTab })));
const BuilderRecipePanel = lazy(() => import('./BuilderRecipePanel').then(m => ({ default: m.BuilderRecipePanel })));
const BuilderTransportTab = lazy(() => import('./BuilderTransportTab').then(m => ({ default: m.BuilderTransportTab })));
const RevisionDrawer = lazy(() => import('./RevisionDrawer').then(m => ({ default: m.RevisionDrawer })));

export function BuilderPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const endpointSectionRef = useRef<HTMLDivElement | null>(null);

  const [guideOverride, setGuideOverride] = useState<boolean | null>(null);
  const [tab, setTab] = useState<BuilderTab>(() => parseBuilderTab(searchParams.get('tab')));
  const [error, setError] = useState('');
  const [busy, setBusy] = useState('');
  const [keyringOpen, setKeyringOpen] = useState(false);
  const [revDrawer, setRevDrawer] = useState<{ open: boolean; kind: ResourceKind; id: string; name: string }>({
    open: false, kind: 'behavior', id: '', name: '',
  });
  const { openWith: openGlobalAi } = useGlobalAi();
  const [aiKindOverride, setAiKindOverride] = useState<ResourceKind | null>(null);

  const errText = (e: unknown): string => getErrorMessage(e, t('common.opFailed'));
  const onEditorTab = tab === 'build' || tab === 'behavior' || tab === 'packaging' || tab === 'transport';

  const catalogQuery = useQuery({ queryKey: queryKeys.builder.catalog, queryFn: getBuilderCatalog, staleTime: 60_000, enabled: onEditorTab });
  const defaultsQuery = useQuery({ queryKey: queryKeys.builder.defaults, queryFn: getBuilderDefaults, staleTime: 60_000, enabled: onEditorTab });
  const toolchainQuery = useQuery({ queryKey: queryKeys.builder.mingw, queryFn: checkMingw, staleTime: 30_000, retry: 0 });
  const schemaBehavior = useQuery({ queryKey: queryKeys.builder.schema('behavior'), queryFn: () => getBuilderSchema('behavior'), staleTime: 60_000, enabled: tab === 'behavior' });
  const schemaPackaging = useQuery({ queryKey: queryKeys.builder.schema('packaging'), queryFn: () => getBuilderSchema('packaging'), staleTime: 60_000, enabled: tab === 'packaging' });
  const schemaTransport = useQuery({ queryKey: queryKeys.builder.schema('transport'), queryFn: () => getBuilderSchema('transport'), staleTime: 60_000, enabled: tab === 'transport' });
  const schemaRecipe = useQuery({ queryKey: queryKeys.builder.schema('recipe'), queryFn: () => getBuilderSchema('recipe'), staleTime: 60_000, enabled: tab === 'build' });

  const behaviorsQuery = useQuery({
    queryKey: queryKeys.builder.profiles('behavior'),
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listProfiles<BehaviorProfileConfig>('behavior', p, ps, ''), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
  });
  const packagingsQuery = useQuery({
    queryKey: queryKeys.builder.profiles('packaging'),
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listProfiles<PackagingProfileConfig>('packaging', p, ps, ''), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
  });
  const transportsQuery = useQuery({
    queryKey: queryKeys.builder.profiles('transport'),
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listProfiles<TransportProfileConfig>('transport', p, ps, ''), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
    enabled: tab === 'build' || tab === 'transport',
  });
  const recipesQuery = useQuery({
    queryKey: queryKeys.builder.recipes,
    queryFn: () => fetchAllPages((p, ps) => listRecipes(p, ps, ''), { pageSize: 100 }),
  });
  const listenersQuery = useQuery({
    queryKey: queryKeys.beacon.listeners(''),
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listListeners(p, ps, ''), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
    staleTime: 30_000,
    enabled: tab === 'build',
  });
  const keyringQuery = useQuery({ queryKey: queryKeys.builder.keyring, queryFn: listKeyring, staleTime: 15_000, enabled: keyringOpen || tab === 'build' });
  const headersQuery = useQuery({ queryKey: queryKeys.builder.headers, queryFn: listRuntimeHeaders, staleTime: 30_000, enabled: tab === 'behavior' || tab === 'headers' });
  const attachmentsQuery = useQuery({
    queryKey: queryKeys.attachments.picker,
    queryFn: () => fetchAllPages((p, ps) => listAttachments(p, ps, ''), { pageSize: 100 }),
    staleTime: 60_000,
    enabled: tab === 'packaging',
  });

  const catalog = catalogQuery.data;
  const behaviors = useMemo(() => behaviorsQuery.data?.data ?? [], [behaviorsQuery.data]);
  const packagings = useMemo(() => packagingsQuery.data?.data ?? [], [packagingsQuery.data]);
  const transports = useMemo(() => transportsQuery.data?.data ?? [], [transportsQuery.data]);
  const customTransports = useMemo(() => transports.filter(tp => !tp.builtin), [transports]);
  const recipes = useMemo(() => recipesQuery.data ?? [], [recipesQuery.data]);
  const listeners = useMemo(() => listenersQuery.data?.data ?? [], [listenersQuery.data]);
  const attachments = useMemo(() => attachmentsQuery.data ?? [], [attachmentsQuery.data]);
  const builtinHeaders = useMemo<RuntimeHeader[]>(() => headersQuery.data?.builtin ?? [], [headersQuery.data]);
  const customHeaders = useMemo<RuntimeHeader[]>(() => headersQuery.data?.custom ?? [], [headersQuery.data]);
  const builtinTransports: TransportPreset[] = useMemo(() => catalog?.builtin_transports ?? [], [catalog]);

  const allTransports = useMemo<TransportOption[]>(() => {
    const options: TransportOption[] = [];
    const seen = new Set<string>();
    for (const bt of builtinTransports) {
      const id = builtinTransportId(bt.codec);
      if (seen.has(id)) continue;
      seen.add(id);
      options.push({ id, name: t('builder.builtinHttpsLabel', { codec: bt.codec }), revision: 1, builtin: true, codec: bt.codec });
    }
    for (const tp of transports) {
      if (seen.has(tp.id)) continue;
      seen.add(tp.id);
      options.push({
        id: tp.id,
        name: tp.name,
        revision: tp.revision,
        builtin: Boolean(tp.builtin),
        codec: tp.config.codec || 'raw',
      });
    }
    return options;
  }, [builtinTransports, transports, t]);

  const switchTab = (next: BuilderTab) => {
    setTab(next);
    const sp = new URLSearchParams(searchParams);
    if (next === 'build') sp.delete('tab'); else sp.set('tab', next);
    setSearchParams(sp, { replace: true });
  };

  const refreshAll = () => {
    void qc.invalidateQueries({ queryKey: queryKeys.builder.all });
    void qc.invalidateQueries({ queryKey: queryKeys.beacon.listenersAll });
    setError('');
  };
  const invalidateKind = (kind: ResourceKind) => {
    if (kind === 'recipe') void qc.invalidateQueries({ queryKey: queryKeys.builder.recipes });
    else void qc.invalidateQueries({ queryKey: queryKeys.builder.profiles(kind) });
    setError('');
  };
  const invalidateKeyring = () => {
    void qc.invalidateQueries({ queryKey: queryKeys.builder.keyring });
    setError('');
  };

  const recipe = useBuilderRecipeEditor({
    tab,
    initialListenerParam: searchParams.get('listener') ?? '',
    recipes,
    behaviors,
    packagings,
    schemaRecipe: schemaRecipe.data,
    setError,
    setBusy,
    invalidateKind,
  });

  const editors = useBuilderProfileEditors({
    behaviors,
    behaviorsLoaded: behaviorsQuery.isSuccess,
    packagings,
    packagingsLoaded: packagingsQuery.isSuccess,
    transports,
    customTransports,
    allTransports,
    builtinTransports,
    builtinHeaders,
    customHeaders,
    headersLoaded: headersQuery.isSuccess,
    defaultsData: defaultsQuery.data,
    schemaBehavior: schemaBehavior.data,
    schemaPackaging: schemaPackaging.data,
    schemaTransport: schemaTransport.data,
    setError,
    setBusy,
    invalidateKind,
    onBehaviorSaved: id => recipe.setRefs(prev => (!prev.behavior.id ? { ...prev, behavior: { id, revision: 0, pin: 'latest' } } : prev)),
    onPackagingSaved: id => recipe.setRefs(prev => (!prev.packaging.id ? { ...prev, packaging: { id, revision: 0, pin: 'latest' } } : prev)),
  });

  const jumpToHeader = (targetName?: string, builtin?: boolean) => {
    if (targetName) {
      const isB = builtin ?? builtinHeaders.some(h => h.name === targetName);
      editors.headers.select(targetName, isB);
    } else if (editors.headers.isBuiltin && !editors.headers.content && builtinHeaders.length > 0) {
      editors.headers.select(builtinHeaders[0]!.name, true);
    }
    switchTab('headers');
  };

  const jumpToProfile = (kind: 'behavior' | 'packaging' | 'transport', id: string) => {
    if (kind === 'behavior') {
      const rec = behaviors.find(b => b.id === id);
      if (rec) editors.behavior.open(rec);
      else if (!editors.behavior.editId && behaviors.length === 0) editors.behavior.open();
      switchTab('behavior');
    } else if (kind === 'packaging') {
      const rec = packagings.find(p => p.id === id);
      if (rec) editors.packaging.open(rec);
      else if (!editors.packaging.editId && packagings.length === 0) editors.packaging.open();
      switchTab('packaging');
    } else {
      editors.transport.select(id || 'builtin-https-raw@v1');
      switchTab('transport');
    }
  };

  const deepLinkIdRef = useRef<{ tab: BuilderTab; id: string } | null>(null);
  useEffect(() => {
    const paramTab = parseBuilderTab(searchParams.get('tab'));
    setTab(prev => (prev === paramTab ? prev : paramTab));
    const paramId = (searchParams.get('id') ?? '').trim();
    if (paramId) deepLinkIdRef.current = { tab: paramTab, id: paramId };
  }, [searchParams]);

  useEffect(() => {
    const dl = deepLinkIdRef.current;
    if (!dl) return;
    if (dl.tab === 'behavior' && behaviorsQuery.isSuccess) {
      const hit = behaviors.find(b => b.id === dl.id);
      if (hit) editors.behavior.openFromDeepLink(hit);
      deepLinkIdRef.current = null;
    } else if (dl.tab === 'packaging' && packagingsQuery.isSuccess) {
      const hit = packagings.find(p => p.id === dl.id);
      if (hit) editors.packaging.openFromDeepLink(hit);
      deepLinkIdRef.current = null;
    } else if (dl.tab === 'transport' && transportsQuery.isSuccess) {
      if (allTransports.some(tp => tp.id === dl.id)) editors.transport.select(dl.id);
      deepLinkIdRef.current = null;
    } else if (dl.tab === 'headers' && headersQuery.isSuccess) {
      const bHit = builtinHeaders.find(h => h.name === dl.id);
      const cHit = customHeaders.find(h => h.name === dl.id);
      if (bHit) editors.headers.selectFromDeepLink(bHit.name, true);
      else if (cHit) editors.headers.selectFromDeepLink(cHit.name, false);
      deepLinkIdRef.current = null;
    } else if (dl.tab === 'build' && recipesQuery.isSuccess) {
      const hit = recipes.find(r => r.id === dl.id);
      if (hit) recipe.load(hit, true);
      deepLinkIdRef.current = null;
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab, behaviorsQuery.isSuccess, behaviors, headersQuery.isSuccess, builtinHeaders, customHeaders, packagingsQuery.isSuccess, packagings, transportsQuery.isSuccess, allTransports, recipesQuery.isSuccess, recipes, searchParams]);

  const quickStartInit = async () => {
    setBusy('quick-init');
    setError('');
    try {
      let beh = behaviors[0];
      if (!beh) {
        const defaultBeh = normalizeBehaviorConfigClient(defaultsQuery.data?.behavior_profile ?? DEFAULT_BEHAVIOR_FALLBACK);
        beh = await createProfile<BehaviorProfileConfig>('behavior', {
          name: t('builder.guide.starterBehaviorName'),
          description: '',
          config: defaultBeh,
        });
        editors.behavior.open(beh);
      }
      let pkg = packagings[0];
      if (!pkg) {
        const defaultPkg: PackagingProfileConfig = {
          ...DEFAULT_PACKAGING_FALLBACK,
          ...(defaultsQuery.data?.packaging_profile ?? {}),
        };
        pkg = await createProfile<PackagingProfileConfig>('packaging', {
          name: t('builder.guide.starterPackagingName'),
          description: '',
          config: defaultPkg,
        });
        editors.packaging.open(pkg);
      }
      const preferredListener = listeners.find(l => l.status === 'running') ?? listeners[0];
      const created = await createRecipe({
        name: t('builder.guide.starterRecipeName'),
        description: '',
        arch: 'x64',
        refs: {
          behavior: { id: beh.id, revision: 0, pin: 'latest' },
          packaging: { id: pkg.id, revision: 0, pin: 'latest' },
          transport: { id: 'builtin-https-raw@v1', revision: 0, pin: 'latest' },
        },
        endpoint: { listener_id: preferredListener?.id ?? '', callback_host: '', callback_port: 0 },
        output_name: 'report.exe',
      });
      recipe.load(created, false);
      switchTab('build');
      toast.success(t('builder.guide.quickInitDone'));
      invalidateKind('behavior');
      invalidateKind('packaging');
      invalidateKind('recipe');
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  useUnsavedChangesGuard({
    dirty: editors.behavior.dirty || editors.headers.dirty || editors.packaging.dirty || editors.transport.dirty || recipe.dirty,
  });

  const toolchainBadge = toolchainQuery.data ? (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" className="focus-visible:outline-none">
          <Badge tone={toolchainQuery.data.ok ? 'success' : 'danger'} dot size="sm">
            {toolchainQuery.data.ok ? t('builder.mingwShortReady') : t('builder.mingwUnavailable')}
          </Badge>
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-80 space-y-2 p-3 text-xs">
        <div className="font-semibold text-ink">{t('builder.mingwCompilerPath')}</div>
        {toolchainQuery.data.ok ? (
          <div className="flex items-start justify-between gap-2 rounded-lg border border-border bg-surface-muted/40 p-2">
            <code className="break-all font-mono text-[11px] text-ink-secondary">{toolchainQuery.data.compiler}</code>
            <CopyButton text={toolchainQuery.data.compiler} className="h-5 w-5 shrink-0" />
          </div>
        ) : (
          <p className="text-danger-ink">{toolchainQuery.data.error || t('builder.mingwUnavailable')}</p>
        )}
      </PopoverContent>
    </Popover>
  ) : (
    <Badge tone="neutral" size="sm">{t('builder.mingwChecking')}</Badge>
  );

  const recipeBehaviorRec = behaviors.find(b => b.id === recipe.refs.behavior.id);
  const recipePackagingRec = packagings.find(p => p.id === recipe.refs.packaging.id);
  const activeRecipePackaging: PackagingProfileConfig = useMemo(
    () => (recipePackagingRec?.config ? { ...DEFAULT_PACKAGING_FALLBACK, ...recipePackagingRec.config } : editors.packaging.draft),
    [recipePackagingRec, editors.packaging.draft],
  );

  const selectedListenerObj = listeners.find(l => l.id === recipe.listenerId);
  const endpointReady = Boolean(recipe.listenerId || (recipe.callbackHost.trim() && recipe.callbackPort > 0));
  const endpointDetail = selectedListenerObj
    ? `${selectedListenerObj.name} :${selectedListenerObj.port}`
    : (recipe.callbackHost.trim() ? `${recipe.callbackHost.trim()}:${recipe.callbackPort || 443}` : t('builder.statusPending'));

  const saveRecipeRef = useRef(recipe.save);
  useEffect(() => { saveRecipeRef.current = recipe.save; });
  const jumpToProfileRef = useRef(jumpToProfile);
  useEffect(() => { jumpToProfileRef.current = jumpToProfile; });
  const switchTabRef = useRef(switchTab);
  useEffect(() => { switchTabRef.current = switchTab; });

  const readinessItems = useMemo(() => [
    {
      key: 'behavior',
      label: t('builder.readyBehavior'),
      ready: Boolean(recipe.refs.behavior.id),
      detail: recipeBehaviorRec ? `${recipeBehaviorRec.name} r${recipeBehaviorRec.revision}` : t('builder.statusPending'),
      actionLabel: t('builder.guide.actionCreate'),
      onClick: () => jumpToProfileRef.current('behavior', recipe.refs.behavior.id),
    },
    {
      key: 'packaging',
      label: t('builder.readyPackaging'),
      ready: Boolean(recipe.refs.packaging.id),
      detail: recipePackagingRec ? `${recipePackagingRec.name} r${recipePackagingRec.revision}` : t('builder.statusPending'),
      actionLabel: t('builder.guide.actionCreate'),
      onClick: () => jumpToProfileRef.current('packaging', recipe.refs.packaging.id),
    },
    {
      key: 'recipe',
      label: t('builder.readyRecipe'),
      ready: Boolean(recipe.id),
      dirty: recipe.dirty,
      detail: recipe.id ? `${recipe.name || recipe.id} r${recipe.revision ?? 1}` : t('builder.statusPending'),
      actionLabel: t('builder.guide.actionSave'),
      onClick: !recipe.id || recipe.dirty ? () => { void saveRecipeRef.current(); } : undefined,
    },
    {
      key: 'endpoint',
      label: t('builder.readyEndpoint'),
      ready: endpointReady,
      detail: endpointDetail,
      actionLabel: listeners.length === 0 ? t('builder.guide.goListener') : t('builder.guide.actionSelect'),
      onClick: !endpointReady
        ? () => {
            if (listeners.length === 0) void navigate('/beacon');
            else {
              switchTabRef.current('build');
              endpointSectionRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' });
            }
          }
        : undefined,
    },
    {
      key: 'toolchain',
      label: t('builder.readyToolchain'),
      ready: Boolean(toolchainQuery.data?.ok),
      detail: toolchainQuery.data?.ok ? t('builder.statusReady') : t('builder.mingwUnavailable'),
    },
  ], [
    t, recipe.refs.behavior.id, recipe.refs.packaging.id, recipeBehaviorRec, recipePackagingRec,
    recipe.id, recipe.dirty, recipe.name, recipe.revision, endpointReady, endpointDetail,
    listeners.length, navigate, toolchainQuery.data?.ok,
  ]);

  const missingSteps = useMemo(() => {
    const out: string[] = [];
    if (!recipe.refs.behavior.id) out.push(t('builder.readyBehavior'));
    if (!recipe.refs.packaging.id) out.push(t('builder.readyPackaging'));
    if (!recipe.id) out.push(t('builder.readyRecipe'));
    if (!endpointReady) out.push(t('builder.readyEndpoint'));
    if (toolchainQuery.data && !toolchainQuery.data.ok) out.push(t('builder.readyToolchain'));
    return out;
  }, [recipe.refs.behavior.id, recipe.refs.packaging.id, recipe.id, endpointReady, toolchainQuery.data, t]);

  const initialListsLoaded = behaviorsQuery.isSuccess && packagingsQuery.isSuccess && recipesQuery.isSuccess;
  const needsOnboarding = initialListsLoaded && (recipes.length === 0 || behaviors.length === 0 || packagings.length === 0);
  const showGuide = guideOverride !== null ? guideOverride : needsOnboarding;

  const activeBuilderAiKind: ResourceKind =
    aiKindOverride ?? (tab === 'packaging' ? 'packaging' : tab === 'transport' ? 'transport' : tab === 'build' ? 'recipe' : 'behavior');

  const openBuilderAi = (kind: ResourceKind) => {
    setAiKindOverride(kind);
    openGlobalAi({ panelTab: 'context', builderKind: kind });
  };

  const adoptAiDraft = (kind: ResourceKind, draft: unknown) => {
    if (kind === 'recipe') recipe.adoptDraft(draft);
    else editors.adoptProfileDraft(kind, draft);
  };
  const adoptAiDraftRef = useRef(adoptAiDraft);
  useEffect(() => { adoptAiDraftRef.current = adoptAiDraft; });
  useEffect(() => { setAiKindOverride(null); }, [tab]);

  const builderAiCtx = useMemo<BuilderAiContextData>(() => ({
    kind: 'builder',
    id: `builder-${activeBuilderAiKind}`,
    resourceKind: activeBuilderAiKind,
    resourceName:
      activeBuilderAiKind === 'behavior' ? editors.behavior.name
        : activeBuilderAiKind === 'packaging' ? editors.packaging.name
          : activeBuilderAiKind === 'transport' ? editors.transport.name
            : recipe.name,
    current:
      activeBuilderAiKind === 'behavior' ? editors.behavior.draft
        : activeBuilderAiKind === 'packaging' ? editors.packaging.draft
          : activeBuilderAiKind === 'transport' ? editors.transport.draft
            : undefined,
    onAdopt: draft => adoptAiDraftRef.current(activeBuilderAiKind, draft),
    onSelectKind: setAiKindOverride,
  }), [activeBuilderAiKind, editors.behavior.name, editors.packaging.name, editors.transport.name, recipe.name, editors.behavior.draft, editors.packaging.draft, editors.transport.draft]);

  useRegisterAiContext(builderAiCtx, 2);

  return (
    <PageContainer variant="full" className="max-w-[1480px]">
      <PageHeader
        layout="responsive"
        title={t('nav.builder')}
        description={t('builder.subtitle')}
        badge={toolchainBadge}
        actions={(
          <>
            <Button
              size="sm"
              variant={showGuide ? 'primary' : 'secondary'}
              onClick={() => setGuideOverride(!showGuide)}
            >
              <HelpCircle className="h-3.5 w-3.5" />
              {t('builder.guide.toggle')}
            </Button>
            <Button size="sm" variant="secondary" onClick={() => setKeyringOpen(true)}>
              <KeyRound className="h-3.5 w-3.5" />
              {t('builder.keyringManage')}
            </Button>
            <Button size="sm" variant="secondary" loading={recipesQuery.isFetching} onClick={refreshAll}>
              {!recipesQuery.isFetching && <RefreshCw className="h-3.5 w-3.5" />}
              {t('common.refresh')}
            </Button>
          </>
        )}
      />

      {error && <div className="mb-4"><Alert tone="danger" title={error} /></div>}

      {showGuide && (
        <BuilderOnboardingGuide
          behaviorCount={behaviors.length}
          packagingCount={packagings.length}
          recipeCount={recipes.length}
          listenerCount={listeners.length}
          endpointReady={endpointReady}
          busy={busy}
          onQuickInit={() => void quickStartInit()}
          onHide={() => setGuideOverride(false)}
          onGoBehavior={() => jumpToProfile('behavior', recipe.refs.behavior.id)}
          onGoPackaging={() => jumpToProfile('packaging', recipe.refs.packaging.id)}
          onGoBuildOrListener={() => {
            if (listeners.length === 0) void navigate('/beacon');
            else switchTab('build');
          }}
        />
      )}

      <PageTabs
        value={tab}
        onValueChange={v => switchTab(v as BuilderTab)}
        className="mb-5"
        items={[
          { value: 'build', label: t('builder.tab.build'), count: recipes.length },
          { value: 'headers', label: t('builder.tab.headers'), count: builtinHeaders.length + customHeaders.length },
          { value: 'behavior', label: t('builder.tab.behavior'), count: behaviors.length },
          { value: 'packaging', label: t('builder.tab.packaging'), count: packagings.length },
          { value: 'transport', label: t('builder.tab.transport'), count: allTransports.length },
          { value: 'history', label: t('builder.tab.history') },
          { value: 'payloads', label: t('builder.tab.payloads') },
        ]}
      />

      <Suspense fallback={<Skeleton className="animate-delayed-reveal h-96 w-full rounded-xl" />}>
        {tab === 'build' && (
          <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1fr)_360px]">
            <BuilderRecipePanel
              recipes={recipes}
              behaviors={behaviors}
              packagings={packagings}
              allTransports={allTransports}
              listeners={listeners}
              recipeId={recipe.id}
              recipeRevision={recipe.revision}
              recipeName={recipe.name}
              recipeDesc={recipe.desc}
              recipeArch={recipe.arch}
              recipeOutput={recipe.output}
              recipeRefs={recipe.refs}
              listenerId={recipe.listenerId}
              callbackHost={recipe.callbackHost}
              callbackPort={recipe.callbackPort}
              dirty={recipe.dirty}
              busy={busy}
              onSelectRecipe={rec => recipe.load(rec, false)}
              onNewRecipe={recipe.createNew}
              onOpenHistory={() => setRevDrawer({ open: true, kind: 'recipe', id: recipe.id, name: recipe.name })}
              onOpenAi={() => openBuilderAi('recipe')}
              onDeleteRecipe={() => void recipe.remove()}
              onNameChange={recipe.setName}
              onDescChange={recipe.setDesc}
              onOutputChange={recipe.setOutput}
              onArchChange={recipe.setArch}
              onListenerChange={recipe.setListenerId}
              onCallbackHostChange={recipe.setCallbackHost}
              onCallbackPortChange={recipe.setCallbackPort}
              onRefsChange={recipe.setRefs}
              onJumpToProfile={jumpToProfile}
              onSaveRecipe={() => void recipe.save()}
              endpointSectionRef={endpointSectionRef}
            />

            <BuilderLiveDeck
              readiness={readinessItems}
              missingSteps={missingSteps}
              packagingDraft={activeRecipePackaging}
              recipeId={recipe.id}
              recipeDirty={recipe.dirty}
              targetLabel={recipe.targetLabel}
              expiresInSec={recipe.expiresInSec}
              checkResult={recipe.checkResult}
              buildResult={recipe.buildResult}
              keyring={keyringQuery.data}
              busy={busy}
              onTargetLabelChange={recipe.setTargetLabel}
              onExpiresInSecChange={recipe.setExpiresInSec}
              onPrecheck={() => void recipe.precheck()}
              onRunBuild={() => void recipe.runBuild()}
              onOpenKeyring={() => setKeyringOpen(true)}
            />
          </div>
        )}

        {tab === 'behavior' && (
          <BuilderBehaviorTab
            behaviors={behaviors}
            editId={editors.behavior.editId}
            revision={editors.behavior.revision}
            name={editors.behavior.name}
            desc={editors.behavior.desc}
            draft={editors.behavior.draft}
            dirty={editors.behavior.dirty}
            busy={busy}
            builtinHeaders={builtinHeaders}
            customHeaders={customHeaders}
            onOpenHeaders={jumpToHeader}
            onSelectProfile={rec => editors.behavior.open(rec)}
            onOpenHistory={() => setRevDrawer({ open: true, kind: 'behavior', id: editors.behavior.editId, name: editors.behavior.name })}
            onOpenAi={() => openBuilderAi('behavior')}
            onDelete={() => void editors.removeProfile('behavior', editors.behavior.editId, editors.behavior.name)}
            onNameChange={editors.behavior.setName}
            onDescChange={editors.behavior.setDesc}
            onDraftChange={editors.behavior.setDraft}
            onSave={() => void editors.behavior.save()}
          />
        )}

        {tab === 'headers' && (
          <BuilderHeadersTab
            builtinHeaders={builtinHeaders}
            customHeaders={customHeaders}
            selectedName={editors.headers.selectedName}
            isBuiltinView={editors.headers.isBuiltin}
            isNew={editors.headers.isNew}
            name={editors.headers.name}
            desc={editors.headers.desc}
            content={editors.headers.content}
            dirty={editors.headers.dirty}
            busy={busy}
            onSelectHeader={editors.headers.select}
            onNewHeader={editors.headers.createNew}
            onNameChange={editors.headers.setName}
            onDescChange={editors.headers.setDesc}
            onContentChange={editors.headers.setContent}
            onSave={() => void editors.headers.save()}
            onDelete={() => void editors.headers.remove()}
          />
        )}

        {tab === 'packaging' && (
          <BuilderPackagingTab
            packagings={packagings}
            attachments={attachments}
            catalog={catalog}
            schema={schemaPackaging.data}
            mode={editors.packaging.mode}
            editId={editors.packaging.editId}
            revision={editors.packaging.revision}
            name={editors.packaging.name}
            desc={editors.packaging.desc}
            draft={editors.packaging.draft}
            text={editors.packaging.text}
            dirty={editors.packaging.dirty}
            busy={busy}
            onSelectProfile={rec => editors.packaging.open(rec)}
            onOpenHistory={() => setRevDrawer({ open: true, kind: 'packaging', id: editors.packaging.editId, name: editors.packaging.name })}
            onOpenAi={() => openBuilderAi('packaging')}
            onDelete={() => void editors.removeProfile('packaging', editors.packaging.editId, editors.packaging.name)}
            onNameChange={editors.packaging.setName}
            onDescChange={editors.packaging.setDesc}
            onModeChange={editors.packaging.changeMode}
            onDraftChange={editors.packaging.setDraft}
            onTextChange={editors.packaging.setText}
            onSave={() => void editors.packaging.save()}
          />
        )}

        {tab === 'transport' && (
          <BuilderTransportTab
            allTransports={allTransports}
            customTransports={customTransports}
            selectedId={editors.transport.selectedId}
            isBuiltinView={editors.transport.isBuiltin}
            revision={editors.transport.revision}
            name={editors.transport.name}
            desc={editors.transport.desc}
            draft={editors.transport.draft}
            dirty={editors.transport.dirty}
            schema={schemaTransport.data}
            busy={busy}
            onSelectTransport={editors.transport.select}
            onNewTransport={editors.transport.createNew}
            onOpenHistory={() => setRevDrawer({ open: true, kind: 'transport', id: editors.transport.selectedId, name: editors.transport.name })}
            onOpenAi={() => openBuilderAi('transport')}
            onDelete={() => void editors.removeProfile('transport', editors.transport.selectedId, editors.transport.name)}
            onNameChange={editors.transport.setName}
            onDescChange={editors.transport.setDesc}
            onDraftChange={editors.transport.setDraft}
            onInvalidJsonChange={editors.transport.setInlineInvalid}
            onSave={() => void editors.transport.save()}
          />
        )}

        {tab === 'history' && <BuilderHistoryTab recipes={recipes} />}
        {tab === 'payloads' && <BuilderPayloadsTab onError={setError} />}
      </Suspense>

      <Suspense fallback={null}>
        {revDrawer.open && (
          <RevisionDrawer
            open={revDrawer.open}
            onOpenChange={open => setRevDrawer(prev => ({ ...prev, open }))}
            kind={revDrawer.kind}
            resourceId={revDrawer.id}
            resourceName={revDrawer.name}
            onRestored={restored => {
              if (revDrawer.kind === 'behavior') editors.behavior.open(restored as ProfileRecord<BehaviorProfileConfig>);
              else if (revDrawer.kind === 'packaging') editors.packaging.open(restored as ProfileRecord<PackagingProfileConfig>);
              else if (revDrawer.kind === 'transport') editors.transport.applyRestored(restored as ProfileRecord<TransportProfileConfig>);
              else if (revDrawer.kind === 'recipe') recipe.load(restored as BuildRecipe, false);
              invalidateKind(revDrawer.kind);
            }}
          />
        )}
        {keyringOpen && (
          <BuilderKeyringModal
            open={keyringOpen}
            onOpenChange={setKeyringOpen}
            keyring={keyringQuery.data}
            onChanged={invalidateKeyring}
          />
        )}
      </Suspense>
    </PageContainer>
  );
}
