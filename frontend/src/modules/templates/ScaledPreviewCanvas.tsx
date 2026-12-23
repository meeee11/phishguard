import { memo, useEffect, useRef, useState } from 'react';
import { Globe, Mail } from 'lucide-react';
import { cn } from '@/lib/cn';
import { PREVIEW_CSP_POLICY } from './TemplatePreviewFrame';

export interface ScaledPreviewCanvasProps {
  srcDoc: string;
  variant: 'email' | 'browser';
  title: string;
  chromeLabel?: string;
  accentColor?: string;
  emptyLabel?: string;
  viewportWidth?: number;
  className?: string;
}

const THUMB_RESET_STYLE = '<style>html,body{overflow:hidden!important;margin:0;}</style>';

export const ScaledPreviewCanvas = memo(function ScaledPreviewCanvas({
  srcDoc,
  variant,
  title,
  chromeLabel,
  accentColor,
  emptyLabel,
  viewportWidth,
  className,
}: ScaledPreviewCanvasProps) {
  const virtualW = viewportWidth ?? (variant === 'browser' ? 960 : 640);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const viewportRef = useRef<HTMLDivElement | null>(null);
  const [visible, setVisible] = useState(() => typeof IntersectionObserver === 'undefined');
  const [box, setBox] = useState({ width: 320, height: 180 });

  useEffect(() => {
    const node = stageRef.current;
    if (!node || typeof IntersectionObserver === 'undefined') {
      setVisible(true);
      return;
    }
    // Bidirectional visibility window: unmounts off-screen iframes when scrolled
    // >260px away so large template/kit galleries cap live iframes to <=8 instead of 100+.
    const io = new IntersectionObserver(
      entries => {
        const isIn = entries.some(e => e.isIntersecting);
        setVisible(prev => (prev === isIn ? prev : isIn));
      },
      { rootMargin: '260px 0px' },
    );
    io.observe(node);
    return () => io.disconnect();
  }, []);

  useEffect(() => {
    if (!visible) return;
    const el = viewportRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    // Read dimensions from ResizeObserver contentRect (never getBoundingClientRect)
    // to eliminate synchronous forced layout across card grids.
    const ro = new ResizeObserver(entries => {
      const rect = entries[0]?.contentRect;
      if (rect && rect.width > 0 && rect.height > 0) {
        setBox(prev => (Math.abs(prev.width - rect.width) < 1 && Math.abs(prev.height - rect.height) < 1
          ? prev
          : { width: rect.width, height: rect.height }));
      }
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [visible]);

  const scale = Math.max(0.2, Math.min(1, box.width / virtualW));
  const scaledHeight = Math.ceil(box.height / scale) + 16;
  const hasDoc = Boolean(srcDoc.trim());
  const backdropStyle = accentColor
    ? {
        backgroundImage: `radial-gradient(120% 100% at 0% 0%, color-mix(in srgb, ${accentColor} 14%, transparent), transparent 62%), radial-gradient(90% 90% at 100% 100%, color-mix(in srgb, ${accentColor} 10%, transparent), transparent 60%)`,
      }
    : undefined;

  return (
    <div
      ref={stageRef}
      style={backdropStyle}
      className={cn(
        'relative aspect-[16/10] w-full overflow-hidden bg-surface-muted/75 px-3 pt-3',
        className,
      )}
    >
      <div className="flex h-full w-full flex-col overflow-hidden rounded-t-lg border border-b-0 border-border/80 bg-white shadow-xs">
        {/* Miniature frame chrome differentiates Email vs Landing Page at a glance */}
        <div className="flex h-6 shrink-0 items-center gap-1.5 border-b border-border/60 bg-surface-muted/65 px-2.5">
          {variant === 'browser' ? (
            <>
              <span className="flex items-center gap-1" aria-hidden>
                <span className="size-1.5 rounded-full bg-border-strong/80" />
                <span className="size-1.5 rounded-full bg-border-strong/80" />
                <span className="size-1.5 rounded-full bg-border-strong/80" />
              </span>
              <span className="ml-1 flex min-w-0 flex-1 items-center gap-1 rounded bg-surface/90 px-1.5 py-0.5 font-mono text-[10px] leading-none text-ink-muted">
                <Globe className="size-2.5 shrink-0 opacity-70" aria-hidden />
                <span className="truncate">{chromeLabel || '/'}</span>
              </span>
            </>
          ) : (
            <>
              <Mail className="size-3 shrink-0 text-ink-muted" aria-hidden />
              {chromeLabel ? (
                <span className="truncate text-[10px] font-medium text-ink-secondary">{chromeLabel}</span>
              ) : (
                <span className="h-1.5 w-24 rounded-full bg-border/80" aria-hidden />
              )}
            </>
          )}
        </div>

        {/* Scaled sandboxed viewport */}
        <div ref={viewportRef} className="relative min-h-0 flex-1 overflow-hidden bg-white">
          {hasDoc ? (
            visible ? (
              <iframe
                title={title}
                sandbox=""
                referrerPolicy="no-referrer"
                tabIndex={-1}
                srcDoc={PREVIEW_CSP_POLICY + THUMB_RESET_STYLE + srcDoc}
                style={{
                  width: `${virtualW}px`,
                  height: `${scaledHeight}px`,
                  transform: `scale(${scale})`,
                  transformOrigin: 'top left',
                }}
                className="pointer-events-none block border-0 bg-white select-none"
              />
            ) : (
              <div className="h-full w-full bg-surface-muted/30" aria-hidden />
            )
          ) : (
            <div className="flex h-full items-center justify-center px-4 text-center text-xs text-ink-muted">
              {emptyLabel || '—'}
            </div>
          )}
          <div
            aria-hidden
            className="pointer-events-none absolute inset-x-0 bottom-0 h-7 bg-gradient-to-t from-white/95 via-white/45 to-transparent"
          />
        </div>
      </div>
    </div>
  );
});
