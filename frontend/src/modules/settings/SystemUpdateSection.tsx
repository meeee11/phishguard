import { useEffect, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle, ArrowRight, ArrowUpCircle, CheckCircle2, CloudDownload, Cpu, Database,
  ExternalLink, KeyRound, PackageCheck, RefreshCw, ShieldCheck, Trash2, Upload,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import {
  applySystemUpdate, checkSystemUpdateOnline, discardSystemUpdateStage, getSystemUpdateStatus,
  saveSystemUpdateConfig, stageSystemUpdatePackage,
  type SystemUpdateApplyResult, type SystemUpdateOnlineCheck, type SystemUpdateStatus,
} from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Checkbox, DisclosurePanel, Field, Input, PasswordInput } from '@/design-system';
import { useT } from '@/i18n';
import { useCopyFeedback } from '@/lib/clipboard';
import { cn } from '@/lib/cn';
import { formatBytes, formatDateTime, safeHttpUrl } from '@/lib/format';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { useUnsavedTabGuard } from '@/lib/useUnsavedChangesGuard';
import { useSavedFeedback } from './settingsHooks';
import { CopyButton, MetricTile, QueryBody, SaveActions, SettingsCard } from './settingsUi';

const RESTART_POLL_INTERVAL_MS = 1500;
const RESTART_TIMEOUT_SEC = 60;

const PACK_GEN_KEY_CMD = 'cd backend && go run ./cmd/packupdate -gen-key -priv-out update-signing.key -pub-out update-signing.pub';
const PACK_BUILD_CMD = '.\\deploy\\scripts\\build.ps1 -TargetOS windows -TargetArch amd64 -UpdatePubKey update-signing.pub -UpdatePrivKey update-signing.key -PackageUpdate';

function disabledReasonKey(reason?: string) {
  switch (reason) {
    case 'container': return 'settings.update.disabled.container' as const;
    case 'env_disabled': return 'settings.update.disabled.env_disabled' as const;
    case 'dir_not_writable': return 'settings.update.disabled.dir_not_writable' as const;
    default: return 'settings.update.disabled.generic' as const;
  }
}

function pubkeySourceKey(src: SystemUpdateStatus['public_key_source']) {
  switch (src) {
    case 'embedded': return 'settings.update.pubkeySource.embedded' as const;
    case 'env': return 'settings.update.pubkeySource.env' as const;
    case 'setting': return 'settings.update.pubkeySource.setting' as const;
    default: return 'settings.update.pubkeySource.none' as const;
  }
}

export function SystemUpdateSection() {
  const { t } = useT();
  const qc = useQueryClient();
  const fileInputRef = useRef<HTMLInputElement>(null);
  const savedBadge = useSavedFeedback();
  const { copiedKey, copy } = useCopyFeedback();

  const statusQuery = useQuery({
    queryKey: queryKeys.settings.update,
    queryFn: getSystemUpdateStatus,
  });

  const status = statusQuery.data;

  const [dragOver, setDragOver] = useState(false);
  const [password, setPassword] = useState('');
  const [configPassword, setConfigPassword] = useState('');
  const [allowDowngrade, setAllowDowngrade] = useState(false);
  const [pubkeyDraft, setPubkeyDraft] = useState<string | null>(null);
  const [manifestUrlDraft, setManifestUrlDraft] = useState<string | null>(null);
  const [onlineResult, setOnlineResult] = useState<SystemUpdateOnlineCheck | null>(null);
  const [restarting, setRestarting] = useState<{
    result: SystemUpdateApplyResult;
    prevStartedAt: string;
    elapsedSec: number;
    state: 'waiting' | 'online' | 'timeout';
  } | null>(null);

  const pubkeyVal = pubkeyDraft ?? (status?.public_key ?? '');
  const manifestUrlVal = manifestUrlDraft ?? (status?.manifest_url ?? '');
  const pubkeyDirty = Boolean(status && status.public_key_editable && pubkeyVal.trim() !== (status.public_key ?? '').trim());
  const configDirty = Boolean(
    status && (
      pubkeyDirty
      || manifestUrlVal.trim() !== (status.manifest_url ?? '').trim()
    ),
  );

  const restartState = restarting?.state;
  const restartPrevStartedAt = restarting?.prevStartedAt ?? '';
  const restartToVersion = restarting?.result.to_version ?? '';

  // Poll backend after apply() returns 202 until the restarted binary comes back online.
  useEffect(() => {
    if (restartState !== 'waiting') return;
    let cancelled = false;
    const startedMs = Date.now();
    const tickTimer = window.setInterval(() => {
      if (cancelled) return;
      const elapsed = Math.floor((Date.now() - startedMs) / 1000);
      if (elapsed >= RESTART_TIMEOUT_SEC) {
        setRestarting(prev => (prev ? { ...prev, elapsedSec: elapsed, state: 'timeout' } : null));
        return;
      }
      setRestarting(prev => (prev ? { ...prev, elapsedSec: elapsed } : null));
    }, 1000);

    const pollTimer = window.setInterval(() => {
      void getSystemUpdateStatus()
        .then(next => {
          if (cancelled) return;
          const restarted = restartPrevStartedAt
            ? next.started_at !== restartPrevStartedAt
            : next.current.version === restartToVersion;
          if (restarted) {
            setRestarting(prev => (prev ? { ...prev, state: 'online' } : null));
          }
        })
        .catch(() => { /* Server is still restarting; keep polling. */ });
    }, RESTART_POLL_INTERVAL_MS);

    return () => {
      cancelled = true;
      window.clearInterval(tickTimer);
      window.clearInterval(pollTimer);
    };
  }, [restartState, restartPrevStartedAt, restartToVersion]);

  // Trigger auto-reload in a dedicated effect once the restarted process is online
  // so the waiting-effect cleanup does not cancel the reload timer.
  useEffect(() => {
    if (restartState !== 'online') return;
    const reloadTimer = window.setTimeout(() => {
      window.location.reload();
    }, 1500);
    return () => window.clearTimeout(reloadTimer);
  }, [restartState]);

  const configMutation = useMutation({
    mutationFn: () => saveSystemUpdateConfig({
      public_key: status?.public_key_editable ? pubkeyVal.trim() : '',
      manifest_url: manifestUrlVal.trim(),
      current_password: pubkeyDirty ? configPassword : undefined,
    }),
    onSuccess: updated => {
      qc.setQueryData(queryKeys.settings.update, updated);
      setPubkeyDraft(null);
      setManifestUrlDraft(null);
      setConfigPassword('');
      savedBadge.markSaved();
      toast.success(t('common.saved'));
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  useUnsavedTabGuard(configDirty && !configMutation.isPending);
  useSaveShortcut(
    Boolean(configDirty && (!pubkeyDirty || configPassword) && !configMutation.isPending),
    () => configMutation.mutate(),
    { ignoreInDialog: true },
  );

  const checkOnlineMutation = useMutation({
    mutationFn: () => checkSystemUpdateOnline(manifestUrlVal.trim()),
    onSuccess: res => {
      setOnlineResult(res);
      toast.success(
        res.update_available
          ? t('settings.update.onlineAvailable', { version: res.latest_version, current: res.current_version })
          : t('settings.update.onlineUpToDate', { version: res.latest_version }),
      );
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const stageMutation = useMutation({
    mutationFn: (file: File) => stageSystemUpdatePackage(file),
    onSuccess: () => {
      setPassword('');
      setAllowDowngrade(false);
      void qc.invalidateQueries({ queryKey: queryKeys.settings.update });
      toast.success(t('settings.update.stagedSuccess'));
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const discardMutation = useMutation({
    mutationFn: discardSystemUpdateStage,
    onSuccess: () => {
      setPassword('');
      setAllowDowngrade(false);
      void qc.invalidateQueries({ queryKey: queryKeys.settings.update });
      toast.success(t('settings.update.discarded'));
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const applyMutation = useMutation({
    mutationFn: () => {
      if (!status?.staged) throw new Error('No staged update');
      return applySystemUpdate({
        stage_id: status.staged.stage_id,
        current_password: password,
        allow_downgrade: allowDowngrade,
      });
    },
    onSuccess: res => {
      setPassword('');
      if (res.restarting) {
        setRestarting({
          result: res,
          prevStartedAt: status?.started_at ?? '',
          elapsedSec: 0,
          state: 'waiting',
        });
      } else {
        void qc.invalidateQueries({ queryKey: queryKeys.settings.update });
        toast.success(t('settings.update.restartedOk', { version: res.to_version }));
      }
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const handleFile = (file: File | undefined | null) => {
    if (!file || stageMutation.isPending) return;
    stageMutation.mutate(file);
  };

  const staged = status?.staged ?? null;
  const needsDowngradeAck = staged !== null && staged.version_relation !== 'upgrade';
  const hasActiveWorkloads = Boolean(
    staged && (
      staged.preflight.running_campaigns > 0
      || staged.preflight.running_sites > 0
      || staged.preflight.running_listeners > 0
    ),
  );
  const canApply = Boolean(
    status?.can_self_update
    && staged
    && password.length > 0
    && (!needsDowngradeAck || allowDowngrade)
    && !applyMutation.isPending
    && !restarting,
  );

  return (
    <div className="space-y-4">
      {restarting && (
        <Alert
          tone={restarting.state === 'online' ? 'success' : restarting.state === 'timeout' ? 'warning' : 'info'}
          title={
            restarting.state === 'online'
              ? t('settings.update.restartedOk', { version: restarting.result.to_version })
              : restarting.state === 'timeout'
                ? t('settings.update.restartTimeout')
                : t('settings.update.restartingTitle')
          }
          action={(
            <Button size="xs" variant="secondary" onClick={() => window.location.reload()}>
              <RefreshCw className="size-3.5" />{t('settings.update.manualReload')}
            </Button>
          )}
        >
          {restarting.state === 'waiting' && (
            restarting.result.backup_file
              ? t('settings.update.restartingDesc', {
                  backup: restarting.result.backup_file,
                  version: restarting.result.to_version,
                  seconds: restarting.elapsedSec,
                })
              : t('settings.update.restartingNoBackup', {
                  version: restarting.result.to_version,
                  seconds: restarting.elapsedSec,
                })
          )}
        </Alert>
      )}

      {/* Card 1: Current build & environment */}
      <SettingsCard
        title={t('settings.update.overviewTitle')}
        description={t('settings.update.overviewDesc')}
        actions={
          <Button
            size="sm"
            variant="secondary"
            loading={statusQuery.isFetching}
            onClick={() => void statusQuery.refetch()}
          >
            <RefreshCw className="size-3.5" />{t('common.refresh')}
          </Button>
        }
      >
        <QueryBody
          isLoading={statusQuery.isLoading}
          isError={statusQuery.isError}
          error={statusQuery.error}
          onRetry={() => void statusQuery.refetch()}
        >
          {status && (
            <div className="space-y-4">
              <div className="grid grid-cols-1 gap-3 @md/page:grid-cols-2 @4xl/page:grid-cols-4">
                <MetricTile
                  label={<span className="inline-flex items-center gap-1.5"><ArrowUpCircle className="size-3.5" aria-hidden />{t('settings.update.currentVersion')}</span>}
                  value={status.current.version}
                  sub={status.current.short_commit ? `commit ${status.current.short_commit}${status.current.dirty ? '-dirty' : ''}` : status.current.go_version}
                />
                <MetricTile
                  label={<span className="inline-flex items-center gap-1.5"><Cpu className="size-3.5" aria-hidden />{t('settings.update.platform')}</span>}
                  value={`${status.current.os}/${status.current.arch}`}
                  sub={status.current.build_time ? formatDateTime(status.current.build_time) : status.current.go_version}
                />
                <MetricTile
                  label={<span className="inline-flex items-center gap-1.5"><PackageCheck className="size-3.5" aria-hidden />{t('settings.update.capability')}</span>}
                  value={t(status.can_self_update ? 'settings.update.capabilityReady' : 'settings.update.capabilityDisabled')}
                  valueClassName={status.can_self_update ? 'text-success-ink' : 'text-warning-ink'}
                  sub={status.executable_path ? status.executable_path.split(/[\\/]/).pop() : undefined}
                />
                <MetricTile
                  label={<span className="inline-flex items-center gap-1.5"><KeyRound className="size-3.5" aria-hidden />{t('settings.update.pubkeyStatus')}</span>}
                  value={t(status.public_key_configured ? 'settings.update.pubkeyConfigured' : 'settings.update.pubkeyMissing')}
                  valueClassName={status.public_key_configured ? 'text-success-ink' : 'text-warning-ink'}
                  sub={
                    status.public_key_fingerprint
                      ? `${t(pubkeySourceKey(status.public_key_source))} · ${status.public_key_fingerprint}`
                      : t(pubkeySourceKey(status.public_key_source))
                  }
                />
              </div>

              {!status.can_self_update && (
                <Alert tone="warning">{t(disabledReasonKey(status.disabled_reason))}</Alert>
              )}
            </div>
          )}
        </QueryBody>
      </SettingsCard>

      {/* Card 2: Offline .pgupdate Upload -> Preflight -> Apply */}
      {status && (
        <SettingsCard
          title={t('settings.update.offlineTitle')}
          description={t('settings.update.offlineDesc')}
          badges={
            staged ? (
              <Badge size="sm" tone={staged.version_relation === 'upgrade' ? 'success' : 'warning'} dot>
                {t(staged.version_relation === 'upgrade' ? 'settings.update.relation.upgrade' : staged.version_relation === 'downgrade' ? 'settings.update.relation.downgrade' : 'settings.update.relation.same')}
              </Badge>
            ) : undefined
          }
        >
          <div className="space-y-4">
            {!status.public_key_configured && (
              <Alert tone="info">{t('settings.update.needPubkeyHint')}</Alert>
            )}

            <input
              ref={fileInputRef}
              type="file"
              accept=".pgupdate,.zip,application/zip"
              className="hidden"
              onChange={e => {
                handleFile(e.target.files?.[0]);
                e.target.value = '';
              }}
            />

            {!staged ? (
              <div
                role="button"
                tabIndex={status.can_self_update && status.public_key_configured ? 0 : -1}
                aria-disabled={!status.can_self_update || !status.public_key_configured || stageMutation.isPending}
                onClick={() => {
                  if (status.can_self_update && status.public_key_configured && !stageMutation.isPending) {
                    fileInputRef.current?.click();
                  }
                }}
                onKeyDown={e => {
                  if (e.target !== e.currentTarget) return;
                  if ((e.key === 'Enter' || e.key === ' ') && status.can_self_update && status.public_key_configured && !stageMutation.isPending) {
                    e.preventDefault();
                    fileInputRef.current?.click();
                  }
                }}
                onDragOver={e => {
                  e.preventDefault();
                  if (status.can_self_update && status.public_key_configured) setDragOver(true);
                }}
                onDragLeave={() => setDragOver(false)}
                onDrop={e => {
                  e.preventDefault();
                  setDragOver(false);
                  if (status.can_self_update && status.public_key_configured) {
                    handleFile(e.dataTransfer.files?.[0]);
                  }
                }}
                className={cn(
                  'flex flex-col items-center justify-center gap-2.5 rounded-xl border border-dashed px-6 py-8 text-center transition-colors',
                  !status.can_self_update || !status.public_key_configured
                    ? 'cursor-not-allowed border-border bg-surface-muted/35 opacity-60'
                    : dragOver
                      ? 'cursor-pointer border-brand bg-brand-soft/45'
                      : 'cursor-pointer border-border-strong bg-surface-muted/20 hover:border-brand/60 hover:bg-surface-muted/40',
                )}
              >
                <div className="flex size-10 items-center justify-center rounded-full bg-brand-soft text-brand-ink">
                  <Upload className="size-5" aria-hidden />
                </div>
                <div className="space-y-1">
                  <p className="text-sm font-medium text-ink">{t('settings.update.dropTitle')}</p>
                  <p className="text-xs text-ink-muted">{t('settings.update.dropHint')}</p>
                </div>
                <Button
                  size="sm"
                  variant="secondary"
                  loading={stageMutation.isPending}
                  disabled={!status.can_self_update || !status.public_key_configured}
                  onClick={e => {
                    e.stopPropagation();
                    fileInputRef.current?.click();
                  }}
                >
                  <Upload className="size-3.5" />
                  {stageMutation.isPending ? t('settings.update.stagingBtn') : t('settings.update.chooseFile')}
                </Button>
              </div>
            ) : (
              <div className="space-y-4 rounded-xl border border-brand-border/70 bg-surface-muted/25 p-4">
                {/* Version transition header */}
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="rounded-md border border-border bg-surface px-2.5 py-1 font-mono text-sm font-semibold text-ink-secondary">
                      {status.current.version}
                    </span>
                    <ArrowRight className="size-4 text-brand-ink" aria-hidden />
                    <span className="rounded-md border border-brand-border bg-brand-soft px-2.5 py-1 font-mono text-sm font-semibold text-brand-ink">
                      {staged.manifest.version}
                    </span>
                    <span className="text-xs text-ink-muted">
                      {staged.filename} · {formatBytes(staged.manifest.binary_size)}
                    </span>
                  </div>
                  <Button
                    size="xs"
                    variant="ghost"
                    loading={discardMutation.isPending}
                    disabled={applyMutation.isPending || Boolean(restarting)}
                    onClick={() => discardMutation.mutate()}
                  >
                    <Trash2 className="size-3.5" />{t('settings.update.discardBtn')}
                  </Button>
                </div>

                {/* 4 cryptographic & probe verification badges */}
                <div className="flex flex-wrap items-center gap-2">
                  <Badge size="sm" tone="success"><ShieldCheck className="size-3" />{t('settings.update.checkSig')}</Badge>
                  <Badge size="sm" tone="success"><CheckCircle2 className="size-3" />{t('settings.update.checkPlatform')} ({staged.manifest.os}/{staged.manifest.arch})</Badge>
                  <Badge size="sm" tone="success"><CheckCircle2 className="size-3" />{t('settings.update.checkSha')}</Badge>
                  <Badge size="sm" tone="success"><CheckCircle2 className="size-3" />{t('settings.update.checkProbe')}</Badge>
                </div>

                <div className="grid gap-1.5 rounded-lg border border-border/80 bg-surface px-3 py-2 font-mono text-[11px] text-ink-secondary">
                  <div className="break-all">SHA-256: {staged.manifest.binary_sha256}</div>
                  {staged.preflight.disk_available_bytes > 0 && (
                    <div className="font-sans text-ink-muted">
                      {t('settings.update.diskAvail', { size: formatBytes(staged.preflight.disk_available_bytes) })}
                    </div>
                  )}
                </div>

                {staged.manifest.notes && (
                  <div className="space-y-1">
                    <div className="text-xs font-medium text-ink-secondary">{t('settings.update.notesLabel')}</div>
                    <pre className="max-h-40 overflow-y-auto rounded-lg border border-border bg-surface p-3 font-sans text-xs leading-relaxed whitespace-pre-wrap text-ink">
                      {staged.manifest.notes}
                    </pre>
                  </div>
                )}

                {hasActiveWorkloads && (
                  <Alert tone="warning">
                    <span className="inline-flex items-center gap-1.5">
                      <AlertTriangle className="size-3.5 shrink-0" aria-hidden />
                      {t('settings.update.activeWorkloadWarn', {
                        campaigns: staged.preflight.running_campaigns,
                        sites: staged.preflight.running_sites,
                        listeners: staged.preflight.running_listeners,
                      })}
                    </span>
                  </Alert>
                )}

                {/* Password verification & confirm */}
                <div className="space-y-3 border-t border-border pt-3">
                  <Field label={t('settings.update.passwordLabel')} required>
                    <PasswordInput
                      showCapsLockHint
                      autoComplete="current-password"
                      value={password}
                      onChange={e => setPassword(e.target.value)}
                      placeholder={t('settings.update.passwordPh')}
                      wrapperClassName="max-w-sm"
                      className="bg-surface"
                    />
                  </Field>

                  {needsDowngradeAck && (
                    <Checkbox
                      checked={allowDowngrade}
                      onCheckedChange={setAllowDowngrade}
                      label={t('settings.update.allowDowngradeLabel')}
                    />
                  )}

                  <div className="flex flex-wrap items-center gap-2">
                    <Button
                      size="sm"
                      variant="primary"
                      disabled={!canApply}
                      loading={applyMutation.isPending}
                      onClick={() => applyMutation.mutate()}
                    >
                      <ArrowUpCircle className="size-3.5" />
                      {applyMutation.isPending ? t('settings.update.applyingBtn') : t('settings.update.applyBtn')}
                    </Button>
                  </div>
                </div>
              </div>
            )}
          </div>
        </SettingsCard>
      )}

      {/* Card 3: Trusted Public Key & Optional Online Manifest Check */}
      {status && (
        <SettingsCard
          title={t('settings.update.configTitle')}
          description={t('settings.update.configDesc')}
          dirty={configDirty}
          saving={configMutation.isPending}
          savedAt={savedBadge.savedAt}
          justSaved={savedBadge.justSaved}
          actions={
            <SaveActions
              dirty={configDirty}
              onDiscard={() => { setPubkeyDraft(null); setManifestUrlDraft(null); setConfigPassword(''); }}
              onSave={() => configMutation.mutate()}
              disabled={!configDirty || (pubkeyDirty && !configPassword) || configMutation.isPending}
              loading={configMutation.isPending}
            />
          }
        >
          <div className="space-y-4">
            <Field
              label={t('settings.update.pubkeyLabel')}
              hint={
                !status.public_key_editable
                  ? t('settings.update.pubkeyLockedHint', { fp: status.public_key_fingerprint ?? '—' })
                  : undefined
              }
            >
              <Input
                value={status.public_key_editable ? pubkeyVal : (status.public_key_fingerprint ? `sha256:${status.public_key_fingerprint} (${t(pubkeySourceKey(status.public_key_source))})` : '')}
                disabled={!status.public_key_editable}
                onChange={e => setPubkeyDraft(e.target.value)}
                placeholder={t('settings.update.pubkeyPh')}
                className="font-mono text-xs"
              />
            </Field>
            {pubkeyDirty && (
              <Field label={t('settings.update.passwordLabel')} required>
                <PasswordInput
                  showCapsLockHint
                  autoComplete="current-password"
                  value={configPassword}
                  onChange={e => setConfigPassword(e.target.value)}
                  placeholder={t('settings.update.passwordPh')}
                  wrapperClassName="max-w-sm"
                  className="text-xs"
                />
              </Field>
            )}

            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-0 flex-1">
                <Field label={t('settings.update.manifestUrlLabel')}>
                  <Input
                    value={manifestUrlVal}
                    onChange={e => setManifestUrlDraft(e.target.value)}
                    placeholder={t('settings.update.manifestUrlPh')}
                    className="font-mono text-xs"
                  />
                </Field>
              </div>
              <Button
                size="sm"
                variant="secondary"
                disabled={!manifestUrlVal.trim() || checkOnlineMutation.isPending}
                loading={checkOnlineMutation.isPending}
                onClick={() => checkOnlineMutation.mutate()}
              >
                <CloudDownload className="size-3.5" />{t('settings.update.checkOnlineBtn')}
              </Button>
            </div>

            {onlineResult && (
              <div className="space-y-2.5 rounded-lg border border-border bg-surface-muted/35 px-3.5 py-2.5 text-xs">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge size="sm" tone={onlineResult.update_available ? 'brand' : 'success'}>
                      {onlineResult.update_available
                        ? t('settings.update.onlineAvailable', { version: onlineResult.latest_version, current: onlineResult.current_version })
                        : t('settings.update.onlineUpToDate', { version: onlineResult.latest_version })}
                    </Badge>
                    <Badge size="sm" tone={onlineResult.signature_valid ? 'success' : 'neutral'}>
                      {t(onlineResult.signature_valid ? 'settings.update.onlineSigVerified' : 'settings.update.onlineSigUnverified')}
                    </Badge>
                    {onlineResult.manifest?.binary_size > 0 && (
                      <span className="font-mono text-[11px] text-ink-muted tnum">
                        {formatBytes(onlineResult.manifest.binary_size)}
                      </span>
                    )}
                  </div>
                  {(() => {
                    const safeDownloadUrl = safeHttpUrl(onlineResult.download_url);
                    return safeDownloadUrl ? (
                      <a
                        href={safeDownloadUrl}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="inline-flex items-center gap-1 font-medium text-brand-ink hover:underline"
                      >
                        {t('settings.update.onlineDownloadLink')}<ExternalLink className="size-3" />
                      </a>
                    ) : null;
                  })()}
                </div>
                {onlineResult.manifest?.notes && (
                  <div className="space-y-1">
                    <div className="text-[11px] font-medium text-ink-secondary">{t('settings.update.notesLabel')}</div>
                    <pre className="max-h-40 overflow-y-auto rounded-md border border-border bg-surface p-2.5 font-sans text-xs leading-relaxed whitespace-pre-wrap text-ink">
                      {onlineResult.manifest.notes}
                    </pre>
                  </div>
                )}
              </div>
            )}

            <DisclosurePanel
              title={t('settings.update.packGuideTitle')}
              summary={t('settings.update.packGuideDesc')}
            >
              <div className="space-y-2.5 text-xs">
                <div className="flex items-center justify-between gap-2 rounded-md border border-border bg-surface px-3 py-2 font-mono text-[11px] text-ink">
                  <code className="min-w-0 flex-1 break-all">{PACK_GEN_KEY_CMD}</code>
                  <CopyButton label={t('common.copy')} copied={copiedKey === 'gen'} onClick={() => { void copy(PACK_GEN_KEY_CMD, t('common.copied'), 'gen'); }} />
                </div>
                <div className="flex items-center justify-between gap-2 rounded-md border border-border bg-surface px-3 py-2 font-mono text-[11px] text-ink">
                  <code className="min-w-0 flex-1 break-all">{PACK_BUILD_CMD}</code>
                  <CopyButton label={t('common.copy')} copied={copiedKey === 'pack'} onClick={() => { void copy(PACK_BUILD_CMD, t('common.copied'), 'pack'); }} />
                </div>
              </div>
            </DisclosurePanel>
          </div>
        </SettingsCard>
      )}

      {/* Card 4: Update History & Automatic Pre-Update Backups */}
      {status && (
        <SettingsCard
          title={t('settings.update.backupsTitle')}
          icon={<Database className="size-4 text-ink-muted" aria-hidden />}
          badges={status.backups.length > 0 ? <Badge size="sm" tone="neutral">{status.backups.length}</Badge> : undefined}
        >
          <div className="space-y-3 text-xs">
            {status.last_update && (
              <div className="rounded-lg border border-success-border/70 bg-success-soft/45 px-3 py-2 text-success-ink">
                {t('settings.update.lastUpdateSummary', {
                  from: status.last_update.from_version,
                  to: status.last_update.to_version,
                  time: formatDateTime(status.last_update.applied_at),
                })}
              </div>
            )}

            {status.backups.length === 0 ? (
              <p className="text-ink-muted">{t('settings.update.backupsEmpty')}</p>
            ) : (
              <div className="divide-y divide-border overflow-hidden rounded-lg border border-border bg-surface">
                {status.backups.map(b => (
                  <div key={b.name} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                    <span className="font-mono text-ink">{b.name}</span>
                    <div className="flex items-center gap-3 font-mono text-[11px] text-ink-muted tnum">
                      <span>{formatBytes(b.size_bytes)}</span>
                      <span>{formatDateTime(b.created_at)}</span>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        </SettingsCard>
      )}
    </div>
  );
}
