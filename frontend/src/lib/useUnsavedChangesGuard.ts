import { useEffect, useRef } from 'react';
import { useBlocker } from 'react-router-dom';
import { useConfirm } from '@/design-system';
import { useT } from '@/i18n';

export interface UnsavedChangesGuardOptions {
  dirty: boolean;
  title?: string;
  description?: string;
  confirmLabel?: string;
  blockSearchChange?: boolean;
  onProceed?: () => void;
}

export function useUnsavedChangesGuard({ dirty, title, description, confirmLabel, blockSearchChange = false, onProceed }: UnsavedChangesGuardOptions) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const resolvedTitle = title ?? t('common.unsavedCloseTitle');
  const resolvedDescription = description ?? t('common.unsavedCloseDesc');
  const resolvedConfirmLabel = confirmLabel ?? t('common.discardChanges');
  const onProceedRef = useRef(onProceed);
  useEffect(() => { onProceedRef.current = onProceed; });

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
    void confirm({ title: resolvedTitle, description: resolvedDescription, confirmLabel: resolvedConfirmLabel, danger: true }).then(ok => {
      if (!active) return;
      if (ok) {
        onProceedRef.current?.();
        blocker.proceed();
      } else {
        blocker.reset();
      }
    });
    return () => { active = false; };
  }, [blocker, confirm, resolvedTitle, resolvedDescription, resolvedConfirmLabel]);
}

export function useUnsavedTabGuard(dirty: boolean) {
  useUnsavedChangesGuard({ dirty, blockSearchChange: true });
}
