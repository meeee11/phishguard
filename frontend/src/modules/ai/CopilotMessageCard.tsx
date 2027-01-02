import {
  AlertTriangle, ArrowUpRight, Check, CheckCircle2, Info, Loader2,
  ShieldAlert, ShieldCheck, Wrench, X, XCircle,
} from 'lucide-react';
import { Button, CopyButton } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import {
  formatArgPreviewValue, getToolLabel,
  type PendingActionItem, type TimelineMessage,
} from './copilotToolLabels';

interface CopilotMessageCardProps {
  msg: TimelineMessage;
  streaming: boolean;
  onNavigate: (route: string) => void;
  onActionDecision: (bubbleId: number, action: PendingActionItem, decision: 'approve' | 'reject') => void;
}

export function CopilotMessageCard({
  msg, streaming, onNavigate, onActionDecision,
}: CopilotMessageCardProps) {
  const { t, locale } = useT();
  const hasArtifacts =
    (msg.toolSteps?.length ?? 0) > 0 ||
    (msg.actions?.length ?? 0) > 0 ||
    (msg.blocked?.length ?? 0) > 0 ||
    Boolean(msg.notice);

  return (
    <div
      className={cn(
        'rounded-xl border px-3 py-2.5 text-xs leading-relaxed',
        msg.role === 'user'
          ? 'ml-6 border-brand-border/60 bg-brand-soft/35 text-ink'
          : 'mr-2 space-y-2.5 border-border bg-surface-muted/35 text-ink',
      )}
    >
      <div className="flex items-center justify-between gap-2 text-[10px] font-medium text-ink-muted">
        <span>{msg.role === 'user' ? t('ai.global.chat.you') : t('ai.global.title')}</span>
        {msg.role === 'assistant' && msg.content && (
          <CopyButton text={msg.content} className="h-5 w-5" />
        )}
      </div>

      {msg.notice && (
        <div className="flex items-start gap-2 rounded-lg border border-border bg-surface px-2.5 py-2 text-[11px] text-ink-secondary">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-brand" />
          <span>{msg.notice}</span>
        </div>
      )}

      {msg.toolSteps && msg.toolSteps.length > 0 && (
        <div className="space-y-1">
          {msg.toolSteps.map(step => (
            <div
              key={step.toolCallId}
              className="flex items-center justify-between gap-2 rounded-lg border border-border/80 bg-surface px-2.5 py-1.5 text-[11px]"
            >
              <div className="flex min-w-0 items-center gap-1.5">
                {step.status === 'running' ? (
                  <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-brand" />
                ) : step.status === 'ok' ? (
                  <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" />
                ) : (
                  <XCircle className="h-3.5 w-3.5 shrink-0 text-danger" />
                )}
                <span className="truncate font-medium text-ink">
                  {getToolLabel(step.tool, locale)}
                </span>
                <code className="hidden shrink-0 rounded bg-surface-muted px-1 py-0.5 font-mono text-[10px] text-ink-muted sm:inline">
                  {step.tool}
                </code>
              </div>
              <span className="shrink-0 text-[10px] text-ink-muted">
                {step.status === 'running'
                  ? t('ai.global.chat.toolRunning')
                  : step.status === 'ok'
                    ? t('ai.global.chat.toolDone')
                    : t('ai.global.chat.toolFailed')}
              </span>
            </div>
          ))}
        </div>
      )}

      {msg.blocked && msg.blocked.length > 0 && (
        <div className="space-y-2">
          {msg.blocked.map(blk => (
            <div
              key={blk.toolCallId}
              className="space-y-1.5 rounded-xl border border-danger-border/70 bg-danger-soft/35 p-2.5 text-[11px]"
            >
              <div className="flex items-center gap-1.5 font-semibold text-danger-ink">
                <ShieldAlert className="h-3.5 w-3.5 shrink-0" />
                <span>{t('ai.global.chat.blockedTitle')}</span>
                <code className="ml-auto rounded bg-surface/80 px-1 py-0.5 font-mono text-[10px] font-normal text-ink-secondary">
                  {blk.tool}
                </code>
              </div>
              <p className="text-ink-secondary">{blk.reason}</p>
              <Button
                size="xs"
                variant="secondary"
                onClick={() => onNavigate(blk.targetRoute)}
              >
                <ArrowUpRight className="h-3 w-3" />
                {t('ai.global.chat.openConsole')}
              </Button>
            </div>
          ))}
        </div>
      )}

      {msg.actions && msg.actions.length > 0 && (
        <div className="space-y-2">
          {msg.actions.map(action => {
            const entries = Object.entries(action.args).slice(0, 6);
            const openRoute = action.resource?.route || action.targetRoute;
            return (
              <div
                key={action.actionId}
                className={cn(
                  'space-y-2 rounded-xl border p-3 text-[11px]',
                  action.status === 'executed'
                    ? 'border-success-border/70 bg-success-soft/25'
                    : action.status === 'failed'
                      ? 'border-danger-border/70 bg-danger-soft/25'
                      : action.status === 'rejected'
                        ? 'border-border bg-surface-muted/40 opacity-80'
                        : 'border-warning-border/80 bg-warning-soft/25',
                )}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5 font-semibold text-ink">
                      <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-brand" />
                      <span className="truncate">{getToolLabel(action.tool, locale)}</span>
                    </div>
                    <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-ink-muted">
                      <Wrench className="h-2.5 w-2.5" />
                      <code className="font-mono">{action.tool}</code>
                    </div>
                  </div>
                  <span
                    className={cn(
                      'shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium',
                      action.status === 'executed' && 'bg-success-soft text-success-ink',
                      action.status === 'failed' && 'bg-danger-soft text-danger-ink',
                      action.status === 'rejected' && 'bg-surface-muted text-ink-muted',
                      (action.status === 'pending' || action.status === 'executing') &&
                        'bg-warning-soft text-warning-ink',
                    )}
                  >
                    {action.status === 'executed'
                      ? t('ai.global.chat.executed')
                      : action.status === 'failed'
                        ? t('ai.global.chat.executeFailed')
                        : action.status === 'rejected'
                          ? t('ai.global.chat.rejected')
                          : action.status === 'executing'
                            ? t('ai.global.chat.executing')
                            : t('ai.global.chat.approvalBadge')}
                  </span>
                </div>

                {entries.length > 0 && (
                  <dl className="grid grid-cols-[auto_1fr] gap-x-2.5 gap-y-1 rounded-lg border border-border/70 bg-surface/85 px-2.5 py-2 text-[11px]">
                    {entries.map(([k, v]) => (
                      <div key={k} className="contents">
                        <dt className="font-mono text-[10px] text-ink-muted">{k}</dt>
                        <dd className="min-w-0 truncate text-ink">
                          {formatArgPreviewValue(v)}
                        </dd>
                      </div>
                    ))}
                  </dl>
                )}

                {Object.keys(action.args).length > 0 && (
                  <details className="text-[10px] text-ink-muted">
                    <summary className="cursor-pointer select-none hover:text-ink">
                      {t('ai.global.chat.viewRawArgs')}
                    </summary>
                    <pre className="mt-1.5 max-h-40 overflow-auto rounded-lg border border-border bg-surface p-2 font-mono text-[10px] leading-relaxed text-ink">
                      {JSON.stringify(action.args, null, 2)}
                    </pre>
                  </details>
                )}

                {action.status === 'failed' && action.resultText && (
                  <div className="flex items-start gap-1.5 rounded-lg bg-danger-soft/50 px-2 py-1.5 text-[11px] text-danger-ink">
                    <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span className="[overflow-wrap:anywhere]">{action.resultText}</span>
                  </div>
                )}

                <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                  {action.status === 'pending' && (
                    <>
                      <Button
                        size="xs"
                        variant="primary"
                        disabled={streaming}
                        onClick={() => onActionDecision(msg.id, action, 'approve')}
                      >
                        <Check className="h-3 w-3" />
                        {t('ai.global.chat.approveRun')}
                      </Button>
                      <Button
                        size="xs"
                        variant="ghost"
                        disabled={streaming}
                        onClick={() => onActionDecision(msg.id, action, 'reject')}
                      >
                        <X className="h-3 w-3" />
                        {t('ai.global.chat.reject')}
                      </Button>
                    </>
                  )}
                  {action.status === 'executing' && (
                    <span className="inline-flex items-center gap-1.5 text-[11px] text-ink-muted">
                      <Loader2 className="h-3.5 w-3.5 animate-spin text-brand" />
                      {t('ai.global.chat.executing')}
                    </span>
                  )}
                  {action.status === 'executed' && openRoute && (
                    <Button
                      size="xs"
                      variant="secondary"
                      onClick={() => onNavigate(openRoute)}
                    >
                      <ArrowUpRight className="h-3 w-3" />
                      {t('ai.global.chat.viewResource')}
                      {action.resource?.name ? ` · ${action.resource.name}` : ''}
                    </Button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}

      {(msg.content || (!hasArtifacts && streaming)) && (
        <div className="whitespace-pre-wrap [overflow-wrap:anywhere]">
          {msg.content || (streaming ? t('ai.global.chat.thinking') : '')}
        </div>
      )}
    </div>
  );
}
