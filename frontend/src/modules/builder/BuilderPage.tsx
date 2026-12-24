import { useEffect, useMemo, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle, CheckCircle2, History, Plus, RefreshCw, Save, Sparkles, Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, Card, CardContent, CardHeader, CardTitle, CopyButton, DisclosurePanel,
  Field, Input, PageContainer, PageHeader, PageTabs, Popover, PopoverContent, PopoverTrigger,
  Segmented, Select, Textarea, useConfirm,
} from '@/design-system';
import {
  buildArtifact, checkBuild, checkMingw, createProfile, createRecipe, deleteProfile,
  deleteRecipe, getBuilderCatalog, getBuilderDefaults, getBuilderSchema, listKeyring,
  listProfiles, listRecipes, updateProfile, updateRecipe,
  type BehaviorProfileConfig, type BuildCheckResponse, type BuildRecipe,
  type PackagingProfileConfig, type ProfileKind, type ProfileRecord, type ResourceKind,
  type ResourceRef, type SaveRecipeRequest, type TransportProfileConfig, type TransportPreset,
} from '@/api/builder';
import { triggerBlobDownload } from '@/api/client';
import { listListeners } from '@/api/beacon';
import { listAttachments } from '@/api/content';
import { queryKeys } from '@/api/queryKeys';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { useT } from '@/i18n';
import { AiDraftModal } from './AiDraftModal';
import { BehaviorEditor } from './BehaviorEditor';
import { BuilderHistoryTab } from './BuilderHistoryTab';
import { BuilderPayloadsTab } from './BuilderPayloadsTab';
import { BuilderPeToolsTab } from './BuilderPeToolsTab';
import { PackagingEditor } from './PackagingEditor';
import { RevisionDrawer } from './RevisionDrawer';
import { TransportEditor } from './TransportEditor';
import {
  DEFAULT_BEHAVIOR_FALLBACK, DEFAULT_PACKAGING_FALLBACK, DEFAULT_TRANSPORT_FALLBACK,
  missingRequiredFields, schemaValidationErrors, parseBuilderTab, prettyJson, type BuilderTab,
} from './builderShared';

type EditorMode = 'visual' | 'json';

interface RecipeRefsDraft {
  behavior: ResourceRef;
  packaging: ResourceRef;
  transport: ResourceRef;
}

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
  const [behaviorMode, setBehaviorMode] = useState<EditorMode>('visual');
  const [behaviorEditId, setBehaviorEditId] = useState('');
  const [behaviorRevision, setBehaviorRevision] = useState<number | undefined>(undefined);
  const [behaviorName, setBehaviorName] = useState('');
  const [behaviorDesc, setBehaviorDesc] = useState('');
  const [behaviorDraft, setBehaviorDraft] = useState<BehaviorProfileConfig>(DEFAULT_BEHAVIOR_FALLBACK);
  const [behaviorText, setBehaviorText] = useState(() => prettyJson(DEFAULT_BEHAVIOR_FALLBACK));

  // ---- Step 2: Packaging + Transport ----
  const [packagingMode, setPackagingMode] = useState<EditorMode>('visual');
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

  // ---- Step 3: Recipe / build plan ----
  const [recipeId, setRecipeId] = useState('');
  const [recipeRevision, setRecipeRevision] = useState<number | undefined>(undefined);
  const [recipeName, setRecipeName] = useState('');
  const [recipeDesc, setRecipeDesc] = useState('');
  const [recipeArch, setRecipeArch] = useState<'x64' | 'x86'>('x64');
  const [recipeOutput, setRecipeOutput] = useState('report.exe');
  const [recipeRefs, setRecipeRefs] = useState<RecipeRefsDraft>(defaultRefs);
  const [listenerDeepLink] = useState(() => searchParams.get('listener') ?? '');
  const [listenerId, setListenerId] = useState(listenerDeepLink);
  const [callbackHost, setCallbackHost] = useState('');
  const [callbackPort, setCallbackPort] = useState(0);
  const [targetLabel, setTargetLabel] = useState('test@example.test');
  const [expiresInSec, setExpiresInSec] = useState(0);
  const [checkResult, setCheckResult] = useState<BuildCheckResponse | null>(null);
  const [buildResult, setBuildResult] = useState<{
    filename: string; payloadId: string; sha256: string; hitTier: string; durationMs: number; password: string;
  } | null>(null);

  // ---- Modal / drawer state ----
  const [revDrawer, setRevDrawer] = useState<{ open: boolean; kind: ResourceKind; id: string; name: string }>({
    open: false, kind: 'behavior', id: '', name: '',
  });
  const [aiState, setAiState] = useState<{ open: boolean; kind: ResourceKind }>({ open: false, kind: 'behavior' });

  const openBehavior = (rec?: ProfileRecord<BehaviorProfileConfig>, syncRef = true) => {
    setBehaviorMode('visual');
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
    setTransportRevision(rec?.revision);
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

  const loadRecipe = (recipe: BuildRecipe) => {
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
    setListenerId(listenerDeepLink || (recipe.endpoint.listener_id ?? ''));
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
      setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...transport.config, builtin: true });
    }
  };

  useEffect(() => {
    if (!recipeId && recipes.length > 0 && !recipeName) {
      loadRecipe(recipes[0]!);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [recipes, behaviors, packagings, transports]);

  const newRecipe = () => {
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

  const behaviorRefRow = (() => {
    const rec = behaviors.find(p => p.id === recipeRefs.behavior.id);
    const ref = recipeRefs.behavior;
    if (!ref.id) return null;
    return (
      <div className="space-y-1.5 rounded-lg border border-border bg-surface-muted/25 p-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs font-medium text-ink">{t('builder.v4.behaviorRef')} · {rec?.name ?? ref.id}</span>
          <div className="flex items-center gap-1.5">
            {rec && ref.pin === 'pinned' && rec.revision > (ref.revision ?? 0) && (
              <Button size="xs" variant="secondary" onClick={() => setRecipeRefs(prev => ({ ...prev, behavior: { ...prev.behavior, revision: rec.revision } }))}>
                {t('builder.v4.pinnedHint', { rev: ref.revision ?? 0, latest: rec.revision })}
              </Button>
            )}
            {rec && ref.pin === 'latest' && (
              <Badge size="sm" tone="info">{t('builder.v4.latestIs', { rev: rec.revision })}</Badge>
            )}
            <Select
              size="sm"
              className="w-28"
              value={ref.pin}
              onValueChange={pin => setRecipeRefs(prev => ({
                ...prev,
                behavior: { ...prev.behavior, pin: pin as 'pinned' | 'latest', revision: pin === 'latest' ? 0 : (rec?.revision ?? prev.behavior.revision) },
              }))}
              options={[
                { value: 'pinned', label: t('builder.v4.pinPinned') },
                { value: 'latest', label: t('builder.v4.pinLatest') },
              ]}
            />
          </div>
        </div>
      </div>
    );
  })();

  const packagingRefRow = (() => {
    const rec = packagings.find(p => p.id === recipeRefs.packaging.id);
    const ref = recipeRefs.packaging;
    if (!ref.id) return null;
    return (
      <div className="space-y-1.5 rounded-lg border border-border bg-surface-muted/25 p-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs font-medium text-ink">{t('builder.v4.packagingRef')} · {rec?.name ?? ref.id}</span>
          <div className="flex items-center gap-1.5">
            {rec && ref.pin === 'pinned' && rec.revision > (ref.revision ?? 0) && (
              <Button size="xs" variant="secondary" onClick={() => setRecipeRefs(prev => ({ ...prev, packaging: { ...prev.packaging, revision: rec.revision } }))}>
                {t('builder.v4.pinnedHint', { rev: ref.revision ?? 0, latest: rec.revision })}
              </Button>
            )}
            <Select
              size="sm"
              className="w-28"
              value={ref.pin}
              onValueChange={pin => setRecipeRefs(prev => ({
                ...prev,
                packaging: { ...prev.packaging, pin: pin as 'pinned' | 'latest', revision: pin === 'latest' ? 0 : (rec?.revision ?? prev.packaging.revision) },
              }))}
              options={[
                { value: 'pinned', label: t('builder.v4.pinPinned') },
                { value: 'latest', label: t('builder.v4.pinLatest') },
              ]}
            />
          </div>
        </div>
      </div>
    );
  })();

  return (
    <PageContainer>
      <PageHeader
        layout="responsive"
        title={t('builder.title')}
        description={t('builder.subtitle')}
        badge={toolchainBadge}
        actions={(
          <Button size="sm" variant="secondary" loading={recipesQuery.isFetching} onClick={refresh}>
            {!recipesQuery.isFetching && <RefreshCw className="h-3.5 w-3.5" />}
            {t('builder.refresh')}
          </Button>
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
        <div className="space-y-5">
          {/* Step 1: Behavior + arch */}
          <Card>
            <CardHeader className="flex-wrap gap-2">
              <div className="flex items-center gap-2">
                <span className="flex h-6 w-6 items-center justify-center rounded-full bg-brand text-[11px] font-semibold text-on-brand">1</span>
                <CardTitle>{t('builder.v4.step1')}</CardTitle>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                <Select
                  size="sm"
                  className="w-56"
                  ariaLabel={t('builder.v4.selectBehavior')}
                  value={behaviorEditId}
                  onValueChange={id => {
                    const rec = behaviors.find(b => b.id === id);
                    if (rec) openBehavior(rec);
                    else openBehavior();
                  }}
                  options={[
                    ...(behaviorEditId ? [] : [{ value: '', label: t('builder.v4.newProfile') }]),
                    ...behaviors.map(b => ({ value: b.id, label: `${b.name} (r${b.revision})` })),
                  ]}
                  allowEmpty
                />
                <Button size="xs" variant="secondary" onClick={() => openBehavior()}>
                  <Plus className="h-3 w-3" />
                  {t('builder.profile.new')}
                </Button>
                <Button size="xs" variant="secondary" disabled={!behaviorEditId} onClick={() => setRevDrawer({ open: true, kind: 'behavior', id: behaviorEditId, name: behaviorName })}>
                  <History className="h-3 w-3" />
                  {t('builder.v4.revisionHistory')}
                </Button>
                <Button size="xs" variant="secondary" onClick={() => setAiState({ open: true, kind: 'behavior' })}>
                  <Sparkles className="h-3 w-3" />
                  {t('builder.v4.aiDraft')}
                </Button>
                <Button size="iconSm" variant="ghost" disabled={!behaviorEditId || busy === `del:${behaviorEditId}`} title={t('common.delete')} aria-label={t('common.delete')} onClick={() => void removeProfile('behavior', behaviorEditId, behaviorName)}>
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
              </div>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('builder.profile.name')} required>
                  <Input value={behaviorName} onChange={e => setBehaviorName(e.target.value)} />
                </Field>
                <Field label={t('builder.profile.desc')}>
                  <Input value={behaviorDesc} onChange={e => setBehaviorDesc(e.target.value)} />
                </Field>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <Segmented<EditorMode>
                  size="sm"
                  ariaLabel={t('builder.profile.modeVisual')}
                  value={behaviorMode}
                  onChange={mode => {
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
                  options={[
                    { value: 'visual', label: t('builder.profile.modeVisual') },
                    { value: 'json', label: t('builder.profile.modeJson') },
                  ]}
                />
                <div className="flex items-center gap-2">
                  <Segmented<'x64' | 'x86'>
                    size="sm"
                    ariaLabel={t('builder.recipe.arch')}
                    value={recipeArch}
                    onChange={setRecipeArch}
                    options={[{ value: 'x64', label: 'x64' }, { value: 'x86', label: 'x86' }]}
                  />
                  {behaviorMode === 'json' ? (
                    <Badge size="sm" tone={safeParse(behaviorText) ? 'success' : 'danger'}>
                      {safeParse(behaviorText) ? t('builder.profile.jsonValid') : t('builder.profile.jsonError')}
                    </Badge>
                  ) : (
                    <Badge size="sm" tone="neutral">{behaviorRevision ? `r${behaviorRevision}` : t('builder.v4.unsaved')}</Badge>
                  )}
                  <Button size="xs" variant="primary" loading={busy === 'save-behavior'} onClick={() => void saveBehavior()}>
                    <Save className="h-3 w-3" />
                    {t('builder.profile.save')}
                  </Button>
                </div>
              </div>
              {behaviorMode === 'json' ? (
                <Textarea
                  rows={14}
                  className="font-mono text-xs"
                  value={behaviorText}
                  onChange={e => setBehaviorText(e.target.value)}
                />
              ) : (
                <BehaviorEditor
                  value={behaviorDraft}
                  onChange={setBehaviorDraft}
                  catalog={catalog}
                  schema={schemaBehavior.data}
                />
              )}
            </CardContent>
          </Card>

          {/* Step 2: Packaging + Transport */}
          <Card>
            <CardHeader className="flex-wrap gap-2">
              <div className="flex items-center gap-2">
                <span className="flex h-6 w-6 items-center justify-center rounded-full bg-brand text-[11px] font-semibold text-on-brand">2</span>
                <CardTitle>{t('builder.v4.step2')}</CardTitle>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                <Select
                  size="sm"
                  className="w-56"
                  ariaLabel={t('builder.v4.selectPackaging')}
                  value={packagingEditId}
                  onValueChange={id => {
                    const rec = packagings.find(p => p.id === id);
                    if (rec) openPackaging(rec);
                    else openPackaging();
                  }}
                  options={[
                    ...(packagingEditId ? [] : [{ value: '', label: t('builder.v4.newProfile') }]),
                    ...packagings.map(p => ({ value: p.id, label: `${p.name} (r${p.revision})` })),
                  ]}
                  allowEmpty
                />
                <Button size="xs" variant="secondary" onClick={() => openPackaging()}>
                  <Plus className="h-3 w-3" />
                  {t('builder.profile.new')}
                </Button>
                <Button size="xs" variant="secondary" disabled={!packagingEditId} onClick={() => setRevDrawer({ open: true, kind: 'packaging', id: packagingEditId, name: packagingName })}>
                  <History className="h-3 w-3" />
                  {t('builder.v4.revisionHistory')}
                </Button>
                <Button size="xs" variant="secondary" onClick={() => setAiState({ open: true, kind: 'packaging' })}>
                  <Sparkles className="h-3 w-3" />
                  {t('builder.v4.aiDraft')}
                </Button>
                <Button size="iconSm" variant="ghost" disabled={!packagingEditId} title={t('common.delete')} aria-label={t('common.delete')} onClick={() => void removeProfile('packaging', packagingEditId, packagingName)}>
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
              </div>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('builder.profile.name')} required>
                  <Input value={packagingName} onChange={e => setPackagingName(e.target.value)} />
                </Field>
                <Field label={t('builder.profile.desc')}>
                  <Input value={packagingDesc} onChange={e => setPackagingDesc(e.target.value)} />
                </Field>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <Segmented<EditorMode>
                  size="sm"
                  ariaLabel={t('builder.profile.modeVisual')}
                  value={packagingMode}
                  onChange={mode => {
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
                  options={[
                    { value: 'visual', label: t('builder.profile.modeVisual') },
                    { value: 'json', label: t('builder.profile.modeJson') },
                  ]}
                />
                <div className="flex items-center gap-2">
                  {packagingMode === 'json' && (
                    <Badge size="sm" tone={safeParse(packagingText) ? 'success' : 'danger'}>
                      {safeParse(packagingText) ? t('builder.profile.jsonValid') : t('builder.profile.jsonError')}
                    </Badge>
                  )}
                  <Button size="xs" variant="primary" loading={busy === 'save-packaging'} onClick={() => void savePackaging()}>
                    <Save className="h-3 w-3" />
                    {t('builder.profile.save')}
                  </Button>
                </div>
              </div>
              {packagingMode === 'json' ? (
                <Textarea rows={12} className="font-mono text-xs" value={packagingText} onChange={e => setPackagingText(e.target.value)} />
              ) : (
                <PackagingEditor
                  value={packagingDraft}
                  onChange={setPackagingDraft}
                  catalog={catalog}
                  attachments={attachments}
                  schema={schemaPackaging.data}
                />
              )}

              <DisclosurePanel
                title={t('builder.v4.transportTitle')}
                summary={`${selectedTransportId} · r${recipeRefs.transport.revision || 1} · ${recipeRefs.transport.pin}`}
                icon={<Sparkles className="h-3.5 w-3.5" />}
              >
                <div className="space-y-3">
                  <Field label={t('builder.v4.selectTransport')}>
                    <Select
                      size="sm"
                      value={selectedTransportId}
                      onValueChange={id => {
                        const opt = allTransports.find(x => x.id === id);
                        const rec = transports.find(x => x.id === id && !x.builtin);
                        setRecipeRefs(prev => ({ ...prev, transport: { id, revision: opt?.revision ?? 1, pin: 'pinned' } }));
                        if (opt?.builtin) {
                          setTransportEditId('');
                          setTransportRevision(undefined);
                          setTransportCustomize(false);
                          const keyOf = (codec: string) => codec === 'json_b64' ? 'builtin-https-json@v1' : codec === 'form_b64' ? 'builtin-https-form@v1' : 'builtin-https-raw@v1';
                          const preset = builtinTransports.find(bt => keyOf(bt.codec) === id);
                          if (preset) setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...preset, builtin: true } as TransportProfileConfig);
                          else {
                            const builtinRec = transports.find(x => x.id === id);
                            if (builtinRec) setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...builtinRec.config, builtin: true });
                          }
                        } else if (rec) {
                          openTransport(rec);
                        }
                      }}
                      options={allTransports.map(tp => ({
                        value: tp.id,
                        label: tp.builtin ? `${tp.name}` : `${tp.name} (r${tp.revision})`,
                      }))}
                    />
                  </Field>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Button size="xs" variant="secondary" onClick={() => openTransport(undefined, builtinTransports.find(bt => bt.codec === 'raw'))}>
                      <Plus className="h-3 w-3" />
                      {t('builder.v4.newTransport')}
                    </Button>
                    <Button size="xs" variant="secondary" disabled={!transportEditId} onClick={() => setRevDrawer({ open: true, kind: 'transport', id: transportEditId, name: transportName })}>
                      <History className="h-3 w-3" />
                      {t('builder.v4.revisionHistory')}
                    </Button>
                    <Button size="xs" variant="secondary" onClick={() => setAiState({ open: true, kind: 'transport' })}>
                      <Sparkles className="h-3 w-3" />
                      {t('builder.v4.aiDraft')}
                    </Button>
                    <Badge size="sm" tone="neutral">Draft 2020-12 schema</Badge>
                  </div>
                  {transportCustomize && (
                    <div className="space-y-3 rounded-xl border border-border bg-surface p-3">
                      <div className="grid gap-3 sm:grid-cols-2">
                        <Field label={t('builder.v4.transportName')} required>
                          <Input value={transportName} onChange={e => setTransportName(e.target.value)} />
                        </Field>
                        <Field label={t('builder.profile.desc')}>
                          <Input value={transportDesc} onChange={e => setTransportDesc(e.target.value)} />
                        </Field>
                      </div>
                      <TransportEditor value={transportDraft} onChange={setTransportDraft} schema={schemaTransport.data} />
                      <div className="flex justify-end">
                        <Button size="xs" variant="primary" loading={busy === 'save-transport'} onClick={() => void saveTransport()}>
                          <Save className="h-3 w-3" />
                          {t('builder.v4.saveTransport')}
                        </Button>
                      </div>
                    </div>
                  )}
                </div>
              </DisclosurePanel>
            </CardContent>
          </Card>

          {/* Step 3: Recipe + build plan */}
          <Card>
            <CardHeader className="flex-wrap gap-2">
              <div className="flex items-center gap-2">
                <span className="flex h-6 w-6 items-center justify-center rounded-full bg-brand text-[11px] font-semibold text-on-brand">3</span>
                <CardTitle>{t('builder.v4.step3')}</CardTitle>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                <Select
                  size="sm"
                  className="w-56"
                  ariaLabel={t('builder.v4.recipeSelect')}
                  value={recipeId}
                  onValueChange={id => {
                    const rec = recipes.find(r => r.id === id);
                    if (rec) loadRecipe(rec);
                  }}
                  options={[
                    ...(recipeId ? [] : [{ value: '', label: t('builder.v4.newRecipe') }]),
                    ...recipes.map(r => ({ value: r.id, label: `${r.name} (r${r.revision})` })),
                  ]}
                  allowEmpty
                />
                <Button size="xs" variant="secondary" onClick={newRecipe}>
                  <Plus className="h-3 w-3" />
                  {t('builder.v4.newRecipe')}
                </Button>
                <Button size="xs" variant="secondary" disabled={!recipeId} onClick={() => setRevDrawer({ open: true, kind: 'recipe', id: recipeId, name: recipeName })}>
                  <History className="h-3 w-3" />
                  {t('builder.v4.revisionHistory')}
                </Button>
                <Button size="xs" variant="secondary" onClick={() => setAiState({ open: true, kind: 'recipe' })}>
                  <Sparkles className="h-3 w-3" />
                  {t('builder.v4.aiDraft')}
                </Button>
                <Button size="iconSm" variant="ghost" disabled={!recipeId} title={t('common.delete')} aria-label={t('common.delete')} onClick={() => void deleteCurrentRecipe()}>
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
              </div>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                <Field label={t('builder.recipe.name')} required>
                  <Input value={recipeName} onChange={e => setRecipeName(e.target.value)} />
                </Field>
                <Field label={t('builder.recipe.desc')}>
                  <Input value={recipeDesc} onChange={e => setRecipeDesc(e.target.value)} />
                </Field>
                <Field label={t('builder.recipe.outputName')}>
                  <Input value={recipeOutput} onChange={e => setRecipeOutput(e.target.value)} />
                </Field>
                <Field label={t('builder.recipe.arch')}>
                  <Segmented<'x64' | 'x86'>
                    size="sm"
                    ariaLabel={t('builder.recipe.arch')}
                    value={recipeArch}
                    onChange={setRecipeArch}
                    options={[{ value: 'x64', label: 'x64' }, { value: 'x86', label: 'x86' }]}
                  />
                </Field>
              </div>

              <div className="grid gap-3 sm:grid-cols-3">
                <Field label={t('builder.recipe.listener')}>
                  <Select
                    size="sm"
                    value={listenerId}
                    onValueChange={setListenerId}
                    options={[
                      { value: '', label: t('builder.recipe.listenerNone') },
                      ...listeners.map(l => ({ value: l.id, label: `${l.name} · ${l.bind_addr}:${l.port}` })),
                    ]}
                    allowEmpty
                  />
                </Field>
                <Field label={t('builder.recipe.callbackHost')}>
                  <Input value={callbackHost} onChange={e => setCallbackHost(e.target.value)} placeholder={t('builder.recipe.callbackHostPh')} />
                </Field>
                <Field label={t('builder.recipe.callbackPort')}>
                  <Input type="number" min={0} max={65535} value={String(callbackPort || '')} onChange={e => setCallbackPort(Number(e.target.value) || 0)} />
                </Field>
              </div>

              <div className="space-y-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h4 className="text-xs font-semibold text-ink">{t('builder.v4.refs')}</h4>
                  <Button size="xs" variant="primary" loading={busy === 'save-recipe'} onClick={() => void saveRecipe()}>
                    <Save className="h-3 w-3" />
                    {recipeId ? t('builder.recipe.update') : t('builder.recipe.create')}
                  </Button>
                </div>
                {behaviorRefRow}
                {packagingRefRow}
                <div className="rounded-lg border border-border bg-surface-muted/25 p-2.5 text-xs text-ink-secondary">
                  {t('builder.v4.transportRef')} · {selectedTransportId} · r{recipeRefs.transport.revision || 1} · {recipeRefs.transport.pin}
                </div>
              </div>

              <div className="grid gap-4 lg:grid-cols-2">
                <div className="space-y-3 rounded-xl border border-border bg-surface-muted/25 p-3">
                  <div className="flex items-center justify-between gap-2">
                    <h4 className="text-xs font-semibold text-ink">{t('builder.v4.buildPlan')}</h4>
                    <div className="flex items-center gap-1.5">
                      {checkResult?.ok && (
                        <Badge size="sm" tone={checkResult.cache_tier === 'L1' ? 'success' : checkResult.cache_tier === 'L0' ? 'info' : 'neutral'}>
                          {checkResult.cache_tier === 'L1' || checkResult.cache_tier === 'L0'
                            ? `${t('builder.v4.estimatedTier')} ${checkResult.cache_tier}`
                            : (checkResult.cache_warm ? t('builder.v4.cacheWarm') : t('builder.v4.cacheCold'))}
                        </Badge>
                      )}
                      <Button size="xs" variant="secondary" loading={busy === 'check'} onClick={() => void precheck()}>
                        <CheckCircle2 className="h-3 w-3" />
                        {t('builder.build.check')}
                      </Button>
                    </div>
                  </div>
                  <div className="space-y-1 font-mono text-[11px] text-ink-secondary">
                    {(packagingDraft.delivery.nodes ?? []).map(n => (
                      <div key={n.id} className={n.id === (packagingDraft.delivery.entry || packagingDraft.delivery.nodes[0]?.id) ? 'text-brand-ink' : ''}>
                        {n.directory ? `${n.directory}/` : ''}{n.filename || n.id}
                      </div>
                    ))}
                    {packagingDraft.delivery.container?.type === 'zip' && (
                      <div className="text-ink-muted">+ {packagingDraft.delivery.container.filename || 'package.zip'} ({packagingDraft.delivery.container.encryption || 'none'})</div>
                    )}
                  </div>
                  {checkResult?.ok && (
                    <div className="space-y-1 text-[11px] text-ink-muted">
                      <div>
                        {checkResult.callback_host}:{checkResult.callback_port} · {checkResult.arch} · key {checkResult.key_id}
                      </div>
                      {(checkResult.p50_total_ms ?? 0) > 0 && (
                        <div>
                          {t('builder.v4.p50Total', { ms: checkResult.p50_total_ms ?? 0 })}
                          {checkResult.p50_stage_ms && Object.keys(checkResult.p50_stage_ms).length > 0 && (
                            <span className="ml-2 font-mono">
                              {Object.entries(checkResult.p50_stage_ms).map(([k, v]) => `${k}=${v}ms`).join(' · ')}
                            </span>
                          )}
                        </div>
                      )}
                    </div>
                  )}
                  {checkResult && !checkResult.ok && (
                    <Alert tone="warning" title={checkResult.error ?? ''} />
                  )}
                </div>

                <div className="space-y-3 rounded-xl border border-border bg-surface-muted/25 p-3">
                  <h4 className="text-xs font-semibold text-ink">{t('builder.build.title')}</h4>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('builder.build.targetLabel')}>
                      <Input value={targetLabel} onChange={e => setTargetLabel(e.target.value)} />
                    </Field>
                    <Field label={t('builder.build.expiresInSec')}>
                      <Input type="number" min={0} value={String(expiresInSec)} onChange={e => setExpiresInSec(Number(e.target.value) || 0)} />
                    </Field>
                  </div>
                  <Button size="sm" variant="primary" loading={busy === 'build'} disabled={!recipeId} onClick={() => void runBuild()}>
                    {busy === 'build' ? t('builder.v4.building') : t('builder.build.action')}
                  </Button>
                  {buildResult && (
                    <div className="space-y-1.5 rounded-lg border border-success/40 bg-success-soft/30 p-2.5 text-[11px]">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge size="sm" tone="success" dot>{t('builder.v4.buildResult')}</Badge>
                        <Badge size="sm" tone="neutral">{buildResult.hitTier || 'none'}</Badge>
                        <span className="font-mono text-ink-muted">{buildResult.durationMs} ms</span>
                      </div>
                      <div className="flex items-center gap-1.5 font-medium text-ink">
                        <span className="truncate">{buildResult.filename}</span>
                        <Badge size="sm" tone="info">{t('builder.v4.hitTier')} {buildResult.hitTier || 'none'}</Badge>
                      </div>
                      <div className="flex items-center gap-1 font-mono text-ink-secondary">
                        <span className="truncate">{buildResult.payloadId}</span>
                        <CopyButton text={buildResult.payloadId} className="h-4 w-4" />
                      </div>
                      {buildResult.password && (
                        <div className="text-ink-secondary">{t('builder.build.password')}: <code>{buildResult.password}</code></div>
                      )}
                    </div>
                  )}
                </div>
              </div>
            </CardContent>
          </Card>
          {keyringQuery.data && (
            <div className="flex flex-wrap items-center gap-2 text-[11px] text-ink-muted">
              <AlertTriangle className="h-3.5 w-3.5" aria-hidden />
              {t('builder.keyring.desc')} <code className="font-mono">{keyringQuery.data.active_key_id}</code>
            </div>
          )}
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
    </PageContainer>
  );
}
