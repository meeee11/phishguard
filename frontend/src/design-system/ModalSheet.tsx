import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import * as DialogPrimitive from '@radix-ui/react-dialog';
import { Maximize2, Minimize2, X } from 'lucide-react';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { Button } from './Button';
import { useConfirm } from './ConfirmContext';

export const ModalClose = DialogPrimitive.Close;

interface BaseDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: ReactNode;
  description?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  expandable?: boolean;
  /** Restore focus to the control that opened a dialog without an inline trigger. */
  restoreFocus?: boolean;
  dirty?: boolean;
}

export interface ModalProps extends BaseDialogProps {
  size?: 'sm' | 'md' | 'lg' | 'xl' | '2xl';
  defaultExpanded?: boolean;
  dismissible?: boolean;
}

export interface SheetProps extends BaseDialogProps {
  width?: 'md' | 'lg' | 'xl' | 'full';
}

const MODAL_WIDTH: Record<NonNullable<ModalProps['size']>, string> = {
  sm: 'max-w-md', md: 'max-w-lg', lg: 'max-w-2xl', xl: 'max-w-4xl', '2xl': 'max-w-6xl',
};
const SHEET_WIDTH: Record<NonNullable<SheetProps['width']>, string> = {
  md: 'max-w-md', lg: 'max-w-xl', xl: 'max-w-2xl', full: 'max-w-[min(96vw,1440px)]',
};
const EDITABLE_FOCUS_SELECTOR =
  'input:not([type="hidden"]):not([disabled]):not([readonly]), textarea:not([disabled]):not([readonly]), select:not([disabled])';

function focusDialogInitialTarget(contentEl: HTMLElement | null, bodyEl: HTMLElement | null, event: Event) {
  const target =
    contentEl?.querySelector<HTMLElement>('[data-autofocus="true"]:not([disabled])') ??
    bodyEl?.querySelector<HTMLElement>(EDITABLE_FOCUS_SELECTOR);
  if (target) { event.preventDefault(); target.focus(); }
}

function DialogShell({
  open, onOpenChange, title, description, children, footer, expandable = false,
  defaultExpanded = false, restoreFocus = true, dismissible = true, dirty = false,
  overlayClassName, contentClassName,
}: BaseDialogProps & {
  defaultExpanded?: boolean; dismissible?: boolean; overlayClassName: string;
  contentClassName: (expanded: boolean) => string;
}) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const [expanded, setExpanded] = useState(defaultExpanded);
  const opener = useRef<HTMLElement | null>(null);
  const contentRef = useRef<HTMLDivElement | null>(null);
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const confirmingRef = useRef(false);

  const handleOpenAutoFocus = useCallback((e: Event) => {
    if (restoreFocus && document.activeElement instanceof HTMLElement && !contentRef.current?.contains(document.activeElement)) {
      opener.current = document.activeElement;
    }
    focusDialogInitialTarget(contentRef.current, bodyRef.current, e);
  }, [restoreFocus]);

  useEffect(() => { if (!open) setExpanded(defaultExpanded); }, [open, defaultExpanded]);

  useEffect(() => {
    if (!open || !dirty) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => { e.preventDefault(); e.returnValue = ''; };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [open, dirty]);

  const handleOpenChange = (next: boolean) => {
    if (!next) {
      if (!dismissible) return;
      if (dirty) {
        if (confirmingRef.current) return;
        confirmingRef.current = true;
        void confirm({
          title: t('common.unsavedCloseTitle'), description: t('common.unsavedCloseDesc'),
          confirmLabel: t('common.discardChanges'), cancelLabel: t('common.keepEditing'), danger: true,
        }).then(ok => {
          confirmingRef.current = false;
          if (ok) { setExpanded(defaultExpanded); onOpenChange(false); }
        }).catch(() => { confirmingRef.current = false; });
        return;
      }
      setExpanded(defaultExpanded);
    }
    onOpenChange(next);
  };

  const handleOutsideInteract = (e: Event) => {
    if (!dismissible) { e.preventDefault(); return; }
    if (e.target instanceof Element && e.target.closest('[data-sonner-toaster]')) {
      e.preventDefault();
    }
  };
  const preventEscape = dismissible ? undefined : (e: Event) => e.preventDefault();
  const toggleLabel = expanded ? t('common.exitFullscreen') : t('common.expandFullscreen');

  return (
    <DialogPrimitive.Root open={open} onOpenChange={handleOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className={overlayClassName} />
        <DialogPrimitive.Content
          ref={contentRef} data-expanded={expanded ? 'true' : undefined}
          onOpenAutoFocus={handleOpenAutoFocus}
          onCloseAutoFocus={e => {
            if (restoreFocus && opener.current?.isConnected && opener.current !== document.body) {
              e.preventDefault();
              opener.current.focus({ preventScroll: true });
            }
            opener.current = null;
          }}
          onPointerDownOutside={handleOutsideInteract} onInteractOutside={handleOutsideInteract} onEscapeKeyDown={preventEscape}
          className={contentClassName(expanded)}
        >
          <div className="flex shrink-0 items-start justify-between gap-2 border-b border-border px-4 py-3 sm:gap-4 sm:px-5 sm:py-4">
            <div className="-my-1 max-h-[22dvh] min-w-0 flex-1 overflow-y-auto overscroll-contain py-1 [overflow-wrap:anywhere]">
              <DialogPrimitive.Title className="text-base font-semibold tracking-[-0.01em] text-ink">{title}</DialogPrimitive.Title>
              {description && <DialogPrimitive.Description className="mt-1 text-xs leading-relaxed text-ink-secondary">{description}</DialogPrimitive.Description>}
            </div>
            <div className="flex shrink-0 items-center gap-1">
              {expandable && (
                <Button variant="ghost" size="iconSm" onClick={() => setExpanded(p => !p)} title={toggleLabel} aria-label={toggleLabel}>
                  {expanded ? <Minimize2 className="h-3.5 w-3.5" /> : <Maximize2 className="h-3.5 w-3.5" />}
                </Button>
              )}
              {dismissible && (
                <DialogPrimitive.Close asChild>
                  <Button variant="ghost" size="iconSm" title={t('common.close')} aria-label={t('common.close')}><X className="h-4 w-4" /></Button>
                </DialogPrimitive.Close>
              )}
            </div>
          </div>
          <div ref={bodyRef} className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-3 sm:px-5 sm:py-4">{children}</div>
          {footer && (
            <div className="flex max-h-[30dvh] shrink-0 flex-wrap items-center justify-end gap-2 overflow-y-auto overscroll-contain border-t border-border bg-surface-muted/40 px-4 py-3 sm:px-5">{footer}</div>
          )}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}

export function Modal({ size = 'md', ...props }: ModalProps) {
  return (
    <DialogShell
      {...props}
      overlayClassName="animate-fade-in fixed inset-0 z-50 bg-[var(--overlay)] backdrop-blur-[2px]"
      contentClassName={expanded => cn(
        'group/modal animate-pop-in fixed top-1/2 left-1/2 z-50 flex -translate-x-1/2 -translate-y-1/2 flex-col overflow-hidden rounded-xl border border-border-strong bg-surface shadow-dialog transition-[width,height,max-width,max-height] duration-150',
        'w-[calc(100vw-1rem)] sm:w-[calc(100vw-2rem)]',
        expanded ? 'h-[94dvh] max-h-[94dvh] max-w-none' : cn('max-h-[88dvh]', MODAL_WIDTH[size]),
      )}
    />
  );
}

export function Sheet({ width = 'lg', ...props }: SheetProps) {
  return (
    <DialogShell
      {...props}
      overlayClassName="animate-fade-in fixed inset-0 z-50 bg-[var(--overlay)] backdrop-blur-[1px]"
      contentClassName={expanded => cn(
        'group/sheet animate-sheet-right fixed inset-y-0 right-0 z-50 flex w-full flex-col border-l border-border-strong bg-surface shadow-dialog transition-[max-width] duration-200',
        SHEET_WIDTH[expanded ? 'full' : width],
      )}
    />
  );
}

export interface ModalFooterProps {
  onCancel?: () => void;
  cancelLabel?: string;
  onConfirm?: () => void;
  confirmLabel?: string;
  confirmVariant?: 'primary' | 'danger';
  confirmDisabled?: boolean;
  confirmLoading?: boolean;
  confirmIcon?: ReactNode;
  closeOnly?: boolean;
  left?: ReactNode;
}

export function ModalFooter({
  onCancel, cancelLabel, onConfirm, confirmLabel, confirmVariant = 'primary',
  confirmDisabled, confirmLoading, confirmIcon, closeOnly, left,
}: ModalFooterProps) {
  const { t } = useT();
  if (closeOnly) {
    const btn = <Button variant="primary" size="sm" onClick={onCancel}>{cancelLabel ?? t('common.close')}</Button>;
    return onCancel ? btn : <ModalClose asChild>{btn}</ModalClose>;
  }
  const cancelText = cancelLabel ?? t('common.cancel');
  const cancelBtn = onCancel
    ? <Button variant="secondary" size="sm" onClick={onCancel}>{cancelText}</Button>
    : <ModalClose asChild><Button variant="secondary" size="sm">{cancelText}</Button></ModalClose>;
  const right = (
    <>
      {cancelBtn}
      {onConfirm && (
        <Button variant={confirmVariant} size="sm" disabled={confirmDisabled} loading={confirmLoading} onClick={onConfirm}>
          {confirmIcon}{confirmLabel ?? t('common.confirm')}
        </Button>
      )}
    </>
  );
  return left ? <div className="flex w-full items-center justify-between gap-2">{left}<div className="flex items-center gap-2">{right}</div></div> : right;
}
