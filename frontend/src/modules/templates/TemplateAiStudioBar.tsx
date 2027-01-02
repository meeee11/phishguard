import { useMemo, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import {
  AlertTriangle, CheckCircle2, ChevronDown, ChevronUp, FileText,
  ShieldAlert, ShieldCheck, Sparkles, Wrench,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { spamCheckEmailTemplate, type SpamCheckResponse } from '@/api/content';
import { Badge, Button, type BadgeTone } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { useGlobalAi, useRegisterAiContext, type EmailAiContextData } from '@/modules/ai/globalAiStore';

const LEVEL_META: Record<SpamCheckResponse['level'], { tone: BadgeTone; bar: string; label: TranslationKey }> = {
  low: { tone: 'success', bar: 'bg-success', label: 'templates.spam.low' },
  medium: { tone: 'warning', bar: 'bg-warning', label: 'templates.spam.medium' },
  high: { tone: 'danger', bar: 'bg-danger', label: 'templates.spam.high' },
};
const SEV_TONE: Record<'high' | 'medium' | 'low', BadgeTone> = { high: 'danger', medium: 'warning', low: 'info' };

export interface TemplateAiStudioBarProps {
  contextId: string;
  templateName: string;
  subject: string;
  htmlBody: string;
  stagedHtml?: string | null;
  textBody: string;
  onApplyHtml: (nextHtml: string) => void;
  onExtractPlainText: () => void;
  onCandidateChange: (candidateHtml: string | null) => void;
}

export function TemplateAiStudioBar({
  contextId,
  templateName,
  subject,
  htmlBody,
  stagedHtml = null,
  textBody,
  onApplyHtml,
  onExtractPlainText,
  onCandidateChange,
}: TemplateAiStudioBarProps) {
  const { t } = useT();
  const { open: aiOpen, toggle: toggleAi, openWith } = useGlobalAi();
  const [issuesOpen, setIssuesOpen] = useState(false);

  const effectiveHtml = stagedHtml ?? htmlBody;
  const currentSig = useMemo(() => JSON.stringify([subject, effectiveHtml, textBody]), [subject, effectiveHtml, textBody]);
  const [checkedSig, setCheckedSig] = useState<string | null>(null);

  const checkMutation = useMutation({
    mutationFn: async (vars: { subject: string; htmlBody: string; textBody: string; sig: string }) => {
      const res = await spamCheckEmailTemplate({ subject: vars.subject, html_body: vars.htmlBody, text_body: vars.textBody });
      return { res, sig: vars.sig };
    },
    onSuccess: ({ res, sig }) => {
      setCheckedSig(sig);
      if (res.issues.length > 0) setIssuesOpen(true);
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const spamData = checkMutation.data?.res;
  const spamMeta = spamData ? LEVEL_META[spamData.level] : null;
  const isStale = Boolean(spamData && checkedSig !== null && checkedSig !== currentSig);
  const spamIssues = useMemo(() => spamData?.issues ?? [], [spamData?.issues]);

  const emailAiContext = useMemo<EmailAiContextData>(() => ({
    kind: 'email',
    id: contextId,
    title: templateName.trim() || subject.trim() || t('templates.new'),
    subject,
    htmlBody,
    textBody,
    spamIssues,
    onApplyHtml,
    onCandidateChange,
  }), [contextId, templateName, subject, htmlBody, textBody, spamIssues, onApplyHtml, onCandidateChange, t]);

  useRegisterAiContext(emailAiContext, 10);

  return (
    <div className="space-y-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3.5 py-2 shadow-2xs">
        <div className="flex flex-wrap items-center gap-2">
          <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-brand" />
          {spamData && spamMeta ? (
            <>
              <Badge size="sm" tone={spamMeta.tone} className={cn('tnum', isStale && 'opacity-65')}>
                {t('templates.spam.score', { score: spamData.score, max: spamData.max_score })} · {t(spamMeta.label)}
              </Badge>
              {isStale && <Badge size="sm" tone="warning">{t('templates.spam.staleHint')}</Badge>}
              {spamIssues.length === 0 ? (
                <span className="inline-flex items-center gap-1 text-xs text-success-ink">
                  <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />
                  {t('templates.spam.clean')}
                </span>
              ) : (
                <button
                  type="button"
                  onClick={() => setIssuesOpen(v => !v)}
                  className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium text-ink-secondary transition-colors hover:bg-surface-muted hover:text-ink"
                >
                  <AlertTriangle className="h-3.5 w-3.5 text-warning" />
                  <span>{t('templates.spam.issueSummary', { count: spamIssues.length })}</span>
                  {issuesOpen ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                </button>
              )}
            </>
          ) : (
            <span className="text-xs font-medium text-ink-secondary">{t('templates.spam.title')}</span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            size="xs"
            variant="secondary"
            loading={checkMutation.isPending}
            onClick={() => checkMutation.mutate({ subject, htmlBody: effectiveHtml, textBody, sig: currentSig })}
          >
            <ShieldAlert className="h-3 w-3" />{t('templates.spam.action')}
          </Button>
          {spamIssues.length > 0 && htmlBody.trim() && (
            <Button
              size="xs"
              variant="secondary"
              onClick={() => openWith({ panelTab: 'context', mode: 'fix', autoRun: true })}
            >
              <Wrench className="h-3 w-3" />{t('templates.ai.fixAllBtn')}
            </Button>
          )}
          <Button
            size="xs"
            variant={aiOpen ? 'primary' : 'secondary'}
            onClick={() => (aiOpen ? toggleAi() : openWith({ panelTab: 'context' }))}
          >
            <Sparkles className="h-3 w-3" />
            {t('templates.ai.studioToggle')}
          </Button>
        </div>
      </div>

      {issuesOpen && spamData && spamMeta && spamIssues.length > 0 && (
        <div className={cn('space-y-2 rounded-xl border border-border bg-surface p-3 shadow-2xs transition-opacity', isStale && 'opacity-65')}>
          <div className="h-1.5 overflow-hidden rounded-full bg-surface-muted">
            <div className={`h-full ${spamMeta.bar}`} style={{ width: `${Math.min(100, Math.round((spamData.score / Math.max(1, spamData.max_score)) * 100))}%` }} />
          </div>
          <ul className="divide-y divide-border/70">
            {spamIssues.map(issue => (
              <li key={issue.code} className="flex flex-wrap items-start justify-between gap-2 py-2 first:pt-0 last:pb-0">
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5 text-xs">
                    <Badge size="sm" tone={SEV_TONE[issue.severity]}>+{issue.points}</Badge>
                    <span className="font-medium text-ink">{issue.message}</span>
                    <span className="font-mono text-[10px] text-ink-muted">{issue.code}</span>
                  </div>
                  {issue.hint && <p className="text-[11px] text-ink-muted">{issue.hint}</p>}
                </div>
                {issue.code === 'missing_text_part' && htmlBody.trim() && (
                  <Button size="xs" variant="ghost" onClick={onExtractPlainText}>
                    <FileText className="h-3 w-3" />{t('templates.extractTextFromHtml')}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
