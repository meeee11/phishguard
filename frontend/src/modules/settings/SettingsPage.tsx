import { lazy, Suspense, useMemo } from 'react';
import { useSearchParams } from 'react-router-dom';
import { ArrowUpCircle, Bell, Globe, Server, Shield, Sparkles } from 'lucide-react';
import { PageContainer, PageHeader, PageTabs, Segmented, Skeleton, type TabItem } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';

const OpsSection = lazy(() => import('./OpsHealthSection').then(m => ({ default: m.OpsSection })));
const HealthSection = lazy(() => import('./OpsHealthSection').then(m => ({ default: m.HealthSection })));
const ToolchainSection = lazy(() => import('./IntegrationsSection').then(m => ({ default: m.ToolchainSection })));
const SystemUpdateSection = lazy(() => import('./SystemUpdateSection').then(m => ({ default: m.SystemUpdateSection })));
const BanListsSection = lazy(() => import('./BanListsSection').then(m => ({ default: m.BanListsSection })));
const ProtectionRulesSection = lazy(() => import('./ProtectionRulesSection').then(m => ({ default: m.ProtectionRulesSection })));
const NetworkGeoipSection = lazy(() => import('./NetworkGeoipSection').then(m => ({ default: m.NetworkGeoipSection })));
const NotificationsWebhooksSection = lazy(() => import('./IntegrationsSection').then(m => ({ default: m.NotificationsWebhooksSection })));
const LlmSection = lazy(() => import('./LlmSection').then(m => ({ default: m.LlmSection })));
const McpSection = lazy(() => import('./McpSection').then(m => ({ default: m.McpSection })));

type TabId = 'ops' | 'health' | 'network' | 'toolchain' | 'update' | 'security' | 'filtering' | 'notifications' | 'llm' | 'mcp';
type NavId = 'ops' | 'network' | 'update' | 'security' | 'notifications' | 'ai';

interface SubView {
  tab: TabId;
  labelKey: TranslationKey;
  descKey: TranslationKey;
}

interface NavItem {
  id: NavId;
  labelKey: TranslationKey;
  icon: typeof Server;
  separatorBefore?: boolean;
  views: ReadonlyArray<SubView>;
}

const NAV_ITEMS: ReadonlyArray<NavItem> = [
  {
    id: 'ops',
    labelKey: 'settings.nav.ops',
    icon: Server,
    views: [
      { tab: 'ops', labelKey: 'settings.tab.ops', descKey: 'settings.sectionDesc.ops' },
      { tab: 'health', labelKey: 'settings.tab.health', descKey: 'settings.sectionDesc.health' },
    ],
  },
  {
    id: 'network',
    labelKey: 'settings.nav.network',
    icon: Globe,
    views: [
      { tab: 'network', labelKey: 'settings.tab.network', descKey: 'settings.sectionDesc.network' },
      { tab: 'toolchain', labelKey: 'settings.tab.toolchain', descKey: 'settings.sectionDesc.toolchain' },
    ],
  },
  {
    id: 'update',
    labelKey: 'settings.tab.update',
    icon: ArrowUpCircle,
    views: [{ tab: 'update', labelKey: 'settings.tab.update', descKey: 'settings.sectionDesc.update' }],
  },
  {
    id: 'security',
    labelKey: 'settings.nav.security',
    icon: Shield,
    separatorBefore: true,
    views: [
      { tab: 'security', labelKey: 'settings.tab.bans', descKey: 'settings.sectionDesc.bans' },
      { tab: 'filtering', labelKey: 'settings.tab.rules', descKey: 'settings.sectionDesc.rules' },
    ],
  },
  {
    id: 'notifications',
    labelKey: 'settings.tab.notifications',
    icon: Bell,
    views: [{ tab: 'notifications', labelKey: 'settings.tab.notifications', descKey: 'settings.sectionDesc.notifications' }],
  },
  {
    id: 'ai',
    labelKey: 'settings.nav.ai',
    icon: Sparkles,
    views: [
      { tab: 'llm', labelKey: 'settings.tab.llm', descKey: 'settings.sectionDesc.llm' },
      { tab: 'mcp', labelKey: 'settings.tab.mcp', descKey: 'settings.sectionDesc.mcp' },
    ],
  },
];

function resolveView(rawTab: string | null): { nav: NavItem; view: SubView } {
  const key = rawTab === 'ai' ? 'llm' : (rawTab ?? 'ops');
  for (const nav of NAV_ITEMS) {
    const view = nav.views.find(v => v.tab === key);
    if (view) return { nav, view };
  }
  const fallbackNav = NAV_ITEMS[0]!;
  return { nav: fallbackNav, view: fallbackNav.views[0]! };
}

export function SettingsPage() {
  const { t } = useT();
  const [searchParams, setSearchParams] = useSearchParams();
  const { nav: activeNav, view: activeView } = resolveView(searchParams.get('tab'));

  const setTab = (tab: TabId) => {
    if (activeView.tab === tab) return;
    const sp = new URLSearchParams(searchParams);
    sp.set('tab', tab);
    setSearchParams(sp, { replace: true });
  };

  const selectNav = (navId: NavId) => {
    const target = NAV_ITEMS.find(item => item.id === navId);
    if (!target || target.id === activeNav.id) return;
    setTab(target.views[0]!.tab);
  };

  const pageTabs = useMemo<TabItem[]>(
    () => NAV_ITEMS.map(item => {
      const Icon = item.icon;
      return {
        value: item.id,
        label: t(item.labelKey),
        icon: <Icon className="h-3.5 w-3.5" />,
        separatorBefore: item.separatorBefore,
      };
    }),
    [t],
  );

  const subViewOptions = activeNav.views.map(v => ({ value: v.tab, label: t(v.labelKey) }));

  return (
    <PageContainer>
      <PageHeader title={t('settings.title')} className="mb-4" />

      <PageTabs
        value={activeNav.id}
        onValueChange={v => selectNav(v as NavId)}
        items={pageTabs}
        className="mb-5"
      />

      <section className="min-w-0" aria-label={t(activeNav.labelKey)}>
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
          <p className="text-[0.8125rem] leading-relaxed text-ink-secondary">{t(activeView.descKey)}</p>
          {activeNav.views.length > 1 && (
            <Segmented<TabId>
              size="sm"
              value={activeView.tab}
              onChange={setTab}
              options={subViewOptions}
              ariaLabel={t(activeNav.labelKey)}
            />
          )}
        </div>

        <Suspense fallback={<div className="space-y-4"><Skeleton className="h-28 w-full rounded-xl" /><Skeleton className="h-52 w-full rounded-xl" /></div>}>
          {activeView.tab === 'ops' && <OpsSection />}
          {activeView.tab === 'health' && <HealthSection />}
          {activeView.tab === 'toolchain' && <ToolchainSection />}
          {activeView.tab === 'update' && <SystemUpdateSection />}
          {activeView.tab === 'security' && <BanListsSection />}
          {activeView.tab === 'filtering' && <ProtectionRulesSection />}
          {activeView.tab === 'network' && <NetworkGeoipSection />}
          {activeView.tab === 'notifications' && <NotificationsWebhooksSection />}
          {activeView.tab === 'llm' && <LlmSection />}
          {activeView.tab === 'mcp' && <McpSection />}
        </Suspense>
      </section>
    </PageContainer>
  );
}
