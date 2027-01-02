import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowRight, CheckCircle2, HelpCircle, KeyRound, RefreshCw, Wand2, X,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, Card, CopyButton, PageContainer, PageHeader, PageTabs,
  Popover, PopoverContent, PopoverTrigger, Skeleton, useConfirm,
} from '@/design-system';
import { getErrorMessage } from '@/api/client';
import {
  buildArtifact, checkBuild, checkMingw, createProfile, createRecipe, createRuntimeHeader,
  deleteProfile, deleteRecipe, deleteRuntimeHeader, getBuilderCatalog, getBuilderDefaults,
  getBuilderSchema, getProfile, listKeyring, listProfiles, listRecipes, listRuntimeHeaders, updateProfile,
  updateRecipe, updateRuntimeHeader,
  type BehaviorProfileConfig, type BuildCheckResponse, type BuildRecipe,
  type PackagingProfileConfig, type ProfileKind, type ProfileRecord, type ResourceKind,
  type RuntimeHeader, type RuntimeHeadersResponse, type SaveRecipeRequest,
  type TransportProfileConfig, type TransportPreset,
} from '@/api/builder';
import { triggerBlobDownload } from '@/api/client';
import { listListeners } from '@/api/beacon';
import { listAttachments } from '@/api/content';
import { queryKeys } from '@/api/queryKeys';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { useUnsavedChangesGuard } from '@/lib/useUnsavedChangesGuard';
import { useT } from '@/i18n';
import { useGlobalAi, useRegisterAiContext, type BuilderAiContextData } from '@/modules/ai/globalAiStore';
import type { BuildResultSummary, RecipeRefsDraft, TransportOption } from './BuilderRecipePanel';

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
import {
  DEFAULT_BEHAVIOR_FALLBACK, DEFAULT_CUSTOM_HEADER_SKELETON, DEFAULT_PACKAGING_FALLBACK,
  DEFAULT_TRANSPORT_FALLBACK, missingRequiredFields, schemaValidationErrors, parseBuilderTab,
  prettyJson, type BuilderEditorMode, type BuilderTab,
} from './builderShared';
import {
  canonicalStringify, hasSummaryOnlyFiles, normalizeBehaviorConfigClient, validateBehaviorWorkspaceClient,
} from './workspaceShared';

function safeParse<T>(text: string): T | null {
  try { return JSON.parse(text) as T; } catch { return null; }
}

function defaultRefs(): RecipeRefsDraft {
  return {
    behavior: { id: '', revision: 0, pin: 'latest' },
    packaging: { id: '', revision: 0, pin: 'latest' },
    transport: { id: 'builtin-https-raw@v1', revision: 0, pin: 'latest' },
  };
}

function refChanged(
  saved: { id: string } | null | undefined,
  cur: { id: string },
): boolean {
  return (saved?.id ?? '') !== cur.id;
}

function normalizedTransportSignature(cfg: TransportProfileConfig): string {
  const merged = { ...DEFAULT_TRANSPORT_FALLBACK, ...cfg };
  const headers = Object.entries(merged.headers ?? {})
    .filter(([, v]) => typeof v === 'string')
    .sort(([a], [b]) => a.localeCompare(b));
  const resp = merged.response ?? DEFAULT_TRANSPORT_FALLBACK.response!;
  return JSON.stringify({
    schema_version: merged.schema_version ?? 1,
    transport: merged.transport || 'https_post',
    method: merged.method || 'POST',
    path: merged.path || '/api/v1/telemetry',
    user_agent: merged.user_agent ?? '',
    codec: merged.codec || 'raw',
    headers,
    response: {
      max_retries: resp.max_retries ?? 3,
      base_backoff_ms: resp.base_backoff_ms ?? 1000,
      max_backoff_ms: resp.max_backoff_ms ?? 30000,
      jitter: Boolean(resp.jitter),
    },
  });
}

function builtinTransportId(codec: string): string {
  if (codec === 'json_b64') return 'builtin-https-json@v1';
  if (codec === 'form_b64') return 'builtin-https-form@v1';
  return 'builtin-https-raw@v1';
}

export function BuilderPage() {
  const { t } = useT();
  const { confirm } = useConfirm();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const endpointSectionRef = useRef<HTMLDivElement | null>(null);
  const [guideOverride, setGuideOverride] = useState<boolean | null>(null);

  const [tab, setTab] = useState<BuilderTab>(() => parseBuilderTab(searchParams.get('tab')));
  const [error, setError] = useState('');
  const [busy, setBusy] = useState('');
  const errText = (e: unknown): string => getErrorMessage(e, t('common.opFailed'));

  const [keyringOpen, setKeyringOpen] = useState(false);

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
  const builtinTransports: TransportPreset[] = useMemo(
    () => catalog?.builtin_transports ?? [],
    [catalog],
  );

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
    if (kind === 'recipe') {
      void qc.invalidateQueries({ queryKey: queryKeys.builder.recipes });
    } else {
      void qc.invalidateQueries({ queryKey: queryKeys.builder.profiles(kind) });
    }
    setError('');
  };
  const invalidateKeyring = () => {
    void qc.invalidateQueries({ queryKey: queryKeys.builder.keyring });
    setError('');
  };

  // ---- Tab: Behavior ----
  const [behaviorEditId, setBehaviorEditId] = useState('');
  const [behaviorRevision, setBehaviorRevision] = useState<number | undefined>(undefined);
  const [behaviorName, setBehaviorName] = useState('');
  const [behaviorDesc, setBehaviorDesc] = useState('');
  const [behaviorDraft, setBehaviorDraft] = useState<BehaviorProfileConfig>(DEFAULT_BEHAVIOR_FALLBACK);
  const [behaviorLoadedConfig, setBehaviorLoadedConfig] = useState<BehaviorProfileConfig>(DEFAULT_BEHAVIOR_FALLBACK);
  const behaviorDraftVersionRef = useRef(0);
  const behaviorFetchSeqRef = useRef(0);

  // ---- Tab: Headers ----
  const [headerSelectedName, setHeaderSelectedName] = useState('agent_runtime.h');
  const [headerIsBuiltin, setHeaderIsBuiltin] = useState(true);
  const [headerIsNew, setHeaderIsNew] = useState(false);
  const [headerName, setHeaderName] = useState('');
  const [headerDesc, setHeaderDesc] = useState('');
  const [headerContent, setHeaderContent] = useState('');

  // ---- Tab: Packaging ----
  const [packagingMode, setPackagingMode] = useState<BuilderEditorMode>('visual');
  const [packagingEditId, setPackagingEditId] = useState('');
  const [packagingRevision, setPackagingRevision] = useState<number | undefined>(undefined);
  const [packagingName, setPackagingName] = useState('');
  const [packagingDesc, setPackagingDesc] = useState('');
  const [packagingDraft, setPackagingDraft] = useState<PackagingProfileConfig>(DEFAULT_PACKAGING_FALLBACK);
  const [packagingText, setPackagingText] = useState(() => prettyJson(DEFAULT_PACKAGING_FALLBACK));

  // ---- Tab: Transport ----
  const [transportSelectedId, setTransportSelectedId] = useState('builtin-https-raw@v1');
  const [transportIsBuiltin, setTransportIsBuiltin] = useState(true);
  const [transportRevision, setTransportRevision] = useState<number | undefined>(undefined);
  const [transportName, setTransportName] = useState('');
  const [transportDesc, setTransportDesc] = useState('');
  const [transportDraft, setTransportDraft] = useState<TransportProfileConfig>(DEFAULT_TRANSPORT_FALLBACK);
  const [transportInlineInvalid, setTransportInlineInvalid] = useState(false);

  // ---- Tab: Recipes & Build ----
  const [recipeId, setRecipeId] = useState('');
  const [recipeRevision, setRecipeRevision] = useState<number | undefined>(undefined);
  const [recipeName, setRecipeName] = useState('');
  const [recipeDesc, setRecipeDesc] = useState('');
  const [recipeArch, setRecipeArch] = useState<'x64' | 'x86'>('x64');
  const [recipeOutput, setRecipeOutput] = useState('report.exe');
  const [recipeRefs, setRecipeRefs] = useState<RecipeRefsDraft>(defaultRefs);
  const initialListenerParam = searchParams.get('listener') ?? '';
  const deepLinkListenerRef = useRef(initialListenerParam);
  const [listenerId, setListenerId] = useState(initialListenerParam);
  const [callbackHost, setCallbackHost] = useState('');
  const [callbackPort, setCallbackPort] = useState(0);
  const [targetLabel, setTargetLabel] = useState('test@example.test');
  const [expiresInSec, setExpiresInSec] = useState(0);
  const [checkResult, setCheckResult] = useState<BuildCheckResponse | null>(null);
  const [buildResult, setBuildResult] = useState<BuildResultSummary | null>(null);

  // ---- Overlays ----
  const [revDrawer, setRevDrawer] = useState<{ open: boolean; kind: ResourceKind; id: string; name: string }>({
    open: false, kind: 'behavior', id: '', name: '',
  });
  const { openWith: openGlobalAi } = useGlobalAi();
  const [aiKindOverride, setAiKindOverride] = useState<ResourceKind | null>(null);

  const applyBehaviorRecord = (rec?: ProfileRecord<BehaviorProfileConfig>) => {
    const draft = rec ? normalizeBehaviorConfigClient(rec.config) : DEFAULT_BEHAVIOR_FALLBACK;
    setBehaviorEditId(rec?.id ?? '');
    setBehaviorRevision(rec?.revision);
    setBehaviorName(rec?.name ?? '');
    setBehaviorDesc(rec?.description ?? '');
    setBehaviorDraft(draft);
    setBehaviorLoadedConfig(draft);
  };

  const openBehavior = (rec?: ProfileRecord<BehaviorProfileConfig>) => {
    behaviorFetchSeqRef.current += 1;
    const seq = behaviorFetchSeqRef.current;
    applyBehaviorRecord(rec);
    if (rec && hasSummaryOnlyFiles(rec.config)) {
      const versionAtStart = behaviorDraftVersionRef.current;
      void getProfile<BehaviorProfileConfig>('behavior', rec.id)
        .then(full => {
          if (behaviorFetchSeqRef.current !== seq || behaviorDraftVersionRef.current !== versionAtStart) return;
          applyBehaviorRecord(full);
        })
        .catch(e => setError(errText(e)));
    }
  };

  const selectHeaderInTab = (targetName: string, builtin: boolean) => {
    setError('');
    if (builtin) {
      const hit = builtinHeaders.find(h => h.name === targetName) ?? builtinHeaders[0];
      setHeaderSelectedName(hit?.name ?? targetName);
      setHeaderIsBuiltin(true);
      setHeaderIsNew(false);
      setHeaderName(hit?.name ?? targetName);
      setHeaderDesc(hit?.description ?? '');
      setHeaderContent(hit?.content ?? '');
      return;
    }
    const hit = customHeaders.find(h => h.name === targetName);
    if (hit) {
      setHeaderSelectedName(hit.name);
      setHeaderIsBuiltin(false);
      setHeaderIsNew(false);
      setHeaderName(hit.name);
      setHeaderDesc(hit.description);
      setHeaderContent(hit.content);
    }
  };

  const newCustomHeader = () => {
    setError('');
    setHeaderSelectedName('');
    setHeaderIsBuiltin(false);
    setHeaderIsNew(true);
    setHeaderName('');
    setHeaderDesc('');
    setHeaderContent(DEFAULT_CUSTOM_HEADER_SKELETON);
  };

  const jumpToHeader = (targetName?: string, builtin?: boolean) => {
    if (targetName) {
      const isB = builtin ?? builtinHeaders.some(h => h.name === targetName);
      selectHeaderInTab(targetName, isB);
    } else if (headerIsBuiltin && !headerContent && builtinHeaders.length > 0) {
      selectHeaderInTab(builtinHeaders[0]!.name, true);
    }
    switchTab('headers');
  };

  const openPackaging = (rec?: ProfileRecord<PackagingProfileConfig>) => {
    setPackagingMode('visual');
    setPackagingEditId(rec?.id ?? '');
    setPackagingRevision(rec?.revision);
    setPackagingName(rec?.name ?? '');
    setPackagingDesc(rec?.description ?? '');
    const cfg = rec?.config ?? defaultsQuery.data?.packaging_profile ?? DEFAULT_PACKAGING_FALLBACK;
    const normalized: PackagingProfileConfig = { ...DEFAULT_PACKAGING_FALLBACK, ...cfg };
    setPackagingDraft(normalized);
    setPackagingText(prettyJson(normalized));
  };

  const selectTransportInTab = (id: string) => {
    setTransportInlineInvalid(false);
    const opt = allTransports.find(x => x.id === id);
    if (opt?.builtin) {
      setTransportSelectedId(id);
      setTransportIsBuiltin(true);
      setTransportRevision(undefined);
      setTransportName(opt.name);
      setTransportDesc('');
      const preset = builtinTransports.find(bt => builtinTransportId(bt.codec) === id);
      if (preset) {
        setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...preset, builtin: true } as TransportProfileConfig);
      } else {
        const rec = transports.find(tp => tp.id === id);
        setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...(rec?.config ?? {}), builtin: true });
      }
      return;
    }
    const rec = transports.find(tp => tp.id === id && !tp.builtin);
    if (rec) {
      setTransportSelectedId(rec.id);
      setTransportIsBuiltin(false);
      setTransportRevision(rec.revision);
      setTransportName(rec.name);
      setTransportDesc(rec.description);
      setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...rec.config });
    }
  };

  const newCustomTransport = (baseConfig?: TransportProfileConfig, baseLabel?: string) => {
    setTransportInlineInvalid(false);
    setTransportSelectedId('');
    setTransportIsBuiltin(false);
    setTransportRevision(undefined);
    setTransportName(baseLabel ?? '');
    setTransportDesc('');
    const base = baseConfig ?? defaultsQuery.data?.transport_profile ?? DEFAULT_TRANSPORT_FALLBACK;
    setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...base, builtin: false });
  };

  const deepLinkIdRef = useRef<{ tab: BuilderTab; id: string } | null>(null);
  useEffect(() => {
    const paramTab = parseBuilderTab(searchParams.get('tab'));
    setTab(prev => (prev === paramTab ? prev : paramTab));
    const paramId = (searchParams.get('id') ?? '').trim();
    if (paramId) {
      deepLinkIdRef.current = { tab: paramTab, id: paramId };
    }
  }, [searchParams]);

  // Seed initial editors cleanly once list queries settle.
  const headersSeededRef = useRef(false);
  useEffect(() => {
    if (headersSeededRef.current || !headersQuery.isSuccess || builtinHeaders.length === 0) return;
    headersSeededRef.current = true;
    const hit = builtinHeaders.find(h => h.name === headerSelectedName) ?? builtinHeaders[0]!;
    setHeaderSelectedName(hit.name);
    setHeaderIsBuiltin(true);
    setHeaderIsNew(false);
    setHeaderName(hit.name);
    setHeaderDesc(hit.description);
    setHeaderContent(hit.content);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [headersQuery.isSuccess, builtinHeaders]);

  const behaviorSeededRef = useRef(false);
  useEffect(() => {
    if (behaviorSeededRef.current || !behaviorsQuery.isSuccess) return;
    behaviorSeededRef.current = true;
    openBehavior(behaviors[0]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [behaviors, behaviorsQuery.isSuccess]);

  const packagingSeededRef = useRef(false);
  useEffect(() => {
    if (packagingSeededRef.current || !packagingsQuery.isSuccess) return;
    if (packagings.length > 0) {
      packagingSeededRef.current = true;
      openPackaging(packagings[0]);
    } else if (defaultsQuery.data) {
      packagingSeededRef.current = true;
      openPackaging();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [packagings, packagingsQuery.isSuccess, defaultsQuery.data]);

  const loadRecipe = (recipe: BuildRecipe, applyDeepLink = false) => {
    setRecipeId(recipe.id);
    setRecipeRevision(recipe.revision);
    setRecipeName(recipe.name);
    setRecipeDesc(recipe.description);
    setRecipeArch(recipe.arch === 'x86' ? 'x86' : 'x64');
    setRecipeOutput(recipe.output_name || 'report.exe');
    setRecipeRefs({
      behavior: { id: recipe.refs.behavior.id, revision: 0, pin: 'latest' },
      packaging: { id: recipe.refs.packaging.id, revision: 0, pin: 'latest' },
      transport: { id: recipe.refs.transport?.id || 'builtin-https-raw@v1', revision: 0, pin: 'latest' },
    });
    const deepLink = applyDeepLink ? deepLinkListenerRef.current : '';
    deepLinkListenerRef.current = '';
    setListenerId(deepLink || (recipe.endpoint.listener_id ?? ''));
    setCallbackHost(recipe.endpoint.callback_host ?? '');
    setCallbackPort(recipe.endpoint.callback_port ?? 0);
    setCheckResult(null);
    setBuildResult(null);
  };

  useEffect(() => {
    if (!recipeId && recipes.length > 0 && !recipeName) {
      loadRecipe(recipes[0]!, true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [recipes]);

  // Apply deep-link ?tab=...&id=... once the corresponding list is loaded.
  useEffect(() => {
    const dl = deepLinkIdRef.current;
    if (!dl) return;
    if (dl.tab === 'behavior' && behaviorsQuery.isSuccess) {
      const hit = behaviors.find(b => b.id === dl.id);
      if (hit) {
        behaviorSeededRef.current = true;
        openBehavior(hit);
      }
      deepLinkIdRef.current = null;
    } else if (dl.tab === 'packaging' && packagingsQuery.isSuccess) {
      const hit = packagings.find(p => p.id === dl.id);
      if (hit) {
        packagingSeededRef.current = true;
        openPackaging(hit);
      }
      deepLinkIdRef.current = null;
    } else if (dl.tab === 'transport' && transportsQuery.isSuccess) {
      if (allTransports.some(tp => tp.id === dl.id)) {
        selectTransportInTab(dl.id);
      }
      deepLinkIdRef.current = null;
    } else if (dl.tab === 'headers' && headersQuery.isSuccess) {
      const bHit = builtinHeaders.find(h => h.name === dl.id);
      const cHit = customHeaders.find(h => h.name === dl.id);
      if (bHit) {
        headersSeededRef.current = true;
        selectHeaderInTab(bHit.name, true);
      } else if (cHit) {
        headersSeededRef.current = true;
        selectHeaderInTab(cHit.name, false);
      }
      deepLinkIdRef.current = null;
    } else if (dl.tab === 'build' && recipesQuery.isSuccess) {
      const hit = recipes.find(r => r.id === dl.id);
      if (hit) {
        loadRecipe(hit, true);
      }
      deepLinkIdRef.current = null;
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab, behaviorsQuery.isSuccess, behaviors, headersQuery.isSuccess, builtinHeaders, customHeaders, packagingsQuery.isSuccess, packagings, transportsQuery.isSuccess, allTransports, recipesQuery.isSuccess, recipes, searchParams]);

  const newRecipe = () => {
    deepLinkListenerRef.current = '';
    setRecipeId('');
    setRecipeRevision(undefined);
    setRecipeName('');
    setRecipeDesc('');
    setRecipeArch('x64');
    setRecipeOutput('report.exe');
    const firstBeh = behaviors[0];
    const firstPkg = packagings[0];
    setRecipeRefs({
      behavior: firstBeh ? { id: firstBeh.id, revision: 0, pin: 'latest' } : { id: '', revision: 0, pin: 'latest' },
      packaging: firstPkg ? { id: firstPkg.id, revision: 0, pin: 'latest' } : { id: '', revision: 0, pin: 'latest' },
      transport: { id: 'builtin-https-raw@v1', revision: 0, pin: 'latest' },
    });
    setCheckResult(null);
    setBuildResult(null);
  };

  const jumpToProfile = (kind: 'behavior' | 'packaging' | 'transport', id: string) => {
    if (kind === 'behavior') {
      const rec = behaviors.find(b => b.id === id);
      if (rec) openBehavior(rec);
      else if (!behaviorEditId && behaviors.length === 0) openBehavior();
      switchTab('behavior');
    } else if (kind === 'packaging') {
      const rec = packagings.find(p => p.id === id);
      if (rec) openPackaging(rec);
      else if (!packagingEditId && packagings.length === 0) openPackaging();
      switchTab('packaging');
    } else {
      selectTransportInTab(id || 'builtin-https-raw@v1');
      switchTab('transport');
    }
  };

  const saveBehavior = async () => {
    setBusy('save-behavior');
    setError('');
    try {
      if (!behaviorName.trim()) throw new Error(t('builder.nameRequired'));
      const src = behaviorDraft.custom_source ?? '';
      if (!src.trim()) throw new Error(t('builder.cppEmptyError'));
      const cfg = normalizeBehaviorConfigClient(behaviorDraft);
      const wsErr = validateBehaviorWorkspaceClient(cfg);
      if (wsErr) throw new Error(wsErr);
      const missing = missingRequiredFields(schemaBehavior.data, cfg);
      if (missing.length) throw new Error(t('builder.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaBehavior.data, cfg);
      if (schemaErrors.length) throw new Error(schemaErrors[0]);
      const body = {
        name: behaviorName.trim(), description: behaviorDesc.trim(), config: cfg,
        ...(behaviorEditId && behaviorRevision !== undefined ? { expected_revision: behaviorRevision } : {}),
      };
      const saved = behaviorEditId
        ? await updateProfile<BehaviorProfileConfig>('behavior', behaviorEditId, body)
        : await createProfile<BehaviorProfileConfig>('behavior', body);
      behaviorFetchSeqRef.current += 1;
      const savedCfg = normalizeBehaviorConfigClient(saved.config);
      setBehaviorEditId(saved.id);
      setBehaviorRevision(saved.revision);
      setBehaviorDraft(savedCfg);
      setBehaviorLoadedConfig(savedCfg);
      // Fill empty recipe reference automatically when creating a first profile.
      setRecipeRefs(prev => (!prev.behavior.id
        ? { ...prev, behavior: { id: saved.id, revision: 0, pin: 'latest' } }
        : prev));
      toast.success(t('builder.profile.saved', { kind: t('builder.tab.behavior') }));
      invalidateKind('behavior');
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const savePackaging = async () => {
    setBusy('save-packaging');
    setError('');
    try {
      if (!packagingName.trim()) throw new Error(t('builder.nameRequired'));
      const cfg = packagingMode === 'json' ? safeParse<PackagingProfileConfig>(packagingText) : packagingDraft;
      if (!cfg) throw new Error(t('builder.jsonInvalid'));
      const missing = missingRequiredFields(schemaPackaging.data, cfg);
      if (missing.length) throw new Error(t('builder.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaPackaging.data, cfg);
      if (schemaErrors.length) throw new Error(schemaErrors[0]);
      const body = {
        name: packagingName.trim(), description: packagingDesc.trim(), config: cfg,
        ...(packagingEditId && packagingRevision !== undefined ? { expected_revision: packagingRevision } : {}),
      };
      const saved = packagingEditId
        ? await updateProfile<PackagingProfileConfig>('packaging', packagingEditId, body)
        : await createProfile<PackagingProfileConfig>('packaging', body);
      setPackagingEditId(saved.id);
      setPackagingRevision(saved.revision);
      setPackagingDraft(saved.config);
      setPackagingText(prettyJson(saved.config));
      setRecipeRefs(prev => (!prev.packaging.id
        ? { ...prev, packaging: { id: saved.id, revision: 0, pin: 'latest' } }
        : prev));
      toast.success(t('builder.profile.saved', { kind: t('builder.tab.packaging') }));
      invalidateKind('packaging');
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const saveTransport = async () => {
    setBusy('save-transport');
    setError('');
    try {
      if (!transportName.trim()) throw new Error(t('builder.nameRequired'));
      if (transportInlineInvalid) throw new Error(t('builder.inlineJsonInvalid'));
      const missing = missingRequiredFields(schemaTransport.data, transportDraft);
      if (missing.length) throw new Error(t('builder.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaTransport.data, transportDraft);
      if (schemaErrors.length) throw new Error(schemaErrors[0]);
      const editId = transportIsBuiltin ? '' : transportSelectedId;
      const body = {
        name: transportName.trim(), description: transportDesc.trim(), config: transportDraft,
        ...(editId && transportRevision !== undefined ? { expected_revision: transportRevision } : {}),
      };
      const saved = editId
        ? await updateProfile<TransportProfileConfig>('transport', editId, body)
        : await createProfile<TransportProfileConfig>('transport', body);
      setTransportSelectedId(saved.id);
      setTransportIsBuiltin(false);
      setTransportRevision(saved.revision);
      setTransportName(saved.name);
      setTransportDesc(saved.description);
      setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...saved.config });
      toast.success(t('builder.transportSaved'));
      invalidateKind('transport');
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const saveHeader = async () => {
    setBusy('save-header');
    setError('');
    try {
      const targetName = headerIsNew ? headerName.trim() : headerSelectedName;
      if (!targetName) throw new Error(t('builder.headers.nameRequired'));
      const saved = headerIsNew
        ? await createRuntimeHeader({ name: targetName, description: headerDesc.trim(), content: headerContent })
        : await updateRuntimeHeader(targetName, { description: headerDesc.trim(), content: headerContent });
      qc.setQueryData<RuntimeHeadersResponse>(queryKeys.builder.headers, prev => {
        if (!prev) return prev;
        const nextCustom = prev.custom.some(h => h.name.toLowerCase() === saved.name.toLowerCase())
          ? prev.custom.map(h => (h.name.toLowerCase() === saved.name.toLowerCase() ? saved : h))
          : [...prev.custom, saved].sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()));
        return { ...prev, custom: nextCustom };
      });
      setHeaderSelectedName(saved.name);
      setHeaderIsBuiltin(false);
      setHeaderIsNew(false);
      setHeaderName(saved.name);
      setHeaderDesc(saved.description);
      setHeaderContent(saved.content);
      toast.success(t('builder.headers.saved', { name: saved.name }));
      void qc.invalidateQueries({ queryKey: queryKeys.builder.headers });
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const removeHeader = async () => {
    if (headerIsBuiltin || headerIsNew || !headerSelectedName) return;
    const target = headerSelectedName;
    const ok = await confirm({
      title: t('builder.headers.deleteTitle'),
      description: t('builder.headers.deleteConfirm', { name: target }),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`del-header:${target}`);
    setError('');
    try {
      await deleteRuntimeHeader(target);
      qc.setQueryData<RuntimeHeadersResponse>(queryKeys.builder.headers, prev => (
        prev ? { ...prev, custom: prev.custom.filter(h => h.name !== target) } : prev
      ));
      const fallback = builtinHeaders[0];
      if (fallback) {
        selectHeaderInTab(fallback.name, true);
      } else {
        newCustomHeader();
      }
      toast.success(t('builder.headers.deleted', { name: target }));
      void qc.invalidateQueries({ queryKey: queryKeys.builder.headers });
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const removeProfile = async (kind: ProfileKind, id: string, name: string) => {
    const ok = await confirm({
      title: t('builder.profile.deleteTitle'),
      description: t('builder.profile.deleteConfirm', { name }),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`del:${id}`);
    try {
      await deleteProfile(kind, id);
      if (kind === 'behavior' && behaviorEditId === id) openBehavior();
      if (kind === 'packaging' && packagingEditId === id) openPackaging();
      if (kind === 'transport' && transportSelectedId === id) selectTransportInTab('builtin-https-raw@v1');
      toast.success(t('builder.profile.deleted'));
      invalidateKind(kind);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const quickStartInit = async () => {
    setBusy('quick-init');
    setError('');
    try {
      let beh = behaviors[0];
      if (!beh) {
        const defaultBeh = normalizeBehaviorConfigClient(
          defaultsQuery.data?.behavior_profile ?? DEFAULT_BEHAVIOR_FALLBACK,
        );
        beh = await createProfile<BehaviorProfileConfig>('behavior', {
          name: t('builder.guide.starterBehaviorName'),
          description: '',
          config: defaultBeh,
        });
        openBehavior(beh);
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
        openPackaging(pkg);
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
        endpoint: {
          listener_id: preferredListener?.id ?? '',
          callback_host: '',
          callback_port: 0,
        },
        output_name: 'report.exe',
      });
      loadRecipe(created, false);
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

  const saveRecipe = async (): Promise<BuildRecipe | null> => {
    setBusy('save-recipe');
    setError('');
    try {
      if (!recipeName.trim()) throw new Error(t('builder.nameRequired'));
      const schemaInput: SaveRecipeRequest = {
        name: recipeName.trim(), description: recipeDesc.trim(), arch: recipeArch,
        refs: {
          behavior: { id: recipeRefs.behavior.id, revision: 0, pin: 'latest' },
          packaging: { id: recipeRefs.packaging.id, revision: 0, pin: 'latest' },
          ...(recipeRefs.transport.id ? { transport: { id: recipeRefs.transport.id, revision: 0, pin: 'latest' } } : {}),
        },
        endpoint: { listener_id: listenerId, callback_host: callbackHost.trim(), callback_port: callbackPort > 0 ? callbackPort : 0 },
        output_name: recipeOutput.trim() || 'report.exe',
      };
      const missing = missingRequiredFields(schemaRecipe.data, schemaInput);
      if (missing.length) throw new Error(t('builder.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaRecipe.data, schemaInput);
      if (schemaErrors.length) throw new Error(schemaErrors[0]);
      const body: SaveRecipeRequest = {
        ...schemaInput,
        ...(recipeId && recipeRevision !== undefined ? { expected_revision: recipeRevision } : {}),
      };
      const saved = recipeId
        ? await updateRecipe(recipeId, body)
        : await createRecipe(body);
      setRecipeId(saved.id);
      setRecipeRevision(saved.revision);
      setRecipeName(saved.name);
      setRecipeDesc(saved.description);
      setRecipeArch(saved.arch === 'x86' ? 'x86' : 'x64');
      setRecipeOutput(saved.output_name || 'report.exe');
      setRecipeRefs({
        behavior: { id: saved.refs.behavior.id, revision: 0, pin: 'latest' },
        packaging: { id: saved.refs.packaging.id, revision: 0, pin: 'latest' },
        transport: { id: saved.refs.transport?.id || 'builtin-https-raw@v1', revision: 0, pin: 'latest' },
      });
      setListenerId(saved.endpoint.listener_id ?? '');
      setCallbackHost(saved.endpoint.callback_host ?? '');
      setCallbackPort(saved.endpoint.callback_port ?? 0);
      toast.success(t('builder.readyRecipe'));
      invalidateKind('recipe');
      return saved;
    } catch (e) {
      setError(errText(e));
      return null;
    } finally {
      setBusy('');
    }
  };

  const precheck = async () => {
    if (!recipeId) { setError(t('builder.build.recipeRequired')); return; }
    setBusy('check');
    setError('');
    try {
      const res = await checkBuild({
        recipe_id: recipeId, listener_id: listenerId, callback_host: callbackHost.trim(),
        callback_port: callbackPort > 0 ? callbackPort : 0, target_label: targetLabel,
      });
      setCheckResult(res);
      if (res.ok) toast.success(t('builder.build.checkPassed', {
        host: res.callback_host ?? '', port: res.callback_port ?? 0, arch: res.arch ?? '', keyId: res.key_id ?? '',
      }));
      else setError(t('builder.build.checkFailed', { error: res.error ?? '' }));
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  useEffect(() => {
    if (!recipeId || tab !== 'build') return;
    let cancelled = false;
    const timer = setTimeout(() => {
      void (async () => {
        try {
          const res = await checkBuild({
            recipe_id: recipeId, listener_id: listenerId, callback_host: callbackHost.trim(),
            callback_port: callbackPort > 0 ? callbackPort : 0, target_label: targetLabel,
          });
          if (!cancelled && res) setCheckResult(res);
        } catch {
          // Silent live preview; manual precheck surfaces errors.
        }
      })();
    }, 350);
    return () => { cancelled = true; clearTimeout(timer); };
  }, [recipeId, tab, listenerId, callbackHost, callbackPort, targetLabel]);

  const runBuild = async () => {
    if (!recipeId) { setError(t('builder.build.recipeRequired')); return; }
    setBusy('build');
    setError('');
    setBuildResult(null);
    try {
      const res = await buildArtifact({
        recipe_id: recipeId, listener_id: listenerId, callback_host: callbackHost.trim(),
        callback_port: callbackPort > 0 ? callbackPort : 0, target_label: targetLabel.trim() || 'test',
        expires_in_sec: expiresInSec, output_name: recipeOutput.trim(),
      });
      triggerBlobDownload(res.blob, res.filename);
      setBuildResult({
        filename: res.filename, payloadId: res.payloadId, sha256: res.sha256,
        hitTier: res.hitTier, durationMs: res.durationMs, password: res.password,
      });
      toast.success(t('builder.build.success', { filename: res.filename, payloadId: res.payloadId }));
      void qc.invalidateQueries({ queryKey: queryKeys.builder.payloadsAll });
    } catch (e) {
      setError(errText(e));
    } finally {
      void qc.invalidateQueries({ queryKey: queryKeys.builder.buildsAll });
      setBusy('');
    }
  };

  const deleteCurrentRecipe = async () => {
    if (!recipeId) return;
    const ok = await confirm({
      title: t('builder.recipe.deleteTitle'),
      description: t('builder.recipe.deleteConfirm', { name: recipeName }),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    setBusy('del-recipe');
    try {
      await deleteRecipe(recipeId);
      toast.success(t('builder.recipe.deleted'));
      newRecipe();
      invalidateKind('recipe');
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const adoptAiDraft = (kind: ResourceKind, draft: unknown) => {
    if (kind === 'behavior') {
      const cfg = draft as BehaviorProfileConfig;
      behaviorDraftVersionRef.current += 1;
      setBehaviorDraft(prev => ({
        ...prev,
        schema_version: 1,
        custom_source: cfg.custom_source ?? '',
        ...(cfg.files ? { files: cfg.files } : {}),
      }));
    } else if (kind === 'packaging') {
      const cfg = draft as PackagingProfileConfig;
      setPackagingDraft(cfg);
      setPackagingText(prettyJson(cfg));
      setPackagingMode('visual');
    } else if (kind === 'transport') {
      setTransportDraft(draft as TransportProfileConfig);
      setTransportIsBuiltin(false);
    } else if (kind === 'recipe') {
      const r = draft as BuildRecipe;
      setRecipeName(r.name ?? '');
      setRecipeDesc(r.description ?? '');
      if (r.arch === 'x64' || r.arch === 'x86') setRecipeArch(r.arch);
      if (r.output_name) setRecipeOutput(r.output_name);
      if (r.refs) setRecipeRefs({
        behavior: r.refs.behavior ? { id: r.refs.behavior.id, revision: 0, pin: 'latest' } : recipeRefs.behavior,
        packaging: r.refs.packaging ? { id: r.refs.packaging.id, revision: 0, pin: 'latest' } : recipeRefs.packaging,
        transport: r.refs.transport ? { id: r.refs.transport.id, revision: 0, pin: 'latest' } : recipeRefs.transport,
      });
      if (r.endpoint) {
        setListenerId(r.endpoint.listener_id ?? '');
        setCallbackHost(r.endpoint.callback_host ?? '');
        setCallbackPort(r.endpoint.callback_port ?? 0);
      }
    }
  };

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

  // Dirty flags (avoid re-stringifying multi-MB base64 resource blobs on every keystroke)
  const behaviorLoadedKey = useMemo(() => {
    const files = (behaviorLoadedConfig.files ?? []).map(f => ({
      path: f.path,
      content: f.content ?? '',
      sha256: f.sha256 ?? '',
      size: f.size ?? (f.content_base64?.length ?? 0),
    }));
    return canonicalStringify({ ...behaviorLoadedConfig, files });
  }, [behaviorLoadedConfig]);

  const behaviorDirty = useMemo(() => {
    const saved = behaviors.find(b => b.id === behaviorEditId);
    if (!saved) return Boolean(behaviorName.trim());
    if (saved.name !== behaviorName || saved.description !== behaviorDesc) return true;
    const loadedFiles = behaviorLoadedConfig.files ?? [];
    const draftFiles = behaviorDraft.files ?? [];
    if (loadedFiles.length !== draftFiles.length) return true;
    for (let i = 0; i < draftFiles.length; i++) {
      const a = loadedFiles[i]!;
      const b = draftFiles[i]!;
      if (a.path !== b.path || (a.content ?? '') !== (b.content ?? '')) return true;
      if (a.content_base64 !== b.content_base64) return true;
    }
    const files = draftFiles.map(f => ({
      path: f.path,
      content: f.content ?? '',
      sha256: f.sha256 ?? '',
      size: f.size ?? (f.content_base64?.length ?? 0),
    }));
    return behaviorLoadedKey !== canonicalStringify({ ...behaviorDraft, files });
  }, [behaviors, behaviorEditId, behaviorName, behaviorDesc, behaviorLoadedConfig, behaviorLoadedKey, behaviorDraft]);

  const packagingDirty = useMemo(() => {
    const saved = packagings.find(p => p.id === packagingEditId);
    if (!saved) return Boolean(packagingName.trim());
    const curCfg = packagingMode === 'json' ? safeParse<PackagingProfileConfig>(packagingText) : packagingDraft;
    return saved.name !== packagingName || saved.description !== packagingDesc
      || JSON.stringify({ ...DEFAULT_PACKAGING_FALLBACK, ...saved.config }) !== JSON.stringify(curCfg);
  }, [packagings, packagingEditId, packagingName, packagingDesc, packagingMode, packagingText, packagingDraft]);

  const transportDirty = useMemo(() => {
    if (transportIsBuiltin) return false;
    const saved = customTransports.find(tp => tp.id === transportSelectedId);
    if (!saved) return Boolean(transportName.trim());
    return saved.name !== transportName || saved.description !== transportDesc
      || normalizedTransportSignature(saved.config) !== normalizedTransportSignature(transportDraft);
  }, [transportIsBuiltin, customTransports, transportSelectedId, transportName, transportDesc, transportDraft]);

  const recipeDirty = useMemo(() => {
    const saved = recipes.find(r => r.id === recipeId);
    if (!saved) return Boolean(recipeName.trim());
    const savedTransport = saved.refs.transport ?? { id: 'builtin-https-raw@v1', revision: 0, pin: 'latest' as const };
    const curTransport = recipeRefs.transport.id
      ? recipeRefs.transport
      : { id: 'builtin-https-raw@v1', revision: 0, pin: 'latest' as const };
    return saved.name !== recipeName
      || saved.description !== recipeDesc
      || saved.arch !== recipeArch
      || (saved.output_name || 'report.exe') !== recipeOutput
      || (saved.endpoint.listener_id ?? '') !== listenerId
      || (saved.endpoint.callback_host ?? '') !== callbackHost
      || (saved.endpoint.callback_port ?? 0) !== callbackPort
      || refChanged(saved.refs.behavior, recipeRefs.behavior)
      || refChanged(saved.refs.packaging, recipeRefs.packaging)
      || refChanged(savedTransport, curTransport);
  }, [recipes, recipeId, recipeName, recipeDesc, recipeArch, recipeOutput, listenerId, callbackHost, callbackPort, recipeRefs]);

  const headerDirty = useMemo(() => {
    if (headerIsBuiltin) return false;
    if (headerIsNew) {
      return Boolean(headerName.trim() || headerDesc.trim() || headerContent !== DEFAULT_CUSTOM_HEADER_SKELETON);
    }
    const saved = customHeaders.find(h => h.name === headerSelectedName);
    if (!saved) return false;
    return saved.description !== headerDesc || saved.content !== headerContent;
  }, [headerIsBuiltin, headerIsNew, headerName, headerDesc, headerContent, customHeaders, headerSelectedName]);

  useUnsavedChangesGuard({ dirty: behaviorDirty || headerDirty || packagingDirty || transportDirty || recipeDirty });

  // Live Deck preview reflects the PackagingProfile bound to the current Recipe.
  const recipeBehaviorRec = behaviors.find(b => b.id === recipeRefs.behavior.id);
  const recipePackagingRec = packagings.find(p => p.id === recipeRefs.packaging.id);
  const activeRecipePackaging: PackagingProfileConfig = useMemo(
    () => (recipePackagingRec?.config ? { ...DEFAULT_PACKAGING_FALLBACK, ...recipePackagingRec.config } : packagingDraft),
    [recipePackagingRec, packagingDraft],
  );

  const selectedListenerObj = listeners.find(l => l.id === listenerId);
  const endpointReady = Boolean(listenerId || (callbackHost.trim() && callbackPort > 0));
  const endpointDetail = selectedListenerObj
    ? `${selectedListenerObj.name} :${selectedListenerObj.port}`
    : (callbackHost.trim() ? `${callbackHost.trim()}:${callbackPort || 443}` : t('builder.statusPending'));

  const saveRecipeRef = useRef(saveRecipe);
  useEffect(() => { saveRecipeRef.current = saveRecipe; });
  const jumpToProfileRef = useRef(jumpToProfile);
  useEffect(() => { jumpToProfileRef.current = jumpToProfile; });
  const switchTabRef = useRef(switchTab);
  useEffect(() => { switchTabRef.current = switchTab; });

  const readinessItems = useMemo(() => [
    {
      key: 'behavior',
      label: t('builder.readyBehavior'),
      ready: Boolean(recipeRefs.behavior.id),
      detail: recipeBehaviorRec
        ? `${recipeBehaviorRec.name} r${recipeBehaviorRec.revision}`
        : t('builder.statusPending'),
      actionLabel: t('builder.guide.actionCreate'),
      onClick: () => jumpToProfileRef.current('behavior', recipeRefs.behavior.id),
    },
    {
      key: 'packaging',
      label: t('builder.readyPackaging'),
      ready: Boolean(recipeRefs.packaging.id),
      detail: recipePackagingRec
        ? `${recipePackagingRec.name} r${recipePackagingRec.revision}`
        : t('builder.statusPending'),
      actionLabel: t('builder.guide.actionCreate'),
      onClick: () => jumpToProfileRef.current('packaging', recipeRefs.packaging.id),
    },
    {
      key: 'recipe',
      label: t('builder.readyRecipe'),
      ready: Boolean(recipeId),
      dirty: recipeDirty,
      detail: recipeId ? `${recipeName || recipeId} r${recipeRevision ?? 1}` : t('builder.statusPending'),
      actionLabel: t('builder.guide.actionSave'),
      onClick: !recipeId || recipeDirty ? () => { void saveRecipeRef.current(); } : undefined,
    },
    {
      key: 'endpoint',
      label: t('builder.readyEndpoint'),
      ready: endpointReady,
      detail: endpointDetail,
      actionLabel: listeners.length === 0 ? t('builder.guide.goListener') : t('builder.guide.actionSelect'),
      onClick: !endpointReady
        ? () => {
            if (listeners.length === 0) {
              void navigate('/beacon');
            } else {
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
    t, recipeRefs.behavior.id, recipeRefs.packaging.id, recipeBehaviorRec, recipePackagingRec,
    recipeId, recipeDirty, recipeName, recipeRevision, endpointReady, endpointDetail,
    listeners.length, navigate, toolchainQuery.data?.ok,
  ]);

  const missingSteps = useMemo(() => {
    const out: string[] = [];
    if (!recipeRefs.behavior.id) out.push(t('builder.readyBehavior'));
    if (!recipeRefs.packaging.id) out.push(t('builder.readyPackaging'));
    if (!recipeId) out.push(t('builder.readyRecipe'));
    if (!endpointReady) out.push(t('builder.readyEndpoint'));
    if (toolchainQuery.data && !toolchainQuery.data.ok) out.push(t('builder.readyToolchain'));
    return out;
  }, [recipeRefs.behavior.id, recipeRefs.packaging.id, recipeId, endpointReady, toolchainQuery.data, t]);

  const initialListsLoaded = behaviorsQuery.isSuccess && packagingsQuery.isSuccess && recipesQuery.isSuccess;
  const needsOnboarding = initialListsLoaded && (recipes.length === 0 || behaviors.length === 0 || packagings.length === 0);
  const showGuide = guideOverride !== null ? guideOverride : needsOnboarding;

  const activeBuilderAiKind: ResourceKind =
    aiKindOverride ?? (tab === 'packaging' ? 'packaging' : tab === 'transport' ? 'transport' : tab === 'build' ? 'recipe' : 'behavior');

  const openBuilderAi = (kind: ResourceKind) => {
    setAiKindOverride(kind);
    openGlobalAi({ panelTab: 'context', builderKind: kind });
  };

  const adoptAiDraftRef = useRef(adoptAiDraft);
  useEffect(() => { adoptAiDraftRef.current = adoptAiDraft; });
  useEffect(() => { setAiKindOverride(null); }, [tab]);

  const builderAiCtx = useMemo<BuilderAiContextData>(() => ({
    kind: 'builder',
    id: `builder-${activeBuilderAiKind}`,
    resourceKind: activeBuilderAiKind,
    resourceName:
      activeBuilderAiKind === 'behavior' ? behaviorName
        : activeBuilderAiKind === 'packaging' ? packagingName
          : activeBuilderAiKind === 'transport' ? transportName
            : recipeName,
    current:
      activeBuilderAiKind === 'behavior' ? behaviorDraft
        : activeBuilderAiKind === 'packaging' ? packagingDraft
          : activeBuilderAiKind === 'transport' ? transportDraft
            : undefined,
    onAdopt: draft => adoptAiDraftRef.current(activeBuilderAiKind, draft),
    onSelectKind: setAiKindOverride,
  }), [activeBuilderAiKind, behaviorName, packagingName, transportName, recipeName, behaviorDraft, packagingDraft, transportDraft]);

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
        <Card className="mb-5">
          <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-3.5">
            <div className="min-w-0">
              <h3 className="text-sm font-semibold text-ink">{t('builder.guide.title')}</h3>
              <p className="mt-0.5 text-xs text-ink-muted">{t('builder.guide.subtitle')}</p>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                variant="primary"
                loading={busy === 'quick-init'}
                onClick={() => void quickStartInit()}
              >
                <Wand2 className="h-3.5 w-3.5" />
                {t('builder.guide.quickInit')}
              </Button>
              <Button
                size="xs"
                variant="ghost"
                aria-label={t('builder.guide.hide')}
                onClick={() => setGuideOverride(false)}
              >
                <X className="h-3.5 w-3.5" />
                {t('builder.guide.hide')}
              </Button>
            </div>
          </div>
          <div className="grid gap-3 p-4 md:grid-cols-3">
            {([
              {
                num: '01',
                title: t('builder.guide.step1Title'),
                desc: t('builder.guide.step1Desc'),
                done: behaviors.length > 0,
                statusText: behaviors.length > 0 ? t('builder.guide.stepCount', { count: behaviors.length }) : t('builder.guide.stepPending'),
                cta: t('builder.guide.goBehavior'),
                action: 'behavior',
              },
              {
                num: '02',
                title: t('builder.guide.step2Title'),
                desc: t('builder.guide.step2Desc'),
                done: packagings.length > 0,
                statusText: packagings.length > 0 ? t('builder.guide.stepCount', { count: packagings.length }) : t('builder.guide.stepPending'),
                cta: t('builder.guide.goPackaging'),
                action: 'packaging',
              },
              {
                num: '03',
                title: t('builder.guide.step3Title'),
                desc: t('builder.guide.step3Desc'),
                done: recipes.length > 0 && endpointReady,
                statusText: recipes.length > 0 && endpointReady ? t('builder.statusReady') : t('builder.guide.stepPending'),
                cta: listeners.length === 0 ? t('builder.guide.goListener') : t('builder.tab.build'),
                action: 'build',
              },
            ] as const).map(step => (
              <div key={step.num} className="flex flex-col justify-between gap-3 rounded-xl border border-border bg-surface-muted/25 p-3.5">
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-mono text-[11px] font-semibold text-brand-ink">{step.num}</span>
                    <Badge size="sm" tone={step.done ? 'success' : 'neutral'}>
                      {step.done && <CheckCircle2 className="h-3 w-3" />}
                      {step.statusText}
                    </Badge>
                  </div>
                  <p className="mt-2 text-xs font-semibold text-ink">{step.title}</p>
                  <p className="mt-1 text-[11px] leading-relaxed text-ink-muted">{step.desc}</p>
                </div>
                <div>
                  <Button
                    size="xs"
                    variant="secondary"
                    onClick={() => {
                      if (step.action === 'behavior') jumpToProfile('behavior', recipeRefs.behavior.id);
                      else if (step.action === 'packaging') jumpToProfile('packaging', recipeRefs.packaging.id);
                      else if (listeners.length === 0) void navigate('/beacon');
                      else switchTab('build');
                    }}
                  >
                    {step.cta}
                    <ArrowRight className="h-3 w-3" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </Card>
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
            recipeId={recipeId}
            recipeRevision={recipeRevision}
            recipeName={recipeName}
            recipeDesc={recipeDesc}
            recipeArch={recipeArch}
            recipeOutput={recipeOutput}
            recipeRefs={recipeRefs}
            listenerId={listenerId}
            callbackHost={callbackHost}
            callbackPort={callbackPort}
            dirty={recipeDirty}
            busy={busy}
            onSelectRecipe={rec => loadRecipe(rec, false)}
            onNewRecipe={newRecipe}
            onOpenHistory={() => setRevDrawer({ open: true, kind: 'recipe', id: recipeId, name: recipeName })}
            onOpenAi={() => openBuilderAi('recipe')}
            onDeleteRecipe={() => void deleteCurrentRecipe()}
            onNameChange={setRecipeName}
            onDescChange={setRecipeDesc}
            onOutputChange={setRecipeOutput}
            onArchChange={setRecipeArch}
            onListenerChange={setListenerId}
            onCallbackHostChange={setCallbackHost}
            onCallbackPortChange={setCallbackPort}
            onRefsChange={setRecipeRefs}
            onJumpToProfile={jumpToProfile}
            onSaveRecipe={() => void saveRecipe()}
            endpointSectionRef={endpointSectionRef}
          />

          <BuilderLiveDeck
            readiness={readinessItems}
            missingSteps={missingSteps}
            packagingDraft={activeRecipePackaging}
            recipeId={recipeId}
            recipeDirty={recipeDirty}
            targetLabel={targetLabel}
            expiresInSec={expiresInSec}
            checkResult={checkResult}
            buildResult={buildResult}
            keyring={keyringQuery.data}
            busy={busy}
            onTargetLabelChange={setTargetLabel}
            onExpiresInSecChange={setExpiresInSec}
            onPrecheck={() => void precheck()}
            onRunBuild={() => void runBuild()}
            onOpenKeyring={() => setKeyringOpen(true)}
          />
        </div>
      )}

      {tab === 'behavior' && (
        <BuilderBehaviorTab
          behaviors={behaviors}
          editId={behaviorEditId}
          revision={behaviorRevision}
          name={behaviorName}
          desc={behaviorDesc}
          draft={behaviorDraft}
          dirty={behaviorDirty}
          busy={busy}
          builtinHeaders={builtinHeaders}
          customHeaders={customHeaders}
          onOpenHeaders={jumpToHeader}
          onSelectProfile={rec => openBehavior(rec)}
          onOpenHistory={() => setRevDrawer({ open: true, kind: 'behavior', id: behaviorEditId, name: behaviorName })}
          onOpenAi={() => openBuilderAi('behavior')}
          onDelete={() => void removeProfile('behavior', behaviorEditId, behaviorName)}
          onNameChange={setBehaviorName}
          onDescChange={setBehaviorDesc}
          onDraftChange={cfg => {
            behaviorDraftVersionRef.current += 1;
            setBehaviorDraft(cfg);
          }}
          onSave={() => void saveBehavior()}
        />
      )}

      {tab === 'headers' && (
        <BuilderHeadersTab
          builtinHeaders={builtinHeaders}
          customHeaders={customHeaders}
          selectedName={headerSelectedName}
          isBuiltinView={headerIsBuiltin}
          isNew={headerIsNew}
          name={headerName}
          desc={headerDesc}
          content={headerContent}
          dirty={headerDirty}
          busy={busy}
          onSelectHeader={selectHeaderInTab}
          onNewHeader={newCustomHeader}
          onNameChange={setHeaderName}
          onDescChange={setHeaderDesc}
          onContentChange={setHeaderContent}
          onSave={() => void saveHeader()}
          onDelete={() => void removeHeader()}
        />
      )}

      {tab === 'packaging' && (
        <BuilderPackagingTab
          packagings={packagings}
          attachments={attachments}
          catalog={catalog}
          schema={schemaPackaging.data}
          mode={packagingMode}
          editId={packagingEditId}
          revision={packagingRevision}
          name={packagingName}
          desc={packagingDesc}
          draft={packagingDraft}
          text={packagingText}
          dirty={packagingDirty}
          busy={busy}
          onSelectProfile={rec => openPackaging(rec)}
          onOpenHistory={() => setRevDrawer({ open: true, kind: 'packaging', id: packagingEditId, name: packagingName })}
          onOpenAi={() => openBuilderAi('packaging')}
          onDelete={() => void removeProfile('packaging', packagingEditId, packagingName)}
          onNameChange={setPackagingName}
          onDescChange={setPackagingDesc}
          onModeChange={mode => {
            if (mode === packagingMode) return;
            if (mode === 'json') {
              setPackagingText(prettyJson(packagingDraft));
              setPackagingMode('json');
            } else {
              const parsed = safeParse<unknown>(packagingText);
              if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
                setError(t('builder.packagingVisualInvalid'));
                return;
              }
              const obj = parsed as Record<string, unknown>;
              if (obj.metadata !== undefined && (!obj.metadata || typeof obj.metadata !== 'object' || Array.isArray(obj.metadata))) {
                setError(t('builder.packagingVisualInvalid'));
                return;
              }
              const delivery = obj.delivery;
              if (!delivery || typeof delivery !== 'object' || Array.isArray(delivery)) {
                setError(t('builder.packagingVisualInvalid'));
                return;
              }
              const nodes = (delivery as Record<string, unknown>).nodes;
              if (
                !Array.isArray(nodes)
                || nodes.length === 0
                || nodes.some(n => !n || typeof n !== 'object' || Array.isArray(n) || typeof (n as Record<string, unknown>).id !== 'string' || typeof (n as Record<string, unknown>).type !== 'string')
              ) {
                setError(t('builder.packagingVisualInvalid'));
                return;
              }
              const schemaErrs = schemaValidationErrors(schemaPackaging.data, parsed);
              if (schemaErrs.length > 0) {
                setError(schemaErrs[0] ?? t('builder.packagingVisualInvalid'));
                return;
              }
              setError('');
              setPackagingDraft(parsed as PackagingProfileConfig);
              setPackagingMode('visual');
            }
          }}
          onDraftChange={setPackagingDraft}
          onTextChange={setPackagingText}
          onSave={() => void savePackaging()}
        />
      )}

      {tab === 'transport' && (
        <BuilderTransportTab
          allTransports={allTransports}
          customTransports={customTransports}
          selectedId={transportSelectedId}
          isBuiltinView={transportIsBuiltin}
          revision={transportRevision}
          name={transportName}
          desc={transportDesc}
          draft={transportDraft}
          dirty={transportDirty}
          schema={schemaTransport.data}
          busy={busy}
          onSelectTransport={selectTransportInTab}
          onNewTransport={newCustomTransport}
          onOpenHistory={() => setRevDrawer({ open: true, kind: 'transport', id: transportSelectedId, name: transportName })}
          onOpenAi={() => openBuilderAi('transport')}
          onDelete={() => void removeProfile('transport', transportSelectedId, transportName)}
          onNameChange={setTransportName}
          onDescChange={setTransportDesc}
          onDraftChange={setTransportDraft}
          onInvalidJsonChange={setTransportInlineInvalid}
          onSave={() => void saveTransport()}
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
          if (revDrawer.kind === 'behavior') {
            openBehavior(restored as ProfileRecord<BehaviorProfileConfig>);
          } else if (revDrawer.kind === 'packaging') {
            openPackaging(restored as ProfileRecord<PackagingProfileConfig>);
          } else if (revDrawer.kind === 'transport') {
            const rec = restored as ProfileRecord<TransportProfileConfig>;
            setTransportInlineInvalid(false);
            setTransportSelectedId(rec.id);
            setTransportIsBuiltin(false);
            setTransportRevision(rec.revision);
            setTransportName(rec.name);
            setTransportDesc(rec.description);
            setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...rec.config });
          } else if (revDrawer.kind === 'recipe') {
            loadRecipe(restored as BuildRecipe, false);
          }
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
