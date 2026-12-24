import { memo, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import type { WarRoomDeviceStat, WarRoomTimelinePoint } from '@/api/generated';
import { useT } from '@/i18n';
import { buildMonotonePath } from '@/lib/chartPath';
import { cn } from '@/lib/cn';
import { formatDurationSeconds, formatNumber } from '@/lib/format';
import { closeAreaPath } from './warRoomMeta';

export interface RadarBlip { id: string; label: string; severity: 'critical' | 'elevated' | 'info'; angleDeg: number; radiusRatio: number }
export interface FunnelStage { key: string; label: string; count: number; ratePct: number; stepConvPct: number | null; barClass: string; colorVar: string; glowVar: string; textClass: string }

const EMPTY_BLIPS: RadarBlip[] = [];
const RISK_TIERS = [
  { min: 45, key: 'warRoom.riskCritical', color: 'var(--wr-rose-strong)', glow: 'var(--wr-glow-rose)', badge: 'bg-rose-500/15 text-rose-200 border-rose-500/45', numClass: 'text-rose-300 war-room-num-glow-rose', sweep: 'var(--wr-rose)' },
  { min: 25, key: 'warRoom.riskHigh', color: 'var(--wr-amber)', glow: 'var(--wr-glow-amber)', badge: 'bg-amber-500/15 text-amber-200 border-amber-500/45', numClass: 'text-amber-300 war-room-num-glow-amber', sweep: 'var(--wr-amber)' },
  { min: 10, key: 'warRoom.riskMedium', color: 'var(--wr-sky)', glow: 'var(--wr-glow-sky)', badge: 'bg-sky-500/15 text-sky-200 border-sky-500/45', numClass: 'text-sky-200 war-room-num-glow-sky', sweep: 'var(--wr-cyan)' },
  { min: 0, key: 'warRoom.riskLow', color: 'var(--wr-emerald)', glow: 'var(--wr-glow-emerald)', badge: 'bg-emerald-500/15 text-emerald-200 border-emerald-500/45', numClass: 'text-emerald-300 war-room-num-glow-emerald', sweep: 'var(--wr-emerald)' },
] as const;

const CX = 104, CY = 92, GR = 64, SWEEP_R = 76, START_A = 150, TOTAL_A = 240;
const GCIRC = 2 * Math.PI * GR, GARC = (TOTAL_A / 360) * GCIRC;
const SWEEP_PATH = (() => {
  const rad = (-54 * Math.PI) / 180;
  return `M ${CX} ${CY} L ${(CX + Math.cos(rad) * SWEEP_R).toFixed(1)} ${(CY + Math.sin(rad) * SWEEP_R).toFixed(1)} A ${SWEEP_R} ${SWEEP_R} 0 0 1 ${(CX + SWEEP_R).toFixed(1)} ${CY.toFixed(1)} Z`;
})();
const GAUGE_TICKS = Array.from({ length: 25 }, (_, i) => {
  const rad = ((START_A + (i / 24) * TOTAL_A) * Math.PI) / 180, major = i % 6 === 0, rIn = major ? 49 : 53;
  return { idx: i, major, x1: CX + Math.cos(rad) * rIn, y1: CY + Math.sin(rad) * rIn, x2: CX + Math.cos(rad) * 56, y2: CY + Math.sin(rad) * 56 };
});

export const RiskGaugeArc = memo(function RiskGaugeArc({
  score, medianTtc = 0, medianTts = 0, blips = EMPTY_BLIPS, burstSeq = 0,
}: { score: number; medianTtc?: number; medianTts?: number; blips?: RadarBlip[]; burstSeq?: number }) {
  const { t, locale } = useT();
  const uid = useId();
  const clamped = Math.max(0, Math.min(100, Math.round(score)));
  const tier = RISK_TIERS.find(x => clamped >= x.min) ?? RISK_TIERS[3];
  const filledLen = (clamped / 100) * GARC;

  const plottedBlips = useMemo(
    () => blips.slice(0, 8).map((b, i) => {
      const rad = (b.angleDeg * Math.PI) / 180, dist = Math.max(24, Math.min(72, b.radiusRatio * 74));
      const fill = b.severity === 'critical' ? 'var(--wr-rose-strong)' : b.severity === 'elevated' ? 'var(--wr-amber)' : 'var(--wr-cyan)';
      return { ...b, x: CX + Math.cos(rad) * dist, y: CY + Math.sin(rad) * dist, fill, delay: `${(i * 0.34).toFixed(2)}s` };
    }),
    [blips],
  );

  return (
    <div className="flex flex-col items-center justify-center gap-1.5">
      <div className="relative h-[176px] w-[204px] shrink-0">
        <svg viewBox="0 0 208 180" className="h-full w-full overflow-visible" aria-hidden="true">
          <defs>
            <linearGradient id={`gauge-${uid}`} x1="0%" y1="100%" x2="100%" y2="0%">
              <stop offset="0%" stopColor="var(--wr-cyan)" /><stop offset="48%" stopColor="var(--wr-amber)" /><stop offset="100%" stopColor="var(--wr-rose-strong)" />
            </linearGradient>
            <linearGradient id={`radar-beam-${uid}`} x1="0%" y1="0%" x2="100%" y2="100%">
              <stop offset="0%" stopColor={tier.sweep} stopOpacity="0.02" /><stop offset="65%" stopColor={tier.sweep} stopOpacity="0.16" /><stop offset="100%" stopColor={tier.sweep} stopOpacity="0.42" />
            </linearGradient>
          </defs>

          <circle cx={CX} cy={CY} r={76} fill="none" stroke="var(--wr-grid)" strokeWidth="0.9" />
          <circle cx={CX} cy={CY} r={54} fill="none" stroke="var(--wr-grid)" strokeWidth="0.7" strokeDasharray="2 4" />
          <circle cx={CX} cy={CY} r={34} fill="none" stroke="var(--wr-grid)" strokeWidth="0.7" strokeDasharray="2 4" />
          <line x1={CX - 80} y1={CY} x2={CX + 80} y2={CY} stroke="var(--wr-grid)" strokeWidth="0.75" />
          <line x1={CX} y1={CY - 80} x2={CX} y2={CY + 80} stroke="var(--wr-grid)" strokeWidth="0.75" />

          <circle cx={CX} cy={CY} r={72} fill="none" stroke={tier.sweep} strokeWidth="1.2" className="war-room-sonar-wave" />
          <circle cx={CX} cy={CY} r={72} fill="none" stroke="var(--wr-sky)" strokeWidth="1" className="war-room-sonar-wave war-room-sonar-wave-delayed" />
          {burstSeq > 0 && <circle key={`burst-${burstSeq}`} cx={CX} cy={CY} r={72} fill="none" stroke={tier.color} strokeWidth="2.2" className="war-room-shockwave" />}

          <g className="war-room-radar-sweep">
            <circle cx={CX} cy={CY} r={SWEEP_R} fill="none" stroke="transparent" strokeWidth="1" />
            <path d={SWEEP_PATH} fill={`url(#radar-beam-${uid})`} />
            <line x1={CX} y1={CY} x2={CX + SWEEP_R} y2={CY} stroke={tier.sweep} strokeWidth="1.5" strokeOpacity="0.86" strokeLinecap="round" />
          </g>
          <g className="war-room-orbit-slow"><circle cx={CX} cy={CY} r={82} fill="none" stroke="var(--wr-sky)" strokeOpacity="0.34" strokeWidth="1.15" strokeDasharray="8 9 2 9" /></g>
          <g className="war-room-orbit-rev"><circle cx={CX} cy={CY} r={44} fill="none" stroke="var(--wr-cyan)" strokeOpacity="0.28" strokeWidth="1" strokeDasharray="3 6" /></g>

          {plottedBlips.map(b => (
            <g key={b.id}>
              <circle cx={b.x} cy={b.y} r="5.5" fill={b.fill} fillOpacity="0.26" className="war-room-blip-pulse" style={{ animationDelay: b.delay }} />
              <circle cx={b.x} cy={b.y} r="2.3" fill={b.fill} />
            </g>
          ))}

          <circle cx={CX} cy={CY} r={GR} fill="none" stroke="var(--wr-track)" strokeWidth="9.5" strokeLinecap="round" strokeDasharray={`${GARC} ${GCIRC}`} transform={`rotate(${START_A} ${CX} ${CY})`} />
          {GAUGE_TICKS.map(tk => (
            <line key={tk.idx} x1={tk.x1} y1={tk.y1} x2={tk.x2} y2={tk.y2} stroke={tk.major ? 'var(--wr-sky)' : 'var(--wr-tick)'} strokeOpacity={tk.major ? 0.72 : 0.45} strokeWidth={tk.major ? '1.6' : '1'} strokeLinecap="round" />
          ))}
          {clamped > 0 && <circle cx={CX} cy={CY} r={GR} fill="none" stroke={`url(#gauge-${uid})`} strokeWidth="15" strokeOpacity="0.18" strokeLinecap="round" strokeDasharray={`${filledLen} ${GCIRC}`} transform={`rotate(${START_A} ${CX} ${CY})`} className="transition-[stroke-dasharray] duration-700 ease-out" />}
          <circle cx={CX} cy={CY} r={GR} fill="none" stroke={clamped > 0 ? `url(#gauge-${uid})` : 'transparent'} strokeWidth="9.5" strokeLinecap="round" strokeDasharray={`${filledLen} ${GCIRC}`} transform={`rotate(${START_A} ${CX} ${CY})`} className="transition-[stroke-dasharray] duration-700 ease-out" />

          <text x={CX} y={CY + 6} textAnchor="middle" className={cn('fill-current font-mono text-[38px] font-bold tnum', tier.numClass)}>{clamped}</text>
          <text x={CX} y={CY + 24} textAnchor="middle" className="fill-slate-400 font-mono text-[9px] tracking-[0.22em]">{t('warRoom.riskScoreScale')}</text>
        </svg>

        <div className="absolute inset-x-0 bottom-0 flex justify-center">
          <span className={cn('inline-flex items-center gap-1.5 rounded border px-2.5 py-0.5 font-mono text-[10.5px] font-semibold tracking-wider', tier.badge)}>
            <span className="h-1.5 w-1.5 animate-pulse rounded-full" style={{ backgroundColor: tier.color, boxShadow: `0 0 8px ${tier.color}` }} />
            {t(tier.key)}
          </span>
        </div>
      </div>

      <div className="text-center">
        <div className="flex items-center justify-center gap-2 text-[11px] font-medium tracking-wide text-slate-300">
          <span>{t('warRoom.riskIndex')}</span>
          {plottedBlips.length > 0 && (
            <span className="rounded-xs border border-sky-500/25 bg-sky-500/10 px-1.5 py-0.5 font-mono text-[9px] text-sky-300 tnum">
              {t('warRoom.radarActiveNodes', { count: plottedBlips.length })}
            </span>
          )}
        </div>
        {(medianTtc > 0 || medianTts > 0) && (
          <div className="mt-0.5 flex flex-wrap items-center justify-center gap-x-2.5 gap-y-0.5 font-mono text-[10px] text-slate-400 tnum">
            {medianTtc > 0 && <span className="text-amber-300/90">{t('warRoom.kpiAvgTtc', { time: formatDurationSeconds(medianTtc, locale) })}</span>}
            {medianTts > 0 && <span className="text-rose-300/90">{t('warRoom.kpiAvgTts', { time: formatDurationSeconds(medianTts, locale) })}</span>}
          </div>
        )}
      </div>
    </div>
  );
});

const RING_R = 21, RING_CIRC = 2 * Math.PI * RING_R;

export const ConversionFunnelViz = memo(function ConversionFunnelViz({
  stages, activeStageKey = null,
}: { stages: FunnelStage[]; activeStageKey?: string | null }) {
  const { t } = useT();
  const maxCount = useMemo(() => Math.max(1, ...stages.map(s => s.count)), [stages]);
  const compact = stages.length >= 6;

  return (
    <div className="flex h-full flex-col justify-center gap-2.5">
      <div className="grid grid-cols-2 gap-2 sm:flex sm:items-stretch sm:gap-0">
        {stages.map((s, idx) => {
          const active = s.count > 0;
          const isBreach = s.key === 'submitted' || s.key === 'payload' || s.key === 'downloaded';
          const ringFill = (Math.min(100, Math.max(0, s.ratePct)) / 100) * RING_CIRC;
          return (
            <div key={s.key} className="flex min-w-0 flex-1 items-center">
              {idx > 0 && (
                <div className={cn('hidden shrink-0 flex-col items-center justify-center sm:flex', compact ? 'w-5 xl:w-6' : 'w-7 xl:w-8')}>
                  <svg viewBox="0 0 36 22" className="h-5 w-full overflow-visible" aria-hidden="true">
                    <line x1="0" y1="11" x2="30" y2="11" stroke="var(--wr-track)" strokeWidth="2.4" />
                    <line x1="0" y1="11" x2="30" y2="11" stroke={active ? `var(${s.colorVar})` : 'var(--wr-grid)'} strokeWidth={active ? '1.8' : '1.2'} strokeDasharray={active ? '5 4' : undefined} strokeOpacity={active ? '0.8' : '1'} />
                    {active && <circle cx="2" cy="11" r="2.4" fill={`var(${s.colorVar})`} className="war-room-photon" />}
                    {active && <circle cx="2" cy="11" r="1.8" fill="var(--wr-cyan)" className="war-room-photon-delayed" />}
                    <polygon points="28,7 35,11 28,15" fill={active ? `var(${s.colorVar})` : 'var(--wr-tick)'} />
                  </svg>
                  {s.stepConvPct !== null && <span className="mt-0.5 font-mono text-[9.5px] font-medium text-slate-400 tnum">{s.stepConvPct.toFixed(0)}%</span>}
                </div>
              )}

              <div className={cn('relative flex min-w-0 flex-1 flex-col items-center rounded-lg border py-2 text-center transition-[border-color,background-color,opacity] duration-300', compact ? 'px-1' : 'px-2', active ? (isBreach ? 'border-rose-500/35 bg-slate-900/75' : 'border-sky-500/25 bg-slate-900/65') : 'border-slate-800/75 bg-slate-950/45 opacity-80', activeStageKey === s.key && 'war-room-stage-surge border-sky-400/75 bg-sky-500/15')}>
                {active && isBreach && (
                  <span className="absolute top-1.5 right-1.5 flex h-2 w-2" aria-hidden="true">
                    <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-rose-400 opacity-75" />
                    <span className="relative inline-flex h-2 w-2 rounded-full bg-rose-500" />
                  </span>
                )}
                <div className="relative h-12 w-12 shrink-0">
                  <svg viewBox="0 0 52 52" className="h-full w-full overflow-visible" aria-hidden="true">
                    {active && <circle cx="26" cy="26" r={RING_R + 3.5} fill="none" stroke={`var(${s.colorVar})`} strokeOpacity="0.18" strokeWidth="1" strokeDasharray="3 5" className="war-room-orbit-slow" />}
                    <circle cx="26" cy="26" r={RING_R} fill="none" stroke="var(--wr-track)" strokeWidth="3.5" />
                    {active && <circle cx="26" cy="26" r={RING_R} fill="none" stroke={`var(${s.colorVar})`} strokeWidth="7" strokeOpacity="0.18" strokeLinecap="round" strokeDasharray={`${ringFill} ${RING_CIRC}`} transform="rotate(-90 26 26)" className="transition-[stroke-dasharray] duration-700 ease-out" />}
                    <circle cx="26" cy="26" r={RING_R} fill="none" stroke={active ? `var(${s.colorVar})` : 'transparent'} strokeWidth="3.5" strokeLinecap="round" strokeDasharray={`${ringFill} ${RING_CIRC}`} transform="rotate(-90 26 26)" className="transition-[stroke-dasharray] duration-700 ease-out" />
                    <text x="26" y="29.5" textAnchor="middle" className={cn('fill-current font-mono text-[11px] font-bold tnum', s.textClass)}>{s.ratePct >= 100 ? '100%' : `${s.ratePct.toFixed(0)}%`}</text>
                  </svg>
                </div>
                <div className={cn('mt-1 font-mono text-lg leading-none font-bold tnum', s.textClass)}>{formatNumber(s.count)}</div>
                <div className="mt-1 w-full truncate text-[10.5px] font-medium text-slate-300">{s.label}</div>
              </div>
            </div>
          );
        })}
      </div>

      <div className="space-y-1.5 border-t border-sky-500/12 pt-2">
        {stages.map(s => {
          const w = s.count > 0 ? Math.max(4, Math.round((s.count / maxCount) * 100)) : 0;
          return (
            <div key={`bar-${s.key}`} className="flex items-center gap-2.5 text-[11px]">
              <span className="w-20 shrink-0 truncate text-slate-400">{s.label}</span>
              <div className="relative h-2 flex-1 overflow-hidden rounded-sm bg-slate-900/90">
                <div className={cn('h-full w-full origin-left rounded-sm transition-transform duration-700 ease-out', s.barClass)} style={{ transform: `scaleX(${w / 100})` }} />
              </div>
              <span className="w-24 shrink-0 text-right font-mono text-[10.5px] text-slate-400 tnum">
                {s.stepConvPct !== null ? t('warRoom.funnelStepConv', { rate: s.stepConvPct.toFixed(1) }) : `${s.ratePct.toFixed(1)}%`}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
});

const DEFAULT_VISIBLE = { open: true, click: true, submit: true };
const PULSE_GRID = [0, 0.25, 0.5, 0.75, 1] as const;
const EMPTY_TIMELINE: WarRoomTimelinePoint[] = [{ label: '--:--', at: null, sent: 0, opened: 0, clicked: 0, submitted: 0 }];
const PAD = { l: 34, r: 16, t: 16, b: 24 } as const;

const PULSE_SERIES = [
  { key: 'open', field: 'opened', color: 'var(--wr-indigo)', fillTop: 0.34, fillBot: 0.01, strokeW: 1.9, haloR: 5.2, haloCls: 'war-room-blip-pulse', dotR: 2.6, dotColor: 'var(--wr-indigo)' },
  { key: 'click', field: 'clicked', color: 'var(--wr-amber)', fillTop: 0.36, fillBot: 0.01, strokeW: 2.1, haloR: 5.6, haloCls: 'war-room-blip-pulse', haloDelay: '0.45s', dotR: 2.8, dotColor: 'var(--wr-amber)' },
  { key: 'submit', field: 'submitted', color: 'var(--wr-rose)', fillTop: 0.45, fillBot: 0.02, strokeW: 2.4, haloR: 7, haloCls: 'animate-ping', dotR: 3.3, dotColor: 'var(--wr-rose-strong)' },
] as const;

export const PulseAreaChart = memo(function PulseAreaChart({
  points, visibleSeries = DEFAULT_VISIBLE,
}: { points: WarRoomTimelinePoint[]; visibleSeries?: { open: boolean; click: boolean; submit: boolean } }) {
  const { t } = useT();
  const uid = useId();
  const containerRef = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 640, height: 190 });
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const update = () => {
      const r = el.getBoundingClientRect();
      const nw = Math.max(320, Math.round(r.width)), nh = Math.max(165, Math.round(r.height));
      setSize(p => (p.width === nw && p.height === nh ? p : { width: nw, height: nh }));
    };
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const { width, height } = size;
  const plotW = Math.max(100, width - PAD.l - PAD.r), plotH = Math.max(80, height - PAD.t - PAD.b);
  const safePoints = points.length > 0 ? points : EMPTY_TIMELINE;

  const chart = useMemo(() => {
    let rawPeak = 0;
    for (const p of safePoints) for (const s of PULSE_SERIES) if (visibleSeries[s.key] && p[s.field] > rawPeak) rawPeak = p[s.field];
    const yMax = Math.ceil(Math.max(4, rawPeak) * 1.18), n = safePoints.length, baseNum = PAD.t + plotH, baseStr = baseNum.toFixed(1);
    const xs = safePoints.map((_, i) => (n === 1 ? PAD.l + plotW / 2 : PAD.l + (i / (n - 1)) * plotW));
    const seriesData = PULSE_SERIES.map(s => {
      const visible = visibleSeries[s.key];
      const coords = safePoints.map((p, i) => ({ x: xs[i]!, y: baseNum - (Math.max(0, p[s.field]) / yMax) * plotH }));
      const line = visible ? buildMonotonePath(coords) : '';
      return { ...s, visible, coords, line, area: visible ? closeAreaPath(line, coords, baseStr) : '' };
    });
    const stride = Math.max(1, Math.ceil(n / Math.max(5, Math.floor(plotW / 76))));
    const xTicks = safePoints.flatMap((p, idx) => (idx % stride === 0 || idx === n - 1 ? [{ idx, x: xs[idx]!, label: p.label }] : []));
    return { yMax, peakValue: rawPeak, xs, seriesData, xTicks };
  }, [safePoints, visibleSeries, plotW, plotH]);

  const handlePointerMove = useCallback((e: React.PointerEvent<SVGSVGElement>) => {
    if (safePoints.length === 0) return;
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return;
    const relX = (e.clientX - rect.left) * (width / rect.width) - PAD.l;
    if (relX < -12 || relX > plotW + 12) return setHoverIdx(null);
    const idx = safePoints.length <= 1 ? 0 : Math.round(Math.min(1, Math.max(0, relX / plotW)) * (safePoints.length - 1));
    setHoverIdx(p => (p === idx ? p : idx));
  }, [safePoints.length, width, plotW]);

  const clampedHover = hoverIdx !== null && hoverIdx < safePoints.length ? hoverIdx : null;
  const hovered = clampedHover !== null ? safePoints[clampedHover] : null;
  const hoveredX = clampedHover !== null ? (chart.xs[clampedHover] ?? 0) : 0;
  const lastIdx = safePoints.length - 1, liveEdgeX = chart.xs[lastIdx] ?? PAD.l + plotW;

  return (
    <div
      ref={containerRef}
      tabIndex={0}
      aria-label={t('warRoom.pulseTitle')}
      onKeyDown={e => {
        if (safePoints.length === 0) return;
        if (e.key === 'ArrowRight') { e.preventDefault(); setHoverIdx(p => (p === null ? 0 : Math.min(safePoints.length - 1, p + 1))); }
        else if (e.key === 'ArrowLeft') { e.preventDefault(); setHoverIdx(p => (p === null ? safePoints.length - 1 : Math.max(0, p - 1))); }
        else if (e.key === 'Escape' && hoverIdx !== null) { e.preventDefault(); setHoverIdx(null); }
      }}
      onBlur={() => setHoverIdx(null)}
      className="relative h-full min-h-[175px] w-full overflow-hidden outline-none focus-visible:ring-1 focus-visible:ring-sky-400/50"
    >
      {clampedHover === null && (
        <div className="pointer-events-none absolute overflow-hidden" style={{ left: `${(PAD.l / width) * 100}%`, right: `${(PAD.r / width) * 100}%`, top: `${(PAD.t / height) * 100}%`, bottom: `${(PAD.b / height) * 100}%` }} aria-hidden="true">
          <div className="war-room-osc-scan h-full w-[12%]" />
        </div>
      )}
      {chart.peakValue > 0 && clampedHover === null && (
        <div className="pointer-events-none absolute top-1 left-10 z-10 flex items-center gap-2 font-mono text-[9.5px] text-slate-400 tnum">
          <span className="rounded-xs border border-sky-500/20 bg-slate-950/75 px-1.5 py-0.5 text-sky-300/90">{t('warRoom.pulsePeak', { peak: formatNumber(chart.peakValue) })}</span>
        </div>
      )}

      <svg viewBox={`0 0 ${width} ${height}`} className="h-full w-full select-none" onPointerMove={handlePointerMove} onPointerLeave={() => setHoverIdx(null)}>
        <defs>
          {PULSE_SERIES.map(s => (
            <linearGradient key={s.key} id={`${s.key}-fill-${uid}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={s.color} stopOpacity={s.fillTop} /><stop offset="100%" stopColor={s.color} stopOpacity={s.fillBot} />
            </linearGradient>
          ))}
        </defs>

        {PULSE_GRID.map(step => {
          const y = PAD.t + plotH - step * plotH;
          return (
            <g key={step}>
              <line x1={PAD.l} y1={y} x2={width - PAD.r} y2={y} stroke="var(--wr-grid)" strokeDasharray={step === 0 ? undefined : '2 4'} />
              <text x={PAD.l - 8} y={y + 3} textAnchor="end" className="fill-slate-500 font-mono text-[10px] tnum">{Math.round(step * chart.yMax)}</text>
            </g>
          );
        })}

        <line x1={liveEdgeX} y1={PAD.t} x2={liveEdgeX} y2={PAD.t + plotH} stroke="var(--wr-sky)" strokeOpacity="0.22" strokeDasharray="2 3" />
        <text x={liveEdgeX - 4} y={PAD.t - 4} textAnchor="end" className="fill-sky-400/80 font-mono text-[8.5px] font-semibold tracking-widest">{t('warRoom.pulseLiveNow')}</text>

        {chart.seriesData.map(s => s.visible && <path key={`a-${s.key}`} d={s.area} fill={`url(#${s.key}-fill-${uid})`} />)}
        {chart.seriesData.map(s => s.visible && <path key={`l-${s.key}`} d={s.line} fill="none" stroke={s.color} strokeWidth={s.strokeW} strokeLinecap="round" />)}
        {chart.seriesData.map(s => {
          const pt = s.coords[lastIdx];
          return s.visible && pt ? (
            <g key={`b-${s.key}`}>
              <circle cx={pt.x} cy={pt.y} r={s.haloR} fill={s.color} opacity="0.28" className={s.haloCls} style={'haloDelay' in s ? { animationDelay: s.haloDelay } : undefined} />
              <circle cx={pt.x} cy={pt.y} r={s.dotR} fill={s.dotColor} />
            </g>
          ) : null;
        })}
        {clampedHover !== null && (
          <g>
            <line x1={hoveredX} y1={PAD.t} x2={hoveredX} y2={PAD.t + plotH} stroke="var(--wr-crosshair)" strokeDasharray="2 3" />
            {chart.seriesData.map(s => {
              const pt = s.coords[clampedHover];
              return s.visible && pt ? <circle key={`h-${s.key}`} cx={pt.x} cy={pt.y} r="4" fill={s.color} stroke="var(--wr-dot-stroke)" strokeWidth="1.5" /> : null;
            })}
          </g>
        )}
        {chart.xTicks.map(tick => (
          <text key={`${tick.label}-${tick.idx}`} x={tick.x} y={height - 5} textAnchor="middle" className="fill-slate-500 font-mono text-[10px] tnum">{tick.label}</text>
        ))}
      </svg>

      {hovered && clampedHover !== null && (
        <div
          className="war-room-tooltip pointer-events-none absolute top-2 z-20 rounded-md border px-3 py-2 text-[11px] shadow-2xl"
          style={{
            left: hoveredX > width * 0.62 ? undefined : `${Math.min(68, (hoveredX / width) * 100 + 2)}%`,
            right: hoveredX > width * 0.62 ? `${Math.max(3, ((width - hoveredX) / width) * 100 + 2)}%` : undefined,
          }}
        >
          <div className="mb-1 border-b border-sky-500/15 pb-1 font-mono text-[10.5px] font-semibold text-sky-200">{hovered.label}</div>
          <div className="grid grid-cols-2 gap-x-4 gap-y-0.5 font-mono tnum">
            <span className="text-sky-300">{t('warRoom.pulseLegendSent')}: {hovered.sent}</span>
            <span className="text-indigo-300">{t('warRoom.pulseLegendOpen')}: {hovered.opened}</span>
            <span className="text-amber-300">{t('warRoom.pulseLegendClick')}: {hovered.clicked}</span>
            <span className="text-rose-300">{t('warRoom.pulseLegendSubmit')}: {hovered.submitted}</span>
          </div>
        </div>
      )}
    </div>
  );
});

const OS_PALETTE = ['var(--wr-sky)', 'var(--wr-indigo)', 'var(--wr-emerald)', 'var(--wr-amber)', 'var(--wr-rose)', 'var(--wr-slate)'];
const DONUT_R = 29, DONUT_CIRC = 2 * Math.PI * DONUT_R;

export const DeviceDonutRing = memo(function DeviceDonutRing({ devices }: { devices: WarRoomDeviceStat[] }) {
  const { t } = useT();
  const { total, segments } = useMemo(() => {
    const sum = devices.reduce((acc, d) => acc + d.count, 0);
    if (sum === 0) return { total: 0, segments: [] as Array<{ os: string; seg: number; dashOffset: number; color: string }> };
    let offset = 0;
    return {
      total: sum,
      segments: devices.slice(0, 5).map((d, i) => {
        const seg = (d.count / sum) * DONUT_CIRC, out = { os: d.os, seg, dashOffset: -offset, color: OS_PALETTE[i % OS_PALETTE.length]! };
        offset += seg;
        return out;
      }),
    };
  }, [devices]);

  if (devices.length === 0 || total === 0) {
    return <div className="flex h-20 items-center justify-center text-xs text-slate-500">{t('warRoom.devicesEmpty')}</div>;
  }

  return (
    <div className="flex items-center gap-3.5">
      <div className="relative h-[78px] w-[78px] shrink-0">
        <svg viewBox="0 0 80 80" className="h-full w-full overflow-visible" aria-hidden="true">
          <g className="war-room-orbit-slow"><circle cx={40} cy={40} r={37} fill="none" stroke="var(--wr-sky)" strokeOpacity="0.28" strokeWidth="1" strokeDasharray="4 6 1 6" /></g>
          <g transform="rotate(-90 40 40)">
            <circle cx={40} cy={40} r={DONUT_R} fill="none" stroke="var(--wr-track)" strokeWidth="6.5" />
            {segments.map(s => <circle key={s.os} cx={40} cy={40} r={DONUT_R} fill="none" stroke={s.color} strokeWidth="6.5" strokeDasharray={`${Math.max(0, s.seg - 1.5)} ${DONUT_CIRC}`} strokeDashoffset={s.dashOffset} className="transition-[stroke-dasharray,stroke-dashoffset] duration-700 ease-out" />)}
          </g>
        </svg>
        <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center font-mono tnum">
          <span className="text-sm font-bold text-slate-100">{formatNumber(total)}</span>
          <span className="text-[8px] tracking-widest text-sky-400/75">{t('warRoom.devicesShort')}</span>
        </div>
      </div>
      <div className="min-w-0 flex-1 space-y-1">
        {devices.slice(0, 4).map((d, i) => (
          <div key={d.os} className="flex items-center justify-between gap-2 text-[11px]">
            <span className="flex min-w-0 items-center gap-1.5 text-slate-200">
              <span className="h-2 w-2 shrink-0 rounded-xs" style={{ backgroundColor: OS_PALETTE[i % OS_PALETTE.length] }} />
              <span className="truncate font-medium">{d.os}</span>
            </span>
            <span className="shrink-0 font-mono text-[10.5px] text-slate-400 tnum">
              <span className="font-semibold text-slate-200">{d.pct.toFixed(0)}%</span> <span className="text-slate-500">({formatNumber(d.count)})</span>
            </span>
          </div>
        ))}
      </div>
    </div>
  );
});

export const KpiSparkline = memo(function KpiSparkline({ values, colorVar }: { values: number[]; colorVar: string }) {
  const uid = useId();
  const { linePath, areaPath, lastPt } = useMemo(() => {
    const slice = values.length > 16 ? values.slice(-16) : values;
    if (slice.length < 2) return { linePath: '', areaPath: '', lastPt: null as { x: number; y: number } | null };
    const peak = Math.max(1, ...slice);
    const coords = slice.map((v, i) => ({ x: (i / (slice.length - 1)) * 64 + 1, y: 19 - (Math.max(0, v) / peak) * 16 }));
    const lp = buildMonotonePath(coords);
    return { linePath: lp, areaPath: closeAreaPath(lp, coords, '21.0'), lastPt: coords[coords.length - 1] ?? null };
  }, [values]);

  if (!linePath || !lastPt) return null;
  return (
    <svg viewBox="0 0 68 22" className="h-[22px] w-[68px] shrink-0 overflow-visible" aria-hidden="true">
      <defs>
        <linearGradient id={`spark-${uid}`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={`var(${colorVar})`} stopOpacity="0.38" /><stop offset="100%" stopColor={`var(${colorVar})`} stopOpacity="0" />
        </linearGradient>
      </defs>
      <path d={areaPath} fill={`url(#spark-${uid})`} />
      <path d={linePath} fill="none" stroke={`var(${colorVar})`} strokeWidth="1.5" strokeLinecap="round" />
      <circle cx={lastPt.x} cy={lastPt.y} r="3.8" fill={`var(${colorVar})`} opacity="0.3" className="war-room-blip-pulse" />
      <circle cx={lastPt.x} cy={lastPt.y} r="1.9" fill={`var(${colorVar})`} />
    </svg>
  );
});
