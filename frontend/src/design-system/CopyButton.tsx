import { type MouseEvent, type ReactNode } from 'react';
import { Check, Copy } from 'lucide-react';
import { useT } from '@/i18n';
import { useCopyFeedback } from '@/lib/clipboard';
import { cn } from '@/lib/cn';
import { Button, type ButtonProps } from './Button';

export interface CopyButtonProps extends Omit<ButtonProps, 'onClick' | 'children'> {
  text: string;
  label?: ReactNode;
  copiedLabel?: ReactNode;
  successMessage?: string;
  tooltip?: string;
  stopPropagation?: boolean;
}

export function CopyButton({
  text,
  label,
  copiedLabel,
  successMessage,
  tooltip,
  stopPropagation = false,
  variant = 'ghost',
  size = label ? 'xs' : 'iconSm',
  className,
  disabled,
  'aria-label': ariaLabel,
  ...rest
}: CopyButtonProps) {
  const { t } = useT();
  const { copiedKey, copy } = useCopyFeedback();
  const copied = copiedKey === 'self';
  const defaultTitle = tooltip ?? (typeof label === 'string' ? label : t('common.copy'));

  const handleClick = (e: MouseEvent<HTMLButtonElement>) => {
    if (stopPropagation) e.stopPropagation();
    void copy(text, successMessage ?? t('common.copied'), 'self');
  };

  return (
    <Button
      type="button"
      variant={variant}
      size={size}
      disabled={disabled || !text}
      title={defaultTitle}
      aria-label={ariaLabel ?? defaultTitle}
      onClick={handleClick}
      className={cn(copied && 'text-success-ink', className)}
      {...rest}
    >
      {copied
        ? <Check className="h-3.5 w-3.5 shrink-0 text-success" aria-hidden />
        : <Copy className="h-3.5 w-3.5 shrink-0" aria-hidden />}
      {label !== undefined && <span>{copied ? (copiedLabel ?? label) : label}</span>}
    </Button>
  );
}
