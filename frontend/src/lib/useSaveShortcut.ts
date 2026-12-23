import { useEffect, useRef } from 'react';

export interface SaveShortcutOptions {
  /** Skip firing when any dialog/modal is currently open (for page-level forms). */
  ignoreInDialog?: boolean;
}

export function useSaveShortcut(enabled: boolean, onSave: () => void, options?: SaveShortcutOptions): void {
  const saveRef = useRef(onSave);
  useEffect(() => { saveRef.current = onSave; });
  const ignoreInDialog = options?.ignoreInDialog ?? false;

  useEffect(() => {
    if (!enabled) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || document.querySelector('[role="alertdialog"]')) return;
      if (ignoreInDialog ? document.querySelector('[role="dialog"]') : document.querySelectorAll('[role="dialog"]').length > 1) return;
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 's') {
        e.preventDefault();
        saveRef.current();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [enabled, ignoreInDialog]);
}
