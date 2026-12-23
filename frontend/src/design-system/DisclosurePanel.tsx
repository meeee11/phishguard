import { useId, useState, type ReactNode } from 'react';
import { ChevronDown } from 'lucide-react';
import { cn } from '@/lib/cn';

export interface DisclosurePanelProps {
  title: ReactNode;
  summary?: ReactNode;
  icon?: ReactNode;
  badge?: ReactNode;
  headerAction?: ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
  bodyClassName?: string;
  children: ReactNode;
}

export function DisclosurePanel({
  title, summary, icon, badge, headerAction, defaultOpen = false, open: controlledOpen,
  onOpenChange, className, bodyClassName, children,
}: DisclosurePanelProps) {
  const [innerOpen, setInnerOpen] = useState(defaultOpen);
  const open = controlledOpen ?? innerOpen;
  const toggle = () => {
    const next = !open;
    if (controlledOpen === undefined) setInnerOpen(next);
    onOpenChange?.(next);
  };
  const panelId = useId();

  return (
    <div className={cn('overflow-hidden rounded-xl border border-border bg-surface-muted/20', className)}>
      <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
        <button
          type="button"
          aria-expanded={open}
          aria-controls={panelId}
          onClick={toggle}
          className="group flex min-w-0 flex-1 items-center gap-2.5 rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/50"
        >
          {icon && <span className="shrink-0 text-ink-muted transition-colors group-hover:text-brand" aria-hidden>{icon}</span>}
          <span className="min-w-0 flex-1">
            <span className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-semibold text-ink">{title}</span>
              {badge}
            </span>
            {summary && <span className="mt-0.5 block text-[11px] text-ink-muted">{summary}</span>}
          </span>
          <ChevronDown className={cn('h-4 w-4 shrink-0 text-ink-muted transition-transform duration-150 motion-reduce:transition-none', open && 'rotate-180')} aria-hidden />
        </button>
        {headerAction && <div className="shrink-0">{headerAction}</div>}
      </div>
      {open && <div id={panelId} className={cn('border-t border-border/70 bg-surface/65 p-3.5', bodyClassName)}>{children}</div>}
    </div>
  );
}
