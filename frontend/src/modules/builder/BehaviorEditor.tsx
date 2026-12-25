import { useMemo, useRef } from 'react';
import { ArrowDown, ArrowUp, Plus, Sliders, Sparkles, Trash2 } from 'lucide-react';
import {
  Badge, Button, Checkbox, CodeEditor, DisclosurePanel, Field, Input, Select,
} from '@/design-system';
import type { BehaviorProfileConfig, CatalogResponse } from '@/api/builder';
import { useT } from '@/i18n';
import { ConditionEditor } from './ConditionEditor';
import { DEFAULT_BEHAVIOR_FALLBACK } from './builderShared';
import { SchemaParamsForm, type InstanceOption } from './SchemaParamsForm';

const QUICK_PRESETS: Record<'identity' | 'screen' | 'audit', BehaviorProfileConfig> = {
  identity: {
    schema_version: 4,
    source_mode: 'declarative',
    modules: [
      { id: 'identity', type: 'system.identity', fields: ['hostname', 'username', 'domain', 'machine_id'] },
      { id: 'os', type: 'system.os', fields: ['os_version', 'os_build'] },
      { id: 'network', type: 'system.network', fields: ['mac_addresses', 'internal_ips'] },
    ],
    actions: [
      { type: 'collect', params: { instances: ['identity', 'os', 'network'] } },
      { type: 'send', params: { what: 'events' } },
      { type: 'exit', params: { code: 0 } },
    ],
    runtime: {},
  },
  screen: {
    schema_version: 4,
    source_mode: 'declarative',
    modules: [
      { id: 'identity', type: 'system.identity', fields: ['hostname', 'username', 'domain', 'machine_id'] },
      { id: 'os', type: 'system.os', fields: ['os_version', 'os_build'] },
      { id: 'screen', type: 'screen.capture', params: { format: 'jpeg', quality: 75, monitors: 'all' } },
    ],
    actions: [
      { type: 'wait', params: { ms: 1000 } },
      { type: 'collect', params: { instances: ['identity', 'os', 'screen'] } },
      { type: 'send', params: { what: 'both' } },
      { type: 'exit', params: { code: 0 } },
    ],
    runtime: { wait_for_desktop: true },
  },
  audit: {
    schema_version: 4,
    source_mode: 'declarative',
    modules: [
      { id: 'identity', type: 'system.identity', fields: ['hostname', 'username', 'domain', 'is_admin', 'machine_id'] },
      { id: 'network', type: 'system.network', fields: ['mac_addresses', 'internal_ips', 'gateway'] },
      { id: 'procs', type: 'process.list', params: { limit: 200, include_path: true } },
    ],
    actions: [
      { type: 'collect', params: { instances: ['identity', 'network', 'procs'] } },
      { type: 'send', params: { what: 'events' } },
      { type: 'exit', params: { code: 0 } },
    ],
    runtime: {},
  },
};

interface BehaviorEditorProps {
  value: BehaviorProfileConfig;
  onChange: (next: BehaviorProfileConfig) => void;
  onInvalidJsonChange?: (hasInvalid: boolean) => void;
  catalog?: CatalogResponse;
  schema?: unknown;
}

const BUILTIN_CONDITION_FIELDS = [
  'env.has_desktop',
  'env.is_admin',
  'os.major',
  'os.minor',
  'os.build',
  'os.uptime',
];

export function BehaviorEditor({ value, onChange, onInvalidJsonChange, catalog, schema }: BehaviorEditorProps) {
  const { t } = useT();
  const invalidKeysRef = useRef<Set<string>>(new Set());
  const reportValidity = (key: string, valid: boolean) => {
    const set = invalidKeysRef.current;
    const prev = set.size > 0;
    if (valid) set.delete(key); else set.add(key);
    const next = set.size > 0;
    if (prev !== next) onInvalidJsonChange?.(next);
  };
  const modules = useMemo(() => catalog?.modules ?? [], [catalog?.modules]);
  const actions = catalog?.actions ?? [];
  const cfg: BehaviorProfileConfig = { ...DEFAULT_BEHAVIOR_FALLBACK, ...value };
  const set = (patch: Partial<BehaviorProfileConfig>) => onChange({ ...cfg, ...patch });
  const sourceMode = cfg.source_mode || 'declarative';

  const fieldSuggestions = useMemo(() => {
    const out = new Set<string>(BUILTIN_CONDITION_FIELDS);
    for (const m of cfg.modules ?? []) {
      if (!m.id) continue;
      const spec = modules.find(x => x.id === m.type);
      const keys = m.fields && m.fields.length > 0 ? m.fields : (spec?.fields ?? []).map(f => f.key);
      for (const k of keys) out.add(`${m.id}.${k}`);
    }
    return Array.from(out);
  }, [cfg.modules, modules]);

  const instanceOptions = useMemo<InstanceOption[]>(() => (
    (cfg.modules ?? [])
      .filter(m => m.id)
      .map(m => {
        const spec = modules.find(x => x.id === m.type);
        return { id: m.id, label: spec ? `${spec.label} (${m.id})` : m.id };
      })
  ), [cfg.modules, modules]);

  const runtimeActiveCount = [
    cfg.runtime?.anti_vm,
    cfg.runtime?.wait_for_desktop,
    (cfg.runtime?.sandbox_sleep_sec ?? 0) > 0,
    (cfg.runtime?.execution_timeout_sec ?? 0) > 0,
  ].filter(Boolean).length;

  const addModule = () => {
    const first = modules[0];
    if (!first) return;
    const used = new Set((cfg.modules ?? []).map(m => m.id));
    let n = 1;
    while (used.has(`m${n}`)) n++;
    set({ modules: [...(cfg.modules ?? []), { id: `m${n}`, type: first.id, fields: [], params: {} }] });
  };

  const addAction = () => {
    const first = actions[0];
    if (!first) return;
    set({ actions: [...(cfg.actions ?? []), { type: first.type, params: first.type === 'collect' ? { instances: [] } : {} }] });
  };

  return (
    <div className="space-y-4">
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t('builder.v4.sourceMode')}>
          <Select
            size="sm"
            value={sourceMode}
            onValueChange={mode => set({ source_mode: mode as BehaviorProfileConfig['source_mode'] })}
            options={[
              { value: 'declarative', label: t('builder.agent.modeDeclarative') },
              { value: 'custom', label: t('builder.agent.modeCustom') },
            ]}
          />
        </Field>
        {typeof schema === 'object' && schema && (
          <div className="flex items-end">
            <Badge size="sm" tone="info">schema · Draft 2020-12</Badge>
          </div>
        )}
      </div>

      {sourceMode === 'custom' ? (
        <Field label={t('builder.agent.customSource')}>
          <CodeEditor
            language="cpp"
            height="320px"
            value={cfg.custom_source ?? ''}
            onChange={src => set({ custom_source: src })}
          />
        </Field>
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-border bg-surface-muted/20 px-3 py-2 text-xs">
            <span className="inline-flex items-center gap-1 font-medium text-ink-muted">
              <Sparkles className="h-3.5 w-3.5 text-brand" aria-hidden />
              {t('builder.v4.presetsTitle')}
            </span>
            {(['identity', 'screen', 'audit'] as const).map(key => (
              <Button
                key={key}
                size="xs"
                variant="secondary"
                onClick={() => onChange(QUICK_PRESETS[key])}
              >
                {t(`builder.v4.preset.${key}`)}
              </Button>
            ))}
          </div>
          <section className="space-y-2.5">
            <div className="flex items-center justify-between gap-2">
              <h4 className="text-xs font-semibold text-ink">
                {t('builder.agent.modulesTitle', { count: (cfg.modules ?? []).length })}
              </h4>
              <Button size="xs" variant="secondary" onClick={addModule} disabled={modules.length === 0}>
                <Plus className="h-3 w-3" />
                {t('builder.v4.addModule')}
              </Button>
            </div>
            {(cfg.modules ?? []).length === 0 && (
              <p className="rounded-lg border border-dashed border-border px-3 py-3 text-xs text-ink-muted">
                {t('builder.agent.moduleEmpty')}
              </p>
            )}
            {(cfg.modules ?? []).map((m, idx) => {
              const spec = modules.find(x => x.id === m.type);
              const selectedFields = m.fields ?? [];
              const toggleField = (key: string, checked: boolean) => {
                const next = checked ? [...selectedFields, key] : selectedFields.filter(f => f !== key);
                const mods = [...(cfg.modules ?? [])];
                mods[idx] = { ...m, fields: next };
                set({ modules: mods });
              };
              return (
                <div key={idx} className="space-y-2.5 rounded-xl border border-border bg-surface-muted/25 p-3">
                  <div className="flex flex-wrap items-end gap-2">
                    <Field label={t('builder.agent.instanceId')} className="w-36">
                      <Input
                        value={m.id}
                        onChange={e => {
                          const mods = [...(cfg.modules ?? [])];
                          mods[idx] = { ...m, id: e.target.value };
                          set({ modules: mods });
                        }}
                      />
                    </Field>
                    <Field label={t('builder.v4.moduleType')} className="min-w-44 flex-1">
                      <Select
                        size="sm"
                        value={m.type}
                        onValueChange={type => {
                          const mods = [...(cfg.modules ?? [])];
                          mods[idx] = { ...m, type, fields: [], params: {} };
                          set({ modules: mods });
                        }}
                        options={modules.map(x => ({ value: x.id, label: `${x.label} (${x.id})` }))}
                      />
                    </Field>
                    <Button
                      size="iconSm"
                      variant="ghost"
                      title={t('common.delete')}
                      aria-label={t('common.delete')}
                      onClick={() => set({ modules: (cfg.modules ?? []).filter((_, i) => i !== idx) })}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                  {spec && spec.fields.length > 0 && (
                    <div className="space-y-1">
                      <div className="text-[11px] font-medium text-ink-muted">
                        {t('builder.agent.fieldsLabel')} {selectedFields.length === 0 ? `· ${t('builder.agent.allFields')}` : ''}
                      </div>
                      <div className="flex flex-wrap gap-x-4 gap-y-1.5">
                        {spec.fields.map(f => (
                          <Checkbox
                            key={f.key}
                            checked={selectedFields.includes(f.key)}
                            label={f.label}
                            onCheckedChange={checked => toggleField(f.key, checked)}
                          />
                        ))}
                      </div>
                    </div>
                  )}
                  {Boolean(spec?.params_schema && Object.keys((spec.params_schema as { properties?: object }).properties ?? {}).length > 0) && (
                    <SchemaParamsForm
                      label={t('builder.v4.moduleParams')}
                      schema={spec?.params_schema}
                      value={m.params ?? {}}
                      onValidityChange={valid => reportValidity(`mod:${idx}`, valid)}
                      onChange={params => {
                        const mods = [...(cfg.modules ?? [])];
                        mods[idx] = { ...m, params };
                        set({ modules: mods });
                      }}
                    />
                  )}
                </div>
              );
            })}
          </section>

          <section className="space-y-2.5">
            <div className="flex items-center justify-between gap-2">
              <h4 className="text-xs font-semibold text-ink">
                {t('builder.agent.actionsTitle', { count: (cfg.actions ?? []).length })}
              </h4>
              <Button size="xs" variant="secondary" onClick={addAction} disabled={actions.length === 0}>
                <Plus className="h-3 w-3" />
                {t('builder.v4.addAction')}
              </Button>
            </div>
            {(cfg.actions ?? []).length === 0 && (
              <p className="rounded-lg border border-dashed border-border px-3 py-3 text-xs text-ink-muted">
                {t('builder.agent.actionEmpty')}
              </p>
            )}
            {(cfg.actions ?? []).map((act, idx) => {
              const all = cfg.actions ?? [];
              const patch = (next: typeof act) => {
                const copy = [...all];
                copy[idx] = next;
                set({ actions: copy });
              };
              const move = (delta: number) => {
                const target = idx + delta;
                if (target < 0 || target >= all.length) return;
                const copy = [...all];
                [copy[idx], copy[target]] = [copy[target]!, copy[idx]!];
                set({ actions: copy });
              };
              return (
                <div key={idx} className="space-y-2.5 rounded-xl border border-border bg-surface-muted/25 p-3">
                  <div className="flex flex-wrap items-end gap-2">
                    <span className="flex h-9 w-7 items-center justify-center rounded-lg border border-border bg-surface text-[11px] font-semibold text-ink-muted">
                      {idx + 1}
                    </span>
                    <Field label={t('builder.v4.actionType')} className="w-44">
                      <Select
                        size="sm"
                        value={act.type}
                        onValueChange={type => patch({ ...act, type, params: type === 'collect' ? { instances: [] } : {} })}
                        options={actions.map(a => ({ value: a.type, label: `${a.label} (${a.type})` }))}
                      />
                    </Field>
                    <Field label={t('builder.agent.actionOnError')} className="w-40">
                      <Select
                        size="sm"
                        value={act.on_error || 'abort'}
                        onValueChange={v => patch({ ...act, on_error: v })}
                        options={[
                          { value: 'abort', label: t('builder.agent.onErrorAbort') },
                          { value: 'continue', label: t('builder.agent.onErrorContinue') },
                        ]}
                      />
                    </Field>
                    <div className="ml-auto flex items-center gap-1">
                      <Button size="iconSm" variant="ghost" title={t('builder.v4.moveUp')} aria-label={t('builder.v4.moveUp')} disabled={idx === 0} onClick={() => move(-1)}>
                        <ArrowUp className="h-3.5 w-3.5" />
                      </Button>
                      <Button size="iconSm" variant="ghost" title={t('builder.v4.moveDown')} aria-label={t('builder.v4.moveDown')} disabled={idx === all.length - 1} onClick={() => move(1)}>
                        <ArrowDown className="h-3.5 w-3.5" />
                      </Button>
                      <Button size="iconSm" variant="ghost" title={t('common.delete')} aria-label={t('common.delete')} onClick={() => set({ actions: all.filter((_, i) => i !== idx) })}>
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  </div>
                  <SchemaParamsForm
                    label={t('builder.v4.actionParams')}
                    schema={actions.find(a => a.type === act.type)?.params_schema}
                    value={act.params ?? {}}
                    instanceOptions={instanceOptions}
                    onValidityChange={valid => reportValidity(`act:${idx}`, valid)}
                    onChange={params => patch({ ...act, params })}
                  />
                  <Field label={t('builder.v4.conditions')} hint={t('builder.v4.noCondition')}>
                    <ConditionEditor
                      value={act.when}
                      fieldSuggestions={fieldSuggestions}
                      onChange={when => patch({ ...act, when })}
                    />
                  </Field>
                </div>
              );
            })}
          </section>
        </>
      )}

      <DisclosurePanel
        title={t('builder.v4.runtime')}
        summary={runtimeActiveCount > 0 ? t('builder.v4.versionInfoConfigured', { count: runtimeActiveCount }) : t('builder.agent.runtimeSummaryDefault')}
        icon={<Sliders className="h-3.5 w-3.5" />}
      >
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="flex items-center gap-2 text-xs text-ink">
            <Checkbox
              checked={Boolean(cfg.runtime?.anti_vm)}
              onCheckedChange={checked => set({ runtime: { ...(cfg.runtime ?? {}), anti_vm: checked } })}
            />
            {t('builder.agent.antiVm')}
          </label>
          <label className="flex items-center gap-2 text-xs text-ink">
            <Checkbox
              checked={Boolean(cfg.runtime?.wait_for_desktop)}
              onCheckedChange={checked => set({ runtime: { ...(cfg.runtime ?? {}), wait_for_desktop: checked } })}
            />
            {t('builder.agent.waitForDesktop')}
          </label>
          <Field label={t('builder.agent.sandboxSleep')}>
            <Input
              type="number"
              min={0}
              max={3600}
              value={String(cfg.runtime?.sandbox_sleep_sec ?? 0)}
              onChange={e => set({ runtime: { ...(cfg.runtime ?? {}), sandbox_sleep_sec: Number(e.target.value) || 0 } })}
            />
          </Field>
          <Field label={t('builder.agent.execTimeout')}>
            <Input
              type="number"
              min={0}
              max={86400}
              value={String(cfg.runtime?.execution_timeout_sec ?? 0)}
              onChange={e => set({ runtime: { ...(cfg.runtime ?? {}), execution_timeout_sec: Number(e.target.value) || 0 } })}
            />
          </Field>
        </div>
      </DisclosurePanel>
    </div>
  );
}
