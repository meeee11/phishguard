import { useEffect, useMemo, useState } from 'react';
import {
  Archive, ArrowLeft, ArrowRight, CheckCircle2, Cpu, FileCode2, Hammer,
  Lock, Radio, Save, Sparkles,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, Field, Input, Modal, NumberInput, Segmented,
} from '@/design-system';
import {
  buildArtifact, createAgentProfile, createDeliveryProfile, createRecipe,
  type AgentProfile, type AgentProfileConfig, type BuildArtifactMeta, type BuildRecipe,
  type CatalogResponse, type DeliveryProfile, type DeliveryProfileConfig,
} from '@/api/builder';
import type { BeaconListener } from '@/api/beacon';
import { triggerBlobDownload } from '@/api/client';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { DEFAULT_AGENT_FALLBACK } from './builderShared';

type WizardStep = 1 | 2 | 3;

interface QuickRecipeWizardModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initialListenerId?: string;
  catalog?: CatalogResponse;
  defaults?: { agent_profile: AgentProfileConfig; delivery_profile: DeliveryProfileConfig };
  agents: AgentProfile[];
  deliveries: DeliveryProfile[];
  listeners: BeaconListener[];
  onCompleted: (recipe: BuildRecipe, buildResult?: BuildArtifactMeta) => void;
}

function buildSyncedAgentConfig(
  base: AgentProfileConfig,
  selectedTypes: string[],
  catalog?: CatalogResponse,
  arch: 'x64' | 'x86' = 'x64',
): AgentProfileConfig {
  const byId = new Map((catalog?.modules ?? []).map(m => [m.id, m]));
  const modules = selectedTypes.map(typeId => {
    const spec = byId.get(typeId);
    const id = typeId.includes('.') ? typeId.split('.').pop()! : typeId;
    const fields = spec && spec.fields.length > 0 ? spec.fields.map(f => f.key) : undefined;
    return { id, type: typeId, ...(fields ? { fields } : {}) };
  });
  const instanceIds = modules.map(m => m.id);
  const layout: Record<string, unknown> = { records: '$records', timestamp: '$now', target: '$target_label' };
  for (const mod of modules) {
    if (mod.fields && mod.fields.length > 0) {
      const grp: Record<string, string> = {};
      for (const f of mod.fields) grp[f] = `$field(${mod.id}.${f})`;
      layout[mod.id] = grp;
    }
  }
  return {
    ...base,
    schema_version: 1,
    arch,
    source_mode: 'declarative',
    modules,
    actions: [
      ...(instanceIds.length > 0 ? [{ type: 'collect', params: { instances: instanceIds } }] : []),
      { type: 'send', params: { what: 'both' } },
      { type: 'exit', params: { code: 0 } },
    ],
    wire: {
      ...(base.wire ?? DEFAULT_AGENT_FALLBACK.wire),
      layout,
    },
  };
}

export function QuickRecipeWizardModal({
  open, onOpenChange, initialListenerId, catalog, defaults,
  agents, deliveries, listeners, onCompleted,
}: QuickRecipeWizardModalProps) {
  const { t } = useT();
  const [step, setStep] = useState<WizardStep>(1);
  const [busy, setBusy] = useState<'save' | 'build' | ''>('');
  const [error, setError] = useState('');

  // Step 1: Agent capability selection
  const [agentSource, setAgentSource] = useState<'new' | 'existing'>('new');
  const [existingAgentId, setExistingAgentId] = useState('');
  const [selectedModules, setSelectedModules] = useState<string[]>([]);

  // Step 2: Delivery packaging
  const [deliverySource, setDeliverySource] = useState<'new' | 'existing'>('new');
  const [existingDeliveryId, setExistingDeliveryId] = useState('');
  const [packaging, setPackaging] = useState<'zip_enc' | 'zip' | 'direct'>('zip_enc');
  const [entryFilename, setEntryFilename] = useState('report.exe');
  const [zipFilename, setZipFilename] = useState('{{target_label}}-bundle.zip');

  // Step 3: Listener & Recipe name
  const [listenerId, setListenerId] = useState('');
  const [callbackHost, setCallbackHost] = useState('');
  const [callbackPort, setCallbackPort] = useState(443);
  const [arch, setArch] = useState<'x64' | 'x86'>('x64');
  const [recipeName, setRecipeName] = useState('');

  // Simple modules without complex required nested params
  const toggleableModules = useMemo(() => {
    const simpleIds = new Set(['system.identity', 'system.os', 'system.network', 'screen.capture', 'process.list']);
    const list = (catalog?.modules ?? []).filter(m => simpleIds.has(m.id));
    return list.length > 0 ? list : (catalog?.modules ?? []).slice(0, 5);
  }, [catalog]);

  useEffect(() => {
    if (!open) return;
    setStep(1);
    setError('');
    setBusy('');

    const defaultModTypes = (defaults?.agent_profile.modules ?? []).map(m => m.type);
    const fallbackTypes = toggleableModules.slice(0, 3).map(m => m.id);
    setSelectedModules(defaultModTypes.length > 0 ? defaultModTypes : fallbackTypes);
    setAgentSource(agents.length > 0 ? 'existing' : 'new');
    setExistingAgentId(agents[0]?.id ?? '');

    setDeliverySource(deliveries.length > 0 ? 'existing' : 'new');
    setExistingDeliveryId(deliveries[0]?.id ?? '');
    setPackaging('zip_enc');
    setEntryFilename(defaults?.delivery_profile.nodes?.[0]?.filename || 'report.exe');
    setZipFilename(defaults?.delivery_profile.container?.filename || '{{target_label}}-bundle.zip');

    const pickedListener = (initialListenerId && listeners.some(l => l.id === initialListenerId))
      ? initialListenerId
      : (listeners.find(l => l.status === 'running')?.id ?? listeners[0]?.id ?? '');
    setListenerId(pickedListener);
    setCallbackHost('');
    setCallbackPort(443);
    setArch('x64');
    setRecipeName('');
  }, [open, initialListenerId, defaults, agents, deliveries, listeners, toggleableModules]);

  const toggleModule = (id: string) => {
    setSelectedModules(prev => (prev.includes(id) ? prev.filter(x => x !== id) : [...prev, id]));
  };

  const suggestedName = useMemo(() => {
    const aName = agentSource === 'existing'
      ? (agents.find(a => a.id === existingAgentId)?.name ?? 'Agent')
      : `${selectedModules.length}M Agent`;
    const dName = deliverySource === 'existing'
      ? (deliveries.find(d => d.id === existingDeliveryId)?.name ?? 'Delivery')
      : (packaging === 'direct' ? 'EXE' : packaging === 'zip_enc' ? 'AES-ZIP' : 'ZIP');
    return `${aName} · ${dName}`;
  }, [agentSource, agents, existingAgentId, selectedModules.length, deliverySource, deliveries, existingDeliveryId, packaging]);

  const canNextStep1 = agentSource === 'existing' ? Boolean(existingAgentId) : selectedModules.length > 0;
  const canNextStep2 = deliverySource === 'existing' ? Boolean(existingDeliveryId) : Boolean(entryFilename.trim());
  const canFinish = Boolean(listenerId || (callbackHost.trim() && callbackPort > 0));

  const submit = async (andBuild: boolean) => {
    setBusy(andBuild ? 'build' : 'save');
    setError('');
    try {
      let agentId = existingAgentId;
      if (agentSource === 'new') {
        const cfg = buildSyncedAgentConfig(
          defaults?.agent_profile ?? DEFAULT_AGENT_FALLBACK,
          selectedModules,
          catalog,
          arch,
        );
        const created = await createAgentProfile({
          name: `Agent-${new Date().toISOString().slice(11, 19).replaceAll(':', '')}`,
          description: selectedModules.join(', '),
          config: cfg,
        });
        agentId = created.id;
      }

      let deliveryId = existingDeliveryId;
      if (deliverySource === 'new') {
        const cleanEntry = entryFilename.trim() || 'report.exe';
        const cfg: DeliveryProfileConfig = packaging === 'direct'
          ? {
            schema_version: 1,
            entry: 'exe',
            nodes: [{ id: 'exe', type: 'executable', filename: cleanEntry }],
          }
          : {
            schema_version: 1,
            entry: 'exe',
            nodes: [
              { id: 'exe', type: 'executable', filename: cleanEntry },
              ...(packaging === 'zip_enc'
                ? [{ id: 'readme', type: 'text', filename: 'README.txt', content: 'Password: {{password}}\nTarget: {{target_label}}' }]
                : []),
            ],
            container: {
              type: 'zip',
              filename: zipFilename.trim() || '{{target_label}}-bundle.zip',
              compression: 'deflate',
              encryption: packaging === 'zip_enc' ? 'aes256' : 'none',
              password_mode: packaging === 'zip_enc' ? 'per_target' : 'none',
            },
          };
        const created = await createDeliveryProfile({
          name: `Delivery-${packaging}-${new Date().toISOString().slice(11, 19).replaceAll(':', '')}`,
          description: packaging === 'direct' ? cleanEntry : (zipFilename.trim() || 'bundle.zip'),
          config: cfg,
        });
        deliveryId = created.id;
      }

      const finalName = recipeName.trim() || suggestedName;
      const savedRecipe = await createRecipe({
        name: finalName,
        output_name: entryFilename.trim() || 'agent.exe',
        agent_profile_id: agentId,
        delivery_profile_id: deliveryId,
        listener_id: listenerId,
        callback_host: listenerId ? '' : callbackHost.trim(),
        callback_port: listenerId ? 0 : callbackPort,
        arch,
      });

      if (andBuild) {
        const artifact = await buildArtifact({
          recipe_id: savedRecipe.id,
          target_label: 'test',
          source: 'manual',
          expires_in_sec: 0,
        });
        triggerBlobDownload(artifact.blob, artifact.filename);
        toast.success(t('builder.build.success', { filename: artifact.filename, payloadId: artifact.payloadId }));
        onCompleted(savedRecipe, artifact);
      } else {
        toast.success(t('builder.wizard.created', { name: savedRecipe.name }));
        onCompleted(savedRecipe);
      }
      onOpenChange(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('builder.opFailed'));
    } finally {
      setBusy('');
    }
  };

  const steps: Array<{ id: WizardStep; label: string }> = [
    { id: 1, label: t('builder.wizard.step1') },
    { id: 2, label: t('builder.wizard.step2') },
    { id: 3, label: t('builder.wizard.step3') },
  ];

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      size="xl"
      title={(
        <span className="inline-flex items-center gap-2">
          <Sparkles className="h-4 w-4 text-brand" aria-hidden />
          {t('builder.wizard.title')}
        </span>
      )}
      description={t('builder.wizard.desc')}
      footer={(
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <div>
            {step > 1 && (
              <Button size="sm" variant="secondary" disabled={Boolean(busy)} onClick={() => setStep((step - 1) as WizardStep)}>
                <ArrowLeft className="h-3.5 w-3.5" />{t('builder.wizard.prev')}
              </Button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => onOpenChange(false)}>
              {t('common.cancel')}
            </Button>
            {step < 3 ? (
              <Button
                size="sm"
                variant="primary"
                disabled={step === 1 ? !canNextStep1 : !canNextStep2}
                onClick={() => setStep((step + 1) as WizardStep)}
              >
                {t('builder.wizard.next')}<ArrowRight className="h-3.5 w-3.5" />
              </Button>
            ) : (
              <>
                <Button size="sm" variant="secondary" loading={busy === 'save'} disabled={Boolean(busy) || !canFinish} onClick={() => void submit(false)}>
                  <Save className="h-3.5 w-3.5" />{t('builder.wizard.createOnly')}
                </Button>
                <Button size="sm" variant="primary" loading={busy === 'build'} disabled={Boolean(busy) || !canFinish} onClick={() => void submit(true)}>
                  <Hammer className="h-3.5 w-3.5" />{t('builder.wizard.createAndBuild')}
                </Button>
              </>
            )}
          </div>
        </div>
      )}
    >
      <div className="space-y-5">
        {/* Stepper Bar */}
        <div className="grid grid-cols-3 gap-2">
          {steps.map(s => {
            const active = s.id === step;
            const done = s.id < step;
            return (
              <button
                key={s.id}
                type="button"
                onClick={() => { if (s.id < step) setStep(s.id); }}
                className={cn(
                  'flex items-center justify-between rounded-xl border px-3.5 py-2.5 text-left text-xs font-semibold transition-colors',
                  active
                    ? 'border-brand bg-brand-soft/45 text-brand-ink'
                    : done
                      ? 'border-success-border/70 bg-success-soft/30 text-success-ink'
                      : 'border-border bg-surface-muted/30 text-ink-muted',
                )}
              >
                <span className="truncate">{s.label}</span>
                {done && <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />}
              </button>
            );
          })}
        </div>

        {error && <Alert tone="danger" title={error} />}

        {/* STEP 1: Agent Capabilities */}
        {step === 1 && (
          <div className="space-y-4">
            {agents.length > 0 && (
              <Segmented<'new' | 'existing'>
                size="sm"
                value={agentSource}
                onChange={setAgentSource}
                options={[
                  { value: 'new', label: t('builder.wizard.agentModePreset') },
                  { value: 'existing', label: t('builder.wizard.agentModeExisting'), count: agents.length },
                ]}
              />
            )}

            {agentSource === 'existing' && agents.length > 0 ? (
              <div className="grid gap-2.5 sm:grid-cols-2">
                {agents.map(a => {
                  const picked = existingAgentId === a.id;
                  return (
                    <button
                      key={a.id}
                      type="button"
                      onClick={() => setExistingAgentId(a.id)}
                      className={cn(
                        'flex items-start gap-3 rounded-xl border p-3.5 text-left transition-all',
                        picked
                          ? 'border-brand bg-brand-soft/40 ring-1 ring-brand/25'
                          : 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover/40',
                      )}
                    >
                      <span className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-info-border/70 bg-info-soft text-info-ink">
                        <Cpu className="h-4 w-4" />
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate text-sm font-semibold text-ink">{a.name}</span>
                          <Badge size="sm" tone={picked ? 'brand' : 'neutral'}>r{a.revision}</Badge>
                        </div>
                        <p className="mt-0.5 text-xs text-ink-muted">
                          {t('builder.profile.agentMeta', {
                            arch: a.arch || 'x64',
                            modules: (a.config?.modules ?? []).length,
                            actions: (a.config?.actions ?? []).length,
                          })}
                        </p>
                      </div>
                    </button>
                  );
                })}
              </div>
            ) : (
              <div className="space-y-3">
                <p className="text-xs font-medium text-ink-secondary">{t('builder.wizard.fineTuneModules')}</p>
                <div className="grid gap-2.5 sm:grid-cols-2">
                  {toggleableModules.map(mod => {
                    const active = selectedModules.includes(mod.id);
                    return (
                      <button
                        key={mod.id}
                        type="button"
                        onClick={() => toggleModule(mod.id)}
                        className={cn(
                          'flex items-start justify-between gap-3 rounded-xl border p-3.5 text-left transition-all',
                          active
                            ? 'border-brand bg-brand-soft/35 ring-1 ring-brand/20'
                            : 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover/40',
                        )}
                      >
                        <div className="min-w-0">
                          <div className="flex items-center gap-2">
                            <span className="text-sm font-semibold text-ink">{mod.label}</span>
                            <code className="font-mono text-[10px] text-ink-muted">{mod.id}</code>
                          </div>
                          <p className="mt-1 text-xs leading-relaxed text-ink-muted">{mod.description}</p>
                        </div>
                        <Badge size="sm" tone={active ? 'brand' : 'neutral'}>
                          {active ? t('builder.agent.enabled') : '+'}
                        </Badge>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}
          </div>
        )}

        {/* STEP 2: Delivery Packaging */}
        {step === 2 && (
          <div className="space-y-4">
            {deliveries.length > 0 && (
              <Segmented<'new' | 'existing'>
                size="sm"
                value={deliverySource}
                onChange={setDeliverySource}
                options={[
                  { value: 'new', label: t('builder.wizard.deliveryModePreset') },
                  { value: 'existing', label: t('builder.wizard.deliveryModeExisting'), count: deliveries.length },
                ]}
              />
            )}

            {deliverySource === 'existing' && deliveries.length > 0 ? (
              <div className="grid gap-2.5 sm:grid-cols-2">
                {deliveries.map(d => {
                  const picked = existingDeliveryId === d.id;
                  return (
                    <button
                      key={d.id}
                      type="button"
                      onClick={() => setExistingDeliveryId(d.id)}
                      className={cn(
                        'flex items-start gap-3 rounded-xl border p-3.5 text-left transition-all',
                        picked
                          ? 'border-brand bg-brand-soft/40 ring-1 ring-brand/25'
                          : 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover/40',
                      )}
                    >
                      <span className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-brand-border/70 bg-brand-soft text-brand-ink">
                        <Archive className="h-4 w-4" />
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate text-sm font-semibold text-ink">{d.name}</span>
                          <Badge size="sm" tone={picked ? 'brand' : 'neutral'}>r{d.revision}</Badge>
                        </div>
                        <p className="mt-0.5 text-xs text-ink-muted">
                          {t('builder.profile.deliveryMeta', {
                            container: d.config?.container?.type === 'zip' ? 'ZIP' : 'Direct',
                            nodes: (d.config?.nodes ?? []).length,
                          })}
                        </p>
                      </div>
                    </button>
                  );
                })}
              </div>
            ) : (
              <div className="space-y-4">
                <div className="grid gap-3 sm:grid-cols-3">
                  {([
                    {
                      id: 'zip_enc' as const,
                      title: t('builder.preset.delivery.zipEnc.title'),
                      desc: t('builder.preset.delivery.zipEnc.desc'),
                      icon: Lock,
                      recommended: true,
                    },
                    {
                      id: 'zip' as const,
                      title: t('builder.delivery.containerZip'),
                      desc: 'Deflate ZIP',
                      icon: Archive,
                    },
                    {
                      id: 'direct' as const,
                      title: t('builder.preset.delivery.direct.title'),
                      desc: t('builder.preset.delivery.direct.desc'),
                      icon: FileCode2,
                    },
                  ]).map(card => {
                    const Icon = card.icon;
                    const active = packaging === card.id;
                    return (
                      <button
                        key={card.id}
                        type="button"
                        onClick={() => setPackaging(card.id)}
                        className={cn(
                          'flex flex-col justify-between gap-2 rounded-xl border p-3.5 text-left transition-all',
                          active
                            ? 'border-brand bg-brand-soft/40 ring-1 ring-brand/25'
                            : 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover/40',
                        )}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="flex h-8 w-8 items-center justify-center rounded-lg border border-border bg-surface-muted text-ink-secondary">
                            <Icon className="h-4 w-4" />
                          </span>
                          {card.recommended && <Badge size="sm" tone="brand">{t('builder.preset.recommended')}</Badge>}
                        </div>
                        <div>
                          <div className="text-xs font-semibold text-ink">{card.title}</div>
                          <p className="mt-1 text-[11px] leading-relaxed text-ink-muted">{card.desc}</p>
                        </div>
                      </button>
                    );
                  })}
                </div>

                <div className="grid gap-3 rounded-xl border border-border bg-surface-muted/25 p-3.5 sm:grid-cols-2">
                  <Field label={t('builder.wizard.deliveryFilename')}>
                    <Input className="font-mono text-xs" value={entryFilename} onChange={e => setEntryFilename(e.target.value)} />
                  </Field>
                  {packaging !== 'direct' && (
                    <Field label={t('builder.wizard.zipFilename')}>
                      <Input className="font-mono text-xs" value={zipFilename} onChange={e => setZipFilename(e.target.value)} />
                    </Field>
                  )}
                </div>
              </div>
            )}
          </div>
        )}

        {/* STEP 3: Listener & Name */}
        {step === 3 && (
          <div className="space-y-4">
            <div className="space-y-2.5">
              <div className="text-xs font-semibold text-ink">{t('builder.wizard.selectListener')}</div>
              {listeners.length > 0 ? (
                <div className="grid gap-2.5 sm:grid-cols-2">
                  {listeners.map(l => {
                    const active = listenerId === l.id;
                    return (
                      <button
                        key={l.id}
                        type="button"
                        onClick={() => setListenerId(active ? '' : l.id)}
                        className={cn(
                          'flex items-start gap-3 rounded-xl border p-3 text-left transition-all',
                          active
                            ? 'border-brand bg-brand-soft/40 ring-1 ring-brand/25'
                            : 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover/40',
                        )}
                      >
                        <span className={cn(
                          'mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border',
                          l.status === 'running' ? 'border-success-border bg-success-soft text-success-ink' : 'border-border bg-surface-muted text-ink-muted',
                        )}>
                          <Radio className="h-4 w-4" />
                        </span>
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center justify-between gap-2">
                            <span className="truncate text-xs font-semibold text-ink">{l.name}</span>
                            <Badge size="sm" tone={l.status === 'running' ? 'success' : 'neutral'} dot>
                              {l.status === 'running' ? t('beacon.listenerRunning') : t('beacon.listenerStopped')}
                            </Badge>
                          </div>
                          <p className="mt-1 font-mono text-[11px] text-ink-muted">
                            {l.callback_host || l.bind_addr}:{l.port}
                          </p>
                        </div>
                      </button>
                    );
                  })}
                </div>
              ) : (
                <Alert
                  tone="info"
                  title={t('builder.wizard.noListenerTitle')}
                >
                  {t('builder.wizard.noListenerDesc')}
                </Alert>
              )}

              {!listenerId && (
                <div className="grid gap-3 rounded-xl border border-border bg-surface-muted/25 p-3.5 sm:grid-cols-[1fr_140px]">
                  <Field label={t('builder.recipe.callbackHost')} required>
                    <Input
                      className="font-mono text-xs"
                      value={callbackHost}
                      onChange={e => setCallbackHost(e.target.value)}
                      placeholder="192.168.1.10"
                    />
                  </Field>
                  <Field label={t('beacon.fieldPort')} required>
                    <NumberInput min={1} max={65535} value={callbackPort} onValueChange={setCallbackPort} className="font-mono text-xs" />
                  </Field>
                </div>
              )}
            </div>

            <div className="grid gap-3 rounded-xl border border-border bg-surface-muted/25 p-4 sm:grid-cols-[1fr_auto]">
              <Field label={t('builder.recipe.name')}>
                <Input
                  value={recipeName}
                  onChange={e => setRecipeName(e.target.value)}
                  placeholder={suggestedName}
                />
              </Field>
              <Field label={t('builder.recipe.arch')}>
                <Segmented<'x64' | 'x86'>
                  size="sm"
                  value={arch}
                  onChange={setArch}
                  options={[
                    { value: 'x64', label: 'x64' },
                    { value: 'x86', label: 'x86' },
                  ]}
                />
              </Field>
            </div>
          </div>
        )}
      </div>
    </Modal>
  );
}
