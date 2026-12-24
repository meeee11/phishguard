import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Clock, Eye, FileCode2, History } from 'lucide-react';
import {
  Alert, Badge, Button, CopyButton, DataSurface, DataTable, EmptyState,
  Pagination, Segmented, Select, Sheet,
} from '@/design-system';
import { listBuildRecords, type BuildRecipe, type BuildRecord } from '@/api/builder';
import { useT } from '@/i18n';
import { formatDateTime } from '@/lib/format';
import { parseJsonOrRaw, prettyJson } from './builderShared';

interface BuilderHistoryTabProps {
  recipes: BuildRecipe[];
}

export function BuilderHistoryTab({ recipes }: BuilderHistoryTabProps) {
  const { t } = useT();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [recipeId, setRecipeId] = useState('');
  const [result, setResult] = useState('');
  const [buildKind, setBuildKind] = useState('');
  const [selected, setSelected] = useState<BuildRecord | null>(null);

  const buildsQuery = useQuery({
    queryKey: ['builder', 'builds', page, pageSize, recipeId, result, buildKind],
    queryFn: () => listBuildRecords(page, pageSize, recipeId, result, buildKind),
    placeholderData: prev => prev,
  });

  const recipeNameById = useMemo(
    () => new Map(recipes.map(r => [r.id, r.name])),
    [recipes],
  );

  const recipeOptions = useMemo(
    () => [
      { value: '', label: t('builder.history.allRecipes') },
      ...recipes.map(r => ({ value: r.id, label: r.name })),
    ],
    [recipes, t],
  );

  const columns = useMemo<ColumnDef<BuildRecord, unknown>[]>(() => [
    {
      accessorKey: 'artifact_filename',
      header: t('builder.history.colArtifact'),
      cell: ({ row: { original: b } }) => (
        <div className="flex max-w-md min-w-0 items-center gap-2.5">
          <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-border bg-surface-muted text-ink-secondary" aria-hidden>
            <FileCode2 className="h-4 w-4" />
          </span>
          <div className="min-w-0">
            <div className="truncate font-medium text-ink">
              {b.artifact_filename || recipeNameById.get(b.recipe_id) || b.build_kind}
            </div>
            <div className="mt-0.5 flex items-center gap-1.5 font-mono text-[11px] text-ink-muted">
              {b.payload_id ? (
                <>
                  <span className="truncate">{b.payload_id.slice(0, 16)}…</span>
                  <CopyButton text={b.payload_id} stopPropagation className="h-4 w-4" />
                </>
              ) : (
                <span>{recipeNameById.get(b.recipe_id) || b.recipe_id}</span>
              )}
            </div>
          </div>
        </div>
      ),
    },
    {
      accessorKey: 'build_kind',
      header: t('builder.history.colType'),
      cell: ({ row: { original: b } }) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge size="sm" tone="neutral">{b.build_kind}</Badge>
          {b.arch && <Badge size="sm" tone="info">{b.arch}</Badge>}
        </div>
      ),
    },
    {
      accessorKey: 'duration_ms',
      header: t('builder.history.colDuration'),
      meta: { align: 'right' },
      cell: ({ row: { original: b } }) => (
        <span className="inline-flex items-center gap-1 font-mono text-xs text-ink-secondary tnum">
          <Clock className="h-3 w-3 text-ink-muted" aria-hidden />
          {b.duration_ms} ms
        </span>
      ),
    },
    {
      accessorKey: 'result',
      header: t('builder.history.colResult'),
      cell: ({ row: { original: b } }) => (
        <Badge size="sm" tone={b.result === 'success' ? 'success' : 'danger'} dot>
          {b.result === 'success' ? t('builder.history.success') : t('builder.history.failure')}
        </Badge>
      ),
    },
    {
      accessorKey: 'created_at',
      header: t('builder.history.colTime'),
      cell: ({ row: { original: b } }) => (
        <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">
          {formatDateTime(b.created_at)}
        </span>
      ),
    },
    {
      id: 'actions',
      header: t('common.actions'),
      enableSorting: false,
      cell: ({ row: { original: b } }) => (
        <div className="flex justify-end">
          <Button size="xs" variant="secondary" onClick={() => setSelected(b)}>
            <Eye className="h-3.5 w-3.5" />
            {t('builder.history.inspect')}
          </Button>
        </div>
      ),
    },
  ], [recipeNameById, t]);

  const hasFilter = Boolean(recipeId || result || buildKind);

  return (
    <>
      <DataSurface
        toolbar={(
          <div className="flex w-full flex-wrap items-center gap-2">
            <Select
              size="sm"
              className="w-48"
              ariaLabel={t('builder.history.allRecipes')}
              value={recipeId}
              onValueChange={v => { setRecipeId(v); setPage(1); }}
              options={recipeOptions}
            />
            <Segmented<string>
              size="sm"
              ariaLabel={t('builder.history.allResults')}
              value={result}
              onChange={v => { setResult(v); setPage(1); }}
              options={[
                { value: '', label: t('builder.history.allResults') },
                { value: 'success', label: t('builder.history.success') },
                { value: 'failure', label: t('builder.history.failure') },
              ]}
            />
            <Segmented<string>
              size="sm"
              ariaLabel={t('builder.history.allKinds')}
              value={buildKind}
              onChange={v => { setBuildKind(v); setPage(1); }}
              options={[
                { value: '', label: t('builder.history.allKinds') },
                { value: 'base', label: 'base' },
                { value: 'target', label: 'target' },
                { value: 'full', label: 'full' },
              ]}
            />
            {hasFilter && (
              <Button
                size="xs"
                variant="ghost"
                onClick={() => { setRecipeId(''); setResult(''); setBuildKind(''); setPage(1); }}
              >
                {t('common.resetFilters')}
              </Button>
            )}
          </div>
        )}
        footer={(
          <Pagination
            page={page}
            pageSize={pageSize}
            total={buildsQuery.data?.total ?? 0}
            onPageChange={setPage}
            onPageSizeChange={ps => { setPageSize(ps); setPage(1); }}
          />
        )}
      >
        <DataTable
          data={buildsQuery.data?.data ?? []}
          columns={columns}
          rowKey={b => b.id}
          loading={buildsQuery.isLoading}
          fetching={buildsQuery.isFetching}
          error={buildsQuery.error}
          onRetry={() => void buildsQuery.refetch()}
          onRowClick={setSelected}
          emptyState={(
            <EmptyState
              icon={<History className="h-5 w-5" />}
              title={t('builder.history.empty')}
              action={hasFilter ? (
                <Button size="sm" variant="secondary" onClick={() => { setRecipeId(''); setResult(''); setBuildKind(''); setPage(1); }}>
                  {t('common.resetFilters')}
                </Button>
              ) : undefined}
            />
          )}
        />
      </DataSurface>

      <Sheet
        open={Boolean(selected)}
        onOpenChange={open => { if (!open) setSelected(null); }}
        title={selected ? `${t('builder.history.detailTitle')} · ${selected.artifact_filename || selected.id}` : ''}
        description={selected ? `${selected.build_kind} · ${selected.arch} · ${selected.duration_ms} ms · ${formatDateTime(selected.created_at)}` : undefined}
        width="xl"
      >
        {selected && (
          <div className="space-y-4 text-xs">
            {selected.error_message && <Alert tone="danger" title={selected.error_message} />}

            <dl className="grid gap-3 rounded-xl border border-border bg-surface-muted/30 p-4 sm:grid-cols-2">
              <div className="space-y-1">
                <dt className="text-[11px] font-medium text-ink-muted">{t('builder.build.payloadId')}</dt>
                <dd className="flex items-center gap-1.5 font-mono text-ink">
                  <span className="truncate">{selected.payload_id || '—'}</span>
                  {selected.payload_id && <CopyButton text={selected.payload_id} />}
                </dd>
              </div>
              <div className="space-y-1">
                <dt className="text-[11px] font-medium text-ink-muted">{t('builder.build.kind')}</dt>
                <dd className="flex items-center gap-1.5">
                  <Badge size="sm" tone={selected.result === 'success' ? 'success' : 'danger'} dot>{selected.result}</Badge>
                  <Badge size="sm" tone="neutral">{selected.build_kind}</Badge>
                  <Badge size="sm" tone="info">{selected.arch}</Badge>
                </dd>
              </div>
              <div className="space-y-1 sm:col-span-2">
                <dt className="text-[11px] font-medium text-ink-muted">{t('builder.build.sha256')}</dt>
                <dd className="flex items-center gap-1.5 font-mono text-ink">
                  <span className="break-all">{selected.artifact_sha256 || '—'}</span>
                  {selected.artifact_sha256 && <CopyButton text={selected.artifact_sha256} />}
                </dd>
              </div>
            </dl>

            <div className="space-y-1.5">
              <div className="flex items-center justify-between">
                <h4 className="font-semibold text-ink">{t('builder.build.manifest')}</h4>
                <CopyButton text={prettyJson(parseJsonOrRaw(selected.manifest_json))} />
              </div>
              <pre className="max-h-64 overflow-auto rounded-lg border border-border bg-surface-muted/40 p-3 font-mono text-[11px] text-ink-secondary">
                {prettyJson(parseJsonOrRaw(selected.manifest_json))}
              </pre>
            </div>

            <div className="space-y-1.5">
              <div className="flex items-center justify-between">
                <h4 className="font-semibold text-ink">{t('builder.history.snapshot')}</h4>
                <CopyButton text={prettyJson(parseJsonOrRaw(selected.snapshot_json))} />
              </div>
              <pre className="max-h-72 overflow-auto rounded-lg border border-border bg-surface-muted/40 p-3 font-mono text-[11px] text-ink-secondary">
                {prettyJson(parseJsonOrRaw(selected.snapshot_json))}
              </pre>
            </div>
          </div>
        )}
      </Sheet>
    </>
  );
}
