import { forwardRef, useId, useMemo, useRef, useState, type InputHTMLAttributes, type KeyboardEvent, type ReactNode, type TextareaHTMLAttributes } from 'react';
import { AlertCircle, Eye, EyeOff, Search, X } from 'lucide-react';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { FieldContext, useFieldContext } from './fieldContext';

const CONTROL_BASE =
  'w-full rounded-lg border border-border-strong bg-surface text-sm text-ink placeholder:text-ink-placeholder shadow-xs transition-colors hover:border-ink-placeholder/65 focus:border-brand focus:outline-none focus:ring-2 focus:ring-brand/15 disabled:cursor-not-allowed disabled:opacity-55';
const ERR_RING = 'border-danger focus:border-danger focus:ring-danger/15';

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

export interface NumberInputProps extends Omit<InputProps, 'type' | 'value' | 'onChange' | 'min' | 'max'> {
  value: number;
  onValueChange: (value: number) => void;
  min?: number;
  max?: number;
  fallback?: number;
}

export function NumberInput({ value, onValueChange, min, max, fallback, onFocus, onBlur, onKeyDown, ...props }: NumberInputProps) {
  const [edit, setEdit] = useState<{ base: number; text: string } | null>(null);
  const clamp = (n: number) => {
    let out = Math.trunc(n);
    if (min !== undefined && out < min) out = min;
    if (max !== undefined && out > max) out = max;
    return out;
  };
  const parseDraft = (raw: string): number | null => {
    const trimmed = raw.trim();
    if (trimmed === '' || trimmed === '-' || trimmed === '+') return null;
    const n = Number(trimmed);
    return Number.isFinite(n) ? clamp(n) : null;
  };
  const activeDraft = edit !== null && edit.base === value ? edit.text : null;
  const commitDraft = (text: string) => {
    const parsed = parseDraft(text);
    const next = parsed ?? clamp(fallback ?? min ?? 0);
    onValueChange(next);
    setEdit(null);
  };
  return (
    <Input
      type="number"
      min={min}
      max={max}
      value={activeDraft ?? String(value)}
      onFocus={e => {
        setEdit({ base: value, text: String(value) });
        onFocus?.(e);
      }}
      onChange={e => {
        const raw = e.target.value;
        const parsed = parseDraft(raw);
        if (parsed !== null) {
          setEdit({ base: parsed, text: raw });
          onValueChange(parsed);
        } else {
          setEdit({ base: value, text: raw });
        }
      }}
      onKeyDown={e => {
        if (activeDraft !== null && (e.key === 'Enter' || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's'))) {
          commitDraft(activeDraft);
        }
        onKeyDown?.(e);
      }}
      onBlur={e => {
        if (activeDraft !== null) {
          commitDraft(activeDraft);
        } else {
          setEdit(null);
        }
        onBlur?.(e);
      }}
      {...props}
    />
  );
}

export interface TextareaProps extends TextareaHTMLAttributes<HTMLTextAreaElement> { hasError?: boolean }

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaProps>(function Textarea(
  { className, hasError, id, 'aria-describedby': ariaDescribedBy, 'aria-invalid': ariaInvalid, ...props },
  ref,
) {
  const field = useFieldContext();
  const resolvedError = hasError ?? field?.hasError ?? false;
  return (
    <textarea
      ref={ref} id={id ?? field?.id}
      aria-invalid={ariaInvalid ?? (resolvedError ? true : undefined)}
      aria-describedby={ariaDescribedBy ?? field?.describedBy}
      className={cn(CONTROL_BASE, 'min-h-[88px] px-3 py-2 leading-relaxed', resolvedError && ERR_RING, className)}
      {...props}
    />
  );
});

export interface PasswordInputProps extends Omit<InputProps, 'type' | 'rightSlot'> {
  showCapsLockHint?: boolean;
}

export const PasswordInput = forwardRef<HTMLInputElement, PasswordInputProps>(function PasswordInput(
  { showCapsLockHint = false, onKeyDown, onKeyUp, onBlur, ...props },
  ref,
) {
  const { t } = useT();
  const [visible, setVisible] = useState(false);
  const [capsLock, setCapsLock] = useState(false);

  const syncCapsLock = (e: KeyboardEvent<HTMLInputElement>) => {
    if (showCapsLockHint && typeof e.getModifierState === 'function') {
      setCapsLock(e.getModifierState('CapsLock'));
    }
  };

  const toggleLabel = visible ? t('auth.hidePassword') : t('auth.showPassword');
  const inputEl = (
    <Input
      ref={ref}
      type={visible ? 'text' : 'password'}
      onKeyDown={e => { syncCapsLock(e); onKeyDown?.(e); }}
      onKeyUp={e => { syncCapsLock(e); onKeyUp?.(e); }}
      onBlur={e => { if (capsLock) setCapsLock(false); onBlur?.(e); }}
      rightSlot={(
        <button
          type="button"
          tabIndex={-1}
          aria-pressed={visible}
          aria-label={toggleLabel}
          title={toggleLabel}
          onMouseDown={e => e.preventDefault()}
          onClick={() => setVisible(v => !v)}
          className="hit-target rounded p-1 text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink focus-visible:outline-2 focus-visible:outline-brand"
        >
          {visible ? <EyeOff className="h-3.5 w-3.5" aria-hidden /> : <Eye className="h-3.5 w-3.5" aria-hidden />}
        </button>
      )}
      {...props}
    />
  );

  if (!showCapsLockHint || !capsLock) return inputEl;
  return (
    <div className="space-y-1">
      {inputEl}
      <p className="text-[11px] font-medium text-warning-ink" role="status">{t('auth.capsLockOn')}</p>
    </div>
  );
});

export interface SearchInputProps {
  value: string; onChange: (value: string) => void; placeholder?: string; className?: string; ariaLabel?: string;
}

export function SearchInput({ value, onChange, placeholder, className, ariaLabel }: SearchInputProps) {
  const { t } = useT();
  const inputRef = useRef<HTMLInputElement>(null);
  return (
    <Input
      ref={inputRef}
      value={value}
      onChange={e => onChange(e.target.value)}
      onKeyDown={e => { if (e.key === 'Escape' && value) { e.preventDefault(); e.stopPropagation(); onChange(''); } }}
      placeholder={placeholder} aria-label={ariaLabel ?? placeholder}
      leftIcon={<Search className="h-3.5 w-3.5" />}
      rightSlot={value ? (
        <button
          type="button"
          onMouseDown={e => e.preventDefault()}
          onClick={() => { onChange(''); inputRef.current?.focus(); }}
          title={t('a11y.clearSearch')}
          aria-label={t('a11y.clearSearch')}
          className="hit-target rounded p-0.5 text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink focus-visible:outline-2 focus-visible:outline-brand"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      ) : null}
      wrapperClassName={className} className="h-8 text-xs"
    />
  );
}
