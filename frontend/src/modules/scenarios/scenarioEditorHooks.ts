import { useEffect, useMemo, useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ScenarioWithPages } from '@/api/content';
import { listSites } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { fetchAllPages } from '@/lib/fetchAllPages';

export function useScenarioRunningLock(scenarioId: string, data: ScenarioWithPages | undefined) {
  const sitesQuery = useQuery({ queryKey: queryKeys.sites.runningCheck, queryFn: () => fetchAllPages((page, pageSize) => listSites(page, pageSize, '', 'running')) });
  const boundRunningSites = useMemo(
    () => (sitesQuery.data ?? []).filter(s => s.scenario_id === scenarioId || (s.config?.mounts ?? []).some(m => m.kind === 'scenario' && m.scenario_id === scenarioId)),
    [sitesQuery.data, scenarioId],
  );
  const serverNames = data?.bound_running_sites;
  const extraRunningSiteNames = useMemo(() => {
    if (!serverNames?.length) return [];
    const known = new Set(boundRunningSites.map(s => s.name));
    return serverNames.filter(n => !known.has(n));
  }, [serverNames, boundRunningSites]);

  const hasBoundRunningSites = boundRunningSites.length > 0 || (serverNames?.length ?? 0) > 0;
  const isSnapshotMode = data?.scenario?.config?.publish_mode === 'snapshot' && (data.scenario.config.published_version ?? 0) > 0;
  const editableWhileRunning = data?.editable_while_running !== undefined ? data.editable_while_running : isSnapshotMode;
  return {
    sitesLoading: sitesQuery.isLoading, boundRunningSites, extraRunningSiteNames,
    hasBoundRunningSites, isSnapshotMode, editableWhileRunning,
    lockedByRunningSite: hasBoundRunningSites && !editableWhileRunning,
  };
}

export function useUndoRedoShortcuts(opts: {
  disabled?: boolean; canUndo: boolean; canRedo: boolean; undo: () => void; redo: () => void; onSave?: () => void; ignoreSelector?: string;
}) {
  const ref = useRef(opts);
  useEffect(() => { ref.current = opts; });
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || !(e.metaKey || e.ctrlKey) || e.altKey) return;
      const cur = ref.current;
      const key = e.key.toLowerCase();
      if (document.querySelector('[role="dialog"]')) return;
      if (key === 's' && cur.onSave) {
        if (cur.disabled) return;
        e.preventDefault();
        cur.onSave();
        return;
      }
      const target = e.target;
      const ignoreSel = cur.ignoreSelector ? `${cur.ignoreSelector}, [role="dialog"]` : '[contenteditable="true"], [role="dialog"]';
      const ignored = target instanceof HTMLElement &&
        (['input', 'textarea', 'select'].includes(target.tagName.toLowerCase()) || target.isContentEditable || Boolean(target.closest(ignoreSel)));
      if (cur.disabled || ignored) return;
      if (key === 'z' && !e.shiftKey) { if (cur.canUndo) { e.preventDefault(); cur.undo(); } }
      else if ((key === 'z' && e.shiftKey) || key === 'y') { if (cur.canRedo) { e.preventDefault(); cur.redo(); } }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);
}
