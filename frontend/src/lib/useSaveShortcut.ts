import { useEffect, useRef } from 'react';

export interface SaveShortcutOptions {
  /** Skip firing when any dialog/modal is currently open (for page-level forms). */
  ignoreInDialog?: boolean;
  /**
   * Keep intercepting Ctrl/Cmd+S (suppressing the browser "Save Page" dialog) even when
   * `enabled` is temporarily false (clean form, pending submit, or incomplete fields).
   * Defaults to `true` for page-level (`ignoreInDialog`) forms, or `enabled` for dialogs.
   */
  active?: boolean;
}

export function useSaveShortcut(enabled: boolean, onSave: () => void, options?: SaveShortcutOptions): void {
  const saveRef = useRef(onSave);
  const enabledRef = useRef(enabled);
  useEffect(() => {
    saveRef.current = onSave;
    enabledRef.current = enabled;
  });
  const ignoreInDialog = options?.ignoreInDialog ?? false;
  const shouldListen = options?.active ?? (ignoreInDialog ? true : enabled);

  useEffect(() => {
    if (!shouldListen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || document.querySelector('[role="alertdialog"]')) return;
      if (ignoreInDialog ? document.querySelector('[role="dialog"]') : document.querySelectorAll('[role="dialog"]').length > 1) return;
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (enabledRef.current) saveRef.current();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [shouldListen, ignoreInDialog]);
}
