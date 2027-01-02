import { useEffect, useMemo, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { useConfirm } from '@/design-system';
import { getErrorMessage, triggerBlobDownload } from '@/api/client';
import {
  buildArtifact, checkBuild, createRecipe, deleteRecipe, updateRecipe,
  type BehaviorProfileConfig, type BuildCheckResponse, type BuildRecipe,
  type PackagingProfileConfig, type ProfileRecord, type ResourceKind, type SaveRecipeRequest,
} from '@/api/builder';
import { queryKeys } from '@/api/queryKeys';
import { useT } from '@/i18n';
import type { BuildResultSummary, RecipeRefsDraft } from './BuilderRecipePanel';
import { missingRequiredFields, schemaValidationErrors, type BuilderTab } from './builderShared';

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

interface UseBuilderRecipeEditorParams {
  tab: BuilderTab;
  initialListenerParam: string;
  recipes: BuildRecipe[];
  behaviors: ProfileRecord<BehaviorProfileConfig>[];
  packagings: ProfileRecord<PackagingProfileConfig>[];
  schemaRecipe?: Record<string, unknown>;
  setError: (msg: string) => void;
  setBusy: (busy: string) => void;
  invalidateKind: (kind: ResourceKind) => void;
}

export function useBuilderRecipeEditor({
  tab, initialListenerParam, recipes, behaviors, packagings, schemaRecipe,
  setError, setBusy, invalidateKind,
}: UseBuilderRecipeEditorParams) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const qc = useQueryClient();
  const errText = (e: unknown): string => getErrorMessage(e, t('common.opFailed'));

  const [recipeId, setRecipeId] = useState('');
  const [recipeRevision, setRecipeRevision] = useState<number | undefined>(undefined);
  const [recipeName, setRecipeName] = useState('');
  const [recipeDesc, setRecipeDesc] = useState('');
  const [recipeArch, setRecipeArch] = useState<'x64' | 'x86'>('x64');
  const [recipeOutput, setRecipeOutput] = useState('report.exe');
  const [recipeRefs, setRecipeRefs] = useState<RecipeRefsDraft>(defaultRefs);
  const deepLinkListenerRef = useRef(initialListenerParam);
  const [listenerId, setListenerId] = useState(initialListenerParam);
  const [callbackHost, setCallbackHost] = useState('');
  const [callbackPort, setCallbackPort] = useState(0);
  const [targetLabel, setTargetLabel] = useState('test@example.test');
  const [expiresInSec, setExpiresInSec] = useState(0);
  const [checkResult, setCheckResult] = useState<BuildCheckResponse | null>(null);
  const [buildResult, setBuildResult] = useState<BuildResultSummary | null>(null);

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
      const missing = missingRequiredFields(schemaRecipe, schemaInput);
      if (missing.length) throw new Error(t('builder.requiredMissing', { fields: missing.join(', ') }));
      const schemaErrors = schemaValidationErrors(schemaRecipe, schemaInput);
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

  const adoptRecipeDraft = (draft: unknown) => {
    const r = draft as BuildRecipe;
    setRecipeName(r.name ?? '');
    setRecipeDesc(r.description ?? '');
    if (r.arch === 'x64' || r.arch === 'x86') setRecipeArch(r.arch);
    if (r.output_name) setRecipeOutput(r.output_name);
    if (r.refs) setRecipeRefs(prev => ({
      behavior: r.refs.behavior ? { id: r.refs.behavior.id, revision: 0, pin: 'latest' } : prev.behavior,
      packaging: r.refs.packaging ? { id: r.refs.packaging.id, revision: 0, pin: 'latest' } : prev.packaging,
      transport: r.refs.transport ? { id: r.refs.transport.id, revision: 0, pin: 'latest' } : prev.transport,
    }));
    if (r.endpoint) {
      setListenerId(r.endpoint.listener_id ?? '');
      setCallbackHost(r.endpoint.callback_host ?? '');
      setCallbackPort(r.endpoint.callback_port ?? 0);
    }
  };

  const dirty = useMemo(() => {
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

  return {
    id: recipeId,
    revision: recipeRevision,
    name: recipeName,
    desc: recipeDesc,
    arch: recipeArch,
    output: recipeOutput,
    refs: recipeRefs,
    listenerId,
    callbackHost,
    callbackPort,
    targetLabel,
    expiresInSec,
    checkResult,
    buildResult,
    dirty,
    setName: setRecipeName,
    setDesc: setRecipeDesc,
    setArch: setRecipeArch,
    setOutput: setRecipeOutput,
    setRefs: setRecipeRefs,
    setListenerId,
    setCallbackHost,
    setCallbackPort,
    setTargetLabel,
    setExpiresInSec,
    load: loadRecipe,
    createNew: newRecipe,
    save: saveRecipe,
    precheck,
    runBuild,
    remove: deleteCurrentRecipe,
    adoptDraft: adoptRecipeDraft,
  };
}
