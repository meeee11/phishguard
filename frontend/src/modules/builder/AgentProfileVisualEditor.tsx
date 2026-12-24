import { useMemo, useState } from 'react';
import {
  ArrowDown, ArrowRight, ArrowUp, ChevronDown, ChevronUp, Cpu, GripVertical,
  Network, Plus, Shield, Sparkles, Trash2, Wand2, Workflow,
} from 'lucide-react';
import {
  Badge, Button, Checkbox, CodeEditor, DisclosurePanel, Field, Input, NumberInput,
  Segmented, Select, Switch,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { cn } from '@/lib/cn';
import type { AgentProfileConfig, CatalogResponse, ModuleSpec } from '@/api/builder';
import type { Attachment } from '@/api/generated';

interface JsonSchemaProp {
  type?: string;
  enum?: string[];
  default?: unknown;
  minimum?: number;
  maximum?: number;
  items?: {
    type?: string;
    required?: string[];
    properties?: Record<string, JsonSchemaProp>;
  };
  additionalProperties?: JsonSchemaProp;
}

interface JsonSchemaObj {
  type?: string;
  required?: string[];
  properties?: Record<string, JsonSchemaProp>;
}

function asSchemaObj(raw: unknown): JsonSchemaObj | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw;
}

function makeUniqueId(base: string, existing: string[]): string {
  const clean = base.replace(/[^A-Za-z0-9_]/g, '_').replace(/^[^A-Za-z_]/, 'm_') || 'mod';
  if (!existing.includes(clean)) return clean;
  let i = 2;
  while (existing.includes(`${clean}_${i}`)) i++;
  return `${clean}_${i}`;
}

function defaultModuleParams(spec: ModuleSpec): Record<string, unknown> | undefined {
  const schema = asSchemaObj(spec.params_schema);
  const props = schema?.properties;
  if (!props || Object.keys(props).length === 0) return undefined;
  const out: Record<string, unknown> = {};
  for (const [k, prop] of Object.entries(props)) {
    if (prop.default !== undefined) {
      out[k] = prop.default;
    } else if (prop.type === 'array' && prop.items?.type === 'object' && prop.items.properties) {
      const sample: Record<string, string> = {};
      for (const [pk, pv] of Object.entries(prop.items.properties)) {
        sample[pk] = pv.enum?.[0] ?? (pk === 'key' ? 'item1' : '');
      }
      out[k] = [sample];
    } else if (prop.type === 'object' && prop.additionalProperties) {
      out[k] = { key1: 'value1' };
    }
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

function buildAutoLayout(cfg: AgentProfileConfig, modulesById: Map<string, ModuleSpec>): Record<string, unknown> {
  const layout: Record<string, unknown> = {};
  const isFlat = cfg.wire.body_format === 'form' || cfg.wire.body_format === 'multipart';
  for (const mod of cfg.modules) {
    const spec = modulesById.get(mod.type);
    const keys = mod.fields && mod.fields.length > 0
      ? mod.fields
      : (spec?.fields.map(f => f.key) ?? []);
    if (isFlat) {
      for (const k of keys.slice(0, 4)) {
        layout[`${mod.id}_${k}`] = `$field(${mod.id}.${k})`;
      }
    } else if (keys.length > 0) {
      const group: Record<string, string> = {};
      for (const k of keys) group[k] = `$field(${mod.id}.${k})`;
      layout[mod.id] = group;
    }
  }
  layout.records = '$records';
  layout.timestamp = '$now';
  layout.target = '$target_label';
  return layout;
}

interface SchemaParamsProps {
  schema: JsonSchemaObj | null;
  value: Record<string, unknown>;
  onChange: (next: Record<string, unknown>) => void;
  availableInstances?: string[];
  actionType?: string;
}

const PARAM_LABEL_MAP: Record<string, TranslationKey> = {
  instances: 'builder.agent.param.instances',
  ms: 'builder.agent.param.ms',
  what: 'builder.agent.param.what',
  path: 'builder.agent.param.path',
  arguments: 'builder.agent.param.arguments',
  title: 'builder.agent.param.title',
  text: 'builder.agent.param.text',
  url: 'builder.agent.param.url',
  delete_self: 'builder.agent.param.delete_self',
  paths: 'builder.agent.param.paths',
  code: 'builder.agent.param.code',
  limit: 'builder.agent.param.limit',
  include_path: 'builder.agent.param.include_path',
  format: 'builder.agent.param.format',
  quality: 'builder.agent.param.quality',
  monitors: 'builder.agent.param.monitors',
  variables: 'builder.agent.param.variables',
  values: 'builder.agent.param.values',
  fields: 'builder.agent.param.fields',
};

const ENUM_OPTION_MAP: Record<string, Record<string, TranslationKey>> = {
  what: {
    both: 'builder.agent.param.what.both',
    events: 'builder.agent.param.what.events',
    artifacts: 'builder.agent.param.what.artifacts',
  },
  monitors: {
    all: 'builder.agent.param.monitors.all',
    primary: 'builder.agent.param.monitors.primary',
  },
};

const NUM_QUICK_PRESETS: Record<string, ReadonlyArray<{ label: string; value: number }>> = {
  ms: [
    { label: '1s', value: 1000 },
    { label: '3s', value: 3000 },
    { label: '10s', value: 10000 },
    { label: '30s', value: 30000 },
  ],
  quality: [
    { label: '60%', value: 60 },
    { label: '75%', value: 75 },
    { label: '90%', value: 90 },
  ],
  limit: [
    { label: '100', value: 100 },
    { label: '200', value: 200 },
    { label: '500', value: 500 },
  ],
};

function SchemaParamsEditor({ schema, value, onChange, availableInstances = [], actionType }: SchemaParamsProps) {
  const { t } = useT();
  const props = schema?.properties;
  if (!props || Object.keys(props).length === 0) return null;

  const labelFor = (key: string) => (PARAM_LABEL_MAP[key] ? t(PARAM_LABEL_MAP[key]) : key);
  const enumLabelFor = (key: string, opt: string) => (
    ENUM_OPTION_MAP[key]?.[opt] ? t(ENUM_OPTION_MAP[key][opt]) : opt
  );

  const setKey = (k: string, v: unknown) => {
    const next = { ...value, [k]: v };
    if (v === undefined) delete next[k];
    onChange(next);
  };

  return (
    <div className="space-y-3 rounded-lg border border-border/70 bg-surface-muted/25 p-3">
      {Object.entries(props).map(([key, prop]) => {
        const cur = value[key];
        const fieldLabel = labelFor(key);

        if (actionType === 'collect' && key === 'instances') {
          const selected = Array.isArray(cur) ? cur.map(String) : [];
          const toggleInst = (id: string) => {
            const next = selected.includes(id) ? selected.filter(x => x !== id) : [...selected, id];
            setKey(key, next);
          };
          return (
            <div key={key} className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-medium text-ink">{fieldLabel}</span>
                {availableInstances.length > 0 && (
                  <Button size="xs" variant="ghost" onClick={() => setKey(key, [...availableInstances])}>
                    {t('builder.agent.syncAllInstances')}
                  </Button>
                )}
              </div>
              <div className="flex flex-wrap gap-1.5">
                {availableInstances.length > 0 ? availableInstances.map(id => {
                  const active = selected.includes(id);
                  return (
                    <button
                      key={id}
                      type="button"
                      onClick={() => toggleInst(id)}
                      className={cn(
                        'rounded-md border px-2.5 py-1 font-mono text-xs transition-colors',
                        active
                          ? 'border-brand bg-brand-soft text-brand-ink'
                          : 'border-border bg-surface text-ink-muted hover:border-border-strong hover:text-ink',
                      )}
                    >
                      {id}
                    </button>
                  );
                }) : (
                  <span className="text-xs text-ink-muted">{t('builder.agent.moduleEmpty')}</span>
                )}
              </div>
            </div>
          );
        }

        if (prop.type === 'boolean') {
          const checked = typeof cur === 'boolean' ? cur : Boolean(prop.default);
          return (
            <div key={key} className="flex items-center justify-between gap-2 text-xs">
              <span className="font-medium text-ink">{fieldLabel}</span>
              <Switch checked={checked} onCheckedChange={v => setKey(key, v)} />
            </div>
          );
        }

        if (prop.type === 'integer' || prop.type === 'number') {
          const numVal = typeof cur === 'number' ? cur : (typeof prop.default === 'number' ? prop.default : 0);
          const presets = NUM_QUICK_PRESETS[key];
          return (
            <Field key={key} label={fieldLabel}>
              <div className="space-y-1.5">
                {presets && (
                  <div className="flex flex-wrap gap-1.5">
                    {presets.map(p => (
                      <button
                        key={p.label}
                        type="button"
                        onClick={() => setKey(key, p.value)}
                        className={cn(
                          'rounded-md border px-2 py-0.5 text-xs font-medium transition-colors',
                          numVal === p.value
                            ? 'border-brand bg-brand-soft text-brand-ink'
                            : 'border-border bg-surface text-ink-secondary hover:bg-surface-hover',
                        )}
                      >
                        {p.label}
                      </button>
                    ))}
                  </div>
                )}
                <NumberInput
                  min={prop.minimum}
                  max={prop.maximum}
                  value={numVal}
                  onValueChange={v => setKey(key, v)}
                  className="font-mono text-xs"
                />
              </div>
            </Field>
          );
        }

        if (prop.type === 'string' && prop.enum && prop.enum.length > 0) {
          const fallbackOpt = typeof prop.default === 'string' ? prop.default : (prop.enum[0] ?? '');
          const strVal = typeof cur === 'string' ? cur : fallbackOpt;
          return (
            <Field key={key} label={fieldLabel}>
              {prop.enum.length <= 3 ? (
                <Segmented<string>
                  size="sm"
                  ariaLabel={fieldLabel}
                  value={strVal}
                  onChange={v => setKey(key, v)}
                  options={prop.enum.map(opt => ({ value: opt, label: enumLabelFor(key, opt) }))}
                />
              ) : (
                <Select
                  size="sm"
                  ariaLabel={fieldLabel}
                  value={strVal}
                  onValueChange={v => setKey(key, v)}
                  options={prop.enum.map(opt => ({ value: opt, label: enumLabelFor(key, opt) }))}
                />
              )}
            </Field>
          );
        }

        if (prop.type === 'string') {
          return (
            <Field key={key} label={fieldLabel}>
              <Input
                value={typeof cur === 'string' ? cur : ''}
                onChange={e => setKey(key, e.target.value)}
                className="h-8 text-xs"
              />
            </Field>
          );
        }

        if (prop.type === 'array' && prop.items?.type === 'string') {
          const arr = Array.isArray(cur) ? cur.map(String) : [];
          return (
            <div key={key} className="space-y-1.5">
              <div className="flex items-center justify-between">
                <span className="text-xs font-medium text-ink">{fieldLabel}</span>
                <Button size="xs" variant="ghost" onClick={() => setKey(key, [...arr, ''])}>
                  <Plus className="h-3 w-3" />{t('builder.agent.addItem')}
                </Button>
              </div>
              {arr.map((item, idx) => (
                <div key={idx} className="flex items-center gap-1.5">
                  <Input
                    className="h-8 text-xs"
                    value={item}
                    onChange={e => {
                      const next = [...arr];
                      next[idx] = e.target.value;
                      setKey(key, next);
                    }}
                  />
                  <Button size="iconSm" variant="ghost" onClick={() => setKey(key, arr.filter((_, j) => j !== idx))}>
                    <Trash2 className="h-3.5 w-3.5" />
                  </Button>
                </div>
              ))}
            </div>
          );
        }

        if (prop.type === 'array' && prop.items?.type === 'object' && prop.items.properties) {
          const itemProps = prop.items.properties;
          const cols = Object.keys(itemProps);
          const arr = Array.isArray(cur) ? (cur as Array<Record<string, string>>) : [];
          const addRow = () => {
            const blank: Record<string, string> = {};
            for (const c of cols) blank[c] = itemProps[c]?.enum?.[0] ?? '';
            setKey(key, [...arr, blank]);
          };
          return (
            <div key={key} className="space-y-1.5">
              <div className="flex items-center justify-between">
                <span className="text-[11px] font-medium text-ink-secondary">{key}</span>
                <Button size="xs" variant="ghost" onClick={addRow}>
                  <Plus className="h-3 w-3" />{t('builder.agent.addItem')}
                </Button>
              </div>
              <div className="space-y-1.5">
                {arr.map((row, idx) => (
                  <div key={idx} className="flex flex-wrap items-center gap-1.5 rounded-lg border border-border bg-surface p-2">
                    {cols.map(col => {
                      const cProp = itemProps[col]!;
                      if (cProp.enum && cProp.enum.length > 0) {
                        return (
                          <Select
                            key={col}
                            size="sm"
                            className="w-32"
                            ariaLabel={`${key}-${col}-${idx}`}
                            value={row[col] ?? cProp.enum[0]!}
                            onValueChange={v => {
                              const next = arr.map((r, j) => (j === idx ? { ...r, [col]: v } : r));
                              setKey(key, next);
                            }}
                            options={cProp.enum.map(opt => ({ value: opt, label: opt }))}
                          />
                        );
                      }
                      return (
                        <Input
                          key={col}
                          className="h-8 min-w-[110px] flex-1 text-xs"
                          placeholder={col}
                          value={row[col] ?? ''}
                          onChange={e => {
                            const next = arr.map((r, j) => (j === idx ? { ...r, [col]: e.target.value } : r));
                            setKey(key, next);
                          }}
                        />
                      );
                    })}
                    <Button size="iconSm" variant="ghost" onClick={() => setKey(key, arr.filter((_, j) => j !== idx))}>
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                ))}
              </div>
            </div>
          );
        }

        if (prop.type === 'object' && prop.additionalProperties) {
          const obj = (cur && typeof cur === 'object' && !Array.isArray(cur)) ? (cur as Record<string, string>) : {};
          const entries = Object.entries(obj);
          const updateEntries = (nextEntries: Array<[string, string]>) => {
            const out: Record<string, string> = {};
            for (const [ek, ev] of nextEntries) {
              if (ek) out[ek] = ev;
            }
            setKey(key, out);
          };
          return (
            <div key={key} className="space-y-1.5">
              <div className="flex items-center justify-between">
                <span className="text-[11px] font-medium text-ink-secondary">{key}</span>
                <Button size="xs" variant="ghost" onClick={() => updateEntries([...entries, [`field_${entries.length + 1}`, '']])}>
                  <Plus className="h-3 w-3" />{t('builder.agent.addItem')}
                </Button>
              </div>
              {entries.map(([ek, ev], idx) => (
                <div key={idx} className="flex items-center gap-1.5">
                  <Input
                    className="h-8 w-36 font-mono text-xs"
                    placeholder="key"
                    value={ek}
                    onChange={e => {
                      const next = entries.map((pair, j): [string, string] => (j === idx ? [e.target.value, pair[1]] : pair));
                      updateEntries(next);
                    }}
                  />
                  <Input
                    className="h-8 flex-1 text-xs"
                    placeholder="value"
                    value={String(ev ?? '')}
                    onChange={e => {
                      const next = entries.map((pair, j): [string, string] => (j === idx ? [pair[0], e.target.value] : pair));
                      updateEntries(next);
                    }}
                  />
                  <Button size="iconSm" variant="ghost" onClick={() => updateEntries(entries.filter((_, j) => j !== idx))}>
                    <Trash2 className="h-3.5 w-3.5" />
                  </Button>
                </div>
              ))}
            </div>
          );
        }

        return null;
      })}
    </div>
  );
}

interface AgentProfileVisualEditorProps {
  config: AgentProfileConfig;
  onChange: (next: AgentProfileConfig) => void;
  catalog?: CatalogResponse;
  attachments: Attachment[];
  onOpenAiModal?: () => void;
}

export function AgentProfileVisualEditor({
  config, onChange, catalog, attachments, onOpenAiModal,
}: AgentProfileVisualEditorProps) {
  const { t } = useT();
  const [dragIdx, setDragIdx] = useState<number | null>(null);
  const [dropIdx, setDropIdx] = useState<number | null>(null);
  const [expandedModules, setExpandedModules] = useState<ReadonlySet<string>>(new Set());
  const [collapsedActions, setCollapsedActions] = useState<ReadonlySet<number>>(new Set());
  const [modulesOpen, setModulesOpen] = useState(true);
  const [actionsOpen, setActionsOpen] = useState(true);
  const [wireOpen, setWireOpen] = useState(false);
  const [runtimeOpen, setRuntimeOpen] = useState(false);
  const [layoutDraft, setLayoutDraft] = useState<string>(() => JSON.stringify(config.wire?.layout ?? {}, null, 2));
  const [layoutErr, setLayoutErr] = useState('');

  const allExpanded = modulesOpen && actionsOpen && wireOpen && runtimeOpen;
  const toggleAllSections = () => {
    const next = !allExpanded;
    setModulesOpen(next);
    setActionsOpen(next);
    setWireOpen(next);
    setRuntimeOpen(next);
  };
  const toggleActionStep = (idx: number) => {
    setCollapsedActions(prev => {
      const next = new Set(prev);
      if (next.has(idx)) next.delete(idx);
      else next.add(idx);
      return next;
    });
  };

  const modules = useMemo(() => catalog?.modules ?? [], [catalog]);
  const actions = useMemo(() => catalog?.actions ?? [], [catalog]);
  const modulesById = useMemo(() => new Map(modules.map(m => [m.id, m])), [modules]);
  const actionsByType = useMemo(() => new Map(actions.map(a => [a.type, a])), [actions]);

  const coreIds = useMemo(() => new Set(['system.identity', 'system.os', 'system.network', 'screen.capture', 'process.list']), []);
  const coreModuleSpecs = useMemo(() => modules.filter(m => coreIds.has(m.id)), [modules, coreIds]);
  const advancedModuleSpecs = useMemo(() => modules.filter(m => !coreIds.has(m.id)), [modules, coreIds]);

  const sourceMode = config.source_mode === 'custom' ? 'custom' : 'declarative';
  const configuredModules = useMemo(() => config.modules ?? [], [config.modules]);
  const configuredActions = useMemo(() => config.actions ?? [], [config.actions]);
  const instanceIds = useMemo(() => configuredModules.map(m => m.id), [configuredModules]);

  const advancedModuleOptions = useMemo(
    () => advancedModuleSpecs.map(m => ({ value: m.id, label: m.label, description: `${m.id} · ${m.description}` })),
    [advancedModuleSpecs],
  );
  const attachmentOptions = useMemo(
    () => [
      { value: '', label: t('builder.agent.assetNone') },
      ...attachments.map(a => ({ value: a.id, label: a.name, description: a.id.slice(0, 12) })),
    ],
    [attachments, t],
  );

  const toggleExpandModule = (key: string) => {
    setExpandedModules(prev => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const fieldRefChips = useMemo(() => {
    const chips: string[] = [];
    for (const mod of configuredModules) {
      const spec = modulesById.get(mod.type);
      const keys = mod.fields && mod.fields.length > 0 ? mod.fields : (spec?.fields.map(f => f.key) ?? []);
      for (const k of keys) chips.push(`$field(${mod.id}.${k})`);
    }
    return chips;
  }, [configuredModules, modulesById]);

  const patch = (partial: Partial<AgentProfileConfig>) => onChange({ ...config, ...partial });
  const patchWire = (partial: Partial<AgentProfileConfig['wire']>) => patch({ wire: { ...config.wire, ...partial } });
  const patchRuntime = (partial: Record<string, unknown>) => patch({ runtime: { ...(config.runtime ?? {}), ...partial } });
  const patchExecutable = (partial: Record<string, unknown>) => patch({ executable: { ...(config.executable ?? {}), ...partial } });

  const syncModulesWithActions = (nextModules: AgentProfileConfig['modules']) => {
    const nextIds = nextModules.map(m => m.id);
    const nextIdSet = new Set(nextIds);
    const hasCollect = configuredActions.some(a => a.type === 'collect');
    const nextActions = configuredActions.map(a => {
      if (a.type !== 'collect') return a;
      const curInsts = Array.isArray(a.params?.instances) ? (a.params.instances as string[]) : [];
      const kept = curInsts.filter(id => nextIdSet.has(id));
      for (const id of nextIds) {
        if (!kept.includes(id)) kept.push(id);
      }
      return { ...a, params: { ...(a.params ?? {}), instances: kept } };
    });
    const finalActions = !hasCollect && nextIds.length > 0
      ? [{ type: 'collect', params: { instances: nextIds } }, ...nextActions]
      : nextActions;
    const nextCfg: AgentProfileConfig = { ...config, modules: nextModules, actions: finalActions };
    const auto = buildAutoLayout(nextCfg, modulesById);
    setLayoutDraft(JSON.stringify(auto, null, 2));
    setLayoutErr('');
    onChange({ ...nextCfg, wire: { ...config.wire, layout: auto } });
  };

  const addModule = (typeId: string) => {
    const spec = modulesById.get(typeId);
    if (!spec) return;
    const baseName = typeId.includes('.') ? typeId.split('.').pop()! : typeId;
    const id = makeUniqueId(baseName, instanceIds);
    const params = defaultModuleParams(spec);
    const defaultFields = spec.fields.length > 0 ? spec.fields.map(f => f.key) : undefined;
    syncModulesWithActions([
      ...configuredModules,
      { id, type: typeId, ...(params ? { params } : {}), ...(defaultFields ? { fields: defaultFields } : {}) },
    ]);
  };

  const toggleCoreModule = (typeId: string) => {
    const existingIdx = configuredModules.findIndex(m => m.type === typeId);
    if (existingIdx >= 0) {
      syncModulesWithActions(configuredModules.filter((_, i) => i !== existingIdx));
    } else {
      addModule(typeId);
    }
  };

  const addAction = (actType: string) => {
    const spec = actionsByType.get(actType);
    const schema = asSchemaObj(spec?.params_schema);
    let params: Record<string, unknown> | undefined;
    if (actType === 'collect') {
      params = { instances: instanceIds };
    } else if (schema?.properties) {
      const defaults: Record<string, unknown> = {};
      for (const [k, p] of Object.entries(schema.properties)) {
        if (p.default !== undefined) defaults[k] = p.default;
      }
      if (Object.keys(defaults).length > 0) params = defaults;
    }
    patch({
      actions: [...configuredActions, { type: actType, ...(params ? { params } : {}) }],
    });
  };

  const reorderActions = (from: number, to: number) => {
    if (from === to || from < 0 || to < 0 || from >= configuredActions.length || to >= configuredActions.length) return;
    const next = [...configuredActions];
    const [moved] = next.splice(from, 1);
    if (!moved) return;
    next.splice(to, 0, moved);
    patch({ actions: next });
  };

  const handleLayoutChange = (text: string) => {
    setLayoutDraft(text);
    try {
      const parsed: unknown = JSON.parse(text);
      setLayoutErr('');
      patchWire({ layout: parsed });
    } catch {
      setLayoutErr(t('builder.profile.jsonError'));
    }
  };

  const applyAutoLayout = () => {
    const auto = buildAutoLayout(config, modulesById);
    const formatted = JSON.stringify(auto, null, 2);
    setLayoutDraft(formatted);
    setLayoutErr('');
    patchWire({ layout: auto });
  };

  const headerEntries = Object.entries(config.wire?.headers ?? {});
  const updateHeaders = (entries: Array<[string, string]>) => {
    const next: Record<string, string> = {};
    for (const [k, v] of entries) {
      if (k.trim()) next[k.trim()] = v;
    }
    patchWire({ headers: Object.keys(next).length > 0 ? next : undefined });
  };

  const runtime = config.runtime ?? {};
  const executable = config.executable ?? {};

  return (
    <div className="space-y-5">
      {/* Mode, Arch & Pipeline Summary Strip */}
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-surface-muted/30 px-4 py-3">
        <div className="flex flex-wrap items-center gap-3">
          <Segmented<'declarative' | 'custom'>
            size="sm"
            ariaLabel={t('builder.agent.sourceMode')}
            value={sourceMode}
            onChange={v => patch({ source_mode: v })}
            options={[
              { value: 'declarative', label: t('builder.agent.modeDeclarative') },
              { value: 'custom', label: t('builder.agent.modeCustom') },
            ]}
          />
          {sourceMode === 'declarative' && (
            <div className="hidden items-center gap-1.5 text-[11px] text-ink-muted md:flex">
              <Badge size="sm" tone="info">{configuredModules.length} mod</Badge>
              <ArrowRight className="h-3 w-3" aria-hidden />
              <Badge size="sm" tone="brand">{configuredActions.length} step</Badge>
              <ArrowRight className="h-3 w-3" aria-hidden />
              <Badge size="sm" tone="neutral">{config.wire?.method || 'POST'} {config.wire?.path || '/'}</Badge>
            </div>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {sourceMode === 'declarative' && (
            <Button size="xs" variant="ghost" onClick={toggleAllSections}>
              {allExpanded ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
              {allExpanded ? t('builder.section.collapseAll') : t('builder.section.expandAll')}
            </Button>
          )}
          <span className="text-xs font-medium text-ink-muted">{t('builder.recipe.arch')}</span>
          <Segmented<'x64' | 'x86'>
            size="sm"
            ariaLabel={t('builder.recipe.arch')}
            value={config.arch === 'x86' ? 'x86' : 'x64'}
            onChange={v => patch({ arch: v })}
            options={[
              { value: 'x64', label: 'x64' },
              { value: 'x86', label: 'x86' },
            ]}
          />
        </div>
      </div>

      {sourceMode === 'custom' ? (
        <div className="space-y-2.5 rounded-xl border border-border bg-surface p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs font-medium text-ink-secondary">{t('builder.agent.customSource')}</p>
            {onOpenAiModal && (
              <Button size="xs" variant="soft" onClick={onOpenAiModal}>
                <Sparkles className="h-3.5 w-3.5" />
                {t('builder.ai.openBtn')}
              </Button>
            )}
          </div>
          <div className="overflow-hidden rounded-lg border border-border">
            <CodeEditor
              language="cpp"
              height="380px"
              value={config.custom_source ?? ''}
              onChange={v => patch({ custom_source: v })}
              placeholder="// int main() { return 0; }"
            />
          </div>
        </div>
      ) : (
        <>
          {/* Section 1: Collapsible Core Capability Cards + Advanced Probes */}
          <DisclosurePanel
            open={modulesOpen}
            onOpenChange={setModulesOpen}
            icon={<Cpu className="h-4 w-4 text-info-ink" />}
            title={t('builder.agent.coreModulesTitle')}
            badge={<Badge size="sm" tone="info">{configuredModules.length}</Badge>}
            summary={!modulesOpen && configuredModules.length > 0
              ? configuredModules.map(m => modulesById.get(m.type)?.label ?? m.type).join(' · ')
              : t('builder.agent.coreModulesHint')}
            headerAction={advancedModuleOptions.length > 0 ? (
              <Select
                size="sm"
                className="w-44"
                ariaLabel={t('builder.agent.addAdvancedModule')}
                placeholder={t('builder.agent.addAdvancedModule')}
                value=""
                onValueChange={v => { if (v) { addModule(v); setModulesOpen(true); } }}
                options={advancedModuleOptions}
              />
            ) : undefined}
            bodyClassName="space-y-4"
          >

            {coreModuleSpecs.length > 0 && (
              <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                {coreModuleSpecs.map(spec => {
                  const modIdx = configuredModules.findIndex(m => m.type === spec.id);
                  const active = modIdx >= 0;
                  const mod = active ? configuredModules[modIdx]! : null;
                  const expandKey = `${spec.id}-${modIdx}`;
                  const isExpanded = active && expandedModules.has(expandKey);
                  return (
                    <div
                      key={spec.id}
                      className={cn(
                        'flex flex-col justify-between rounded-xl border p-3 transition-all',
                        active
                          ? 'border-brand bg-brand-soft/25 ring-1 ring-brand/15'
                          : 'border-border bg-surface-muted/20 hover:border-border-strong',
                      )}
                    >
                      <div className="flex items-start justify-between gap-2">
                        <button
                          type="button"
                          onClick={() => toggleCoreModule(spec.id)}
                          className="min-w-0 flex-1 text-left"
                        >
                          <div className="flex items-center gap-1.5">
                            <span className="text-xs font-semibold text-ink">{spec.label}</span>
                            {active && <Badge size="sm" tone="brand">{t('builder.agent.enabled')}</Badge>}
                          </div>
                          <p className="mt-1 text-[11px] leading-relaxed text-ink-muted">{spec.description}</p>
                        </button>
                        <Switch checked={active} onCheckedChange={() => toggleCoreModule(spec.id)} aria-label={spec.label} />
                      </div>
                      {active && mod && (spec.fields.length > 0 || asSchemaObj(spec.params_schema)?.properties) && (
                        <div className="mt-2.5 flex items-center justify-between border-t border-border/60 pt-2 text-[11px]">
                          <span className="font-mono text-ink-muted">{mod.id}</span>
                          <button
                            type="button"
                            onClick={() => toggleExpandModule(expandKey)}
                            className="inline-flex items-center gap-1 font-medium text-brand-ink hover:underline"
                          >
                            {isExpanded ? t('builder.agent.collapse') : t('builder.agent.configure')}
                            {isExpanded ? <ChevronUp className="h-3 w-3" /> : <ChevronDown className="h-3 w-3" />}
                          </button>
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}

            {/* Expanded Core Module Details + Any Advanced/Custom Modules */}
            {configuredModules.map((mod, idx) => {
              const spec = modulesById.get(mod.type);
              const isCore = coreIds.has(mod.type);
              const expandKey = `${mod.type}-${idx}`;
              if (isCore && !expandedModules.has(expandKey)) return null;
              const selectedFields = mod.fields ?? [];
              const allFieldsSelected = selectedFields.length === 0;
              const toggleField = (key: string) => {
                if (!spec) return;
                const base = allFieldsSelected ? spec.fields.map(f => f.key) : selectedFields;
                const next = base.includes(key) ? base.filter(k => k !== key) : [...base, key];
                const nextMods = configuredModules.map((m, i) => (i === idx ? { ...m, fields: next } : m));
                patch({ modules: nextMods });
              };
              return (
                <div key={expandKey} className="space-y-3 rounded-xl border border-border bg-surface-muted/20 p-3.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge size="sm" tone="info">{spec?.label ?? mod.type}</Badge>
                      <code className="rounded bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] text-ink-muted">{mod.type}</code>
                      <label className="inline-flex items-center gap-1.5 text-[11px] font-medium text-ink-secondary">
                        {t('builder.agent.instanceId')}
                        <Input
                          className="h-7 w-28 font-mono text-xs"
                          value={mod.id}
                          onChange={e => {
                            const nextMods = configuredModules.map((m, i) => (i === idx ? { ...m, id: e.target.value } : m));
                            patch({ modules: nextMods });
                          }}
                        />
                      </label>
                    </div>
                    <div className="flex items-center gap-1">
                      {isCore && (
                        <Button size="xs" variant="ghost" onClick={() => toggleExpandModule(expandKey)}>
                          {t('builder.agent.collapse')}
                        </Button>
                      )}
                      <Button
                        size="iconSm"
                        variant="ghost"
                        title={t('common.delete')}
                        aria-label={t('common.delete')}
                        onClick={() => syncModulesWithActions(configuredModules.filter((_, i) => i !== idx))}
                      >
                        <Trash2 className="h-3.5 w-3.5 text-danger" />
                      </Button>
                    </div>
                  </div>

                  {spec && spec.fields.length > 0 && (
                    <div className="space-y-1.5">
                      <span className="text-[11px] font-medium text-ink-muted">{t('builder.agent.fieldsLabel')}</span>
                      <div className="flex flex-wrap gap-1.5">
                        {spec.fields.map(f => {
                          const checked = allFieldsSelected || selectedFields.includes(f.key);
                          return (
                            <label
                              key={f.key}
                              className={cn(
                                'inline-flex cursor-pointer items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs transition-colors',
                                checked
                                  ? 'border-brand-border bg-brand-soft/45 text-ink'
                                  : 'border-border bg-surface text-ink-muted hover:bg-surface-hover',
                              )}
                            >
                              <Checkbox checked={checked} onCheckedChange={() => toggleField(f.key)} />
                              <span className="font-medium">{f.label}</span>
                            </label>
                          );
                        })}
                      </div>
                    </div>
                  )}

                  {spec && (
                    <SchemaParamsEditor
                      schema={asSchemaObj(spec.params_schema)}
                      value={(mod.params as Record<string, unknown>) ?? {}}
                      onChange={nextParams => {
                        const nextMods = configuredModules.map((m, i) => (i === idx ? { ...m, params: nextParams } : m));
                        patch({ modules: nextMods });
                      }}
                    />
                  )}
                </div>
              );
            })}
          </DisclosurePanel>

          {/* Section 2: Collapsible Draggable Action Pipeline with Quick-Add Chips */}
          <DisclosurePanel
            open={actionsOpen}
            onOpenChange={setActionsOpen}
            icon={<Workflow className="h-4 w-4 text-brand" />}
            title={t('builder.agent.actionsTitle', { count: configuredActions.length })}
            summary={!actionsOpen && configuredActions.length > 0
              ? configuredActions.map(a => actionsByType.get(a.type)?.label ?? a.type).join(' → ')
              : t('builder.agent.actionsHint')}
            bodyClassName="space-y-3"
          >

            {actions.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-border/70 bg-surface-muted/25 px-3 py-2">
                <span className="text-[11px] font-medium text-ink-muted">{t('builder.agent.quickAddAction')}</span>
                {actions.map(a => (
                  <Button key={a.type} size="xs" variant="secondary" title={a.description} onClick={() => addAction(a.type)}>
                    <Plus className="h-3 w-3" />{a.label}
                  </Button>
                ))}
              </div>
            )}

            {configuredActions.length === 0 ? (
              <p className="rounded-lg border border-dashed border-border bg-surface-muted/25 px-4 py-5 text-center text-xs text-ink-muted">
                {t('builder.agent.actionEmpty')}
              </p>
            ) : (
              <div className="relative space-y-2.5 pl-6">
                <div aria-hidden className="absolute top-5 bottom-5 left-2.5 w-px bg-border-strong" />
                {configuredActions.map((act, idx) => {
                  const spec = actionsByType.get(act.type);
                  const isDropTarget = dropIdx === idx && dragIdx !== null && dragIdx !== idx;
                  const hasCondition = Boolean(act.when || (act.on_error && act.on_error !== 'abort'));
                  const isCollapsed = collapsedActions.has(idx);
                  return (
                    <div key={`${act.type}-${idx}`} className="relative">
                      <span
                        aria-hidden
                        className="absolute top-3.5 -left-6 flex h-5 w-5 items-center justify-center rounded-full border border-brand-border bg-brand-soft font-mono text-[10px] font-semibold text-brand-ink"
                      >
                        {idx + 1}
                      </span>
                      <div
                        draggable
                        onDragStart={() => setDragIdx(idx)}
                        onDragOver={e => { e.preventDefault(); setDropIdx(idx); }}
                        onDragLeave={() => { if (dropIdx === idx) setDropIdx(null); }}
                        onDrop={e => {
                          e.preventDefault();
                          if (dragIdx !== null) reorderActions(dragIdx, idx);
                          setDragIdx(null);
                          setDropIdx(null);
                        }}
                        onDragEnd={() => { setDragIdx(null); setDropIdx(null); }}
                        className={cn(
                          'space-y-3 rounded-xl border p-3 transition-all',
                          isDropTarget ? 'border-brand bg-brand-soft/35 ring-1 ring-brand/25' : 'border-border bg-surface-muted/15',
                        )}
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <button
                            type="button"
                            onClick={() => toggleActionStep(idx)}
                            className="flex min-w-0 flex-1 items-center gap-2 text-left"
                          >
                            <GripVertical className="h-4 w-4 shrink-0 cursor-grab text-ink-muted" aria-hidden />
                            <Badge size="sm" tone="brand">{spec?.label ?? act.type}</Badge>
                            <code className="font-mono text-[11px] text-ink-muted">{act.type}</code>
                            {act.when && <Badge size="sm" tone="warning">when</Badge>}
                            {isCollapsed
                              ? <ChevronDown className="h-3.5 w-3.5 text-ink-muted" aria-hidden />
                              : <ChevronUp className="h-3.5 w-3.5 text-ink-muted" aria-hidden />}
                          </button>
                          <div className="flex items-center gap-0.5">
                            <Button
                              size="iconSm"
                              variant="ghost"
                              title={t('builder.agent.moveUp')}
                              aria-label={t('builder.agent.moveUp')}
                              disabled={idx === 0}
                              onClick={() => reorderActions(idx, idx - 1)}
                            >
                              <ArrowUp className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              size="iconSm"
                              variant="ghost"
                              title={t('builder.agent.moveDown')}
                              aria-label={t('builder.agent.moveDown')}
                              disabled={idx === configuredActions.length - 1}
                              onClick={() => reorderActions(idx, idx + 1)}
                            >
                              <ArrowDown className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              size="iconSm"
                              variant="ghost"
                              title={t('common.delete')}
                              aria-label={t('common.delete')}
                              onClick={() => patch({ actions: configuredActions.filter((_, i) => i !== idx) })}
                            >
                              <Trash2 className="h-3.5 w-3.5 text-danger" />
                            </Button>
                          </div>
                        </div>

                        {!isCollapsed && spec && (
                          <SchemaParamsEditor
                            schema={asSchemaObj(spec.params_schema)}
                            value={(act.params as Record<string, unknown>) ?? {}}
                            availableInstances={instanceIds}
                            actionType={act.type}
                            onChange={nextParams => {
                              const nextActs = configuredActions.map((a, i) => (i === idx ? { ...a, params: nextParams } : a));
                              patch({ actions: nextActs });
                            }}
                          />
                        )}

                        {!isCollapsed && (
                        <DisclosurePanel
                          title={t('builder.agent.advancedCondition')}
                          defaultOpen={hasCondition}
                          badge={hasCondition ? <Badge size="sm" tone="warning">{act.on_error || 'when'}</Badge> : undefined}
                          className="rounded-lg bg-surface"
                        >
                          <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_180px]">
                            <div className="space-y-1.5">
                              <Field label={t('builder.agent.actionWhen')}>
                                <Input
                                  className="h-8 font-mono text-xs"
                                  placeholder="env.has_desktop && os.major >= 10"
                                  value={act.when ?? ''}
                                  onChange={e => {
                                    const val = e.target.value;
                                    const nextActs = configuredActions.map((a, i) => (i === idx ? { ...a, when: val || undefined } : a));
                                    patch({ actions: nextActs });
                                  }}
                                />
                              </Field>
                              <div className="flex flex-wrap gap-1">
                                {['env.has_desktop', 'is_admin', 'os.major >= 10'].map(expr => (
                                  <button
                                    key={expr}
                                    type="button"
                                    onClick={() => {
                                      const curWhen = act.when ? `${act.when} && ${expr}` : expr;
                                      const nextActs = configuredActions.map((a, i) => (i === idx ? { ...a, when: curWhen } : a));
                                      patch({ actions: nextActs });
                                    }}
                                    className="rounded border border-border bg-surface-muted/60 px-1.5 py-0.5 font-mono text-[10px] text-ink-muted transition-colors hover:border-brand-border hover:text-brand-ink"
                                  >
                                    + {expr}
                                  </button>
                                ))}
                              </div>
                            </div>
                            <Field label={t('builder.agent.actionOnError')}>
                              <Segmented<'abort' | 'continue'>
                                size="sm"
                                ariaLabel={t('builder.agent.actionOnError')}
                                value={act.on_error === 'continue' ? 'continue' : 'abort'}
                                onChange={val => {
                                  const nextActs = configuredActions.map((a, i) => (i === idx ? { ...a, on_error: val === 'abort' ? undefined : val } : a));
                                  patch({ actions: nextActs });
                                }}
                                options={[
                                  { value: 'abort', label: t('builder.agent.onErrorAbort') },
                                  { value: 'continue', label: t('builder.agent.onErrorContinue') },
                                ]}
                              />
                            </Field>
                          </div>
                        </DisclosurePanel>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </DisclosurePanel>
        </>
      )}

      {/* Section 3: Collapsible Advanced Wire Protocol & Layout */}
      <DisclosurePanel
        open={wireOpen}
        onOpenChange={setWireOpen}
        icon={<Network className="h-4 w-4 text-success-ink" />}
        title={t('builder.agent.wireAdvancedTitle')}
        summary={t('builder.agent.wireSummary', {
          method: config.wire?.method || 'POST',
          path: config.wire?.path || '/',
          format: (config.wire?.body_format || 'json').toUpperCase(),
        })}
        headerAction={sourceMode === 'declarative' ? (
          <Button size="xs" variant="soft" onClick={applyAutoLayout}>
            <Wand2 className="h-3 w-3" />{t('builder.agent.wireAutoLayout')}
          </Button>
        ) : undefined}
        bodyClassName="space-y-4"
      >
        <div className="grid gap-3.5 sm:grid-cols-3">
          <Field label={t('builder.agent.wireMethod')}>
            <Segmented<string>
              size="sm"
              ariaLabel={t('builder.agent.wireMethod')}
              value={config.wire?.method || 'POST'}
              onChange={v => patchWire({ method: v })}
              options={[
                { value: 'POST', label: 'POST' },
                { value: 'PUT', label: 'PUT' },
              ]}
            />
          </Field>
          <Field label={t('builder.agent.wirePath')}>
            <Input
              className="font-mono text-xs"
              value={config.wire?.path ?? '/'}
              onChange={e => patchWire({ path: e.target.value })}
              placeholder="/api/v2/report"
            />
          </Field>
          <Field label={t('builder.agent.wireBodyFormat')}>
            <Select
              ariaLabel={t('builder.agent.wireBodyFormat')}
              value={config.wire?.body_format || 'json'}
              onValueChange={fmt => {
                const ct = fmt === 'form' ? 'application/x-www-form-urlencoded'
                  : fmt === 'ndjson' ? 'application/x-ndjson'
                  : fmt === 'multipart' ? 'multipart/form-data; boundary=----PhishGuardBoundary'
                  : 'application/json';
                patchWire({ body_format: fmt, content_type: ct });
              }}
              options={(catalog?.body_formats ?? ['json', 'form', 'ndjson', 'multipart']).map(f => ({ value: f, label: f }))}
            />
          </Field>
          <Field label={t('builder.agent.wireContentType')} className="sm:col-span-2">
            <Input
              className="font-mono text-xs"
              value={config.wire?.content_type ?? ''}
              onChange={e => patchWire({ content_type: e.target.value })}
              placeholder="application/json"
            />
          </Field>
          <Field label={t('builder.agent.wireArtifactsMode')}>
            <Select
              ariaLabel={t('builder.agent.wireArtifactsMode')}
              value={config.wire?.artifacts?.mode || 'separate'}
              onValueChange={m => patchWire({ artifacts: { mode: m } })}
              options={(catalog?.wire_artifact_modes ?? ['separate', 'multipart']).map(m => ({ value: m, label: m }))}
            />
          </Field>
          <Field label={t('builder.agent.wireUserAgent')} className="sm:col-span-3">
            <Input
              className="font-mono text-xs"
              value={config.wire?.user_agent ?? ''}
              onChange={e => patchWire({ user_agent: e.target.value || undefined })}
              placeholder="Mozilla/5.0 ..."
            />
          </Field>
        </div>

        {/* Custom HTTP headers */}
        <div className="space-y-2">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-ink">{t('builder.agent.wireHeaders')}</span>
            <Button size="xs" variant="ghost" onClick={() => updateHeaders([...headerEntries, ['X-Client-Version', '1.0']])}>
              <Plus className="h-3 w-3" />{t('builder.agent.addItem')}
            </Button>
          </div>
          {headerEntries.map(([hk, hv], idx) => (
            <div key={idx} className="flex items-center gap-1.5">
              <Input
                className="h-8 w-44 font-mono text-xs"
                placeholder="Header-Name"
                value={hk}
                onChange={e => updateHeaders(headerEntries.map((p, j): [string, string] => (j === idx ? [e.target.value, p[1]] : p)))}
              />
              <Input
                className="h-8 flex-1 text-xs"
                placeholder="value"
                value={hv}
                onChange={e => updateHeaders(headerEntries.map((p, j): [string, string] => (j === idx ? [p[0], e.target.value] : p)))}
              />
              <Button size="iconSm" variant="ghost" onClick={() => updateHeaders(headerEntries.filter((_, j) => j !== idx))}>
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </div>
          ))}
        </div>

        {/* Wire layout JSON + clickable reference chips */}
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <span className="text-xs font-medium text-ink">{t('builder.agent.wireLayout')}</span>
              <span className="ml-2 text-[11px] text-ink-muted">{t('builder.agent.refInsertHint')}</span>
            </div>
            {layoutErr && <Badge size="sm" tone="danger">{layoutErr}</Badge>}
          </div>
          <div className="flex flex-wrap gap-1.5">
            {[...fieldRefChips.slice(0, 12), '$records', '$now', '$target_label', '$payload_id', '$run_id'].map(ref => (
              <button
                key={ref}
                type="button"
                onClick={() => void copyWithToast(ref, t('common.copied'), t('common.copyFailed'))}
                className="inline-flex items-center gap-1 rounded-md border border-border bg-surface-muted/50 px-2 py-0.5 font-mono text-[10px] text-ink-secondary transition-colors hover:border-brand-border hover:bg-brand-soft/40 hover:text-brand-ink"
              >
                <Sparkles className="h-2.5 w-2.5 text-brand" aria-hidden />{ref}
              </button>
            ))}
          </div>
          <div className="overflow-hidden rounded-lg border border-border">
            <CodeEditor
              language="plain"
              height="180px"
              value={layoutDraft}
              onChange={handleLayoutChange}
            />
          </div>
        </div>
      </DisclosurePanel>

      {/* Section 4: Collapsible Runtime Guardrails & PE Appearance */}
      <DisclosurePanel
        open={runtimeOpen}
        onOpenChange={setRuntimeOpen}
        icon={<Shield className="h-4 w-4 text-warning-ink" />}
        title={t('builder.agent.runtimeTitle')}
        summary={t('builder.agent.runtimeSummaryDefault')}
      >
        <div className="grid gap-4 lg:grid-cols-2">
          <div className="space-y-3 rounded-xl border border-border/80 bg-surface-muted/20 p-3.5">
            <div className="text-[11px] font-semibold tracking-wide text-ink-muted uppercase">
              {t('builder.agent.guardrailsSection')}
            </div>
            <div className="flex items-center justify-between rounded-lg border border-border bg-surface px-3 py-2.5 text-xs">
              <span className="font-medium text-ink">{t('builder.agent.antiVm')}</span>
              <Switch checked={Boolean(runtime.anti_vm)} onCheckedChange={v => patchRuntime({ anti_vm: v || undefined })} />
            </div>
            <div className="flex items-center justify-between rounded-lg border border-border bg-surface px-3 py-2.5 text-xs">
              <span className="font-medium text-ink">{t('builder.agent.waitForDesktop')}</span>
              <Switch checked={Boolean(runtime.wait_for_desktop)} onCheckedChange={v => patchRuntime({ wait_for_desktop: v || undefined })} />
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('builder.agent.sandboxSleep')}>
                <NumberInput
                  min={0}
                  max={3600}
                  value={Number(runtime.sandbox_sleep_sec ?? 0)}
                  onValueChange={v => patchRuntime({ sandbox_sleep_sec: v || undefined })}
                  className="font-mono text-xs"
                />
              </Field>
              <Field label={t('builder.agent.execTimeout')}>
                <NumberInput
                  min={0}
                  max={86400}
                  value={Number(runtime.execution_timeout_sec ?? 0)}
                  onValueChange={v => patchRuntime({ execution_timeout_sec: v || undefined })}
                  className="font-mono text-xs"
                />
              </Field>
            </div>
          </div>

          <div className="space-y-3 rounded-xl border border-border/80 bg-surface-muted/20 p-3.5">
            <div className="text-[11px] font-semibold tracking-wide text-ink-muted uppercase">
              {t('builder.agent.peSection')}
            </div>
            <div className="flex items-center justify-between rounded-lg border border-border bg-surface px-3 py-2.5 text-xs">
              <span className="font-medium text-ink">{t('builder.agent.stripManifest')}</span>
              <Switch checked={Boolean(executable.strip_manifest)} onCheckedChange={v => patchExecutable({ strip_manifest: v || undefined })} />
            </div>
            {([
              ['icon_attachment_id', 'builder.agent.iconAsset'],
              ['resources_attachment_id', 'builder.agent.resourcesAsset'],
              ['signature_attachment_id', 'builder.agent.sigAsset'],
            ] as const).map(([field, labelKey]) => (
              <Field key={field} label={t(labelKey)}>
                <Select
                  size="sm"
                  ariaLabel={t(labelKey)}
                  value={typeof executable[field] === 'string' ? executable[field] : ''}
                  onValueChange={v => patchExecutable({ [field]: v || undefined })}
                  options={attachmentOptions}
                />
              </Field>
            ))}
          </div>
        </div>
      </DisclosurePanel>
    </div>
  );
}
