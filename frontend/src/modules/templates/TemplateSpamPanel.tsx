import { useMemo, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { CheckCircle2, ShieldAlert, ShieldCheck } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { spamCheckEmailTemplate, type SpamCheckResponse } from '@/api/content';
import { Badge, Button, type BadgeTone } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';

const LEVEL_META: Record<SpamCheckResponse['level'], { tone: BadgeTone; bar: string; label: TranslationKey }> = {
  low: { tone: 'success', bar: 'bg-success', label: 'templates.spam.low' },
  medium: { tone: 'warning', bar: 'bg-warning', label: 'templates.spam.medium' },
  high: { tone: 'danger', bar: 'bg-danger', label: 'templates.spam.high' },
};
const SEV_TONE: Record<'high' | 'medium' | 'low', BadgeTone> = { high: 'danger', medium: 'warning', low: 'info' };

export function TemplateSpamPanel({ subject, htmlBody, textBody }: { subject: string; htmlBody: string; textBody: string }) {
  const { t } = useT();
  const currentSig = useMemo(() => JSON.stringify([subject, htmlBody, textBody]), [subject, htmlBody, textBody]);
  const [checkedSig, setCheckedSig] = useState<string | null>(null);

  const checkMutation = useMutation({
    mutationFn: async (vars: { subject: string; htmlBody: string; textBody: string; sig: string }) => {
      const res = await spamCheckEmailTemplate({ subject: vars.subject, html_body: vars.htmlBody, text_body: vars.textBody });
      return { res, sig: vars.sig };
    },
    onSuccess: ({ sig }) => setCheckedSig(sig),
    onError: err => toast.error(getErrorMessage(err)),
  });
  const data = checkMutation.data?.res;
  const meta = data ? LEVEL_META[data.level] : null;
  const isStale = Boolean(data && checkedSig !== null && checkedSig !== currentSig);

  return (
    <div className="space-y-2.5 rounded-lg border border-border bg-surface-muted/30 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2 text-xs font-semibold text-ink">
          <ShieldCheck className="h-3.5 w-3.5 text-brand" />
          <span>{t('templates.spam.title')}</span>
          {data && meta && (
            <Badge size="sm" tone={meta.tone} className={isStale ? 'opacity-65' : undefined}>
              {t('templates.spam.score', { score: data.score, max: data.max_score })} · {t(meta.label)}
            </Badge>
          )}
          {isStale && <Badge size="sm" tone="warning">{t('templates.spam.staleHint')}</Badge>}
        </div>
        <Button size="xs" variant="secondary" loading={checkMutation.isPending} onClick={() => checkMutation.mutate({ subject, htmlBody, textBody, sig: currentSig })}>
          <ShieldAlert className="h-3 w-3" />{t('templates.spam.action')}
        </Button>
      </div>
      {data && meta && (
        <div className={cn('space-y-2 transition-opacity', isStale && 'opacity-55')}>
          <div className="h-1.5 overflow-hidden rounded-full bg-surface-muted">
            <div className={`h-full ${meta.bar}`} style={{ width: `${Math.min(100, Math.round((data.score / Math.max(1, data.max_score)) * 100))}%` }} />
          </div>
          {data.issues.length === 0 ? (
            <div className="flex items-center gap-1.5 text-xs text-success-ink">
              <CheckCircle2 className="h-3.5 w-3.5 shrink-0" /><span>{t('templates.spam.clean')}</span>
            </div>
          ) : (
            <div className="divide-y divide-border rounded-md border border-border bg-surface">
              {data.issues.map(issue => (
                <div key={issue.code} className="space-y-0.5 px-3 py-2 text-xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5">
                      <Badge size="sm" tone={SEV_TONE[issue.severity]}>+{issue.points}</Badge>
                      <span className="font-medium text-ink">{issue.message}</span>
                    </div>
                    <span className="font-mono text-[10px] text-ink-muted">{issue.code}</span>
                  </div>
                  {issue.hint && <div className="text-[11px] text-ink-muted">{issue.hint}</div>}
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
