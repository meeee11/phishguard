import type { ReactNode } from 'react';
import { AlertTriangle, ChevronDown, ChevronUp, Sparkles, Wrench } from 'lucide-react';
import { Button } from '@/design-system';
import { cn } from '@/lib/cn';
import { useGlobalAi } from './globalAiStore';

interface AiQualityIssueBarProps {
  className?: string;
  left: ReactNode;
  extraActions?: ReactNode;
  issueCount: number;
  issueSummaryLabel?: string;
  issuesOpen: boolean;
  onToggleIssues: () => void;
  showFixAll: boolean;
  fixAllDisabled?: boolean;
  fixAllLabel: string;
  studioLabel: string;
  studioDisabled?: boolean;
  issuesPanel?: ReactNode;
  issuesPanelClassName?: string;
}

/**
 * Shared top status bar + collapsible diagnostic issue panel used by both
 * TemplateAiStudioBar (spam/deliverability) and ScenarioPageAiBar (page quality).
 */
export function AiQualityIssueBar({
  className,
  left,
  extraActions,
  issueCount,
  issueSummaryLabel,
  issuesOpen,
  onToggleIssues,
  showFixAll,
  fixAllDisabled = false,
  fixAllLabel,
  studioLabel,
  studioDisabled = false,
  issuesPanel,
  issuesPanelClassName,
}: AiQualityIssueBarProps) {
  const { open: aiOpen, toggle: toggleAi, openWith } = useGlobalAi();

  return (
    <div className={cn('space-y-2.5', className)}>
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3.5 py-2 shadow-2xs">
        <div className="flex flex-wrap items-center gap-2">
          {left}
          {issueCount > 0 && issueSummaryLabel && (
            <button
              type="button"
              onClick={onToggleIssues}
              className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium text-ink-secondary transition-colors hover:bg-surface-muted hover:text-ink"
            >
              <AlertTriangle className="h-3.5 w-3.5 text-warning" />
              <span>{issueSummaryLabel}</span>
              {issuesOpen ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
            </button>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          {extraActions}
          {showFixAll && (
            <Button
              size="xs"
              variant="secondary"
              disabled={fixAllDisabled}
              onClick={() => openWith({ panelTab: 'context', mode: 'fix', autoRun: true })}
            >
              <Wrench className="h-3 w-3" />{fixAllLabel}
            </Button>
          )}
          <Button
            size="xs"
            variant={aiOpen ? 'primary' : 'secondary'}
            disabled={studioDisabled}
            onClick={() => (aiOpen ? toggleAi() : openWith({ panelTab: 'context' }))}
          >
            <Sparkles className="h-3 w-3" />
            {studioLabel}
          </Button>
        </div>
      </div>

      {issuesOpen && issueCount > 0 && issuesPanel && (
        <div className={cn('rounded-xl border border-border bg-surface p-3 shadow-2xs', issuesPanelClassName)}>
          {issuesPanel}
        </div>
      )}
    </div>
  );
}
