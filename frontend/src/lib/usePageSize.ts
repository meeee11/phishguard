import { useCallback, useState } from 'react';

export const PAGE_SIZE_OPTIONS = [10, 20, 50, 100] as const;
const STORAGE_PREFIX = 'fishtool:v3:pageSize:';

function readStoredPageSize(key: string, fallback: number): number {
  try {
    const parsed = Number(window.localStorage.getItem(STORAGE_PREFIX + key));
    if (Number.isInteger(parsed) && parsed >= 1 && parsed <= 100) return parsed;
  } catch { /* ignore */ }
  return fallback;
}

export function usePageSize(storageKey: string, defaultSize = 20): readonly [number, (next: number) => void] {
  const [pageSize, setPageSizeState] = useState<number>(() => readStoredPageSize(storageKey, defaultSize));
  const setPageSize = useCallback((next: number) => {
    const clamped = Math.min(100, Math.max(1, Math.trunc(next) || defaultSize));
    setPageSizeState(clamped);
    try { window.localStorage.setItem(STORAGE_PREFIX + storageKey, String(clamped)); } catch { /* ignore */ }
  }, [storageKey, defaultSize]);
  return [pageSize, setPageSize] as const;
}
