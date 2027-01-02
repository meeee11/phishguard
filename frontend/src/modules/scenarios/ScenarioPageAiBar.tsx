import { useCallback, useMemo, useState } from 'react';
import {
  AlertTriangle, CheckCircle2, ChevronDown, ChevronUp, ShieldCheck, Sparkles, Wand2, Wrench,
} from 'lucide-react';
import { toast } from 'sonner';
import type { ScenarioAISiblingPage } from '@/api/content';
import { Badge, Button } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { useGlobalAi, useRegisterAiContext, type ScenarioPageAiContextData } from '@/modules/ai/globalAiStore';
import {
  analyzePageQuality, applyQuickFixErrorSlot, applyQuickFixViewport,
  type ClientPageQualityIssue, type PageQualityIssueCode,
} from './pageQuality';

const ISSUE_TITLE_KEY: Record<PageQualityIssueCode, TranslationKey> = {
  empty_html: 'scenarios.quality.issue.empty_html',
  truncated_html: 'scenarios.quality.issue.truncated_html',
  missing_viewport: 'scenarios.quality.issue.missing_viewport',
  external_asset_dependency: 'scenarios.quality.issue.external_asset_dependency',
  unknown_template_var: 'scenarios.quality.issue.unknown_template_var',
  form_missing_tag: 'scenarios.quality.issue.form_missing_tag',
  form_external_action: 'scenarios.quality.issue.form_external_action',
  form_submit_hijack: 'scenarios.quality.issue.form_submit_hijack',
  form_input_missing_name: 'scenarios.quality.issue.form_input_missing_name',
  form_missing_submit_btn: 'scenarios.quality.issue.form_missing_submit_btn',
  retry_missing_error_slot: 'scenarios.quality.issue.retry_missing_error_slot',
  delay_missing_countdown: 'scenarios.quality.issue.delay_missing_countdown',
  missing_action_trigger: 'scenarios.quality.issue.missing_action_trigger',
  slop_transition_all: 'scenarios.quality.issue.slop_transition_all',
  slop_emoji_ui: 'scenarios.quality.issue.slop_emoji_ui',
  slop_gradient_blur: 'scenarios.quality.issue.slop_gradient_blur',
  missing_focus_visible: 'scenarios.quality.issue.missing_focus_visible',
};

const ISSUE_HINT_KEY: Record<PageQualityIssueCode, TranslationKey> = {
  empty_html: 'scenarios.quality.hint.empty_html',
  truncated_html: 'scenarios.quality.hint.truncated_html',
  missing_viewport: 'scenarios.quality.hint.missing_viewport',
  external_asset_dependency: 'scenarios.quality.hint.external_asset_dependency',
  unknown_template_var: 'scenarios.quality.hint.unknown_template_var',
  form_missing_tag: 'scenarios.quality.hint.form_missing_tag',
  form_external_action: 'scenarios.quality.hint.form_external_action',
  form_submit_hijack: 'scenarios.quality.hint.form_submit_hijack',
  form_input_missing_name: 'scenarios.quality.hint.form_input_missing_name',
  form_missing_submit_btn: 'scenarios.quality.hint.form_missing_submit_btn',
  retry_missing_error_slot: 'scenarios.quality.hint.retry_missing_error_slot',
  delay_missing_countdown: 'scenarios.quality.hint.delay_missing_countdown',
  missing_action_trigger: 'scenarios.quality.hint.missing_action_trigger',
  slop_transition_all: 'scenarios.quality.hint.slop_transition_all',
  slop_emoji_ui: 'scenarios.quality.hint.slop_emoji_ui',
  slop_gradient_blur: 'scenarios.quality.hint.slop_gradient_blur',
  missing_focus_visible: 'scenarios.quality.hint.missing_focus_visible',
};

export interface ScenarioPageAiBarProps {
  pageId: string;
  htmlContent: string;
  stagedHtml?: string | null;
  pageType: string;
  pageTitle: string;
  pagePath: string;
  submitPolicy: string;
  hasInlineFeedback: boolean;
  expectedActions: string[];
  scenarioName: string;
  themeCss: string;
  siblingPages: ScenarioAISiblingPage[];
  disabled: boolean;
  onApplyHtml: (nextHtml: string) => void;
  onCandidateChange: (candidateHtml: string | null) => void;
}

export function ScenarioPageAiBar({
  pageId, htmlContent, stagedHtml = null, pageType, pageTitle, pagePath, submitPolicy, hasInlineFeedback,
  expectedActions, scenarioName, themeCss, siblingPages, disabled, onApplyHtml, onCandidateChange,
}: ScenarioPageAiBarProps) {
  const { t } = useT();
  const { open: aiOpen, toggle: toggleAi, openWith } = useGlobalAi();
  const [issuesOpen, setIssuesOpen] = useState(false);

  const effectiveHtml = stagedHtml ?? htmlContent;
  const debouncedQualityHtml = useDebouncedValue(effectiveHtml, 250);
  const quality = useMemo(
    () => analyzePageQuality({ pageType, htmlContent: debouncedQualityHtml, submitPolicy, hasInlineFeedback, expectedActions }),
    [pageType, debouncedQualityHtml, submitPolicy, hasInlineFeedback, expectedActions],
  );

  const scoreTone: 'success' | 'warning' | 'danger' =
    quality.score >= 85 && quality.errorCount === 0 ? 'success' : quality.score >= 60 ? 'warning' : 'danger';

  const describeIssue = useCallback((iss: ClientPageQualityIssue) => t(ISSUE_TITLE_KEY[iss.code], iss.params), [t]);
  const qualityIssueDescriptions = useMemo(() => quality.issues.map(describeIssue), [quality.issues, describeIssue]);

  const pageAiContext = useMemo<ScenarioPageAiContextData>(() => ({
    kind: 'scenario-page',
    id: pageId,
    title: pageTitle,
    path: pagePath,
    pageType,
    htmlContent,
    submitPolicy,
    hasInlineFeedback,
    expectedActions,
    scenarioName,
    themeCss,
    siblingPages,
    qualityIssues: qualityIssueDescriptions,
    disabled,
    onApplyHtml,
    onCandidateChange,
  }), [
    pageId, pageTitle, pagePath, pageType, htmlContent, submitPolicy, hasInlineFeedback,
    expectedActions, scenarioName, themeCss, siblingPages, qualityIssueDescriptions,
    disabled, onApplyHtml, onCandidateChange,
  ]);

  useRegisterAiContext(pageAiContext, 2);

  const handleQuickFix = (code: PageQualityIssueCode) => {
    if (disabled || stagedHtml !== null) return;
    const next = code === 'missing_viewport'
      ? applyQuickFixViewport(htmlContent)
      : code === 'retry_missing_error_slot'
        ? applyQuickFixErrorSlot(htmlContent)
        : htmlContent;
    if (next !== htmlContent) {
      onApplyHtml(next);
      toast.success(t('scenarios.quality.quickFixedToast'));
    }
  };

  return (
    <div className="mb-4 space-y-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3.5 py-2 shadow-2xs">
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={scoreTone} size="sm" className="tnum">
            {quality.issues.length === 0 ? <CheckCircle2 className="h-3 w-3" /> : <ShieldCheck className="h-3 w-3" />}
            {t('scenarios.quality.scoreLabel', { score: quality.score })}
          </Badge>
          {quality.issues.length === 0 ? (
            <span className="text-xs text-ink-muted">{t('scenarios.quality.allPassed')}</span>
          ) : (
            <button
              type="button"
              onClick={() => setIssuesOpen(v => !v)}
              className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium text-ink-secondary transition-colors hover:bg-surface-muted hover:text-ink"
            >
              <AlertTriangle className="h-3.5 w-3.5 text-warning" />
              <span>{t('scenarios.quality.issueSummary', { count: quality.issues.length })}</span>
              {issuesOpen ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
            </button>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          {quality.issues.length > 0 && !disabled && (
            <Button
              size="xs"
              variant="secondary"
              disabled={!htmlContent.trim()}
              onClick={() => openWith({ panelTab: 'context', mode: 'fix', autoRun: true })}
            >
              <Wrench className="h-3 w-3" />{t('scenarios.quality.aiFixAll')}
            </Button>
          )}
          <Button
            size="xs"
            variant={aiOpen ? 'primary' : 'secondary'}
            disabled={disabled}
            onClick={() => (aiOpen ? toggleAi() : openWith({ panelTab: 'context' }))}
          >
            <Sparkles className="h-3 w-3" />
            {t('scenarios.ai.pageStudioToggle')}
          </Button>
        </div>
      </div>

      {issuesOpen && quality.issues.length > 0 && (
        <div className="rounded-xl border border-border bg-surface p-3 shadow-2xs">
          <ul className="divide-y divide-border/70">
            {quality.issues.map((iss, idx) => (
              <li key={`${iss.code}-${idx}`} className="flex flex-wrap items-start justify-between gap-2 py-2 first:pt-0 last:pb-0">
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5 text-xs font-medium text-ink">
                    <Badge size="sm" tone={iss.severity === 'error' ? 'danger' : iss.severity === 'warning' ? 'warning' : 'info'}>
                      {iss.severity === 'error' ? t('scenarios.quality.severity.error') : iss.severity === 'warning' ? t('scenarios.quality.severity.warning') : t('scenarios.quality.severity.info')}
                    </Badge>
                    <span>{describeIssue(iss)}</span>
                  </div>
                  <p className="text-[11px] leading-relaxed text-ink-muted">{t(ISSUE_HINT_KEY[iss.code])}</p>
                </div>
                {iss.quickFixable && !disabled && (
                  <Button size="xs" variant="ghost" onClick={() => handleQuickFix(iss.code)}>
                    <Wand2 className="h-3 w-3" />{t('scenarios.quality.quickFix')}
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
