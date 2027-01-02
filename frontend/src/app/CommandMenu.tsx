import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { Command } from 'cmdk';
import * as DialogPrimitive from '@radix-ui/react-dialog';
import {
  Bell, Building2, CheckCheck, Cpu, FileClock, Globe, Keyboard, Languages, Layers,
  LayoutDashboard, Loader2, LogOut, Mail, Moon, Package, Palette, Paperclip, Plus, Radio,
  Search, Send, Server, Settings, ShieldAlert, Sun, Users, Workflow, Wrench, X,
  type LucideIcon,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { searchGlobal, type SearchResult } from '@/api/dashboard';
import { markAllNotificationsRead } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, Skeleton } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { useAppearance } from '@/lib/appearance';
import { useAuth } from '@/modules/auth/AuthContext';
import { prefetchRoute } from './routeLoaders';

interface CommandMenuProps { open: boolean; onOpenChange: (open: boolean) => void; onOpenShortcuts?: () => void }

const SEARCH_TYPE_KEY: Record<SearchResult['type'], TranslationKey> = {
  campaign: 'search.type.campaign', site: 'search.type.site', scenario: 'search.type.scenario',
  listener: 'search.type.listener', template: 'search.type.template',
  behavior_profile: 'search.type.behaviorProfile', transport_profile: 'search.type.transportProfile',
  packaging_profile: 'search.type.packagingProfile', build_recipe: 'search.type.buildRecipe',
  smtp: 'search.type.smtp', pool: 'search.type.pool', attachment: 'search.type.attachment',
  person: 'search.type.person', roster: 'search.type.roster', org_unit: 'search.type.orgUnit',
  beacon_host: 'search.type.beaconHost', audit_log: 'search.type.auditLog',
};

const RESULT_ICON: Record<SearchResult['type'], LucideIcon> = {
  campaign: Send, site: Globe, scenario: Workflow, listener: Radio, beacon_host: Cpu, template: Mail,
  behavior_profile: Wrench, transport_profile: Radio, packaging_profile: Layers, build_recipe: Wrench,
  smtp: Server, pool: Server, attachment: Paperclip,
  person: Users, roster: Users, org_unit: Building2, audit_log: FileClock,
};

const NAV_DEFS: ReadonlyArray<readonly [string, TranslationKey, string, string, LucideIcon]> = [
  ['/dashboard', 'nav.dashboard', 'G D', 'dashboard home overview 总览 仪表盘 控制台', LayoutDashboard],
  ['/war-room', 'warRoom.title', '', 'war room live screen monitor soc 战况 大屏 实时 投屏 态势', Radio],
  ['/campaigns', 'nav.campaigns', 'G C', 'campaigns drills phishing 演练 活动', Send],
  ['/kits', 'nav.kits', 'G K', 'kits templates hub library blueprints 模板中心 演练套装 样板', Package],
  ['/targets', 'nav.audience', 'G T', 'targets audience people org rosters 受众 人员 组织 名单', Users],
  ['/templates', 'nav.templates', 'G M', 'templates email mail 邮件 模板', Mail],
  ['/scenarios', 'nav.scenarios', 'G F', 'scenarios flows pages 场景 流程 落地页 编排', Workflow],
  ['/attachments', 'nav.attachments', '', 'attachments files 附件 文件', Paperclip],
  ['/sites', 'nav.sites', 'G S', 'sites landing domain tls 站点 落地站', Globe],
  ['/smtp', 'nav.smtp', 'G E', 'smtp mail relay dkim pools 发信 通道 邮箱 发送池', Server],
  ['/notifications', 'nav.notifications', '', 'notifications alerts 通知 告警', Bell],
  ['/beacon', 'nav.beacon', 'G B', 'beacon c2 listeners victims hosts callback 反连 监听 受控端 回连', Radio],
  ['/builder', 'nav.builder', 'G X', 'builder exe payload profile delivery recipe mingw pe 构建 载荷 配方 交付', Wrench],
  ['/audit', 'nav.audit', 'G A', 'audit logs drops events 审计 日志 拦截', ShieldAlert],
  ['/settings', 'nav.settings', 'G ,', 'settings security llm mcp acme mingw ops health update upgrade 设置 安全 模型 更新 升级', Settings],
];

const GROUP_CLS = '[&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:py-1.5 [&_[cmdk-group-heading]]:text-[11px] [&_[cmdk-group-heading]]:font-medium [&_[cmdk-group-heading]]:text-ink-muted';
const ITEM_CLS = 'flex cursor-pointer items-center justify-between gap-2.5 rounded-lg px-2.5 py-2 text-sm text-ink aria-selected:bg-surface-hover';

function resultPath(item: SearchResult): string {
  const display = item.title || item.subtitle;
  const q = display ? `?q=${encodeURIComponent(display)}` : '';
  const eq = display ? `&q=${encodeURIComponent(display)}` : '';
  switch (item.type) {
    case 'campaign': return `/campaigns/${item.id}`;
    case 'site': return `/sites/${item.id}`;
    case 'scenario': return `/scenarios/${item.id}`;
    case 'listener': return `/beacon?listener=${encodeURIComponent(item.id)}`;
    case 'beacon_host': return `/beacon${q}`;
    case 'template': return `/templates${q}`;
    case 'behavior_profile': return `/builder?tab=behavior&id=${encodeURIComponent(item.id)}`;
    case 'transport_profile': return `/builder?tab=transport&id=${encodeURIComponent(item.id)}`;
    case 'packaging_profile': return `/builder?tab=packaging&id=${encodeURIComponent(item.id)}`;
    case 'build_recipe': return `/builder?tab=build&id=${encodeURIComponent(item.id)}`;
    case 'smtp': return `/smtp${q}`;
    case 'pool': return `/smtp?tab=pools${eq}`;
    case 'attachment': return `/attachments${q}`;
    case 'person': return `/targets?tab=people${eq}`;
    case 'roster': return `/rosters/${item.id}`;
    case 'org_unit': return `/org/${item.id}`;
    case 'audit_log': return `/audit${q}`;
    default: return '/dashboard';
  }
}

const statusTone = (s: string) =>
  s === 'running' || s === 'active' || s === 'online' ? 'success'
  : s === 'paused' || s === 'scheduled' ? 'warning'
  : s === 'error' || s === 'failed' ? 'danger' : 'neutral';

export function CommandMenu({ open, onOpenChange, onOpenShortcuts }: CommandMenuProps) {
  const { t, dynamicT, locale, setLocale } = useT();
  const { resolvedTheme, setTheme, accent, setAccent } = useAppearance();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { logout } = useAuth();
  const [query, setQuery] = useState('');
  const [results, setResults] = useState<SearchResult[]>([]);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState<string | null>(null);
  const openerRef = useRef<HTMLElement | null>(null);
  const openedUrlRef = useRef<string>('');
  const searchInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const trimmed = open ? query.trim() : '';
    if (!open) setQuery('');
    if (!trimmed) { setResults([]); setSearching(false); setSearchError(null); return; }
    const controller = new AbortController();
    setSearching(true);
    setSearchError(null);
    const timer = window.setTimeout(() => {
      void searchGlobal(trimmed, 8, controller.signal)
        .then(res => { if (!controller.signal.aborted) { setResults(res.results ?? []); setSearchError(null); } })
        .catch(err => { if (!controller.signal.aborted) { setResults([]); setSearchError(getErrorMessage(err)); } })
        .finally(() => { if (!controller.signal.aborted) setSearching(false); });
    }, 180);
    return () => { window.clearTimeout(timer); controller.abort(); };
  }, [open, query]);

  const go = useCallback((to: string) => { onOpenChange(false); void navigate(to); }, [onOpenChange, navigate]);

  const formatStatus = (item: SearchResult) => {
    const s = item.status;
    if (item.type === 'site' && s === 'error') return t('sites.statusError');
    if (item.type === 'scenario') { const sc = dynamicT(`scenarios.status.${s}`); if (sc) return sc; }
    if (item.type === 'campaign') { const cp = dynamicT(`campaign.status.${s}`); if (cp) return cp; }
    if (s === 'active' || s === 'enabled') return t('common.enabled');
    if (s === 'disabled' || s === 'inactive') return t('common.disabled');
    if (s === 'running') return t('sites.running');
    if (s === 'stopped') return t('sites.stopped');
    if (s === 'online') return t('beacon.activity.active');
    if (s === 'offline') return t('beacon.activity.offline');
    return dynamicT(`campaign.status.${s}`) ?? dynamicT(`scenarios.status.${s}`) ?? s;
  };

  const navItems = useMemo(() => NAV_DEFS.map(([to, labelKey, shortcut, keywords, Icon]) => ({
    to, label: t(labelKey), shortcut, keywords, icon: <Icon className="h-4 w-4" />,
  })), [t]);

  const quickActions = useMemo(() => [
    { id: 'new-campaign', label: t('campaign.new'), shortcut: 'N', keywords: 'new create campaign drill 新建 演练', icon: <Plus className="h-4 w-4 text-brand" />, onSelect: () => go('/campaigns?new=1') },
    { id: 'new-template', label: t('templates.new'), shortcut: '', keywords: 'new create template email 新建 模板', icon: <Plus className="h-4 w-4 text-brand" />, onSelect: () => go('/templates?new=1') },
    { id: 'new-site', label: t('sites.new'), shortcut: '', keywords: 'new create site landing 新建 站点', icon: <Plus className="h-4 w-4 text-brand" />, onSelect: () => go('/sites?new=1') },
    {
      id: 'toggle-theme', label: `${t('appearance.theme')}: ${resolvedTheme === 'dark' ? t('appearance.theme.light') : t('appearance.theme.dark')}`,
      shortcut: '', keywords: 'theme dark light mode 主题 深色 浅色 暗黑 明亮 切换',
      icon: resolvedTheme === 'dark' ? <Sun className="h-4 w-4 text-warning" /> : <Moon className="h-4 w-4 text-brand" />,
      onSelect: () => { setTheme(resolvedTheme === 'dark' ? 'light' : 'dark'); onOpenChange(false); },
    },
    {
      id: 'toggle-accent', label: `${t('appearance.accent')}: ${accent === 'teal' ? t('appearance.accent.cobalt') : accent === 'cobalt' ? t('appearance.accent.indigo') : t('appearance.accent.teal')}`,
      shortcut: '', keywords: 'accent color teal green emerald cobalt indigo purple blue 主题色 青绿 钴蓝 靛紫 配色', icon: <Palette className="h-4 w-4 text-brand" />,
      onSelect: () => { setAccent(accent === 'teal' ? 'cobalt' : accent === 'cobalt' ? 'indigo' : 'teal'); onOpenChange(false); },
    },
    {
      id: 'toggle-locale', label: `${t('appearance.language')}: ${locale === 'zh-CN' ? 'English' : '简体中文'}`,
      shortcut: '', keywords: 'language locale zh en chinese english 语言 中文 英文 切换', icon: <Languages className="h-4 w-4 text-ink-secondary" />,
      onSelect: () => { setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN'); onOpenChange(false); },
    },
    {
      id: 'mark-all-read', label: t('notifications.markAllRead'), shortcut: '', keywords: 'notifications unread read clear 通知 全部 已读',
      icon: <CheckCheck className="h-4 w-4 text-ink-secondary" />,
      onSelect: () => {
        onOpenChange(false);
        qc.setQueryData(queryKeys.notifications.unreadCount, { count: 0 });
        void markAllNotificationsRead()
          .then(() => { toast.success(t('notifications.markedAllToast')); void qc.invalidateQueries({ queryKey: queryKeys.notifications.all }); })
          .catch(err => { void qc.invalidateQueries({ queryKey: queryKeys.notifications.all }); toast.error(getErrorMessage(err)); });
      },
    },
    ...(onOpenShortcuts ? [{
      id: 'shortcuts', label: t('nav.shortcutsTitle'), shortcut: '?', keywords: 'keyboard shortcuts hotkeys help 快捷键 帮助',
      icon: <Keyboard className="h-4 w-4 text-ink-secondary" />,
      onSelect: () => { onOpenChange(false); onOpenShortcuts(); },
    }] : []),
    {
      id: 'logout', label: t('nav.logout'), shortcut: '', keywords: 'logout signout exit 退出 登录',
      icon: <LogOut className="h-4 w-4 text-danger" />,
      onSelect: () => { onOpenChange(false); void logout().then(() => void navigate('/login')); },
    },
  ], [t, resolvedTheme, accent, locale, setTheme, setAccent, setLocale, qc, logout, navigate, onOpenChange, onOpenShortcuts, go]);

  const tokens = useMemo(() => query.trim().toLowerCase().split(/\s+/).filter(Boolean), [query]);
  const filteredNavItems = useMemo(
    () => (tokens.length ? navItems.filter(i => { const h = `${i.label} ${i.to} ${i.keywords}`.toLowerCase(); return tokens.every(tok => h.includes(tok)); }) : navItems),
    [navItems, tokens],
  );
  const filteredQuickActions = useMemo(
    () => (tokens.length ? quickActions.filter(a => { const h = `${a.label} ${a.keywords}`.toLowerCase(); return tokens.every(tok => h.includes(tok)); }) : quickActions),
    [quickActions, tokens],
  );

  const rescueItems = useMemo(
    () => navItems.filter(i => ['/campaigns', '/targets', '/audit', '/settings'].includes(i.to)),
    [navItems],
  );

  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="animate-fade-in fixed inset-0 z-50 bg-[var(--overlay)] backdrop-blur-[2px]" />
        <DialogPrimitive.Content
          onPointerDownOutside={e => { if (e.target instanceof Element && e.target.closest('[data-sonner-toaster]')) e.preventDefault(); }}
          onInteractOutside={e => { if (e.target instanceof Element && e.target.closest('[data-sonner-toaster]')) e.preventDefault(); }}
          onOpenAutoFocus={() => {
            if (document.activeElement instanceof HTMLElement) openerRef.current = document.activeElement;
            openedUrlRef.current = window.location.href;
          }}
          onCloseAutoFocus={e => {
            if (window.location.href === openedUrlRef.current && openerRef.current?.isConnected && openerRef.current !== document.body) {
              e.preventDefault();
              openerRef.current.focus({ preventScroll: true });
            }
            openerRef.current = null;
          }}
          className="animate-pop-in fixed top-[16vh] left-1/2 z-50 w-[calc(100vw-2rem)] max-w-xl -translate-x-1/2 overflow-hidden rounded-xl border border-border-strong bg-surface shadow-dialog outline-none"
        >
          <DialogPrimitive.Title className="sr-only">{t('nav.quickSearch')}</DialogPrimitive.Title>
          <DialogPrimitive.Description className="sr-only">{t('nav.quickSearch')}</DialogPrimitive.Description>
          <Command label={t('nav.quickSearch')} shouldFilter={false}>
            <div className="flex items-center gap-2.5 border-b border-border px-3.5">
              {searching ? <Loader2 className="h-4 w-4 shrink-0 animate-spin text-brand" aria-hidden /> : <Search className="h-4 w-4 shrink-0 text-ink-muted" aria-hidden />}
              <Command.Input ref={searchInputRef} value={query} onValueChange={setQuery} placeholder={t('nav.quickSearch')} className="h-11 w-full bg-transparent text-sm text-ink placeholder:text-ink-placeholder focus:outline-none" />
              {query && (
                <button type="button" onMouseDown={e => e.preventDefault()} onClick={() => { setQuery(''); searchInputRef.current?.focus(); }} title={t('a11y.clearSearch')} aria-label={t('a11y.clearSearch')} className="hit-target rounded p-1 text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink">
                  <X className="h-3.5 w-3.5" />
                </button>
              )}
              <kbd className="rounded border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-[10px] text-ink-muted">ESC</kbd>
            </div>
            <Command.List className="max-h-[min(22rem,58vh)] overflow-y-auto overscroll-contain p-2">
              {searchError && <div className="mb-1 rounded-lg border border-danger-border bg-danger-soft px-3 py-2 text-xs text-danger-ink">{searchError}</div>}
              {searching && results.length === 0 && (
                <div className="animate-delayed-reveal space-y-1.5 px-2 py-2" aria-busy="true"><Skeleton className="h-8 w-full rounded-lg" /><Skeleton className="h-8 w-5/6 rounded-lg" /></div>
              )}
              {!searching && results.length === 0 && filteredNavItems.length === 0 && filteredQuickActions.length === 0 && (
                <div className="space-y-4 px-3 py-6 text-center">
                  <div className="space-y-1">
                    <div className="text-sm font-medium text-ink">{t('nav.commandEmpty')}</div>
                    {query.trim() && (
                      <p className="mx-auto max-w-sm text-xs text-ink-muted">{t('nav.commandEmptyDesc', { query: query.trim() })}</p>
                    )}
                  </div>
                  {query.trim() && (
                    <div>
                      <Button size="xs" variant="secondary" onClick={() => setQuery('')}>
                        <X className="h-3 w-3" />{t('nav.commandClearQuery')}
                      </Button>
                    </div>
                  )}
                  <div className="border-t border-border pt-3 text-left">
                    <div className="mb-1.5 px-1 text-[11px] font-medium text-ink-muted">{t('nav.commandRescueTitle')}</div>
                    <div className="grid grid-cols-2 gap-1.5">
                      {rescueItems.map(item => (
                        <button
                          key={item.to}
                          type="button"
                          onMouseEnter={() => prefetchRoute(item.to)}
                          onClick={() => go(item.to)}
                          className="flex items-center justify-between gap-2 rounded-lg border border-border bg-surface-muted/45 px-2.5 py-2 text-xs font-medium text-ink transition-colors hover:border-border-strong hover:bg-surface-hover"
                        >
                          <span className="flex min-w-0 items-center gap-2"><span className="text-ink-muted">{item.icon}</span><span className="truncate">{item.label}</span></span>
                          {item.shortcut && <kbd className="shrink-0 rounded border border-border bg-surface px-1 py-0.5 font-mono text-[10px] text-ink-muted">{item.shortcut}</kbd>}
                        </button>
                      ))}
                    </div>
                  </div>
                </div>
              )}
              {results.length > 0 && (
                <Command.Group heading={t('common.search')} className={GROUP_CLS}>
                  {results.map(item => {
                    const primary = item.title || item.subtitle;
                    const secondary = item.title && item.subtitle ? item.subtitle : '';
                    const Icon = RESULT_ICON[item.type] ?? Wrench;
                    const typeKey = SEARCH_TYPE_KEY[item.type];
                    return (
                      <Command.Item key={`${item.type}-${item.id}`} value={`${item.type}-${item.id}-${primary}`} onMouseEnter={() => prefetchRoute(resultPath(item))} onSelect={() => go(resultPath(item))} className={ITEM_CLS}>
                        <div className="flex min-w-0 items-center gap-2">
                          <Icon className="h-3.5 w-3.5 shrink-0 text-ink-muted" />
                          <div className="min-w-0">
                            <div className="truncate font-medium">{primary}</div>
                            {secondary && <div className="truncate text-xs text-ink-muted">{secondary}</div>}
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          {item.status && <Badge size="sm" tone={statusTone(item.status)}>{formatStatus(item)}</Badge>}
                          <Badge size="sm" tone="neutral">{typeKey ? t(typeKey) : item.type}</Badge>
                        </div>
                      </Command.Item>
                    );
                  })}
                </Command.Group>
              )}
              {filteredQuickActions.length > 0 && (
                <Command.Group heading={t('nav.commandActions')} className={GROUP_CLS}>
                  {filteredQuickActions.map(act => (
                    <Command.Item key={act.id} value={`action-${act.id}`} onSelect={act.onSelect} className={ITEM_CLS}>
                      <span className="flex min-w-0 items-center gap-2.5">{act.icon}<span className="truncate">{act.label}</span></span>
                      {act.shortcut && <kbd className="shrink-0 rounded border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-[10px] text-ink-muted">{act.shortcut}</kbd>}
                    </Command.Item>
                  ))}
                </Command.Group>
              )}
              {filteredNavItems.length > 0 && (
                <Command.Group heading={t('nav.commandNavigate')} className={GROUP_CLS}>
                  {filteredNavItems.map(item => (
                    <Command.Item key={item.to} value={`nav-${item.to}`} onMouseEnter={() => prefetchRoute(item.to)} onSelect={() => go(item.to)} className={ITEM_CLS}>
                      <span className="flex min-w-0 items-center gap-2.5"><span className="text-ink-muted">{item.icon}</span><span className="truncate">{item.label}</span></span>
                      {item.shortcut && <kbd className="shrink-0 rounded border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-[10px] text-ink-muted">{item.shortcut}</kbd>}
                    </Command.Item>
                  ))}
                </Command.Group>
              )}
            </Command.List>
            <div className="flex items-center justify-between border-t border-border bg-surface-muted/40 px-3.5 py-2 text-[11px] text-ink-muted">
              <span>{t('nav.commandFooterHint')}</span>
              {results.length > 0 && <span className="font-mono tnum">{results.length}</span>}
            </div>
          </Command>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
