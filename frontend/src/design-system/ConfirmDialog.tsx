import { useT } from '@/i18n';
import { Button } from './Button';
import type { ConfirmOptions } from './ConfirmContext';
import { Modal } from './ModalSheet';

export function ConfirmDialog({ options, onSettle }: { options: ConfirmOptions; onSettle: (result: boolean) => void }) {
  const { t } = useT();
  return (
    <Modal
      open onOpenChange={open => { if (!open) onSettle(false); }} title={options.title} size="sm"
      footer={
        <>
          <Button variant="secondary" size="sm" data-autofocus={options.danger ? 'true' : undefined} onClick={() => onSettle(false)}>
            {options.cancelLabel ?? t('common.cancel')}
          </Button>
          <Button variant={options.danger ? 'danger' : 'primary'} size="sm" data-autofocus={!options.danger ? 'true' : undefined} onClick={() => onSettle(true)}>
            {options.confirmLabel ?? t('common.confirm')}
          </Button>
        </>
      }
    >
      {options.description && <div className="text-sm leading-relaxed text-ink-secondary">{options.description}</div>}
    </Modal>
  );
}
