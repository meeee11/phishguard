import { useCallback, useState } from 'react';

export function useLocalStorageState<T>(
  key: string,
  read: (raw: string | null) => T,
  serialize: (value: T) => string,
): readonly [T, (next: T | ((prev: T) => T)) => void] {
  const [value, setValueState] = useState<T>(() => {
    try { return read(window.localStorage.getItem(key)); }
    catch { return read(null); }
  });
  const setValue = useCallback((next: T | ((prev: T) => T)) => {
    setValueState(prev => {
      const resolved = typeof next === 'function' ? (next as (p: T) => T)(prev) : next;
      try { window.localStorage.setItem(key, serialize(resolved)); } catch { /* ignore */ }
      return resolved;
    });
  }, [key, serialize]);
  return [value, setValue] as const;
}

const serializeBool = (v: boolean) => (v ? '1' : '0');
const readBoolFalse = (raw: string | null) => raw === '1';
const readBoolTrue = (raw: string | null) => raw !== '0';

export function useBooleanStorage(key: string, defaultValue = false) {
  return useLocalStorageState<boolean>(key, defaultValue ? readBoolTrue : readBoolFalse, serializeBool);
}

export type SplitGalleryViewMode = 'split' | 'gallery';
const parseSplitGallery = (raw: string | null): SplitGalleryViewMode => (raw === 'gallery' ? 'gallery' : 'split');
const identityStr = (v: SplitGalleryViewMode) => v;

export function useSplitGalleryView(viewKey: string, previewOpenKey: string) {
  const [viewMode, setViewMode] = useLocalStorageState<SplitGalleryViewMode>(viewKey, parseSplitGallery, identityStr);
  const [previewOpen, setPreviewOpen] = useBooleanStorage(previewOpenKey, true);
  return { viewMode, setViewMode, previewOpen, setPreviewOpen };
}
