import { useEffect, useMemo, useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ScenarioWithPages } from '@/api/content';
import { listSites } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { useSaveShortcut } from '@/lib/useSaveShortcut';

export function useScenarioRunningLock(scenarioId: string, data: ScenarioWithPages | undefined) {
  const serverNames = data?.bound_running_sites;
  const hasServerRunningSites = (serverNames?.length ?? 0) > 0;
  const sitesQuery = useQuery({
    queryKey: [...queryKeys.sites.runningCheck, scenarioId],
    queryFn: () => listSites(1, 100, '', 'running', { scenarioId }).then(res => res.data ?? []),
    enabled: Boolean(scenarioId) && hasServerRunningSites,
    staleTime: 30_000,
  });
  const boundRunningSites = useMemo(
    () => (sitesQuery.data ?? []).filter(s => s.scenario_id === scenarioId || (s.config?.mounts ?? []).some(m => m.kind === 'scenario' && m.scenario_id === scenarioId)),
    [sitesQuery.data, scenarioId],
  );
  const extraRunningSiteNames = useMemo(() => {
    if (!serverNames?.length) return [];
    const known = new Set(boundRunningSites.map(s => s.name));
    return serverNames.filter(n => !known.has(n));
  }, [serverNames, boundRunningSites]);

  const hasBoundRunningSites = boundRunningSites.length > 0 || hasServerRunningSites;
  const isSnapshotMode = true;
  const editableWhileRunning = data?.editable_while_running ?? true;
  return {
    sitesLoading: hasServerRunningSites && sitesQuery.isLoading, boundRunningSites, extraRunningSiteNames,
    hasBoundRunningSites, isSnapshotMode, editableWhileRunning,
    lockedByRunningSite: hasBoundRunningSites && !editableWhileRunning,
  };
}

export function useUndoRedoShortcuts(opts: {
  disabled?: boolean; canUndo: boolean; canRedo: boolean; undo: () => void; redo: () => void; onSave?: () => void; ignoreSelector?: string;
}) {
  const ref = useRef(opts);
  useEffect(() => { ref.current = opts; });
  useSaveShortcut(Boolean(opts.onSave && !opts.disabled), () => ref.current.onSave?.(), { ignoreInDialog: true });
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || !(e.metaKey || e.ctrlKey) || e.altKey) return;
      const cur = ref.current;
      const key = e.key.toLowerCase();
      if (document.querySelector('[role="dialog"]')) return;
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
