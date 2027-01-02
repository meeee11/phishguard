import { useEffect, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { History, RotateCcw } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, EmptyState, Sheet,
} from '@/design-system';
import {
  diffRevisions, getRevision, listRevisions, restoreRevision,
  type BuildRecipe, type ProfileRecord, type ResourceKind,
} from '@/api/builder';
import { getErrorMessage } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import { useT } from '@/i18n';
import { formatDateTime } from '@/lib/format';
import { prettyJson } from './builderShared';

interface RevisionDrawerProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  kind: ResourceKind;
  resourceId: string;
  resourceName: string;
  onRestored?: (restored: ProfileRecord | BuildRecipe) => void;
}

export function RevisionDrawer({ open, onOpenChange, kind, resourceId, resourceName, onRestored }: RevisionDrawerProps) {
  const { t } = useT();
  const [fromRev, setFromRev] = useState<number | null>(null);
  const [toRev, setToRev] = useState<number | null>(null);
  const [viewRev, setViewRev] = useState<number | null>(null);
  const [restoring, setRestoring] = useState<number | null>(null);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    setFromRev(null);
    setToRev(null);
    setViewRev(null);
    setError('');
  }, [open, kind, resourceId]);

  const revisionsQuery = useQuery({
    queryKey: queryKeys.builder.revisions(kind, resourceId),
    queryFn: () => listRevisions(kind, resourceId, 1, 100),
    enabled: open && Boolean(resourceId),
  });
  const revisions = useMemo(() => revisionsQuery.data?.data ?? [], [revisionsQuery.data]);

  useEffect(() => {
    if (!open || revisions.length === 0) return;
    if (toRev === null) setToRev(revisions[0]!.revision);
    if (fromRev === null && revisions.length > 1) setFromRev(revisions[1]!.revision);
  }, [open, revisions, fromRev, toRev]);

  const diffQuery = useQuery({
    queryKey: queryKeys.builder.revisionDiff(kind, resourceId, fromRev, toRev),
    queryFn: () => diffRevisions(kind, resourceId, fromRev!, toRev!),
    enabled: open && fromRev !== null && toRev !== null && fromRev !== toRev,
  });
  const viewQuery = useQuery({
    queryKey: queryKeys.builder.revision(kind, resourceId, viewRev),
    queryFn: () => getRevision(kind, resourceId, viewRev!),
    enabled: open && viewRev !== null,
  });

  const restore = async (rev: number) => {
    setRestoring(rev);
    setError('');
    try {
      const restored = await restoreRevision(kind, resourceId, rev);
      toast.success(t('builder.restored', { rev }));
      void revisionsQuery.refetch();
      onRestored?.(restored);
    } catch (e) {
      setError(getErrorMessage(e, t('common.opFailed')));
    } finally {
      setRestoring(null);
    }
  };

  return (
    <Sheet
      open={open}
      onOpenChange={onOpenChange}
      width="xl"
      title={t('builder.revisionHistoryOf', { name: resourceName || resourceId })}
      description={t('builder.revisionHint')}
    >
      <div className="space-y-4 text-xs">
        {error && <Alert tone="danger" title={error} />}
        {revisions.length === 0 && !revisionsQuery.isLoading ? (
          <EmptyState icon={<History className="h-5 w-5" />} title={t('builder.noRevisions')} />
        ) : (
          <div className="space-y-2">
            {revisions.map(rev => {
              const isFrom = fromRev === rev.revision;
              const isTo = toRev === rev.revision;
              return (
                <div key={rev.revision} className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface-muted/25 px-3 py-2.5">
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5">
                      <Badge size="sm" tone={isTo ? 'brand' : 'neutral'}>r{rev.revision}</Badge>
                      <span className="font-medium text-ink">{rev.name}</span>
                      {rev.note && <span className="text-ink-muted">· {rev.note}</span>}
                    </div>
                    <div className="mt-1 flex flex-wrap items-center gap-2 font-mono text-[10px] text-ink-muted">
                      <span>{rev.content_sha256.slice(0, 16)}…</span>
                      <span>{formatDateTime(rev.created_at)}</span>
                      {rev.created_by && <span>{rev.created_by}</span>}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Button size="xs" variant={isFrom ? 'primary' : 'secondary'} onClick={() => setFromRev(rev.revision)}>
                      {t('builder.diffFrom')}
                    </Button>
                    <Button size="xs" variant={isTo ? 'primary' : 'secondary'} onClick={() => setToRev(rev.revision)}>
                      {t('builder.diffTo')}
                    </Button>
                    <Button size="xs" variant="secondary" onClick={() => setViewRev(rev.revision)}>
                      {t('builder.viewRevision')}
                    </Button>
                    <Button
                      size="xs"
                      variant="dangerOutline"
                      loading={restoring === rev.revision}
                      onClick={() => void restore(rev.revision)}
                    >
                      <RotateCcw className="h-3 w-3" />
                      {t('builder.restore')}
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        )}

        {viewRev !== null && viewQuery.data && (
          <div className="space-y-1.5">
            <div className="flex items-center justify-between">
              <h4 className="font-semibold text-ink">r{viewRev} · {t('builder.viewRevision')}</h4>
              <Button size="xs" variant="ghost" onClick={() => setViewRev(null)}>{t('common.close')}</Button>
            </div>
            <pre className="max-h-72 overflow-auto rounded-lg border border-border bg-surface-muted/40 p-3 font-mono text-[11px] text-ink-secondary">
              {prettyJson(viewQuery.data.config)}
            </pre>
          </div>
        )}

        {fromRev !== null && toRev !== null && fromRev !== toRev && (
          <div className="space-y-1.5">
            <h4 className="font-semibold text-ink">
              r{fromRev} → r{toRev} · {t('builder.changes', { count: (diffQuery.data?.changes ?? []).length })}
            </h4>
            {diffQuery.isLoading && <p className="text-ink-muted">…</p>}
            {diffQuery.data && (diffQuery.data.changes ?? []).length === 0 && (
              <Alert tone="info" title={t('builder.noChanges')} />
            )}
            {diffQuery.data && (diffQuery.data.changes ?? []).length > 0 && (
              <div className="max-h-80 space-y-1.5 overflow-auto rounded-lg border border-border bg-surface-muted/30 p-3 font-mono text-[11px]">
                {(diffQuery.data.changes ?? []).map((c, i) => (
                  <div key={i} className="space-y-0.5 border-b border-border/60 pb-1.5 last:border-0 last:pb-0">
                    <div className="flex items-center gap-1.5">
                      <Badge size="sm" tone={c.op === 'remove' ? 'danger' : c.op === 'add' ? 'success' : 'warning'}>{c.op}</Badge>
                      <span className="break-all text-ink">{c.path || '/'}</span>
                    </div>
                    {c.op !== 'add' && <div className="text-danger-ink">− {JSON.stringify(c.from)}</div>}
                    {c.op !== 'remove' && <div className="text-success-ink">+ {JSON.stringify(c.to)}</div>}
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </Sheet>
  );
}
