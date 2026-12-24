import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react';
import {
  Badge, Button, Checkbox, Field, Input, Select, Textarea,
} from '@/design-system';
import type { BehaviorProfileConfig, CatalogResponse } from '@/api/builder';
import { useT } from '@/i18n';
import { ConditionEditor } from './ConditionEditor';
import { DEFAULT_BEHAVIOR_FALLBACK } from './builderShared';
import { JsonTextarea } from './JsonTextarea';

interface BehaviorEditorProps {
  value: BehaviorProfileConfig;
  onChange: (next: BehaviorProfileConfig) => void;
  catalog?: CatalogResponse;
  schema?: unknown;
}

export function BehaviorEditor({ value, onChange, catalog, schema }: BehaviorEditorProps) {
  const { t } = useT();
  const modules = catalog?.modules ?? [];
  const actions = catalog?.actions ?? [];
  const cfg: BehaviorProfileConfig = { ...DEFAULT_BEHAVIOR_FALLBACK, ...value };
  const set = (patch: Partial<BehaviorProfileConfig>) => onChange({ ...cfg, ...patch });
  const sourceMode = cfg.source_mode || 'declarative';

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
          <Textarea
            rows={10}
            className="font-mono text-xs"
            value={cfg.custom_source ?? ''}
            onChange={e => set({ custom_source: e.target.value })}
          />
        </Field>
      ) : (
        <>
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
                    <Field label={t('builder.v4.moduleParams')}>
                      <JsonTextarea
                        rows={2}
                        value={m.params ?? {}}
                        onChange={params => {
                          const mods = [...(cfg.modules ?? [])];
                          mods[idx] = { ...m, params: params as Record<string, unknown> };
                          set({ modules: mods });
                        }}
                      />
                    </Field>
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
                  <Field label={t('builder.v4.actionParams')}>
                    <JsonTextarea rows={2} value={act.params ?? {}} onChange={params => patch({ ...act, params: params as Record<string, unknown> })} />
                  </Field>
                  <Field label={t('builder.v4.conditions')} hint={t('builder.v4.noCondition')}>
                    <ConditionEditor
                      value={act.when}
                      onChange={when => patch({ ...act, when })}
                    />
                  </Field>
                </div>
              );
            })}
          </section>
        </>
      )}

      <section className="space-y-2.5">
        <h4 className="text-xs font-semibold text-ink">{t('builder.v4.runtime')}</h4>
        <div className="grid gap-3 rounded-xl border border-border bg-surface-muted/25 p-3 sm:grid-cols-2">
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
      </section>
    </div>
  );
}
