import { useCallback } from 'react';
import { useLocalStorageState } from './useLocalStorageState';

export const PAGE_SIZE_OPTIONS = [10, 20, 50, 100] as const;
const STORAGE_PREFIX = 'pg:page-size:';
const serializePageSize = (v: number) => String(v);

export function usePageSize(storageKey: string, defaultSize = 20): readonly [number, (next: number) => void] {
  const read = useCallback((raw: string | null) => {
    const parsed = Number(raw);
    return Number.isInteger(parsed) && parsed >= 1 && parsed <= 100 ? parsed : defaultSize;
  }, [defaultSize]);
  const [pageSize, setRaw] = useLocalStorageState<number>(STORAGE_PREFIX + storageKey, read, serializePageSize);
  const setPageSize = useCallback((next: number) => {
    setRaw(Math.min(100, Math.max(1, Math.trunc(next) || defaultSize)));
  }, [setRaw, defaultSize]);
  return [pageSize, setPageSize] as const;
}
