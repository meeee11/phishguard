import { lazy, Suspense, useEffect, useId, useRef } from 'react';
import { useSearchParams } from 'react-router-dom';
import { Activity, ArrowUpCircle, Bell, ChevronDown, ChevronRight, Globe, KeyRound, ListFilter, Server, Shield, Sparkles, Wrench } from 'lucide-react';
import { PageContainer, PageHeader, Skeleton } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';

const OpsSection = lazy(() => import('./OpsHealthSection').then(m => ({ default: m.OpsSection })));
const HealthSection = lazy(() => import('./OpsHealthSection').then(m => ({ default: m.HealthSection })));
const ToolchainSection = lazy(() => import('./IntegrationsSection').then(m => ({ default: m.ToolchainSection })));
const SystemUpdateSection = lazy(() => import('./SystemUpdateSection').then(m => ({ default: m.SystemUpdateSection })));
const SecuritySection = lazy(() => import('./SecuritySection').then(m => ({ default: m.SecuritySection })));
const FilteringSection = lazy(() => import('./FilteringSection').then(m => ({ default: m.FilteringSection })));
const NetworkGeoipSection = lazy(() => import('./NetworkGeoipSection').then(m => ({ default: m.NetworkGeoipSection })));
const NotificationsFeishuSection = lazy(() => import('./IntegrationsSection').then(m => ({ default: m.NotificationsFeishuSection })));
const LlmSection = lazy(() => import('./LlmSection').then(m => ({ default: m.LlmSection })));
const McpSection = lazy(() => import('./McpSection').then(m => ({ default: m.McpSection })));

type SectionId = 'ops' | 'health' | 'toolchain' | 'update' | 'security' | 'filtering' | 'network' | 'notifications' | 'llm' | 'mcp';
type SectionTuple = readonly [SectionId, TranslationKey, TranslationKey, typeof Server];

const SECTION_GROUPS: ReadonlyArray<{ id: string; labelKey: TranslationKey; items: ReadonlyArray<SectionTuple> }> = [
  { id: 'system', labelKey: 'settings.group.system', items: [
    ['ops', 'settings.tab.ops', 'settings.sectionDesc.ops', Server],
    ['health', 'settings.tab.health', 'settings.sectionDesc.health', Activity],
    ['toolchain', 'settings.tab.toolchain', 'settings.sectionDesc.toolchain', Wrench],
    ['update', 'settings.tab.update', 'settings.sectionDesc.update', ArrowUpCircle],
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
  const titleId = useId();
  const sectionTitle = useRef<HTMLHeadingElement>(null);
  const activeButton = useRef<HTMLButtonElement>(null);
  const previousSection = useRef(active);

  useEffect(() => {
    activeButton.current?.scrollIntoView({ block: 'nearest' });
    if (previousSection.current !== active) {
      sectionTitle.current?.scrollIntoView({ block: 'nearest' });
      previousSection.current = active;
    }
  }, [active]);

  const setActive = (id: SectionId) => {
    if (active === id) return;
    const sp = new URLSearchParams(searchParams);
    sp.set('tab', id);
    setSearchParams(sp, { replace: true });
  };

  return (
    <PageContainer>
      <div className="grid items-start gap-4 @5xl/page:grid-cols-[13rem_minmax(0,1fr)] @5xl/page:gap-6 @6xl/page:gap-8">
        <nav aria-label={t('settings.title')} className="flex min-w-0 flex-wrap items-center justify-between gap-3 @5xl/page:sticky @5xl/page:top-6 @5xl/page:block">
          <PageHeader title={t('settings.title')} className="mb-0 @5xl/page:mb-5" />
          <div className="relative min-w-0 grow basis-full @md/page:max-w-72 @md/page:basis-72 @5xl/page:hidden">
            <ActiveIcon aria-hidden className="pointer-events-none absolute top-1/2 left-3 hidden size-4 -translate-y-1/2 text-brand-ink @xs/page:block" />
            <select
              aria-label={t('settings.selectSection')}
              className="h-11 w-full cursor-pointer appearance-none rounded-lg border border-border-strong bg-surface pr-9 pl-3 text-sm font-medium text-ink shadow-xs focus-visible:outline-brand @xs/page:pl-10"
              value={active} onChange={event => setActive(resolveSection(event.currentTarget.value)[0])}
            >
              {SECTION_GROUPS.map(group => (
                <optgroup key={group.id} label={t(group.labelKey)}>
                  {group.items.map(([id, labelKey]) => <option key={id} value={id}>{t(labelKey)}</option>)}
                </optgroup>
              ))}
            </select>
            <ChevronDown aria-hidden className="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2 text-ink-muted" />
          </div>
          <div className="hidden max-h-[calc(100dvh-var(--topbar-height)-6.5rem)] divide-y divide-border overflow-y-auto rounded-xl border border-border bg-surface shadow-card @5xl/page:block">
            {SECTION_GROUPS.map(group => (
              <div key={group.id} role="group" aria-label={t(group.labelKey)} className="space-y-1 px-2.5 py-3">
                <div className="px-2.5 pb-1 text-xs font-medium text-ink-muted">{t(group.labelKey)}</div>
                {group.items.map(([id, labelKey, , Icon]) => (
                  <button
                    key={id} type="button" ref={active === id ? activeButton : undefined}
                    aria-current={active === id ? 'page' : undefined} onClick={() => setActive(id)}
                    className={cn(
                      'flex min-h-10 w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-[0.8125rem] leading-5 transition-colors focus-visible:outline-brand',
                      active === id ? 'bg-brand-soft font-semibold text-brand-ink' : 'font-medium text-ink-secondary hover:bg-surface-muted hover:text-ink',
                    )}
                  >
                    <Icon className="size-4 shrink-0" aria-hidden />
                    {t(labelKey)}
                    {active === id && <ChevronRight className="ml-auto size-3.5 shrink-0" aria-hidden />}
                  </button>
                ))}
              </div>
            ))}
          </div>
        </nav>

        <section className="min-w-0" aria-labelledby={titleId}>
          <header className="mb-4 flex items-baseline gap-3 @5xl/page:mb-5">
            <h2 id={titleId} ref={sectionTitle} className="sr-only shrink-0 scroll-mt-6 text-xl leading-8 font-semibold tracking-tight @5xl/page:not-sr-only">{t(activeLabelKey)}</h2>
            <p className="text-[0.8125rem] leading-relaxed text-ink-secondary">{t(activeDescKey)}</p>
          </header>
          <Suspense fallback={<div className="space-y-4"><Skeleton className="h-28 w-full rounded-xl" /><Skeleton className="h-52 w-full rounded-xl" /></div>}>
            {active === 'ops' && <OpsSection />}
            {active === 'health' && <HealthSection />}
            {active === 'toolchain' && <ToolchainSection />}
            {active === 'update' && <SystemUpdateSection />}
            {active === 'security' && <SecuritySection />}
            {active === 'filtering' && <FilteringSection />}
            {active === 'network' && <NetworkGeoipSection />}
            {active === 'notifications' && <NotificationsFeishuSection />}
            {active === 'llm' && <LlmSection />}
            {active === 'mcp' && <McpSection />}
          </Suspense>
        </section>
      </div>
    </PageContainer>
  );
}
