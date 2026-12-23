import { useCallback, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Shield, Trash2, Upload } from 'lucide-react';
import { toast } from 'sonner';
import type { SiteService } from '@/api/generated';
import { deleteSiteCertificate, getSiteCertificates, uploadSiteCertificate } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, DataSurface, DataTable, EmptyState, Field, IconButton, Input, Modal, ModalClose, Textarea } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { useConfirmDelete } from '@/lib/useConfirmAction';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { toastErr } from './siteShared';

const CERT_SOURCE_KEY: Record<string, TranslationKey> = {
  uploaded: 'sites.detail.certSourceUploaded', 'self-signed': 'sites.detail.certSourceSelfSigned',
  self_signed: 'sites.detail.certSourceSelfSigned', acme: 'sites.detail.certSourceAcme',
};

function PemField({ label, accept, value, error, placeholder, onChange }: {
  label: string; accept: string; value: string; error?: string; placeholder: string; onChange: (v: string) => void;
}) {
  const { t } = useT();
  const fileRef = useRef<HTMLInputElement>(null);
  return (
    <Field label={label} required error={error}>
      <div className="space-y-1.5">
        <input ref={fileRef} type="file" accept={accept} className="hidden" onChange={e => { const f = e.target.files?.[0]; if (f) void f.text().then(onChange).catch(() => toast.error(t('common.loadFailed'))); e.target.value = ''; }} />
        <div className="flex justify-end"><Button size="xs" variant="ghost" onClick={() => fileRef.current?.click()}><Upload className="h-3 w-3" />{t('sites.detail.loadFromFile')}</Button></div>
        <Textarea rows={5} value={value} hasError={Boolean(error)} onChange={e => onChange(e.target.value)} placeholder={placeholder} className="font-mono text-xs" />
      </div>
    </Field>
  );
}

export function SiteTlsTab({ site }: { site: SiteService }) {
  const siteId = site.id;
  const isPortHttps = site.serving_mode === 'port' && site.scheme === 'https';
  const tlsSupported = site.serving_mode === 'domain' || isPortHttps;
  const isRunning = site.status === 'running';
  const { t } = useT();
  const qc = useQueryClient();
  const confirmDelete = useConfirmDelete();
  const certErrs = useFieldErrors<'hostname' | 'certificate' | 'private_key'>();

  const [certModalOpen, setCertModalOpen] = useState(false);
  const [certHostname, setCertHostname] = useState('');
  const [certPem, setCertPem] = useState('');
  const [keyPem, setKeyPem] = useState('');

  const certsQuery = useQuery({ queryKey: queryKeys.sites.certs(siteId), queryFn: () => getSiteCertificates(siteId), enabled: Boolean(siteId) && tlsSupported });
  const resetModal = () => { setCertModalOpen(false); setCertHostname(''); setCertPem(''); setKeyPem(''); certErrs.clearAll(); };

  const uploadCertMutation = useMutation({
    mutationFn: () => uploadSiteCertificate(siteId, { hostname: isPortHttps ? 'port' : certHostname.trim(), certificate: certPem.trim(), private_key: keyPem.trim() }),
    onSuccess: () => { resetModal(); toast.success(t('sites.detail.certUploadedToast')); void qc.invalidateQueries({ queryKey: queryKeys.sites.certs(siteId) }); },
    onError: err => { certErrs.setFromError(err); toastErr(err); },
  });

  const hostLabel = useCallback((h: string) => (h === 'port' && isPortHttps ? t('sites.detail.certPortSlot') : h || t('sites.detail.defaultCert')), [isPortHttps, t]);

  const certColumns = useMemo<ColumnDef<NonNullable<typeof certsQuery.data>[number], unknown>[]>(() => [
    { accessorKey: 'hostname', header: t('sites.detail.col.domain'), cell: ({ row }) => <span className="font-mono text-xs font-medium text-ink">{hostLabel(row.original.hostname)}</span> },
    { accessorKey: 'source', header: t('sites.detail.col.source'), cell: ({ row: { original: c } }) => <Badge size="sm" tone={c.source === 'uploaded' ? 'brand' : 'info'}>{CERT_SOURCE_KEY[c.source] ? t(CERT_SOURCE_KEY[c.source]!) : c.source}</Badge> },
    {
      accessorKey: 'not_after', header: t('sites.detail.col.expires'),
      cell: ({ row: { original: c } }) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="font-mono text-xs text-ink-muted tnum">{c.not_after || '—'}</span>
          {typeof c.days_left === 'number' && <Badge size="sm" tone={c.days_left <= 0 ? 'danger' : c.days_left <= 14 ? 'warning' : 'success'}>{t('sites.detail.daysLeft', { days: c.days_left })}</Badge>}
        </div>
      ),
    },
    {
      id: 'actions', header: t('common.actions'), enableSorting: false,
      cell: ({ row: { original: c } }) => c.source === 'uploaded' ? (
        <div className="flex justify-end">
          <IconButton
            label={t('common.delete')}
            onClick={() => {
              const targetHost = c.hostname || (isPortHttps ? 'port' : '');
              void confirmDelete({ title: t('sites.detail.deleteCertTitle'), description: t('sites.detail.deleteCertConfirm', { host: hostLabel(targetHost) }), invalidate: [queryKeys.sites.certs(siteId)], run: () => deleteSiteCertificate(siteId, targetHost) });
            }}
          >
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </IconButton>
        </div>
      ) : <span className="text-xs text-ink-muted">—</span>,
    },
  ], [t, hostLabel, isPortHttps, confirmDelete, siteId]);

  if (!tlsSupported) return <Alert tone="info" title={t('sites.detail.tlsHttpOnlyTitle')}>{t('sites.detail.tlsHttpOnlyDesc')}</Alert>;

  const effectiveHostname = isPortHttps ? 'port' : certHostname.trim();
  const certDirty = Boolean(certPem.trim() || keyPem.trim() || (!isPortHttps && certHostname.trim() && certHostname.trim() !== ((site.hostnames ?? []).length === 1 ? site.hostnames[0] : '')));

  return (
    <div className="space-y-4">
      {isRunning && <Alert tone="info" title={t('sites.detail.tlsHotReloadBadge')}>{t('sites.detail.tlsHotReloadHint')}</Alert>}
      {isPortHttps && <Alert tone="info">{t('sites.detail.tlsPortModeNote')}</Alert>}

      <DataSurface
        toolbar={
          <>
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-semibold text-ink">{t('sites.detail.tlsTitle')}</span>
              {isRunning && <Badge size="sm" tone="success" dot>{t('sites.detail.tlsHotReloadBadge')}</Badge>}
            </div>
            <Button
              size="sm" variant="soft"
              onClick={() => {
                certErrs.clearAll();
                if (isPortHttps) setCertHostname('port');
                else if (!certHostname && (site.hostnames ?? []).length === 1) setCertHostname(site.hostnames[0] ?? '');
                setCertModalOpen(true);
              }}
            >
              <Shield className="h-3.5 w-3.5" />{t('sites.detail.uploadCert')}
            </Button>
          </>
        }
      >
        <DataTable
          data={certsQuery.data ?? []} rowKey={c => c.hostname || c.source}
          loading={certsQuery.isLoading} fetching={certsQuery.isFetching} error={certsQuery.error} onRetry={() => void certsQuery.refetch()}
          emptyState={<EmptyState icon={<Shield className="h-5 w-5" />} title={t('sites.detail.emptyCerts')} description={t(isPortHttps ? 'sites.detail.tlsPortModeNote' : 'sites.detail.emptyCertsDesc')} className="py-10" />}
          columns={certColumns}
        />
      </DataSurface>

      <Modal
        open={certModalOpen} dirty={certDirty && !uploadCertMutation.isPending} onOpenChange={open => (open ? setCertModalOpen(true) : resetModal())}
        title={t('sites.detail.certModalTitle')} size="lg"
        footer={
          <>
            <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
            <Button variant="primary" size="sm" disabled={!effectiveHostname || !certPem.trim() || !keyPem.trim()} loading={uploadCertMutation.isPending} onClick={() => uploadCertMutation.mutate()}>{t('sites.detail.certApply')}</Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label={t('sites.detail.certHostLabel')} hint={t(isPortHttps ? 'sites.detail.tlsPortModeNote' : 'sites.detail.certHostHint')} error={certErrs.errors.hostname} required>
            <div className="space-y-2">
              <Input value={isPortHttps ? 'port' : certHostname} readOnly={isPortHttps} hasError={Boolean(certErrs.errors.hostname)} onChange={e => { if (!isPortHttps) { setCertHostname(e.target.value); certErrs.clearField('hostname'); } }} placeholder="portal.example.com" className="font-mono" />
              {!isPortHttps && (site.hostnames ?? []).length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
                  <span>{t('sites.detail.certHostSuggestions')}:</span>
                  {site.hostnames.map(host => (
                    <button key={host} type="button" onClick={() => { setCertHostname(host); certErrs.clearField('hostname'); }} className="rounded border border-border px-1.5 py-0.5 font-mono hover:border-brand hover:text-brand-ink">{host}</button>
                  ))}
                </div>
              )}
            </div>
          </Field>
          <PemField label={t('sites.detail.certChainLabel')} accept=".pem,.crt,.cer" value={certPem} error={certErrs.errors.certificate} placeholder="-----BEGIN CERTIFICATE-----" onChange={v => { setCertPem(v); certErrs.clearField('certificate'); }} />
          <PemField label={t('sites.detail.certKeyLabel')} accept=".pem,.key" value={keyPem} error={certErrs.errors.private_key} placeholder="-----BEGIN PRIVATE KEY-----" onChange={v => { setKeyPem(v); certErrs.clearField('private_key'); }} />
        </div>
      </Modal>
    </div>
  );
}
