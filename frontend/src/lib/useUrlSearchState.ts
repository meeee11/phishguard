import { useCallback, useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useDebouncedValue } from './useDebouncedValue';

let pendingBatch: { baseSearch: string; draft: URLSearchParams } | null = null;

function applySearchParamMutation(
  searchParams: URLSearchParams,
  setSearchParams: ReturnType<typeof useSearchParams>[1],
  mutate: (draft: URLSearchParams) => void,
): void {
  const baseSearch = searchParams.toString();
  if (!pendingBatch || pendingBatch.baseSearch !== baseSearch) {
    pendingBatch = { baseSearch, draft: new URLSearchParams(searchParams) };
    queueMicrotask(() => { pendingBatch = null; });
  }
  mutate(pendingBatch.draft);
  setSearchParams(new URLSearchParams(pendingBatch.draft), { replace: true });
}

export function useUrlSearchParam(key: string, defaultValue = ''): readonly [string, (next: string) => void] {
  const [searchParams, setSearchParams] = useSearchParams();
  const value = searchParams.get(key) ?? defaultValue;
  const setValue = useCallback((next: string) => {
    applySearchParamMutation(searchParams, setSearchParams, updated => {
      if (!next || next === defaultValue) updated.delete(key);
      else updated.set(key, next);
      if (key !== 'page') updated.delete('page');
    });
  }, [defaultValue, key, searchParams, setSearchParams]);
  return [value, setValue] as const;
}

export function useUrlPageParam(key = 'page'): readonly [number, (next: number) => void] {
  const [searchParams, setSearchParams] = useSearchParams();
  const raw = Number(searchParams.get(key));
  const page = Number.isFinite(raw) && raw >= 1 ? Math.floor(raw) : 1;
  const setPage = useCallback((next: number) => {
    const clamped = Math.max(1, Math.floor(next));
    applySearchParamMutation(searchParams, setSearchParams, updated => {
      if (clamped <= 1) updated.delete(key);
      else updated.set(key, String(clamped));
    });
  }, [key, searchParams, setSearchParams]);
  return [page, setPage] as const;
}

export function useDebouncedUrlSearch(
  key = 'q',
  delayMs = 280,
): readonly [string, (next: string) => void, string, (next: string) => void] {
  const [urlValue, setUrlValue] = useUrlSearchParam(key, '');
  const [inputValue, setInputValue] = useState(urlValue);
  const debouncedValue = useDebouncedValue(inputValue, delayMs);
  const lastCommittedRef = useRef(urlValue);
  const prevDebouncedRef = useRef(debouncedValue);

  useEffect(() => {
    if (urlValue !== lastCommittedRef.current) {
      lastCommittedRef.current = urlValue;
      setInputValue(urlValue);
    }
  }, [urlValue]);

  useEffect(() => {
    if (debouncedValue === prevDebouncedRef.current) return;
    prevDebouncedRef.current = debouncedValue;
    if (debouncedValue !== lastCommittedRef.current) {
      lastCommittedRef.current = debouncedValue;
      setUrlValue(debouncedValue);
    }
  }, [debouncedValue, setUrlValue]);

  const commitValue = useCallback((next: string) => {
    lastCommittedRef.current = next;
    setInputValue(next);
    setUrlValue(next);
  }, [setUrlValue]);

  return [inputValue, setInputValue, debouncedValue, commitValue] as const;
}
