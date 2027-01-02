import type { ComponentType } from 'react';
import { loadI18nChunks, type I18nChunk } from '@/i18n';

type ModuleLoader<T extends ComponentType<never> = ComponentType<never>> = () => Promise<{ default: T }>;

function withI18n<T extends ComponentType<never>>(loader: ModuleLoader<T>, ...chunks: I18nChunk[]): ModuleLoader<T> {
  return () => Promise.all([loader(), loadI18nChunks(...chunks)]).then(([mod]) => mod);
}

export const loadAppShell = () => import('./AppShell').then(m => ({ default: m.AppShell }));
export const loadNotFoundPage = () => import('./NotFoundPage').then(m => ({ default: m.NotFoundPage }));
export const loadLoginPage = () => import('@/modules/auth/LoginPage').then(m => ({ default: m.LoginPage }));
export const loadDashboardPage = () => import('@/modules/dashboard/DashboardPage').then(m => ({ default: m.DashboardPage }));
export const loadCampaignsPage = withI18n(
  () => import('@/modules/campaigns/CampaignsPage').then(m => ({ default: m.CampaignsPage })),
  'campaign', 'audience', 'content', 'smtp',
);
export const loadCampaignDetailPage = withI18n(
  () => import('@/modules/campaigns/CampaignDetailPage').then(m => ({ default: m.CampaignDetailPage })),
  'campaign', 'audience', 'content', 'smtp',
);
export const loadAudiencePage = withI18n(
  () => import('@/modules/audience/AudiencePage').then(m => ({ default: m.AudiencePage })),
  'audience', 'campaign',
);
export const loadOrgUnitDetailPage = withI18n(
  () => import('@/modules/audience/OrgUnitDetailPage').then(m => ({ default: m.OrgUnitDetailPage })),
  'audience', 'campaign',
);
export const loadRosterDetailPage = withI18n(
  () => import('@/modules/audience/RosterDetailPage').then(m => ({ default: m.RosterDetailPage })),
  'audience', 'campaign',
);
export const loadTemplatesPage = withI18n(
  () => import('@/modules/templates/TemplatesPage').then(m => ({ default: m.TemplatesPage })),
  'content', 'scenarios',
);
export const loadKitsPage = withI18n(
  () => import('@/modules/kits/KitsPage').then(m => ({ default: m.KitsPage })),
  'content',
);
export const loadAttachmentsPage = withI18n(
  () => import('@/modules/attachments/AttachmentsPage').then(m => ({ default: m.AttachmentsPage })),
  'content',
);
export const loadScenarioListPage = withI18n(
  () => import('@/modules/scenarios/ScenarioListPage').then(m => ({ default: m.ScenarioListPage })),
  'scenarios', 'content',
);
export const loadScenarioEditorPage = withI18n(
  () => import('@/modules/scenarios/ScenarioEditorPage').then(m => ({ default: m.ScenarioEditorPage })),
  'scenarios', 'content',
);
export const loadScenarioPageEditorPage = withI18n(
  () => import('@/modules/scenarios/ScenarioPageEditorPage').then(m => ({ default: m.ScenarioPageEditorPage })),
  'scenarios', 'content',
);
export const loadSitesPage = withI18n(
  () => import('@/modules/sites/SitesPage').then(m => ({ default: m.SitesPage })),
  'sites',
);
export const loadSiteDetailPage = withI18n(
  () => import('@/modules/sites/SiteDetailPage').then(m => ({ default: m.SiteDetailPage })),
  'sites',
);
export const loadSmtpPage = withI18n(
  () => import('@/modules/smtp/SmtpPage').then(m => ({ default: m.SmtpPage })),
  'smtp',
);
export const loadBeaconPage = withI18n(
  () => import('@/modules/beacon/BeaconPage').then(m => ({ default: m.BeaconPage })),
  'redteam',
);
export const loadBuilderPage = withI18n(
  () => import('@/modules/builder/BuilderPage').then(m => ({ default: m.BuilderPage })),
  'redteam',
);
export const loadAuditPage = () => import('@/modules/audit/AuditPage').then(m => ({ default: m.AuditPage }));
export const loadNotificationsPage = () => import('@/modules/notifications/NotificationsPage').then(m => ({ default: m.NotificationsPage }));
export const loadSettingsPage = withI18n(
  () => import('@/modules/settings/SettingsPage').then(m => ({ default: m.SettingsPage })),
  'settings', 'smtp', 'redteam',
);
export const loadWarRoomPage = withI18n(
  () => import('@/modules/warroom/WarRoomPage').then(m => ({ default: m.WarRoomPage })),
  'campaign',
);

const ROUTE_PREFETCH_MAP: Record<string, ModuleLoader> = {
  '/login': loadLoginPage as ModuleLoader, '/dashboard': loadDashboardPage as ModuleLoader,
  '/war-room': loadWarRoomPage as ModuleLoader, '/campaigns': loadCampaignsPage as ModuleLoader,
  '/targets': loadAudiencePage as ModuleLoader,
  '/kits': loadKitsPage as ModuleLoader, '/templates': loadTemplatesPage as ModuleLoader,
  '/scenarios': loadScenarioListPage as ModuleLoader, '/attachments': loadAttachmentsPage as ModuleLoader,
  '/sites': loadSitesPage as ModuleLoader, '/smtp': loadSmtpPage as ModuleLoader,
  '/beacon': loadBeaconPage as ModuleLoader, '/builder': loadBuilderPage as ModuleLoader,
  '/audit': loadAuditPage as ModuleLoader, '/notifications': loadNotificationsPage as ModuleLoader,
  '/settings': loadSettingsPage as ModuleLoader,
};

const DETAIL_ROUTE_PATTERNS: ReadonlyArray<readonly [string, RegExp, ModuleLoader]> = [
  ['war-room', /^\/campaigns\/[^/]+\/war-room$/, loadWarRoomPage as ModuleLoader],
  ['campaign-detail', /^\/campaigns\/[^/]+$/, loadCampaignDetailPage as ModuleLoader],
  ['org-detail', /^\/org\/[^/]+$/, loadOrgUnitDetailPage as ModuleLoader],
  ['roster-detail', /^\/rosters\/[^/]+$/, loadRosterDetailPage as ModuleLoader],
  ['scenario-page-editor', /^\/scenarios\/[^/]+\/pages\/[^/]+$/, loadScenarioPageEditorPage as ModuleLoader],
  ['scenario-editor', /^\/scenarios\/[^/]+$/, loadScenarioEditorPage as ModuleLoader],
  ['site-detail', /^\/sites\/[^/]+$/, loadSiteDetailPage as ModuleLoader],
];

const prefetchedKeys = new Set<string>();
let shellPrefetched = false;

function ensureShellPrefetched(): void {
  if (shellPrefetched) return;
  shellPrefetched = true;
  void loadAppShell().catch(() => { shellPrefetched = false; });
}

export function prefetchRoute(path: string): void {
  const base = (path.split('?')[0] ?? path).replace(/\/+$/, '') || '/';
  let key: string | undefined;
  let loader: ModuleLoader | undefined = ROUTE_PREFETCH_MAP[base];
  if (loader) {
    key = base;
  } else {
    const match = DETAIL_ROUTE_PATTERNS.find(([, re]) => re.test(base));
    if (match) { key = match[0]; loader = match[2]; }
  }
  if (!key || !loader || prefetchedKeys.has(key)) return;
  prefetchedKeys.add(key);
  const k = key;
  void loader().catch(() => { prefetchedKeys.delete(k); });
}

export function prefetchAppShell(): void {
  ensureShellPrefetched();
  prefetchRoute('/dashboard');
}

export function prefetchInitialRoute(pathname: string, adminPath = ''): void {
  const rel = adminPath && pathname.startsWith(adminPath) ? pathname.slice(adminPath.length) || '/' : pathname;
  const normalized = rel.replace(/\/+$/, '') || '/';
  const target = normalized === '/' ? '/dashboard' : normalized;
  if (target !== '/login' && target !== '/war-room' && !/^\/campaigns\/[^/]+\/war-room$/.test(target)) {
    ensureShellPrefetched();
  }
  prefetchRoute(target);
}
