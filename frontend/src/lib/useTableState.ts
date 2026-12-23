import { useCallback, useEffect, useState } from 'react';
import { useDebouncedValue } from './useDebouncedValue';
import { usePageSize } from './usePageSize';

export interface TableStateOptions {
  initialSearch?: string;
  resetKey?: string;
}

export function useTableState(storageKey: string, defaultSize: number, options?: TableStateOptions) {
  const initialSearch = options?.initialSearch ?? '';
  const resetKey = options?.resetKey ?? '';
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePageSize(storageKey, defaultSize);
  const [search, setSearch] = useState(initialSearch);
  const debouncedSearch = useDebouncedValue(search, 280);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const setSearchReset = useCallback((v: string) => { setSearch(v); setPage(1); }, []);
  useEffect(() => { setSelectedIds([]); }, [page, pageSize, debouncedSearch, resetKey]);
  return {
    page, setPage, pageSize, setPageSize,
    search, setSearch, setSearchReset, debouncedSearch,
    selectedIds, setSelectedIds,
  };
}

export type TableState = ReturnType<typeof useTableState>;
