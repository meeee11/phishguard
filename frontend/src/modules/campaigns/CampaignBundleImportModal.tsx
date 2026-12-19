import { useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import {
  ArrowRight, CheckCircle2, FileUp, Globe, Mail, Package, Paperclip, ShieldCheck, Workflow,
} from 'lucide-react';
import { toast } from 'sonner';
import { importCampaignBundle } from '@/api/campaigns';
import { getErrorMessage } from '@/api/client';
import type { CampaignBundleImportResult } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Field, Input, Modal, Switch } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatBytes } from '@/lib/format';

export function CampaignBundleImportModal({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const fileInputRef = useRef<HTMLInputElement>(null);

  const [file, setFile] = useState<File | null>(null);
  const [dragOver, setDragOver] = useState(false);
  const [namePrefix, setNamePrefix] = useState('');
  const [createCampaign, setCreateCampaign] = useState(true);
  const [result, setResult] = useState<CampaignBundleImportResult | null>(null);

  const reset = () => {
    setFile(null);
    setDragOver(false);
    setNamePrefix('');
    setCreateCampaign(true);
    setResult(null);
    if (fileInputRef.current) fileInputRef.current.value = '';
  };

  const handleClose = (nextOpen: boolean) => {
    if (!nextOpen) reset();
    onOpenChange(nextOpen);
  };

  const importMutation = useMutation({
    mutationFn: () => {
      if (!file) throw new Error(t('campaign.bundle.selectFileFirst'));
      return importCampaignBundle(file, { namePrefix, createCampaign });
    },
    onSuccess: imported => {
      setResult(imported);
      toast.success(t('campaign.bundle.importedToast'));
      void qc.invalidateQueries({ queryKey: queryKeys.campaigns.all });
      void qc.invalidateQueries({ queryKey: queryKeys.dashboard.all });
      void qc.invalidateQueries({ queryKey: queryKeys.templates.all });
      void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all });
      void qc.invalidateQueries({ queryKey: queryKeys.sites.all });
      void qc.invalidateQueries({ queryKey: queryKeys.attachments.all });
    },
    onError: err => {
      toast.error(getErrorMessage(err, t('campaign.bundle.importFailed')));
    },
  });

  const acceptFile = (candidate: File | null | undefined) => {
    if (!candidate) return;
    setFile(candidate);
    setResult(null);
  };

  return (
    <Modal
      open={open}
      onOpenChange={handleClose}
      title={t('campaign.bundle.importTitle')}
      description={t('campaign.bundle.importDesc')}
      size="lg"
      footer={
        result ? (
          <div className="flex w-full items-center justify-between gap-2">
            <Button variant="secondary" size="sm" onClick={reset}>
              {t('campaign.bundle.importAnother')}
            </Button>
            <div className="flex items-center gap-2">
              <Button variant="secondary" size="sm" onClick={() => handleClose(false)}>
                {t('common.close')}
              </Button>
              {result.created_campaign && (
                <Button
                  variant="primary"
                  size="sm"
                  onClick={() => {
                    const targetId = result.created_campaign!.id;
                    handleClose(false);
                    void navigate(`/campaigns/${targetId}`);
                  }}
                >
                  {t('campaign.bundle.openDraftCampaign')}<ArrowRight className="h-3.5 w-3.5" />
                </Button>
              )}
            </div>
          </div>
        ) : (
          <div className="flex w-full items-center justify-end gap-2">
            <Button variant="secondary" size="sm" onClick={() => handleClose(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              variant="primary"
              size="sm"
              disabled={!file}
              loading={importMutation.isPending}
              onClick={() => importMutation.mutate()}
            >
              <Package className="h-3.5 w-3.5" />{t('campaign.bundle.importSubmit')}
            </Button>
          </div>
        )
      }
    >
      {result ? (
        <div className="space-y-4">
          <Alert tone="success" title={t('campaign.bundle.importSuccessTitle', { name: result.bundle_name })}>
            {t('campaign.bundle.importSuccessNote')}
          </Alert>

          <div className="grid gap-2.5 sm:grid-cols-2">
            {result.created_campaign && (
              <button
                type="button"
                onClick={() => { handleClose(false); void navigate(`/campaigns/${result.created_campaign!.id}`); }}
                className="flex items-center justify-between gap-2 rounded-lg border border-brand-border/70 bg-brand-soft/30 px-3.5 py-2.5 text-left transition-colors hover:bg-brand-soft/50"
              >
                <div className="min-w-0">
                  <div className="text-[11px] font-medium text-brand-ink">{t('campaign.bundle.createdCampaign')}</div>
                  <div className="mt-0.5 truncate text-xs font-semibold text-ink">{result.created_campaign.name}</div>
                </div>
                <ArrowRight className="h-3.5 w-3.5 shrink-0 text-brand-ink" />
              </button>
            )}
            {result.created_template && (
              <button
                type="button"
                onClick={() => { handleClose(false); void navigate('/templates'); }}
                className="flex items-center justify-between gap-2 rounded-lg border border-border bg-surface px-3.5 py-2.5 text-left transition-colors hover:border-brand-border hover:bg-surface-hover"
              >
                <div className="min-w-0">
                  <div className="flex items-center gap-1 text-[11px] text-ink-muted"><Mail className="h-3 w-3" />{t('campaign.wizard.emailTemplate')}</div>
                  <div className="mt-0.5 truncate text-xs font-semibold text-ink">{result.created_template.name}</div>
                </div>
                <ArrowRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" />
              </button>
            )}
            {result.created_scenario && (
              <button
                type="button"
                onClick={() => { handleClose(false); void navigate(`/scenarios/${result.created_scenario!.id}`); }}
                className="flex items-center justify-between gap-2 rounded-lg border border-border bg-surface px-3.5 py-2.5 text-left transition-colors hover:border-brand-border hover:bg-surface-hover"
              >
                <div className="min-w-0">
                  <div className="flex items-center gap-1.5 text-[11px] text-ink-muted">
                    <Workflow className="h-3 w-3" />
                    <span>{t('campaign.topology.nodeScenario')}</span>
                    {result.scenario_published && <Badge size="sm" tone="success">{t('campaign.bundle.publishedBadge')}</Badge>}
                  </div>
                  <div className="mt-0.5 truncate text-xs font-semibold text-ink">{result.created_scenario.name}</div>
                </div>
                <ArrowRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" />
              </button>
            )}
            {result.created_site && (
              <button
                type="button"
                onClick={() => { handleClose(false); void navigate(`/sites/${result.created_site!.id}`); }}
                className="flex items-center justify-between gap-2 rounded-lg border border-border bg-surface px-3.5 py-2.5 text-left transition-colors hover:border-brand-border hover:bg-surface-hover"
              >
                <div className="min-w-0">
                  <div className="flex items-center gap-1.5 text-[11px] text-ink-muted">
                    <Globe className="h-3 w-3" />
                    <span>{t('campaign.wizard.landingSite')}</span>
                    <Badge size="sm" tone="neutral">{t('sites.stopped')}</Badge>
                  </div>
                  <div className="mt-0.5 truncate text-xs font-semibold text-ink">{result.created_site.name}</div>
                </div>
                <ArrowRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" />
              </button>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-surface-muted/35 px-3.5 py-2.5 text-xs text-ink-secondary">
            <span className="inline-flex items-center gap-1.5">
              <Paperclip className="h-3.5 w-3.5 text-ink-muted" />
              {t('campaign.bundle.importedAttachmentsCount', { count: result.created_attachments?.length ?? 0 })}
            </span>
            <span>·</span>
            <span className="inline-flex items-center gap-1.5">
              <CheckCircle2 className="h-3.5 w-3.5 text-success" />
              {t('campaign.bundle.importedSiteAssetsCount', { count: result.imported_site_assets })}
            </span>
          </div>

          {result.warnings && result.warnings.length > 0 && (
            <Alert tone="warning" title={t('campaign.bundle.warningsTitle')}>
              <ul className="list-disc pl-4 text-xs">
                {result.warnings.map((w, i) => <li key={i}>{w}</li>)}
              </ul>
            </Alert>
          )}
        </div>
      ) : (
        <div className="space-y-4">
          <div className="flex items-start gap-2.5 rounded-lg border border-success-border/60 bg-success-soft/25 px-3.5 py-2.5 text-xs text-ink-secondary">
            <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-success" aria-hidden />
            <div>{t('campaign.bundle.sanitizedGuarantee')}</div>
          </div>

          <div
            onDragOver={e => { e.preventDefault(); setDragOver(true); }}
            onDragLeave={() => setDragOver(false)}
            onDrop={e => {
              e.preventDefault();
              setDragOver(false);
              acceptFile(e.dataTransfer.files?.[0]);
            }}
            onClick={() => fileInputRef.current?.click()}
            role="button"
            tabIndex={0}
            onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); fileInputRef.current?.click(); } }}
            className={cn(
              'flex cursor-pointer flex-col items-center justify-center gap-2 rounded-xl border-2 border-dashed px-4 py-7 text-center transition-colors',
              dragOver
                ? 'border-brand bg-brand-soft/35'
                : file
                  ? 'border-success-border bg-success-soft/20'
                  : 'border-border-strong/70 bg-surface-muted/30 hover:border-brand/60 hover:bg-surface-hover/50',
            )}
          >
            <input
              ref={fileInputRef}
              type="file"
              accept=".pgbundle,.zip,application/zip,application/octet-stream"
              className="hidden"
              aria-label={t('campaign.bundle.dropzoneTitle')}
              onChange={e => acceptFile(e.target.files?.[0])}
            />
            <FileUp className={cn('h-7 w-7', file ? 'text-success' : 'text-ink-muted')} aria-hidden />
            {file ? (
              <div>
                <div className="text-sm font-semibold text-ink">{file.name}</div>
                <div className="mt-0.5 font-mono text-xs text-ink-muted tnum">{formatBytes(file.size)}</div>
              </div>
            ) : (
              <div>
                <div className="text-sm font-medium text-ink">{t('campaign.bundle.dropzoneTitle')}</div>
                <div className="mt-0.5 text-xs text-ink-muted">{t('campaign.bundle.dropzoneHint')}</div>
              </div>
            )}
          </div>

          <Field
            label={t('campaign.bundle.prefixLabel')}
            hint={t('campaign.bundle.prefixHint')}
          >
            <Input
              value={namePrefix}
              onChange={e => setNamePrefix(e.target.value)}
              placeholder={t('campaign.bundle.prefixPlaceholder')}
              maxLength={64}
            />
          </Field>

          <div className="flex items-center justify-between gap-3 rounded-lg border border-border bg-surface-muted/30 px-3.5 py-2.5">
            <div className="min-w-0">
              <div className="text-xs font-medium text-ink">{t('campaign.bundle.createCampaignLabel')}</div>
              <div className="mt-0.5 text-[11px] text-ink-muted">{t('campaign.bundle.createCampaignHint')}</div>
            </div>
            <Switch checked={createCampaign} onCheckedChange={setCreateCampaign} aria-label={t('campaign.bundle.createCampaignLabel')} />
          </div>
        </div>
      )}
    </Modal>
  );
}
