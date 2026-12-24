import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Ban, Download, KeyRound, ShieldCheck } from 'lucide-react';
import { toast } from 'sonner';
import {
  Badge, Button, CopyButton, DataSurface, DataTable, EmptyState, Pagination,
  SearchInput, useConfirm,
} from '@/design-system';
import { endpointUrl } from '@/api/client';
import { listIssuedPayloads, type IssuedPayload } from '@/api/builder';
import { revokeBeaconPayload } from '@/api/beacon';
import { useT } from '@/i18n';
import { formatDateTime } from '@/lib/format';
import { useDebouncedValue } from '@/lib/useDebouncedValue';

interface BuilderPayloadsTabProps {
  onError: (msg: string) => void;
}

export function BuilderPayloadsTab({ onError }: BuilderPayloadsTabProps) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [campaignFilter, setCampaignFilter] = useState('');
  const debouncedCampaign = useDebouncedValue(campaignFilter, 250);
  const [revokingId, setRevokingId] = useState('');

  const payloadsQuery = useQuery({
    queryKey: ['builder', 'payloads', page, pageSize, debouncedCampaign],
    queryFn: () => listIssuedPayloads(page, pageSize, debouncedCampaign.trim()),
    placeholderData: prev => prev,
  });

  const handleRevoke = async (p: IssuedPayload) => {
    const ok = await confirm({
      title: t('beacon.revoke.confirmTitle'),
      description: t('beacon.revoke.confirmDesc', { payloadId: p.payload_id }),
      confirmLabel: t('beacon.revoke.confirmBtn'),
      danger: true,
    });
    if (!ok) return;
    setRevokingId(p.payload_id);
    onError('');
    try {
      await revokeBeaconPayload(p.payload_id);
      toast.success(t('beacon.revoke.done'));
      void payloadsQuery.refetch();
    } catch (e) {
      onError(e instanceof Error ? e.message : t('builder.opFailed'));
    } finally {
      setRevokingId('');
    }
  };

  const columns = useMemo<ColumnDef<IssuedPayload, unknown>[]>(() => [
    {
      accessorKey: 'payload_id',
      header: t('builder.payloads.colPayload'),
      cell: ({ row: { original: p } }) => (
        <div className="flex items-center gap-1.5 font-mono text-xs text-ink">
          <span title={p.payload_id}>{p.payload_id.slice(0, 16)}…</span>
          <CopyButton text={p.payload_id} stopPropagation className="h-5 w-5" />
        </div>
      ),
    },
    {
      accessorKey: 'artifact_filename',
      header: t('builder.payloads.colArtifact'),
      cell: ({ row: { original: p } }) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="font-medium text-ink">{p.artifact_filename || '—'}</span>
          {p.output_kind && <Badge size="sm" tone="neutral">{p.output_kind}</Badge>}
        </div>
      ),
    },
    {
      accessorKey: 'target_label',
      header: t('builder.payloads.colTarget'),
      cell: ({ row: { original: p } }) => (
        <span className="text-xs text-ink-secondary">
          {p.target_label || t('builder.payloads.unbound')}
        </span>
      ),
    },
    {
      accessorKey: 'key_id',
      header: t('builder.payloads.colKey'),
      cell: ({ row: { original: p } }) => (
        <span className="inline-flex items-center gap-1 font-mono text-xs text-ink-muted">
          <KeyRound className="h-3 w-3" aria-hidden />
          {p.key_id ? p.key_id.slice(0, 12) : '—'}
        </span>
      ),
    },
    {
      accessorKey: 'status',
      header: t('builder.payloads.colStatus'),
      cell: ({ row: { original: p } }) => (
        <Badge size="sm" tone={p.status === 'active' ? 'success' : 'danger'} dot>
          {p.status}
        </Badge>
      ),
    },
    {
      accessorKey: 'created_at',
      header: t('builder.payloads.colTime'),
      cell: ({ row: { original: p } }) => (
        <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">
          {formatDateTime(p.created_at)}
        </span>
      ),
    },
    {
      id: 'actions',
      header: t('common.actions'),
      enableSorting: false,
      cell: ({ row: { original: p } }) => (
        <div className="flex items-center justify-end gap-1.5">
          {(p.source === 'manual' || !p.source) && (
            <Button size="xs" variant="secondary" asChild>
              <a
                href={endpointUrl('builderPayloadArtifact', { payloadId: p.payload_id })}
                target="_blank"
                rel="noreferrer"
              >
                <Download className="h-3 w-3" />
                {t('builder.payloads.download')}
              </a>
            </Button>
          )}
          {p.status === 'active' && (
            <Button
              size="xs"
              variant="dangerOutline"
              loading={revokingId === p.payload_id}
              onClick={() => void handleRevoke(p)}
            >
              <Ban className="h-3 w-3" />
              {t('builder.payloads.revoke')}
            </Button>
          )}
        </div>
      ),
    },
  // eslint-disable-next-line react-hooks/exhaustive-deps
  ], [revokingId, t]);

  return (
    <DataSurface
      toolbar={(
        <div className="flex flex-wrap items-center gap-2">
          <SearchInput
            className="w-64"
            placeholder={t('builder.payloads.campaignPh')}
            value={campaignFilter}
            onChange={val => { setCampaignFilter(val); setPage(1); }}
          />
          {campaignFilter && (
            <Button size="xs" variant="ghost" onClick={() => { setCampaignFilter(''); setPage(1); }}>
              {t('common.resetFilters')}
            </Button>
          )}
        </div>
      )}
      footer={(
        <Pagination
          page={page}
          pageSize={pageSize}
          total={payloadsQuery.data?.total ?? 0}
          onPageChange={setPage}
          onPageSizeChange={ps => { setPageSize(ps); setPage(1); }}
        />
      )}
    >
      <DataTable
        data={payloadsQuery.data?.data ?? []}
        columns={columns}
        rowKey={p => p.payload_id}
        loading={payloadsQuery.isLoading}
        fetching={payloadsQuery.isFetching}
        error={payloadsQuery.error}
        onRetry={() => void payloadsQuery.refetch()}
        emptyState={(
          <EmptyState
            icon={<ShieldCheck className="h-5 w-5" />}
            title={t('builder.payloads.empty')}
          />
        )}
      />
    </DataSurface>
  );
}
