import { memo, useId, useMemo } from 'react';
import { buildMonotonePath } from '@/lib/chartPath';

export interface KpiSparklineProps {
  values: readonly number[];
  /** CSS variable or color value, e.g. `var(--brand)` or `--brand` (auto-wrapped in `var(...)` when prefixed with `--`). */
  colorVar: string;
  /** `card` renders the 88x38 dashboard card sparkline with flat baseline when empty; `pulse` renders the 68x22 war-room live blip sparkline. */
  variant?: 'card' | 'pulse';
}

const CARD_W = 88;
const CARD_H = 38;

function resolveColor(colorVar: string): string {
  return colorVar.startsWith('--') ? `var(${colorVar})` : colorVar;
}

export const KpiSparkline = memo(function KpiSparkline({
  values,
  colorVar,
  variant = 'card',
}: KpiSparklineProps) {
  const uid = useId().replace(/:/g, '');
  const color = resolveColor(colorVar);

  const computed = useMemo(() => {
    const slice = variant === 'pulse' && values.length > 16 ? values.slice(-16) : values;
    const peak = slice.length > 0 ? Math.max(...slice) : 0;
    if (slice.length < 2 || (variant === 'card' && peak <= 0)) {
      return null;
    }
    if (variant === 'pulse') {
      const denom = Math.max(1, peak);
      const pts = slice.map((v, i) => ({
        x: (i / (slice.length - 1)) * 64 + 1,
        y: 19 - (Math.max(0, v) / denom) * 16,
      }));
      const linePath = buildMonotonePath(pts);
      const first = pts[0]!;
      const last = pts[pts.length - 1]!;
      const areaPath = `${linePath} L ${last.x.toFixed(1)} 21.0 L ${first.x.toFixed(1)} 21.0 Z`;
      return { linePath, areaPath, last };
    }
    const padX = 3;
    const padTop = 5;
    const padBottom = 3;
    const plotW = CARD_W - padX * 2;
    const plotH = CARD_H - padTop - padBottom;
    const baseY = CARD_H - padBottom;
    const pts = slice.map((v, i) => ({
      x: padX + (i / (slice.length - 1)) * plotW,
      y: baseY - (Math.max(0, v) / peak) * plotH,
    }));
    const linePath = buildMonotonePath(pts);
    const first = pts[0]!;
    const last = pts[pts.length - 1]!;
    const areaPath = `${linePath} L ${last.x.toFixed(1)} ${baseY.toFixed(1)} L ${first.x.toFixed(1)} ${baseY.toFixed(1)} Z`;
    return { linePath, areaPath, last };
  }, [values, variant]);

  if (variant === 'pulse') {
    if (!computed) return null;
    return (
      <svg viewBox="0 0 68 22" className="h-[22px] w-[68px] shrink-0 overflow-visible" aria-hidden="true">
        <defs>
          <linearGradient id={`kpi-sp-${uid}`} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={color} stopOpacity="0.38" />
            <stop offset="100%" stopColor={color} stopOpacity="0" />
          </linearGradient>
        </defs>
        <path d={computed.areaPath} fill={`url(#kpi-sp-${uid})`} />
        <path d={computed.linePath} fill="none" stroke={color} strokeWidth="1.5" strokeLinecap="round" />
        <circle cx={computed.last.x} cy={computed.last.y} r="3.8" fill={color} opacity="0.3" className="war-room-blip-pulse" />
        <circle cx={computed.last.x} cy={computed.last.y} r="1.9" fill={color} />
      </svg>
    );
  }

  if (!computed) {
    return (
      <svg width={CARD_W} height={CARD_H} viewBox={`0 0 ${CARD_W} ${CARD_H}`} className="block overflow-visible">
        <line
          x1={4} y1={CARD_H - 8} x2={CARD_W - 4} y2={CARD_H - 8}
          stroke={color} strokeWidth={1.5} strokeDasharray="3 3" strokeOpacity={0.3} strokeLinecap="round"
        />
      </svg>
    );
  }

  return (
    <svg width={CARD_W} height={CARD_H} viewBox={`0 0 ${CARD_W} ${CARD_H}`} className="block overflow-visible">
      <defs>
        <linearGradient id={`kpi-sp-${uid}`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={color} stopOpacity={0.24} />
          <stop offset="100%" stopColor={color} stopOpacity={0.01} />
        </linearGradient>
      </defs>
      <path d={computed.areaPath} fill={`url(#kpi-sp-${uid})`} />
      <path d={computed.linePath} fill="none" stroke={color} strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round" />
      <circle cx={computed.last.x} cy={computed.last.y} r={2.2} fill={color} />
    </svg>
  );
});
