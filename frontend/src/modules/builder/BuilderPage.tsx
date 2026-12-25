import { useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronsDownUp, ChevronsUpDown, KeyRound, RefreshCw } from 'lucide-react';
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
import { cn } from '@/lib/cn';
import { AiDraftModal } from './AiDraftModal';
import { BuilderHistoryTab } from './BuilderHistoryTab';
import { BuilderKeyringModal } from './BuilderKeyringModal';
import { BuilderLiveDeck } from './BuilderLiveDeck';
import { BuilderPayloadsTab } from './BuilderPayloadsTab';
import { BuilderPeToolsTab } from './BuilderPeToolsTab';
import { BuilderStepBehaviorCard, type BuilderEditorMode } from './BuilderStepBehaviorCard';
import { BuilderStepPackagingCard } from './BuilderStepPackagingCard';
import {
  BuilderStepRecipeCard, type BuildResultSummary, type RecipeRefsDraft,
} from './BuilderStepRecipeCard';
import { RevisionDrawer } from './RevisionDrawer';
import {
  DEFAULT_BEHAVIOR_FALLBACK, DEFAULT_PACKAGING_FALLBACK, DEFAULT_TRANSPORT_FALLBACK,
  missingRequiredFields, schemaValidationErrors, parseBuilderTab, prettyJson, type BuilderTab,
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
  const recipes = useMemo(() => recipesQuery.data?.data ?? [], [recipesQuery.data]);
  const listeners = useMemo(() => listenersQuery.data?.data ?? [], [listenersQuery.data]);
  const attachments = useMemo(() => attachmentsQuery.data?.data ?? [], [attachmentsQuery.data]);
  const builtinTransports: TransportPreset[] = useMemo(
    () => catalog?.builtin_transports ?? defaultsQuery.data?.builtin_transports ?? [],
    [catalog, defaultsQuery.data],
  );

  const refresh = () => {
    void qc.invalidateQueries({ queryKey: queryKeys.builder.all });
    setError('');
  };

  // ---- Step 1: Behavior ----
  const [behaviorMode, setBehaviorMode] = useState<BuilderEditorMode>('visual');
  const [behaviorEditId, setBehaviorEditId] = useState('');
  const [behaviorRevision, setBehaviorRevision] = useState<number | undefined>(undefined);
  const [behaviorName, setBehaviorName] = useState('');
  const [behaviorDesc, setBehaviorDesc] = useState('');
  const [behaviorDraft, setBehaviorDraft] = useState<BehaviorProfileConfig>(DEFAULT_BEHAVIOR_FALLBACK);
  const [behaviorText, setBehaviorText] = useState(() => prettyJson(DEFAULT_BEHAVIOR_FALLBACK));
  const [behaviorInlineInvalid, setBehaviorInlineInvalid] = useState(false);

  // ---- Step 2: Packaging + Transport ----
  const [packagingMode, setPackagingMode] = useState<BuilderEditorMode>('visual');
  const [packagingEditId, setPackagingEditId] = useState('');
  const [packagingRevision, setPackagingRevision] = useState<number | undefined>(undefined);
  const [packagingName, setPackagingName] = useState('');
  const [packagingDesc, setPackagingDesc] = useState('');
  const [packagingDraft, setPackagingDraft] = useState<PackagingProfileConfig>(DEFAULT_PACKAGING_FALLBACK);
  const [packagingText, setPackagingText] = useState(() => prettyJson(DEFAULT_PACKAGING_FALLBACK));

  const [transportEditId, setTransportEditId] = useState('');
  const [transportRevision, setTransportRevision] = useState<number | undefined>(undefined);
  const [transportName, setTransportName] = useState('');
  const [transportDesc, setTransportDesc] = useState('');
  const [transportDraft, setTransportDraft] = useState<TransportProfileConfig>(DEFAULT_TRANSPORT_FALLBACK);
  const [transportCustomize, setTransportCustomize] = useState(false);
  const [transportInlineInvalid, setTransportInlineInvalid] = useState(false);

  // ---- Step 3: Recipe / build plan ----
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

  // ---- Modal / drawer / layout state ----
  const [revDrawer, setRevDrawer] = useState<{ open: boolean; kind: ResourceKind; id: string; name: string }>({
    open: false, kind: 'behavior', id: '', name: '',
  });
  const [aiState, setAiState] = useState<{ open: boolean; kind: ResourceKind }>({ open: false, kind: 'behavior' });
  const [keyringOpen, setKeyringOpen] = useState(false);
  const [collapsedSteps, setCollapsedSteps] = useState<{ 1: boolean; 2: boolean; 3: boolean }>({ 1: false, 2: false, 3: false });

  const openBehavior = (rec?: ProfileRecord<BehaviorProfileConfig>, syncRef = true) => {
    setBehaviorMode('visual');
    setBehaviorInlineInvalid(false);
    setBehaviorEditId(rec?.id ?? '');
    setBehaviorRevision(rec?.revision);
    setBehaviorName(rec?.name ?? '');
    setBehaviorDesc(rec?.description ?? '');
    const cfg = rec?.config ?? defaultsQuery.data?.behavior_profile ?? DEFAULT_BEHAVIOR_FALLBACK;
    setBehaviorDraft(cfg);
    setBehaviorText(prettyJson(cfg));
    if (rec && syncRef) {
      setRecipeRefs(prev => {
        const next = { ...prev, behavior: { id: rec.id, revision: rec.revision, pin: prev.behavior.id === rec.id ? prev.behavior.pin : 'pinned' } };
        return next;
      });
    }
  };

  const openPackaging = (rec?: ProfileRecord<PackagingProfileConfig>, syncRef = true) => {
    setPackagingMode('visual');
    setPackagingEditId(rec?.id ?? '');
    setPackagingRevision(rec?.revision);
    setPackagingName(rec?.name ?? '');
    setPackagingDesc(rec?.description ?? '');
    const cfg = rec?.config ?? defaultsQuery.data?.packaging_profile ?? DEFAULT_PACKAGING_FALLBACK;
    const normalized: PackagingProfileConfig = { ...DEFAULT_PACKAGING_FALLBACK, ...cfg };
    setPackagingDraft(normalized);
    setPackagingText(prettyJson(normalized));
    if (rec && syncRef) {
      setRecipeRefs(prev => ({ ...prev, packaging: { id: rec.id, revision: rec.revision, pin: prev.packaging.id === rec.id ? prev.packaging.pin : 'pinned' } }));
    }
  };

  const openTransport = (rec?: ProfileRecord<TransportProfileConfig>, preset?: TransportPreset) => {
    setTransportEditId(rec?.id ?? '');
    setTransportRevision(undefined);
    setTransportInlineInvalid(false);
    if (rec) setTransportRevision(rec.revision);
    setTransportName(rec?.name ?? (preset ? `${preset.codec} 传输` : ''));
    setTransportDesc(rec?.description ?? '');
    const cfg = rec?.config ?? preset ?? defaultsQuery.data?.transport_profile ?? DEFAULT_TRANSPORT_FALLBACK;
    setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...cfg } as TransportProfileConfig);
    setTransportCustomize(true);
  };

  useEffect(() => {
    const paramTab = parseBuilderTab(searchParams.get('tab'));
    setTab(prev => (prev === paramTab ? prev : paramTab));
  }, [searchParams]);

  useEffect(() => {
    if (!defaultsQuery.data) return;
    if (!behaviorEditId && !behaviorName && behaviors.length === 0) {
      openBehavior();
    }
    if (!packagingEditId && !packagingName && packagings.length === 0) {
      openPackaging();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [defaultsQuery.data, behaviors.length, packagings.length]);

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
    const behavior = behaviors.find(p => p.id === recipe.refs.behavior.id);
    if (behavior) openBehavior(behavior, false);
    const packaging = packagings.find(p => p.id === recipe.refs.packaging.id);
    if (packaging) openPackaging(packaging, false);
    const transport = transports.find(p => p.id === recipe.refs.transport?.id);
    if (transport && !transport.builtin) {
      openTransport(transport);
    } else if (transport) {
      setTransportEditId('');
      setTransportRevision(undefined);
      setTransportCustomize(false);
      setTransportInlineInvalid(false);
      setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...transport.config, builtin: true });
    }
  };

  useEffect(() => {
    if (!recipeId && recipes.length > 0 && !recipeName) {
      loadRecipe(recipes[0]!, true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [recipes, behaviors, packagings, transports]);

  const newRecipe = () => {
    deepLinkListenerRef.current = '';
    setRecipeId('');
    setRecipeRevision(undefined);
    setRecipeName('');
    setRecipeDesc('');
    setRecipeArch('x64');
    setRecipeOutput('report.exe');
    setRecipeRefs({
      behavior: behaviorEditId ? { id: behaviorEditId, revision: behaviorRevision ?? 1, pin: 'pinned' } : { id: '', revision: 0, pin: 'pinned' },
      packaging: packagingEditId ? { id: packagingEditId, revision: packagingRevision ?? 1, pin: 'pinned' } : { id: '', revision: 0, pin: 'pinned' },
      transport: transportEditId
        ? { id: transportEditId, revision: transportRevision ?? 1, pin: 'pinned' }
        : { id: 'builtin-https-raw@v1', revision: 1, pin: 'pinned' },
    });
    setCheckResult(null);
    setBuildResult(null);
  };

  const saveBehavior = async () => {
    setBusy('save-behavior');
    setError('');
    try {
      if (!behaviorName.trim()) throw new Error(t('builder.v4.nameRequired'));
      if (behaviorMode === 'visual' && behaviorInlineInvalid) {
        throw new Error(t('builder.v4.inlineJsonInvalid'));
      }
      const cfg = behaviorMode === 'json' ? safeParse<BehaviorProfileConfig>(behaviorText) : behaviorDraft;
      if (!cfg) throw new Error(t('builder.v4.jsonInvalid'));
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
      setBehaviorText(prettyJson(saved.config));
      setRecipeRefs(prev => ({
        ...prev,
        behavior: prev.behavior.id === saved.id && prev.behavior.pin === 'latest'
          ? { ...prev.behavior, revision: saved.revision }
          : prev.behavior.id === saved.id ? prev.behavior : { id: saved.id, revision: saved.revision, pin: 'pinned' },
      }));
      toast.success(t('builder.profile.saved', { kind: t('builder.tab.agents') }));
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
      setRecipeRefs(prev => ({
        ...prev,
        packaging: prev.packaging.id === saved.id && prev.packaging.pin === 'latest'
          ? { ...prev.packaging, revision: saved.revision }
          : prev.packaging.id === saved.id ? prev.packaging : { id: saved.id, revision: saved.revision, pin: 'pinned' },
      }));
      toast.success(t('builder.profile.saved', { kind: t('builder.tab.deliveries') }));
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
      const body = {
        name: transportName.trim(), description: transportDesc.trim(), config: transportDraft,
        ...(transportEditId && transportRevision !== undefined ? { expected_revision: transportRevision } : {}),
      };
      const saved = transportEditId
        ? await updateProfile<TransportProfileConfig>('transport', transportEditId, body)
        : await createProfile<TransportProfileConfig>('transport', body);
      setTransportEditId(saved.id);
      setTransportRevision(saved.revision);
      setTransportDraft(saved.config);
      setRecipeRefs(prev => ({ ...prev, transport: { id: saved.id, revision: saved.revision, pin: prev.transport.id === saved.id ? prev.transport.pin : 'pinned' } }));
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
      if (kind === 'transport' && transportEditId === id) { setTransportEditId(''); setTransportRevision(undefined); }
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
      const refs: RecipeRefsDraft = {
        behavior: recipeRefs.behavior.id
          ? recipeRefs.behavior
          : behaviorEditId ? { id: behaviorEditId, revision: behaviorRevision ?? 1, pin: 'pinned' } : recipeRefs.behavior,
        packaging: recipeRefs.packaging.id
          ? recipeRefs.packaging
          : packagingEditId ? { id: packagingEditId, revision: packagingRevision ?? 1, pin: 'pinned' } : recipeRefs.packaging,
        transport: recipeRefs.transport,
      };
      const body: SaveRecipeRequest = {
        name: recipeName.trim(), description: recipeDesc.trim(), arch: recipeArch,
        refs: {
          behavior: { id: refs.behavior.id, revision: refs.behavior.pin === 'latest' ? 0 : refs.behavior.revision, pin: refs.behavior.pin },
          packaging: { id: refs.packaging.id, revision: refs.packaging.pin === 'latest' ? 0 : refs.packaging.revision, pin: refs.packaging.pin },
          ...(refs.transport.id ? { transport: { id: refs.transport.id, revision: refs.transport.pin === 'latest' ? 0 : refs.transport.revision, pin: refs.transport.pin } } : {}),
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
          // Preview failures stay silent; the manual precheck button surfaces errors.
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

  const allTransports = useMemo(() => {
    const options: Array<{ id: string; name: string; revision: number; builtin: boolean }> = [];
    const seen = new Set<string>();
    for (const bt of builtinTransports) {
      const id = bt.codec === 'json_b64' ? 'builtin-https-json@v1' : bt.codec === 'form_b64' ? 'builtin-https-form@v1' : 'builtin-https-raw@v1';
      if (seen.has(id)) continue;
      seen.add(id);
      options.push({ id, name: `内置默认 HTTPS · ${bt.codec}`, revision: 1, builtin: true });
    }
    for (const tp of transports) {
      if (seen.has(tp.id)) continue;
      seen.add(tp.id);
      options.push({ id: tp.id, name: tp.name, revision: tp.revision, builtin: Boolean(tp.builtin) });
    }
    return options;
  }, [builtinTransports, transports]);

  const selectedTransportId = recipeRefs.transport.id || 'builtin-https-raw@v1';

  const adoptAiDraft = (kind: ResourceKind, draft: unknown) => {
    if (kind === 'behavior') {
      const cfg = draft as BehaviorProfileConfig;
      setBehaviorDraft(cfg);
      setBehaviorText(prettyJson(cfg));
      setBehaviorMode('visual');
    } else if (kind === 'packaging') {
      const cfg = draft as PackagingProfileConfig;
      setPackagingDraft(cfg);
      setPackagingText(prettyJson(cfg));
      setPackagingMode('visual');
    } else if (kind === 'transport') {
      setTransportDraft(draft as TransportProfileConfig);
      setTransportCustomize(true);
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

  const handleSelectTransport = (id: string) => {
    const opt = allTransports.find(x => x.id === id);
    const rec = transports.find(x => x.id === id && !x.builtin);
    setRecipeRefs(prev => ({ ...prev, transport: { id, revision: opt?.revision ?? 1, pin: 'pinned' } }));
    if (opt?.builtin) {
      setTransportEditId('');
      setTransportRevision(undefined);
      setTransportCustomize(false);
      setTransportInlineInvalid(false);
      const keyOf = (codec: string) => (codec === 'json_b64' ? 'builtin-https-json@v1' : codec === 'form_b64' ? 'builtin-https-form@v1' : 'builtin-https-raw@v1');
      const preset = builtinTransports.find(bt => keyOf(bt.codec) === id);
      if (preset) setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...preset, builtin: true } as TransportProfileConfig);
      else {
        const builtinRec = transports.find(x => x.id === id);
        if (builtinRec) setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...builtinRec.config, builtin: true });
      }
    } else if (rec) {
      openTransport(rec);
    }
  };

  const behaviorDirty = useMemo(() => {
    const saved = behaviors.find(b => b.id === behaviorEditId);
    if (!saved) return Boolean(behaviorName.trim());
    const curCfg = behaviorMode === 'json' ? safeParse<BehaviorProfileConfig>(behaviorText) : behaviorDraft;
    return saved.name !== behaviorName || saved.description !== behaviorDesc
      || JSON.stringify(saved.config) !== JSON.stringify(curCfg);
  }, [behaviors, behaviorEditId, behaviorName, behaviorDesc, behaviorMode, behaviorText, behaviorDraft]);

  const packagingDirty = useMemo(() => {
    const saved = packagings.find(p => p.id === packagingEditId);
    if (!saved) return Boolean(packagingName.trim());
    const curCfg = packagingMode === 'json' ? safeParse<PackagingProfileConfig>(packagingText) : packagingDraft;
    return saved.name !== packagingName || saved.description !== packagingDesc
      || JSON.stringify({ ...DEFAULT_PACKAGING_FALLBACK, ...saved.config }) !== JSON.stringify(curCfg);
  }, [packagings, packagingEditId, packagingName, packagingDesc, packagingMode, packagingText, packagingDraft]);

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
      || (saved.refs.transport?.id ?? 'builtin-https-raw@v1') !== selectedTransportId;
  }, [recipes, recipeId, recipeName, recipeDesc, recipeArch, recipeOutput, listenerId, callbackHost, callbackPort, recipeRefs, selectedTransportId]);

  const allCollapsed = collapsedSteps[1] && collapsedSteps[2] && collapsedSteps[3];
  const toggleStep = (step: 1 | 2 | 3) => setCollapsedSteps(prev => ({ ...prev, [step]: !prev[step] }));
  const focusStep = (step: 1 | 2 | 3) => {
    setCollapsedSteps(prev => ({ ...prev, [step]: false }));
    document.getElementById(`builder-step-${step}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  };

  const selectedListenerObj = listeners.find(l => l.id === listenerId);
  const endpointReady = Boolean(listenerId || (callbackHost.trim() && callbackPort > 0));
  const endpointDetail = selectedListenerObj
    ? `${selectedListenerObj.name} :${selectedListenerObj.port}`
    : (callbackHost.trim() ? `${callbackHost.trim()}:${callbackPort || 443}` : t('builder.v4.statusPending'));

  const readinessItems = [
    {
      key: 'behavior',
      label: t('builder.v4.readyBehavior'),
      ready: Boolean(behaviorEditId),
      dirty: behaviorDirty,
      detail: behaviorEditId ? `${behaviorName || behaviorEditId} r${behaviorRevision ?? 1}` : t('builder.v4.statusPending'),
      onClick: () => focusStep(1),
    },
    {
      key: 'packaging',
      label: t('builder.v4.readyPackaging'),
      ready: Boolean(packagingEditId),
      dirty: packagingDirty,
      detail: packagingEditId ? `${packagingName || packagingEditId} r${packagingRevision ?? 1}` : t('builder.v4.statusPending'),
      onClick: () => focusStep(2),
    },
    {
      key: 'recipe',
      label: t('builder.v4.readyRecipe'),
      ready: Boolean(recipeId),
      dirty: recipeDirty,
      detail: recipeId ? `${recipeName || recipeId} r${recipeRevision ?? 1}` : t('builder.v4.statusPending'),
      onClick: () => focusStep(3),
    },
    {
      key: 'endpoint',
      label: t('builder.v4.readyEndpoint'),
      ready: endpointReady,
      detail: endpointDetail,
      onClick: () => focusStep(3),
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
        onValueChange={v => {
          const next = v as BuilderTab;
          setTab(next);
          const sp = new URLSearchParams(searchParams);
          if (next === 'build') sp.delete('tab'); else sp.set('tab', next);
          setSearchParams(sp, { replace: true });
        }}
        className="mb-5"
        items={[
          { value: 'build', label: t('builder.tab.build'), count: recipes.length },
          { value: 'history', label: t('builder.tab.history') },
          { value: 'payloads', label: t('builder.tab.payloads') },
          { value: 'petools', label: t('builder.tab.petools') },
        ]}
      />

      {tab === 'build' && (
        <div className="space-y-4">
          {/* Guided 3-step quick stepper bar */}
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface p-2 shadow-xs">
            <div className="grid flex-1 grid-cols-1 gap-1.5 sm:grid-cols-3">
              {([
                {
                  step: 1 as const,
                  title: behaviorName || t('builder.v4.newProfile'),
                  ready: Boolean(behaviorEditId),
                  dirty: behaviorDirty,
                  sub: `${behaviorRevision ? `r${behaviorRevision}` : t('builder.v4.unsaved')} · ${(behaviorDraft.modules ?? []).length}M / ${(behaviorDraft.actions ?? []).length}A`,
                },
                {
                  step: 2 as const,
                  title: packagingName || t('builder.v4.newProfile'),
                  ready: Boolean(packagingEditId),
                  dirty: packagingDirty,
                  sub: `${packagingRevision ? `r${packagingRevision}` : t('builder.v4.unsaved')} · ${packagingDraft.delivery.container?.type === 'zip' ? 'ZIP' : 'EXE'}`,
                },
                {
                  step: 3 as const,
                  title: recipeName || t('builder.v4.newRecipe'),
                  ready: Boolean(recipeId),
                  dirty: recipeDirty,
                  sub: `${recipeRevision ? `r${recipeRevision}` : t('builder.v4.unsaved')} · ${recipeArch}`,
                },
              ]).map(s => (
                <button
                  key={s.step}
                  type="button"
                  onClick={() => focusStep(s.step)}
                  className={cn(
                    'flex items-center gap-2.5 rounded-lg border px-3 py-2 text-left transition-colors',
                    !collapsedSteps[s.step]
                      ? 'border-brand-border/60 bg-brand-soft/20'
                      : 'border-transparent bg-surface-muted/30 hover:bg-surface-hover',
                  )}
                >
                  <span className={cn(
                    'flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold',
                    s.ready ? 'bg-success text-white' : 'bg-brand text-on-brand',
                  )}>
                    {s.step}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5 text-xs font-semibold text-ink">
                      <span className="truncate">{s.title}</span>
                      {s.dirty && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-warning" />}
                    </div>
                    <div className="truncate text-[11px] text-ink-muted">{s.sub}</div>
                  </div>
                </button>
              ))}
            </div>
            <Button
              size="xs"
              variant="ghost"
              onClick={() => setCollapsedSteps({ 1: !allCollapsed, 2: !allCollapsed, 3: !allCollapsed })}
            >
              {allCollapsed ? <ChevronsUpDown className="h-3.5 w-3.5" /> : <ChevronsDownUp className="h-3.5 w-3.5" />}
              {allCollapsed ? t('builder.section.expandAll') : t('builder.section.collapseAll')}
            </Button>
          </div>

          {/* 2-column Studio Workspace: 3 Collapsible Step Cards (Left) + Sticky Build Deck (Right) */}
          <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1fr)_356px]">
            <div className="space-y-4">
              <BuilderStepBehaviorCard
                behaviors={behaviors}
                catalog={catalog}
                schema={schemaBehavior.data}
                mode={behaviorMode}
                editId={behaviorEditId}
                revision={behaviorRevision}
                name={behaviorName}
                desc={behaviorDesc}
                draft={behaviorDraft}
                text={behaviorText}
                dirty={behaviorDirty}
                collapsed={collapsedSteps[1]}
                busy={busy}
                onToggleCollapse={() => toggleStep(1)}
                onSelectProfile={rec => openBehavior(rec)}
                onOpenHistory={() => setRevDrawer({ open: true, kind: 'behavior', id: behaviorEditId, name: behaviorName })}
                onOpenAi={() => setAiState({ open: true, kind: 'behavior' })}
                onDelete={() => void removeProfile('behavior', behaviorEditId, behaviorName)}
                onNameChange={setBehaviorName}
                onDescChange={setBehaviorDesc}
                onModeChange={mode => {
                  if (mode === behaviorMode) return;
                  if (mode === 'json') {
                    setBehaviorText(prettyJson(behaviorDraft));
                    setBehaviorMode('json');
                  } else {
                    const parsed = safeParse<BehaviorProfileConfig>(behaviorText);
                    if (!parsed) { setError(t('builder.v4.jsonInvalid')); return; }
                    setBehaviorDraft(parsed);
                    setBehaviorMode('visual');
                  }
                }}
                onDraftChange={setBehaviorDraft}
                onTextChange={setBehaviorText}
                onInvalidJsonChange={setBehaviorInlineInvalid}
                onSave={() => void saveBehavior()}
              />

              <BuilderStepPackagingCard
                packagings={packagings}
                allTransports={allTransports}
                attachments={attachments}
                catalog={catalog}
                schemaPackaging={schemaPackaging.data}
                schemaTransport={schemaTransport.data}
                mode={packagingMode}
                editId={packagingEditId}
                revision={packagingRevision}
                name={packagingName}
                desc={packagingDesc}
                draft={packagingDraft}
                text={packagingText}
                dirty={packagingDirty}
                collapsed={collapsedSteps[2]}
                selectedTransportId={selectedTransportId}
                transportRef={recipeRefs.transport}
                transportEditId={transportEditId}
                transportName={transportName}
                transportDesc={transportDesc}
                transportDraft={transportDraft}
                transportCustomize={transportCustomize}
                busy={busy}
                onToggleCollapse={() => toggleStep(2)}
                onSelectPackaging={rec => openPackaging(rec)}
                onOpenPackagingHistory={() => setRevDrawer({ open: true, kind: 'packaging', id: packagingEditId, name: packagingName })}
                onOpenPackagingAi={() => setAiState({ open: true, kind: 'packaging' })}
                onDeletePackaging={() => void removeProfile('packaging', packagingEditId, packagingName)}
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
                onSavePackaging={() => void savePackaging()}
                onSelectTransport={handleSelectTransport}
                onNewTransport={() => openTransport(undefined, builtinTransports.find(bt => bt.codec === 'raw'))}
                onOpenTransportHistory={() => setRevDrawer({ open: true, kind: 'transport', id: transportEditId, name: transportName })}
                onOpenTransportAi={() => setAiState({ open: true, kind: 'transport' })}
                onTransportNameChange={setTransportName}
                onTransportDescChange={setTransportDesc}
                onTransportDraftChange={setTransportDraft}
                onTransportInvalidJsonChange={setTransportInlineInvalid}
                onSaveTransport={() => void saveTransport()}
              />

              <BuilderStepRecipeCard
                recipes={recipes}
                behaviors={behaviors}
                packagings={packagings}
                listeners={listeners}
                recipeId={recipeId}
                recipeRevision={recipeRevision}
                recipeName={recipeName}
                recipeDesc={recipeDesc}
                recipeArch={recipeArch}
                recipeOutput={recipeOutput}
                recipeRefs={recipeRefs}
                selectedTransportId={selectedTransportId}
                listenerId={listenerId}
                callbackHost={callbackHost}
                callbackPort={callbackPort}
                dirty={recipeDirty}
                collapsed={collapsedSteps[3]}
                busy={busy}
                onToggleCollapse={() => toggleStep(3)}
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
                onSaveRecipe={() => void saveRecipe()}
              />
            </div>

            <BuilderLiveDeck
              readiness={readinessItems}
              packagingDraft={packagingDraft}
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
        </div>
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
