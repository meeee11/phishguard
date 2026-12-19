import { memo } from 'react';
import { BaseEdge, EdgeLabelRenderer, getBezierPath, type Edge, type EdgeProps } from '@xyflow/react';
import type { ScenarioTransition } from '@/api/generated';
import { cn } from '@/lib/cn';

export interface ScenarioEdgeData extends Record<string, unknown> {
  transition: ScenarioTransition; labelText: string; parallelIndex: number; parallelCount: number;
  isSelfLoop: boolean; hasCondition: boolean; onEdit?: (tr: ScenarioTransition) => void;
}
export type ScenarioFlowEdgeType = Edge<ScenarioEdgeData, 'scenarioEdge'>;

function buildParallelArc(sx: number, sy: number, tx: number, ty: number, offset: number): [string, number, number] {
  const dx = tx - sx; const dy = ty - sy; const len = Math.hypot(dx, dy) || 1; const sign = dx >= 0 ? 1 : -1;
  const cx = (sx + tx) / 2 + (-dy / len) * sign * offset * 2;
  const cy = (sy + ty) / 2 + (dx / len) * sign * offset * 2;
  return [`M ${sx} ${sy} Q ${cx} ${cy} ${tx} ${ty}`, 0.25 * sx + 0.5 * cx + 0.25 * tx, 0.25 * sy + 0.5 * cy + 0.25 * ty];
}

function buildSelfLoopArc(sx: number, sy: number, tx: number, ty: number, index: number): [string, number, number] {
  const lift = 148 + index * 46; const spread = 72 + index * 16;
  return [`M ${sx} ${sy} C ${sx + spread} ${sy - lift} ${tx - spread} ${ty - lift} ${tx} ${ty}`, (sx + tx) / 2, (sy + ty) / 2 - lift * 0.75];
}

export const ScenarioFlowEdge = memo(function ScenarioFlowEdge({
  id, sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition, markerEnd, style, data,
}: EdgeProps<ScenarioFlowEdgeType>) {
  const parallelCount = data?.parallelCount ?? 1;
  const parallelIndex = data?.parallelIndex ?? 0;
  const [edgePath, labelX, labelY] = data?.isSelfLoop
    ? buildSelfLoopArc(sourceX, sourceY, targetX, targetY, parallelIndex)
    : parallelCount > 1
      ? buildParallelArc(sourceX, sourceY, targetX, targetY, (parallelIndex - (parallelCount - 1) / 2) * 54)
      : getBezierPath({ sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition });

  return (
    <>
      <BaseEdge id={id} path={edgePath} markerEnd={markerEnd} style={style} />
      {data?.labelText && (
        <EdgeLabelRenderer>
          <div style={{ position: 'absolute', transform: `translate(-50%, -50%) translate(${labelX}px, ${labelY}px)`, pointerEvents: 'all', zIndex: 10 }} className="nodrag nopan">
            <button
              type="button"
              onClick={e => { e.stopPropagation(); if (data.transition && data.onEdit) data.onEdit(data.transition); }}
              className={cn(
                'inline-flex cursor-pointer items-center rounded-full border px-2.5 py-0.5 text-[11px] font-medium whitespace-nowrap shadow-xs transition-colors',
                data.hasCondition ? 'border-brand-border bg-brand-soft text-brand-ink hover:border-brand' : 'border-border-strong bg-surface text-ink-secondary hover:border-brand hover:text-brand-ink',
              )}
            >
              {data.labelText}
            </button>
          </div>
        </EdgeLabelRenderer>
      )}
    </>
  );
});
