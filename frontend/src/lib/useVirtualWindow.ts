import { useCallback, useEffect, useRef, useState, type RefObject, type UIEvent } from 'react';

export interface VirtualWindowOptions {
  itemCount: number;
  estimateRowHeight: number;
  overscan?: number;
  threshold?: number;
  fallbackViewportHeight?: number;
}
export interface VirtualWindowResult<T extends HTMLElement> {
  containerRef: RefObject<T | null>;
  virtualized: boolean;
  startIndex: number;
  endIndex: number;
  topSpacerHeight: number;
  bottomSpacerHeight: number;
  onScroll: (e: UIEvent<T>) => void;
}

function computeRange(scrollTop: number, viewportHeight: number, itemCount: number, estimateRowHeight: number, overscan: number) {
  if (itemCount <= 0) return { start: 0, end: 0 };
  const rowH = Math.max(1, estimateRowHeight);
  const visible = Math.max(1, Math.ceil(viewportHeight / rowH));
  const start = Math.max(0, Math.min(Math.floor(Math.max(0, scrollTop) / rowH) - overscan, Math.max(0, itemCount - visible)));
  return { start, end: Math.min(itemCount, start + visible + overscan * 2) };
}

export function useVirtualWindow<T extends HTMLElement = HTMLDivElement>({
  itemCount, estimateRowHeight, overscan = 8, threshold = 80, fallbackViewportHeight = 600,
}: VirtualWindowOptions): VirtualWindowResult<T> {
  const virtualized = itemCount >= threshold;
  const containerRef = useRef<T | null>(null);
  const [viewportHeight, setViewportHeight] = useState(fallbackViewportHeight);
  const [windowState, setWindowState] = useState(() => ({
    scrollTop: 0, ...computeRange(0, fallbackViewportHeight, itemCount, estimateRowHeight, overscan),
  }));

  useEffect(() => {
    const el = containerRef.current;
    if (!virtualized || !el || typeof ResizeObserver === 'undefined') return;
    const measure = () => {
      const h = Math.round(el.clientHeight);
      if (h > 0) setViewportHeight(prev => (prev === h ? prev : h));
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [virtualized]);

  const effectiveViewport = viewportHeight > 0 ? viewportHeight : fallbackViewportHeight;

  useEffect(() => {
    const el = containerRef.current;
    if (!el || !virtualized) return;
    const maxScroll = Math.max(0, itemCount * Math.max(1, estimateRowHeight) - effectiveViewport);
    if (el.scrollTop > maxScroll) {
      el.scrollTop = maxScroll;
      const clamped = computeRange(maxScroll, effectiveViewport, itemCount, estimateRowHeight, overscan);
      setWindowState(prev =>
        prev.scrollTop === maxScroll && prev.start === clamped.start && prev.end === clamped.end
          ? prev : { scrollTop: maxScroll, ...clamped },
      );
    }
  }, [virtualized, itemCount, estimateRowHeight, effectiveViewport, overscan]);

  const scrollRafRef = useRef(0);
  const pendingScrollTopRef = useRef<number | null>(null);
  const scrollCfgRef = useRef({ effectiveViewport, itemCount, estimateRowHeight, overscan });
  useEffect(() => {
    scrollCfgRef.current = { effectiveViewport, itemCount, estimateRowHeight, overscan };
  }, [effectiveViewport, itemCount, estimateRowHeight, overscan]);
  useEffect(() => () => {
    if (scrollRafRef.current) window.cancelAnimationFrame(scrollRafRef.current);
  }, []);

  const applyScrollTop = useCallback((top: number) => {
    const cfg = scrollCfgRef.current;
    const next = computeRange(top, cfg.effectiveViewport, cfg.itemCount, cfg.estimateRowHeight, cfg.overscan);
    setWindowState(prev => (prev.start === next.start && prev.end === next.end ? prev : { scrollTop: top, ...next }));
  }, []);

  // Leading-edge rAF throttle: applies the first scroll immediately (zero initial lag)
  // and coalesces rapid 120Hz trackpad bursts into at most one React update per frame.
  const onScroll = useCallback((e: UIEvent<T>) => {
    if (!virtualized) return;
    const top = e.currentTarget.scrollTop;
    if (typeof requestAnimationFrame === 'undefined') {
      applyScrollTop(top);
      return;
    }
    if (scrollRafRef.current === 0) {
      applyScrollTop(top);
      scrollRafRef.current = window.requestAnimationFrame(() => {
        scrollRafRef.current = 0;
        const queued = pendingScrollTopRef.current;
        pendingScrollTopRef.current = null;
        if (queued !== null) applyScrollTop(queued);
      });
    } else {
      pendingScrollTopRef.current = top;
    }
  }, [virtualized, applyScrollTop]);

  if (!virtualized) {
    return { containerRef, virtualized: false, startIndex: 0, endIndex: itemCount, topSpacerHeight: 0, bottomSpacerHeight: 0, onScroll };
  }
  const { start: startIndex, end: endIndex } = computeRange(windowState.scrollTop, effectiveViewport, itemCount, estimateRowHeight, overscan);
  const rowH = Math.max(1, estimateRowHeight);
  return {
    containerRef, virtualized: true, startIndex, endIndex,
    topSpacerHeight: startIndex * rowH, bottomSpacerHeight: Math.max(0, (itemCount - endIndex) * rowH), onScroll,
  };
}
