import { useCallback, useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import { useT } from '@/i18n';

function resolveCopyContainer(explicit?: HTMLElement | null): HTMLElement | null {
  if (explicit?.isConnected) return explicit;
  if (typeof document === 'undefined') return null;
  if (document.activeElement instanceof HTMLElement) {
    const dlg = document.activeElement.closest<HTMLElement>('[role="dialog"], [role="alertdialog"]');
    if (dlg?.isConnected) return dlg;
  }
  const dialogs = document.querySelectorAll<HTMLElement>('[role="dialog"][data-state="open"], [role="alertdialog"][data-state="open"]');
  const topmost = dialogs[dialogs.length - 1];
  return topmost?.isConnected ? topmost : document.body;
}

async function copyToClipboard(text: string, container?: HTMLElement | null): Promise<boolean> {
  if (!text) return false;
  if (typeof navigator !== 'undefined' && typeof window !== 'undefined' && window.isSecureContext && typeof navigator.clipboard?.writeText === 'function') {
    try { await navigator.clipboard.writeText(text); return true; } catch { /* fallback */ }
  }
  if (typeof document === 'undefined' || typeof document.execCommand !== 'function') return false;
  const host = resolveCopyContainer(container);
  if (!host) return false;

  const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.setAttribute('aria-hidden', 'true');
  textarea.tabIndex = -1;
  Object.assign(textarea.style, {
    position: 'fixed', top: '0', left: '0', width: '1px', height: '1px',
    padding: '0', border: '0', outline: '0', opacity: '0', pointerEvents: 'none', fontSize: '12pt',
  });

  host.appendChild(textarea);
  try {
    textarea.focus({ preventScroll: true });
    textarea.select();
    textarea.setSelectionRange(0, text.length);
    return Boolean(document.execCommand('copy'));
  } catch {
    return false;
  } finally {
    if (textarea.parentNode === host) host.removeChild(textarea);
    if (previousFocus?.isConnected) try { previousFocus.focus({ preventScroll: true }); } catch { /* ignore */ }
  }
}

export async function copyWithToast(text: string, okMsg: string, failMsg?: string): Promise<boolean> {
  const ok = await copyToClipboard(text);
  if (ok) toast.success(okMsg);
  else if (failMsg) toast.error(failMsg);
  return ok;
}

export function useCopyFeedback() {
  const { t } = useT();
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const timerRef = useRef<number | null>(null);
  useEffect(() => () => { if (timerRef.current !== null) window.clearTimeout(timerRef.current); }, []);
  const copy = useCallback(async (text: string, successMsg: string, key?: string) => {
    if (!(await copyWithToast(text, successMsg, t('common.copyFailed')))) return;
    if (!key) return;
    setCopiedKey(key);
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setCopiedKey(prev => (prev === key ? null : prev)), 2000);
  }, [t]);
  return { copiedKey, setCopiedKey, copy };
}
