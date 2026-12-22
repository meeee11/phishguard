import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { RefreshCw, TrendingUp } from 'lucide-react';
import { getOrgUnitRiskTrend } from '@/api/audience';
import { getErrorMessage } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import { Button, Card, CardContent, CardHeader, CardTitle, EmptyState, Skeleton } from '@/design-system';
import { useT } from '@/i18n';
import { formatDateTime } from '@/lib/format';

const CHART_W = 680;
const CHART_H = 190;
const PAD = { top: 16, right: 20, bottom: 28, left: 38 };
const PLOT_W = CHART_W - PAD.left - PAD.right;
const PLOT_H = CHART_H - PAD.top - PAD.bottom;

const SERIES = [
  { yKey: 'yOpen', rate: 'open_rate', count: 'opened', stroke: 'var(--info)', bg: 'bg-info', ink: 'text-info-ink', label: 'campaign.compare.openRate' },
  { yKey: 'yClick', rate: 'click_rate', count: 'clicked', stroke: 'var(--warning)', bg: 'bg-warning', ink: 'text-warning-ink', label: 'campaign.compare.clickRate' },
  { yKey: 'ySubmit', rate: 'submit_rate', count: 'submitted', stroke: 'var(--risk)', bg: 'bg-risk', ink: 'text-risk-ink', label: 'campaign.compare.submitRate' },
] as const;

export function OrgRiskTrendChart({ orgUnitId }: { orgUnitId: string }) {
  const { t } = useT();
  const navigate = useNavigate();
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  const trendQuery = useQuery({
    queryKey: queryKeys.orgUnits.riskTrend(orgUnitId),
    queryFn: () => getOrgUnitRiskTrend(orgUnitId, 12),
    enabled: Boolean(orgUnitId),
  });

  const points = useMemo(() => trendQuery.data?.points ?? [], [trendQuery.data?.points]);
  const coords = useMemo(() => {
    const yFor = (v: number) => PAD.top + PLOT_H - (Math.max(0, Math.min(100, v)) / 100) * PLOT_H;
    return points.map((point, idx) => ({
      point,
      x: points.length <= 1 ? PAD.left + PLOT_W / 2 : PAD.left + (idx / (points.length - 1)) * PLOT_W,
      yOpen: yFor(point.open_rate),
      yClick: yFor(point.click_rate),
      ySubmit: yFor(point.submit_rate),
    }));
  }, [points]);

  if (trendQuery.isLoading) return <Skeleton className="mb-6 h-52 w-full rounded-xl" />;
  const active = hoverIdx !== null ? coords[hoverIdx] : null;

  return (
    <Card className="mb-6">
      <CardHeader className="py-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle className="flex items-center gap-2 text-xs font-semibold">
            <TrendingUp className="h-4 w-4 text-brand-ink" />{t('audience.org.riskTrendTitle')}
          </CardTitle>
          {trendQuery.isError ? (
            <Button size="sm" variant="secondary" onClick={() => void trendQuery.refetch()}>
              <RefreshCw className="h-3.5 w-3.5" />{t('common.retry')}
            </Button>
          ) : (
            <div className="flex flex-wrap items-center gap-3 text-[11px] text-ink-secondary">
              {SERIES.map(s => (
                <span key={s.yKey} className="inline-flex items-center gap-1.5">
                  <span className={`h-2 w-2 rounded-full ${s.bg}`} />{t(s.label)}
                </span>
              ))}
            </div>
          )}
        </div>
      </CardHeader>
      <CardContent className="pt-0">
        {trendQuery.isError ? (
          <p className="text-xs text-danger-ink">{getErrorMessage(trendQuery.error)}</p>
        ) : points.length === 0 ? (
          <EmptyState title={t('audience.org.riskTrendEmpty')} className="py-6" />
        ) : (
          <div className="relative">
            <svg viewBox={`0 0 ${CHART_W} ${CHART_H}`} className="h-48 w-full overflow-visible" role="img" aria-label={t('audience.org.riskTrendTitle')} onMouseLeave={() => setHoverIdx(null)}>
              {[0, 25, 50, 75, 100].map(pct => {
                const y = PAD.top + PLOT_H - (pct / 100) * PLOT_H;
                return (
                  <g key={pct}>
                    <line x1={PAD.left} y1={y} x2={CHART_W - PAD.right} y2={y} stroke="var(--border)" strokeDasharray={pct === 0 ? undefined : '3 3'} />
                    <text x={PAD.left - 6} y={y + 3} textAnchor="end" className="fill-ink-muted font-mono text-[9px]">{pct}%</text>
                  </g>
                );
              })}
              {points.length > 1 && SERIES.map(s => (
                <polyline key={s.yKey} fill="none" stroke={s.stroke} strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" points={coords.map(c => `${c.x.toFixed(1)},${c[s.yKey].toFixed(1)}`).join(' ')} />
              ))}
              {coords.map((c, idx) => (
                <g key={c.point.campaign_id} className="cursor-pointer" onMouseEnter={() => setHoverIdx(idx)} onClick={() => void navigate(`/campaigns/${c.point.campaign_id}`)}>
                  {hoverIdx === idx && <line x1={c.x} y1={PAD.top} x2={c.x} y2={CHART_H - PAD.bottom} stroke="var(--border-strong)" strokeDasharray="2 2" />}
                  {SERIES.map(s => <circle key={s.yKey} cx={c.x} cy={c[s.yKey]} r={hoverIdx === idx ? 4.5 : 3} fill={s.stroke} />)}
                  <rect x={c.x - 16} y={PAD.top} width={32} height={PLOT_H} fill="transparent" />
                  <text x={c.x} y={CHART_H - 8} textAnchor="middle" className="fill-ink-muted text-[9px]">
                    {c.point.campaign_name.length > 10 ? `${c.point.campaign_name.slice(0, 9)}…` : c.point.campaign_name}
                  </text>
                </g>
              ))}
            </svg>
            {active && (
              <div className="pointer-events-none absolute top-2 right-3 rounded-lg border border-border bg-surface/95 px-3 py-2 text-[11px] shadow-md backdrop-blur-xs">
                <div className="font-medium text-ink">{active.point.campaign_name}</div>
                <div className="text-ink-muted">{formatDateTime(active.point.created_at)}</div>
                <div className="mt-1 space-y-0.5 font-mono tnum">
                  {SERIES.map(s => {
                    const denom = active.point.sent > 0 ? active.point.sent : active.point.targets;
                    return (
                      <div key={s.yKey} className={s.ink}>{t(s.label)}: {active.point[s.rate].toFixed(1)}% ({active.point[s.count]}/{denom})</div>
                    );
                  })}
                </div>
              </div>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
