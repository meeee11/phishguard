import { useMemo, useState } from 'react';
import { ArrowUpDown, Cpu, Download, Globe, Layers, ShieldCheck, ShieldOff, Terminal } from 'lucide-react';
import {
  Badge, Button, CopyButton, EmptyState, SearchInput,
} from '@/design-system';
import type { BeaconHost, Observation } from '@/api/beacon';
import { useT } from '@/i18n';
import { formatDateTime, formatDurationSeconds } from '@/lib/format';
import { downloadCsv } from '@/lib/csv';

function parseObsData(raw: string): Record<string, unknown> {
  try {
    const parsed = JSON.parse(raw) as unknown;
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {};
  } catch {
    return {};
  }
}

function asStr(v: unknown): string {
  if (v == null) return '';
  if (typeof v === 'string') return v;
  if (typeof v === 'number' || typeof v === 'boolean') return String(v);
  try { return JSON.stringify(v); } catch { return ''; }
}

interface ProcessRow {
  id: string;
  name: string;
  pid: number;
  exePath: string;
  extra: Array<[string, string]>;
}

const KNOWN_IDENTITY_KEYS = new Set(['hostname', 'username', 'domain', 'arch', 'machine_id_hash', 'is_admin']);
const KNOWN_OS_KEYS = new Set(['os_version', 'os_build', 'uptime_seconds']);
const KNOWN_NETWORK_KEYS = new Set(['mac_addresses', 'internal_ips', 'gateway', 'dns_servers']);
const KNOWN_PROCESS_KEYS = new Set(['name', 'pid', 'exe_path']);

function collectExtraFields(data: Record<string, unknown>, known: ReadonlySet<string>): Array<[string, string]> {
  const out: Array<[string, string]> = [];
  for (const [k, v] of Object.entries(data)) {
    if (known.has(k) || v == null || v === '') continue;
    const text = asStr(v);
    if (text) out.push([k, text]);
  }
  return out;
}

interface HostObservationsPanelProps {
  host: BeaconHost;
  observations: Observation[];
}

export function HostObservationsPanel({ host, observations }: HostObservationsPanelProps) {
  const { t, locale } = useT();
  const [procSearch, setProcSearch] = useState('');
  const [procSort, setProcSort] = useState<'pid' | 'name'>('pid');
  const [procDir, setProcDir] = useState<'asc' | 'desc'>('asc');

  const parsed = useMemo(() => observations.map(o => ({ obs: o, data: parseObsData(o.data_json) })), [observations]);

  const identity = useMemo(() => {
    const idEntry = parsed.find(x => x.obs.module_type === 'system.identity');
    const osEntry = parsed.find(x => x.obs.module_type === 'system.os');
    const idObs = idEntry?.data ?? {};
    const osObs = osEntry?.data ?? {};
    const uptimeRaw = osObs.uptime_seconds;
    const uptimeSec = typeof uptimeRaw === 'number' ? uptimeRaw : (typeof uptimeRaw === 'string' && uptimeRaw ? Number(uptimeRaw) : null);
    const capturedAt = Math.max(idEntry?.obs.captured_at ?? 0, osEntry?.obs.captured_at ?? 0) || null;
    const extraFields = [
      ...collectExtraFields(idObs, KNOWN_IDENTITY_KEYS),
      ...collectExtraFields(osObs, KNOWN_OS_KEYS),
    ];
    return {
      hostname: asStr(idObs.hostname) || host.hostname,
      username: asStr(idObs.username) || host.username,
      domain: asStr(idObs.domain) || host.domain,
      arch: asStr(idObs.arch),
      machineIdHash: asStr(idObs.machine_id_hash),
      isAdmin: typeof idObs.is_admin === 'boolean' ? idObs.is_admin : (idObs.is_admin === 'true' ? true : idObs.is_admin === 'false' ? false : null),
      osVersion: asStr(osObs.os_version) || host.os_version,
      osBuild: asStr(osObs.os_build),
      uptimeSec: uptimeSec !== null && Number.isFinite(uptimeSec) ? uptimeSec : null,
      capturedAt,
      extraFields,
    };
  }, [parsed, host]);

  const network = useMemo(() => {
    const netEntry = parsed.find(x => x.obs.module_type === 'system.network');
    const netObs = netEntry?.data ?? {};
    const splitList = (s: string) => s.split(/[,;\n]+/).map(x => x.trim()).filter(Boolean);
    return {
      macs: splitList(asStr(netObs.mac_addresses) || host.mac_addresses),
      ips: splitList(asStr(netObs.internal_ips) || host.internal_ips),
      gateway: asStr(netObs.gateway),
      dns: asStr(netObs.dns_servers),
      publicIp: host.public_ip,
      capturedAt: netEntry?.obs.captured_at ?? null,
      extraFields: collectExtraFields(netObs, KNOWN_NETWORK_KEYS),
    };
  }, [parsed, host]);

  const processes = useMemo<ProcessRow[]>(() => {
    const rows: ProcessRow[] = [];
    for (const { obs, data } of parsed) {
      if (obs.module_type !== 'process.list') continue;
      const name = asStr(data.name);
      const pidNum = Number(data.pid ?? 0);
      const exePath = asStr(data.exe_path);
      if (!name && !pidNum) continue;
      rows.push({
        id: obs.id,
        name,
        pid: Number.isFinite(pidNum) ? pidNum : 0,
        exePath,
        extra: collectExtraFields(data, KNOWN_PROCESS_KEYS),
      });
    }
    return rows;
  }, [parsed]);

  const filteredProcesses = useMemo(() => {
    const needle = procSearch.trim().toLowerCase();
    const list = !needle ? processes : processes.filter(p =>
      p.name.toLowerCase().includes(needle)
      || String(p.pid).includes(needle)
      || p.exePath.toLowerCase().includes(needle),
    );
    return [...list].sort((a, b) => {
      const cmp = procSort === 'pid' ? a.pid - b.pid : a.name.localeCompare(b.name);
      return procDir === 'asc' ? cmp : -cmp;
    });
  }, [processes, procSearch, procSort, procDir]);

  const otherModules = useMemo(() => {
    const coreTypes = new Set(['system.identity', 'system.os', 'system.network', 'process.list']);
    return parsed.filter(x => !coreTypes.has(x.obs.module_type));
  }, [parsed]);

  const toggleSort = (col: 'pid' | 'name') => {
    if (procSort === col) setProcDir(d => (d === 'asc' ? 'desc' : 'asc'));
    else { setProcSort(col); setProcDir('asc'); }
  };

  const exportProcesses = () => {
    downloadCsv(
      `processes-${host.hostname || host.id}.csv`,
      [t('beacon.obs.processPid'), t('beacon.obs.processName'), t('beacon.obs.processPath')],
      filteredProcesses.map(p => [p.pid, p.name, p.exePath]),
    );
  };

  return (
    <div className="space-y-4">
      {/* System Identity & Network Cards */}
      <div className="grid gap-3.5 md:grid-cols-2">
        <div className="space-y-3 rounded-xl border border-border bg-surface p-4 shadow-xs">
          <div className="flex items-center justify-between gap-2 border-b border-border/70 pb-2.5">
            <h4 className="flex items-center gap-2 text-xs font-semibold text-ink">
              <span className="flex h-6 w-6 items-center justify-center rounded-md border border-brand-border/70 bg-brand-soft text-brand-ink" aria-hidden>
                <Cpu className="h-3.5 w-3.5" />
              </span>
              {t('beacon.obs.identity')}
            </h4>
            <div className="flex items-center gap-1.5">
              {identity.capturedAt && (
                <span className="font-mono text-[10px] text-ink-muted tnum">
                  {t('beacon.obs.capturedAt', { time: formatDateTime(identity.capturedAt) })}
                </span>
              )}
              {identity.isAdmin !== null && (
                <Badge size="sm" tone={identity.isAdmin ? 'warning' : 'neutral'}>
                  {identity.isAdmin
                    ? <><ShieldCheck className="h-3 w-3" />{t('beacon.obs.adminYes')}</>
                    : <><ShieldOff className="h-3 w-3" />{t('beacon.obs.adminNo')}</>}
                </Badge>
              )}
            </div>
          </div>
          <dl className="grid grid-cols-[92px_minmax(0,1fr)] gap-x-3 gap-y-2 text-xs">
            <dt className="text-ink-muted">{t('beacon.hostsHostname')}</dt>
            <dd className="flex min-w-0 items-center gap-1 font-medium text-ink">
              <span className="truncate">{identity.hostname || '—'}</span>
              {identity.hostname && <CopyButton text={identity.hostname} className="h-5 w-5 shrink-0" />}
            </dd>
            <dt className="text-ink-muted">{t('beacon.hostsUsername')}</dt>
            <dd className="truncate text-ink">{identity.username || '—'}</dd>
            <dt className="text-ink-muted">{t('beacon.obs.domain')}</dt>
            <dd className="truncate text-ink">{identity.domain || '—'}</dd>
            <dt className="text-ink-muted">{t('beacon.hostsOsVersion')}</dt>
            <dd className="text-ink">{identity.osVersion || '—'}</dd>
            {identity.osBuild && (
              <>
                <dt className="text-ink-muted">{t('beacon.obs.osBuild')}</dt>
                <dd className="font-mono text-ink tnum">{identity.osBuild}</dd>
              </>
            )}
            {identity.arch && (
              <>
                <dt className="text-ink-muted">{t('beacon.obs.arch')}</dt>
                <dd className="font-mono text-ink">{identity.arch}</dd>
              </>
            )}
            {identity.machineIdHash && (
              <>
                <dt className="text-ink-muted">{t('beacon.obs.machineIdHash')}</dt>
                <dd className="flex min-w-0 items-center gap-1 font-mono text-[11px] text-ink">
                  <span className="truncate" title={identity.machineIdHash}>{identity.machineIdHash.slice(0, 16)}…</span>
                  <CopyButton text={identity.machineIdHash} className="h-4 w-4 shrink-0" />
                </dd>
              </>
            )}
            {identity.uptimeSec !== null && (
              <>
                <dt className="text-ink-muted">{t('beacon.hostsUptime')}</dt>
                <dd className="text-ink tnum">{formatDurationSeconds(identity.uptimeSec, locale)}</dd>
              </>
            )}
            {identity.extraFields.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="truncate font-mono text-[11px] text-ink-muted" title={k}>{k}</dt>
                <dd className="flex min-w-0 items-center gap-1 font-mono text-[11px] text-ink">
                  <span className="truncate break-all" title={v}>{v}</span>
                  <CopyButton text={v} className="h-4 w-4 shrink-0" />
                </dd>
              </div>
            ))}
          </dl>
        </div>

        <div className="space-y-3 rounded-xl border border-border bg-surface p-4 shadow-xs">
          <div className="flex items-center justify-between gap-2 border-b border-border/70 pb-2.5">
            <div className="flex items-center gap-2">
              <span className="flex h-6 w-6 items-center justify-center rounded-md border border-info-border/70 bg-info-soft text-info-ink" aria-hidden>
                <Globe className="h-3.5 w-3.5" />
              </span>
              <h4 className="text-xs font-semibold text-ink">{t('beacon.obs.network')}</h4>
            </div>
            {network.capturedAt && (
              <span className="font-mono text-[10px] text-ink-muted tnum">
                {t('beacon.obs.capturedAt', { time: formatDateTime(network.capturedAt) })}
              </span>
            )}
          </div>
          <dl className="grid grid-cols-[92px_minmax(0,1fr)] gap-x-3 gap-y-2 text-xs">
            <dt className="text-ink-muted">{t('beacon.hostsPublicIp')}</dt>
            <dd className="flex items-center gap-1 font-mono text-ink">
              <span>{network.publicIp || '—'}</span>
              {network.publicIp && <CopyButton text={network.publicIp} className="h-5 w-5 shrink-0" />}
            </dd>
            <dt className="text-ink-muted">{t('beacon.drawer.netInternal')}</dt>
            <dd className="flex flex-wrap gap-1">
              {network.ips.length > 0 ? network.ips.map(ip => (
                <span key={ip} className="inline-flex items-center gap-0.5 rounded-md border border-border bg-surface-muted/60 px-1.5 py-0.5 font-mono text-[11px] text-ink">
                  {ip}<CopyButton text={ip} className="h-4 w-4" />
                </span>
              )) : <span className="text-ink-muted">—</span>}
            </dd>
            <dt className="text-ink-muted">{t('beacon.hostsMac')}</dt>
            <dd className="flex flex-wrap gap-1">
              {network.macs.length > 0 ? network.macs.map(mac => (
                <span key={mac} className="inline-flex items-center gap-0.5 rounded-md border border-border bg-surface-muted/60 px-1.5 py-0.5 font-mono text-[11px] text-ink">
                  {mac}<CopyButton text={mac} className="h-4 w-4" />
                </span>
              )) : <span className="text-ink-muted">—</span>}
            </dd>
            {network.gateway && (
              <>
                <dt className="text-ink-muted">{t('beacon.obs.gateway')}</dt>
                <dd className="font-mono text-ink">{network.gateway}</dd>
              </>
            )}
            {network.dns && (
              <>
                <dt className="text-ink-muted">{t('beacon.obs.dns')}</dt>
                <dd className="font-mono text-ink">{network.dns}</dd>
              </>
            )}
            {network.extraFields.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="truncate font-mono text-[11px] text-ink-muted" title={k}>{k}</dt>
                <dd className="flex min-w-0 items-center gap-1 font-mono text-[11px] text-ink">
                  <span className="truncate break-all" title={v}>{v}</span>
                  <CopyButton text={v} className="h-4 w-4 shrink-0" />
                </dd>
              </div>
            ))}
          </dl>
        </div>
      </div>

      {/* Interactive Searchable Process Table */}
      {processes.length > 0 && (
        <div className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-muted/35 px-4 py-2.5">
            <h4 className="flex items-center gap-2 text-xs font-semibold text-ink">
              <Terminal className="h-3.5 w-3.5 text-brand" aria-hidden />
              {t('beacon.obs.processes', { count: filteredProcesses.length })}
            </h4>
            <div className="flex flex-wrap items-center gap-2">
              <SearchInput
                className="w-56"
                placeholder={t('beacon.obs.processSearchPh')}
                value={procSearch}
                onChange={setProcSearch}
              />
              <Button size="xs" variant="secondary" onClick={exportProcesses}>
                <Download className="h-3.5 w-3.5" />{t('beacon.obs.exportProcesses')}
              </Button>
            </div>
          </div>
          {filteredProcesses.length === 0 ? (
            <EmptyState className="py-8" title={t('beacon.processNoMatch')} />
          ) : (
            <div className="max-h-72 overflow-auto">
              <table className="w-full border-collapse text-left text-xs">
                <thead className="sticky top-0 z-10 bg-surface-muted/95 text-[11px] font-semibold text-ink-muted shadow-[inset_0_-1px_0_0_var(--border)]">
                  <tr>
                    <th className="w-24 px-3.5 py-2">
                      <button type="button" className="inline-flex items-center gap-1 hover:text-ink" onClick={() => toggleSort('pid')}>
                        {t('beacon.obs.processPid')}<ArrowUpDown className="h-3 w-3" />
                      </button>
                    </th>
                    <th className="w-48 px-3.5 py-2">
                      <button type="button" className="inline-flex items-center gap-1 hover:text-ink" onClick={() => toggleSort('name')}>
                        {t('beacon.obs.processName')}<ArrowUpDown className="h-3 w-3" />
                      </button>
                    </th>
                    <th className="px-3.5 py-2">{t('beacon.obs.processPath')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border font-mono text-[11px]">
                  {filteredProcesses.map(p => (
                    <tr key={p.id} className="group hover:bg-surface-hover/50">
                      <td className="px-3.5 py-2 text-ink-muted tnum">{p.pid}</td>
                      <td className="px-3.5 py-2 font-medium text-ink">{p.name}</td>
                      <td className="px-3.5 py-2 text-ink-secondary">
                        <div className="flex items-center justify-between gap-2">
                          <span className="break-all">{p.exePath || '—'}</span>
                          {p.exePath && (
                            <CopyButton
                              text={p.exePath}
                              className="h-5 w-5 shrink-0 opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100"
                            />
                          )}
                        </div>
                        {p.extra.length > 0 && (
                          <div className="mt-0.5 flex flex-wrap gap-x-2 gap-y-0.5 text-[10px] text-ink-muted">
                            {p.extra.map(([k, v]) => (
                              <span key={k} className="break-all">{k}={v}</span>
                            ))}
                          </div>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}

      {/* Other Collected Modules */}
      {otherModules.length > 0 && (
        <div className="space-y-2.5">
          <h4 className="flex items-center gap-1.5 text-xs font-semibold text-ink">
            <Layers className="h-3.5 w-3.5 text-brand" aria-hidden />
            {t('beacon.obs.otherModules')}
          </h4>
          <div className="grid gap-3 md:grid-cols-2">
            {otherModules.map(({ obs, data }) => {
              const entries = Object.entries(data);
              return (
                <div key={obs.id} className="space-y-2.5 rounded-xl border border-border bg-surface p-3.5 text-xs shadow-xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5">
                      <Badge size="sm" tone="info">{obs.module_type || 'custom'}</Badge>
                      <code className="font-mono text-[11px] text-ink-muted">{obs.instance}</code>
                    </div>
                    <span className="font-mono text-[11px] text-ink-muted tnum">{formatDateTime(obs.captured_at)}</span>
                  </div>
                  {entries.length > 0 ? (
                    <dl className="space-y-1.5">
                      {entries.map(([k, v]) => (
                        <div key={k} className="flex items-start justify-between gap-2 border-t border-border/50 pt-1.5">
                          <dt className="font-mono text-[11px] text-ink-muted">{k}</dt>
                          <dd className="flex items-center gap-1 text-right font-mono text-[11px] text-ink">
                            {typeof v === 'boolean' ? (
                              <Badge size="sm" tone={v ? 'success' : 'neutral'}>
                                {obs.module_type === 'fs.stat' ? (v ? t('beacon.obs.exists') : t('beacon.obs.missing')) : String(v)}
                              </Badge>
                            ) : (
                              <>
                                <span className="max-w-[240px] break-all">{asStr(v) || '—'}</span>
                                {asStr(v) && <CopyButton text={asStr(v)} className="h-4 w-4 shrink-0" />}
                              </>
                            )}
                          </dd>
                        </div>
                      ))}
                    </dl>
                  ) : (
                    <pre className="overflow-auto rounded-lg bg-surface-muted/40 p-2 font-mono text-[11px] text-ink-secondary">{obs.data_json}</pre>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      )}

      {observations.length === 0 && (
        <EmptyState icon={<Cpu className="h-5 w-5" />} title={t('beacon.obs.noObservations')} />
      )}
    </div>
  );
}
