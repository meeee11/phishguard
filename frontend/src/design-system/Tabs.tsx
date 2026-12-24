import { Fragment, useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import * as TabsPrimitive from '@radix-ui/react-tabs';
import { cn } from '@/lib/cn';

export interface TabItem {
  value: string; label: ReactNode; icon?: ReactNode; count?: number;
  disabled?: boolean; separatorBefore?: boolean; onPrefetch?: () => void;
}
export interface PageTabsProps { value: string; onValueChange: (value: string) => void; items: TabItem[]; className?: string }

export function PageTabs({ value, onValueChange, items, className }: PageTabsProps) {
  const listRef = useRef<HTMLDivElement | null>(null);
  const [edges, setEdges] = useState({ left: false, right: false });

  const syncEdges = useCallback((el: HTMLDivElement | null) => {
    if (!el) return;
    const maxScroll = el.scrollWidth - el.clientWidth;
    const left = el.scrollLeft > 4;
    const right = maxScroll > 4 && el.scrollLeft < maxScroll - 4;
    setEdges(prev => (prev.left === left && prev.right === right ? prev : { left, right }));
  }, []);

  useEffect(() => {
    const el = listRef.current;
    if (!el) return;
    syncEdges(el);
    const ro = new ResizeObserver(() => syncEdges(el));
    ro.observe(el);
    return () => ro.disconnect();
  }, [syncEdges, items.length]);

  return (
    <TabsPrimitive.Root value={value} onValueChange={onValueChange} activationMode="manual" className={cn('relative', className)}>
      {edges.left && (
        <div aria-hidden className="pointer-events-none absolute inset-y-0 left-0 z-10 w-6 bg-gradient-to-r from-canvas via-canvas/75 to-transparent" />
      )}
      {edges.right && (
        <div aria-hidden className="pointer-events-none absolute inset-y-0 right-0 z-10 w-6 bg-gradient-to-l from-canvas via-canvas/75 to-transparent" />
      )}
      <TabsPrimitive.List
        ref={listRef}
        onScroll={e => syncEdges(e.currentTarget)}
        className="flex max-w-full items-center gap-1 overflow-x-auto overscroll-x-contain border-b border-border [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
      >
        {items.map(item => (
          <Fragment key={item.value}>
            {item.separatorBefore && <span aria-hidden className="mx-1.5 hidden h-4 w-px bg-border-strong/70 sm:inline-block" />}
            <TabsPrimitive.Trigger
              value={item.value} disabled={item.disabled} onMouseEnter={item.onPrefetch} onFocus={item.onPrefetch}
              className={cn(
                'group relative inline-flex shrink-0 items-center gap-1.5 rounded-t-md px-3 py-2.5 text-sm font-medium whitespace-nowrap outline-none',
                'text-ink-muted transition-colors hover:text-ink focus-visible:ring-2 focus-visible:ring-brand/40 data-[state=active]:text-ink disabled:pointer-events-none disabled:opacity-45',
                'after:absolute after:inset-x-1 after:bottom-0 after:h-0.5 after:rounded-full after:bg-transparent after:transition-colors data-[state=active]:after:bg-brand',
              )}
            >
              {item.icon && <span className="inline-flex h-4 w-4 shrink-0 items-center justify-center text-current opacity-80">{item.icon}</span>}
              <span>{item.label}</span>
              {item.count !== undefined && (
                <span className="ml-0.5 rounded-full bg-surface-muted px-1.5 py-0.5 text-[11px] leading-none font-medium text-ink-muted tnum group-data-[state=active]:bg-brand-soft group-data-[state=active]:text-brand-ink">
                  {item.count}
                </span>
              )}
            </TabsPrimitive.Trigger>
          </Fragment>
        ))}
      </TabsPrimitive.List>
    </TabsPrimitive.Root>
  );
}
