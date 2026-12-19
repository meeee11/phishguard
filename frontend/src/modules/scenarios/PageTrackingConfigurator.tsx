import { useMemo, useState } from 'react';
import {
  AlertTriangle, CheckCircle2, Crosshair, Download, ExternalLink, FormInput, Link2, Mail,
  MousePointerClick, Plus, RotateCcw, SlidersHorizontal, Star, Trash2,
} from 'lucide-react';
import {
  Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, Checkbox,
  EmptyState, Input, Segmented, Select, Switch, Tooltip, type BadgeTone,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import {
  TRACK_BEHAVIOR_LABEL_KEY, TRACK_BEHAVIOR_OPTIONS, applyTrackingPatch, defaultPageTrackingConfig,
  evaluateScannedElement, isDefaultPageTrackingConfig, normPath, scanTrackableElements,
  type PageTrackingConfig, type PageTrackingMode, type PageTrackingRule, type ScannedTrackableElement,
  type TrackBehaviorKey,
} from './scenarioFlowUtils';

type FilterTab = 'all' | 'links' | 'buttons' | 'inputs' | 'advanced';
type AdvMatch = 'selector' | 'url_contains' | 'url_prefix';

const BEHAVIOR_GROUPS: ReadonlyArray<{ id: string; titleKey: TranslationKey; items: readonly TrackBehaviorKey[] }> = [
  { id: 'clicks', titleKey: 'scenarios.tracking.groupClicks', items: ['link_click', 'download', 'button_click'] },
  { id: 'inputs', titleKey: 'scenarios.tracking.groupInputs', items: ['focus', 'blur', 'input'] },
  { id: 'presence', titleKey: 'scenarios.tracking.groupPresence', items: ['heartbeat', 'page_leave'] },
];
const ADV_MATCH_KEY: Record<AdvMatch, TranslationKey> = {
  selector: 'scenarios.tracking.matchSelector', url_contains: 'scenarios.tracking.matchUrlContains', url_prefix: 'scenarios.tracking.matchUrlPrefix',
};
const isAdvMatch = (m: string): m is AdvMatch => m === 'selector' || m === 'url_contains' || m === 'url_prefix';

function kindBadgeMeta(el: ScannedTrackableElement): { tone: BadgeTone; Icon: typeof Link2; key: TranslationKey } {
  if (el.category === 'download') return { tone: 'risk', Icon: Download, key: 'scenarios.tracking.kind.download' };
  if (el.category === 'button') return { tone: 'neutral', Icon: MousePointerClick, key: 'scenarios.tracking.kind.button' };
  if (el.category === 'input') return { tone: 'neutral', Icon: FormInput, key: 'scenarios.tracking.kind.input' };
  if (el.linkKind === 'internal') return { tone: 'brand', Icon: Link2, key: 'scenarios.tracking.kind.internal' };
  if (el.linkKind === 'mailto' || el.linkKind === 'tel') return { tone: 'info', Icon: Mail, key: el.linkKind === 'mailto' ? 'scenarios.tracking.kind.mailto' : 'scenarios.tracking.kind.tel' };
  return { tone: 'warning', Icon: ExternalLink, key: 'scenarios.tracking.kind.external' };
}

export function PageTrackingConfigurator({
  htmlContent, scenarioPagePaths, disabled = false, customBehaviors, selectedBehaviors,
  trackingConfig, onCustomBehaviorsChange, onToggleBehavior, onTrackingConfigChange,
}: {
  htmlContent: string; scenarioPagePaths: readonly string[]; disabled?: boolean; customBehaviors: boolean;
  selectedBehaviors: readonly TrackBehaviorKey[]; trackingConfig: PageTrackingConfig;
  onCustomBehaviorsChange: (enabled: boolean) => void; onToggleBehavior: (key: TrackBehaviorKey, checked: boolean) => void;
  onTrackingConfigChange: (next: PageTrackingConfig) => void;
}) {
  const { t } = useT();
  const [activeTab, setActiveTab] = useState<FilterTab>('all');
  const [newRule, setNewRule] = useState<{ match: AdvMatch; action: 'exclude' | 'include'; value: string; label: string }>({
    match: 'selector', action: 'exclude', value: '', label: '',
  });

  const effectiveBehaviors = useMemo<readonly TrackBehaviorKey[]>(() => (customBehaviors ? selectedBehaviors : TRACK_BEHAVIOR_OPTIONS), [customBehaviors, selectedBehaviors]);
  const normalizedPaths = useMemo(() => new Set(scenarioPagePaths.map(p => normPath(p).toLowerCase())), [scenarioPagePaths]);
  const scanned = useMemo(() => scanTrackableElements(htmlContent), [htmlContent]);
  const evaluated = useMemo(() => scanned.map(el => ({ el, evalState: evaluateScannedElement(el, trackingConfig, effectiveBehaviors) })), [scanned, trackingConfig, effectiveBehaviors]);

  const counts = useMemo(() => {
    let links = 0; let buttons = 0; let inputs = 0; let tracked = 0; let goals = 0;
    for (const { el, evalState } of evaluated) {
      if (el.category === 'link' || el.category === 'download') links++;
      else if (el.category === 'button') buttons++;
      else if (el.category === 'input') inputs++;
      if (evalState.tracked) { tracked++; if (evalState.goal) goals++; }
    }
    return { total: evaluated.length, links, buttons, inputs, tracked, goals, advanced: trackingConfig.rules.filter(r => isAdvMatch(r.match)).length };
  }, [evaluated, trackingConfig.rules]);

  const visibleItems = useMemo(() =>
    activeTab === 'links' ? evaluated.filter(x => x.el.category === 'link' || x.el.category === 'download')
      : activeTab === 'buttons' ? evaluated.filter(x => x.el.category === 'button')
        : activeTab === 'inputs' ? evaluated.filter(x => x.el.category === 'input') : evaluated,
  [evaluated, activeTab]);

  const advancedRules = useMemo(() => trackingConfig.rules.map((rule, index) => ({ rule, index })).filter(x => isAdvMatch(x.rule.match)), [trackingConfig.rules]);

  const patchEl = (el: ScannedTrackableElement, patch: { track?: boolean; label?: string; goal?: boolean }) =>
    onTrackingConfigChange(applyTrackingPatch(trackingConfig, [{ el, patch }]));
  const bulkToggle = (trackAll: boolean) =>
    onTrackingConfigChange(applyTrackingPatch(trackingConfig, visibleItems.filter(x => !x.el.inlineNoTrack).map(({ el }) => ({ el, patch: { track: trackAll } }))));

  const addAdvancedRule = () => {
    const value = newRule.value.trim();
    if (!value) return;
    const rule: PageTrackingRule = { kind: newRule.match === 'selector' ? 'selector' : 'url', match: newRule.match, value, track: newRule.action === 'include', ...(newRule.label.trim() ? { label: newRule.label.trim() } : {}) };
    onTrackingConfigChange({ ...trackingConfig, rules: [...trackingConfig.rules, rule] });
    setNewRule(prev => ({ ...prev, value: '', label: '' }));
  };

  const tabs: ReadonlyArray<{ id: FilterTab; label: string }> = [
    { id: 'all', label: t('scenarios.tracking.tabAll', { count: counts.total }) },
    { id: 'links', label: t('scenarios.tracking.tabLinks', { count: counts.links }) },
    { id: 'buttons', label: t('scenarios.tracking.tabButtons', { count: counts.buttons }) },
    { id: 'inputs', label: t('scenarios.tracking.tabInputs', { count: counts.inputs }) },
    { id: 'advanced', label: t('scenarios.tracking.tabAdvanced', { count: counts.advanced }) },
  ];

  return (
    <Card>
      <CardHeader>
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle className="flex items-center gap-2"><Crosshair className="h-4 w-4 text-brand-ink" />{t('scenarios.tracking.title')}</CardTitle>
            <Badge size="sm" tone={counts.tracked > 0 ? 'brand' : 'neutral'}>{t('scenarios.tracking.summaryBadge', { tracked: counts.tracked, total: counts.total })}</Badge>
            {counts.goals > 0 && <Badge size="sm" tone="warning"><Star className="h-3 w-3 fill-current" />{t('scenarios.tracking.goalsBadge', { count: counts.goals })}</Badge>}
          </div>
          <CardDescription>{t('scenarios.tracking.desc')}</CardDescription>
        </div>
        {!isDefaultPageTrackingConfig(trackingConfig) && (
          <Button size="xs" variant="ghost" disabled={disabled} onClick={() => onTrackingConfigChange(defaultPageTrackingConfig())}>
            <RotateCcw className="h-3.5 w-3.5" />{t('scenarios.tracking.resetRules')}
          </Button>
        )}
      </CardHeader>

      <CardContent className="space-y-5">
        <div className="rounded-xl border border-border bg-surface-muted/25 p-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="space-y-0.5">
              <Switch checked={customBehaviors} disabled={disabled} onCheckedChange={onCustomBehaviorsChange} label={t('scenarios.pageEditor.trackBehaviorsToggle')} />
              <p className="text-[11px] text-ink-muted">{t('scenarios.pageEditor.trackBehaviorsHint')}</p>
            </div>
            {!customBehaviors && <Badge size="sm" tone="neutral">{t('scenarios.tracking.inheritSiteBadge')}</Badge>}
          </div>
          {customBehaviors && (
            <div className="mt-3.5 grid gap-3 border-t border-border/70 pt-3.5 md:grid-cols-3">
              {BEHAVIOR_GROUPS.map(g => (
                <div key={g.id} className="space-y-2 rounded-lg border border-border/80 bg-surface p-3">
                  <div className="text-[11px] font-semibold uppercase tracking-wide text-ink-muted">{t(g.titleKey)}</div>
                  <div className="flex flex-col gap-2">
                    {g.items.map(key => <Checkbox key={key} checked={selectedBehaviors.includes(key)} disabled={disabled} onCheckedChange={c => onToggleBehavior(key, c)} label={t(TRACK_BEHAVIOR_LABEL_KEY[key])} />)}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-semibold text-ink">{t('scenarios.tracking.modeLabel')}</span>
              <Segmented<PageTrackingMode> size="sm" value={trackingConfig.mode} onChange={mode => { if (!disabled) onTrackingConfigChange({ ...trackingConfig, mode }); }} options={[{ value: 'all_except', label: t('scenarios.tracking.modeAllExcept') }, { value: 'only_selected', label: t('scenarios.tracking.modeOnlySelected') }]} />
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              {tabs.map(tab => (
                <button key={tab.id} type="button" aria-pressed={activeTab === tab.id} onClick={() => setActiveTab(tab.id)} className={cn('rounded-full border px-2.5 py-1 text-[11px] font-medium transition-colors', activeTab === tab.id ? 'border-brand/50 bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-secondary hover:bg-surface-hover hover:text-ink')}>
                  {tab.label}
                </button>
              ))}
            </div>
          </div>

          <p className="text-xs text-ink-muted">{t(trackingConfig.mode === 'only_selected' ? 'scenarios.tracking.modeOnlySelectedHint' : 'scenarios.tracking.modeAllExceptHint')}</p>

          {activeTab !== 'advanced' ? (
            visibleItems.length === 0 ? (
              <div className="rounded-xl border border-dashed border-border bg-surface-muted/20">
                <EmptyState icon={<SlidersHorizontal className="h-5 w-5" />} title={t('scenarios.tracking.emptyElementsTitle')} description={t('scenarios.tracking.emptyElementsDesc')} className="py-7" />
              </div>
            ) : (
              <div className="overflow-hidden rounded-xl border border-border bg-surface">
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-muted/35 px-3.5 py-2">
                  <span className="text-[11px] font-medium text-ink-secondary">{t('scenarios.tracking.scannedCountHint', { count: visibleItems.length })}</span>
                  <div className="flex items-center gap-1.5">
                    <Button size="xs" variant="ghost" disabled={disabled} onClick={() => bulkToggle(true)}>{t('scenarios.tracking.trackAllVisible')}</Button>
                    <Button size="xs" variant="ghost" disabled={disabled} onClick={() => bulkToggle(false)}>{t('scenarios.tracking.ignoreAllVisible')}</Button>
                  </div>
                </div>
                <div className="max-h-[340px] divide-y divide-border overflow-y-auto overscroll-contain">
                  {visibleItems.map(({ el, evalState }) => {
                    const { tone, Icon, key } = kindBadgeMeta(el);
                    const isDeadInternal = el.linkKind === 'internal' && el.internalPath !== undefined && normalizedPaths.size > 0 && !normalizedPaths.has(el.internalPath.toLowerCase());
                    return (
                      <div key={el.key} className={cn('flex flex-col gap-2.5 px-3.5 py-2.5 transition-colors sm:flex-row sm:items-center sm:justify-between', evalState.tracked ? 'bg-surface' : 'bg-surface-muted/20')}>
                        <div className="flex min-w-0 flex-1 items-start gap-2.5">
                          <div className="pt-0.5"><Checkbox checked={evalState.tracked} disabled={disabled || el.inlineNoTrack || evalState.categoryDisabled} onCheckedChange={checked => patchEl(el, { track: checked })} aria-label={el.displayText} /></div>
                          <div className="min-w-0 flex-1 space-y-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Badge size="sm" tone={tone}><Icon className="h-3 w-3" />{t(key)}</Badge>
                              <span className={cn('truncate text-xs font-medium', evalState.tracked ? 'text-ink' : 'text-ink-muted line-through decoration-ink-muted/60')}>{el.displayText}</span>
                              {el.count > 1 && <span className="rounded bg-surface-muted px-1.5 py-0.5 font-mono text-[10px] leading-none text-ink-muted tnum">×{el.count}</span>}
                              {el.inlineNoTrack && <Badge size="sm" tone="neutral">data-no-track</Badge>}
                              {evalState.categoryDisabled && <Badge size="sm" tone="neutral">{t('scenarios.tracking.reasonCategoryOff')}</Badge>}
                              {evalState.matchedBroadRule && <Badge size="sm" tone="info">{t('scenarios.tracking.reasonBroadRule', { rule: evalState.matchedBroadRule.value })}</Badge>}
                              {isDeadInternal && <Badge size="sm" tone="warning"><AlertTriangle className="h-3 w-3" />{t('scenarios.tracking.deadInternalLink')}</Badge>}
                            </div>
                            <div className="truncate font-mono text-[11px] text-ink-muted">{el.category === 'input' ? `name="${el.value}" · ${el.fieldType ?? 'text'}` : el.href || `${el.match}="${el.value}"`}</div>
                          </div>
                        </div>
                        {el.category !== 'input' && (
                          <div className="flex shrink-0 items-center gap-1.5 pl-6 sm:pl-0">
                            <Input value={evalState.explicitRule?.label ?? (el.inlineLabel || '')} disabled={disabled || el.inlineNoTrack} onChange={e => patchEl(el, { track: evalState.tracked, label: e.target.value })} placeholder={t('scenarios.tracking.customLabelPlaceholder')} className="h-7 w-40 text-xs" />
                            <Tooltip content={t('scenarios.tracking.goalTooltip')} side="top">
                              <button type="button" aria-pressed={evalState.goal} disabled={disabled || el.inlineNoTrack || !evalState.tracked} onClick={() => patchEl(el, { track: true, goal: !evalState.goal })} aria-label={t('scenarios.tracking.goalTooltip')} className={cn('hit-target inline-flex h-7 w-7 items-center justify-center rounded-lg border transition-colors disabled:cursor-not-allowed disabled:opacity-40', evalState.goal ? 'border-warning-border bg-warning-soft text-warning-ink' : 'border-border bg-surface text-ink-muted hover:border-border-strong hover:text-ink')}>
                                <Star className={cn('h-3.5 w-3.5', evalState.goal && 'fill-current')} />
                              </button>
                            </Tooltip>
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            )
          ) : (
            <div className="space-y-3 rounded-xl border border-border bg-surface p-3.5">
              <div className="grid gap-2 sm:grid-cols-12">
                <div className="sm:col-span-3"><Select size="sm" value={newRule.match} disabled={disabled} onValueChange={v => setNewRule(r => ({ ...r, match: v as AdvMatch }))} options={(Object.keys(ADV_MATCH_KEY) as AdvMatch[]).map(v => ({ value: v, label: t(ADV_MATCH_KEY[v]) }))} /></div>
                <div className="sm:col-span-2"><Select size="sm" value={newRule.action} disabled={disabled} onValueChange={v => setNewRule(r => ({ ...r, action: v as 'exclude' | 'include' }))} options={[{ value: 'exclude', label: t('scenarios.tracking.actionExclude') }, { value: 'include', label: t('scenarios.tracking.actionInclude') }]} /></div>
                <div className="sm:col-span-4"><Input value={newRule.value} disabled={disabled} onChange={e => setNewRule(r => ({ ...r, value: e.target.value }))} onKeyDown={e => { if (e.key === 'Enter' && newRule.value.trim() && !disabled) { e.preventDefault(); addAdvancedRule(); } }} placeholder={t(newRule.match === 'selector' ? 'scenarios.tracking.selectorPlaceholder' : 'scenarios.tracking.urlPatternPlaceholder')} className="h-8 font-mono text-xs" /></div>
                <div className="sm:col-span-2"><Input value={newRule.label} disabled={disabled} onChange={e => setNewRule(r => ({ ...r, label: e.target.value }))} onKeyDown={e => { if (e.key === 'Enter' && newRule.value.trim() && !disabled) { e.preventDefault(); addAdvancedRule(); } }} placeholder={t('scenarios.tracking.customLabelPlaceholder')} className="h-8 text-xs" /></div>
                <div className="sm:col-span-1"><Button size="sm" variant="secondary" className="h-8 w-full" aria-label={t('common.add')} title={t('common.add')} disabled={disabled || !newRule.value.trim()} onClick={addAdvancedRule}><Plus className="h-3.5 w-3.5" /></Button></div>
              </div>
              {advancedRules.length === 0 ? (
                <p className="py-3 text-center text-xs text-ink-muted">{t('scenarios.tracking.noAdvancedRules')}</p>
              ) : (
                <div className="divide-y divide-border rounded-lg border border-border">
                  {advancedRules.map(({ rule, index }) => (
                    <div key={`${rule.match}-${rule.value}-${index}`} className="flex items-center justify-between gap-2 px-3 py-2 text-xs">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <Badge size="sm" tone={rule.track ? 'success' : 'neutral'}>{t(rule.track ? 'scenarios.tracking.actionInclude' : 'scenarios.tracking.actionExclude')}</Badge>
                        <Badge size="sm" tone="info">{t(ADV_MATCH_KEY[rule.match as AdvMatch])}</Badge>
                        <code className="truncate rounded bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] text-ink">{rule.value}</code>
                        {rule.label && <span className="text-[11px] text-ink-muted">→ {rule.label}</span>}
                      </div>
                      <Button size="iconSm" variant="ghost" disabled={disabled} onClick={() => onTrackingConfigChange({ ...trackingConfig, rules: trackingConfig.rules.filter((_, i) => i !== index) })} title={t('common.delete')} aria-label={t('common.delete')}><Trash2 className="h-3.5 w-3.5 text-danger" /></Button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border/80 bg-surface-muted/20 px-3.5 py-2.5">
            <div className="space-y-0.5">
              <Switch checked={trackingConfig.preserve_token_on_excluded} disabled={disabled} onCheckedChange={checked => onTrackingConfigChange({ ...trackingConfig, preserve_token_on_excluded: checked })} label={t('scenarios.tracking.preserveTokenSwitch')} />
              <p className="text-[11px] text-ink-muted">{t('scenarios.tracking.preserveTokenHint')}</p>
            </div>
            <span className="inline-flex items-center gap-1 text-[11px] text-success-ink"><CheckCircle2 className="h-3.5 w-3.5" />{t('scenarios.tracking.externalSafeBadge')}</span>
          </div>
        </div>
      </CardContent>
    </Card>
  );
}
