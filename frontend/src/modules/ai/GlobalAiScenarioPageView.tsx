import { useMemo, useState } from 'react';
import { generateScenarioPageAiStream, type ScenarioAiStylePreset } from '@/api/content';
import { useT, type TranslationKey } from '@/i18n';
import { AiStylePresetPicker } from '@/modules/scenarios/AiStylePresetPicker';
import { AiHtmlWorkbenchView } from './AiHtmlWorkbenchView';
import { useGlobalAi, type ScenarioPageAiContextData } from './globalAiStore';

const QUICK_PROMPTS_BY_TYPE: Record<string, ReadonlyArray<TranslationKey>> = {
  form: [
    'scenarios.ai.quickPrompt.formVerify',
    'scenarios.ai.quickPrompt.formOtp',
    'scenarios.ai.quickPrompt.formPolicyAck',
  ],
  static: [
    'scenarios.ai.quickPrompt.staticAwareness',
    'scenarios.ai.quickPrompt.staticBulletin',
  ],
  delay: [
    'scenarios.ai.quickPrompt.delayCheck',
  ],
};

export function GlobalAiScenarioPageView({ ctx }: { ctx: ScenarioPageAiContextData }) {
  const { t, locale } = useT();
  const { llmPref } = useGlobalAi();
  const [stylePreset, setStylePreset] = useState<ScenarioAiStylePreset>(
    ctx.pageType === 'static' ? 'awareness_debrief' : 'corporate_portal',
  );

  const quickPrompts = QUICK_PROMPTS_BY_TYPE[ctx.pageType] ?? QUICK_PROMPTS_BY_TYPE.form!;
  const quickPromptItems = useMemo(
    () => quickPrompts.map(key => {
      const label = t(key);
      return { id: key, label, onSelect: (setPrompt: (v: string) => void) => setPrompt(label) };
    }),
    [quickPrompts, t],
  );

  return (
    <AiHtmlWorkbenchView
      currentHtml={ctx.htmlContent}
      disabled={ctx.disabled}
      onApplyHtml={ctx.onApplyHtml}
      onCandidateChange={ctx.onCandidateChange}
      quickPrompts={quickPromptItems}
      createStream={({ mode, prompt, signal }) => generateScenarioPageAiStream({
        prompt,
        mode,
        page_type: ctx.pageType,
        page_title: ctx.title,
        page_path: ctx.path,
        submit_policy: ctx.submitPolicy,
        style_preset: stylePreset,
        language: locale,
        current_html: mode === 'generate' ? undefined : ctx.htmlContent,
        quality_issues: mode === 'fix' ? ctx.qualityIssues : undefined,
        scenario_name: ctx.scenarioName,
        theme_css: ctx.themeCss,
        sibling_pages: ctx.siblingPages,
        config_id: llmPref.configId || undefined,
        model: llmPref.model.trim() || undefined,
      }, signal)}
      renderOptions={() => (
        <div className="space-y-1.5">
          <span className="block text-[11px] font-medium text-ink-muted">{t('scenarios.aiModal.styleLabel')}</span>
          <AiStylePresetPicker value={stylePreset} onChange={setStylePreset} compact />
        </div>
      )}
      labels={{
        modeLabels: {
          generate: t('scenarios.ai.mode.generate'),
          refine: t('scenarios.ai.mode.refine'),
          polish: t('scenarios.ai.mode.polish'),
          fix: t('scenarios.ai.mode.fix'),
        },
        fixBadgeCount: ctx.qualityIssues.length,
        needCurrentHtml: t('scenarios.ai.needCurrentHtml'),
        successToast: t('scenarios.ai.pageGeneratedToast'),
        stoppedToast: t('templates.aiStoppedToast'),
        streamingText: t('scenarios.ai.streamingPreviewBanner'),
        readyText: t('scenarios.ai.stagedReadyBanner'),
        stoppedText: t('scenarios.ai.stagedStoppedBanner'),
        stopLabel: t('templates.aiStop'),
        acceptLabel: t('scenarios.ai.acceptCandidate'),
        discardLabel: t('scenarios.ai.discardCandidate'),
        undoHint: t('scenarios.ai.replacedHint'),
        undoLabel: t('templates.aiUndo'),
        quickPromptsLabel: t('scenarios.ai.quickPromptsLabel'),
        placeholders: {
          generate: t('scenarios.ai.promptPlaceholderGenerate'),
          refine: t('scenarios.ai.promptPlaceholderRefine'),
          polish: t('scenarios.ai.promptPlaceholderPolish'),
          fix: t('scenarios.ai.promptPlaceholderFix'),
        },
        runLabels: {
          generate: t('scenarios.ai.runGenerate'),
          polish: t('scenarios.ai.runPolish'),
          fix: t('scenarios.ai.runFix'),
        },
      }}
    />
  );
}
