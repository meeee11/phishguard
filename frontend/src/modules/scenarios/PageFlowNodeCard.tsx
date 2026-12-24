import { memo, useMemo } from 'react';
import { Handle, Position, type Node, type NodeProps } from '@xyflow/react';
import { Code2, Crosshair, GitBranch, Star } from 'lucide-react';
import type { ScenarioPage } from '@/api/generated';
import { Badge } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { isDefaultPageTrackingConfig, parseJsonObj, parsePageTrackingConfig } from './scenarioFlowUtils';
import { PageMetaBadges } from './scenarioUi';

export interface PageNodeData extends Record<string, unknown> {
  page: ScenarioPage; isEntry: boolean; onEditCode: (pageId: string) => void; onAddTransition: (pageId: string) => void;
}
export type ScenarioFlowNode = Node<PageNodeData, 'pageNode'>;
const HANDLE_CLS = '!h-2.5 !w-2.5 !border-2 !border-surface !bg-brand';

export const PageFlowNodeCard = memo(function PageFlowNodeCard({ data, selected }: NodeProps<ScenarioFlowNode>) {
  const { t } = useT();
  const { page, isEntry, onEditCode, onAddTransition } = data;
  const { trackingCfg, hasCustomTracking, trackingGoalCount } = useMemo(() => {
    const cfg = parsePageTrackingConfig(parseJsonObj(page.config_json));
    return {
      trackingCfg: cfg,
      hasCustomTracking: !isDefaultPageTrackingConfig(cfg) || Boolean(page.track_behaviors),
      trackingGoalCount: cfg.rules.filter(r => r.track && r.goal).length,
    };
  }, [page.config_json, page.track_behaviors]);

  return (
    <div className={cn(
      'w-64 rounded-xl border bg-surface p-3.5 shadow-card transition-shadow hover:shadow-card-hover',
      selected ? 'ring-2 ring-brand border-brand shadow-md' : isEntry ? 'border-brand ring-2 ring-brand/20' : 'border-border-strong',
    )}>
      <Handle type="target" position={Position.Left} className={HANDLE_CLS} />
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-1.5">
          <PageMetaBadges page={page} isEntry={isEntry} />
          {trackingGoalCount > 0 ? (
            <Badge size="sm" tone="warning" className="gap-1"><Star className="h-2.5 w-2.5 fill-current" />{t('scenarios.tracking.goalsBadge', { count: trackingGoalCount })}</Badge>
          ) : hasCustomTracking ? (
            <Badge size="sm" tone="info" className="gap-1"><Crosshair className="h-2.5 w-2.5" />{t(trackingCfg.mode === 'only_selected' ? 'scenarios.tracking.nodeWhitelistBadge' : 'scenarios.tracking.nodeCustomBadge')}</Badge>
          ) : null}
        </div>
        <div className="mt-1.5 truncate text-sm font-semibold text-ink">{page.title}</div>
        <code className="block truncate font-mono text-[11px] text-ink-muted" title={page.path}>{page.path}</code>
      </div>
      <div className="mt-3 flex items-center justify-between border-t border-border pt-2.5">
        <span className="text-[11px] text-ink-muted tnum">{t('scenarios.editor.transCount', { count: page.transitions?.length ?? 0 })}</span>
        <div className="flex items-center gap-1">
          <button type="button" onClick={e => { e.stopPropagation(); onAddTransition(page.id); }} className="inline-flex h-6 items-center gap-1 rounded-md border border-border px-2 text-[11px] font-medium text-ink-secondary transition-colors hover:bg-surface-hover hover:text-ink">
            <GitBranch className="h-3 w-3" />{t('scenarios.editor.nodeTransitionBtn')}
          </button>
          <button type="button" onClick={e => { e.stopPropagation(); onEditCode(page.id); }} className="inline-flex h-6 items-center gap-1 rounded-md bg-brand-soft px-2 text-[11px] font-medium text-brand-ink transition-colors hover:opacity-90">
            <Code2 className="h-3 w-3" />{t('common.edit')}
          </button>
        </div>
      </div>
      <Handle type="source" position={Position.Right} className={HANDLE_CLS} />
    </div>
  );
});
