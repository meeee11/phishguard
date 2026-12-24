import { useEffect, useMemo, useState } from 'react';
import { ArrowRight } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Field, Input, Modal, ModalFooter, NumberInput, Segmented, Select,
} from '@/design-system';
import {
  createRecipe, updateRecipe,
  type AgentProfile, type BuildRecipe, type DeliveryProfile,
} from '@/api/builder';
import type { BeaconListener } from '@/api/beacon';
import { useT } from '@/i18n';

interface RecipeFormModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editing: BuildRecipe | null;
  agents: AgentProfile[];
  deliveries: DeliveryProfile[];
  listeners: BeaconListener[];
  onSaved: (recipe: BuildRecipe) => void;
  onJumpTab: (tab: 'agents' | 'deliveries') => void;
}

interface RecipeDraft {
  name: string;
  description: string;
  output_name: string;
  agent_profile_id: string;
  delivery_profile_id: string;
  listener_id: string;
  callback_host: string;
  callback_port: number;
  arch: 'x64' | 'x86';
}

export function RecipeFormModal({
  open, onOpenChange, editing, agents, deliveries, listeners, onSaved, onJumpTab,
}: RecipeFormModalProps) {
  const { t } = useT();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [form, setForm] = useState<RecipeDraft>({
    name: '',
    description: '',
    output_name: 'agent.exe',
    agent_profile_id: '',
    delivery_profile_id: '',
    listener_id: '',
    callback_host: '',
    callback_port: 0,
    arch: 'x64',
  });

  useEffect(() => {
    if (!open) return;
    setError('');
    if (editing) {
      setForm({
        name: editing.name,
        description: editing.description,
        output_name: editing.output_name || 'agent.exe',
        agent_profile_id: editing.agent_profile_id,
        delivery_profile_id: editing.delivery_profile_id,
        listener_id: editing.listener_id,
        callback_host: editing.callback_host,
        callback_port: editing.callback_port,
        arch: editing.arch === 'x86' ? 'x86' : 'x64',
      });
    } else {
      setForm({
        name: '',
        description: '',
        output_name: 'agent.exe',
        agent_profile_id: agents[0]?.id ?? '',
        delivery_profile_id: deliveries[0]?.id ?? '',
        listener_id: listeners[0]?.id ?? '',
        callback_host: '',
        callback_port: 0,
        arch: 'x64',
      });
    }
  }, [open, editing, agents, deliveries, listeners]);

  const agentOptions = useMemo(
    () => agents.map(a => ({
      value: a.id,
      label: `${a.name} (r${a.revision})`,
      description: a.description || `${a.arch || 'x64'} · ${(a.config?.modules ?? []).length} modules`,
    })),
    [agents],
  );

  const deliveryOptions = useMemo(
    () => deliveries.map(d => ({
      value: d.id,
      label: `${d.name} (r${d.revision})`,
      description: d.description || `${d.config?.container?.type === 'zip' ? 'ZIP' : 'Direct'} · ${(d.config?.nodes ?? []).length} nodes`,
    })),
    [deliveries],
  );

  const listenerOptions = useMemo(
    () => [
      { value: '', label: t('builder.recipe.listenerNone') },
      ...listeners.map(l => ({
        value: l.id,
        label: l.name,
        description: `${l.callback_host || l.bind_addr}:${l.port} · ${l.status === 'running' ? t('beacon.listenerRunning') : t('beacon.listenerStopped')}`,
      })),
    ],
    [listeners, t],
  );

  const canSubmit = Boolean(form.name.trim() && form.agent_profile_id && form.delivery_profile_id);

  const handleSubmit = async () => {
    setBusy(true);
    setError('');
    try {
      const body = {
        name: form.name.trim(),
        description: form.description.trim(),
        output_name: form.output_name.trim() || 'agent.exe',
        agent_profile_id: form.agent_profile_id,
        delivery_profile_id: form.delivery_profile_id,
        listener_id: form.listener_id,
        callback_host: form.callback_host.trim(),
        callback_port: form.callback_port > 0 ? form.callback_port : 0,
        arch: form.arch,
        ...(editing ? { expected_revision: editing.revision } : {}),
      };
      const saved = editing
        ? await updateRecipe(editing.id, body)
        : await createRecipe(body);
      toast.success(t('builder.recipe.saved'));
      onSaved(saved);
      onOpenChange(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('builder.opFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      size="lg"
      title={editing ? t('builder.recipe.modalEditTitle') : t('builder.recipe.modalCreateTitle')}
      description={t('builder.recipe.modalDesc')}
      footer={(
        <ModalFooter
          onCancel={() => onOpenChange(false)}
          onConfirm={() => void handleSubmit()}
          confirmLabel={editing ? t('builder.recipe.update') : t('builder.recipe.create')}
          confirmLoading={busy}
          confirmDisabled={!canSubmit}
        />
      )}
    >
      <div className="space-y-5">
        {error && <Alert tone="danger" title={error} />}

        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('builder.recipe.name')} required>
            <Input
              value={form.name}
              onChange={e => setForm({ ...form, name: e.target.value })}
              placeholder={t('builder.recipe.namePh')}
            />
          </Field>
          <Field label={t('builder.recipe.outputName')}>
            <Input
              value={form.output_name}
              onChange={e => setForm({ ...form, output_name: e.target.value })}
              placeholder="agent.exe"
              className="font-mono text-xs"
            />
          </Field>
          <Field label={t('builder.recipe.desc')} className="sm:col-span-2">
            <Input
              value={form.description}
              onChange={e => setForm({ ...form, description: e.target.value })}
              placeholder={t('builder.recipe.descPh')}
            />
          </Field>
        </div>

        <div className="space-y-3 rounded-xl border border-border bg-surface-muted/25 p-4">
          <h4 className="text-xs font-semibold text-ink">{t('builder.recipe.sectionBindings')}</h4>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field
              label={t('builder.recipe.agentProfile')}
              required
              hint={agents.length === 0 ? (
                <span>
                  {t('builder.recipe.emptyProfilesHint', { kind: t('builder.tab.agents') })}
                  <button
                    type="button"
                    className="inline-flex items-center gap-0.5 font-medium text-brand-ink hover:underline"
                    onClick={() => { onOpenChange(false); onJumpTab('agents'); }}
                  >
                    {t('builder.recipe.goCreateProfile')}
                    <ArrowRight className="h-3 w-3" />
                  </button>
                </span>
              ) : undefined}
            >
              <Select
                value={form.agent_profile_id}
                onValueChange={v => setForm({ ...form, agent_profile_id: v })}
                options={agentOptions}
                placeholder={t('builder.recipe.selectPlaceholder')}
                disabled={agents.length === 0}
              />
            </Field>

            <Field
              label={t('builder.recipe.deliveryProfile')}
              required
              hint={deliveries.length === 0 ? (
                <span>
                  {t('builder.recipe.emptyProfilesHint', { kind: t('builder.tab.deliveries') })}
                  <button
                    type="button"
                    className="inline-flex items-center gap-0.5 font-medium text-brand-ink hover:underline"
                    onClick={() => { onOpenChange(false); onJumpTab('deliveries'); }}
                  >
                    {t('builder.recipe.goCreateProfile')}
                    <ArrowRight className="h-3 w-3" />
                  </button>
                </span>
              ) : undefined}
            >
              <Select
                value={form.delivery_profile_id}
                onValueChange={v => setForm({ ...form, delivery_profile_id: v })}
                options={deliveryOptions}
                placeholder={t('builder.recipe.selectPlaceholder')}
                disabled={deliveries.length === 0}
              />
            </Field>
          </div>
        </div>

        <div className="space-y-3 rounded-xl border border-border bg-surface-muted/25 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-xs font-semibold text-ink">{t('builder.recipe.sectionCallback')}</h4>
            <Segmented<'x64' | 'x86'>
              size="sm"
              ariaLabel={t('builder.recipe.arch')}
              value={form.arch}
              onChange={v => setForm({ ...form, arch: v })}
              options={[
                { value: 'x64', label: 'x64 (64-bit)' },
                { value: 'x86', label: 'x86 (32-bit)' },
              ]}
            />
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('builder.recipe.listener')} className="sm:col-span-2">
              <Select
                value={form.listener_id}
                onValueChange={v => setForm({ ...form, listener_id: v })}
                options={listenerOptions}
                placeholder={t('builder.recipe.listenerNone')}
              />
            </Field>
            <Field label={t('builder.recipe.callbackHost')}>
              <Input
                value={form.callback_host}
                onChange={e => setForm({ ...form, callback_host: e.target.value })}
                placeholder={t('builder.recipe.callbackHostPh')}
                className="font-mono text-xs"
              />
            </Field>
            <Field label={t('builder.recipe.callbackPort')}>
              <NumberInput
                min={0}
                max={65535}
                value={form.callback_port}
                onValueChange={v => setForm({ ...form, callback_port: v })}
                placeholder={t('builder.recipe.portPh')}
                className="font-mono text-xs"
              />
            </Field>
          </div>
        </div>
      </div>
    </Modal>
  );
}
