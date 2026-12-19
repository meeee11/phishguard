import type { ReactNode } from 'react';
import * as CheckboxPrimitive from '@radix-ui/react-checkbox';
import { Check, Minus } from 'lucide-react';
import { cn } from '@/lib/cn';

export interface CheckboxProps {
  checked: boolean | 'indeterminate'; onCheckedChange: (checked: boolean) => void;
  id?: string; label?: ReactNode; disabled?: boolean; className?: string; 'aria-label'?: string;
}

export function Checkbox({ checked, onCheckedChange, id, label, disabled, className, 'aria-label': ariaLabel }: CheckboxProps) {
  const box = (
    <CheckboxPrimitive.Root
      id={id} checked={checked} disabled={disabled} aria-label={ariaLabel}
      onCheckedChange={val => onCheckedChange(val === true)}
      className={cn(
        'flex h-4 w-4 shrink-0 items-center justify-center rounded border border-border-strong bg-surface shadow-xs transition-colors',
        'data-[state=checked]:border-brand data-[state=checked]:bg-brand data-[state=checked]:text-on-brand',
        'data-[state=indeterminate]:border-brand data-[state=indeterminate]:bg-brand data-[state=indeterminate]:text-on-brand',
        'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand disabled:cursor-not-allowed disabled:opacity-50',
      )}
    >
      <CheckboxPrimitive.Indicator>
        {checked === 'indeterminate' ? <Minus className="h-3 w-3 stroke-[2.5]" /> : <Check className="h-3 w-3 stroke-[2.5]" />}
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  );
  if (!label) return box;
  return (
    <label htmlFor={id} className={cn('inline-flex cursor-pointer items-start gap-2 text-xs leading-5 text-ink-secondary select-none', disabled && 'cursor-not-allowed opacity-55', className)}>
      <span className="mt-0.5">{box}</span><span>{label}</span>
    </label>
  );
}
