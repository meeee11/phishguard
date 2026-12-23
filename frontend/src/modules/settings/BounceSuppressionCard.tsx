import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { MailX, Plus, Trash2 } from 'lucide-react';
import { addEmailBounce, listEmailBounces, removeEmailBounce } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, EmptyState, IconButton, Pagination, SearchInput } from '@/design-system';
import { useT } from '@/i18n';
import { formatDateTime } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { QueryBody, SettingsCard, TextField } from './settingsUi';

export function BounceSuppressionCard() {
  const { t } = useT();
  const askConfirm = useConfirmAction();

  const [page, setPage] = useState(1);
  const [search, setSearch] = useState('');
  const debouncedSearch = useDebouncedValue(search, 250);
  const [email, setEmail] = useState('');
  const [reason, setReason] = useState('');

  const bouncesQuery = useQuery({
    queryKey: queryKeys.settings.bounces(page, debouncedSearch),
    queryFn: () => listEmailBounces(page, 10, debouncedSearch),
    placeholderData: prev => prev,
  });

  const addMutation = useAppMutation({
    mutationFn: () => addEmailBounce(email.trim(), reason.trim()),
    invalidate: [queryKeys.settings.bouncesAll],
    successToast: t('common.created'),
    onSuccess: () => { setEmail(''); setReason(''); },
  });

  const removeMutation = useAppMutation({
    mutationFn: (addr: string) => removeEmailBounce(addr),
    invalidate: [queryKeys.settings.bouncesAll],
    successToast: t('common.deleted'),
  });

  const rows = bouncesQuery.data?.data ?? [];
  const total = bouncesQuery.data?.total ?? 0;

  return (
    <SettingsCard
      title={t('settings.sec.bouncesTitle')}
      description={t('settings.sec.bouncesDesc')}
      actions={
        <SearchInput value={search} onChange={v => { setSearch(v); setPage(1); }} placeholder={t('common.searchPlaceholder')} className="w-full sm:w-52" />
      }
      contentClassName="space-y-4"
    >
      <div className="flex flex-wrap items-start gap-2">
        <TextField label={t('settings.sec.bouncesColEmail')} fieldClassName="w-full sm:w-60" type="email" value={email} onChange={setEmail} placeholder={t('settings.sec.bouncesAddPlaceholder')} className="font-mono text-xs" />
        <TextField label={t('settings.sec.bouncesColReason')} fieldClassName="min-w-44 flex-1" value={reason} onChange={setReason} placeholder={t('settings.sec.bouncesReasonPlaceholder')} />
        <Button size="md" variant="secondary" className="sm:mt-[22px]" disabled={!email.trim()} loading={addMutation.isPending} onClick={() => addMutation.mutate()}>
          <Plus className="h-3.5 w-3.5" />{t('settings.sec.bouncesAdd')}
        </Button>
      </div>

      <QueryBody isLoading={bouncesQuery.isLoading} isError={bouncesQuery.isError} error={bouncesQuery.error} onRetry={() => void bouncesQuery.refetch()}>
        {rows.length === 0 ? (
          <EmptyState icon={<MailX className="h-4 w-4" />} title={t('settings.sec.bouncesEmpty')} className="py-6" />
        ) : (
          <>
            <div className="divide-y divide-border rounded-lg border border-border">
              {rows.map(b => (
                <div key={b.email} className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="font-mono font-medium text-ink">{b.email}</span>
                    {b.bounce_count > 1 && <Badge size="sm" tone="danger">×{b.bounce_count}</Badge>}
                    {b.reason && <span className="truncate text-ink-muted" title={b.reason}>{b.reason}</span>}
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    <span className="font-mono text-[11px] text-ink-muted tnum">{formatDateTime(b.last_bounced_at || b.created_at)}</span>
                    <IconButton
                      label={t('common.delete')}
                      onClick={() => askConfirm({ title: t('common.confirmDeleteTitle'), description: t('settings.sec.bouncesRemoveConfirm', { email: b.email }), confirmLabel: t('common.delete'), danger: true }, () => removeMutation.mutate(b.email))}
                    >
                      <Trash2 className="h-3.5 w-3.5 text-danger" />
                    </IconButton>
                  </div>
                </div>
              ))}
            </div>
            {total > 10 && <Pagination page={page} pageSize={10} total={total} onPageChange={setPage} />}
          </>
        )}
      </QueryBody>
    </SettingsCard>
  );
}
