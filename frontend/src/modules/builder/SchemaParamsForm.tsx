import { useState } from 'react';
import { Code2, Plus, SlidersHorizontal, Trash2 } from 'lucide-react';
import {
  Badge, Button, Checkbox, Field, Input, Segmented, Select, Textarea,
} from '@/design-system';
import { useT } from '@/i18n';
import { JsonTextarea } from './JsonTextarea';

interface SchemaProperty {
  type?: string;
  enum?: string[];
  minimum?: number;
  maximum?: number;
  default?: unknown;
  items?: SchemaProperty;
  properties?: Record<string, SchemaProperty>;
  additionalProperties?: SchemaProperty | boolean;
}

interface ObjectSchema {
  properties?: Record<string, SchemaProperty>;
  required?: string[];
}

export interface InstanceOption {
  id: string;
  label: string;
}

interface SchemaParamsFormProps {
  label: string;
  schema?: unknown;
  value: Record<string, unknown>;
  onChange: (next: Record<string, unknown>) => void;
  onValidityChange?: (valid: boolean) => void;
  instanceOptions?: InstanceOption[];
}

const DELAY_PRESETS = [500, 1000, 3000, 5000] as const;

function asObjectSchema(raw: unknown): ObjectSchema | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const s = raw as ObjectSchema;
  if (!s.properties || typeof s.properties !== 'object') return null;
  return s;
}

export function SchemaParamsForm({
  label, schema, value, onChange, onValidityChange, instanceOptions,
}: SchemaParamsFormProps) {
  const { t } = useT();
  const [rawMode, setRawMode] = useState(false);

  const objSchema = asObjectSchema(schema);
  const propEntries = objSchema?.properties ? Object.entries(objSchema.properties) : [];
  const requiredSet = new Set(objSchema?.required ?? []);

  const fieldLabel = (key: string): string => {
    const map: Record<string, string> = {
      ms: t('builder.v4.waitMs'),
      what: t('builder.v4.sendWhat'),
      path: t('builder.v4.openFilePath'),
      arguments: t('builder.v4.openFileArgs'),
      title: t('builder.agent.param.title'),
      text: t('builder.agent.param.text'),
      url: t('builder.agent.param.url'),
      delete_self: t('builder.agent.param.delete_self'),
      paths: t('builder.agent.param.paths'),
      code: t('builder.agent.param.code'),
      limit: t('builder.agent.param.limit'),
      include_path: t('builder.agent.param.include_path'),
      format: t('builder.agent.param.format'),
      quality: t('builder.agent.param.quality'),
      monitors: t('builder.agent.param.monitors'),
      variables: t('builder.agent.param.variables'),
      values: t('builder.agent.param.values'),
      fields: t('builder.agent.param.fields'),
    };
    return map[key] ?? key;
  };

  const enumOptionLabel = (key: string, opt: string): string => {
    if (key === 'what') {
      if (opt === 'both') return t('builder.v4.sendWhat.both');
      if (opt === 'events') return t('builder.v4.sendWhat.events');
      if (opt === 'artifacts') return t('builder.v4.sendWhat.artifacts');
    }
    if (key === 'monitors') {
      if (opt === 'all') return t('builder.agent.param.monitors.all');
      if (opt === 'primary') return t('builder.agent.param.monitors.primary');
    }
    return opt;
  };

  const setKey = (key: string, nextVal: unknown) => {
    onChange({ ...value, [key]: nextVal });
  };

  if (propEntries.length === 0) {
    return (
      <Field label={label}>
        <JsonTextarea
          rows={2}
          ariaLabel={label}
          value={value}
          onValidityChange={onValidityChange}
          onChange={v => onChange((v && typeof v === 'object' && !Array.isArray(v) ? v : {}) as Record<string, unknown>)}
        />
      </Field>
    );
  }

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11px] font-medium text-ink-muted">{label}</span>
        <Button
          size="xs"
          variant="ghost"
          onClick={() => {
            if (rawMode) onValidityChange?.(true);
            setRawMode(prev => !prev);
          }}
        >
          {rawMode ? <SlidersHorizontal className="h-3 w-3" /> : <Code2 className="h-3 w-3" />}
          {rawMode ? t('builder.v4.paramsVisual') : t('builder.v4.paramsRaw')}
        </Button>
      </div>

      {rawMode ? (
        <JsonTextarea
          rows={3}
          ariaLabel={label}
          value={value}
          onValidityChange={onValidityChange}
          onChange={v => onChange((v && typeof v === 'object' && !Array.isArray(v) ? v : {}) as Record<string, unknown>)}
        />
      ) : (
        <div className="grid gap-3 rounded-lg border border-border/80 bg-surface p-2.5 sm:grid-cols-2">
          {propEntries.map(([key, prop]) => {
            const cur = value[key] ?? prop.default;
            const req = requiredSet.has(key);

            // Instance picker for array<string> "instances"
            if (key === 'instances' && prop.type === 'array' && instanceOptions) {
              const selected = Array.isArray(cur) ? cur.filter((x): x is string => typeof x === 'string') : [];
              const knownIds = new Set(instanceOptions.map(o => o.id));
              const unknown = selected.filter(id => !knownIds.has(id));
              const toggle = (id: string, checked: boolean) => {
                const next = checked
                  ? (selected.includes(id) ? selected : [...selected, id])
                  : selected.filter(x => x !== id);
                setKey(key, next);
              };
              return (
                <div key={key} className="space-y-2 sm:col-span-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-medium text-ink-secondary">{fieldLabel(key)}</span>
                    {instanceOptions.length > 0 && (
                      <Button
                        size="xs"
                        variant="ghost"
                        onClick={() => setKey(key, instanceOptions.map(o => o.id))}
                      >
                        {t('builder.v4.selectAllModules')}
                      </Button>
                    )}
                  </div>
                  {instanceOptions.length === 0 ? (
                    <p className="text-[11px] text-ink-muted">{t('builder.v4.noModulesYet')}</p>
                  ) : (
                    <div className="flex flex-wrap gap-2">
                      {instanceOptions.map(opt => (
                        <Checkbox
                          key={opt.id}
                          checked={selected.includes(opt.id)}
                          label={opt.label}
                          onCheckedChange={checked => toggle(opt.id, checked)}
                        />
                      ))}
                    </div>
                  )}
                  {unknown.length > 0 && (
                    <div className="flex flex-wrap gap-1.5">
                      {unknown.map(id => (
                        <Badge key={id} size="sm" tone="warning">
                          {t('builder.v4.unknownModuleRef', { id })}
                        </Badge>
                      ))}
                    </div>
                  )}
                </div>
              );
            }

            // Boolean toggle
            if (prop.type === 'boolean') {
              return (
                <label key={key} className="flex items-center gap-2 self-end pb-1.5 text-xs text-ink">
                  <Checkbox
                    checked={Boolean(cur)}
                    onCheckedChange={checked => setKey(key, checked)}
                  />
                  {fieldLabel(key)}
                </label>
              );
            }

            // Enum selector
            if (Array.isArray(prop.enum) && prop.enum.length > 0) {
              const strVal = typeof cur === 'string' ? cur : prop.enum[0]!;
              if (prop.enum.length <= 3) {
                return (
                  <Field key={key} label={fieldLabel(key)} required={req} className="sm:col-span-2">
                    <Segmented<string>
                      size="sm"
                      ariaLabel={fieldLabel(key)}
                      value={strVal}
                      onChange={v => setKey(key, v)}
                      options={prop.enum.map(opt => ({ value: opt, label: enumOptionLabel(key, opt) }))}
                    />
                  </Field>
                );
              }
              return (
                <Field key={key} label={fieldLabel(key)} required={req}>
                  <Select
                    size="sm"
                    ariaLabel={fieldLabel(key)}
                    value={strVal}
                    onValueChange={v => setKey(key, v)}
                    options={prop.enum.map(opt => ({ value: opt, label: enumOptionLabel(key, opt) }))}
                  />
                </Field>
              );
            }

            // Integer / Number
            if (prop.type === 'integer' || prop.type === 'number') {
              const numVal = typeof cur === 'number' && Number.isFinite(cur) ? cur : 0;
              return (
                <Field key={key} label={fieldLabel(key)} required={req}>
                  <div className="space-y-1.5">
                    <Input
                      type="number"
                      min={prop.minimum}
                      max={prop.maximum}
                      value={String(numVal)}
                      onChange={e => {
                        const n = Number(e.target.value);
                        setKey(key, Number.isFinite(n) ? n : 0);
                      }}
                    />
                    {key === 'ms' && (
                      <div className="flex flex-wrap gap-1">
                        {DELAY_PRESETS.map(ms => (
                          <button
                            key={ms}
                            type="button"
                            onClick={() => setKey(key, ms)}
                            className="rounded border border-border bg-surface-muted/50 px-1.5 py-0.5 font-mono text-[10px] text-ink-muted hover:border-brand hover:text-ink"
                          >
                            {ms >= 1000 ? `${ms / 1000}s` : `${ms}ms`}
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                </Field>
              );
            }

            // String array
            if (prop.type === 'array' && prop.items?.type === 'string') {
              const list = Array.isArray(cur) ? cur.filter((x): x is string => typeof x === 'string') : [];
              return (
                <div key={key} className="space-y-2 sm:col-span-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-medium text-ink-secondary">{fieldLabel(key)}</span>
                    <Button size="xs" variant="secondary" onClick={() => setKey(key, [...list, ''])}>
                      <Plus className="h-3 w-3" />
                      {t('builder.v4.addEntry')}
                    </Button>
                  </div>
                  {list.map((item, i) => (
                    <div key={i} className="flex items-center gap-1.5">
                      <Input
                        value={item}
                        onChange={e => {
                          const copy = [...list];
                          copy[i] = e.target.value;
                          setKey(key, copy);
                        }}
                      />
                      <Button
                        size="iconSm"
                        variant="ghost"
                        aria-label={t('common.delete')}
                        onClick={() => setKey(key, list.filter((_, j) => j !== i))}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  ))}
                </div>
              );
            }

            // Object array (structured rows)
            if (prop.type === 'array' && prop.items?.type === 'object' && prop.items.properties) {
              const subProps = Object.entries(prop.items.properties);
              const list = Array.isArray(cur)
                ? cur.filter((x): x is Record<string, unknown> => Boolean(x && typeof x === 'object' && !Array.isArray(x)))
                : [];
              const addRow = () => {
                const blank: Record<string, unknown> = {};
                for (const [sk, sp] of subProps) {
                  blank[sk] = Array.isArray(sp.enum) && sp.enum.length > 0 ? sp.enum[0] : '';
                }
                setKey(key, [...list, blank]);
              };
              return (
                <div key={key} className="space-y-2 sm:col-span-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-medium text-ink-secondary">{fieldLabel(key)}</span>
                    <Button size="xs" variant="secondary" onClick={addRow}>
                      <Plus className="h-3 w-3" />
                      {t('builder.v4.addEntry')}
                    </Button>
                  </div>
                  {list.map((row, idx) => (
                    <div key={idx} className="flex flex-wrap items-end gap-2 rounded-lg border border-border bg-surface-muted/20 p-2">
                      {subProps.map(([sk, sp]) => (
                        <Field key={sk} label={sk} className="min-w-28 flex-1">
                          {Array.isArray(sp.enum) && sp.enum.length > 0 ? (
                            <Select
                              size="sm"
                              ariaLabel={sk}
                              value={typeof row[sk] === 'string' ? row[sk] : sp.enum[0]!}
                              onValueChange={v => {
                                const copy = [...list];
                                copy[idx] = { ...row, [sk]: v };
                                setKey(key, copy);
                              }}
                              options={sp.enum.map(e => ({ value: e, label: e }))}
                            />
                          ) : (
                            <Input
                              value={typeof row[sk] === 'string' ? row[sk] : ''}
                              onChange={e => {
                                const copy = [...list];
                                copy[idx] = { ...row, [sk]: e.target.value };
                                setKey(key, copy);
                              }}
                            />
                          )}
                        </Field>
                      ))}
                      <Button
                        size="iconSm"
                        variant="ghost"
                        aria-label={t('common.delete')}
                        onClick={() => setKey(key, list.filter((_, j) => j !== idx))}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  ))}
                </div>
              );
            }

            // String key-value map object
            if (prop.type === 'object' && prop.additionalProperties && typeof prop.additionalProperties === 'object') {
              const mapObj = cur && typeof cur === 'object' && !Array.isArray(cur)
                ? (cur as Record<string, string>)
                : {};
              const entries = Object.entries(mapObj);
              const updateEntries = (nextEntries: Array<[string, string]>) => {
                const obj: Record<string, string> = {};
                for (const [k, v] of nextEntries) {
                  if (k !== '') obj[k] = v;
                }
                setKey(key, obj);
              };
              return (
                <div key={key} className="space-y-2 sm:col-span-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-medium text-ink-secondary">{fieldLabel(key)}</span>
                    <Button
                      size="xs"
                      variant="secondary"
                      onClick={() => {
                        let n = entries.length + 1;
                        while (Object.prototype.hasOwnProperty.call(mapObj, `field_${n}`)) n++;
                        updateEntries([...entries, [`field_${n}`, '']]);
                      }}
                    >
                      <Plus className="h-3 w-3" />
                      {t('builder.v4.addEntry')}
                    </Button>
                  </div>
                  {entries.map(([ek, ev], idx) => (
                    <div key={idx} className="flex items-center gap-1.5">
                      <Input
                        className="w-40 font-mono text-xs"
                        value={ek}
                        onChange={e => {
                          const copy = [...entries] as Array<[string, string]>;
                          copy[idx] = [e.target.value, ev];
                          updateEntries(copy);
                        }}
                      />
                      <Input
                        className="flex-1"
                        value={String(ev ?? '')}
                        onChange={e => {
                          const copy = [...entries] as Array<[string, string]>;
                          copy[idx] = [ek, e.target.value];
                          updateEntries(copy);
                        }}
                      />
                      <Button
                        size="iconSm"
                        variant="ghost"
                        aria-label={t('common.delete')}
                        onClick={() => updateEntries(entries.filter((_, j) => j !== idx))}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  ))}
                </div>
              );
            }

            // Default string input
            const strVal = typeof cur === 'string' ? cur : '';
            return (
              <Field key={key} label={fieldLabel(key)} required={req} className={key === 'text' || key === 'url' ? 'sm:col-span-2' : undefined}>
                {key === 'text' ? (
                  <Textarea rows={2} value={strVal} onChange={e => setKey(key, e.target.value)} />
                ) : (
                  <Input value={strVal} onChange={e => setKey(key, e.target.value)} />
                )}
              </Field>
            );
          })}
        </div>
      )}
    </div>
  );
}
