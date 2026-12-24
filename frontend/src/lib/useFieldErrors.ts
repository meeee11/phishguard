import { useCallback, useState } from 'react';
import { extractFieldErrors } from '@/api/client';

function focusFirstInvalidField() {
  if (typeof window === 'undefined' || typeof document === 'undefined') return;
  window.requestAnimationFrame(() => {
    const dialogs = document.querySelectorAll<HTMLElement>('[role="dialog"][data-state="open"]');
    const scope: ParentNode = dialogs[dialogs.length - 1] ?? document.querySelector('main') ?? document;
    const target = scope.querySelector<HTMLElement>('[aria-invalid="true"]:not([disabled])');
    if (!target) return;
    target.scrollIntoView?.({ behavior: 'smooth', block: 'center' });
    try { target.focus({ preventScroll: true }); } catch { /* ignore */ }
  });
}

export function useFieldErrors<K extends string = string>() {
  const [errors, setErrors] = useState<Partial<Record<K, string>>>({});

  const setFromError = useCallback((err: unknown): Record<string, string> => {
    const mapped = extractFieldErrors(err);
    setErrors(mapped as Partial<Record<K, string>>);
    if (Object.keys(mapped).length > 0) focusFirstInvalidField();
    return mapped;
  }, []);

  const setFieldError = useCallback((field: K, message: string | undefined) => {
    setErrors(prev => {
      if (!message) {
        if (!(field in prev)) return prev;
        const next = { ...prev };
        delete next[field];
        return next;
      }
      return { ...prev, [field]: message };
    });
  }, []);

  const clearField = useCallback((field: K) => setFieldError(field, undefined), [setFieldError]);
  const clearAll = useCallback(() => setErrors({}), []);

  return { errors, setFromError, setFieldError, clearField, clearAll, hasErrors: Object.keys(errors).length > 0 };
}
