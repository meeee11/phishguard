import { ChevronDown, ChevronRight, Star } from 'lucide-react';
import type { SandboxResult } from '@/api/generated';
import { Badge } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { ACTION_KEY, labelOf } from './scenarioFlowUtils';

export interface SandboxTrackProbe {
  tracked: boolean;
  eventType: string;
  linkKind: string;
  label: string;
  href: string;
  goal: boolean;
  reason: string;
  internalPath?: string;
}

export interface SandboxStepLogEntry {
  stepNo: number;
  pagePath: string;
  pageTitle: string;
  triggerLabel: string;
  actionType: string;
  actionMessage?: string;
  redirectUrl?: string;
  matchedTransition?: string;
  trace: NonNullable<SandboxResult['trace']>;
  probes: SandboxTrackProbe[];
}

function VarList({ entries, prefix = '', brand = false }: { entries: Array<[string, string]>; prefix?: string; brand?: boolean }) {
  return (
    <div className="space-y-1.5">
      {entries.map(([k, v]) => (
        <div key={k} className={cn('rounded-md border px-2 py-1.5 font-mono text-[11px]', brand ? 'border-brand-border/60 bg-brand-soft/30' : 'border-border bg-surface')}>
          <div className={brand ? 'text-brand-ink' : 'text-ink-muted'}>{prefix}{k}</div>
          <div className="mt-0.5 break-all text-ink">{v || '""'}</div>
        </div>
      ))}
    </div>
  );
}

interface SandboxInspectorSidebarProps {
  varEntries: Array<[string, string]>;
  flowVarEntries: Array<[string, string]>;
  stepLog: SandboxStepLogEntry[];
  openSteps: Record<number, boolean>;
  onToggleStep: (stepNo: number) => void;
}

export function SandboxInspectorSidebar({
  varEntries, flowVarEntries, stepLog, openSteps, onToggleStep,
}: SandboxInspectorSidebarProps) {
  const { t } = useT();

  return (
    <div className="flex max-h-[580px] flex-col gap-3 overflow-y-auto overscroll-contain rounded-xl border border-border bg-surface-muted/30 p-3 text-xs group-data-[expanded=true]/modal:max-h-[calc(94dvh-280px)]">
      <div>
        <div className="mb-1.5 font-semibold text-ink">{t('scenarios.sandbox.vars')}</div>
        {varEntries.length === 0 ? <div className="text-[11px] text-ink-muted">{t('common.empty')}</div> : <VarList entries={varEntries} />}
      </div>
      {flowVarEntries.length > 0 && (
        <div className="border-t border-border pt-2.5">
          <div className="mb-1.5 font-semibold text-ink">{t('scenarios.sandbox.flowVars')}</div>
          <VarList entries={flowVarEntries} prefix="$var." brand />
        </div>
      )}
      {stepLog.length > 0 && (
        <div className="border-t border-border pt-2.5">
          <div className="mb-1.5 font-semibold text-ink">{t('scenarios.sandbox.historyTitle', { count: stepLog.length })}</div>
          <div className="space-y-1.5">
            {[...stepLog].reverse().map(entry => {
              const isOpen = Boolean(openSteps[entry.stepNo]);
              const actionLabel = entry.actionType && entry.actionType !== 'none'
                ? labelOf(t, ACTION_KEY, entry.actionType)
                : '';
              return (
                <div key={entry.stepNo} className="overflow-hidden rounded-lg border border-border bg-surface">
                  <button
                    type="button"
                    aria-expanded={isOpen}
                    onClick={() => onToggleStep(entry.stepNo)}
                    className="flex w-full items-center justify-between gap-1.5 px-2 py-1.5 text-left hover:bg-surface-hover/55"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1">
                        <span className="font-mono text-[10px] font-semibold text-brand-ink">{t('scenarios.sandbox.stepLabel', { step: entry.stepNo })}</span>
                        <span className="truncate font-mono text-[11px] font-medium text-ink" title={entry.pagePath}>{entry.pagePath}</span>
                        {actionLabel && (
                          <Badge size="sm" tone={entry.actionType === 'feedback' ? 'warning' : entry.actionType === 'page_not_found' ? 'danger' : 'info'}>
                            {actionLabel}
                          </Badge>
                        )}
                      </div>
                      <div className="mt-0.5 truncate text-[10px] text-ink-muted">{entry.triggerLabel}</div>
                    </div>
                    {isOpen ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-ink-muted" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" />}
                  </button>
                  {isOpen && (
                    <div className="space-y-1.5 border-t border-border/70 bg-surface-muted/20 px-2 py-1.5 text-[11px]">
                      {entry.actionMessage && (
                        <div className="rounded border border-border bg-surface px-2 py-1 text-[10px] text-ink-secondary">{entry.actionMessage}</div>
                      )}
                      {entry.redirectUrl && (
                        <div className="truncate rounded border border-info-border bg-info-soft/40 px-2 py-1 font-mono text-[10px] text-info-ink" title={entry.redirectUrl}>→ {entry.redirectUrl}</div>
                      )}
                      {entry.probes.length > 0 && (
                        <div className="space-y-1">
                          {entry.probes.map((probe, pi) => (
                            <div key={pi} className="rounded border border-border bg-surface px-2 py-1 text-[10px]">
                              <div className="flex flex-wrap items-center gap-1">
                                <Badge size="sm" tone={probe.tracked ? 'success' : 'neutral'}>{t(probe.tracked ? 'scenarios.sandbox.trackProbeTracked' : 'scenarios.sandbox.trackProbeIgnored')}</Badge>
                                <span className="truncate font-medium text-ink">{probe.label || probe.eventType}</span>
                                {probe.goal && <Star className="h-2.5 w-2.5 fill-warning text-warning" aria-hidden />}
                              </div>
                              {probe.href && <div className="mt-0.5 truncate font-mono text-ink-muted">{probe.href}</div>}
                            </div>
                          ))}
                        </div>
                      )}
                      {entry.trace.length > 0 && (
                        <div className="space-y-1">
                          <div className="text-[10px] font-medium text-ink-muted">{t('scenarios.sandbox.traceTitle', { count: entry.trace.length })}</div>
                          {entry.trace.map((step, idx) => (
                            <div key={`${step.kind}-${step.id ?? idx}-${idx}`} className="rounded-md border border-border bg-surface px-2 py-1 text-[10px]">
                              <div className="flex items-center justify-between gap-1.5">
                                <span className="truncate font-mono font-medium text-ink">{step.action || step.kind}</span>
                                <Badge size="sm" tone={step.matched ? 'success' : 'neutral'}>{t(step.matched ? 'scenarios.sandbox.matchedBadge' : 'scenarios.sandbox.skippedBadge')}</Badge>
                              </div>
                              <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-ink-muted">
                                {step.trigger && <span>{step.trigger}</span>}
                                {typeof step.priority === 'number' && <span>P{step.priority}</span>}
                                {step.reason && <span className="truncate">{step.reason}</span>}
                              </div>
                              {step.detail && <div className="mt-0.5 break-all font-mono text-ink-secondary">{step.detail}</div>}
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}
