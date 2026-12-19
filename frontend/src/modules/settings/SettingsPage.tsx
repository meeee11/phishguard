import { lazy, Suspense, useEffect, useRef } from 'react';
import { useSearchParams } from 'react-router-dom';
import { Activity, Bell, Globe, KeyRound, ListFilter, Server, Shield, Sparkles, Wrench } from 'lucide-react';
import { PageContainer, PageHeader, Skeleton } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';

const OpsSection = lazy(() => import('./OpsHealthSection').then(m => ({ default: m.OpsSection })));
const HealthSection = lazy(() => import('./OpsHealthSection').then(m => ({ default: m.HealthSection })));
const ToolchainSection = lazy(() => import('./IntegrationsSection').then(m => ({ default: m.ToolchainSection })));
const SecuritySection = lazy(() => import('./SecuritySection').then(m => ({ default: m.SecuritySection })));
const FilteringSection = lazy(() => import('./FilteringSection').then(m => ({ default: m.FilteringSection })));
const NetworkGeoipSection = lazy(() => import('./NetworkGeoipSection').then(m => ({ default: m.NetworkGeoipSection })));
const NotificationsFeishuSection = lazy(() => import('./IntegrationsSection').then(m => ({ default: m.NotificationsFeishuSection })));
const LlmSection = lazy(() => import('./LlmSection').then(m => ({ default: m.LlmSection })));
const McpSection = lazy(() => import('./McpSection').then(m => ({ default: m.McpSection })));

type SectionId = 'ops' | 'health' | 'toolchain' | 'security' | 'filtering' | 'network' | 'notifications' | 'llm' | 'mcp';
type SectionTuple = readonly [SectionId, TranslationKey, TranslationKey, typeof Server];

const SECTION_GROUPS: ReadonlyArray<{ id: string; labelKey: TranslationKey; items: ReadonlyArray<SectionTuple> }> = [
  { id: 'system', labelKey: 'settings.group.system', items: [
    ['ops', 'settings.tab.ops', 'settings.sectionDesc.ops', Server],
    ['health', 'settings.tab.health', 'settings.sectionDesc.health', Activity],
    ['toolchain', 'settings.tab.toolchain', 'settings.sectionDesc.toolchain', Wrench],
  ] },
  { id: 'security', labelKey: 'settings.group.security', items: [
    ['security', 'settings.tab.guard', 'settings.sectionDesc.security', Shield],
    ['filtering', 'settings.tab.filtering', 'settings.sectionDesc.filtering', ListFilter],
    ['network', 'settings.tab.network', 'settings.sectionDesc.network', Globe],
  ] },
  { id: 'integrations', labelKey: 'settings.group.integrations', items: [
    ['notifications', 'settings.tab.notifications', 'settings.sectionDesc.notifications', Bell],
    ['llm', 'settings.tab.llm', 'settings.sectionDesc.llm', Sparkles],
    ['mcp', 'settings.tab.mcp', 'settings.sectionDesc.mcp', KeyRound],
  ] },
];

const ALL_SECTIONS = SECTION_GROUPS.flatMap(g => g.items);
const LEGACY_TAB_ALIASES: Record<string, SectionId> = { acme: 'toolchain', mingw: 'toolchain' };

function resolveSection(rawTab: string | null): SectionTuple {
  const normalized = rawTab ? (LEGACY_TAB_ALIASES[rawTab] ?? rawTab) : 'ops';
  return ALL_SECTIONS.find(([id]) => id === normalized) ?? ALL_SECTIONS[0]!;
}

export function SettingsPage() {
  const { t } = useT();
  const [searchParams, setSearchParams] = useSearchParams();
  const [active, activeLabelKey, activeDescKey, ActiveIcon] = resolveSection(searchParams.get('tab'));
  const activeGroup = SECTION_GROUPS.find(g => g.items.some(([id]) => id === active)) ?? SECTION_GROUPS[0]!;
  const activeBtnRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    const el = activeBtnRef.current;
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ inline: 'nearest', block: 'nearest' });
    }
  }, [active]);

  const setActive = (id: SectionId) => {
    const sp = new URLSearchParams(searchParams);
    sp.set('tab', id);
    setSearchParams(sp, { replace: true });
  };

  return (
    <PageContainer variant="standard">
      <PageHeader title={t('settings.title')} description={t('settings.subtitle')} />
      <nav aria-label={t('settings.title')} className="mb-6 overflow-x-auto overscroll-x-contain rounded-xl border border-border bg-surface p-2 shadow-card [scrollbar-width:none] [&::-webkit-scrollbar]:hidden lg:overflow-visible lg:p-2.5">
        <div className="flex min-w-max items-center gap-2 lg:grid lg:min-w-0 lg:grid-cols-3 lg:items-start lg:gap-0 lg:divide-x lg:divide-border">
          {SECTION_GROUPS.map((group, groupIdx) => (
            <div
              key={group.id}
              className={cn(
                'flex shrink-0 items-center gap-1 lg:block lg:px-3',
                groupIdx === 0 && 'lg:pl-1.5',
                groupIdx === SECTION_GROUPS.length - 1 && 'lg:pr-1.5',
                groupIdx > 0 && 'border-l border-border pl-2 lg:border-l-0 lg:pl-3',
              )}
            >
              <div className="hidden px-2 pb-1.5 text-[11px] font-semibold tracking-wide text-ink-muted lg:block">{t(group.labelKey)}</div>
              <div className="flex items-center gap-1 lg:flex-wrap">
                {group.items.map(([id, labelKey, , Icon]) => {
                  const isSelected = active === id;
                  return (
                    <button
                      key={id} ref={isSelected ? activeBtnRef : undefined} type="button" aria-current={isSelected ? 'page' : undefined} onClick={() => setActive(id)}
                      className={cn(
                        'inline-flex shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium whitespace-nowrap transition-[color,background-color,box-shadow] duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/50',
                        isSelected ? 'bg-brand-soft text-brand-ink shadow-xs ring-1 ring-brand-border/85' : 'text-ink-secondary hover:bg-surface-hover hover:text-ink',
                      )}
                    >
                      <Icon className={cn('h-3.5 w-3.5 shrink-0', isSelected ? 'text-brand' : 'text-ink-muted')} aria-hidden />
                      <span>{t(labelKey)}</span>
                    </button>
                  );
                })}
              </div>
            </div>
          ))}
        </div>
      </nav>

      <div className="mb-5 flex flex-wrap items-center gap-x-2.5 gap-y-1 border-b border-border/80 pb-3.5">
        <div className="flex items-center gap-2">
          <ActiveIcon className="h-4 w-4 shrink-0 text-brand" aria-hidden />
          <span className="text-xs font-medium text-ink-muted">{t(activeGroup.labelKey)}</span>
          <span className="text-ink-muted/50" aria-hidden>/</span>
          <h2 className="text-sm font-semibold tracking-[-0.01em] text-ink">{t(activeLabelKey)}</h2>
        </div>
        <span className="hidden text-border-strong sm:inline" aria-hidden>·</span>
        <p className="text-xs text-ink-muted">{t(activeDescKey)}</p>
      </div>

      <div className="min-w-0" role="region" aria-label={t(activeLabelKey)}>
        <Suspense fallback={<div className="space-y-4"><Skeleton className="h-28 w-full rounded-xl" /><Skeleton className="h-52 w-full rounded-xl" /></div>}>
          {active === 'ops' && <OpsSection />}
          {active === 'health' && <HealthSection />}
          {active === 'toolchain' && <ToolchainSection />}
          {active === 'security' && <SecuritySection />}
          {active === 'filtering' && <FilteringSection />}
          {active === 'network' && <NetworkGeoipSection />}
          {active === 'notifications' && <NotificationsFeishuSection />}
          {active === 'llm' && <LlmSection />}
          {active === 'mcp' && <McpSection />}
        </Suspense>
      </div>
    </PageContainer>
  );
}
