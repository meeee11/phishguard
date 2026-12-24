import { memo, useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { Activity, ArrowUp, Building2, Cpu, Globe, Lock, Pause, Play, Radio, Shield, Zap } from 'lucide-react';
import type {
  CampaignFunnel, WarRoomDepartmentRow, WarRoomFeedItem, WarRoomGeoRegion,
  WarRoomMetrics, WarRoomShield, WarRoomWaves,
} from '@/api/generated';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatNumber, formatRelativeTime } from '@/lib/format';
import { useVirtualWindow } from '@/lib/useVirtualWindow';
import { getEventFilterGroup, getEventMeta, startVisibleInterval, type FeedFilter } from './warRoomMeta';

type Severity = 'critical' | 'elevated' | 'info' | 'shield';
const TICKER_TONE: Record<Severity, { dot: string; cls: string }> = {
  critical: { dot: 'bg-rose-500', cls: 'border-rose-500/30 bg-rose-500/10 text-rose-200' },
  elevated: { dot: 'bg-amber-400', cls: 'border-amber-500/25 bg-amber-500/10 text-amber-200' },
  info: { dot: 'bg-sky-400', cls: 'border-sky-500/25 bg-sky-500/10 text-sky-200' },
  shield: { dot: 'bg-emerald-400', cls: 'border-emerald-500/25 bg-emerald-500/10 text-emerald-200' },
};

function VirtualScrollList<T>({
  items, estimateRowHeight, onMouseEnter, onMouseLeave, renderRow,
}: {
  items: T[]; estimateRowHeight: number; onMouseEnter?: () => void; onMouseLeave?: () => void;
  renderRow: (item: T, index: number) => ReactNode;
}) {
  const { containerRef, virtualized, startIndex, endIndex, topSpacerHeight, bottomSpacerHeight, onScroll } =
    useVirtualWindow<HTMLDivElement>({ itemCount: items.length, estimateRowHeight, overscan: 8, threshold: 60 });
  const slice = virtualized ? items.slice(startIndex, endIndex) : items;
  return (
    <div ref={containerRef} onScroll={virtualized ? onScroll : undefined} onMouseEnter={onMouseEnter} onMouseLeave={onMouseLeave} className="war-room-scroll min-h-0 flex-1 space-y-2 overflow-y-auto overscroll-contain pr-1">
      {topSpacerHeight > 0 && <span className="block" style={{ height: topSpacerHeight }} aria-hidden="true" />}
      {slice.map((item, i) => renderRow(item, startIndex + i))}
      {bottomSpacerHeight > 0 && <span className="block" style={{ height: bottomSpacerHeight }} aria-hidden="true" />}
    </div>
  );
}

export const LiveTelemetryTicker = memo(function LiveTelemetryTicker({
  departments, geoRegions, funnel, metrics, shield,
}: { departments: WarRoomDepartmentRow[]; geoRegions: WarRoomGeoRegion[]; funnel: CampaignFunnel; metrics: WarRoomMetrics; shield: WarRoomShield }) {
  const { t } = useT();
  const chips = useMemo(() => {
    const list: Array<{ id: string; severity: Severity; text: string }> = [];
    if (funnel.sent > 0) {
      list.push({
        id: 'funnel', severity: metrics.submit_rate >= 15 ? 'critical' : metrics.click_rate >= 20 ? 'elevated' : 'info',
        text: t('warRoom.tickerFunnelSummary', { sent: formatNumber(funnel.sent), open: metrics.open_rate.toFixed(1), click: metrics.click_rate.toFixed(1), submit: metrics.submit_rate.toFixed(1) }),
      });
    }
    for (const d of departments.slice(0, 3)) {
      if (d.click_rate <= 0 && d.submit_rate <= 0) continue;
      list.push({
        id: `dept-${d.org_unit_id || d.name}`, severity: d.submit_rate >= 15 || d.risk_score >= 45 ? 'critical' : 'elevated',
        text: t('warRoom.tickerDeptAlert', { dept: d.name, submit: d.submit_rate.toFixed(1), click: d.click_rate.toFixed(1) }),
      });
    }
    for (const g of geoRegions.slice(0, 3)) {
      list.push({
        id: `geo-${g.region}`, severity: g.submits > 0 ? 'critical' : 'info',
        text: t('warRoom.tickerGeoHotspot', { region: g.region, hits: formatNumber(g.hits), submits: formatNumber(g.submits) }),
      });
    }
    if (shield.total_shielded > 0) {
      list.push({
        id: 'shield', severity: 'shield',
        text: t('warRoom.tickerShieldSummary', { scanner: formatNumber(shield.scanner_filtered), dup: formatNumber(shield.duplicate_dropped), blocked: formatNumber(shield.blocked_email_dropped) }),
      });
    }
    return list.length > 0 ? list : [{ id: 'standby', severity: 'info' as const, text: t('warRoom.tickerStandby') }];
  }, [departments, geoRegions, funnel.sent, metrics, shield, t]);

  const track = (k: string, hidden: boolean) => (
    <div key={k} aria-hidden={hidden || undefined} className="flex shrink-0 items-center gap-3 pr-3">
      {chips.map(c => (
        <span key={`${k}-${c.id}`} className={cn('inline-flex shrink-0 items-center gap-1.5 rounded-xs border px-2 py-0.5 font-mono text-[10.5px] whitespace-nowrap tnum', TICKER_TONE[c.severity].cls)}>
          <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', TICKER_TONE[c.severity].dot)} />
          <span>{c.text}</span>
        </span>
      ))}
    </div>
  );

  return (
    <div className="war-room-ticker flex h-7 shrink-0 items-center overflow-hidden rounded-md px-2.5">
      <div className="mr-2.5 flex shrink-0 items-center gap-1.5 border-r border-sky-500/20 pr-2.5 font-mono text-[10px] font-bold tracking-wider text-sky-300">
        <span className="relative flex h-2 w-2"><span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-cyan-400 opacity-75" /><span className="relative inline-flex h-2 w-2 rounded-full bg-cyan-300" /></span>
        <Zap className="h-3 w-3 text-cyan-300" />
        <span>{t('warRoom.tickerBadge')}</span>
      </div>
      <div className="war-room-marquee-viewport min-w-0 flex-1 overflow-hidden">
        <div className="war-room-marquee-track" style={{ ['--wr-marquee-dur' as string]: `${Math.max(24, chips.length * 7)}s` }}>
          {track('a', false)}{track('b', true)}
        </div>
      </div>
    </div>
  );
});

const DepartmentLeaderboardRow = memo(function DepartmentLeaderboardRow({
  dept, idx, isSpotlight, isLiveHit,
}: { dept: WarRoomDepartmentRow; idx: number; isSpotlight: boolean; isLiveHit: boolean }) {
  const { t } = useT();
  const isCritical = dept.submit_rate >= 20 || dept.risk_score >= 45;
  const isElevated = !isCritical && (dept.submit_rate > 0 || dept.click_rate >= 20);
  return (
    <div className={cn('relative overflow-hidden rounded-md border bg-slate-950/65 px-3 py-2 transition-[border-color,background-color] duration-500', isLiveHit ? 'war-room-fresh border-sky-400/75 bg-sky-500/15' : isSpotlight ? 'war-room-spotlight border-sky-400/50 bg-slate-900/80' : isCritical ? 'border-rose-500/30 hover:border-rose-500/55' : isElevated ? 'border-amber-500/25 hover:border-amber-500/45' : 'border-sky-500/15 hover:border-sky-500/30')}>
      <span className={cn('absolute inset-y-0 left-0 w-[2.5px] transition-opacity', isCritical ? 'bg-rose-500' : isElevated ? 'bg-amber-400' : 'bg-sky-500/55')} aria-hidden />
      <div className="flex items-center justify-between gap-2 pl-1">
        <div className="flex min-w-0 items-center gap-2">
          <span className={cn('relative flex h-5 w-6 shrink-0 items-center justify-center rounded-xs font-mono text-[10px] font-bold tnum', idx === 0 && isCritical ? 'bg-rose-500/20 text-rose-300 ring-1 ring-rose-500/45' : idx < 3 ? 'bg-amber-500/15 text-amber-300 ring-1 ring-amber-500/35' : 'bg-slate-900 text-slate-400 ring-1 ring-slate-800')}>
            {String(idx + 1).padStart(2, '0')}
            {isCritical && idx < 2 && <span className="absolute -top-0.5 -right-0.5 h-1.5 w-1.5 animate-ping rounded-full bg-rose-400" aria-hidden="true" />}
          </span>
          <div className="flex min-w-0 items-center gap-1.5">
            <Building2 className="h-3 w-3 shrink-0 text-slate-500" />
            <span className="truncate text-xs font-semibold text-slate-100" title={dept.path || dept.name}>{dept.name}</span>
            <span className="shrink-0 font-mono text-[10px] text-slate-500 tnum">{t('warRoom.deptTargets', { count: dept.targets })}</span>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-2 font-mono text-[10.5px] tnum">
          <span className="text-amber-300/95">{t('warRoom.deptClickLabel')} {dept.click_rate.toFixed(1)}%</span>
          <span className={cn('rounded-xs px-1.5 py-0.5 font-semibold', isCritical ? 'bg-rose-500/20 text-rose-200' : isElevated ? 'bg-amber-500/15 text-amber-200' : 'bg-emerald-500/15 text-emerald-300')}>
            {t('warRoom.deptSubmitLabel')} {dept.submit_rate.toFixed(1)}%
          </span>
        </div>
      </div>
      <div className="relative mt-2 ml-1 h-1.5 overflow-hidden rounded-xs bg-slate-900">
        <div className="absolute inset-0 origin-left bg-amber-400/80 transition-transform duration-700 ease-out" style={{ transform: `scaleX(${Math.min(100, Math.max(0, dept.click_rate)) / 100})` }} />
        <div className="absolute inset-0 origin-left bg-rose-500 transition-transform duration-700 ease-out" style={{ transform: `scaleX(${Math.min(100, Math.max(0, dept.submit_rate)) / 100})` }} />
      </div>
    </div>
  );
});

const EMPTY_SET: ReadonlySet<string> = new Set();

export const DepartmentLeaderboard = memo(function DepartmentLeaderboard({
  rows, highlightedDepts = EMPTY_SET, motionPaused = false,
}: { rows: WarRoomDepartmentRow[]; highlightedDepts?: ReadonlySet<string>; motionPaused?: boolean }) {
  const { t } = useT();
  const [hovered, setHovered] = useState(false);
  const [spotlightIdx, setSpotlightIdx] = useState(0);
  const cycleCount = Math.min(5, rows.length);

  useEffect(() => {
    if (motionPaused || hovered || cycleCount <= 1) return;
    return startVisibleInterval(() => setSpotlightIdx(p => (p + 1) % cycleCount), 4200);
  }, [motionPaused, hovered, cycleCount]);

  if (rows.length === 0) {
    return <div className="flex h-full min-h-[120px] items-center justify-center px-3 text-center text-xs text-slate-500">{t('warRoom.deptEmpty')}</div>;
  }
  const activeSpotlight = !hovered && !motionPaused && cycleCount > 1 ? spotlightIdx % cycleCount : -1;

  return (
    <VirtualScrollList
      items={rows}
      estimateRowHeight={62}
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      renderRow={(dept, idx) => (
        <DepartmentLeaderboardRow key={dept.org_unit_id || `${dept.name}-${idx}`} dept={dept} idx={idx} isSpotlight={idx === activeSpotlight} isLiveHit={highlightedDepts.has(dept.name)} />
      )}
    />
  );
});

const GeoVectorArcStrip = memo(function GeoVectorArcStrip({ regions }: { regions: WarRoomGeoRegion[] }) {
  const { t } = useT();
  const nodes = useMemo(() => {
    const top = regions.slice(0, 5);
    return top.map((r, i) => {
      const sx = 24 + (top.length === 1 ? 0.5 : i / (top.length - 1)) * 232, sy = 10 + (i % 2 === 0 ? 0 : 7);
      return {
        key: r.region, sx, sy, critical: r.submits > 0, delay: `${(i * 0.28).toFixed(2)}s`,
        path: `M ${sx.toFixed(1)} ${sy.toFixed(1)} Q ${((sx + 140) / 2).toFixed(1)} ${(Math.min(sy, 40) - 10).toFixed(1)}, 140 40`,
        color: r.submits > 0 ? 'var(--wr-rose-strong)' : 'var(--wr-cyan)',
      };
    });
  }, [regions]);

  if (nodes.length === 0) return null;
  return (
    <div className="relative mb-2 overflow-hidden rounded-md border border-sky-500/15 bg-slate-950/75 px-2 pt-1 pb-0.5">
      <div className="flex items-center justify-between font-mono text-[8.5px] tracking-widest text-sky-400/75">
        <span>{t('warRoom.geoVectorsLabel')}</span>
        <span className="inline-flex items-center gap-1 text-emerald-300/80"><span className="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-400" />{nodes.length}</span>
      </div>
      <svg viewBox="0 0 280 46" className="h-[38px] w-full overflow-visible" aria-hidden="true">
        <line x1="12" y1="40" x2="268" y2="40" stroke="var(--wr-grid)" strokeWidth="1" strokeDasharray="2 4" />
        {nodes.map(n => (
          <g key={n.key}>
            <path d={n.path} fill="none" stroke="var(--wr-track)" strokeWidth="1.2" />
            <path d={n.path} fill="none" stroke={n.color} strokeWidth={n.critical ? '1.7' : '1.3'} strokeDasharray="4 5" strokeOpacity="0.85" />
            <circle cx={n.sx} cy={n.sy} r="4.2" fill={n.color} opacity="0.26" className="war-room-blip-pulse" style={{ animationDelay: n.delay }} />
            <circle cx={n.sx} cy={n.sy} r="2" fill={n.color} />
          </g>
        ))}
        <circle cx="140" cy="40" r="8" fill="var(--wr-sky)" opacity="0.2" className="war-room-blip-pulse" />
        <circle cx="140" cy="40" r="3.4" fill="var(--wr-cyan)" />
      </svg>
    </div>
  );
});

export const GeoHotspotsPanel = memo(function GeoHotspotsPanel({
  regions, geoipInstalled, intranetZoneCount = 0,
}: { regions: WarRoomGeoRegion[]; geoipInstalled: boolean; intranetZoneCount?: number }) {
  const { t } = useT();
  const maxHits = useMemo(() => Math.max(1, ...regions.map(r => r.hits)), [regions]);

  return (
    <div className="space-y-1.5">
      {!geoipInstalled && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-sky-500/25 bg-sky-500/10 px-2.5 py-1.5 text-[10.5px] text-sky-200">
          <span>{intranetZoneCount > 0 ? t('warRoom.geoZonesActiveHint', { count: intranetZoneCount }) : t('warRoom.geoInstallHint')}</span>
          <Link to="/settings?tab=network" className="font-semibold text-sky-300 underline-offset-2 hover:underline">{t('warRoom.geoInstallLink')}</Link>
        </div>
      )}
      {regions.length === 0 ? (
        <div className="flex h-16 items-center justify-center text-xs text-slate-500">{t('warRoom.geoEmpty')}</div>
      ) : (
        <>
          <GeoVectorArcStrip regions={regions} />
          <div className="space-y-1.5">
            {regions.slice(0, 4).map(r => (
              <div key={r.region} className="space-y-1">
                <div className="flex items-center justify-between gap-2 text-[11px]">
                  <span className="flex min-w-0 items-center gap-1.5 text-slate-200">
                    <span className="relative flex h-3 w-3 shrink-0 items-center justify-center">
                      {r.submits > 0 && <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-rose-400/50" />}
                      {r.is_zone
                        ? <Building2 className={cn('relative h-3 w-3 shrink-0', r.submits > 0 ? 'text-rose-400' : 'text-cyan-300')} />
                        : <Globe className={cn('relative h-3 w-3 shrink-0', r.submits > 0 ? 'text-rose-400' : r.is_private ? 'text-sky-400' : 'text-emerald-400')} />}
                    </span>
                    <span className="truncate font-medium" title={r.region}>{r.region}</span>
                  </span>
                  <div className="flex shrink-0 items-center gap-1.5 font-mono text-[10px] tnum">
                    {r.submits > 0 && <span className="rounded-xs bg-rose-500/20 px-1.5 py-0.5 text-[9.5px] font-semibold text-rose-200">{t('warRoom.geoSubmits', { count: r.submits })}</span>}
                    <span className="text-slate-300">{formatNumber(r.hits)}</span>
                  </div>
                </div>
                <div className="h-1.5 overflow-hidden rounded-xs bg-slate-900">
                  <div className={cn('h-full w-full origin-left transition-transform duration-700 ease-out', r.submits > 0 ? 'bg-gradient-to-r from-amber-400 to-rose-500' : 'bg-gradient-to-r from-sky-500 to-cyan-300')} style={{ transform: `scaleX(${Math.max(8, Math.round((r.hits / maxHits) * 100)) / 100})` }} />
                </div>
              </div>
            ))}
          </div>
        </>
      )}
    </div>
  );
});

function maskFeedDetail(detail: string): string {
  if (!detail) return '';
  const qIdx = detail.indexOf('?');
  if (qIdx >= 0) return `${detail.slice(0, qIdx)}?[…]`;
  const hIdx = detail.indexOf('#');
  if (hIdx >= 0) return `${detail.slice(0, hIdx)}#[…]`;
  return detail;
}

const LiveEventFeedCard = memo(function LiveEventFeedCard({
  item, isFresh, privacyMasked, nowMs,
}: { item: WarRoomFeedItem; isFresh: boolean; privacyMasked: boolean; nowMs: number }) {
  const { t, locale } = useT();
  const st = getEventMeta(item.event_type);
  const Icon = st.icon;
  const ipText = privacyMasked ? item.ip_masked : item.ip;
  const detailText = privacyMasked ? maskFeedDetail(item.detail ?? '') : (item.detail ?? '');

  return (
    <div className={cn('relative overflow-hidden rounded-md border px-3 py-2 transition-[border-color,background-color] duration-500', isFresh ? 'war-room-fresh border-sky-400/70 bg-sky-500/15' : st.critical ? 'border-rose-500/25 bg-slate-950/70 hover:border-rose-400/45' : 'border-sky-500/15 bg-slate-950/60 hover:border-sky-500/35')}>
      <span className={cn('absolute inset-y-0 left-0 w-[3px]', st.bar, st.critical && 'animate-pulse')} aria-hidden />
      <div className="flex items-start justify-between gap-2 pl-1">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className={cn('inline-flex items-center gap-1 rounded-xs border px-1.5 py-0.5 text-[10px] font-semibold', st.badge)}>
              <Icon className="h-2.5 w-2.5 shrink-0" />{t(st.labelKey)}
            </span>
            {item.scanner_suspected && <span className="rounded-xs bg-slate-800 px-1.5 py-0.5 text-[9.5px] text-slate-400">{t('warRoom.scannerTag')}</span>}
          </div>
          <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs">
            <span className="font-mono font-semibold text-slate-100">{privacyMasked ? item.target_masked : item.target_label}</span>
            {item.department && <span className="truncate text-[10.5px] text-slate-400">{item.department}</span>}
          </div>
          {detailText && <div className="mt-0.5 truncate font-mono text-[10.5px] text-amber-200/85" title={detailText}>{detailText}</div>}
          <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 font-mono text-[10px] text-slate-400">
            {item.location && <span className="text-sky-300/90">{item.location}</span>}
            {ipText && <span className="text-slate-500">{ipText}</span>}
            {(item.os || item.browser) && item.os !== 'Unknown' && (
              <span className="text-slate-500">{item.os}{item.browser && item.browser !== 'Unknown' ? ` · ${item.browser}` : ''}</span>
            )}
          </div>
        </div>
        <span className="shrink-0 font-mono text-[10px] text-slate-500 tnum" title={item.created_at ? formatDateTime(item.created_at, true) : undefined}>
          {item.created_at ? formatRelativeTime(item.created_at, locale, nowMs) : '—'}
        </span>
      </div>
    </div>
  );
});

const FILTER_DEFS: ReadonlyArray<{ id: FeedFilter; labelKey: 'warRoom.feedFilterAll' | 'warRoom.feedFilterSubmit' | 'warRoom.feedFilterClick' | 'warRoom.feedFilterOpen' }> = [
  { id: 'all', labelKey: 'warRoom.feedFilterAll' },
  { id: 'submit', labelKey: 'warRoom.feedFilterSubmit' },
  { id: 'click', labelKey: 'warRoom.feedFilterClick' },
  { id: 'open', labelKey: 'warRoom.feedFilterOpen' },
];

export const LiveEventFeed = memo(function LiveEventFeed({
  items, privacyMasked, freshIds, campaignId = '',
}: { items: WarRoomFeedItem[]; privacyMasked: boolean; freshIds: ReadonlySet<string>; campaignId?: string }) {
  const { t } = useT();
  const [filter, setFilter] = useState<FeedFilter>('all');
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [manualFrozen, setManualFrozen] = useState(false);
  const [hoverPaused, setHoverPaused] = useState(false);
  const [snapshot, setSnapshot] = useState<WarRoomFeedItem[]>(items);

  useEffect(() => startVisibleInterval(() => setNowMs(Date.now()), 15_000), []);
  useEffect(() => {
    setManualFrozen(false);
    setHoverPaused(false);
  }, [campaignId]);

  const isFrozen = manualFrozen || hoverPaused;
  const displayedItems = isFrozen ? snapshot : items;

  const snapshotIds = useMemo(() => new Set(snapshot.map(it => it.id)), [snapshot]);
  const bufferedNewCount = useMemo(
    () => (isFrozen ? items.filter(it => !snapshotIds.has(it.id)).length : 0),
    [isFrozen, items, snapshotIds],
  );

  const toggleManualFreeze = useCallback(() => {
    if (manualFrozen) {
      setManualFrozen(false);
      setSnapshot(items);
    } else {
      setSnapshot(items);
      setManualFrozen(true);
    }
  }, [manualFrozen, items]);

  const flushAndResume = useCallback(() => {
    setSnapshot(items);
    setManualFrozen(false);
  }, [items]);

  const handleMouseEnter = useCallback(() => {
    if (!manualFrozen && !hoverPaused) setSnapshot(items);
    setHoverPaused(true);
  }, [manualFrozen, hoverPaused, items]);

  const handleMouseLeave = useCallback(() => {
    setHoverPaused(false);
  }, []);

  const counts = useMemo(() => {
    const acc = { all: displayedItems.length, submit: 0, click: 0, open: 0 };
    for (const it of displayedItems) { const g = getEventFilterGroup(it.event_type); if (g) acc[g]++; }
    return acc;
  }, [displayedItems]);

  const filtered = useMemo(
    () => (filter === 'all' ? displayedItems : displayedItems.filter(it => getEventFilterGroup(it.event_type) === filter)),
    [displayedItems, filter],
  );

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="mb-2 flex items-center gap-1.5">
        <div className="grid min-w-0 flex-1 grid-cols-4 gap-1 rounded-md border border-sky-500/15 bg-slate-950/75 p-1">
          {FILTER_DEFS.map(tab => {
            const label = t(tab.labelKey), count = counts[tab.id];
            return (
              <button key={tab.id} type="button" aria-pressed={filter === tab.id} onClick={() => setFilter(tab.id)} aria-label={label} className={cn('flex items-center justify-center gap-1 rounded-xs px-1.5 py-1 text-[11px] font-medium transition-colors', filter === tab.id ? 'bg-sky-500/20 text-sky-200 ring-1 ring-sky-400/40' : 'text-slate-400 hover:text-slate-200')}>
                <span>{label}</span>
                {count > 0 && <span className="font-mono text-[9.5px] opacity-75 tnum">{count}</span>}
              </button>
            );
          })}
        </div>
        <button
          type="button"
          aria-pressed={manualFrozen}
          title={manualFrozen ? t('warRoom.feedResume') : t('warRoom.feedFreeze')}
          aria-label={manualFrozen ? t('warRoom.feedResume') : t('warRoom.feedFreeze')}
          onClick={toggleManualFreeze}
          className={cn(
            'inline-flex h-[32px] shrink-0 items-center gap-1 rounded-md border px-2 font-mono text-[10px] font-medium transition-colors',
            manualFrozen
              ? 'border-amber-400/55 bg-amber-500/15 text-amber-200 hover:bg-amber-500/25'
              : 'border-sky-500/20 bg-slate-950/75 text-slate-400 hover:border-sky-400/45 hover:text-slate-200',
          )}
        >
          {manualFrozen ? <Play className="h-3 w-3" /> : <Pause className="h-3 w-3" />}
        </button>
      </div>

      {manualFrozen && (
        <div className="mb-2 flex items-center justify-between gap-2 rounded-md border border-amber-500/35 bg-amber-500/10 px-2.5 py-1 font-mono text-[10px] text-amber-200">
          <span className="inline-flex items-center gap-1.5">
            <Lock className="h-3 w-3 shrink-0 text-amber-300" aria-hidden />
            <span>{t('warRoom.feedFrozen')}</span>
          </span>
          <button
            type="button"
            onClick={flushAndResume}
            className="inline-flex items-center gap-1 rounded bg-amber-500/20 px-1.5 py-0.5 font-semibold text-amber-100 transition-colors hover:bg-amber-500/35"
          >
            {bufferedNewCount > 0 ? (
              <>
                <ArrowUp className="h-2.5 w-2.5" aria-hidden />
                <span>{t('warRoom.feedNewCount', { count: bufferedNewCount })}</span>
              </>
            ) : (
              <span>{t('warRoom.feedResume')}</span>
            )}
          </button>
        </div>
      )}

      <div className="relative flex min-h-0 flex-1 flex-col">
        {!manualFrozen && bufferedNewCount > 0 && (
          <div className="pointer-events-none absolute inset-x-0 top-1.5 z-10 flex justify-center">
            <button
              type="button"
              onClick={flushAndResume}
              className="pointer-events-auto inline-flex items-center gap-1 rounded-full border border-cyan-400/60 bg-slate-950/95 px-2.5 py-1 font-mono text-[10.5px] font-semibold text-cyan-200 shadow-lg backdrop-blur-sm transition-colors hover:border-cyan-300 hover:bg-cyan-500/20 hover:text-white tnum"
            >
              <ArrowUp className="h-3 w-3" aria-hidden />
              <span>{t('warRoom.feedNewCount', { count: bufferedNewCount })}</span>
            </button>
          </div>
        )}

        {filtered.length === 0 ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-2 px-4 text-center text-xs leading-relaxed text-slate-500">
            <Activity className="h-5 w-5 animate-pulse text-sky-500/50" />
            <span>{t('warRoom.feedEmpty')}</span>
          </div>
        ) : (
          <VirtualScrollList
            items={filtered}
            estimateRowHeight={82}
            onMouseEnter={handleMouseEnter}
            onMouseLeave={handleMouseLeave}
            renderRow={item => <LiveEventFeedCard key={item.id} item={item} isFresh={freshIds.has(item.id)} privacyMasked={privacyMasked} nowMs={nowMs} />}
          />
        )}
      </div>
    </div>
  );
});

export const WavePipelineStrip = memo(function WavePipelineStrip({ waves, shield }: { waves: WarRoomWaves; shield: WarRoomShield }) {
  const { t } = useT();
  const completedRatio = Math.min(100, Math.round((waves.succeeded_jobs / Math.max(1, waves.total_jobs)) * 100));

  return (
    <footer className="war-room-hud flex shrink-0 flex-wrap items-center justify-between gap-2.5 rounded-lg px-4 py-1.5 text-xs">
      <div className="flex flex-wrap items-center gap-2">
        <span className="inline-flex items-center gap-1.5 font-mono text-[11px] font-semibold tracking-wider text-sky-300">
          <Radio className={cn('h-3.5 w-3.5 text-sky-400', waves.running_jobs > 0 && 'animate-pulse')} />
          {t('warRoom.wavesTitle')}
        </span>
        <span className="h-3.5 w-px bg-sky-500/20" aria-hidden />
        {waves.running_jobs > 0 && (
          <span className="war-room-bar-shimmer inline-flex items-center gap-1 rounded-xs border border-sky-400/45 bg-sky-500/20 px-2 py-0.5 font-mono text-[10.5px] text-sky-100 tnum">
            <span className="h-1.5 w-1.5 animate-ping rounded-full bg-cyan-300" />
            {t('warRoom.wavesRunning', { count: waves.running_jobs })}
          </span>
        )}
        <span className="rounded-xs border border-slate-800 bg-slate-900/90 px-2 py-0.5 font-mono text-[10.5px] text-slate-300 tnum">{t('warRoom.wavesPending', { count: waves.pending_jobs })}</span>
        <span className="rounded-xs border border-emerald-500/25 bg-emerald-500/10 px-2 py-0.5 font-mono text-[10.5px] text-emerald-300 tnum">{t('warRoom.wavesDone', { count: waves.succeeded_jobs })}</span>
        {waves.failed_jobs > 0 && <span className="rounded-xs border border-rose-500/30 bg-rose-500/15 px-2 py-0.5 font-mono text-[10.5px] text-rose-300 tnum">{t('warRoom.wavesFailed', { count: waves.failed_jobs })}</span>}
        {waves.total_jobs > 0 && (
          <div className="hidden h-1.5 w-16 overflow-hidden rounded-full bg-slate-900 sm:block" aria-hidden="true">
            <div className="h-full w-full origin-left rounded-full bg-gradient-to-r from-sky-500 to-emerald-400 transition-transform duration-700 ease-out" style={{ transform: `scaleX(${Math.max(waves.running_jobs > 0 ? 15 : 0, completedRatio) / 100})` }} />
          </div>
        )}
        {waves.next_run_at && <span className="font-mono text-[10.5px] text-amber-300/90 tnum">{t('warRoom.wavesNext', { time: formatDateTime(waves.next_run_at) })}</span>}
      </div>

      <div className="flex flex-wrap items-center gap-2 font-mono text-[10.5px] text-slate-400 tnum">
        <span className="inline-flex items-center gap-1 text-emerald-300">
          <Shield className={cn('h-3.5 w-3.5', shield.total_shielded > 0 && 'animate-pulse')} />
          {t('warRoom.shieldScanner', { count: shield.scanner_filtered })}
        </span>
        <span className="text-slate-700">/</span>
        <span>{t('warRoom.shieldDuplicate', { count: shield.duplicate_dropped })}</span>
        <span className="text-slate-700">/</span>
        <span>{t('warRoom.shieldBlocked', { count: shield.blocked_email_dropped })}</span>
        <span className="hidden items-center gap-1 border-l border-sky-500/15 pl-2.5 text-slate-500 xl:inline-flex">
          <Cpu className="h-3 w-3 text-sky-500/70" />{t('warRoom.shortcutsHint')}
        </span>
      </div>
    </footer>
  );
});
