import {
  ArrowRight, CheckCircle2, Circle, FolderTree, Hammer, KeyRound, ShieldCheck, Zap,
} from 'lucide-react';
import {
  Alert, Badge, Button, Card, CardContent, CardHeader, CardTitle, CopyButton,
  Field, Input,
} from '@/design-system';
import type {
  BuildCheckResponse, KeyringResponse, PackagingProfileConfig,
} from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import type { BuildResultSummary } from './BuilderRecipePanel';
import { sampleDeliveryPath } from './builderShared';

interface ReadinessItem {
  key: string;
  label: string;
  ready: boolean;
  dirty?: boolean;
  detail: string;
  actionLabel?: string;
  onClick?: () => void;
}

interface BuilderLiveDeckProps {
  readiness: ReadinessItem[];
  missingSteps?: string[];
  packagingDraft: PackagingProfileConfig;
  recipeId: string;
  recipeDirty?: boolean;
  targetLabel: string;
  expiresInSec: number;
  checkResult: BuildCheckResponse | null;
  buildResult: BuildResultSummary | null;
  keyring?: KeyringResponse;
  busy: string;
  onTargetLabelChange: (v: string) => void;
  onExpiresInSecChange: (v: number) => void;
  onPrecheck: () => void;
  onRunBuild: () => void;
  onOpenKeyring: () => void;
}

const QUICK_LABELS = ['test@example.test', 'qa-win11', 'canary-01'] as const;

export function BuilderLiveDeck({
  readiness, missingSteps = [], packagingDraft, recipeId, recipeDirty, targetLabel, expiresInSec,
  checkResult, buildResult, keyring, busy,
  onTargetLabelChange, onExpiresInSecChange, onPrecheck, onRunBuild, onOpenKeyring,
}: BuilderLiveDeckProps) {
  const { t } = useT();
  const readyCount = readiness.filter(r => r.ready).length;
  const container = packagingDraft.delivery.container;
  const previewPaths = sampleDeliveryPath(
    packagingDraft.delivery.nodes ?? [],
    targetLabel.trim() || 'alice@example.test',
    container?.password_mode === 'per_target' ? 'PER-TARGET' : (container?.password || ''),
  );
  const entryId = packagingDraft.delivery.entry || packagingDraft.delivery.nodes?.[0]?.id;

  return (
    <div className="space-y-4 xl:sticky xl:top-6">
      {/* Readiness Checklist */}
      <Card>
        <CardHeader className="px-4 py-3">
          <div className="flex items-center gap-2">
            <ShieldCheck className="h-4 w-4 text-brand" aria-hidden />
            <CardTitle>{t('builder.v4.readinessTitle')}</CardTitle>
          </div>
          <Badge size="sm" tone={readyCount === readiness.length ? 'success' : 'neutral'}>
            {readyCount} / {readiness.length}
          </Badge>
        </CardHeader>
        <CardContent className="space-y-1.5 px-3 py-3">
          {readiness.map(item => (
            <button
              key={item.key}
              type="button"
              onClick={item.onClick}
              disabled={!item.onClick}
              className={cn(
                'flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition-colors',
                item.onClick ? 'hover:bg-surface-hover/70' : 'cursor-default',
              )}
            >
              <span className="flex min-w-0 items-center gap-2">
                {item.ready ? (
                  <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" aria-hidden />
                ) : (
                  <Circle className="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden />
                )}
                <span className="truncate font-medium text-ink">{item.label}</span>
              </span>
              <span className="flex shrink-0 items-center gap-1.5">
                {item.dirty && (
                  <Badge size="sm" tone="warning">{t('builder.v4.dirtyBadge')}</Badge>
                )}
                {!item.ready && item.actionLabel && item.onClick ? (
                  <span className="inline-flex items-center gap-0.5 text-[11px] font-medium text-brand-ink">
                    {item.actionLabel}
                    <ArrowRight className="h-3 w-3" aria-hidden />
                  </span>
                ) : (
                  <span className="max-w-28 truncate font-mono text-[11px] text-ink-muted" title={item.detail}>
                    {item.detail}
                  </span>
                )}
              </span>
            </button>
          ))}
        </CardContent>
      </Card>

      {/* Live Build Plan & Delivery Preview */}
      <Card>
        <CardHeader className="px-4 py-3">
          <div className="flex items-center gap-2">
            <FolderTree className="h-4 w-4 text-brand" aria-hidden />
            <CardTitle>{t('builder.v4.buildPlan')}</CardTitle>
          </div>
          <Button size="xs" variant="secondary" loading={busy === 'check'} disabled={!recipeId} onClick={onPrecheck}>
            <CheckCircle2 className="h-3 w-3" />
            {t('builder.build.check')}
          </Button>
        </CardHeader>
        <CardContent className="space-y-3 px-4 py-3.5">
          {checkResult?.ok && (
            <div className="space-y-2 rounded-lg border border-border bg-surface-muted/30 p-2.5 text-[11px]">
              <div className="flex flex-wrap items-center justify-between gap-1.5">
                <Badge size="sm" tone={checkResult.cache_tier === 'L1' ? 'success' : checkResult.cache_tier === 'L0' ? 'info' : 'neutral'}>
                  <Zap className="h-3 w-3" />
                  {checkResult.cache_tier === 'L1'
                    ? t('builder.v4.hitTierL1')
                    : checkResult.cache_tier === 'L0'
                      ? t('builder.v4.hitTierL0')
                      : (checkResult.cache_warm ? t('builder.v4.cacheWarm') : t('builder.v4.cacheCold'))}
                </Badge>
                {checkResult.arch && <Badge size="sm" tone="neutral">{checkResult.arch}</Badge>}
              </div>
              <div className="font-mono text-ink-secondary">
                {checkResult.callback_host}:{checkResult.callback_port}
              </div>
              {(checkResult.p50_total_ms ?? 0) > 0 && (
                <div className="space-y-1 text-ink-muted">
                  <div>{t('builder.v4.p50Total', { ms: checkResult.p50_total_ms ?? 0 })}</div>
                  {checkResult.p50_stage_ms && Object.keys(checkResult.p50_stage_ms).length > 0 && (
                    <div className="flex flex-wrap gap-1 font-mono text-[10px]">
                      {Object.entries(checkResult.p50_stage_ms).map(([k, v]) => (
                        <span key={k} className="rounded bg-surface px-1.5 py-0.5 text-ink-secondary">
                          {k}={v}ms
                        </span>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </div>
          )}
          {checkResult && !checkResult.ok && (
            <Alert tone="warning" title={checkResult.error ?? ''} />
          )}

          {/* Delivery Tree */}
          <div className="space-y-1 rounded-lg border border-border bg-surface-muted/20 p-2.5 font-mono text-[11px]">
            {(packagingDraft.delivery.nodes ?? []).map((n, idx) => (
              <div key={n.id || idx} className="flex items-center justify-between gap-2">
                <span className={cn('truncate', n.id === entryId ? 'font-semibold text-brand-ink' : 'text-ink-secondary')}>
                  {previewPaths[idx] ?? n.filename ?? n.id}
                </span>
                <Badge size="sm" tone={n.id === entryId ? 'brand' : 'neutral'}>{n.type}</Badge>
              </div>
            ))}
            {container?.type === 'zip' && (
              <div className="mt-1 flex items-center justify-between gap-2 border-t border-border/60 pt-1.5 text-ink-muted">
                <span className="truncate">ZIP · {container.filename || 'package.zip'}</span>
                <Badge size="sm" tone={container.encryption === 'aes256' ? 'warning' : 'neutral'}>
                  {container.encryption || 'none'}
                </Badge>
              </div>
            )}
          </div>
        </CardContent>
      </Card>

      {/* Execute Build Card */}
      <Card>
        <CardHeader className="px-4 py-3">
          <div className="flex items-center gap-2">
            <Hammer className="h-4 w-4 text-brand" aria-hidden />
            <CardTitle>{t('builder.build.title')}</CardTitle>
          </div>
        </CardHeader>
        <CardContent className="space-y-3 px-4 py-3.5">
          <Field label={t('builder.build.targetLabel')}>
            <div className="space-y-1.5">
              <Input value={targetLabel} onChange={e => onTargetLabelChange(e.target.value)} />
              <div className="flex flex-wrap items-center gap-1">
                <span className="text-[10px] text-ink-muted">{t('builder.build.quickLabel')}</span>
                {QUICK_LABELS.map(lbl => (
                  <button
                    key={lbl}
                    type="button"
                    onClick={() => onTargetLabelChange(lbl)}
                    className="rounded border border-border bg-surface-muted/50 px-1.5 py-0.5 font-mono text-[10px] text-ink-muted hover:border-brand hover:text-ink"
                  >
                    {lbl}
                  </button>
                ))}
              </div>
            </div>
          </Field>
          <Field label={t('builder.build.expiresInSec')}>
            <Input
              type="number"
              min={0}
              value={String(expiresInSec)}
              onChange={e => onExpiresInSecChange(Number(e.target.value) || 0)}
            />
          </Field>
          {recipeDirty && recipeId && (
            <Alert tone="warning" title={t('builder.v4.saveBeforeBuildHint')} />
          )}
          <Button
            size="md"
            variant="primary"
            className="w-full"
            loading={busy === 'build'}
            disabled={!recipeId || missingSteps.length > 0}
            onClick={onRunBuild}
          >
            <Hammer className="h-4 w-4" />
            {busy === 'build' ? t('builder.v4.building') : t('builder.build.action')}
          </Button>
          {missingSteps.length > 0 && (
            <p className="text-[11px] leading-relaxed text-ink-muted">
              {t('builder.guide.missingHint', { items: missingSteps.join(' · ') })}
            </p>
          )}

          {buildResult && (
            <div className="space-y-1.5 rounded-lg border border-success/40 bg-success-soft/30 p-3 text-[11px]">
              <div className="flex flex-wrap items-center justify-between gap-1.5">
                <Badge size="sm" tone="success" dot>{t('builder.v4.buildResult')}</Badge>
                <div className="flex items-center gap-1.5">
                  <Badge size="sm" tone="info">{t('builder.v4.hitTier')} {buildResult.hitTier || 'none'}</Badge>
                  <span className="font-mono text-ink-muted tnum">{buildResult.durationMs} ms</span>
                </div>
              </div>
              <div className="truncate font-medium text-ink" title={buildResult.filename}>{buildResult.filename}</div>
              <div className="flex items-center gap-1 font-mono text-ink-secondary">
                <span className="truncate">{buildResult.payloadId}</span>
                <CopyButton text={buildResult.payloadId} className="h-4 w-4 shrink-0" />
              </div>
              {buildResult.password && (
                <div className="flex items-center gap-1 text-ink-secondary">
                  <span>{t('builder.build.password')}:</span>
                  <code className="font-mono font-semibold text-ink">{buildResult.password}</code>
                  <CopyButton text={buildResult.password} className="h-4 w-4 shrink-0" />
                </div>
              )}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Envelope Keyring Quick Card */}
      {keyring && (
        <div className="flex items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3.5 py-2.5 text-xs shadow-xs">
          <div className="min-w-0">
            <div className="flex items-center gap-1.5 font-medium text-ink">
              <KeyRound className="h-3.5 w-3.5 text-brand" aria-hidden />
              <span>{t('builder.v4.keyringManage')}</span>
              <Badge size="sm" tone="neutral">{keyring.keys.length}</Badge>
            </div>
            <div className="mt-0.5 flex items-center gap-1 font-mono text-[10px] text-ink-muted">
              <span className="truncate">{keyring.active_key_id}</span>
              <CopyButton text={keyring.active_key_id} className="h-4 w-4 shrink-0" />
            </div>
          </div>
          <Button size="xs" variant="secondary" onClick={onOpenKeyring}>
            {t('builder.v4.keyringManage')}
          </Button>
        </div>
      )}
    </div>
  );
}
