import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import {
  getConnectivityPolicySettings, getTrustedProxies, getVhostPorts,
  updateConnectivityPolicySettings, updateTrustedProxies, updateVhostPorts,
} from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Field, LoadErrorAlert, QueryBoundary, Skeleton, Switch, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { splitTokenList } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { useUnsavedTabGuard } from '@/lib/useUnsavedChangesGuard';
import { GeoipCard } from './GeoipCard';
import { useSavedFeedback, useSyncedDraft } from './settingsHooks';
import { SaveActions, SettingsCard, SettingsChangeBar, TextField } from './settingsUi';

interface VhostDraft { http: string; tls: string; }
const toProxySpec = (d: { spec?: string }) => d.spec ?? '';
const trimSig = (s: string) => s.trim();
const toVhostDraft = (d: { http_port?: number; tls_port?: number }): VhostDraft => ({ http: String(d.http_port || 80), tls: String(d.tls_port || 443) });
const vhostSig = (d: VhostDraft) => `${Number.parseInt(d.http, 10) || 0}:${Number.parseInt(d.tls, 10) || 0}`;
const countProxyEntries = (spec: string) => splitTokenList(spec, /[\n,;]+/).length;

export function NetworkGeoipSection() {
  const { t } = useT();
  const qc = useQueryClient();
  const connSaved = useSavedFeedback();
  const vhostSaved = useSavedFeedback();
  const proxySaved = useSavedFeedback();

  const proxyQuery = useQuery({ queryKey: queryKeys.settings.trustedProxies, queryFn: getTrustedProxies });
  const vhostQuery = useQuery({ queryKey: queryKeys.settings.vhostPorts, queryFn: getVhostPorts });
  const connectivityQuery = useQuery({ queryKey: queryKeys.settings.connectivityPolicy, queryFn: getConnectivityPolicySettings });

  const proxy = useSyncedDraft(proxyQuery.data, toProxySpec, trimSig);
  const vhost = useSyncedDraft(vhostQuery.data, toVhostDraft, vhostSig);
  const proxyErrs = useFieldErrors<'spec'>();
  const vhostErrs = useFieldErrors<'http_port' | 'tls_port'>();

  const proxiesSpec = proxy.draft ?? '';
  const httpPortInput = vhost.draft?.http ?? '80';
  const tlsPortInput = vhost.draft?.tls ?? '443';
  const httpPort = Number.parseInt(httpPortInput, 10) || 0;
  const tlsPort = Number.parseInt(tlsPortInput, 10) || 0;
  const portsValid = httpPort >= 1 && httpPort <= 65535 && tlsPort >= 1 && tlsPort <= 65535;
  const sameVhostPort = portsValid && httpPort === tlsPort;
  const canSaveVhost = Boolean(vhost.dirty && !vhostQuery.isLoading && !vhostQuery.isError && portsValid && !sameVhostPort);
  const canSaveProxy = Boolean(proxy.dirty && !proxyQuery.isLoading && !proxyQuery.isError);

  const [geoipDirty, setGeoipDirty] = useState(false);

  useUnsavedTabGuard(proxy.dirty || vhost.dirty || geoipDirty);

  const saveProxyMutation = useAppMutation({
    mutationFn: () => updateTrustedProxies(proxiesSpec.trim()),
    invalidate: [queryKeys.settings.trustedProxies], fieldErrors: proxyErrs,
    successToast: t('settings.sec.proxySavedToast'),
    onSuccess: () => { proxy.syncFrom({ spec: proxiesSpec.trim() }); proxySaved.markSaved(); },
  });

  const saveVhostMutation = useAppMutation({
    mutationFn: () => updateVhostPorts({ http_port: httpPort, tls_port: tlsPort }),
    invalidate: [queryKeys.settings.vhostPorts], fieldErrors: vhostErrs,
    successToast: t('settings.network.vhostSavedToast'),
    onSuccess: saved => { vhost.syncFrom(saved); vhostSaved.markSaved(); },
  });

  useSaveShortcut(
    (canSaveVhost && !saveVhostMutation.isPending) || (canSaveProxy && !saveProxyMutation.isPending),
    () => {
      if (canSaveVhost && !saveVhostMutation.isPending) saveVhostMutation.mutate();
      if (canSaveProxy && !saveProxyMutation.isPending) saveProxyMutation.mutate();
    },
    { ignoreInDialog: true },
  );

  const connectivityMutation = useAppMutation<
    { allow_private_targets: boolean }, boolean, { previous: { allow_private_targets: boolean } | undefined }
  >({
    mutationFn: allow => updateConnectivityPolicySettings(allow),
    onMutate: async allow => {
      await qc.cancelQueries({ queryKey: queryKeys.settings.connectivityPolicy });
      const previous = qc.getQueryData<{ allow_private_targets: boolean }>(queryKeys.settings.connectivityPolicy);
      qc.setQueryData(queryKeys.settings.connectivityPolicy, { allow_private_targets: allow });
      return { previous };
    },
    onSuccess: data => { qc.setQueryData(queryKeys.settings.connectivityPolicy, data); connSaved.markSaved(); },
    onError: (_err, _allow, ctx) => { if (ctx?.previous !== undefined) qc.setQueryData(queryKeys.settings.connectivityPolicy, ctx.previous); },
    successToast: t('settings.network.connectivitySavedToast'),
  });

  const vhostChanges = useMemo(() => {
    if (!vhost.draft || !vhost.savedDraft || !vhost.dirty) return [];
    const list: string[] = [];
    if (vhost.draft.http !== vhost.savedDraft.http) list.push(`${t('settings.network.vhostHttpPort')}: ${vhost.savedDraft.http} → ${vhost.draft.http || '—'}`);
    if (vhost.draft.tls !== vhost.savedDraft.tls) list.push(`${t('settings.network.vhostTlsPort')}: ${vhost.savedDraft.tls} → ${vhost.draft.tls || '—'}`);
    return list;
  }, [vhost.draft, vhost.savedDraft, vhost.dirty, t]);

  const proxyChanges = useMemo(() => {
    if (!proxy.dirty || proxy.savedDraft === null) return [];
    const prevCnt = countProxyEntries(proxy.savedDraft);
    const curCnt = countProxyEntries(proxiesSpec);
    const fmt = (n: number) => (n === 0 ? t('settings.ux.proxyEmpty') : t('settings.ux.proxySummary', { count: n }));
    return [`${t('settings.sec.proxyLabel')}: ${fmt(prevCnt)} → ${fmt(curCnt)}`];
  }, [proxy.dirty, proxy.savedDraft, proxiesSpec, t]);

  const allowPrivateConnectivity = connectivityQuery.data?.allow_private_targets ?? true;
  const setVhostPreset = (http: string, tls: string) => { vhost.setDraft({ http, tls }); vhostErrs.clearAll(); };

  return (
    <div className="space-y-6">
      <GeoipCard onDirtyChange={setGeoipDirty} />

      <SettingsCard
        title={t('settings.network.connectivityTitle')}
        description={t('settings.network.connectivityDesc')}
        instant
        saving={connectivityMutation.isPending}
        savedAt={connSaved.savedAt}
        justSaved={connSaved.justSaved}
        badges={!connectivityQuery.isLoading && !connectivityQuery.isError ? (
          <Badge size="sm" tone={allowPrivateConnectivity ? 'success' : 'warning'}>
            {allowPrivateConnectivity ? t('settings.network.connectivityEnabledBadge') : t('settings.network.connectivityDisabledBadge')}
          </Badge>
        ) : undefined}
        actions={
          <Switch
            checked={allowPrivateConnectivity}
            onCheckedChange={checked => connectivityMutation.mutate(checked)}
            disabled={connectivityQuery.isLoading || connectivityQuery.isError || connectivityMutation.isPending}
            label={t('settings.network.connectivitySwitch')}
          />
        }
        contentClassName="pt-0"
      >
        {connectivityQuery.isError ? <LoadErrorAlert error={connectivityQuery.error} onRetry={() => void connectivityQuery.refetch()} /> : undefined}
      </SettingsCard>

      <div className="grid items-start gap-6 xl:grid-cols-2">
        <SettingsCard
          title={t('settings.network.vhostTitle')}
          description={t('settings.network.vhostDesc')}
          dirty={vhost.dirty}
          saving={saveVhostMutation.isPending}
          savedAt={vhostSaved.savedAt}
          justSaved={vhostSaved.justSaved}
          actions={
            <SaveActions
              dirty={vhost.dirty} onDiscard={() => { vhost.reset(); vhostErrs.clearAll(); toast.info(t('settings.ux.discardDone')); }}
              onSave={() => saveVhostMutation.mutate()} saveLabel={t('settings.sec.saveConfig')}
              disabled={!canSaveVhost}
              loading={saveVhostMutation.isPending}
            />
          }
          contentClassName="space-y-3"
        >
          <QueryBoundary inline isLoading={vhostQuery.isLoading} isError={vhostQuery.isError} error={vhostQuery.error} onRetry={() => void vhostQuery.refetch()} loadingFallback={<Skeleton className="h-16 w-full rounded-lg" />}>
            <SettingsChangeBar dirty={vhost.dirty} changes={vhostChanges} hasError={!portsValid || sameVhostPort} />
            <div className="grid max-w-lg gap-3 sm:grid-cols-2">
              <TextField
                label={t('settings.network.vhostHttpPort')} error={vhostErrs.errors.http_port}
                type="text" inputMode="numeric" value={httpPortInput} hasError={Boolean(vhostErrs.errors.http_port) || sameVhostPort}
                onChange={v => { vhost.setDraft({ http: v.replace(/\D/g, '').slice(0, 5), tls: tlsPortInput }); vhostErrs.clearField('http_port'); }}
                placeholder="80" className="font-mono"
              />
              <TextField
                label={t('settings.network.vhostTlsPort')} error={vhostErrs.errors.tls_port}
                type="text" inputMode="numeric" value={tlsPortInput} hasError={Boolean(vhostErrs.errors.tls_port) || sameVhostPort}
                onChange={v => { vhost.setDraft({ http: httpPortInput, tls: v.replace(/\D/g, '').slice(0, 5) }); vhostErrs.clearField('tls_port'); }}
                placeholder="443" className="font-mono"
              />
            </div>
            {sameVhostPort && <Alert tone="danger">{t('settings.network.vhostSamePortErr')}</Alert>}
            <div className="flex flex-wrap items-center gap-1.5">
              <Button size="xs" variant="secondary" onClick={() => setVhostPreset('80', '443')}>{t('settings.network.vhostPresetStandard')}</Button>
              <Button size="xs" variant="secondary" onClick={() => setVhostPreset('8080', '8443')}>{t('settings.network.vhostPresetProxy')}</Button>
            </div>
          </QueryBoundary>
        </SettingsCard>

        <SettingsCard
          title={t('settings.sec.proxyTitle')}
          description={t('settings.sec.proxyDesc')}
          dirty={proxy.dirty}
          saving={saveProxyMutation.isPending}
          savedAt={proxySaved.savedAt}
          justSaved={proxySaved.justSaved}
          actions={
            <SaveActions
              dirty={proxy.dirty} onDiscard={() => { proxy.reset(); proxyErrs.clearAll(); toast.info(t('settings.ux.discardDone')); }}
              onSave={() => saveProxyMutation.mutate()} saveLabel={t('settings.sec.saveConfig')}
              disabled={!canSaveProxy} loading={saveProxyMutation.isPending}
            />
          }
          contentClassName="space-y-3"
        >
          <QueryBoundary inline isLoading={proxyQuery.isLoading} isError={proxyQuery.isError} error={proxyQuery.error} onRetry={() => void proxyQuery.refetch()} loadingFallback={<Skeleton className="h-20 w-full rounded-lg" />}>
            <SettingsChangeBar dirty={proxy.dirty} changes={proxyChanges} />
            <Field label={t('settings.sec.proxyLabel')} error={proxyErrs.errors.spec}>
              <Textarea
                rows={3} value={proxiesSpec} hasError={Boolean(proxyErrs.errors.spec)}
                onChange={e => { proxy.setDraft(e.target.value); proxyErrs.clearField('spec'); }}
                placeholder="127.0.0.1, 10.0.0.0/8, 172.16.0.0/12" className="font-mono text-xs"
              />
            </Field>
          </QueryBoundary>
        </SettingsCard>
      </div>
    </div>
  );
}
