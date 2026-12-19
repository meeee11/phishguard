import { useEffect } from 'react';
import { useBlocker } from 'react-router-dom';
import { useConfirm } from '@/design-system';

export interface UnsavedChangesGuardOptions {
  dirty: boolean;
  title: string;
  description: string;
  confirmLabel: string;
  blockSearchChange?: boolean;
}

export function useUnsavedChangesGuard({ dirty, title, description, confirmLabel, blockSearchChange = false }: UnsavedChangesGuardOptions) {
  const { confirm } = useConfirm();

  useEffect(() => {
    if (!dirty) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', onBeforeUnload, { capture: true });
    return () => window.removeEventListener('beforeunload', onBeforeUnload, { capture: true });
  }, [dirty]);

  const blocker = useBlocker(({ currentLocation, nextLocation }) =>
    dirty && (currentLocation.pathname !== nextLocation.pathname || (blockSearchChange && currentLocation.search !== nextLocation.search)),
  );

  useEffect(() => {
    if (blocker.state !== 'blocked') return;
    let active = true;
    void confirm({ title, description, confirmLabel, danger: true }).then(ok => {
      if (!active) return;
      if (ok) blocker.proceed();
      else blocker.reset();
    });
    return () => { active = false; };
  }, [blocker, confirm, title, description, confirmLabel]);
}
