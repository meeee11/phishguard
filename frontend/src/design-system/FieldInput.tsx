import { forwardRef, useId, useMemo, type InputHTMLAttributes, type ReactNode } from 'react';
import { AlertCircle } from 'lucide-react';
import { cn } from '@/lib/cn';
import { FieldContext, useFieldContext } from './fieldContext';

export const CONTROL_BASE =
  'w-full rounded-lg border border-border-strong bg-surface text-sm text-ink placeholder:text-ink-placeholder shadow-xs transition-colors hover:border-ink-placeholder/65 focus:border-brand focus:outline-none focus:ring-2 focus:ring-brand/15 disabled:cursor-not-allowed disabled:opacity-55';
export const ERR_RING = 'border-danger focus:border-danger focus:ring-danger/15';

export interface FieldProps {
  label?: ReactNode; htmlFor?: string; required?: boolean; hint?: ReactNode; error?: string;
  children: ReactNode; className?: string;
}

export function Field({ label, htmlFor, required, hint, error, children, className }: FieldProps) {
  const autoId = useId();
  const fieldId = htmlFor ?? autoId;
  const errorId = error ? `${fieldId}-error` : undefined;
  const hintId = !error && hint ? `${fieldId}-hint` : undefined;

  const fieldCtx = useMemo(
    () => ({ id: fieldId, describedBy: errorId ?? hintId, hasError: Boolean(error) }),
    [fieldId, errorId, hintId, error],
  );

  return (
    <FieldContext.Provider value={fieldCtx}>
      <div className={cn('space-y-1.5', className)}>
        {label && (
          <label htmlFor={fieldId} className="block text-xs font-medium text-ink">
            {label}{required && <span className="ml-0.5 text-danger">*</span>}
          </label>
        )}
        {children}
        {error ? (
          <p id={errorId} className="flex items-start gap-1.5 text-xs text-danger-ink" role="alert">
            <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden />
            <span>{error}</span>
          </p>
        ) : hint && <p id={hintId} className="text-xs text-ink-muted">{hint}</p>}
      </div>
    </FieldContext.Provider>
  );
}

export interface InputProps extends InputHTMLAttributes<HTMLInputElement> {
  hasError?: boolean; leftIcon?: ReactNode; rightSlot?: ReactNode; wrapperClassName?: string;
}

export const Input = forwardRef<HTMLInputElement, InputProps>(function Input(
  { className, wrapperClassName, hasError, leftIcon, rightSlot, id, 'aria-describedby': ariaDescribedBy, 'aria-invalid': ariaInvalid, ...props },
  ref,
) {
  const field = useFieldContext();
  const resolvedError = hasError ?? field?.hasError ?? false;
  const el = (
    <input
      ref={ref} id={id ?? field?.id}
      aria-invalid={ariaInvalid ?? (resolvedError ? true : undefined)}
      aria-describedby={ariaDescribedBy ?? field?.describedBy}
      className={cn(CONTROL_BASE, 'h-9 px-3', leftIcon && 'pl-9', rightSlot && 'pr-9', resolvedError && ERR_RING, className)}
      {...props}
    />
  );
  if (!leftIcon && !rightSlot) return el;
  return (
    <div className={cn('relative flex w-full items-center', wrapperClassName)}>
      {leftIcon && <span className="pointer-events-none absolute left-3 text-ink-muted" aria-hidden>{leftIcon}</span>}
      {el}
      {rightSlot && <div className="absolute right-2 flex items-center">{rightSlot}</div>}
    </div>
  );
});
