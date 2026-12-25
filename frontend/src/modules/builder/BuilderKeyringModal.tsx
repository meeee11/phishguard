import { useState } from 'react';
import { KeyRound, RefreshCw, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, CopyButton, Modal, useConfirm,
} from '@/design-system';
import {
  deleteKeyringKey, rotateKeyring, type KeyringResponse,
} from '@/api/builder';
import { useT } from '@/i18n';

interface BuilderKeyringModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  keyring?: KeyringResponse;
  onChanged: () => void;
}

export function BuilderKeyringModal({
  open, onOpenChange, keyring, onChanged,
}: BuilderKeyringModalProps) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const [busy, setBusy] = useState('');
  const [error, setError] = useState('');

  const handleRotate = async () => {
    const ok = await confirm({
      title: t('builder.v4.keyringRotate'),
      description: t('builder.v4.keyringRotateConfirm'),
      confirmLabel: t('builder.v4.keyringRotate'),
    });
    if (!ok) return;
    setBusy('rotate');
    setError('');
    try {
      const res = await rotateKeyring();
      toast.success(t('builder.v4.keyringRotated', { id: res.active_key_id.slice(0, 12) }));
      onChanged();
    } catch (e) {
      setError(e instanceof Error ? e.message : t('builder.opFailed'));
    } finally {
      setBusy('');
    }
  };

  const handleDelete = async (keyID: string) => {
    const ok = await confirm({
      title: t('common.delete'),
      description: t('builder.v4.keyringDeleteConfirm', { id: keyID }),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`del:${keyID}`);
    setError('');
    try {
      await deleteKeyringKey(keyID);
      toast.success(t('builder.v4.keyringDeleted'));
      onChanged();
    } catch (e) {
      setError(e instanceof Error ? e.message : t('builder.opFailed'));
    } finally {
      setBusy('');
    }
  };

  const keys = keyring?.keys ?? [];

  return (
    <Modal
      open={open}
      onOpenChange={next => {
        if (!next) setError('');
        onOpenChange(next);
      }}
      size="lg"
      title={t('builder.v4.keyringTitle')}
      description={t('builder.v4.keyringDesc')}
      footer={(
        <div className="flex w-full items-center justify-between gap-2">
          <Button size="sm" variant="primary" loading={busy === 'rotate'} onClick={() => void handleRotate()}>
            <RefreshCw className="h-3.5 w-3.5" />
            {t('builder.v4.keyringRotate')}
          </Button>
          <Button size="sm" variant="secondary" onClick={() => onOpenChange(false)}>
            {t('common.close')}
          </Button>
        </div>
      )}
    >
      <div className="space-y-3">
        {error && <Alert tone="danger" title={error} />}
        <div className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-surface">
          {keys.map(k => (
            <div key={k.key_id} className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs">
              <div className="flex min-w-0 items-center gap-2">
                <KeyRound className="h-3.5 w-3.5 shrink-0 text-brand" aria-hidden />
                <code className="truncate font-mono text-ink">{k.key_id}</code>
                <CopyButton text={k.key_id} className="h-5 w-5 shrink-0" />
                <Badge size="sm" tone={k.active ? 'success' : 'neutral'} dot>
                  {k.active ? t('builder.v4.keyringActive') : t('builder.v4.keyringStandby')}
                </Badge>
              </div>
              {!k.active && (
                <Button
                  size="xs"
                  variant="dangerOutline"
                  loading={busy === `del:${k.key_id}`}
                  onClick={() => void handleDelete(k.key_id)}
                >
                  <Trash2 className="h-3 w-3" />
                  {t('common.delete')}
                </Button>
              )}
            </div>
          ))}
        </div>
      </div>
    </Modal>
  );
}
