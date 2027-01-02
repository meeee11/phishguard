import { forwardRef, useRef, useState, type KeyboardEvent, type TextareaHTMLAttributes } from 'react';
import { Eye, EyeOff, Search, X } from 'lucide-react';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useFieldContext } from './fieldContext';
import { CONTROL_BASE, ERR_RING, Field, Input, type FieldProps, type InputProps } from './FieldInput';

export { Field, Input, type FieldProps, type InputProps };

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
