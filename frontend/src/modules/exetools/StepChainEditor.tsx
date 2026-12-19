import { useEffect, useMemo, useRef, useState } from 'react';
import { ChevronDown, ChevronRight, Plus, Trash2 } from 'lucide-react';
import type { StepConfig } from '@/api/exetools';
import { Alert, Badge, Button, Combobox, Input, Skeleton } from '@/design-system';
import { useT } from '@/i18n';
import { formatBytes } from '@/lib/format';
import {
  newStep, paramText, schemaProperties, stepDescription, stepLabel, useAllAttachmentOptions, useStepMetas,
  type ParamProp,
} from './exetoolsUtils';

export interface StepChainEditorProps {
  steps: StepConfig[]; onChange: (steps: StepConfig[]) => void; templateCode?: string; disabled?: boolean;
}

export function StepChainEditor({ steps, onChange, templateCode, disabled = false }: StepChainEditorProps) {
  const { t, dynamicT } = useT();
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set());
  const lastEmittedRef = useRef<StepConfig[] | null>(null);
  const { query: stepsQuery, metas, stepNames } = useStepMetas();
  const attachmentsQuery = useAllAttachmentOptions();

  useEffect(() => { if (steps !== lastEmittedRef.current) setCollapsed(new Set()); lastEmittedRef.current = steps; }, [steps]);

  const emit = (next: StepConfig[]) => { lastEmittedRef.current = next; onChange(next); };
  const move = (index: number, delta: -1 | 1) => {
    const target = index + delta;
    if (disabled || target < 0 || target >= steps.length) return;
    const next = [...steps]; [next[index], next[target]] = [next[target]!, next[index]!]; emit(next);
  };
  const updateParams = (index: number, params: Record<string, unknown> | undefined) => {
    if (!disabled) emit(steps.map((s, i) => (i === index ? { ...s, params: params && Object.keys(params).length > 0 ? params : undefined } : s)));
  };
  const toggleCollapse = (key: string) =>
    setCollapsed(prev => { const next = new Set(prev); if (next.has(key)) next.delete(key); else next.add(key); return next; });

  const attachmentOptions = useMemo(
    () => (attachmentsQuery.data ?? []).map(a => ({ value: a.id, label: a.name, description: `${formatBytes(a.size_bytes)} · ${a.content_type || '—'}` })),
    [attachmentsQuery.data],
  );

  if (stepsQuery.isError) {
    return <Alert tone="danger" action={<Button variant="secondary" size="xs" onClick={() => void stepsQuery.refetch()}>{t('common.retry')}</Button>}>{t('exetools.pp.stepsLoadFailed')}</Alert>;
  }
  if (stepsQuery.isLoading) {
    return <div className="space-y-2">{[0, 1, 2].map(i => <Skeleton key={i} className="h-16 rounded-lg" />)}</div>;
  }

  return (
    <div className="grid items-start gap-5 @4xl/page:grid-cols-[minmax(0,1fr)_280px]">
      <div className="space-y-2.5">
        {steps.length === 0 && (
          <div className="rounded-xl border border-dashed border-border bg-surface-muted/20 px-4 py-8 text-center text-xs text-ink-muted">{t('exetools.pp.stepEmpty')}</div>
        )}
        {steps.map((step, index) => {
          const key = step._key ?? `${step.step}-${index}`;
          const meta = metas[step.step];
          const props = schemaProperties(meta);
          const hasParams = Object.keys(props).length > 0;
          const isCollapsed = collapsed.has(key) || !hasParams;
          const missing = templateCode ? (meta?.requires ?? []).filter(m => !templateCode.includes(m)) : [];
          const desc = stepDescription(step.step, metas, dynamicT);
          return (
            <div key={key} className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs transition-colors hover:border-border-strong">
              <div className="flex flex-wrap items-center gap-2.5 px-3.5 py-2.5">
                <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-brand-soft font-mono text-[11px] font-bold text-brand-ink tnum">{String(index + 1).padStart(2, '0')}</span>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <span className="truncate text-sm font-semibold text-ink" title={desc || t('exetools.pp.unknownStep')}>{stepLabel(step.step, metas, dynamicT)}</span>
                    {missing.length > 0 && (
                      <span className="cursor-help rounded-md bg-warning-soft px-1.5 py-0.5 text-[10px] font-medium text-warning-ink" title={t('exetools.stepEditor.missingMarker', { markers: missing.join(', ') })}>
                        {t('exetools.stepEditor.missingBadge')}
                      </span>
                    )}
                  </div>
                  {desc && isCollapsed && <p className="mt-0.5 truncate text-[11px] text-ink-muted">{desc}</p>}
                </div>
                <div className="flex shrink-0 items-center gap-0.5">
                  {hasParams && (
                    <Button variant="ghost" size="xs" aria-expanded={!isCollapsed} aria-label={isCollapsed ? t('exetools.pp.expand') : t('exetools.pp.collapse')} onClick={() => toggleCollapse(key)}>
                      {isCollapsed ? <ChevronRight className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                    </Button>
                  )}
                  <Button variant="ghost" size="xs" aria-label={t('exetools.pp.moveUp')} disabled={disabled || index === 0} onClick={() => move(index, -1)}>↑</Button>
                  <Button variant="ghost" size="xs" aria-label={t('exetools.pp.moveDown')} disabled={disabled || index === steps.length - 1} onClick={() => move(index, 1)}>↓</Button>
                  <Button variant="ghost" size="xs" aria-label={t('exetools.pp.remove')} disabled={disabled} onClick={() => !disabled && emit(steps.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
                </div>
              </div>
              {hasParams && !isCollapsed && (
                <div className="space-y-3 border-t border-border px-3 py-3">
                  {desc && <p className="text-[11px] leading-relaxed text-ink-muted">{desc}</p>}
                  {Object.entries(props).map(([propKey, prop]) => (
                    <ParamField
                      key={propKey} stepName={step.step} propKey={propKey} prop={prop} value={step.params?.[propKey]}
                      attachmentOptions={attachmentOptions} disabled={disabled}
                      onChange={value => {
                        const nextParams = { ...(step.params ?? {}) };
                        if (value === undefined || value === null || value === '') delete nextParams[propKey]; else nextParams[propKey] = value;
                        updateParams(index, nextParams);
                      }}
                    />
                  ))}
                </div>
              )}
            </div>
          );
        })}
      </div>

      <div className="overflow-hidden rounded-xl border border-border bg-surface-muted/25">
        <div className="border-b border-border/80 bg-surface-muted/40 px-3.5 py-2.5">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-semibold text-ink">{t('exetools.pp.availableSteps')}</span>
            <Badge size="sm" tone="neutral">{stepNames.length}</Badge>
          </div>
          <p className="mt-0.5 text-[11px] text-ink-muted">{t('exetools.pp.availableStepsHint')}</p>
        </div>
        <div className="max-h-[420px] space-y-1.5 overflow-y-auto overscroll-contain p-2.5">
          {stepNames.map(name => {
            const desc = stepDescription(name, metas, dynamicT);
            return (
              <button
                key={name} type="button" disabled={disabled} onClick={() => emit([...steps, newStep(name, metas[name])])}
                className="group flex w-full items-start gap-2.5 rounded-lg border border-border/80 bg-surface px-3 py-2 text-left transition-[border-color,background-color] hover:border-brand/45 hover:bg-brand-soft/35 disabled:cursor-not-allowed disabled:opacity-50"
              >
                <span className="mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-md bg-surface-muted text-ink-muted transition-colors group-hover:bg-brand group-hover:text-on-brand"><Plus className="h-3 w-3" /></span>
                <div className="min-w-0 flex-1">
                  <div className="truncate text-xs font-medium text-ink">{stepLabel(name, metas, dynamicT)}</div>
                  {desc && <div className="mt-0.5 line-clamp-2 text-[10.5px] leading-snug text-ink-muted">{desc}</div>}
                </div>
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}

function ParamField({
  stepName, propKey, prop, value, attachmentOptions, disabled, onChange,
}: {
  stepName: string; propKey: string; prop: ParamProp; value: unknown;
  attachmentOptions: Array<{ value: string; label: string; description?: string }>;
  disabled: boolean; onChange: (value: unknown) => void;
}) {
  const { t, dynamicT } = useT();
  const label = paramText(stepName, propKey, prop, 'title', dynamicT);
  const description = paramText(stepName, propKey, prop, 'description', dynamicT);
  const defaultText = typeof prop.default === 'string' || typeof prop.default === 'number' ? String(prop.default) : '';
  const placeholder = defaultText || (prop.format === 'attachment' ? t('exetools.pp.selectFile') : propKey);
  const isNumeric = prop.type === 'integer' || prop.type === 'number';
  const items = Array.isArray(value) ? (value as string[]) : [];
  const setAt = (idx: number, next: string) => { const c = [...items]; c[idx] = next; onChange(c); };
  const renderAttachment = (val: string, onVal: (next: string) => void, className?: string) => (
    <Combobox value={val} onValueChange={onVal} allowEmpty options={attachmentOptions} searchPlaceholder={t('exetools.pp.searchAttachment')} emptyLabel={t('exetools.pp.noAttachment')} className={className} disabled={disabled} />
  );

  return (
    <div className="space-y-1.5">
      <div className="text-xs font-medium text-ink" title={description}>{label}</div>
      {prop.type === 'array' ? (
        <>
          {items.map((item, idx) => (
            <div key={idx} className="flex items-center gap-1.5">
              {prop.items?.format === 'attachment'
                ? renderAttachment(item, next => setAt(idx, next), 'flex-1')
                : <Input value={item} onChange={e => setAt(idx, e.target.value)} className="flex-1" disabled={disabled} />}
              <Button variant="ghost" size="xs" aria-label={t('exetools.pp.remove')} disabled={disabled} onClick={() => onChange(items.filter((_, i) => i !== idx))}><Trash2 className="h-3.5 w-3.5" /></Button>
            </div>
          ))}
          <Button variant="secondary" size="xs" disabled={disabled} onClick={() => onChange([...items, ''])}><Plus className="h-3 w-3" />{t('exetools.pp.addFile')}</Button>
        </>
      ) : prop.format === 'attachment' ? (
        renderAttachment(typeof value === 'string' ? value : '', onChange)
      ) : (
        <Input
          type={isNumeric ? 'number' : 'text'} value={typeof value === 'string' || typeof value === 'number' ? String(value) : ''}
          placeholder={placeholder} disabled={disabled} className={isNumeric ? 'w-36' : undefined}
          onChange={e => onChange(isNumeric ? (e.target.value === '' ? undefined : Number(e.target.value)) : e.target.value)}
        />
      )}
    </div>
  );
}
