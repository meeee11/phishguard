import { useEffect, useState, type FormEvent } from 'react';
import { useMutation } from '@tanstack/react-query';
import { KeyRound } from 'lucide-react';
import { toast } from 'sonner';
import { changePassword } from '@/api/auth';
import { getErrorMessage } from '@/api/client';
import { Alert, Button, Field, Modal, ModalClose, PasswordInput } from '@/design-system';
import { useT } from '@/i18n';
import { useSaveShortcut } from '@/lib/useSaveShortcut';

export function ChangePasswordModal({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useT();
  const [form, setForm] = useState({ cur: '', next: '', confirm: '' });
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) { setForm({ cur: '', next: '', confirm: '' }); setError(null); }
  }, [open]);

  const mutation = useMutation({
    mutationFn: () => changePassword({ current_password: form.cur, new_password: form.next }),
    onSuccess: () => { toast.success(t('auth.passwordChangedToast')); onOpenChange(false); },
    onError: err => setError(getErrorMessage(err, t('common.opFailed'))),
  });

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    setError(null);
    const errMsg = !form.cur || !form.next
      ? t('common.required')
      : form.next.length < 8
        ? t('auth.passwordMinLength')
        : form.next !== form.confirm
          ? t('auth.passwordMismatch')
          : form.next === form.cur
            ? t('auth.passwordSame')
            : null;
    if (errMsg) return setError(errMsg);
    mutation.mutate();
  };

  const fields = [
    { k: 'cur' as const, label: t('auth.currentPassword'), ac: 'current-password', autoFocus: true },
    { k: 'next' as const, label: t('auth.newPassword'), hint: t('auth.passwordHint'), ac: 'new-password' },
    { k: 'confirm' as const, label: t('auth.confirmPassword'), ac: 'new-password' },
  ];

  const isDirty = Boolean(form.cur || form.next || form.confirm);
  const canSubmit = Boolean(form.cur && form.next && form.confirm && !mutation.isPending);
  useSaveShortcut(open && canSubmit, () => submit(), { active: open });

  return (
    <Modal
      open={open}
      dirty={isDirty && !mutation.isPending}
      onOpenChange={onOpenChange}
      title={t('auth.changePasswordTitle')}
      description={t('auth.changePasswordDesc')}
      size="sm"
      footer={
        <>
          <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
          <Button type="submit" form="change-password-form" variant="primary" size="sm" loading={mutation.isPending} disabled={!form.cur || !form.next || !form.confirm}>
            <KeyRound className="h-3.5 w-3.5" />{t('auth.changePasswordSubmit')}
          </Button>
        </>
      }
    >
      <form id="change-password-form" onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        {fields.map(f => (
          <Field key={f.k} label={f.label} hint={f.hint} required>
            <PasswordInput showCapsLockHint autoComplete={f.ac} autoFocus={f.autoFocus} value={form[f.k]} onChange={e => { setForm(prev => ({ ...prev, [f.k]: e.target.value })); if (error) setError(null); }} />
          </Field>
        ))}
      </form>
    </Modal>
  );
}
