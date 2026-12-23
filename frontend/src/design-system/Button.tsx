import { forwardRef, type ButtonHTMLAttributes } from 'react';
import { Slot } from '@radix-ui/react-slot';
import { cva, type VariantProps } from 'class-variance-authority';
import { Loader2 } from 'lucide-react';
import { cn } from '@/lib/cn';

const buttonVariants = cva(
  'inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-lg font-medium tracking-[-0.005em] transition-[background-color,border-color,color,box-shadow,transform] duration-150 select-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand disabled:pointer-events-none disabled:opacity-50',
  {
    variants: {
      variant: {
        primary: 'border border-brand-hover/40 bg-brand text-on-brand shadow-primary hover:bg-brand-hover active:scale-[0.985] active:translate-y-[0.5px] motion-reduce:active:scale-100',
        ink: 'border border-ink bg-ink text-surface shadow-xs hover:bg-ink/90 active:scale-[0.985] active:translate-y-[0.5px] motion-reduce:active:scale-100',
        secondary: 'border border-border-strong bg-surface text-ink shadow-xs hover:bg-surface-hover hover:border-border-strong active:scale-[0.985] active:translate-y-[0.5px] motion-reduce:active:scale-100',
        soft: 'border border-brand-border/75 bg-brand-soft text-brand-ink hover:bg-brand-soft/80 active:scale-[0.985] active:translate-y-[0.5px] motion-reduce:active:scale-100',
        ghost: 'text-ink-secondary hover:bg-surface-hover hover:text-ink active:scale-[0.97] motion-reduce:active:scale-100',
        danger: 'border border-danger-hover/40 bg-danger text-on-danger shadow-xs hover:bg-danger-hover active:scale-[0.985] active:translate-y-[0.5px] motion-reduce:active:scale-100',
        dangerOutline: 'border border-danger-border bg-danger-soft text-danger-ink hover:bg-danger/15 active:scale-[0.985] active:translate-y-[0.5px] motion-reduce:active:scale-100',
      },
      size: {
        xs: 'h-7 px-2.5 text-xs rounded-md', sm: 'h-8 px-3 text-xs', md: 'h-9 px-3.5 text-sm',
        lg: 'h-10 px-4 text-sm', icon: 'hit-target h-8 w-8 p-0', iconSm: 'hit-target h-7 w-7 p-0 rounded-md',
      },
    },
    defaultVariants: { variant: 'secondary', size: 'md' },
  },
);

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement>, VariantProps<typeof buttonVariants> {
  asChild?: boolean; loading?: boolean;
}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  { className, variant, size, asChild = false, loading = false, disabled, children, type = 'button', ...props },
  ref,
) {
  if (asChild) {
    return <Slot ref={ref} className={cn(buttonVariants({ variant, size }), className)} {...props}>{children}</Slot>;
  }
  const isIconOnly = size === 'icon' || size === 'iconSm';
  return (
    <button ref={ref} type={type} disabled={disabled || loading} aria-busy={loading || undefined} className={cn(buttonVariants({ variant, size }), className)} {...props}>
      {loading && <Loader2 className="h-3.5 w-3.5 animate-spin shrink-0" aria-hidden />}
      {!(loading && isIconOnly) && children}
    </button>
  );
});

export interface IconButtonProps extends Omit<ButtonProps, 'size' | 'aria-label'> {
  label: string;
  size?: 'iconSm' | 'icon';
}

export const IconButton = forwardRef<HTMLButtonElement, IconButtonProps>(function IconButton(
  { label, title, variant = 'ghost', size = 'iconSm', ...props },
  ref,
) {
  return <Button ref={ref} variant={variant} size={size} title={title ?? label} aria-label={label} {...props} />;
});
