import { useNavigate } from 'react-router-dom';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { ArrowDown, ArrowUp, Code2, Layers, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { deleteScenarioPage, reorderScenarioPages } from '@/api/content';
import type { ScenarioPage, ScenarioTransition } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Button, EmptyState, Sheet, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { ACTION_KEY, TRIGGER_KEY, getTransitionTargetPaths, labelOf } from './scenarioFlowUtils';
import { PageMetaBadges } from './scenarioUi';

export function ScenarioPagesSheet({
  open, onOpenChange, scenarioId, entryPageId, pages, lockedByRunningSite, onEditTransition,
}: {
  open: boolean; onOpenChange: (open: boolean) => void; scenarioId: string; entryPageId: string;
  pages: ScenarioPage[]; lockedByRunningSite: boolean; onEditTransition: (tr: ScenarioTransition) => void;
}) {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();

  const reorderMutation = useMutation({
    mutationFn: (pageIds: string[]) => reorderScenarioPages(scenarioId, pageIds),
    onSuccess: () => void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }),
    onError: err => toast.error(getErrorMessage(err)),
  });

  const sorted = [...pages].sort((a, b) => a.sort_order - b.sort_order);

  const movePageOrder = (index: number, delta: -1 | 1) => {
    const targetIdx = index + delta;
    if (targetIdx < 0 || targetIdx >= sorted.length) return;
    const next = [...sorted];
    [next[index], next[targetIdx]] = [next[targetIdx]!, next[index]!];
    reorderMutation.mutate(next.map(p => p.id));
  };

  const handleDelete = async (p: ScenarioPage) => {
    if (!(await confirm({ title: t('scenarios.editor.deletePageTitle'), description: t('scenarios.editor.deletePageConfirm', { title: p.title, path: p.path }), danger: true }))) return;
    try {
      await deleteScenarioPage(scenarioId, p.id);
      toast.success(t('common.deleted'));
      void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all });
    } catch (err) { toast.error(getErrorMessage(err)); }
  };

  return (
    <Sheet open={open} onOpenChange={onOpenChange} title={t('scenarios.editor.pagesSheetTitle')} description={t('scenarios.editor.pagesSheetDesc')} width="lg">
      <div className="space-y-3">
        {sorted.length === 0 ? (
          <EmptyState icon={<Layers className="h-5 w-5" />} title={t('scenarios.editor.emptyTitle')} description={t('scenarios.editor.emptyDesc')} className="py-12" />
        ) : (
          sorted.map((p, idx) => (
            <div key={p.id} className="rounded-xl border border-border bg-surface-muted/35 p-3.5">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="truncate font-medium text-ink">{p.title}</span>
                    <PageMetaBadges page={p} isEntry={p.id === entryPageId} defaultMaxSubmits={3} />
                  </div>
                  <code className="block truncate font-mono text-xs text-ink-muted">{p.path}</code>
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <Button size="iconSm" variant="ghost" title={t('scenarios.editor.moveUp')} aria-label={t('scenarios.editor.moveUp')} disabled={idx === 0 || lockedByRunningSite} onClick={() => movePageOrder(idx, -1)}><ArrowUp className="h-3.5 w-3.5" /></Button>
                  <Button size="iconSm" variant="ghost" title={t('scenarios.editor.moveDown')} aria-label={t('scenarios.editor.moveDown')} disabled={idx === sorted.length - 1 || lockedByRunningSite} onClick={() => movePageOrder(idx, 1)}><ArrowDown className="h-3.5 w-3.5" /></Button>
                  <Button size="xs" variant="secondary" onClick={() => void navigate(`/scenarios/${scenarioId}/pages/${p.id}`)}><Code2 className="h-3 w-3" />{t('scenarios.editor.codeBtn')}</Button>
                  <Button size="iconSm" variant="ghost" title={t('common.delete')} aria-label={t('common.delete')} disabled={lockedByRunningSite} onClick={() => void handleDelete(p)}><Trash2 className="h-3.5 w-3.5 text-danger" /></Button>
                </div>
              </div>
              {(p.transitions ?? []).length > 0 && (
                <div className="mt-2.5 space-y-1.5 border-t border-border pt-2">
                  {(p.transitions ?? []).map(tr => {
                    const navPath = getTransitionTargetPaths(tr).map(ref => ref.path).filter(Boolean).join(', ');
                    return (
                      <button key={tr.id} type="button" disabled={lockedByRunningSite} onClick={() => onEditTransition(tr)} className="flex w-full items-center justify-between rounded-md border border-border/70 bg-surface px-2.5 py-1.5 text-left text-xs transition-colors hover:bg-surface-hover disabled:cursor-not-allowed disabled:opacity-60">
                        <span className="truncate text-ink-secondary">{labelOf(t, TRIGGER_KEY, tr.trigger_type)} → {labelOf(t, ACTION_KEY, tr.action_type)}{navPath && ` (${navPath})`}</span>
                        <span className="ml-2 shrink-0 font-mono text-[11px] text-ink-muted">P{tr.priority}</span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          ))
        )}
      </div>
    </Sheet>
  );
}
