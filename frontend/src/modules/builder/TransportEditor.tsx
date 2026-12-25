import { Checkbox, Field, Input, Select } from '@/design-system';
import type { TransportProfileConfig } from '@/api/builder';
import { useT } from '@/i18n';
import { JsonTextarea } from './JsonTextarea';
import { DEFAULT_TRANSPORT_FALLBACK } from './builderShared';

interface TransportEditorProps {
  value: TransportProfileConfig;
  onChange: (next: TransportProfileConfig) => void;
  onInvalidJsonChange?: (hasInvalid: boolean) => void;
  schema?: unknown;
}

function schemaCodecs(schema: unknown): string[] {
  const props = (schema as { properties?: Record<string, { enum?: unknown }> } | undefined)?.properties;
  const list = props?.codec?.enum;
  if (Array.isArray(list)) return list.filter((x): x is string => typeof x === 'string');
  return ['raw', 'json_b64', 'form_b64'];
}

export function TransportEditor({ value, onChange, onInvalidJsonChange, schema }: TransportEditorProps) {
  const { t } = useT();
  const cfg: TransportProfileConfig = { ...DEFAULT_TRANSPORT_FALLBACK, ...value };
  const set = (patch: Partial<TransportProfileConfig>) => onChange({ ...cfg, ...patch });
  const resp = cfg.response ?? { max_retries: 3, base_backoff_ms: 1000, max_backoff_ms: 30000, jitter: true };
  const setResp = (patch: Partial<typeof resp>) => set({ response: { ...resp, ...patch } });

  return (
    <div className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t('builder.agent.wireMethod')}>
          <Select
            size="sm"
            value={cfg.method || 'POST'}
            onValueChange={v => set({ method: v })}
            options={[{ value: 'POST', label: 'POST' }, { value: 'PUT', label: 'PUT' }]}
          />
        </Field>
        <Field label={t('builder.agent.wirePath')}>
          <Input value={cfg.path ?? ''} onChange={e => set({ path: e.target.value })} />
        </Field>
        <Field label={t('builder.v4.codec')}>
          <Select
            size="sm"
            value={cfg.codec}
            onValueChange={v => set({ codec: v as TransportProfileConfig['codec'] })}
            options={schemaCodecs(schema).map(c => ({ value: c, label: c }))}
          />
        </Field>
        <Field label={t('builder.agent.wireUserAgent')}>
          <Input value={cfg.user_agent ?? ''} onChange={e => set({ user_agent: e.target.value })} />
        </Field>
      </div>
      <Field label={t('builder.agent.wireHeaders')}>
        <JsonTextarea
          rows={2}
          value={cfg.headers ?? {}}
          onValidityChange={valid => onInvalidJsonChange?.(!valid)}
          onChange={headers => set({ headers: headers as Record<string, string> })}
        />
      </Field>
      <div className="grid gap-3 rounded-xl border border-border bg-surface-muted/25 p-3 sm:grid-cols-4">
        <Field label={t('builder.v4.maxRetries')}>
          <Input
            type="number"
            min={0}
            max={20}
            value={String(resp.max_retries)}
            onChange={e => setResp({ max_retries: Number(e.target.value) || 0 })}
          />
        </Field>
        <Field label={t('builder.v4.baseBackoff')}>
          <Input
            type="number"
            min={0}
            value={String(resp.base_backoff_ms)}
            onChange={e => setResp({ base_backoff_ms: Number(e.target.value) || 0 })}
          />
        </Field>
        <Field label={t('builder.v4.maxBackoff')}>
          <Input
            type="number"
            min={0}
            value={String(resp.max_backoff_ms)}
            onChange={e => setResp({ max_backoff_ms: Number(e.target.value) || 0 })}
          />
        </Field>
        <label className="flex items-end gap-2 pb-2 text-xs text-ink">
          <Checkbox
            checked={Boolean(resp.jitter)}
            onCheckedChange={checked => setResp({ jitter: checked })}
          />
          {t('builder.v4.jitter')}
        </label>
      </div>
    </div>
  );
}
