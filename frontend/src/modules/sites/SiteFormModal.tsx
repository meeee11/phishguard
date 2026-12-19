import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Cloud, KeyRound, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { SITE_SCHEMES, SITE_SERVING_MODES, type SiteConfig, type SiteIngressConfig, type SiteService } from '@/api/generated';
import { checkPortAvailable, createSite, listNetworkInterfaces, updateSite } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Combobox, Field, Input, Modal, ModalClose, Segmented, Switch } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { toastErr, useScenarioOptions } from './siteShared';
import { ProtocolSegmented, SecretTokenInput } from './siteUi';

type SiteTunnelFormMode = 'direct' | 'quick_tunnel' | 'named_tunnel';

function initialForm(site: SiteService | null): {
  name: string; servingMode: 'port' | 'domain'; scheme: 'http' | 'https'; bindAddr: string; portInput: string;
  hostnamesText: string; publicUrl: string; scenarioId: string; tunnelMode: SiteTunnelFormMode;
  tunnelProtocol: 'http2' | 'quic'; tunnelAutoStart: boolean; tunnelSyncPublicUrl: boolean; cfTunnelToken: string; clearTunnelToken: boolean;
} {
  const ing = site?.config?.ingress;
  const tm = ing?.tunnel_mode;
  return {
    name: site?.name ?? '',
    servingMode: site?.serving_mode === 'domain' ? 'domain' : 'port',
    scheme: site?.scheme === 'https' ? 'https' : 'http',
    bindAddr: site?.bind_addr || '0.0.0.0',
    portInput: String(site?.port || 8088),
    hostnamesText: (site?.hostnames ?? []).join(', '),
    publicUrl: site?.public_url ?? '',
    scenarioId: site?.scenario_id ?? '',
    tunnelMode: tm === 'quick_tunnel' || tm === 'named_tunnel' ? tm : 'direct',
    tunnelProtocol: ing?.tunnel_protocol === 'quic' ? 'quic' : 'http2',
    tunnelAutoStart: Boolean(ing?.tunnel_auto_start),
    tunnelSyncPublicUrl: Boolean(ing?.tunnel_sync_public_url),
    cfTunnelToken: '',
    clearTunnelToken: false,
  };
}

export function SiteFormModal({ open, onOpenChange, editing }: { open: boolean; onOpenChange: (open: boolean) => void; editing: SiteService | null }) {
  const { t } = useT();
  const qc = useQueryClient();
  const fieldErrs = useFieldErrors<'name' | 'bind_addr' | 'port' | 'hostnames' | 'public_url' | 'cf_tunnel_token'>();

  const [form, setForm] = useState(() => initialForm(editing));
  const [portCheckMsg, setPortCheckMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [showTunnelToken, setShowTunnelToken] = useState(false);
  const hydratedKeyRef = useRef<string | null>(null);

  const patch = (p: Partial<typeof form>) => setForm(prev => ({ ...prev, ...p }));
  const parsedPort = Number.parseInt(form.portInput, 10);
  const port = Number.isInteger(parsedPort) ? parsedPort : 0;

  useEffect(() => {
    if (!open) { hydratedKeyRef.current = null; return; }
    const nextKey = editing?.id ?? '__new__';
    if (hydratedKeyRef.current === nextKey) return;
    hydratedKeyRef.current = nextKey;
    setForm(initialForm(editing));
    setPortCheckMsg(null);
    setShowTunnelToken(false);
    fieldErrs.clearAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editing?.id]);

  const handleTunnelModeChange = (next: SiteTunnelFormMode) => {
    setForm(prev => ({
      ...prev,
      tunnelMode: next,
      tunnelAutoStart: prev.tunnelMode === 'direct' && next !== 'direct' ? true : next === 'direct' ? false : prev.tunnelAutoStart,
      tunnelSyncPublicUrl: prev.tunnelMode === 'direct' && next === 'quick_tunnel' ? true : next !== 'quick_tunnel' ? false : prev.tunnelSyncPublicUrl,
    }));
    fieldErrs.clearField('cf_tunnel_token');
  };

  const scenarioOptions = useScenarioOptions(open, true);
  const netIfacesQuery = useQuery({ queryKey: queryKeys.networkInterfaces, queryFn: listNetworkInterfaces, enabled: open });

  const saveMutation = useMutation({
    mutationFn: () => {
      const hostnames = form.hostnamesText.split(/[\n,;]+/).map(s => s.trim()).filter(Boolean);
      const prevIngress = editing?.config?.ingress;
      const nextIngress: SiteIngressConfig = {
        ...(prevIngress ?? {}),
        tunnel_mode: form.tunnelMode === 'direct' ? (prevIngress?.tunnel_mode === 'reverse_proxy' ? 'reverse_proxy' : 'direct') : form.tunnelMode,
        tunnel_protocol: form.tunnelMode === 'direct' ? undefined : form.tunnelProtocol,
        tunnel_auto_start: form.tunnelMode === 'direct' ? false : form.tunnelAutoStart,
        tunnel_sync_public_url: form.tunnelMode === 'quick_tunnel' ? form.tunnelSyncPublicUrl : false,
      };
      const config: SiteConfig = { ...(editing?.config ?? {}), ingress: nextIngress };
      const trimmedToken = form.cfTunnelToken.trim();
      const basePayload = {
        name: form.name.trim(), bind_addr: form.bindAddr.trim() || '0.0.0.0', port: Number(port) || 8080,
        serving_mode: form.servingMode, scheme: form.scheme, hostnames, public_url: form.publicUrl.trim(), scenario_id: form.scenarioId, config,
      };
      return editing
        ? updateSite(editing.id, { ...basePayload, ...(form.clearTunnelToken ? { clear_cf_tunnel_token: true } : trimmedToken ? { cf_tunnel_token: trimmedToken } : {}) })
        : createSite({ ...basePayload, track_behaviors: '', ...(form.tunnelMode === 'named_tunnel' && trimmedToken ? { cf_tunnel_token: trimmedToken } : {}) });
    },
    onSuccess: () => {
      fieldErrs.clearAll();
      toast.success(t('common.saved'));
      onOpenChange(false);
      void qc.invalidateQueries({ queryKey: queryKeys.sites.all });
      if (editing?.id) void qc.invalidateQueries({ queryKey: queryKeys.sites.tunnel(editing.id) });
    },
    onError: err => { fieldErrs.setFromError(err); toastErr(err); },
  });

  const checkPortMutation = useMutation({
    mutationFn: () => checkPortAvailable(form.bindAddr.trim() || '0.0.0.0', Number(port)),
    onSuccess: res => setPortCheckMsg({ ok: res.available, text: res.message || t(res.available ? 'sites.portAvailable' : 'sites.portInUse') }),
    onError: err => setPortCheckMsg({ ok: false, text: getErrorMessage(err) }),
  });

  const editingInitialSig = useMemo(() => (editing ? JSON.stringify(initialForm(editing)) : ''), [editing]);
  const isDirty = useMemo(() => (editing
    ? JSON.stringify({ ...form, portInput: String(port), cfTunnelToken: form.cfTunnelToken.trim() }) !== editingInitialSig
    : Boolean(form.name.trim() || form.hostnamesText.trim() || form.publicUrl.trim() || form.scenarioId || form.tunnelMode !== 'direct' || form.cfTunnelToken.trim())), [editing, form, port, editingInitialSig]);
  const canSave = Boolean(form.name.trim()) && (form.servingMode !== 'port' || (port >= 1 && port <= 65535));
  const saveActionRef = useRef({ canRun: false, mutate: saveMutation.mutate });
  useEffect(() => {
    saveActionRef.current = { canRun: Boolean(canSave && !saveMutation.isPending), mutate: saveMutation.mutate };
  });

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (saveActionRef.current.canRun) saveActionRef.current.mutate();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open]);

  const hasSavedToken = Boolean(editing?.has_cf_tunnel_token);
  const ifaceIps = useMemo(() => Array.from(new Set(['0.0.0.0', ...(netIfacesQuery.data ?? []).flatMap(ni => ni.ips ?? [])])).slice(0, 7), [netIfacesQuery.data]);

  return (
    <Modal
      open={open} dirty={isDirty && !saveMutation.isPending} onOpenChange={onOpenChange}
      title={t(editing ? 'sites.modal.editTitle' : 'sites.modal.createTitle')} size="lg"
      footer={
        <>
          {isDirty && <Badge size="sm" tone="warning" className="mr-auto">{t('common.unsavedChanges')}</Badge>}
          <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
          <Button variant="primary" size="sm" disabled={!canSave} loading={saveMutation.isPending} onClick={() => saveMutation.mutate()}>
            {t('common.save')}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {editing?.status === 'running' && <Alert tone="warning" title={t('sites.modal.runningEditWarnTitle')}>{t('sites.modal.runningEditWarnDesc')}</Alert>}

        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('sites.col.name')} required error={fieldErrs.errors.name}>
            <Input value={form.name} hasError={Boolean(fieldErrs.errors.name)} onChange={e => { patch({ name: e.target.value }); fieldErrs.clearField('name'); }} placeholder={t('sites.modal.namePlaceholder')} />
          </Field>
          <Field label={t('sites.modal.bindScenario')}>
            <Combobox value={form.scenarioId} onValueChange={scenarioId => patch({ scenarioId })} allowEmpty emptyLabel={t('sites.modal.noScenario')} searchPlaceholder={t('sites.modal.searchScenario')} options={scenarioOptions} />
          </Field>
        </div>

        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('sites.modal.servingMode')}>
            <Segmented<string> value={form.servingMode} onChange={v => patch({ servingMode: v === 'domain' ? 'domain' : 'port' })} className="h-9 w-full [&>button]:flex-1 [&>button]:justify-center" options={SITE_SERVING_MODES.map(m => ({ value: m, label: t(m === 'port' ? 'sites.modal.servingPort' : 'sites.modal.servingDomain') }))} />
          </Field>
          <Field label={t('sites.modal.scheme')}>
            <Segmented<string> value={form.scheme} onChange={v => patch({ scheme: v === 'https' ? 'https' : 'http' })} className="h-9 w-full [&>button]:flex-1 [&>button]:justify-center" options={SITE_SCHEMES.map(sc => ({ value: sc, label: sc.toUpperCase() }))} />
          </Field>
        </div>

        {form.servingMode === 'port' ? (
          <div className="space-y-2">
            {form.scheme === 'https' && <Alert tone="info">{t('sites.modal.portHttpsHint')}</Alert>}
            <div className="grid items-start gap-3 sm:grid-cols-12">
              <Field label={t('sites.modal.bindAddr')} className="sm:col-span-5" error={fieldErrs.errors.bind_addr}>
                <Input value={form.bindAddr} hasError={Boolean(fieldErrs.errors.bind_addr)} onChange={e => { patch({ bindAddr: e.target.value }); fieldErrs.clearField('bind_addr'); }} placeholder="0.0.0.0" className="font-mono" />
              </Field>
              <Field label={t('sites.modal.port')} className="sm:col-span-4" error={fieldErrs.errors.port}>
                <Input type="text" inputMode="numeric" value={form.portInput} hasError={Boolean(fieldErrs.errors.port)} onChange={e => { patch({ portInput: e.target.value.replace(/\D/g, '').slice(0, 5) }); fieldErrs.clearField('port'); }} placeholder="8088" className="font-mono" />
              </Field>
              <div className="sm:col-span-3 sm:mt-[22px]">
                <Button size="md" variant="secondary" className="w-full" loading={checkPortMutation.isPending} onClick={() => checkPortMutation.mutate()}>{t('sites.modal.checkPort')}</Button>
              </div>
            </div>
            {portCheckMsg && <div className={portCheckMsg.ok ? 'text-xs text-success-ink' : 'text-xs text-danger-ink'}>{portCheckMsg.text}</div>}
            {(netIfacesQuery.data ?? []).length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
                <span>{t('sites.modal.quickIface')}</span>
                {ifaceIps.map(ip => (
                  <button key={ip} type="button" aria-pressed={form.bindAddr.trim() === ip} onClick={() => patch({ bindAddr: ip })} className={cn('rounded border px-1.5 py-0.5 font-mono transition-colors', form.bindAddr.trim() === ip ? 'border-brand-border bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-secondary hover:border-border-strong hover:bg-surface-hover hover:text-ink')}>
                    {ip}
                  </button>
                ))}
              </div>
            )}
          </div>
        ) : (
          <Field label={t('sites.modal.hostnames')} required error={fieldErrs.errors.hostnames}>
            <Input value={form.hostnamesText} hasError={Boolean(fieldErrs.errors.hostnames)} onChange={e => { patch({ hostnamesText: e.target.value }); fieldErrs.clearField('hostnames'); }} placeholder="portal.example.com, login.example.com" className="font-mono" />
          </Field>
        )}

        <Field label={t('sites.modal.publicUrl')} hint={t('sites.modal.publicUrlHint')} error={fieldErrs.errors.public_url}>
          <Input value={form.publicUrl} hasError={Boolean(fieldErrs.errors.public_url)} onChange={e => { patch({ publicUrl: e.target.value }); fieldErrs.clearField('public_url'); }} placeholder="https://portal.example.com" className="font-mono" />
        </Field>

        <div className="space-y-3 rounded-lg border border-border bg-surface-muted/35 p-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-xs font-semibold text-ink"><Cloud className="h-3.5 w-3.5 text-brand" aria-hidden /><span>{t('sites.modal.tunnelSectionTitle')}</span></div>
            {hasSavedToken && !form.clearTunnelToken && <Badge size="sm" tone="success"><KeyRound className="h-3 w-3" />{t('sites.tunnel.tokenSavedBadge')}</Badge>}
          </div>

          <Segmented<SiteTunnelFormMode>
            size="sm" value={form.tunnelMode} onChange={handleTunnelModeChange} className="w-full [&>button]:flex-1 [&>button]:justify-center"
            options={[
              { value: 'direct', label: t('sites.modal.tunnelModeDirect') },
              { value: 'quick_tunnel', label: t('sites.modal.tunnelModeQuick') },
              { value: 'named_tunnel', label: t('sites.modal.tunnelModeNamed') },
            ]}
          />

          {form.tunnelMode !== 'direct' && (
            <div className="space-y-3 border-t border-border/70 pt-3">
              <p className="text-xs leading-relaxed text-ink-secondary">{t(form.tunnelMode === 'quick_tunnel' ? 'sites.modal.tunnelQuickDesc' : 'sites.modal.tunnelNamedDesc')}</p>
              {form.tunnelMode === 'named_tunnel' && (
                <Field label={t('sites.modal.tunnelTokenLabel')} hint={t(form.clearTunnelToken ? 'sites.modal.tunnelTokenWillClear' : 'sites.modal.tunnelTokenHint')} error={fieldErrs.errors.cf_tunnel_token}>
                  <SecretTokenInput
                    value={form.cfTunnelToken} disabled={form.clearTunnelToken} hasError={Boolean(fieldErrs.errors.cf_tunnel_token)}
                    placeholder={t(hasSavedToken ? 'sites.modal.tunnelTokenPlaceholderKeep' : 'sites.tunnel.tokenPlaceholder')}
                    show={showTunnelToken} onToggleShow={() => setShowTunnelToken(p => !p)}
                    onChange={cfTunnelToken => { patch({ cfTunnelToken }); fieldErrs.clearField('cf_tunnel_token'); }}
                    extra={hasSavedToken && (
                      <Button type="button" size="xs" variant={form.clearTunnelToken ? 'secondary' : 'dangerOutline'} onClick={() => patch({ clearTunnelToken: !form.clearTunnelToken, cfTunnelToken: '' })}>
                        <Trash2 className="h-3 w-3" />{t(form.clearTunnelToken ? 'sites.modal.tunnelClearTokenUndo' : 'sites.modal.tunnelClearToken')}
                      </Button>
                    )}
                  />
                </Field>
              )}
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-medium text-ink">{t('sites.modal.tunnelProtocol')}</span>
                <ProtocolSegmented value={form.tunnelProtocol} onChange={tunnelProtocol => patch({ tunnelProtocol })} />
              </div>
              <div className="space-y-2">
                <Switch checked={form.tunnelAutoStart} onCheckedChange={tunnelAutoStart => patch({ tunnelAutoStart })} label={t('sites.modal.tunnelAutoStart')} className="text-xs text-ink-secondary" />
                {form.tunnelMode === 'quick_tunnel' && (
                  <Switch checked={form.tunnelSyncPublicUrl} onCheckedChange={tunnelSyncPublicUrl => patch({ tunnelSyncPublicUrl })} label={t('sites.modal.tunnelSyncPublicUrl')} className="text-xs text-ink-secondary" />
                )}
              </div>
            </div>
          )}
        </div>
      </div>
    </Modal>
  );
}
