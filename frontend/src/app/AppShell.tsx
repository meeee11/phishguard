import { lazy, memo, Suspense, useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { NavigationType, NavLink, Outlet, useLocation, useNavigate, useNavigationType } from 'react-router-dom';
import { useIsFetching } from '@tanstack/react-query';
import {
  ChevronDown, ChevronRight, ChevronsUpDown, Globe, KeyRound, Keyboard, LayoutDashboard, LogOut, Mail, Menu,
  Package, PanelLeftClose, PanelLeftOpen, Paperclip, Radio, Scale, Search, Send, Server,
  Settings, ShieldAlert, Sparkles, Users, WifiOff, Workflow, Wrench, X,
} from 'lucide-react';
import { Badge, Button, Popover, PopoverContent, PopoverTrigger, Tooltip, TooltipProvider } from '@/design-system';
import { loadI18nChunks, useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { useBooleanStorage } from '@/lib/useLocalStorageState';
import { reconnectSseNow } from '@/lib/sse';
import { GlobalAiPanelView } from '@/modules/ai/GlobalAiContext';
import { loadGlobalAiPanel, useActiveAiContextKind, useGlobalAi, useGlobalAiDockHost } from '@/modules/ai/globalAiStore';
import { useAuth } from '@/modules/auth/AuthContext';
import { APP_VERSION } from '@/version';
import { AppearanceMenu } from './AppearanceMenu';
import { BrandMark } from './BrandMark';
import { NotificationsPopover } from './NotificationsPopover';
import { prefetchRoute } from './routeLoaders';

const loadCommandMenu = () =>
  Promise.all([
    import('./CommandMenu'),
    loadI18nChunks('campaign', 'scenarios', 'sites', 'content', 'redteam'),
  ]).then(([m]) => ({ default: m.CommandMenu }));
const CommandMenu = lazy(loadCommandMenu);
const ChangePasswordModal = lazy(() => import('@/modules/auth/ChangePasswordModal').then(m => ({ default: m.ChangePasswordModal })));
const ShortcutsModal = lazy(() =>
  Promise.all([import('./ShortcutsModal'), loadI18nChunks('campaign')]).then(([m]) => ({ default: m.ShortcutsModal })),
);
const MobileNavDrawer = lazy(() => import('./MobileNavDrawer').then(m => ({ default: m.MobileNavDrawer })));
const LegalNoticeModal = lazy(() => import('./LegalNoticeModal').then(m => ({ default: m.LegalNoticeModal })));

function AiContextDot() {
  const kind = useActiveAiContextKind();
  if (!kind || kind === 'scenarios-list') return null;
  return <span className="h-1.5 w-1.5 rounded-full bg-brand" aria-hidden />;
}

const TopFetchBar = memo(function TopFetchBar() {
  const fetching = useIsFetching();
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    if (fetching > 0) {
      const timer = window.setTimeout(() => setVisible(true), 150);
      return () => window.clearTimeout(timer);
    }
    setVisible(false);
    return undefined;
  }, [fetching]);
  if (!visible) return null;
  return (
    <div aria-hidden className="pointer-events-none absolute inset-x-0 bottom-0 z-30 h-[2px] overflow-hidden bg-brand/15">
      <div className="animate-indeterminate-bar h-full w-1/2 rounded-full bg-brand" />
    </div>
  );
});

interface NavEntry { to: string; labelKey: TranslationKey; icon: ReactNode; matchPrefixes?: string[] }
interface NavSection { id: string; labelKey: TranslationKey; items: NavEntry[] }

const NAV_SECTIONS: NavSection[] = [
  { id: 'core', labelKey: 'nav.group.core', items: [
    { to: '/dashboard', labelKey: 'nav.dashboard', icon: <LayoutDashboard className="h-4 w-4" /> },
    { to: '/campaigns', labelKey: 'nav.campaigns', icon: <Send className="h-4 w-4" /> },
  ] },
  { id: 'prep', labelKey: 'nav.group.prep', items: [
    { to: '/kits', labelKey: 'nav.kits', icon: <Package className="h-4 w-4" /> },
    { to: '/targets', labelKey: 'nav.audience', icon: <Users className="h-4 w-4" />, matchPrefixes: ['/targets', '/org', '/rosters'] },
    { to: '/templates', labelKey: 'nav.templates', icon: <Mail className="h-4 w-4" /> },
    { to: '/scenarios', labelKey: 'nav.scenarios', icon: <Workflow className="h-4 w-4" /> },
    { to: '/attachments', labelKey: 'nav.attachments', icon: <Paperclip className="h-4 w-4" /> },
  ] },
  { id: 'infra', labelKey: 'nav.group.infra', items: [
    { to: '/sites', labelKey: 'nav.sites', icon: <Globe className="h-4 w-4" /> },
    { to: '/smtp', labelKey: 'nav.smtp', icon: <Server className="h-4 w-4" /> },
  ] },
  { id: 'redteam', labelKey: 'nav.group.redteam', items: [
    { to: '/beacon', labelKey: 'nav.beacon', icon: <Radio className="h-4 w-4" /> },
    { to: '/builder', labelKey: 'nav.builder', icon: <Wrench className="h-4 w-4" /> },
  ] },
  { id: 'system', labelKey: 'nav.group.system', items: [
    { to: '/audit', labelKey: 'nav.audit', icon: <ShieldAlert className="h-4 w-4" /> },
    { to: '/settings', labelKey: 'nav.settings', icon: <Settings className="h-4 w-4" /> },
  ] },
];

const G_ROUTES: Record<string, string> = {
  d: '/dashboard', c: '/campaigns', k: '/kits', t: '/targets', m: '/templates', f: '/scenarios',
  s: '/sites', e: '/smtp', b: '/beacon', x: '/builder', a: '/audit', ',': '/settings',
};

const SIDEBAR_COLLAPSED_KEY = 'pg:sidebar-collapsed';
const REDTEAM_OPEN_KEY = 'pg:redteam-open';
const NAV_GROUP_PREFIX = 'pg:nav-group:';
const matchesPath = (pathname: string, prefixes: string[]) => prefixes.some(p => pathname === p || pathname.startsWith(`${p}/`));

function readNavGroupState(): Record<string, boolean> {
  const initial: Record<string, boolean> = {};
  for (const s of NAV_SECTIONS) {
    if (s.id === 'redteam') continue;
    try {
      initial[s.id] = window.localStorage.getItem(`${NAV_GROUP_PREFIX}${s.id}`) !== '0';
    } catch {
      initial[s.id] = true;
    }
  }
  return initial;
}

function resolveBreadcrumb(pathname: string, t: (k: TranslationKey) => string) {
  if (pathname.startsWith('/notifications')) {
    return { group: t('nav.group.system'), label: t('nav.notifications'), to: '/notifications', isSubpage: pathname !== '/notifications' };
  }
  for (const section of NAV_SECTIONS) {
    for (const item of section.items) {
      if (matchesPath(pathname, item.matchPrefixes ?? [item.to])) {
        return { group: t(section.labelKey), label: t(item.labelKey), to: item.to, isSubpage: pathname !== item.to };
      }
    }
  }
  return null;
}

function isTextInputTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  const tag = el.tagName.toLowerCase();
  return tag === 'input' || tag === 'textarea' || tag === 'select' || el.isContentEditable || Boolean(el.closest('[contenteditable="true"]'));
}

function isEditableTarget(el: EventTarget | null): boolean {
  if (isTextInputTarget(el)) return true;
  return el instanceof HTMLElement && Boolean(el.closest('[role="dialog"], [role="alertdialog"]'));
}

function IconTipButton({ label, side, icon, onClick }: { label: string; side: 'top' | 'right'; icon: ReactNode; onClick: () => void }) {
  return (
    <Tooltip content={label} side={side}>
      <Button variant="ghost" size="iconSm" onClick={onClick} aria-label={label}>{icon}</Button>
    </Tooltip>
  );
}

export function AppShell() {
  const { user, logout } = useAuth();
  const { t } = useT();
  const location = useLocation();
  const navigate = useNavigate();
  const navigationType = useNavigationType();

  const [cmdOpen, setCmdOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [passwordOpen, setPasswordOpen] = useState(false);
  const [legalOpen, setLegalOpen] = useState(false);
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useBooleanStorage(SIDEBAR_COLLAPSED_KEY, false);
  const [redteamOpen, setRedteamOpen] = useBooleanStorage(REDTEAM_OPEN_KEY, true);
  const [groupOpenMap, setGroupOpenMap] = useState<Record<string, boolean>>(readNavGroupState);
  const [accountMenuOpen, setAccountMenuOpen] = useState(false);
  const [online, setOnline] = useState(() => navigator.onLine);
  const [sseConnected, setSseConnected] = useState(true);
  const [sseBadgeArmed, setSseBadgeArmed] = useState(false);
  const [chordActive, setChordActive] = useState(false);
  const [narrowForAiDock, setNarrowForAiDock] = useState(() => typeof window !== 'undefined' && window.innerWidth < 1536);

  const globalAi = useGlobalAi();
  const isAppShellAiHost = useGlobalAiDockHost('app-shell', 1, true);
  const showDockedAi = globalAi.open && isAppShellAiHost;
  const effectiveSidebarCollapsed = sidebarCollapsed || (showDockedAi && narrowForAiDock);

  useEffect(() => {
    const onResize = () => setNarrowForAiDock(window.innerWidth < 1536);
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);

  const isMac = /mac/i.test(navigator.platform || navigator.userAgent);
  const chordPrefixRef = useRef<{ key: string; ts: number } | null>(null);
  const chordTimerRef = useRef<number>(0);
  const mainRef = useRef<HTMLElement | null>(null);
  const scrollPositionsRef = useRef<Map<string, number>>(new Map());
  const scrollPathRef = useRef(location.pathname);
  const handleSseStatusChange = useCallback((connected: boolean) => setSseConnected(connected), []);

  useEffect(() => {
    const clearChord = () => {
      chordPrefixRef.current = null;
      window.clearTimeout(chordTimerRef.current);
      chordTimerRef.current = 0;
      setChordActive(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        if (!cmdOpen && document.querySelector('[role="dialog"], [role="alertdialog"]')) return;
        e.preventDefault();
        setCmdOpen(p => !p);
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'i') {
        if (document.querySelector('[role="alertdialog"]')) return;
        e.preventDefault();
        globalAi.toggle();
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey || cmdOpen || passwordOpen || legalOpen) return;
      if (e.key === '?' && shortcutsOpen && !isTextInputTarget(e.target)) {
        clearChord();
        e.preventDefault();
        setShortcutsOpen(false);
        return;
      }
      if (shortcutsOpen || isEditableTarget(e.target)) return;
      const key = e.key, lower = key.toLowerCase(), now = Date.now(), pending = chordPrefixRef.current;
      if (pending?.key === 'g' && now - pending.ts < 1200) {
        clearChord();
        const target = G_ROUTES[lower];
        if (target) { e.preventDefault(); void navigate(target); return; }
      }
      if (key === '?') { clearChord(); e.preventDefault(); setShortcutsOpen(p => !p); }
      else if (lower === 'g') {
        chordPrefixRef.current = { key: 'g', ts: now };
        setChordActive(true);
        window.clearTimeout(chordTimerRef.current);
        chordTimerRef.current = window.setTimeout(clearChord, 1200);
      } else if (lower === 'n') { clearChord(); e.preventDefault(); void navigate('/campaigns?new=1'); }
      else clearChord();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => { window.removeEventListener('keydown', onKeyDown); window.clearTimeout(chordTimerRef.current); };
  }, [cmdOpen, passwordOpen, legalOpen, shortcutsOpen, navigate, globalAi]);

  const toggleSidebarCollapsed = () => setSidebarCollapsed(prev => !prev);
  const toggleSectionOpen = (id: string) => {
    if (id === 'redteam') {
      setRedteamOpen(prev => !prev);
      return;
    }
    setGroupOpenMap(prev => {
      const next = !(prev[id] ?? true);
      try { window.localStorage.setItem(`${NAV_GROUP_PREFIX}${id}`, next ? '1' : '0'); } catch { /* ignore */ }
      return { ...prev, [id]: next };
    });
  };

  const handleMainScroll = useCallback((e: React.UIEvent<HTMLElement>) => {
    const map = scrollPositionsRef.current;
    map.set(scrollPathRef.current, e.currentTarget.scrollTop);
    if (map.size > 40) {
      const oldest = map.keys().next().value;
      if (oldest !== undefined) map.delete(oldest);
    }
  }, []);

  useEffect(() => {
    const onUp = () => setOnline(true), onDown = () => setOnline(false);
    window.addEventListener('online', onUp);
    window.addEventListener('offline', onDown);
    return () => { window.removeEventListener('online', onUp); window.removeEventListener('offline', onDown); };
  }, []);

  useEffect(() => {
    setMobileNavOpen(false);
    scrollPathRef.current = location.pathname;
    const el = mainRef.current;
    if (!el) return;
    if (navigationType === NavigationType.Pop) {
      const saved = scrollPositionsRef.current.get(location.pathname) ?? 0;
      const frame = window.requestAnimationFrame(() => { if (mainRef.current) mainRef.current.scrollTop = saved; });
      return () => window.cancelAnimationFrame(frame);
    }
    el.scrollTop = 0;
    return undefined;
  }, [location.pathname, navigationType]);

  useEffect(() => {
    if (sseConnected) { setSseBadgeArmed(true); return; }
    if (sseBadgeArmed) return;
    const timer = window.setTimeout(() => setSseBadgeArmed(true), 2500);
    return () => window.clearTimeout(timer);
  }, [sseConnected, sseBadgeArmed]);

  const breadcrumb = resolveBreadcrumb(location.pathname, t);
  const appName = t('app.name');
  useEffect(() => {
    document.title = breadcrumb ? `${breadcrumb.label} · ${appName}` : appName;
  }, [breadcrumb, appName]);

  const username = user?.username ?? 'admin';
  const avatarInitial = (user?.username ?? 'A').slice(0, 1).toUpperCase();
  const collapseLabel = sidebarCollapsed ? t('nav.expandSidebar') : t('nav.collapseSidebar');

  const renderSidebarBody = (collapsed: boolean) => (
    <div className="flex h-full flex-col">
      <div className={cn('flex h-[var(--topbar-height)] shrink-0 items-center border-b border-border', collapsed ? 'justify-center px-2' : 'justify-between px-4')}>
        {collapsed ? (
          <Tooltip content={`${appName} ${APP_VERSION}`} side="right">
            <NavLink to="/dashboard" onMouseEnter={() => prefetchRoute('/dashboard')} onFocus={() => prefetchRoute('/dashboard')} aria-label={appName} className="inline-flex items-center justify-center rounded-lg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand">
              <BrandMark />
            </NavLink>
          </Tooltip>
        ) : (
          <NavLink to="/dashboard" onMouseEnter={() => prefetchRoute('/dashboard')} onFocus={() => prefetchRoute('/dashboard')} className="flex min-w-0 items-center gap-2.5">
            <BrandMark />
            <div className="flex min-w-0 items-center gap-1.5 leading-none">
              <span className="text-xs font-bold tracking-[0.12em] text-ink">{appName}</span>
              <span className="rounded border border-border bg-surface/80 px-1 py-0.5 font-mono text-[10px] leading-none text-ink-muted">{APP_VERSION}</span>
            </div>
          </NavLink>
        )}
        {!collapsed && (
          <button type="button" onClick={() => setMobileNavOpen(false)} title={t('common.close')} aria-label={t('common.close')} className="rounded-md p-1 text-ink-muted hover:bg-surface-hover hover:text-ink lg:hidden">
            <X className="h-4 w-4" />
          </button>
        )}
      </div>

      <nav className={cn('flex-1 overflow-y-auto overscroll-contain py-3.5', collapsed ? 'space-y-2.5 px-2' : 'space-y-4 px-2.5')} aria-label={t('a11y.primaryNav')}>
        {NAV_SECTIONS.map((section, idx) => {
          const itemsNode = (
            <ul className={cn(collapsed ? 'space-y-1' : 'mt-1 space-y-0.5')}>
              {section.items.map(item => {
                const active = matchesPath(location.pathname, item.matchPrefixes ?? [item.to]);
                const link = (
                  <NavLink
                    to={item.to} onMouseEnter={() => prefetchRoute(item.to)} onFocus={() => prefetchRoute(item.to)}
                    aria-label={collapsed ? t(item.labelKey) : undefined}
                    className={cn(
                      'group relative flex items-center rounded-md text-[13px]',
                      collapsed ? 'justify-center px-0 py-1.5' : 'gap-2.5 px-2.5 py-1.5',
                      active
                        ? cn('bg-brand-soft font-semibold text-brand-ink ring-1 ring-brand-border/70', !collapsed && 'before:absolute before:top-1.5 before:bottom-1.5 before:left-0 before:w-[3px] before:rounded-r-full before:bg-brand')
                        : 'font-medium text-ink-secondary transition-colors duration-100 hover:bg-surface-hover/85 hover:text-ink',
                    )}
                  >
                    <span className={cn('shrink-0 transition-colors', active ? 'text-brand' : 'text-ink-muted group-hover:text-ink-secondary')}>{item.icon}</span>
                    {!collapsed && <span className="truncate">{t(item.labelKey)}</span>}
                  </NavLink>
                );
                return <li key={item.to}>{collapsed ? <Tooltip content={t(item.labelKey)} side="right">{link}</Tooltip> : link}</li>;
              })}
            </ul>
          );
          if (collapsed) return <div key={section.id} className={cn(idx > 0 && 'border-t border-border/60 pt-3')}>{itemsNode}</div>;
          const isOpen = section.id === 'redteam' ? redteamOpen : (groupOpenMap[section.id] ?? true);
          return (
            <div key={section.id}>
              <button
                type="button"
                aria-expanded={isOpen}
                onClick={() => toggleSectionOpen(section.id)}
                className="group flex w-full items-center justify-between rounded-md px-2.5 py-1 text-[11px] font-semibold tracking-wide text-ink-secondary/90 uppercase transition-colors hover:text-ink"
              >
                <span>{t(section.labelKey)}</span>
                {isOpen
                  ? <ChevronDown className="h-3.5 w-3.5 opacity-75 transition-opacity group-hover:opacity-100" />
                  : <ChevronRight className="h-3.5 w-3.5 opacity-75 transition-opacity group-hover:opacity-100" />}
              </button>
              {isOpen && itemsNode}
            </div>
          );
        })}
      </nav>

      <div className={cn('shrink-0 border-t border-border', collapsed ? 'p-2' : 'p-2.5')}>
        {collapsed ? (
          <div className="flex flex-col items-center gap-2 py-1">
            <Tooltip content={username} side="right">
              <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md border border-brand-border/70 bg-brand-soft text-xs font-semibold text-brand-ink">{avatarInitial}</div>
            </Tooltip>
            <IconTipButton label={t('auth.changePasswordTitle')} side="right" icon={<KeyRound className="h-3.5 w-3.5" />} onClick={() => setPasswordOpen(true)} />
            <IconTipButton label={t('legal.sidebarTrigger')} side="right" icon={<Scale className="h-3.5 w-3.5" />} onClick={() => setLegalOpen(true)} />
            <IconTipButton label={t('nav.logout')} side="right" icon={<LogOut className="h-3.5 w-3.5" />} onClick={() => { void logout(); }} />
          </div>
        ) : (
          <div className="space-y-1.5">
            <Popover open={accountMenuOpen} onOpenChange={setAccountMenuOpen}>
              <PopoverTrigger asChild>
                <button
                  type="button"
                  aria-label={username}
                  className="flex w-full items-center justify-between gap-2 rounded-lg border border-border/85 bg-surface/85 px-2.5 py-2 text-left shadow-xs transition-colors hover:border-border-strong hover:bg-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand"
                >
                  <div className="flex min-w-0 items-center gap-2.5">
                    <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md border border-brand-border/70 bg-brand-soft text-xs font-semibold text-brand-ink">{avatarInitial}</div>
                    <div className="min-w-0">
                      <div className="truncate text-xs font-semibold text-ink" title={username}>{username}</div>
                      <div className="text-[11px] text-ink-muted">{t('nav.adminRole')}</div>
                    </div>
                  </div>
                  <ChevronsUpDown className="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden />
                </button>
              </PopoverTrigger>
              <PopoverContent align="start" sideOffset={8} className="w-[214px] p-1.5">
                <div className="border-b border-border px-2.5 py-2">
                  <div className="truncate text-xs font-semibold text-ink" title={username}>{username}</div>
                  <div className="text-[11px] text-ink-muted">{t('nav.adminRole')}</div>
                </div>
                <div className="mt-1 space-y-0.5">
                  <button
                    type="button"
                    onClick={() => { setAccountMenuOpen(false); setPasswordOpen(true); }}
                    className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-xs font-medium text-ink-secondary transition-colors hover:bg-surface-hover hover:text-ink"
                  >
                    <KeyRound className="h-3.5 w-3.5 text-ink-muted" />
                    <span>{t('auth.changePasswordTitle')}</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => { setAccountMenuOpen(false); void logout(); }}
                    className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-xs font-medium text-danger-ink transition-colors hover:bg-danger-soft"
                  >
                    <LogOut className="h-3.5 w-3.5" />
                    <span>{t('nav.logout')}</span>
                  </button>
                </div>
              </PopoverContent>
            </Popover>
            <button type="button" onClick={() => setLegalOpen(true)} className="flex w-full items-center justify-between rounded-md px-2 py-1 text-[11px] text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink-secondary">
              <span className="inline-flex items-center gap-1.5 truncate"><Scale className="h-3 w-3 shrink-0" /><span className="truncate">{t('legal.sidebarTrigger')}</span></span>
              <span className="shrink-0 font-mono text-[10px] opacity-80">AGPL-3.0</span>
            </button>
          </div>
        )}
      </div>
    </div>
  );

  return (
    <TooltipProvider delayDuration={320} skipDelayDuration={250}>
      <div className="flex h-screen overflow-hidden bg-canvas">
        <a href="#main-content" className="sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-[80] focus:rounded-lg focus:bg-brand focus:px-3 focus:py-1.5 focus:text-xs focus:font-medium focus:text-on-brand focus:shadow-popover">
          {t('common.skipToContent')}
        </a>
        <aside className={cn('hidden shrink-0 border-r border-border bg-sidebar transition-[width] duration-200 ease-[var(--ease-out-expo)] lg:block', effectiveSidebarCollapsed ? 'w-16' : 'w-[var(--sidebar-width)]')}>
          {renderSidebarBody(effectiveSidebarCollapsed)}
        </aside>
        {mobileNavOpen && (
          <Suspense fallback={null}>
            <MobileNavDrawer open={mobileNavOpen} onOpenChange={setMobileNavOpen} ariaLabel={t('a11y.primaryNav')}>
              {renderSidebarBody(false)}
            </MobileNavDrawer>
          </Suspense>
        )}
        <div className="flex min-w-0 flex-1 flex-col">
          <header className="relative flex h-[var(--topbar-height)] shrink-0 items-center justify-between gap-3 border-b border-border bg-surface/90 px-4 backdrop-blur-md sm:px-6">
            <TopFetchBar />
            <div className="flex min-w-0 items-center gap-2">
              <Button variant="ghost" size="icon" onClick={() => setMobileNavOpen(true)} title={t('a11y.openMenu')} aria-label={t('a11y.openMenu')} className="lg:hidden">
                <Menu className="h-4 w-4" />
              </Button>
              <Tooltip content={collapseLabel} side="bottom">
                <Button variant="ghost" size="icon" onClick={toggleSidebarCollapsed} aria-label={collapseLabel} aria-expanded={!sidebarCollapsed} className="hidden text-ink-secondary hover:text-ink lg:inline-flex">
                  {sidebarCollapsed ? <PanelLeftOpen className="h-4 w-4" /> : <PanelLeftClose className="h-4 w-4" />}
                </Button>
              </Tooltip>
              {breadcrumb && (
                <>
                  <span aria-hidden className="hidden h-4 w-px bg-border lg:inline-block" />
                  <nav aria-label={t('a11y.breadcrumb')} className="flex min-w-0 items-center gap-1.5 text-xs">
                    <span className="hidden truncate text-ink-muted sm:inline">{breadcrumb.group}</span>
                    <span className="hidden text-ink-placeholder sm:inline">/</span>
                    {breadcrumb.isSubpage
                      ? <NavLink to={breadcrumb.to} className="truncate font-semibold text-ink transition-colors hover:text-brand-ink">{breadcrumb.label}</NavLink>
                      : <span className="truncate font-semibold text-ink">{breadcrumb.label}</span>}
                  </nav>
                </>
              )}
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              {!online ? <Badge tone="danger" size="sm"><WifiOff className="h-3 w-3" />{t('common.offline')}</Badge>
                : !sseConnected && sseBadgeArmed ? (
                  <Tooltip content={t('common.reconnectingTip')} side="bottom">
                    <button
                      type="button"
                      onClick={() => reconnectSseNow()}
                      aria-label={t('common.reconnectingTip')}
                      className="inline-flex rounded-full focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand"
                    >
                      <Badge tone="warning" size="sm" dot className="cursor-pointer transition-opacity hover:opacity-85">
                        {t('common.reconnecting')}
                      </Badge>
                    </button>
                  </Tooltip>
                ) : null}
              <button
                type="button" onMouseEnter={() => { void loadCommandMenu(); }} onFocus={() => { void loadCommandMenu(); }} onClick={() => setCmdOpen(true)}
                className="hidden h-8 w-52 items-center justify-between gap-2 rounded-lg border border-border-strong/85 bg-canvas/80 px-2.5 text-xs text-ink-muted shadow-xs transition-colors hover:border-border-strong hover:bg-surface hover:text-ink sm:flex"
              >
                <span className="flex items-center gap-1.5 truncate"><Search className="h-3.5 w-3.5 shrink-0 text-ink-muted" /><span className="truncate">{t('common.searchPlaceholder')}</span></span>
                <kbd className="rounded-sm border border-border bg-surface px-1.5 py-0.5 font-mono text-[10px] leading-none text-ink-secondary">{isMac ? '⌘K' : 'Ctrl K'}</kbd>
              </button>
              <button
                type="button"
                onMouseEnter={() => { void loadGlobalAiPanel(); }}
                onFocus={() => { void loadGlobalAiPanel(); }}
                onClick={globalAi.toggle}
                aria-expanded={globalAi.open}
                className={cn(
                  'inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium shadow-xs transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand',
                  globalAi.open
                    ? 'border-brand bg-brand-soft text-brand-ink'
                    : 'border-border-strong/85 bg-canvas/80 text-ink-secondary hover:border-brand-border hover:bg-brand-soft/40 hover:text-brand-ink',
                )}
              >
                <Sparkles className="h-3.5 w-3.5 shrink-0 text-brand" aria-hidden />
                <span className="hidden md:inline">{t('ai.global.title')}</span>
                <AiContextDot />
                <kbd className="hidden rounded-sm border border-border bg-surface px-1 py-0.5 font-mono text-[10px] leading-none text-ink-secondary lg:inline">{isMac ? '⌘I' : 'Ctrl I'}</kbd>
              </button>
              <span aria-hidden className="mx-0.5 hidden h-4 w-px bg-border sm:inline-block" />
              <Button variant="ghost" size="icon" onMouseEnter={() => { void loadCommandMenu(); }} onClick={() => setCmdOpen(true)} title={t('common.search')} aria-label={t('common.search')} className="sm:hidden">
                <Search className="h-4 w-4" />
              </Button>
              <NotificationsPopover onSseStatusChange={handleSseStatusChange} />
              <Tooltip content={t('nav.shortcutsTitle')} side="bottom">
                <Button variant="ghost" size="icon" aria-label={t('nav.shortcutsTitle')} onClick={() => setShortcutsOpen(true)} className="hidden text-ink-secondary hover:text-ink sm:inline-flex">
                  <Keyboard className="h-4 w-4" />
                </Button>
              </Tooltip>
              <AppearanceMenu />
            </div>
          </header>
          <div className="relative flex min-h-0 flex-1 overflow-hidden">
            <main ref={mainRef} id="main-content" tabIndex={-1} onScroll={handleMainScroll} className="min-w-0 flex-1 overflow-y-auto overscroll-contain outline-none"><Outlet /></main>
            {showDockedAi && (
              <>
                <div
                  aria-hidden
                  onClick={() => globalAi.setOpen(false)}
                  className="fixed inset-0 z-30 bg-[var(--overlay)] backdrop-blur-[1px] lg:hidden"
                />
                <aside
                  aria-label={t('ai.global.title')}
                  className="fixed inset-y-0 right-0 z-40 flex w-full max-w-[400px] shrink-0 flex-col border-l border-border bg-surface shadow-dialog lg:static lg:z-auto lg:w-[390px] lg:shadow-none xl:w-[420px]"
                >
                  <GlobalAiPanelView />
                </aside>
              </>
            )}
          </div>
        </div>
        {chordActive && (
          <div role="status" aria-live="polite" className="animate-pop-in fixed bottom-4 left-1/2 z-[75] flex -translate-x-1/2 items-center gap-2 rounded-full border border-border-strong bg-tooltip px-3.5 py-1.5 text-xs text-tooltip-ink shadow-popover">
            <kbd className="rounded bg-tooltip-ink/15 px-1.5 py-0.5 font-mono text-[11px] font-semibold">G</kbd>
            <span className="truncate">{t('common.shortcutChordHint')}</span>
          </div>
        )}
        <Suspense fallback={null}>
          {cmdOpen && <CommandMenu open={cmdOpen} onOpenChange={setCmdOpen} onOpenShortcuts={() => setShortcutsOpen(true)} />}
          {passwordOpen && <ChangePasswordModal open={passwordOpen} onOpenChange={setPasswordOpen} />}
          {shortcutsOpen && <ShortcutsModal open={shortcutsOpen} onOpenChange={setShortcutsOpen} isMac={isMac} />}
          {legalOpen && <LegalNoticeModal open={legalOpen} onOpenChange={setLegalOpen} />}
        </Suspense>
      </div>
    </TooltipProvider>
  );
}
