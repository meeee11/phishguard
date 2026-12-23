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
