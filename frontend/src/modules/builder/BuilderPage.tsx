import { useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { KeyRound, RefreshCw } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, CopyButton, PageContainer, PageHeader, PageTabs,
  Popover, PopoverContent, PopoverTrigger, useConfirm,
} from '@/design-system';
import {
  buildArtifact, checkBuild, checkMingw, createProfile, createRecipe, deleteProfile,
  deleteRecipe, getBuilderCatalog, getBuilderDefaults, getBuilderSchema, listKeyring,
  listProfiles, listRecipes, updateProfile, updateRecipe,
  type BehaviorProfileConfig, type BuildCheckResponse, type BuildRecipe,
  type PackagingProfileConfig, type ProfileKind, type ProfileRecord, type ResourceKind,
  type SaveRecipeRequest, type TransportProfileConfig, type TransportPreset,
} from '@/api/builder';
import { triggerBlobDownload } from '@/api/client';
import { listListeners } from '@/api/beacon';
import { listAttachments } from '@/api/content';
import { queryKeys } from '@/api/queryKeys';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { useT } from '@/i18n';
import { AiDraftModal } from './AiDraftModal';
import { BuilderBehaviorTab } from './BuilderBehaviorTab';
import { BuilderHistoryTab } from './BuilderHistoryTab';
import { BuilderKeyringModal } from './BuilderKeyringModal';
import { BuilderLiveDeck } from './BuilderLiveDeck';
import { BuilderPackagingTab } from './BuilderPackagingTab';
import { BuilderPayloadsTab } from './BuilderPayloadsTab';
import { BuilderPeToolsTab } from './BuilderPeToolsTab';
import {
  BuilderRecipePanel, type BuildResultSummary, type RecipeRefsDraft, type TransportOption,
} from './BuilderRecipePanel';
import { BuilderTransportTab } from './BuilderTransportTab';
import { RevisionDrawer } from './RevisionDrawer';
import {
  DEFAULT_BEHAVIOR_FALLBACK, DEFAULT_PACKAGING_FALLBACK, DEFAULT_TRANSPORT_FALLBACK,
  missingRequiredFields, schemaValidationErrors, parseBuilderTab, prettyJson,
  type BuilderEditorMode, type BuilderTab,
} from './builderShared';

function safeParse<T>(text: string): T | null {
  try { return JSON.parse(text) as T; } catch { return null; }
}

function defaultRefs(): RecipeRefsDraft {
  return {
    behavior: { id: '', revision: 0, pin: 'pinned' },
    packaging: { id: '', revision: 0, pin: 'pinned' },
    transport: { id: 'builtin-https-raw@v1', revision: 1, pin: 'pinned' },
  };
}

function builtinTransportId(codec: string): string {
  if (codec === 'json_b64') return 'builtin-https-json@v1';
  if (codec === 'form_b64') return 'builtin-https-form@v1';
  return 'builtin-https-raw@v1';
}

export function BuilderPage() {
  const { t } = useT();
  const { confirm } = useConfirm();
  const qc = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();

  const [tab, setTab] = useState<BuilderTab>(() => parseBuilderTab(searchParams.get('tab')));
  const [q] = useState(() => searchParams.get('q') ?? '');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState('');
  const errText = (e: unknown): string => (e instanceof Error ? e.message : t('builder.opFailed'));

  const catalogQuery = useQuery({ queryKey: ['builder', 'catalog'], queryFn: getBuilderCatalog, staleTime: 60_000 });
  const defaultsQuery = useQuery({ queryKey: ['builder', 'defaults'], queryFn: getBuilderDefaults, staleTime: 60_000 });
  const toolchainQuery = useQuery({ queryKey: queryKeys.builder.mingw, queryFn: checkMingw, staleTime: 30_000, retry: 0 });
  const schemaBehavior = useQuery({ queryKey: ['builder', 'schema', 'behavior'], queryFn: () => getBuilderSchema('behavior'), staleTime: 60_000 });
  const schemaPackaging = useQuery({ queryKey: ['builder', 'schema', 'packaging'], queryFn: () => getBuilderSchema('packaging'), staleTime: 60_000 });
  const schemaTransport = useQuery({ queryKey: ['builder', 'schema', 'transport'], queryFn: () => getBuilderSchema('transport'), staleTime: 60_000 });
  const schemaRecipe = useQuery({ queryKey: ['builder', 'schema', 'recipe'], queryFn: () => getBuilderSchema('recipe'), staleTime: 60_000 });

  const behaviorsQuery = useQuery({
    queryKey: ['builder', 'profiles', 'behavior', q],
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listProfiles<BehaviorProfileConfig>('behavior', p, ps, q), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
  });
  const packagingsQuery = useQuery({
    queryKey: ['builder', 'profiles', 'packaging', q],
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listProfiles<PackagingProfileConfig>('packaging', p, ps, q), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
  });
  const transportsQuery = useQuery({
    queryKey: ['builder', 'profiles', 'transport', q],
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listProfiles<TransportProfileConfig>('transport', p, ps, q), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
  });
  const recipesQuery = useQuery({
    queryKey: ['builder', 'recipes'],
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listRecipes(p, ps, ''), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
  });
  const listenersQuery = useQuery({
    queryKey: ['builder', 'listeners'],
    queryFn: async () => {
      const data = await fetchAllPages((p, ps) => listListeners(p, ps, ''), { pageSize: 100 });
      return { data, total: data.length, page: 1, page_size: data.length };
    },
    staleTime: 30_000,
  });
  const keyringQuery = useQuery({ queryKey: ['builder', 'keyring'], queryFn: listKeyring, staleTime: 15_000 });
  const attachmentsQuery = useQuery({
    queryKey: queryKeys.attachments.picker,
    queryFn: () => listAttachments(1, 200, ''),
    staleTime: 60_000,
  });

  const catalog = catalogQuery.data;
  const behaviors = useMemo(() => behaviorsQuery.data?.data ?? [], [behaviorsQuery.data]);
  const packagings = useMemo(() => packagingsQuery.data?.data ?? [], [packagingsQuery.data]);
  const transports = useMemo(() => transportsQuery.data?.data ?? [], [transportsQuery.data]);
  const customTransports = useMemo(() => transports.filter(tp => !tp.builtin), [transports]);
  const recipes = useMemo(() => recipesQuery.data?.data ?? [], [recipesQuery.data]);
  const listeners = useMemo(() => listenersQuery.data?.data ?? [], [listenersQuery.data]);
  const attachments = useMemo(() => attachmentsQuery.data?.data ?? [], [attachmentsQuery.data]);
  const builtinTransports: TransportPreset[] = useMemo(
    () => catalog?.builtin_transports ?? defaultsQuery.data?.builtin_transports ?? [],
    [catalog, defaultsQuery.data],
  );

  const allTransports = useMemo<TransportOption[]>(() => {
    const options: TransportOption[] = [];
    const seen = new Set<string>();
    for (const bt of builtinTransports) {
      const id = builtinTransportId(bt.codec);
      if (seen.has(id)) continue;
      seen.add(id);
      options.push({ id, name: `内置默认 HTTPS · ${bt.codec}`, revision: 1, builtin: true, codec: bt.codec });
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
  }, [builtinTransports, transports]);

  const switchTab = (next: BuilderTab) => {
    setTab(next);
    const sp = new URLSearchParams(searchParams);
    if (next === 'build') sp.delete('tab'); else sp.set('tab', next);
    setSearchParams(sp, { replace: true });
  };

  const refresh = () => {
    void qc.invalidateQueries({ queryKey: queryKeys.builder.all });
    setError('');
  };

  // ---- Tab: Behavior ----
  const [behaviorEditId, setBehaviorEditId] = useState('');
  const [behaviorRevision, setBehaviorRevision] = useState<number | undefined>(undefined);
  const [behaviorName, setBehaviorName] = useState('');
  const [behaviorDesc, setBehaviorDesc] = useState('');
  const [behaviorDraft, setBehaviorDraft] = useState<BehaviorProfileConfig>(DEFAULT_BEHAVIOR_FALLBACK);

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
  const [aiState, setAiState] = useState<{ open: boolean; kind: ResourceKind }>({ open: false, kind: 'behavior' });
  const [keyringOpen, setKeyringOpen] = useState(false);

  const openBehavior = (rec?: ProfileRecord<BehaviorProfileConfig>) => {
    setBehaviorEditId(rec?.id ?? '');
    setBehaviorRevision(rec?.revision);
    setBehaviorName(rec?.name ?? '');
    setBehaviorDesc(rec?.description ?? '');
    setBehaviorDraft(rec?.config ?? DEFAULT_BEHAVIOR_FALLBACK);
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

  useEffect(() => {
    const paramTab = parseBuilderTab(searchParams.get('tab'));
    setTab(prev => (prev === paramTab ? prev : paramTab));
  }, [searchParams]);

  // Seed initial editors cleanly once list queries settle.
  const behaviorSeededRef = useRef(false);
  useEffect(() => {
    if (behaviorSeededRef.current || !behaviorsQuery.isSuccess) return;
    behaviorSeededRef.current = true;
    openBehavior(behaviors[0]);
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
      behavior: recipe.refs.behavior,
      packaging: recipe.refs.packaging,
      transport: recipe.refs.transport ?? { id: 'builtin-https-raw@v1', revision: 1, pin: 'pinned' },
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
      behavior: firstBeh ? { id: firstBeh.id, revision: firstBeh.revision, pin: 'pinned' } : { id: '', revision: 0, pin: 'pinned' },
      packaging: firstPkg ? { id: firstPkg.id, revision: firstPkg.revision, pin: 'pinned' } : { id: '', revision: 0, pin: 'pinned' },
      transport: { id: 'builtin-https-raw@v1', revision: 1, pin: 'pinned' },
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
      if (!behaviorName.trim()) throw new Error(t('builder.v4.nameRequired'));
      const src = behaviorDraft.custom_source ?? '';
      if (!src.trim()) throw new Error(t('builder.v4.cppEmptyError'));
      const cfg: BehaviorProfileConfig = {
        schema_version: 4,
        source_mode: 'custom',
        custom_source: src,
        modules: [],
        actions: [],
        runtime: {},
      };
      const missing = missingRequiredFields(schemaBehavior.data, cfg);
      if (missing.length) throw new Error(t('builder.v4.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaBehavior.data, cfg);
      if (schemaErrors.length) throw new Error(schemaErrors[0]);
      const body = {
        name: behaviorName.trim(), description: behaviorDesc.trim(), config: cfg,
        ...(behaviorEditId && behaviorRevision !== undefined ? { expected_revision: behaviorRevision } : {}),
      };
      const saved = behaviorEditId
        ? await updateProfile<BehaviorProfileConfig>('behavior', behaviorEditId, body)
        : await createProfile<BehaviorProfileConfig>('behavior', body);
      setBehaviorEditId(saved.id);
      setBehaviorRevision(saved.revision);
      setBehaviorDraft(saved.config);
      // Fill empty recipe reference automatically; never silently overwrite an existing pinned ref.
      setRecipeRefs(prev => (!prev.behavior.id
        ? { ...prev, behavior: { id: saved.id, revision: saved.revision, pin: 'pinned' } }
        : prev));
      toast.success(t('builder.profile.saved', { kind: t('builder.tab.behavior') }));
      refresh();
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
      if (!packagingName.trim()) throw new Error(t('builder.v4.nameRequired'));
      const cfg = packagingMode === 'json' ? safeParse<PackagingProfileConfig>(packagingText) : packagingDraft;
      if (!cfg) throw new Error(t('builder.v4.jsonInvalid'));
      const missing = missingRequiredFields(schemaPackaging.data, cfg);
      if (missing.length) throw new Error(t('builder.v4.requiredMissing', { fields: missing.join(', ') }));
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
        ? { ...prev, packaging: { id: saved.id, revision: saved.revision, pin: 'pinned' } }
        : prev));
      toast.success(t('builder.profile.saved', { kind: t('builder.tab.packaging') }));
      refresh();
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
      if (!transportName.trim()) throw new Error(t('builder.v4.nameRequired'));
      if (transportInlineInvalid) throw new Error(t('builder.v4.inlineJsonInvalid'));
      const missing = missingRequiredFields(schemaTransport.data, transportDraft);
      if (missing.length) throw new Error(t('builder.v4.requiredMissing', { fields: missing.join(', ') }));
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
      setTransportDraft(saved.config);
      toast.success(t('builder.v4.transportSaved'));
      refresh();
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
      refresh();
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
      if (!recipeName.trim()) throw new Error(t('builder.v4.nameRequired'));
      const body: SaveRecipeRequest = {
        name: recipeName.trim(), description: recipeDesc.trim(), arch: recipeArch,
        refs: {
          behavior: { id: recipeRefs.behavior.id, revision: recipeRefs.behavior.pin === 'latest' ? 0 : recipeRefs.behavior.revision, pin: recipeRefs.behavior.pin },
          packaging: { id: recipeRefs.packaging.id, revision: recipeRefs.packaging.pin === 'latest' ? 0 : recipeRefs.packaging.revision, pin: recipeRefs.packaging.pin },
          ...(recipeRefs.transport.id ? { transport: { id: recipeRefs.transport.id, revision: recipeRefs.transport.pin === 'latest' ? 0 : recipeRefs.transport.revision, pin: recipeRefs.transport.pin } } : {}),
        },
        endpoint: { listener_id: listenerId, callback_host: callbackHost.trim(), callback_port: callbackPort > 0 ? callbackPort : 0 },
        output_name: recipeOutput.trim() || 'report.exe',
        ...(recipeId && recipeRevision !== undefined ? { expected_revision: recipeRevision } : {}),
      };
      const missing = missingRequiredFields(schemaRecipe.data, body);
      if (missing.length) throw new Error(t('builder.v4.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaRecipe.data, body);
      if (schemaErrors.length) throw new Error(schemaErrors[0]);
      const saved = recipeId
        ? await updateRecipe(recipeId, body)
        : await createRecipe(body);
      setRecipeId(saved.id);
      setRecipeRevision(saved.revision);
      setRecipeName(saved.name);
      setRecipeDesc(saved.description);
      toast.success(t('builder.v4.recipeSaved'));
      refresh();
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
    } catch (e) {
      setError(errText(e));
    } finally {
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
      refresh();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const adoptAiDraft = (kind: ResourceKind, draft: unknown) => {
    if (kind === 'behavior') {
      const cfg = draft as BehaviorProfileConfig;
      setBehaviorDraft(cfg);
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
        behavior: r.refs.behavior ?? recipeRefs.behavior,
        packaging: r.refs.packaging ?? recipeRefs.packaging,
        transport: r.refs.transport ?? recipeRefs.transport,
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

  // Dirty flags
  const behaviorDirty = useMemo(() => {
    const saved = behaviors.find(b => b.id === behaviorEditId);
    if (!saved) return Boolean(behaviorName.trim());
    return saved.name !== behaviorName || saved.description !== behaviorDesc
      || JSON.stringify(saved.config) !== JSON.stringify(behaviorDraft);
  }, [behaviors, behaviorEditId, behaviorName, behaviorDesc, behaviorDraft]);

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
      || JSON.stringify({ ...DEFAULT_TRANSPORT_FALLBACK, ...saved.config }) !== JSON.stringify(transportDraft);
  }, [transportIsBuiltin, customTransports, transportSelectedId, transportName, transportDesc, transportDraft]);

  const recipeDirty = useMemo(() => {
    const saved = recipes.find(r => r.id === recipeId);
    if (!saved) return Boolean(recipeName.trim());
    return saved.name !== recipeName
      || saved.description !== recipeDesc
      || saved.arch !== recipeArch
      || (saved.output_name || 'report.exe') !== recipeOutput
      || (saved.endpoint.listener_id ?? '') !== listenerId
      || (saved.endpoint.callback_host ?? '') !== callbackHost
      || (saved.endpoint.callback_port ?? 0) !== callbackPort
      || JSON.stringify(saved.refs.behavior) !== JSON.stringify(recipeRefs.behavior)
      || JSON.stringify(saved.refs.packaging) !== JSON.stringify(recipeRefs.packaging)
      || (saved.refs.transport?.id ?? 'builtin-https-raw@v1') !== (recipeRefs.transport.id || 'builtin-https-raw@v1');
  }, [recipes, recipeId, recipeName, recipeDesc, recipeArch, recipeOutput, listenerId, callbackHost, callbackPort, recipeRefs]);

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
    : (callbackHost.trim() ? `${callbackHost.trim()}:${callbackPort || 443}` : t('builder.v4.statusPending'));

  const readinessItems = [
    {
      key: 'behavior',
      label: t('builder.v4.readyBehavior'),
      ready: Boolean(recipeRefs.behavior.id),
      detail: recipeBehaviorRec
        ? `${recipeBehaviorRec.name} r${recipeRefs.behavior.revision || recipeBehaviorRec.revision}`
        : t('builder.v4.statusPending'),
      onClick: () => jumpToProfile('behavior', recipeRefs.behavior.id),
    },
    {
      key: 'packaging',
      label: t('builder.v4.readyPackaging'),
      ready: Boolean(recipeRefs.packaging.id),
      detail: recipePackagingRec
        ? `${recipePackagingRec.name} r${recipeRefs.packaging.revision || recipePackagingRec.revision}`
        : t('builder.v4.statusPending'),
      onClick: () => jumpToProfile('packaging', recipeRefs.packaging.id),
    },
    {
      key: 'recipe',
      label: t('builder.v4.readyRecipe'),
      ready: Boolean(recipeId),
      dirty: recipeDirty,
      detail: recipeId ? `${recipeName || recipeId} r${recipeRevision ?? 1}` : t('builder.v4.statusPending'),
    },
    {
      key: 'endpoint',
      label: t('builder.v4.readyEndpoint'),
      ready: endpointReady,
      detail: endpointDetail,
    },
    {
      key: 'toolchain',
      label: t('builder.v4.readyToolchain'),
      ready: Boolean(toolchainQuery.data?.ok),
      detail: toolchainQuery.data?.ok ? t('builder.v4.statusReady') : t('builder.mingwUnavailable'),
    },
  ];

  return (
    <PageContainer variant="full" className="max-w-[1480px]">
      <PageHeader
        layout="responsive"
        title={t('builder.title')}
        description={t('builder.subtitle')}
        badge={toolchainBadge}
        actions={(
          <>
            {keyringQuery.data && (
              <Button size="sm" variant="secondary" onClick={() => setKeyringOpen(true)}>
                <KeyRound className="h-3.5 w-3.5" />
                {t('builder.v4.keyringManage')}
              </Button>
            )}
            <Button size="sm" variant="secondary" loading={recipesQuery.isFetching} onClick={refresh}>
              {!recipesQuery.isFetching && <RefreshCw className="h-3.5 w-3.5" />}
              {t('builder.refresh')}
            </Button>
          </>
        )}
      />

      {error && <div className="mb-4"><Alert tone="danger" title={error} /></div>}

      <PageTabs
        value={tab}
        onValueChange={v => switchTab(v as BuilderTab)}
        className="mb-5"
        items={[
          { value: 'build', label: t('builder.tab.build'), count: recipes.length },
          { value: 'behavior', label: t('builder.tab.behavior'), count: behaviors.length },
          { value: 'packaging', label: t('builder.tab.packaging'), count: packagings.length },
          { value: 'transport', label: t('builder.tab.transport'), count: allTransports.length },
          { value: 'history', label: t('builder.tab.history') },
          { value: 'payloads', label: t('builder.tab.payloads') },
          { value: 'petools', label: t('builder.tab.petools') },
        ]}
      />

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
            onOpenAi={() => setAiState({ open: true, kind: 'recipe' })}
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
          />

          <BuilderLiveDeck
            readiness={readinessItems}
            packagingDraft={activeRecipePackaging}
            recipeId={recipeId}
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
          onSelectProfile={rec => openBehavior(rec)}
          onOpenHistory={() => setRevDrawer({ open: true, kind: 'behavior', id: behaviorEditId, name: behaviorName })}
          onOpenAi={() => setAiState({ open: true, kind: 'behavior' })}
          onDelete={() => void removeProfile('behavior', behaviorEditId, behaviorName)}
          onNameChange={setBehaviorName}
          onDescChange={setBehaviorDesc}
          onDraftChange={setBehaviorDraft}
          onSave={() => void saveBehavior()}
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
          onOpenAi={() => setAiState({ open: true, kind: 'packaging' })}
          onDelete={() => void removeProfile('packaging', packagingEditId, packagingName)}
          onNameChange={setPackagingName}
          onDescChange={setPackagingDesc}
          onModeChange={mode => {
            if (mode === packagingMode) return;
            if (mode === 'json') {
              setPackagingText(prettyJson(packagingDraft));
              setPackagingMode('json');
            } else {
              const parsed = safeParse<PackagingProfileConfig>(packagingText);
              if (!parsed) { setError(t('builder.v4.jsonInvalid')); return; }
              setPackagingDraft(parsed);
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
          onOpenAi={() => setAiState({ open: true, kind: 'transport' })}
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
      {tab === 'petools' && <BuilderPeToolsTab onError={setError} />}

      <RevisionDrawer
        open={revDrawer.open}
        onOpenChange={open => setRevDrawer(prev => ({ ...prev, open }))}
        kind={revDrawer.kind}
        resourceId={revDrawer.id}
        resourceName={revDrawer.name}
        onRestored={refresh}
      />
      <AiDraftModal
        open={aiState.open}
        onOpenChange={open => setAiState(prev => ({ ...prev, open }))}
        kind={aiState.kind}
        current={
          aiState.kind === 'behavior' ? behaviorDraft
            : aiState.kind === 'packaging' ? packagingDraft
              : aiState.kind === 'transport' ? transportDraft
                : undefined
        }
        onAdopt={draft => adoptAiDraft(aiState.kind, draft)}
      />
      <BuilderKeyringModal
        open={keyringOpen}
        onOpenChange={setKeyringOpen}
        keyring={keyringQuery.data}
        onChanged={refresh}
      />
    </PageContainer>
  );
}
