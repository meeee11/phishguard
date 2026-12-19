import { useCallback, useEffect, useRef, useState } from 'react';

export interface DraftPersistHandle<T> {
  restored: boolean;
  clear: (cleanBaseline?: T) => void;
}
export interface UseDraftPersistOptions<T> {
  debounceMs?: number;
  enabled?: boolean;
  validate?: (raw: unknown) => raw is T;
}

const safeStringify = (val: unknown): string | null => { try { return JSON.stringify(val); } catch { return null; } };

/** Dual 32-bit FNV-1a + length fingerprint avoids retaining duplicate copies of large HTML draft JSON strings in refs. */
function jsonFingerprint(s: string | null): string | null {
  if (s == null) return null;
  let h1 = 0x811c9dc5, h2 = 0x01000193;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    h1 = Math.imul(h1 ^ c, 0x01000193);
    h2 = Math.imul(h2 ^ (c + i), 0x85ebca6b);
  }
  return `${s.length}:${h1 >>> 0}:${h2 >>> 0}`;
}

export function useDraftPersist<T>(
  key: string,
  value: T,
  onRestore: (draft: T) => void,
  { debounceMs = 1000, enabled = true, validate }: UseDraftPersistOptions<T> = {},
): DraftPersistHandle<T> {
  const [restored, setRestored] = useState(false);
  const onRestoreRef = useRef(onRestore);
  const validateRef = useRef(validate);
  const latestValueRef = useRef(value);
  const initializedKeyRef = useRef<string | null>(null);
  const baselineFpRef = useRef<string | null>(null);
  const lastStoredFpRef = useRef<string | null>(null);
  const activeKeyRef = useRef<string | null>(null);

  useEffect(() => {
    onRestoreRef.current = onRestore;
    validateRef.current = validate;
    latestValueRef.current = value;
  });

  const flushKey = useCallback((k: string) => {
    if (activeKeyRef.current !== k) return;
    const json = safeStringify(latestValueRef.current);
    const fp = jsonFingerprint(json);
    if (json == null || fp === lastStoredFpRef.current) return;
    try {
      if (fp === baselineFpRef.current) window.localStorage.removeItem(k);
      else window.localStorage.setItem(k, json);
      lastStoredFpRef.current = fp;
    } catch { /* ignore storage errors */ }
  }, []);

  useEffect(() => {
    if (!enabled || !key) {
      initializedKeyRef.current = activeKeyRef.current = null;
      setRestored(false);
      return;
    }
    if (initializedKeyRef.current === key) return;
    initializedKeyRef.current = activeKeyRef.current = key;

    const currentFp = jsonFingerprint(safeStringify(latestValueRef.current));
    baselineFpRef.current = lastStoredFpRef.current = currentFp;

    try {
      const raw = window.localStorage.getItem(key);
      const rawFp = jsonFingerprint(raw);
      if (raw != null && rawFp !== currentFp) {
        const parsed: unknown = JSON.parse(raw);
        if (!validateRef.current || validateRef.current(parsed)) {
          lastStoredFpRef.current = rawFp;
          setRestored(true);
          onRestoreRef.current(parsed as T);
          return;
        }
        window.localStorage.removeItem(key);
      }
    } catch { /* ignore */ }
    setRestored(false);
  }, [key, enabled]);

  useEffect(() => {
    if (!enabled || !key || initializedKeyRef.current !== key) return;
    const timer = window.setTimeout(() => flushKey(key), debounceMs);
    return () => window.clearTimeout(timer);
  }, [key, value, debounceMs, enabled, flushKey]);

  useEffect(() => {
    if (!enabled || !key) return;
    return () => flushKey(key);
  }, [key, enabled, flushKey]);

  const clear = useCallback((cleanBaseline?: T) => {
    const baselineFp = jsonFingerprint(safeStringify(cleanBaseline !== undefined ? cleanBaseline : latestValueRef.current));
    baselineFpRef.current = lastStoredFpRef.current = baselineFp;
    if (cleanBaseline !== undefined) latestValueRef.current = cleanBaseline;
    setRestored(false);
    if (key) try { window.localStorage.removeItem(key); } catch { /* ignore */ }
  }, [key]);

  return { restored, clear };
}
