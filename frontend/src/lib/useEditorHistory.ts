import { useCallback, useEffect, useRef, useState } from 'react';

export interface UseEditorHistoryOptions<T> {
  capture: () => T;
  apply: (snapshot: T) => void;
  equals?: (a: T, b: T) => boolean;
  debounceMs?: number;
  limit?: number;
  maxBytes?: number;
}

function estimateSnapshotBytes(val: unknown, depth = 0): number {
  if (val == null || depth > 6) return 8;
  if (typeof val === 'string') return val.length * 2;
  if (typeof val !== 'object') return 8;
  let total = 32;
  if (Array.isArray(val)) {
    for (let i = 0; i < val.length; i++) total += estimateSnapshotBytes(val[i], depth + 1);
    return total;
  }
  for (const v of Object.values(val as Record<string, unknown>)) total += estimateSnapshotBytes(v, depth + 1);
  return total;
}
export interface EditorHistory<T> {
  commit: () => void;
  commitNow: (explicit?: T) => void;
  resetHistory: (baseline?: T) => void;
  undo: () => void;
  redo: () => void;
  canUndo: boolean;
  canRedo: boolean;
}

export function useEditorHistory<T>({
  capture, apply, equals = Object.is, debounceMs = 600, limit = 50, maxBytes = 2_000_000,
}: UseEditorHistoryOptions<T>): EditorHistory<T> {
  const captureRef = useRef(capture);
  const applyRef = useRef(apply);
  const equalsRef = useRef(equals);
  useEffect(() => { captureRef.current = capture; applyRef.current = apply; equalsRef.current = equals; });

  const entriesRef = useRef<T[]>([]);
  const sizesRef = useRef<number[]>([]);
  const totalBytesRef = useRef(0);
  const pointerRef = useRef(0);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const restoringRef = useRef(false);
  const [pointerView, setPointerView] = useState(0);
  const [lengthView, setLengthView] = useState(0);
  const [pendingView, setPendingView] = useState(false);

  const syncViews = useCallback(() => {
    setPointerView(pointerRef.current);
    setLengthView(entriesRef.current.length);
  }, []);

  const clearTimer = useCallback((silent = false) => {
    if (timerRef.current != null) { clearTimeout(timerRef.current); timerRef.current = null; }
    if (!silent) setPendingView(false);
  }, []);

  const pushSnapshot = useCallback((snapshot: T) => {
    if (restoringRef.current) return;
    const entries = entriesRef.current;
    const sizes = sizesRef.current;
    const snapBytes = estimateSnapshotBytes(snapshot);
    if (entries.length === 0) {
      entries.push(snapshot);
      sizes.push(snapBytes);
      totalBytesRef.current = snapBytes;
      pointerRef.current = 0;
      syncViews();
      return;
    }
    if (equalsRef.current(entries[pointerRef.current]!, snapshot)) return;
    entries.splice(pointerRef.current + 1, entries.length, snapshot);
    const removed = sizes.splice(pointerRef.current + 1, sizes.length, snapBytes);
    for (const r of removed) totalBytesRef.current -= r;
    totalBytesRef.current += snapBytes;
    while (entries.length > limit || (entries.length > 2 && totalBytesRef.current > maxBytes)) {
      entries.shift();
      totalBytesRef.current -= sizes.shift() ?? 0;
    }
    pointerRef.current = entries.length - 1;
    syncViews();
  }, [limit, maxBytes, syncViews]);

  const commitNow = useCallback((explicit?: T) => {
    clearTimer();
    pushSnapshot(explicit !== undefined ? explicit : captureRef.current());
  }, [clearTimer, pushSnapshot]);

  const commit = useCallback(() => {
    if (restoringRef.current) return;
    clearTimer(true);
    setPendingView(true);
    timerRef.current = setTimeout(() => { timerRef.current = null; setPendingView(false); pushSnapshot(captureRef.current()); }, debounceMs);
  }, [clearTimer, debounceMs, pushSnapshot]);

  const resetHistory = useCallback((baseline?: T) => {
    clearTimer();
    const initial = baseline !== undefined ? baseline : captureRef.current();
    const sz = estimateSnapshotBytes(initial);
    entriesRef.current = [initial];
    sizesRef.current = [sz];
    totalBytesRef.current = sz;
    pointerRef.current = 0;
    syncViews();
  }, [clearTimer, syncViews]);

  const step = useCallback((delta: -1 | 1) => {
    clearTimer();
    pushSnapshot(captureRef.current());
    const next = pointerRef.current + delta;
    const target = entriesRef.current[next];
    if (next < 0 || next >= entriesRef.current.length || target === undefined) return;
    restoringRef.current = true;
    try { applyRef.current(target); } finally { restoringRef.current = false; }
    pointerRef.current = next;
    syncViews();
  }, [clearTimer, pushSnapshot, syncViews]);

  const undo = useCallback(() => step(-1), [step]);
  const redo = useCallback(() => step(1), [step]);
  useEffect(() => () => clearTimer(true), [clearTimer]);

  return {
    commit, commitNow, resetHistory, undo, redo,
    canUndo: pointerView > 0 || (pendingView && lengthView > 0),
    canRedo: !pendingView && pointerView < lengthView - 1,
  };
}
