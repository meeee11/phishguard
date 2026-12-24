import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { FileText, Package, Sparkles, Workflow } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { instantiateDrillKit, listDrillKits, type DrillKit } from '@/api/kits';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Checkbox, EmptyState, Modal, Skeleton } from '@/design-system';
import { useT } from '@/i18n';
import { kitKindLabelKey, kitKindTone } from '@/modules/kits/kitMeta';

export interface EmailBlueprint { id: string; subject: string; htmlBody: string; textBody: string }

export function TemplateBlueprintsModal({
  open, onOpenChange, onApply,
}: { open: boolean; onOpenChange: (open: boolean) => void; onApply: (bp: EmailBlueprint, title: string) => boolean | Promise<boolean> | void }) {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [alsoScenario, setAlsoScenario] = useState(false);

  const kitsQuery = useQuery({
    queryKey: queryKeys.kits.emailPicker(locale),
    queryFn: () => listDrillKits({ has_email: true, locale }),
    enabled: open,
  });
  const instantiateScenarioMutation = useMutation({
    mutationFn: (kit: DrillKit) => instantiateDrillKit(kit.id, { create_email: false, create_scenario: true, locale }),
    onSuccess: () => { toast.success(t('kits.preview.createdSuccess')); void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all }); },
    onError: err => toast.error(getErrorMessage(err, t('common.opFailed'))),
  });

  const items = kitsQuery.data?.items ?? [];
  const handleApply = async (item: DrillKit) => {
    if (!item.email) return;
    const applied = await onApply({ id: item.id, subject: item.email.subject, htmlBody: item.email.html_body, textBody: item.email.text_body }, item.name);
    if (applied === false) return;
    if (alsoScenario && item.has_scenario) instantiateScenarioMutation.mutate(item);
    onOpenChange(false);
  };

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={t('templates.blueprints.title')}
      description={t('kits.picker.emailSubtitle')}
      size="lg"
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <Checkbox checked={alsoScenario} onCheckedChange={setAlsoScenario} label={t('kits.picker.alsoCreateScenario')} />
          <div className="flex items-center gap-2">
            <Button variant="ghost" size="sm" onClick={() => { onOpenChange(false); void navigate('/kits'); }}>
              <Package className="h-3.5 w-3.5" />{t('kits.openHub')}
            </Button>
            <Button variant="secondary" size="sm" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>
          </div>
        </div>
      }
    >
      {kitsQuery.isLoading ? (
        <div className="grid gap-3 sm:grid-cols-2">
          {Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-28 w-full rounded-xl" />)}
        </div>
      ) : kitsQuery.isError ? (
        <Alert
          tone="danger"
          title={t('common.loadFailed')}
          action={<Button size="xs" variant="secondary" onClick={() => void kitsQuery.refetch()}>{t('common.retry')}</Button>}
        >
          {getErrorMessage(kitsQuery.error)}
        </Alert>
      ) : items.length === 0 ? (
        <EmptyState title={t('kits.emptyTitle')} className="py-8" />
      ) : (
        <div className="grid gap-3 sm:grid-cols-2">
          {items.map(item => (
            <div key={item.id} className="flex flex-col justify-between gap-3 rounded-xl border border-border bg-surface-muted/30 p-4">
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center justify-between gap-1.5">
                  <div className="flex min-w-0 items-center gap-2">
                    <FileText className="h-4 w-4 shrink-0 text-brand" />
                    <span className="truncate text-sm font-semibold text-ink">{item.name}</span>
                  </div>
                  <div className="flex items-center gap-1">
                    <Badge size="sm" tone={kitKindTone(item.kind)}>{t(kitKindLabelKey(item.kind))}</Badge>
                    <Badge size="sm" tone={item.source === 'builtin' ? 'neutral' : 'success'}>
                      {item.source === 'builtin' ? t('kits.source.builtin') : t('kits.source.custom')}
                    </Badge>
                  </div>
                </div>
                <p className="line-clamp-2 font-mono text-[11px] text-ink-muted">{item.email?.subject}</p>
                {item.has_scenario && (
                  <div className="inline-flex items-center gap-1 text-[11px] text-ink-secondary">
                    <Workflow className="h-3 w-3 text-warning" />
                    <span>{t('kits.card.hasScenario', { count: item.page_count })}</span>
                  </div>
                )}
              </div>
              <Button size="xs" variant="secondary" onClick={() => void handleApply(item)}>
                <Sparkles className="h-3 w-3" />{t('kits.picker.applyToEditor')}
              </Button>
            </div>
          ))}
        </div>
      )}
    </Modal>
  );
}
