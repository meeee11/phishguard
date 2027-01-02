import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Activity, ArrowLeft, ChevronDown, Clock, Eye, EyeOff, KeyRound, MailOpen, Maximize2, Minimize2,
  MousePointerClick, Pause, Play, Radio, RefreshCw, Send, ShieldAlert, ShieldCheck, Terminal, Volume2, VolumeX, Zap,
} from 'lucide-react';
import { getCampaignWarRoom, listCampaigns } from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import type { WarRoomFeedItem } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { KpiSparkline } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { formatDateTime, formatDurationSeconds, formatNumber, formatRelativeTime, formatUtc8Clock } from '@/lib/format';
import { campaignTopic, useLiveInvalidation } from '@/lib/sse';
import { campaignStatusKey } from '@/modules/campaigns/statusMeta';
import { WarRoomAmbientField, type WarRoomPosture } from './WarRoomAmbientField';
import { ConversionFunnelViz, DeviceDonutRing, PulseAreaChart, RiskGaugeArc, type FunnelStage, type RadarBlip } from './WarRoomCharts';
import { DepartmentLeaderboard, GeoHotspotsPanel, LiveEventFeed, LiveTelemetryTicker, WavePipelineStrip } from './WarRoomPanels';
import { DEFAULT_STATUS_PILL, PULSE_SERIES_LEGEND, STATUS_PILL_CLASSES, getEventMeta, playTacticalChime, startVisibleInterval } from './warRoomMeta';
import './warroom.css';

const MAX_SEEN_FEED_IDS = 500;
const EMPTY_KPI_FLASH = { sent: false, opened: false, clicked: false, submitted: false, shieldOrPayload: false };
const EMPTY_STR_SET: Set<string> = new Set();
type KpiKey = keyof typeof EMPTY_KPI_FLASH;
interface LiveIncidentNotice { id: string; eventType: string; department: string; location: string; critical: boolean }
interface WarRoomLiveFx {
  livePulseFlash: boolean;
  burstSeq: number;
  freshIds: Set<string>;
  activeStageKey: string | null;
  highlightedDepts: Set<string>;
  liveIncident: LiveIncidentNotice | null;
  kpiFlash: Record<KpiKey, boolean>;
}
const INITIAL_LIVE_FX: WarRoomLiveFx = {
  livePulseFlash: false,
  burstSeq: 0,
  freshIds: EMPTY_STR_SET,
  activeStageKey: null,
  highlightedDepts: EMPTY_STR_SET,
  liveIncident: null,
  kpiFlash: EMPTY_KPI_FLASH,
};

/**
 * Zero-re-render DOM-ref tween counter: mutates textContent directly inside rAF
 * so 60/120Hz number rollups never trigger React reconciliation.
 */
const AnimatedNumber = memo(function AnimatedNumber({
  value, decimals = 0, format,
}: { value: number; decimals?: number; format: (n: number) => string }) {
  const spanRef = useRef<HTMLSpanElement>(null);
  const currentRef = useRef(value);
  const formatRef = useRef(format);
  useEffect(() => { formatRef.current = format; }, [format]);

  useEffect(() => {
    const el = spanRef.current;
    const from = currentRef.current;
    const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    if (!el || from === value || reduced || document.hidden) {
      currentRef.current = value;
      if (el) el.textContent = formatRef.current(value);
      return;
    }
    const start = performance.now(), factor = 10 ** decimals;
    let rafId = 0;
    const step = (now: number) => {
      if (document.hidden) {
        currentRef.current = value;
        el.textContent = formatRef.current(value);
        return;
      }
      const p = Math.min(1, (now - start) / 520);
      const val = p < 1 ? Math.round((from + (value - from) * (1 - (1 - p) ** 3)) * factor) / factor : value;
      currentRef.current = val;
      el.textContent = formatRef.current(val);
      if (p < 1) rafId = requestAnimationFrame(step);
    };
    rafId = requestAnimationFrame(step);
    return () => cancelAnimationFrame(rafId);
  }, [value, decimals]);

  return <span ref={spanRef}>{format(value)}</span>;
});

const formatRatePct = (n: number) => `${n.toFixed(1)}%`;
const AnimatedCount = memo(({ value }: { value: number }) => <AnimatedNumber value={value} format={formatNumber} />);
const AnimatedRate = memo(({ value }: { value: number }) => <AnimatedNumber value={value} decimals={1} format={formatRatePct} />);

const AnimatedDeliveryProgress = memo(function AnimatedDeliveryProgress({ value }: { value: number }) {
  const clamped = Math.min(100, Math.max(0, value));
  return (
    <>
      <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-slate-900">
        <div className={cn('h-full w-full origin-left rounded-full bg-gradient-to-r from-sky-500 to-cyan-300 transition-transform duration-700 ease-out', clamped > 0 && 'war-room-bar-shimmer')} style={{ transform: `scaleX(${clamped / 100})` }} />
      </div>
      <span className="font-mono text-[10.5px] font-semibold text-sky-300 tnum"><AnimatedRate value={value} /></span>
    </>
  );
});

const SignalEqualizer = memo(function SignalEqualizer({ toneClass }: { toneClass: string }) {
  return (
    <span className="inline-flex h-2.5 items-end gap-[1.5px]" aria-hidden="true">
      {['', 'war-room-eq-bar-2', 'war-room-eq-bar-3', 'war-room-eq-bar-4'].map((cls, i) => (
        <span key={i} className={cn('war-room-eq-bar h-full w-[2px] rounded-xs', cls, toneClass)} />
      ))}
    </span>
  );
});

const WarRoomClock = memo(function WarRoomClock() {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => startVisibleInterval(() => setNow(new Date()), 1000), []);
  const { dateStr, timeStr } = formatUtc8Clock(now);
  return (
    <div className="hidden items-baseline gap-2 rounded-md border border-sky-500/20 bg-slate-950/85 px-3 py-1 font-mono sm:flex tnum">
      <span className="text-[10px] text-slate-500">{dateStr}</span>
      <span className="war-room-clock-glow text-base font-bold tracking-wider text-sky-100">{timeStr}</span>
      <span className="text-[9px] tracking-wider text-sky-400/70">UTC+8</span>
    </div>
  );
});

const WarRoomElapsed = memo(function WarRoomElapsed({ startedAt, running }: { startedAt: number | null; running: boolean }) {
  const { t, locale } = useT();
  const [nowMs, setNowMs] = useState(() => Date.now());
  useEffect(() => {
    if (!running || !startedAt) return;
    return startVisibleInterval(() => setNowMs(Date.now()), 1000);
  }, [running, startedAt]);
  const sec = running && startedAt ? Math.max(0, Math.floor((nowMs - startedAt) / 1000)) : 0;
  if (sec <= 0) return null;
  return (
    <span className="hidden items-center gap-1 font-mono text-[11px] text-slate-400 2xl:inline-flex tnum">
      <Clock className="h-3 w-3 text-sky-400/70" />
      {t('warRoom.elapsed', { duration: formatDurationSeconds(sec, locale) })}
    </span>
  );
});

const LastSyncedReadout = memo(function LastSyncedReadout({ updatedAt }: { updatedAt: number }) {
  const { t, locale } = useT();
  const [nowMs, setNowMs] = useState(() => Date.now());
  useEffect(() => {
    if (updatedAt <= 0) return;
    setNowMs(Date.now());
    return startVisibleInterval(() => setNowMs(Date.now()), 5000);
  }, [updatedAt]);
  if (updatedAt <= 0) return null;
  const sec = Math.max(0, Math.floor((nowMs - updatedAt) / 1000));
  const label = sec < 60 ? formatDurationSeconds(sec, locale) : formatRelativeTime(updatedAt, locale, nowMs);
  return (
    <span className="hidden border-l border-current/25 pl-1.5 text-[10px] opacity-80 tnum 2xl:inline">
      {t('warRoom.lastSynced', { time: label })}
    </span>
  );
});

function PanelHeader({ index, title, badge, right }: { index: string; title: string; badge?: ReactNode; right?: ReactNode }) {
  return (
    <div className="mb-2 flex shrink-0 items-center justify-between gap-2 border-b border-sky-500/15 pb-1.5">
      <div className="flex min-w-0 items-center gap-2">
        <span className="font-mono text-[10px] font-bold tracking-[0.14em] text-sky-400/80">{index} //</span>
        <h2 className="truncate text-xs font-semibold tracking-wide text-slate-100">{title}</h2>
        {badge}
      </div>
      {right && <div className="shrink-0">{right}</div>}
    </div>
  );
}

function KpiSlot({
  label, labelClass, icon, sweepClass, sweepDelay, flash, className, children, footer,
}: {
  label: string; labelClass?: string; icon: ReactNode; sweepClass: string; sweepDelay?: string;
  flash: boolean; className?: string; children: ReactNode; footer: ReactNode;
}) {
  return (
    <div className={cn('relative flex flex-col justify-between overflow-hidden px-4 py-2', className, flash && 'war-room-kpi-flash')}>
      <span className={cn('pointer-events-none absolute inset-x-4 top-0 overflow-hidden bg-gradient-to-r from-transparent to-transparent', sweepClass)} aria-hidden>
        <span className="war-room-kpi-sweep block h-full w-1/3" style={sweepDelay ? { animationDelay: sweepDelay } : undefined} />
      </span>
      <div className="flex items-center justify-between text-[11px] font-medium text-slate-400">
        <span className={labelClass}>{label}</span>
        {icon}
      </div>
      {children}
      {footer}
    </div>
  );
}

function RateSparkBody({ rate, count, valueClass, countClass = 'text-slate-400', sparkValues, colorVar }: {
  rate: number; count: number; valueClass: string; countClass?: string; sparkValues: number[]; colorVar: string;
}) {
  return (
    <div className="mt-0.5 flex items-end justify-between gap-2">
      <div className="flex items-baseline gap-1.5 font-mono tnum">
        <span className={cn('text-3xl font-bold tracking-tight 2xl:text-4xl', valueClass)}><AnimatedRate value={rate} /></span>
        <span className={cn('text-xs', countClass)}>({formatNumber(count)})</span>
      </div>
      <KpiSparkline values={sparkValues} colorVar={colorVar} variant="pulse" />
    </div>
  );
}

function HeaderIconBtn({ title, ariaLabel, ariaPressed, onClick, className, children }: {
  title: string; ariaLabel?: string; ariaPressed?: boolean; onClick: () => void; className?: string; children: ReactNode;
}) {
  return (
    <button
      type="button" title={title} aria-label={ariaLabel ?? title} aria-pressed={ariaPressed} onClick={onClick}
      className={cn('inline-flex h-7 w-7 items-center justify-center rounded-md border transition-colors', className ?? 'border-sky-500/20 bg-slate-950/85 text-slate-300 hover:border-sky-400/45 hover:text-white')}
    >{children}</button>
  );
}

export function WarRoomPage() {
  const { id: paramId } = useParams<{ id?: string }>();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { t, locale } = useT();

  const [privacyMasked, setPrivacyMasked] = useState(true);
  const [soundEnabled, setSoundEnabled] = useState(false);
  const soundEnabledRef = useRef(soundEnabled);
  useEffect(() => { soundEnabledRef.current = soundEnabled; }, [soundEnabled]);
  const [motionPaused, setMotionPaused] = useState(false);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [liveFx, setLiveFx] = useState<WarRoomLiveFx>(INITIAL_LIVE_FX);
  const [visibleSeries, setVisibleSeries] = useState({ open: true, click: true, submit: true });
  const toggleVisibleSeries = useCallback((key: 'open' | 'click' | 'submit') => {
    setVisibleSeries(prev => {
      if (prev[key] && Number(prev.open) + Number(prev.click) + Number(prev.submit) <= 1) return prev;
      return { ...prev, [key]: !prev[key] };
    });
  }, []);
  const { livePulseFlash, burstSeq, freshIds, activeStageKey, highlightedDepts, liveIncident, kpiFlash } = liveFx;

  useEffect(() => {
    const prevTitle = document.title;
    document.title = `${t('warRoom.title')} · ${t('app.name')}`;
    return () => { document.title = prevTitle; };
  }, [t]);

  const seenFeedIdsRef = useRef<Set<string>>(new Set());
  const prevSubmittedRef = useRef<number | null>(null);
  const prevKpiRef = useRef<Record<KpiKey, number> | null>(null);
  const prevCampaignIdRef = useRef('');
  const timersRef = useRef<{ pulse: number | null; incident: number | null; kpi: number | null; clear: number | null }>({ pulse: null, incident: null, kpi: null, clear: null });

  const campaignsQuery = useQuery({ queryKey: queryKeys.campaigns.warRoomList, queryFn: () => fetchAllPages((page, pageSize) => listCampaigns(page, pageSize)), staleTime: 60_000 });
  const campaigns = useMemo(() => campaignsQuery.data ?? [], [campaignsQuery.data]);
  const activeCampaignId = useMemo(() => {
    if (paramId) return paramId;
    for (const s of ['running', 'scheduled', 'completed'] as const) { const hit = campaigns.find(c => c.status === s); if (hit) return hit.id; }
    return campaigns[0]?.id ?? '';
  }, [paramId, campaigns]);

  const warRoomQuery = useQuery({
    queryKey: queryKeys.campaigns.warRoom(activeCampaignId),
    queryFn: () => getCampaignWarRoom(activeCampaignId),
    enabled: Boolean(activeCampaignId),
    gcTime: 45_000,
  });
  const data = warRoomQuery.data;
  const refetchRef = useRef(warRoomQuery.refetch);
  useEffect(() => { refetchRef.current = warRoomQuery.refetch; }, [warRoomQuery.refetch]);

  const topics = useMemo(() => (activeCampaignId ? ([campaignTopic(activeCampaignId), 'security'] as const) : ([] as const)), [activeCampaignId]);
  const sseConnected = useLiveInvalidation({
    topics, enabled: Boolean(activeCampaignId), debounceMs: 900, pollIntervalMs: 12_000,
    refresh: events => {
      if (events && events.length > 0) {
        setLiveFx(prev => (prev.livePulseFlash ? prev : { ...prev, livePulseFlash: true }));
        if (timersRef.current.pulse !== null) window.clearTimeout(timersRef.current.pulse);
        timersRef.current.pulse = window.setTimeout(() => {
          setLiveFx(prev => (prev.livePulseFlash ? { ...prev, livePulseFlash: false } : prev));
          timersRef.current.pulse = null;
        }, 1800);
      }
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.warRoom(activeCampaignId) });
    },
  });

  useEffect(() => {
    const timers = timersRef.current;
    return () => { for (const id of Object.values(timers)) if (id !== null) window.clearTimeout(id); };
  }, []);

  useEffect(() => {
    if (!data) return;
    const curKpi: Record<KpiKey, number> = {
      sent: data.funnel.sent, opened: data.funnel.opened, clicked: data.funnel.clicked, submitted: data.funnel.submitted,
      shieldOrPayload: data.metrics.payload_executed > 0 ? data.metrics.payload_executed : data.shield.total_shielded,
    };
    const curBreach = data.funnel.submitted + data.metrics.payload_executed + (data.metrics.downloaded ?? 0);

    if (prevCampaignIdRef.current !== data.campaign.id) {
      prevCampaignIdRef.current = data.campaign.id;
      for (const k of Object.keys(timersRef.current) as Array<keyof typeof timersRef.current>) {
        const tid = timersRef.current[k];
        if (tid !== null) {
          window.clearTimeout(tid);
          timersRef.current[k] = null;
        }
      }
      seenFeedIdsRef.current = new Set(data.live_feed.map(it => it.id));
      prevSubmittedRef.current = curBreach;
      prevKpiRef.current = curKpi;
      setLiveFx(prev => (prev === INITIAL_LIVE_FX ? prev : { ...INITIAL_LIVE_FX, burstSeq: prev.burstSeq }));
      return;
    }

    const prevKpi = prevKpiRef.current;
    prevKpiRef.current = curKpi;
    let nextKpiFlash: Record<KpiKey, boolean> | null = null;
    if (prevKpi) {
      const changed = Object.fromEntries((Object.keys(curKpi) as KpiKey[]).map(k => [k, curKpi[k] > prevKpi[k]])) as Record<KpiKey, boolean>;
      if (Object.values(changed).some(Boolean)) {
        nextKpiFlash = changed;
        if (timersRef.current.kpi !== null) window.clearTimeout(timersRef.current.kpi);
        timersRef.current.kpi = window.setTimeout(() => {
          setLiveFx(prev => ({ ...prev, kpiFlash: EMPTY_KPI_FLASH }));
          timersRef.current.kpi = null;
        }, 1700);
      }
    }

    const newlyArrived: WarRoomFeedItem[] = [];
    for (const item of data.live_feed) {
      if (!seenFeedIdsRef.current.has(item.id)) { newlyArrived.push(item); seenFeedIdsRef.current.add(item.id); }
    }
    if (seenFeedIdsRef.current.size > MAX_SEEN_FEED_IDS) {
      seenFeedIdsRef.current = new Set([...data.live_feed.map(it => it.id), ...newlyArrived.map(it => it.id)]);
    }
    if (soundEnabledRef.current && prevSubmittedRef.current !== null && curBreach > prevSubmittedRef.current) playTacticalChime();
    prevSubmittedRef.current = curBreach;

    // Single atomic state update per data refresh (replaces 5-7 cascading setState + setTimeout(0) passes).
    if (newlyArrived.length > 0) {
      const top = newlyArrived.reduce((a, b) => (getEventMeta(b.event_type).severity > getEventMeta(a.event_type).severity ? b : a));
      const topMeta = getEventMeta(top.event_type);
      const arrivedIds = new Set(newlyArrived.map(it => it.id));
      const arrivedDepts = new Set(newlyArrived.map(it => it.department).filter((d): d is string => Boolean(d)));
      const nextIncident: LiveIncidentNotice = { id: top.id, eventType: top.event_type, department: top.department, location: top.location, critical: topMeta.severity >= 3 };

      setLiveFx(prev => ({
        ...prev,
        burstSeq: prev.burstSeq + 1,
        freshIds: arrivedIds,
        activeStageKey: topMeta.stage,
        highlightedDepts: arrivedDepts,
        liveIncident: nextIncident,
        ...(nextKpiFlash ? { kpiFlash: nextKpiFlash } : {}),
      }));
      if (timersRef.current.clear !== null) window.clearTimeout(timersRef.current.clear);
      timersRef.current.clear = window.setTimeout(() => {
        setLiveFx(prev => ({ ...prev, freshIds: EMPTY_STR_SET, activeStageKey: null, highlightedDepts: EMPTY_STR_SET }));
        timersRef.current.clear = null;
      }, 3200);
      if (timersRef.current.incident !== null) window.clearTimeout(timersRef.current.incident);
      timersRef.current.incident = window.setTimeout(() => {
        setLiveFx(prev => (prev.liveIncident ? { ...prev, liveIncident: null } : prev));
        timersRef.current.incident = null;
      }, 5200);
    } else if (nextKpiFlash) {
      const flash = nextKpiFlash;
      setLiveFx(prev => ({ ...prev, kpiFlash: flash }));
    }
  }, [data]);

  const toggleFullscreen = useCallback(() => {
    void (document.fullscreenElement ? document.exitFullscreen?.() : document.documentElement.requestFullscreen?.())?.catch(() => {});
  }, []);

  useEffect(() => {
    const onChange = () => setIsFullscreen(Boolean(document.fullscreenElement));
    document.addEventListener('fullscreenchange', onChange);
    return () => document.removeEventListener('fullscreenchange', onChange);
  }, []);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (
        e.defaultPrevented ||
        e.target instanceof HTMLInputElement ||
        e.target instanceof HTMLTextAreaElement ||
        e.target instanceof HTMLSelectElement ||
        (e.target instanceof HTMLElement && e.target.isContentEditable) ||
        e.metaKey || e.ctrlKey || e.altKey
      ) return;
      const key = e.key.toLowerCase();
      if (key === 'escape') {
        if (!document.fullscreenElement && !document.querySelector('[role="dialog"], [role="alertdialog"]')) {
          e.preventDefault();
          void navigate(activeCampaignId ? `/campaigns/${activeCampaignId}` : '/campaigns');
        }
        return;
      }
      if (key === 'f') { e.preventDefault(); toggleFullscreen(); }
      else if (key === 'p') { e.preventDefault(); setPrivacyMasked(v => !v); }
      else if (key === 'm') { e.preventDefault(); const next = !soundEnabledRef.current; setSoundEnabled(next); if (next) playTacticalChime(); }
      else if (key === ' ' && !(e.target instanceof HTMLButtonElement)) { e.preventDefault(); setMotionPaused(v => !v); }
      else if (key === 'r') { e.preventDefault(); setLiveFx(prev => ({ ...prev, burstSeq: prev.burstSeq + 1 })); void refetchRef.current(); }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [toggleFullscreen, navigate, activeCampaignId]);

  const funnelStages = useMemo<FunnelStage[]>(() => {
    if (!data) return [];
    const f = data.funnel, denom = f.sent > 0 ? f.sent : Math.max(1, f.target_total);
    const pct = (n: number, d: number) => (d > 0 ? (n / d) * 100 : 0);
    const rows: Array<[string, string, number, number, number | null, string, string, string, string]> = [
      ['sent', t('warRoom.funnelSent'), f.sent, Math.max(1, f.target_total), null, 'bg-gradient-to-r from-sky-500 to-cyan-300', '--wr-sky', '--wr-glow-sky', 'text-sky-300'],
      ['opened', t('warRoom.funnelOpened'), f.opened, denom, f.sent, 'bg-gradient-to-r from-indigo-500 to-violet-400', '--wr-indigo', '--wr-glow-indigo', 'text-indigo-300'],
      ['clicked', t('warRoom.funnelClicked'), f.clicked, denom, f.opened, 'bg-gradient-to-r from-amber-500 to-yellow-300', '--wr-amber', '--wr-glow-amber', 'text-amber-300'],
      ...(data.metrics.downloaded > 0 ? [['downloaded', t('warRoom.funnelDownloaded'), data.metrics.downloaded, denom, f.clicked, 'bg-gradient-to-r from-orange-500 to-amber-300', '--wr-amber', '--wr-glow-amber', 'text-orange-300'] as [string, string, number, number, number | null, string, string, string, string]] : []),
      ['submitted', t('warRoom.funnelSubmitted'), f.submitted, denom, f.clicked, 'bg-gradient-to-r from-rose-600 to-pink-400', '--wr-rose', '--wr-glow-rose', 'text-rose-300'],
      ...(data.metrics.payload_executed > 0 ? [['payload', t('warRoom.funnelPayload'), data.metrics.payload_executed, denom, f.clicked, 'bg-gradient-to-r from-fuchsia-600 to-rose-400', '--wr-fuchsia', '--wr-glow-fuchsia', 'text-fuchsia-300'] as [string, string, number, number, number | null, string, string, string, string]] : []),
    ];
    return rows.map(([key, label, count, base, prev, barClass, colorVar, glowVar, textClass]) => ({
      key, label, count, ratePct: pct(count, base), stepConvPct: prev && prev > 0 ? pct(count, prev) : null, barClass, colorVar, glowVar, textClass,
    }));
  }, [data, t]);

  const radarBlips = useMemo<RadarBlip[]>(() => {
    if (!data) return [];
    const blips: RadarBlip[] = [];
    for (const d of data.departments.slice(0, 5)) {
      if (d.click_rate <= 0 && d.submit_rate <= 0) continue;
      const severity: RadarBlip['severity'] = d.submit_rate >= 15 || d.risk_score >= 45 ? 'critical' : d.click_rate >= 15 || d.submit_rate > 0 ? 'elevated' : 'info';
      blips.push({ id: `dept-${d.org_unit_id || d.name}`, label: d.name, severity, angleDeg: (blips.length * 137.508 + 28) % 360, radiusRatio: severity === 'critical' ? 0.56 : severity === 'elevated' ? 0.74 : 0.88 });
    }
    for (const g of data.geo_regions.slice(0, 3)) {
      if (blips.length >= 8) break;
      const severity: RadarBlip['severity'] = g.submits > 0 ? 'critical' : 'info';
      blips.push({ id: `geo-${g.region}`, label: g.region, severity, angleDeg: (blips.length * 137.508 + 64) % 360, radiusRatio: severity === 'critical' ? 0.64 : 0.84 });
    }
    return blips;
  }, [data]);

  const sparkSeries = useMemo(() => {
    const pts = data?.timeline ?? [];
    return { opened: pts.map(p => p.opened), clicked: pts.map(p => p.clicked), submitted: pts.map(p => p.submitted) };
  }, [data?.timeline]);

  const timelineBadge = data?.timeline_mode === '5m' ? t('warRoom.pulseMode5m') : data?.timeline_mode === '1d' ? t('warRoom.pulseMode1d') : t('warRoom.pulseMode1h');
  const isCriticalPosture = (data?.metrics.risk_index ?? 0) >= 45 || (data?.funnel.submitted ?? 0) > 0;
  const posture: WarRoomPosture = isCriticalPosture ? 'critical' : (data?.metrics.risk_index ?? 0) >= 18 || (data?.funnel.clicked ?? 0) > 0 ? 'elevated' : 'calm';

  return (
    <div data-posture={posture} data-motion={motionPaused ? 'paused' : 'live'} className="war-room-canvas relative min-h-screen w-full overflow-x-hidden text-slate-100 selection:bg-sky-500/30 xl:h-screen xl:overflow-hidden">
      <WarRoomAmbientField posture={posture} burstSeq={burstSeq} paused={motionPaused} />

      <div className="relative z-10 mx-auto flex min-h-screen w-full max-w-[2400px] flex-col gap-2.5 px-3.5 py-2 sm:px-5 xl:h-screen xl:min-h-0">
        <header className="war-room-header relative grid shrink-0 grid-cols-1 items-center gap-2 overflow-hidden rounded-lg border px-3.5 py-2 xl:grid-cols-12 xl:py-0">
          <span className="pointer-events-none absolute inset-x-0 bottom-0 h-[1.5px] overflow-hidden" aria-hidden="true"><span className="war-room-rail-spark block h-full w-1/4" /></span>

          <div className="flex min-w-0 flex-wrap items-center gap-2.5 xl:col-span-4 xl:py-1.5">
            <button type="button" onClick={() => void navigate(activeCampaignId ? `/campaigns/${activeCampaignId}` : '/campaigns')} className="inline-flex items-center gap-1.5 rounded-md border border-sky-500/20 bg-slate-950/85 px-2.5 py-1.5 text-xs font-medium text-slate-300 transition-colors hover:border-sky-400/45 hover:text-white">
              <ArrowLeft className="h-3.5 w-3.5" /><span className="hidden sm:inline">{t('warRoom.exit')}</span>
            </button>
            {(campaigns.length > 0 || Boolean(data?.campaign)) && (
              <div className="relative min-w-0">
                <select aria-label={t('warRoom.switchCampaign')} value={activeCampaignId} onChange={e => { if (e.target.value) void navigate(`/campaigns/${e.target.value}/war-room`, { replace: true }); }} className="max-w-[220px] appearance-none truncate rounded-md border border-sky-500/25 bg-slate-950/90 py-1.5 pr-7 pl-2.5 text-xs font-semibold text-slate-100 focus:border-sky-400 focus:outline-none sm:max-w-[250px]">
                  {data?.campaign && !campaigns.some(c => c.id === data.campaign.id) && (
                    <option key={data.campaign.id} value={data.campaign.id} className="bg-slate-950 text-slate-100">{data.campaign.name}</option>
                  )}
                  {campaigns.map(c => <option key={c.id} value={c.id} className="bg-slate-950 text-slate-100">{c.name}</option>)}
                </select>
                <ChevronDown className="pointer-events-none absolute top-1/2 right-2 h-3.5 w-3.5 -translate-y-1/2 text-sky-400/70" />
              </div>
            )}
            {data && (
              <span className={cn('inline-flex items-center gap-1.5 rounded-xs border px-2 py-0.5 font-mono text-[10.5px] font-semibold', STATUS_PILL_CLASSES[data.campaign.status] ?? DEFAULT_STATUS_PILL)}>
                {data.campaign.status === 'running' && <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-400" />}
                {t(campaignStatusKey(data.campaign.status))}
              </span>
            )}
            <WarRoomElapsed startedAt={data?.campaign.started_at ?? null} running={data?.campaign.status === 'running'} />
          </div>

          <div className="flex items-center justify-center xl:col-span-4">
            <div className="war-room-title-wing flex w-full max-w-[480px] flex-col items-center px-8 py-1.5 text-center">
              <div className="flex items-center gap-2">
                <span className="h-px w-6 bg-gradient-to-r from-transparent to-sky-400/80" />
                <span className="relative flex h-2 w-2"><span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-sky-400 opacity-75" /><span className="relative inline-flex h-2 w-2 rounded-full bg-sky-300" /></span>
                <span className="font-mono text-[10px] font-bold tracking-[0.26em] text-sky-300">{t('warRoom.badge')}</span>
                <span className="h-px w-6 bg-gradient-to-l from-transparent to-sky-400/80" />
              </div>
              <h1 className="mt-0.5 max-w-full truncate text-sm font-bold tracking-[0.06em] text-slate-50 sm:text-base">{data?.campaign.name || t('warRoom.title')}</h1>
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-end gap-1.5 xl:col-span-4 xl:py-1.5">
            <div
              title={warRoomQuery.dataUpdatedAt > 0 ? t('warRoom.lastSynced', { time: formatDateTime(warRoomQuery.dataUpdatedAt, true) }) : undefined}
              className={cn('inline-flex items-center gap-1.5 rounded-md border px-2 py-1 font-mono text-[10.5px] font-medium transition-[border-color,background-color,color] duration-300', livePulseFlash ? 'war-room-pulse-flash border-sky-400/75 bg-sky-500/20 text-sky-100' : sseConnected ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-300' : 'border-amber-500/35 bg-amber-500/10 text-amber-300')}
            >
              {sseConnected ? <SignalEqualizer toneClass={livePulseFlash ? 'bg-sky-300' : 'bg-emerald-400'} /> : <Radio className="h-3 w-3" />}
              <span>{livePulseFlash ? t('warRoom.ssePulseJustNow') : sseConnected ? t('warRoom.sseLive') : t('warRoom.ssePolling')}</span>
              <LastSyncedReadout updatedAt={warRoomQuery.dataUpdatedAt} />
            </div>
            <WarRoomClock />
            <button type="button" aria-pressed={privacyMasked} title={t('warRoom.privacyTooltip')} onClick={() => setPrivacyMasked(v => !v)} className={cn('inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-[11px] font-medium transition-colors', privacyMasked ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-200 hover:bg-emerald-500/20' : 'border-amber-500/45 bg-amber-500/15 text-amber-200 hover:bg-amber-500/20')}>
              {privacyMasked ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
              <span>{privacyMasked ? t('warRoom.privacyOn') : t('warRoom.privacyOff')}</span>
            </button>
            <HeaderIconBtn title={t('warRoom.motionTooltip')} ariaLabel={motionPaused ? t('warRoom.motionPaused') : t('warRoom.motionLive')} ariaPressed={!motionPaused} onClick={() => setMotionPaused(v => !v)} className={!motionPaused ? 'border-cyan-400/50 bg-cyan-500/15 text-cyan-200 hover:bg-cyan-500/25' : 'border-amber-500/40 bg-amber-500/15 text-amber-200 hover:bg-amber-500/25'}>
              {motionPaused ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}
            </HeaderIconBtn>
            <HeaderIconBtn title={soundEnabled ? t('warRoom.soundOn') : t('warRoom.soundOff')} ariaPressed={soundEnabled} onClick={() => { const next = !soundEnabled; setSoundEnabled(next); if (next) playTacticalChime(); }} className={soundEnabled ? 'border-sky-400/50 bg-sky-500/15 text-sky-200' : 'border-sky-500/20 bg-slate-950/85 text-slate-400 hover:border-sky-400/40 hover:text-slate-200'}>
              {soundEnabled ? <Volume2 className="h-3.5 w-3.5" /> : <VolumeX className="h-3.5 w-3.5" />}
            </HeaderIconBtn>
            <HeaderIconBtn title={t('warRoom.refresh')} onClick={() => { setLiveFx(prev => ({ ...prev, burstSeq: prev.burstSeq + 1 })); void warRoomQuery.refetch(); }}>
              <RefreshCw className={cn('h-3.5 w-3.5', warRoomQuery.isFetching && 'animate-spin')} />
            </HeaderIconBtn>
            <HeaderIconBtn title={isFullscreen ? t('warRoom.fullscreenExit') : t('warRoom.fullscreenEnter')} ariaPressed={isFullscreen} onClick={toggleFullscreen}>
              {isFullscreen ? <Minimize2 className="h-3.5 w-3.5" /> : <Maximize2 className="h-3.5 w-3.5" />}
            </HeaderIconBtn>
          </div>
        </header>

        {warRoomQuery.isError && data && (
          <div role="alert" className="flex shrink-0 items-center justify-between gap-2.5 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-1.5 text-xs text-amber-200">
            <div className="flex min-w-0 items-center gap-2">
              <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-amber-300" aria-hidden />
              <span className="truncate font-medium">{t('warRoom.syncStale')}</span>
            </div>
            <button
              type="button"
              onClick={() => void warRoomQuery.refetch()}
              className="shrink-0 rounded border border-amber-400/45 bg-amber-500/15 px-2 py-0.5 font-mono text-[10.5px] font-semibold text-amber-100 transition-colors hover:bg-amber-500/25"
            >
              {t('common.retry')}
            </button>
          </div>
        )}

        {!activeCampaignId && campaignsQuery.isError ? (
          <div className="war-room-hud war-room-hud-danger flex flex-1 flex-col items-center justify-center gap-3 rounded-lg p-10 text-center">
            <ShieldAlert className="h-8 w-8 text-rose-400" />
            <p className="text-sm font-medium text-rose-200">{getErrorMessage(campaignsQuery.error)}</p>
            <button type="button" onClick={() => void campaignsQuery.refetch()} className="rounded-md border border-rose-500/45 bg-rose-500/15 px-3.5 py-1.5 text-xs font-medium text-rose-200 hover:bg-rose-500/25">{t('common.retry')}</button>
          </div>
        ) : !campaignsQuery.isLoading && !activeCampaignId ? (
          <div className="war-room-hud flex flex-1 flex-col items-center justify-center gap-4 rounded-lg p-12 text-center">
            <div className="flex h-14 w-14 items-center justify-center rounded-lg border border-sky-500/35 bg-sky-500/10 text-sky-400"><Activity className="h-7 w-7 animate-pulse" /></div>
            <div className="space-y-1">
              <h2 className="text-lg font-semibold text-slate-100">{t('warRoom.emptyTitle')}</h2>
              <p className="max-w-md text-xs text-slate-400">{t('warRoom.emptyDesc')}</p>
            </div>
            <button type="button" onClick={() => void navigate('/campaigns')} className="rounded-md bg-sky-500 px-4 py-2 text-xs font-semibold text-slate-950 transition-colors hover:bg-sky-400">{t('warRoom.goCampaigns')}</button>
          </div>
        ) : warRoomQuery.isError && !data ? (
          <div className="war-room-hud war-room-hud-danger flex flex-1 flex-col items-center justify-center gap-3 rounded-lg p-10 text-center">
            <ShieldAlert className="h-8 w-8 text-rose-400" />
            <p className="text-sm font-medium text-rose-200">{getErrorMessage(warRoomQuery.error)}</p>
            <button type="button" onClick={() => void warRoomQuery.refetch()} className="rounded-md border border-rose-500/45 bg-rose-500/15 px-3.5 py-1.5 text-xs font-medium text-rose-200 hover:bg-rose-500/25">{t('common.retry')}</button>
          </div>
        ) : warRoomQuery.isLoading || !data ? (
          <div className="animate-delayed-reveal grid flex-1 gap-3 xl:grid-cols-12">
            <div className="h-24 animate-pulse rounded-lg bg-slate-900/70 xl:col-span-12" />
            <div className="h-80 animate-pulse rounded-lg bg-slate-900/70 xl:col-span-3 xl:h-auto" />
            <div className="h-80 animate-pulse rounded-lg bg-slate-900/70 xl:col-span-6 xl:h-auto" />
            <div className="h-80 animate-pulse rounded-lg bg-slate-900/70 xl:col-span-3 xl:h-auto" />
          </div>
        ) : (
          <>
            <section className="war-room-kpi-ribbon grid shrink-0 grid-cols-2 divide-y divide-sky-500/10 overflow-hidden rounded-lg sm:grid-cols-3 lg:grid-cols-5 lg:divide-x lg:divide-y-0">
              <KpiSlot label={t('warRoom.kpiDelivered')} icon={<Send className="h-3.5 w-3.5 text-sky-400" />} sweepClass="h-[1.5px] via-sky-400/70" flash={kpiFlash.sent}
                footer={<div className="mt-1 flex items-center gap-2"><AnimatedDeliveryProgress value={data.metrics.delivery_pct} />{data.funnel.failed > 0 && <span className="font-mono text-[10px] text-rose-300 tnum">{t('warRoom.kpiFailedSub', { count: data.funnel.failed })}</span>}</div>}
              >
                <div className="mt-0.5 flex items-baseline gap-2 font-mono tnum">
                  <span className="war-room-num-glow-sky text-3xl font-bold tracking-tight text-sky-100 2xl:text-4xl"><AnimatedCount value={data.funnel.sent} /></span>
                  <span className="text-xs text-slate-400">/ {formatNumber(data.funnel.target_total)}</span>
                </div>
              </KpiSlot>

              <KpiSlot label={t('warRoom.kpiOpened')} icon={<MailOpen className="h-3.5 w-3.5 text-indigo-400" />} sweepClass="h-[1.5px] via-indigo-400/70" sweepDelay="1.1s" flash={kpiFlash.opened}
                footer={<div className="mt-1 truncate text-[10.5px] text-slate-400">{data.campaign.template_name || data.campaign.org_name || '—'}</div>}
              >
                <RateSparkBody rate={data.metrics.open_rate} count={data.funnel.opened} valueClass="text-indigo-300" sparkValues={sparkSeries.opened} colorVar="--wr-indigo" />
              </KpiSlot>

              <KpiSlot label={t('warRoom.kpiClicked')} icon={<MousePointerClick className="h-3.5 w-3.5 text-amber-400" />} sweepClass="h-[1.5px] via-amber-400/75" sweepDelay="2.2s" flash={kpiFlash.clicked}
                footer={
                  <div className="mt-1 flex items-center justify-between gap-1 font-mono text-[10.5px] text-slate-400 tnum">
                    <span className="truncate">{data.metrics.median_time_to_click > 0 ? t('warRoom.kpiAvgTtc', { time: formatDurationSeconds(data.metrics.median_time_to_click, locale) }) : t('warRoom.kpiNoVelocity')}</span>
                    {data.funnel.qr_scanned > 0 && <span className="shrink-0 text-amber-300/90">{t('warRoom.kpiQrSub', { count: data.funnel.qr_scanned })}</span>}
                  </div>
                }
              >
                <RateSparkBody rate={data.metrics.click_rate} count={data.funnel.clicked} valueClass="war-room-num-glow-amber text-amber-300" sparkValues={sparkSeries.clicked} colorVar="--wr-amber" />
              </KpiSlot>

              <KpiSlot label={t('warRoom.kpiSubmitted')} labelClass={data.funnel.submitted > 0 ? 'text-rose-200' : undefined} icon={<KeyRound className="h-3.5 w-3.5 text-rose-400" />} sweepClass="h-[2px] via-rose-500" sweepDelay="3.3s" flash={kpiFlash.submitted} className={data.funnel.submitted > 0 ? 'bg-rose-500/[0.06]' : undefined}
                footer={<div className="mt-1 truncate font-mono text-[10.5px] text-slate-400 tnum">{data.metrics.median_time_to_submit > 0 ? t('warRoom.kpiAvgTts', { time: formatDurationSeconds(data.metrics.median_time_to_submit, locale) }) : t('warRoom.kpiNoVelocity')}</div>}
              >
                <RateSparkBody rate={data.metrics.submit_rate} count={data.funnel.submitted} valueClass="war-room-num-glow-rose text-rose-400" countClass="text-rose-200/75" sparkValues={sparkSeries.submitted} colorVar="--wr-rose" />
              </KpiSlot>

              <KpiSlot
                label={data.metrics.payload_executed > 0 ? t('warRoom.kpiPayloadAlert') : t('warRoom.kpiShield')}
                icon={data.metrics.payload_executed > 0 ? <Terminal className="h-3.5 w-3.5 animate-pulse text-fuchsia-400" /> : <ShieldCheck className="h-3.5 w-3.5 text-emerald-400" />}
                sweepClass={cn('h-[1.5px]', data.metrics.payload_executed > 0 ? 'via-fuchsia-500' : 'via-emerald-400/75')} sweepDelay="4.4s" flash={kpiFlash.shieldOrPayload}
                className={cn('col-span-2 sm:col-span-1', data.metrics.payload_executed > 0 && 'bg-fuchsia-500/[0.07]')}
                footer={<div className="mt-1 truncate text-[10.5px] text-slate-400">{data.metrics.payload_executed > 0 ? t('warRoom.kpiPayloadSub') : t('warRoom.kpiShieldSub')}</div>}
              >
                <div className="mt-0.5 font-mono text-3xl font-bold tracking-tight 2xl:text-4xl tnum">
                  <span className={data.metrics.payload_executed > 0 ? 'war-room-num-glow-fuchsia text-fuchsia-300' : 'war-room-num-glow-emerald text-emerald-300'}>
                    <AnimatedCount value={data.metrics.payload_executed > 0 ? data.metrics.payload_executed : data.shield.total_shielded} />
                  </span>
                </div>
              </KpiSlot>
            </section>

            <LiveTelemetryTicker departments={data.departments} geoRegions={data.geo_regions} funnel={data.funnel} metrics={data.metrics} shield={data.shield} />

            <main className="grid min-h-0 flex-1 gap-2.5 xl:grid-cols-12">
              <div className="flex min-h-0 flex-col gap-2.5 xl:col-span-3">
                <section className="war-room-hud flex min-h-0 flex-1 flex-col rounded-lg p-3">
                  <PanelHeader index="01" title={t('warRoom.deptTitle')} right={<span className="font-mono text-[10px] text-slate-500 tnum">TOP {Math.min(10, data.departments.length || 10)}</span>} />
                  <DepartmentLeaderboard rows={data.departments} highlightedDepts={highlightedDepts} motionPaused={motionPaused} />
                </section>
                <section className="war-room-hud flex shrink-0 flex-col gap-2.5 rounded-lg p-3">
                  <div>
                    <PanelHeader index="02" title={t('warRoom.geoTitle')} />
                    <GeoHotspotsPanel regions={data.geo_regions} geoipInstalled={data.geoip_installed} intranetZoneCount={data.intranet_zone_count ?? 0} />
                  </div>
                  <div className="border-t border-sky-500/15 pt-2">
                    <div className="mb-1.5 flex items-center justify-between"><span className="font-mono text-[10.5px] font-semibold tracking-wide text-slate-300">{t('warRoom.devicesTitle')}</span></div>
                    <DeviceDonutRing devices={data.devices} />
                  </div>
                </section>
              </div>

              <div className="flex min-h-0 flex-col gap-2.5 xl:col-span-6">
                <section className={cn('war-room-hud war-room-hud-hero relative flex shrink-0 flex-col overflow-hidden rounded-lg p-3.5', isCriticalPosture && 'war-room-hud-danger')}>
                  {liveIncident && (
                    <div key={liveIncident.id} role="status" className={cn('war-room-incident-banner pointer-events-none absolute right-3 bottom-2.5 z-20 max-w-[78%] overflow-hidden rounded-md border px-2.5 py-1.5 font-mono text-[10.5px] shadow-2xl', liveIncident.critical ? 'border-rose-400/60 bg-rose-950/95 text-rose-100' : 'border-sky-400/55 bg-slate-950/95 text-sky-100')}>
                      <div className="flex items-center gap-1.5">
                        <Zap className={cn('h-3 w-3 shrink-0 animate-pulse', liveIncident.critical ? 'text-rose-300' : 'text-cyan-300')} />
                        <span className="font-bold tracking-wider">{t('warRoom.incidentCaptured')}</span>
                        <span className="opacity-50">·</span>
                        <span className="truncate">{t(getEventMeta(liveIncident.eventType).labelKey)}{liveIncident.department ? ` · ${liveIncident.department}` : ''}{liveIncident.location ? ` · ${liveIncident.location}` : ''}</span>
                      </div>
                      <span className={cn('war-room-incident-progress absolute inset-x-0 bottom-0 h-[2px]', liveIncident.critical ? 'bg-rose-400' : 'bg-cyan-400')} aria-hidden="true" />
                    </div>
                  )}
                  <PanelHeader index="03" title={t('warRoom.funnelTitle')} badge={data.campaign.site_name ? <span className="hidden rounded-xs border border-sky-500/25 bg-sky-500/10 px-1.5 py-0.5 font-mono text-[9.5px] text-sky-300 sm:inline">{data.campaign.site_name}</span> : undefined} right={<span className="font-mono text-[10px] text-slate-400 tnum">{t('warRoom.kpiTargetsTotal', { total: data.funnel.target_total })}</span>} />
                  <div className="grid items-center gap-3.5 md:grid-cols-12">
                    <div className="flex items-center justify-center md:col-span-4 md:border-r md:border-sky-500/15 md:pr-2.5">
                      <RiskGaugeArc score={data.metrics.risk_index} medianTtc={data.metrics.median_time_to_click} medianTts={data.metrics.median_time_to_submit} blips={radarBlips} burstSeq={burstSeq} />
                    </div>
                    <div className="md:col-span-8"><ConversionFunnelViz stages={funnelStages} activeStageKey={activeStageKey} /></div>
                  </div>
                </section>

                <section className="war-room-hud flex min-h-[230px] flex-1 flex-col rounded-lg p-3.5 xl:min-h-0">
                  <PanelHeader index="04" title={t('warRoom.pulseTitle')} badge={<span className="rounded-xs border border-sky-500/30 bg-sky-500/10 px-1.5 py-0.5 font-mono text-[9.5px] text-sky-300">{timelineBadge}</span>}
                    right={
                      <div className="flex items-center gap-1.5 text-[10.5px]">
                        {PULSE_SERIES_LEGEND.map(s => {
                          const on = visibleSeries[s.key], label = t(s.labelKey);
                          return (
                            <button key={s.key} type="button" aria-pressed={on} aria-label={`${t('warRoom.pulseTitle')}: ${label}`} onClick={() => toggleVisibleSeries(s.key)} className={cn('inline-flex items-center gap-1 rounded-xs border px-1.5 py-0.5 transition-colors', on ? 'border-sky-500/25 bg-slate-900/90 text-slate-200' : 'border-slate-800 bg-slate-950/50 text-slate-500 line-through')}>
                              <span className={cn('h-2 w-2 rounded-full', s.dot, !on && 'opacity-30')} />{label}
                            </button>
                          );
                        })}
                      </div>
                    }
                  />
                  <div className="min-h-0 flex-1"><PulseAreaChart points={data.timeline} visibleSeries={visibleSeries} /></div>
                </section>
              </div>

              <section className="war-room-hud flex max-h-[560px] min-h-0 flex-col rounded-lg p-3 xl:col-span-3 xl:max-h-none">
                <PanelHeader index="05" title={t('warRoom.feedTitle')} badge={<span className="rounded-xs border border-sky-500/25 bg-sky-500/10 px-1.5 py-0.5 font-mono text-[10px] text-sky-200 tnum">{data.live_feed.length}</span>}
                  right={<span className="inline-flex items-center gap-1.5 font-mono text-[9.5px] text-cyan-300/90"><SignalEqualizer toneClass="bg-cyan-400" /><span>{t('warRoom.feedStreaming')}</span></span>}
                />
                <LiveEventFeed items={data.live_feed} privacyMasked={privacyMasked} freshIds={freshIds} campaignId={data.campaign.id} />
              </section>
            </main>

            <WavePipelineStrip waves={data.waves} shield={data.shield} />
          </>
        )}
      </div>
    </div>
  );
}
