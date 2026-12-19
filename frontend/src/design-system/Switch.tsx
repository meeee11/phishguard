import type { ReactNode } from 'react';
import * as SwitchPrimitive from '@radix-ui/react-switch';
import { cn } from '@/lib/cn';

export interface SwitchProps {
  checked: boolean; onCheckedChange: (checked: boolean) => void;
  id?: string; label?: ReactNode; disabled?: boolean; className?: string; 'aria-label'?: string;
}

export function Switch({ checked, onCheckedChange, id, label, disabled, className, 'aria-label': ariaLabel }: SwitchProps) {
  const control = (
    <SwitchPrimitive.Root
      id={id} checked={checked} disabled={disabled} aria-label={ariaLabel} onCheckedChange={onCheckedChange}
      className="hit-target relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border border-transparent bg-border-strong transition-colors duration-150 data-[state=checked]:bg-brand focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand disabled:cursor-not-allowed disabled:opacity-50"
    >
      <SwitchPrimitive.Thumb className="pointer-events-none block h-4 w-4 translate-x-0.5 rounded-full bg-white shadow-xs transition-transform duration-200 ease-[var(--ease-spring)] data-[state=checked]:translate-x-[18px]" />
    </SwitchPrimitive.Root>
  );
  if (!label) return control;
  return (
    <label htmlFor={id} className={cn('inline-flex cursor-pointer items-center gap-2.5 text-sm text-ink select-none', disabled && 'cursor-not-allowed opacity-55', className)}>
      {control}<span>{label}</span>
    </label>
  );
}
