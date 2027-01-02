import { useEffect, useState } from 'react';
import { Radio } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Field, Input, Modal, ModalFooter, NumberInput, Select, Switch,
} from '@/design-system';
import {
  createListener, startListener, updateListener, type BeaconListener,
} from '@/api/beacon';
import { getErrorMessage } from '@/api/client';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

const QUICK_BINDS = ['0.0.0.0', '127.0.0.1'] as const;
const QUICK_PORTS = [443, 8443, 8080, 80] as const;

export interface ListenerPreset {
  name: string;
  port: number;
}

interface ListenerFormModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editing: BeaconListener | null;
  preset?: ListenerPreset | null;
  onSaved: () => void;
}

export function ListenerFormModal({ open, onOpenChange, editing, preset, onSaved }: ListenerFormModalProps) {
  const { t } = useT();
  const [form, setForm] = useState({ name: '', bind_addr: '0.0.0.0', callback_host: '', codec_mode: 'auto', port: 443 });
  const [autoStart, setAutoStart] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    setError('');
    if (editing) {
      setForm({
        name: editing.name,
        bind_addr: editing.bind_addr,
        callback_host: editing.callback_host,
        codec_mode: editing.codec_mode || 'auto',
        port: editing.port,
      });
      setAutoStart(false);
    } else {
      setForm({
        name: preset?.name ?? '',
        bind_addr: '0.0.0.0',
        callback_host: '',
        codec_mode: 'auto',
        port: preset?.port ?? 443,
      });
      setAutoStart(true);
    }
  }, [open, editing, preset]);

  const canSave = Boolean(form.name.trim() && form.port >= 1 && form.port <= 65535);
  const previewEndpoint = `${form.callback_host.trim() || form.bind_addr.trim() || '0.0.0.0'}:${form.port || 443}`;

  const handleSave = async () => {
    setBusy(true);
    setError('');
    try {
      const payload = {
        name: form.name.trim(),
        bind_addr: form.bind_addr.trim() || '0.0.0.0',
        callback_host: form.callback_host.trim(),
        codec_mode: form.codec_mode,
        port: form.port,
      };
      if (editing) {
        await updateListener(editing.id, payload);
        toast.success(t('beacon.listenerUpdateSuccess'));
      } else {
        const created = await createListener(payload);
        if (autoStart) {
          try {
            await startListener(created.id);
            toast.success(t('beacon.listenerStartSuccess'));
          } catch (startErr) {
            toast.warning(getErrorMessage(startErr, t('beacon.listenerOpFailed')));
          }
        } else {
          toast.success(t('beacon.listenerCreateSuccess'));
        }
      }
      onSaved();
      onOpenChange(false);
    } catch (e) {
      setError(getErrorMessage(e, t('beacon.listenerOpFailed')));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      size="md"
      title={editing ? t('beacon.listenerEditTitle') : t('beacon.newListener')}
      footer={(
        <ModalFooter
          onCancel={() => onOpenChange(false)}
          onConfirm={() => void handleSave()}
          confirmLabel={t('common.save')}
          confirmLoading={busy}
          confirmDisabled={!canSave}
        />
      )}
    >
      <div className="space-y-4">
        {editing?.status === 'running' && (
          <Alert tone="warning" title={t('beacon.listenerRunningHint')} />
        )}
        {error && <Alert tone="danger" title={error} />}

        <Field label={t('beacon.fieldName')} required>
          <Input
            value={form.name}
            onChange={e => setForm({ ...form, name: e.target.value })}
            placeholder={t('beacon.fieldNamePh')}
          />
        </Field>

        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('beacon.fieldBindAddr')}>
            <div className="space-y-1.5">
              <Input
                className="font-mono text-xs"
                value={form.bind_addr}
                onChange={e => setForm({ ...form, bind_addr: e.target.value })}
                placeholder="0.0.0.0"
              />
              <div className="flex flex-wrap items-center gap-1">
                <span className="text-[11px] text-ink-muted">{t('beacon.quickIface')}</span>
                {QUICK_BINDS.map(addr => (
                  <button
                    key={addr}
                    type="button"
                    onClick={() => setForm({ ...form, bind_addr: addr })}
                    className={cn(
                      'rounded border px-1.5 py-0.5 font-mono text-[10px] transition-colors',
                      form.bind_addr === addr
                        ? 'border-brand bg-brand-soft text-brand-ink'
                        : 'border-border bg-surface-muted/50 text-ink-muted hover:text-ink',
                    )}
                  >
                    {addr}
                  </button>
                ))}
              </div>
            </div>
          </Field>

          <Field label={t('beacon.fieldPort')} required>
            <div className="space-y-1.5">
              <NumberInput
                min={1}
                max={65535}
                value={form.port}
                onValueChange={v => setForm({ ...form, port: v })}
                className="font-mono text-xs"
              />
              <div className="flex flex-wrap items-center gap-1">
                <span className="text-[11px] text-ink-muted">{t('beacon.quickPorts')}</span>
                {QUICK_PORTS.map(port => (
                  <button
                    key={port}
                    type="button"
                    onClick={() => setForm({ ...form, port })}
                    className={cn(
                      'rounded border px-1.5 py-0.5 font-mono text-[10px] transition-colors',
                      form.port === port
                        ? 'border-brand bg-brand-soft text-brand-ink'
                        : 'border-border bg-surface-muted/50 text-ink-muted hover:text-ink',
                    )}
                  >
                    {port}
                  </button>
                ))}
              </div>
            </div>
          </Field>
        </div>

        <Field label={t('beacon.fieldCallbackHost')} hint={t('beacon.callbackHostHint')}>
          <Input
            className="font-mono text-xs"
            value={form.callback_host}
            onChange={e => setForm({ ...form, callback_host: e.target.value })}
            placeholder={t('beacon.fieldCallbackHostPh')}
          />
        </Field>

        <Field label={t('beacon.listenerCodec')}>
          <Select
            size="sm"
            ariaLabel={t('beacon.listenerCodec')}
            value={form.codec_mode}
            onValueChange={v => setForm({ ...form, codec_mode: v })}
            options={[
              { value: 'auto', label: t('beacon.listenerCodecAuto') },
              { value: 'raw', label: 'raw · application/octet-stream' },
              { value: 'json_b64', label: 'json_b64 · application/json' },
              { value: 'form_b64', label: 'form_b64 · application/x-www-form-urlencoded' },
            ]}
          />
        </Field>

        {/* Live Endpoint Preview */}
        <div className="flex items-center justify-between gap-2 rounded-xl border border-brand-border/60 bg-brand-soft/20 px-3.5 py-2.5 text-xs">
          <span className="inline-flex items-center gap-1.5 font-medium text-ink-secondary">
            <Radio className="h-3.5 w-3.5 text-brand" aria-hidden />
            {t('beacon.endpointPreview')}
          </span>
          <code className="font-mono font-semibold text-brand-ink">{previewEndpoint}</code>
        </div>

        {!editing && (
          <div className="flex items-center justify-between rounded-xl border border-border bg-surface-muted/25 px-3.5 py-2.5 text-xs">
            <span className="font-medium text-ink">{t('beacon.saveAndStart')}</span>
            <Switch checked={autoStart} onCheckedChange={setAutoStart} />
          </div>
        )}
      </div>
    </Modal>
  );
}
