import { useEffect, useMemo, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { useConfirm } from '@/design-system';
import { getErrorMessage } from '@/api/client';
import {
  createProfile, createRuntimeHeader, deleteProfile, deleteRuntimeHeader, getBuilderDefaults,
  getProfile, updateProfile, updateRuntimeHeader,
  type BehaviorProfileConfig, type PackagingProfileConfig,
  type ProfileKind, type ProfileRecord, type ResourceKind, type RuntimeHeader,
  type RuntimeHeadersResponse, type TransportPreset, type TransportProfileConfig,
} from '@/api/builder';

type BuilderDefaultsData = Awaited<ReturnType<typeof getBuilderDefaults>>;
import { queryKeys } from '@/api/queryKeys';
import { useT } from '@/i18n';
import type { TransportOption } from './BuilderRecipePanel';
import {
  DEFAULT_BEHAVIOR_FALLBACK, DEFAULT_CUSTOM_HEADER_SKELETON, DEFAULT_PACKAGING_FALLBACK,
  DEFAULT_TRANSPORT_FALLBACK, missingRequiredFields, prettyJson, schemaValidationErrors,
  type BuilderEditorMode,
} from './builderShared';
import {
  canonicalStringify, hasSummaryOnlyFiles, normalizeBehaviorConfigClient, validateBehaviorWorkspaceClient,
} from './workspaceShared';

function safeParse<T>(text: string): T | null {
  try { return JSON.parse(text) as T; } catch { return null; }
}

export function builtinTransportId(codec: string): string {
  if (codec === 'json_b64') return 'builtin-https-json@v1';
  if (codec === 'form_b64') return 'builtin-https-form@v1';
  return 'builtin-https-raw@v1';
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

interface UseBuilderProfileEditorsParams {
  behaviors: ProfileRecord<BehaviorProfileConfig>[];
  behaviorsLoaded: boolean;
  packagings: ProfileRecord<PackagingProfileConfig>[];
  packagingsLoaded: boolean;
  transports: ProfileRecord<TransportProfileConfig>[];
  customTransports: ProfileRecord<TransportProfileConfig>[];
  allTransports: TransportOption[];
  builtinTransports: TransportPreset[];
  builtinHeaders: RuntimeHeader[];
  customHeaders: RuntimeHeader[];
  headersLoaded: boolean;
  defaultsData?: BuilderDefaultsData;
  schemaBehavior?: Record<string, unknown>;
  schemaPackaging?: Record<string, unknown>;
  schemaTransport?: Record<string, unknown>;
  setError: (msg: string) => void;
  setBusy: (busy: string) => void;
  invalidateKind: (kind: ResourceKind) => void;
  onBehaviorSaved?: (id: string) => void;
  onPackagingSaved?: (id: string) => void;
}

export function useBuilderProfileEditors({
  behaviors, behaviorsLoaded, packagings, packagingsLoaded,
  transports, customTransports, allTransports, builtinTransports,
  builtinHeaders, customHeaders, headersLoaded, defaultsData,
  schemaBehavior, schemaPackaging, schemaTransport,
  setError, setBusy, invalidateKind, onBehaviorSaved, onPackagingSaved,
}: UseBuilderProfileEditorsParams) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const qc = useQueryClient();
  const errText = (e: unknown): string => getErrorMessage(e, t('common.opFailed'));

  // Behavior
  const [behaviorEditId, setBehaviorEditId] = useState('');
  const [behaviorRevision, setBehaviorRevision] = useState<number | undefined>(undefined);
  const [behaviorName, setBehaviorName] = useState('');
  const [behaviorDesc, setBehaviorDesc] = useState('');
  const [behaviorDraft, setBehaviorDraft] = useState<BehaviorProfileConfig>(DEFAULT_BEHAVIOR_FALLBACK);
  const [behaviorLoadedConfig, setBehaviorLoadedConfig] = useState<BehaviorProfileConfig>(DEFAULT_BEHAVIOR_FALLBACK);
  const behaviorDraftVersionRef = useRef(0);
  const behaviorFetchSeqRef = useRef(0);

  // Headers
  const [headerSelectedName, setHeaderSelectedName] = useState('agent_runtime.h');
  const [headerIsBuiltin, setHeaderIsBuiltin] = useState(true);
  const [headerIsNew, setHeaderIsNew] = useState(false);
  const [headerName, setHeaderName] = useState('');
  const [headerDesc, setHeaderDesc] = useState('');
  const [headerContent, setHeaderContent] = useState('');

  // Packaging
  const [packagingMode, setPackagingMode] = useState<BuilderEditorMode>('visual');
  const [packagingEditId, setPackagingEditId] = useState('');
  const [packagingRevision, setPackagingRevision] = useState<number | undefined>(undefined);
  const [packagingName, setPackagingName] = useState('');
  const [packagingDesc, setPackagingDesc] = useState('');
  const [packagingDraft, setPackagingDraft] = useState<PackagingProfileConfig>(DEFAULT_PACKAGING_FALLBACK);
  const [packagingText, setPackagingText] = useState(() => prettyJson(DEFAULT_PACKAGING_FALLBACK));

  // Transport
  const [transportSelectedId, setTransportSelectedId] = useState('builtin-https-raw@v1');
  const [transportIsBuiltin, setTransportIsBuiltin] = useState(true);
  const [transportRevision, setTransportRevision] = useState<number | undefined>(undefined);
  const [transportName, setTransportName] = useState('');
  const [transportDesc, setTransportDesc] = useState('');
  const [transportDraft, setTransportDraft] = useState<TransportProfileConfig>(DEFAULT_TRANSPORT_FALLBACK);
  const [transportInlineInvalid, setTransportInlineInvalid] = useState(false);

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

  const openPackaging = (rec?: ProfileRecord<PackagingProfileConfig>) => {
    setPackagingMode('visual');
    setPackagingEditId(rec?.id ?? '');
    setPackagingRevision(rec?.revision);
    setPackagingName(rec?.name ?? '');
    setPackagingDesc(rec?.description ?? '');
    const cfg = rec?.config ?? defaultsData?.packaging_profile ?? DEFAULT_PACKAGING_FALLBACK;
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

  const applyRestoredTransport = (rec: ProfileRecord<TransportProfileConfig>) => {
    setTransportInlineInvalid(false);
    setTransportSelectedId(rec.id);
    setTransportIsBuiltin(false);
    setTransportRevision(rec.revision);
    setTransportName(rec.name);
    setTransportDesc(rec.description);
    setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...rec.config });
  };

  const newCustomTransport = (baseConfig?: TransportProfileConfig, baseLabel?: string) => {
    setTransportInlineInvalid(false);
    setTransportSelectedId('');
    setTransportIsBuiltin(false);
    setTransportRevision(undefined);
    setTransportName(baseLabel ?? '');
    setTransportDesc('');
    const base = baseConfig ?? defaultsData?.transport_profile ?? DEFAULT_TRANSPORT_FALLBACK;
    setTransportDraft({ ...DEFAULT_TRANSPORT_FALLBACK, ...base, builtin: false });
  };

  const headersSeededRef = useRef(false);
  useEffect(() => {
    if (headersSeededRef.current || !headersLoaded || builtinHeaders.length === 0) return;
    headersSeededRef.current = true;
    const hit = builtinHeaders.find(h => h.name === headerSelectedName) ?? builtinHeaders[0]!;
    setHeaderSelectedName(hit.name);
    setHeaderIsBuiltin(true);
    setHeaderIsNew(false);
    setHeaderName(hit.name);
    setHeaderDesc(hit.description);
    setHeaderContent(hit.content);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [headersLoaded, builtinHeaders]);

  const behaviorSeededRef = useRef(false);
  useEffect(() => {
    if (behaviorSeededRef.current || !behaviorsLoaded) return;
    behaviorSeededRef.current = true;
    openBehavior(behaviors[0]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [behaviors, behaviorsLoaded]);

  const packagingSeededRef = useRef(false);
  useEffect(() => {
    if (packagingSeededRef.current || !packagingsLoaded) return;
    if (packagings.length > 0) {
      packagingSeededRef.current = true;
      openPackaging(packagings[0]);
    } else if (defaultsData) {
      packagingSeededRef.current = true;
      openPackaging();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [packagings, packagingsLoaded, defaultsData]);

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
      const missing = missingRequiredFields(schemaBehavior, cfg);
      if (missing.length) throw new Error(t('builder.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaBehavior, cfg);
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
      onBehaviorSaved?.(saved.id);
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
      const missing = missingRequiredFields(schemaPackaging, cfg);
      if (missing.length) throw new Error(t('builder.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaPackaging, cfg);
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
      onPackagingSaved?.(saved.id);
      toast.success(t('builder.profile.saved', { kind: t('builder.tab.packaging') }));
      invalidateKind('packaging');
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const changePackagingMode = (mode: BuilderEditorMode) => {
    if (mode === packagingMode) return;
    if (mode === 'json') {
      setPackagingText(prettyJson(packagingDraft));
      setPackagingMode('json');
      return;
    }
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
    const schemaErrs = schemaValidationErrors(schemaPackaging, parsed);
    if (schemaErrs.length > 0) {
      setError(schemaErrs[0] ?? t('builder.packagingVisualInvalid'));
      return;
    }
    setError('');
    setPackagingDraft(parsed as PackagingProfileConfig);
    setPackagingMode('visual');
  };

  const saveTransport = async () => {
    setBusy('save-transport');
    setError('');
    try {
      if (!transportName.trim()) throw new Error(t('builder.nameRequired'));
      if (transportInlineInvalid) throw new Error(t('builder.inlineJsonInvalid'));
      const missing = missingRequiredFields(schemaTransport, transportDraft);
      if (missing.length) throw new Error(t('builder.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaTransport, transportDraft);
      if (schemaErrors.length) throw new Error(schemaErrors[0]);
      const editId = transportIsBuiltin ? '' : transportSelectedId;
      const body = {
        name: transportName.trim(), description: transportDesc.trim(), config: transportDraft,
        ...(editId && transportRevision !== undefined ? { expected_revision: transportRevision } : {}),
      };
      const saved = editId
        ? await updateProfile<TransportProfileConfig>('transport', editId, body)
        : await createProfile<TransportProfileConfig>('transport', body);
      applyRestoredTransport(saved);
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
      if (fallback) selectHeaderInTab(fallback.name, true);
      else newCustomHeader();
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

  const adoptProfileDraft = (kind: ProfileKind, draft: unknown) => {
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
    }
  };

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

  const headerDirty = useMemo(() => {
    if (headerIsBuiltin) return false;
    if (headerIsNew) {
      return Boolean(headerName.trim() || headerDesc.trim() || headerContent !== DEFAULT_CUSTOM_HEADER_SKELETON);
    }
    const saved = customHeaders.find(h => h.name === headerSelectedName);
    if (!saved) return false;
    return saved.description !== headerDesc || saved.content !== headerContent;
  }, [headerIsBuiltin, headerIsNew, headerName, headerDesc, headerContent, customHeaders, headerSelectedName]);

  const openBehaviorFromDeepLink = (rec: ProfileRecord<BehaviorProfileConfig>) => {
    behaviorSeededRef.current = true;
    openBehavior(rec);
  };

  const selectHeaderFromDeepLink = (targetName: string, builtin: boolean) => {
    headersSeededRef.current = true;
    selectHeaderInTab(targetName, builtin);
  };

  const openPackagingFromDeepLink = (rec: ProfileRecord<PackagingProfileConfig>) => {
    packagingSeededRef.current = true;
    openPackaging(rec);
  };

  return {
    behavior: {
      editId: behaviorEditId,
      revision: behaviorRevision,
      name: behaviorName,
      desc: behaviorDesc,
      draft: behaviorDraft,
      dirty: behaviorDirty,
      setName: setBehaviorName,
      setDesc: setBehaviorDesc,
      setDraft: (cfg: BehaviorProfileConfig) => {
        behaviorDraftVersionRef.current += 1;
        setBehaviorDraft(cfg);
      },
      open: openBehavior,
      openFromDeepLink: openBehaviorFromDeepLink,
      save: saveBehavior,
    },
    headers: {
      selectedName: headerSelectedName,
      isBuiltin: headerIsBuiltin,
      isNew: headerIsNew,
      name: headerName,
      desc: headerDesc,
      content: headerContent,
      dirty: headerDirty,
      setName: setHeaderName,
      setDesc: setHeaderDesc,
      setContent: setHeaderContent,
      select: selectHeaderInTab,
      selectFromDeepLink: selectHeaderFromDeepLink,
      createNew: newCustomHeader,
      save: saveHeader,
      remove: removeHeader,
    },
    packaging: {
      mode: packagingMode,
      editId: packagingEditId,
      revision: packagingRevision,
      name: packagingName,
      desc: packagingDesc,
      draft: packagingDraft,
      text: packagingText,
      dirty: packagingDirty,
      setName: setPackagingName,
      setDesc: setPackagingDesc,
      setDraft: setPackagingDraft,
      setText: setPackagingText,
      changeMode: changePackagingMode,
      open: openPackaging,
      openFromDeepLink: openPackagingFromDeepLink,
      save: savePackaging,
    },
    transport: {
      selectedId: transportSelectedId,
      isBuiltin: transportIsBuiltin,
      revision: transportRevision,
      name: transportName,
      desc: transportDesc,
      draft: transportDraft,
      dirty: transportDirty,
      setName: setTransportName,
      setDesc: setTransportDesc,
      setDraft: setTransportDraft,
      setInlineInvalid: setTransportInlineInvalid,
      select: selectTransportInTab,
      createNew: newCustomTransport,
      applyRestored: applyRestoredTransport,
      save: saveTransport,
    },
    removeProfile,
    adoptProfileDraft,
  };
}
