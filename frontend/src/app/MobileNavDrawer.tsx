import { useEffect, type ReactNode } from 'react';
import * as DialogPrimitive from '@radix-ui/react-dialog';

export function MobileNavDrawer({ open, onOpenChange, ariaLabel, children }: {
  open: boolean; onOpenChange: (open: boolean) => void; ariaLabel: string; children: ReactNode;
}) {
  useEffect(() => {
    if (!open || typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mq = window.matchMedia('(min-width: 1024px)');
    if (mq.matches) {
      onOpenChange(false);
      return;
    }
    const handleChange = (e: MediaQueryListEvent) => {
      if (e.matches) onOpenChange(false);
    };
    mq.addEventListener('change', handleChange);
    return () => mq.removeEventListener('change', handleChange);
  }, [open, onOpenChange]);

  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="animate-fade-in fixed inset-0 z-50 bg-[var(--overlay)] backdrop-blur-[1px] lg:hidden" />
        <DialogPrimitive.Content aria-label={ariaLabel} className="animate-sheet-left fixed inset-y-0 left-0 z-50 w-64 overscroll-contain border-r border-border bg-sidebar shadow-dialog outline-none lg:hidden">
          <DialogPrimitive.Title className="sr-only">{ariaLabel}</DialogPrimitive.Title>
          <DialogPrimitive.Description className="sr-only">{ariaLabel}</DialogPrimitive.Description>
          {children}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
