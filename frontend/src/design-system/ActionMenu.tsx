import type { ReactNode } from 'react';
import * as DropdownPrimitive from '@radix-ui/react-dropdown-menu';
import { MoreHorizontal } from 'lucide-react';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { Button } from './Button';

export interface ActionMenuItem {
  label: string; icon?: ReactNode; onSelect: () => void; tone?: 'default' | 'danger';
  disabled?: boolean; separatorBefore?: boolean;
}
export interface ActionMenuProps {
  items: ActionMenuItem[]; trigger?: ReactNode; ariaLabel?: string; align?: 'start' | 'center' | 'end';
}

export function ActionMenu({ items, trigger, ariaLabel, align = 'end' }: ActionMenuProps) {
  const { t } = useT();
  const resolvedLabel = ariaLabel ?? t('common.moreActions');
  return (
    <DropdownPrimitive.Root>
      <DropdownPrimitive.Trigger asChild>
        {trigger ?? (
          <Button variant="ghost" size="iconSm" title={resolvedLabel} aria-label={resolvedLabel}>
            <MoreHorizontal className="h-4 w-4" />
          </Button>
        )}
      </DropdownPrimitive.Trigger>
      <DropdownPrimitive.Portal>
        <DropdownPrimitive.Content align={align} sideOffset={4} collisionPadding={12} className="animate-pop-in z-[60] min-w-[168px] overscroll-contain rounded-lg border border-border-strong bg-surface p-1 shadow-popover">
          {items.map((item, idx) => (
            <div key={`${item.label}-${idx}`}>
              {item.separatorBefore && <DropdownPrimitive.Separator className="my-1 h-px bg-border" />}
              <DropdownPrimitive.Item
                disabled={item.disabled} onSelect={() => item.onSelect()}
                className={cn(
                  'flex cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-xs font-medium outline-none select-none data-[disabled]:pointer-events-none data-[disabled]:opacity-45',
                  item.tone === 'danger' ? 'text-danger-ink data-[highlighted]:bg-danger-soft' : 'text-ink data-[highlighted]:bg-surface-hover',
                )}
              >
                {item.icon && <span className="inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center opacity-80">{item.icon}</span>}
                <span>{item.label}</span>
              </DropdownPrimitive.Item>
            </div>
          ))}
        </DropdownPrimitive.Content>
      </DropdownPrimitive.Portal>
    </DropdownPrimitive.Root>
  );
}
