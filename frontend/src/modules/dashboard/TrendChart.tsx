import { memo, useEffect, useId, useMemo, useRef, useState } from 'react';
import { TrendingUp } from 'lucide-react';
import type { EventDayCount } from '@/api/generated';
import { EmptyState } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

export interface TrendChartProps { data: EventDayCount[]; days?: number; }

const SERIES_LEGEND = [
  { key: 'sent', labelKey: 'dashboard.trend.sent', colorVar: 'var(--chart-1)' },
  { key: 'opened', labelKey: 'dashboard.trend.opened', colorVar: 'var(--chart-2)' },
  { key: 'clicked', labelKey: 'dashboard.trend.clicked', colorVar: 'var(--chart-3)' },
  { key: 'submitted', labelKey: 'dashboard.trend.submitted', colorVar: 'var(--chart-4)' },
] as const;

type SeriesKey = (typeof SERIES_LEGEND)[number]['key'];
type Point = { x: number; y: number };
const f1 = (n: number) => n.toFixed(1);
const CHART_H = 256;
const PAD = { top: 12, right: 14, bottom: 26, left: 40 };

function buildMonotonePath(pts: readonly Point[]): string {
  const n = pts.length;
  if (n === 0) return '';
  if (n === 1) return `M ${f1(pts[0]!.x)} ${f1(pts[0]!.y)}`;
  if (n === 2) return `M ${f1(pts[0]!.x)} ${f1(pts[0]!.y)} L ${f1(pts[1]!.x)} ${f1(pts[1]!.y)}`;
  const dx = Array.from({ length: n - 1 }, (_, i) => pts[i + 1]!.x - pts[i]!.x);
  const slope = dx.map((d, i) => (d !== 0 ? (pts[i + 1]!.y - pts[i]!.y) / d : 0));
  const m = Array.from({ length: n }, (_, i) => {
    if (i === 0) return slope[0]!;
    if (i === n - 1) return slope[n - 2]!;
    const [s0, s1] = [slope[i - 1]!, slope[i]!];
    if (s0 * s1 <= 0) return 0;
    const [w1, w2] = [2 * dx[i]! + dx[i - 1]!, dx[i]! + 2 * dx[i - 1]!];
    return (w1 + w2) / (w1 / s0 + w2 / s1);
  });
  let d = `M ${f1(pts[0]!.x)} ${f1(pts[0]!.y)}`;
  for (let i = 0; i < n - 1; i++) {
    const [p0, p1, h] = [pts[i]!, pts[i + 1]!, dx[i]! / 3];
    d += ` C ${f1(p0.x + h)} ${f1(p0.y + m[i]! * h)}, ${f1(p1.x - h)} ${f1(p1.y - m[i + 1]! * h)}, ${f1(p1.x)} ${f1(p1.y)}`;
  }
  return d;
}

function niceYAxisTicks(maxVal: number): { max: number; ticks: number[] } {
  if (maxVal <= 0) return { max: 4, ticks: [0, 1, 2, 3, 4] };
  const raw = maxVal / 4;
  const pow = 10 ** Math.floor(Math.log10(raw));
  const norm = raw / pow;
  const step = Math.max(1, Math.ceil((norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 5 ? 5 : 10) * pow));
  const max = Math.ceil(maxVal / step) * step;
  const ticks: number[] = [];
  for (let v = 0; v <= max; v += step) ticks.push(v);
  return { max, ticks };
}

export const TrendChart = memo(function TrendChart({ data, days = 7 }: TrendChartProps) {
  const { t } = useT();
  const uid = useId().replace(/:/g, '');
  const containerRef = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(640);
  const [hidden, setHidden] = useState<Set<SeriesKey>>(() => new Set());
  const [activeIdx, setActiveIdx] = useState<number | null>(null);

  const hasAny = useMemo(() => data.some(r => r.sent > 0 || r.opened > 0 || r.clicked > 0 || r.submitted > 0), [data]);

  useEffect(() => {
    const el = containerRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const measure = () => { const w = Math.round(el.getBoundingClientRect().width); if (w > 0) setWidth(w); };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [hasAny]);

  const toggleSeries = (key: SeriesKey) =>
    setHidden(prev => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else if (next.size < SERIES_LEGEND.length - 1) next.add(key);
      return next;
    });

  const visible = useMemo(() => SERIES_LEGEND.filter(s => !hidden.has(s.key)), [hidden]);
  const formatted = useMemo(() => data.map(r => ({ ...r, label: r.date.length >= 10 ? r.date.slice(5) : r.date })), [data]);
  const { max: yMax, ticks: yTicks } = useMemo(() => {
    let peak = 0;
    for (const r of formatted) for (const s of visible) peak = Math.max(peak, r[s.key]);
    return niceYAxisTicks(peak);
  }, [formatted, visible]);

  const plotW = Math.max(120, width - PAD.left - PAD.right);
  const plotH = CHART_H - PAD.top - PAD.bottom;
  const baselineY = PAD.top + plotH;
  const count = formatted.length;
  const xAt = (i: number) => (count <= 1 ? PAD.left + plotW / 2 : PAD.left + (i / (count - 1)) * plotW);
  const yAt = (v: number) => baselineY - (Math.max(0, v) / yMax) * plotH;

  const xTickIndices = useMemo(() => {
    const step = Math.max(1, Math.ceil(count / Math.max(2, Math.floor(plotW / 64))));
    const indices: number[] = [];
    for (let i = 0; i < count; i += step) indices.push(i);
    if (count > 1 && indices[indices.length - 1] !== count - 1) {
      if (PAD.left + plotW - (PAD.left + (indices[indices.length - 1]! / (count - 1)) * plotW) >= 42) indices.push(count - 1);
    }
    return indices;
  }, [count, plotW]);

  const seriesPaths = useMemo(() => {
    if (!hasAny || count === 0) return [];
    const baseStr = f1(baselineY);
    return visible.map(s => {
      const pts = formatted.map((row, idx) => ({
        x: count <= 1 ? PAD.left + plotW / 2 : PAD.left + (idx / (count - 1)) * plotW,
        y: baselineY - (Math.max(0, row[s.key]) / yMax) * plotH,
      }));
      const linePath = buildMonotonePath(pts);
      const areaPath = pts.length >= 2 ? `${linePath} L ${f1(pts[pts.length - 1]!.x)} ${baseStr} L ${f1(pts[0]!.x)} ${baseStr} Z` : '';
      return { ...s, pts, linePath, areaPath };
    });
  }, [hasAny, count, visible, formatted, plotW, plotH, baselineY, yMax]);

  if (data.length === 0 || !hasAny) {
    return <EmptyState icon={<TrendingUp className="h-5 w-5" />} title={t('dashboard.trend.emptyTitle', { days })} description={t('dashboard.trend.emptyDesc')} className="py-12" />;
  }

  const safeIdx = activeIdx != null && activeIdx < count ? activeIdx : null;
  const activeRow = safeIdx != null ? formatted[safeIdx] : null;
  const activeX = safeIdx != null ? xAt(safeIdx) : 0;

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5 text-xs text-ink-secondary">
        {SERIES_LEGEND.map(item => {
          const isHidden = hidden.has(item.key);
          return (
            <button
              key={item.key}
              type="button"
              aria-pressed={!isHidden}
              onClick={() => toggleSeries(item.key)}
              className={cn(
                'inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 transition-colors',
                isHidden ? 'border-transparent text-ink-muted/60 line-through hover:bg-surface-hover' : 'border-border/70 bg-surface-muted/40 text-ink-secondary hover:bg-surface-hover',
              )}
            >
              <span className={cn('h-2 w-2 rounded-full', isHidden && 'opacity-30')} style={{ backgroundColor: item.colorVar }} aria-hidden />
              <span>{t(item.labelKey)}</span>
            </button>
          );
        })}
      </div>

      <div ref={containerRef} className="relative h-64 w-full select-none">
        <svg
          width="100%"
          height={CHART_H}
          viewBox={`0 0 ${width} ${CHART_H}`}
          role="img"
          tabIndex={0}
          aria-label={t('dashboard.trend.title')}
          className="block overflow-visible rounded-md focus-visible:outline-2 focus-visible:outline-brand"
          onPointerMove={e => {
            const relX = e.clientX - e.currentTarget.getBoundingClientRect().left - PAD.left;
            if (relX < -12 || relX > plotW + 12) return setActiveIdx(null);
            const idx = count <= 1 ? 0 : Math.round(Math.min(1, Math.max(0, relX / plotW)) * (count - 1));
            setActiveIdx(prev => (prev === idx ? prev : idx));
          }}
          onPointerLeave={() => setActiveIdx(null)}
          onKeyDown={e => {
            if (e.key === 'ArrowRight') { e.preventDefault(); setActiveIdx(p => (p == null ? 0 : Math.min(count - 1, p + 1))); }
            else if (e.key === 'ArrowLeft') { e.preventDefault(); setActiveIdx(p => (p == null ? count - 1 : Math.max(0, p - 1))); }
            else if (e.key === 'Escape') setActiveIdx(null);
          }}
          onBlur={() => setActiveIdx(null)}
        >
          <defs>
            {SERIES_LEGEND.map(s => (
              <linearGradient key={s.key} id={`${uid}-${s.key}`} x1="0" y1="0" x2="0" y2="1">
                <stop offset="5%" stopColor={s.colorVar} stopOpacity={s.key === 'submitted' ? 0.24 : 0.2} />
                <stop offset="95%" stopColor={s.colorVar} stopOpacity={0} />
              </linearGradient>
            ))}
          </defs>
          {yTicks.map(tick => {
            const y = yAt(tick);
            return (
              <g key={tick}>
                <line x1={PAD.left} x2={PAD.left + plotW} y1={y} y2={y} stroke="var(--chart-grid)" strokeDasharray="3 3" />
                <text x={PAD.left - 8} y={y + 3.5} textAnchor="end" fontSize="11" fill="var(--ink-muted)" className="tnum">{tick}</text>
              </g>
            );
          })}
          {xTickIndices.map(idx => (
            <text key={idx} x={xAt(idx)} y={CHART_H - 6} textAnchor="middle" fontSize="11" fill="var(--ink-muted)" className="tnum">{formatted[idx]!.label}</text>
          ))}
          {seriesPaths.map(s => (
            <g key={s.key}>
              {s.areaPath && <path d={s.areaPath} fill={`url(#${uid}-${s.key})`} />}
              <path d={s.linePath} fill="none" stroke={s.colorVar} strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" />
            </g>
          ))}
          {safeIdx != null && (
            <g>
              <line x1={activeX} x2={activeX} y1={PAD.top} y2={baselineY} stroke="var(--border-strong)" strokeDasharray="3 3" />
              {seriesPaths.map(s => {
                const pt = s.pts[safeIdx];
                return pt ? <circle key={s.key} cx={pt.x} cy={pt.y} r={3.5} fill="var(--surface)" stroke={s.colorVar} strokeWidth={2} /> : null;
              })}
            </g>
          )}
        </svg>

        {activeRow && (
          <div
            role="status"
            aria-live="polite"
            className="pointer-events-none absolute top-2 z-10 min-w-[144px] rounded-lg border border-border-strong bg-surface/95 px-3 py-2 text-xs shadow-[var(--shadow-popover)] backdrop-blur-sm"
            style={activeX > width * 0.62 ? { right: Math.max(8, width - activeX + 12) } : { left: Math.min(width - 156, Math.max(PAD.left + 8, activeX + 12)) }}
          >
            <div className="mb-1.5 font-medium text-ink-secondary tnum">{activeRow.date}</div>
            <div className="space-y-1">
              {visible.map(s => (
                <div key={s.key} className="flex items-center justify-between gap-4">
                  <span className="inline-flex items-center gap-1.5 text-ink-secondary">
                    <span className="h-2 w-2 rounded-full" style={{ backgroundColor: s.colorVar }} aria-hidden />{t(s.labelKey)}
                  </span>
                  <span className="font-mono font-medium text-ink tnum">{activeRow[s.key]}</span>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    </div>
  );
});
