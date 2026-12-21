import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from 'react';
import { createBrowserRouter, createRoutesFromElements, Navigate, Route, RouterProvider, useLocation } from 'react-router-dom';
import { QueryClient, QueryClientProvider, useQueryClient } from '@tanstack/react-query';
import { ApiError } from '@/api/client';
import { ConfirmProvider, Skeleton, Spinner } from '@/design-system';
import { I18nProvider, useT } from '@/i18n';
import { getAdminPath, setAdminPath } from '@/lib/adminPath';
import { AppearanceProvider, useAppearance } from '@/lib/appearance';
import { AuthProvider, useAuth } from '@/modules/auth/AuthContext';
import { AppErrorBoundary, RouteErrorFallback } from './ErrorBoundary';
import { ProtectedRoute } from './ProtectedRoute';
import * as L from './routeLoaders';

const AppShell = lazy(L.loadAppShell);
const NotFoundPage = lazy(L.loadNotFoundPage);
const LoginPage = lazy(L.loadLoginPage);
const WarRoomPage = lazy(L.loadWarRoomPage);
const DashboardPage = lazy(L.loadDashboardPage);
const CampaignsPage = lazy(L.loadCampaignsPage);
const CampaignDetailPage = lazy(L.loadCampaignDetailPage);
const AudiencePage = lazy(L.loadAudiencePage);
const OrgUnitDetailPage = lazy(L.loadOrgUnitDetailPage);
const RosterDetailPage = lazy(L.loadRosterDetailPage);
const KitsPage = lazy(L.loadKitsPage);
const TemplatesPage = lazy(L.loadTemplatesPage);
const AttachmentsPage = lazy(L.loadAttachmentsPage);
const ScenarioListPage = lazy(L.loadScenarioListPage);
const ScenarioEditorPage = lazy(L.loadScenarioEditorPage);
const ScenarioPageEditorPage = lazy(L.loadScenarioPageEditorPage);
const SitesPage = lazy(L.loadSitesPage);
const SiteDetailPage = lazy(L.loadSiteDetailPage);
const SmtpPage = lazy(L.loadSmtpPage);
const BeaconPage = lazy(L.loadBeaconPage);
const ExeToolsPage = lazy(L.loadExeToolsPage);
const AuditPage = lazy(L.loadAuditPage);
const NotificationsPage = lazy(L.loadNotificationsPage);
const SettingsPage = lazy(L.loadSettingsPage);

setAdminPath(typeof window !== 'undefined' ? window.__FISHTOOL_ADMIN_PATH__ || '' : '');

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 60_000, gcTime: 5 * 60_000, refetchOnWindowFocus: false,
      retry: (failureCount, error) => !(error instanceof ApiError && error.status < 500) && failureCount < 1,
    },
  },
});

function DropEventsRedirect() {
  const sp = new URLSearchParams(useLocation().search);
  sp.set('tab', 'drops');
  return <Navigate to={`/audit?${sp.toString()}`} replace />;
}

function DelayedRouteFallback() {
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setVisible(true), 120);
    return () => window.clearTimeout(timer);
  }, []);
  if (!visible) return null;
  return (
    <div className="@container/page mx-auto w-full max-w-[var(--content-max)] px-4 py-5 sm:px-8 sm:py-6">
      <div className="mb-6 flex items-center justify-between gap-4">
        <div className="space-y-2"><Skeleton className="h-7 w-44" /><Skeleton className="h-4 w-72 max-w-full" /></div>
        <Skeleton className="h-9 w-28 rounded-lg" />
      </div>
      <div className="mb-5 grid gap-3 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
        {Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-24 w-full rounded-xl" />)}
      </div>
      <Skeleton className="h-72 w-full rounded-xl" />
    </div>
  );
}

const lazyRoute = (el: ReactNode) => <Suspense fallback={<DelayedRouteFallback />}>{el}</Suspense>;
const shellRoute = (el: ReactNode) => (
  <Suspense fallback={<div className="flex min-h-screen items-center justify-center bg-canvas"><Spinner size={28} /></div>}>{el}</Suspense>
);

const SHELL_ROUTES: ReadonlyArray<readonly [string, ReactNode]> = [
  ['/dashboard', <DashboardPage />],
  ['/campaigns', <CampaignsPage />],
  ['/campaigns/:id', <CampaignDetailPage />],
  ['/targets', <AudiencePage defaultTab="people" />],
  ['/kits', <KitsPage />],
  ['/org', <AudiencePage defaultTab="org" />],
  ['/org/:id', <OrgUnitDetailPage />],
  ['/rosters/:id', <RosterDetailPage />],
  ['/templates', <TemplatesPage />],
  ['/attachments', <AttachmentsPage />],
  ['/scenarios', <ScenarioListPage />],
  ['/scenarios/:id', <ScenarioEditorPage />],
  ['/scenarios/:id/pages/:pid', <ScenarioPageEditorPage />],
  ['/sites', <SitesPage />],
  ['/sites/:id', <SiteDetailPage />],
  ['/smtp', <SmtpPage />],
  ['/beacon', <BeaconPage />],
  ['/exetools', <ExeToolsPage />],
  ['/audit', <AuditPage />],
  ['/notifications', <NotificationsPage />],
  ['/settings', <SettingsPage />],
  ['*', <NotFoundPage />],
];

const router = createBrowserRouter(
  createRoutesFromElements(
    <Route errorElement={<RouteErrorFallback />}>
      <Route path="/" element={<Navigate to="/dashboard" replace />} />
      <Route path="/login" element={lazyRoute(<LoginPage />)} />
      <Route element={<ProtectedRoute />}>
        <Route path="/war-room" element={shellRoute(<WarRoomPage />)} />
        <Route path="/campaigns/:id/war-room" element={shellRoute(<WarRoomPage />)} />
        <Route element={shellRoute(<AppShell />)}>
          <Route errorElement={<RouteErrorFallback />}>
            {SHELL_ROUTES.map(([path, el]) => <Route key={path} path={path} element={lazyRoute(el)} />)}
            <Route path="/people" element={<Navigate to="/targets?tab=people" replace />} />
            <Route path="/rosters" element={<Navigate to="/targets?tab=rosters" replace />} />
            <Route path="/drop-events" element={<DropEventsRedirect />} />
            <Route path="/llm" element={<Navigate to="/settings?tab=llm" replace />} />
          </Route>
        </Route>
      </Route>
    </Route>,
  ),
  { basename: getAdminPath() || '/' },
);

const LazyToaster = lazy(() => import('sonner').then(m => ({ default: m.Toaster })));

function ThemedToaster() {
  const { theme } = useAppearance();
  const { user } = useAuth();
  if (!user) return null;
  return <Suspense fallback={null}><LazyToaster theme={theme} position="bottom-right" richColors closeButton /></Suspense>;
}

function LocaleQuerySync() {
  const { locale } = useT();
  const qc = useQueryClient();
  const prevLocaleRef = useRef(locale);
  useEffect(() => {
    if (prevLocaleRef.current === locale) return;
    prevLocaleRef.current = locale;
    void qc.invalidateQueries();
  }, [locale, qc]);
  return null;
}

export function App() {
  return (
    <AppearanceProvider>
      <I18nProvider>
        <AppErrorBoundary>
          <QueryClientProvider client={queryClient}>
            <LocaleQuerySync />
            <ConfirmProvider>
              <AuthProvider>
                <RouterProvider router={router} />
                <ThemedToaster />
              </AuthProvider>
            </ConfirmProvider>
          </QueryClientProvider>
        </AppErrorBoundary>
      </I18nProvider>
    </AppearanceProvider>
  );
}
