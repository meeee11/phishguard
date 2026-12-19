import { useMutation, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import type { VictimActivity } from '@/api/beacon';
import { getErrorMessage } from '@/api/client';
import type { VictimResponse } from '@/api/generated';
import type { I18nContextValue } from '@/i18n';
import { copyToClipboard } from '@/lib/clipboard';
import { toDate } from '@/lib/format';

export type VictimActivityFilter = VictimActivity | 'all';
export type VictimView = 'cards' | 'table' | 'groups';
export type VictimSort = 'last' | 'name';
export interface NicSegment { mac: string; ips: string[]; }
export interface VmReason { kind: 'mac' | 'hostname' | 'username'; vendor?: string; prefix?: string; token?: string; }
export interface VmVerdict { likely: boolean; reasons: VmReason[]; }

export const ACTIVITY_KEYS = ['all', 'active', 'offline', 'history'] as const satisfies readonly VictimActivityFilter[];
export const ACTIVITY_LABEL_KEYS = {
  all: 'beacon.activity.all', active: 'beacon.activity.active',
  offline: 'beacon.activity.offline', history: 'beacon.activity.history',
} as const;
export const ACTIVITY_TONE = { active: 'success', offline: 'warning', history: 'neutral' } as const;
export const ACTIVITY_DOT = { active: 'bg-success', offline: 'bg-warning', history: 'bg-ink-placeholder' } as const;

const activityFromAge = (ms: number): VictimActivity =>
  ms <= 600_000 ? 'active' : ms <= 86_400_000 ? 'offline' : 'history';

export const gradeLastSeen = (value: number | string | null | undefined, now = Date.now()): VictimActivity => {
  const d = toDate(value);
  return d ? activityFromAge(Math.max(0, now - d.getTime())) : 'history';
};

export function victimActivity(v: VictimResponse, now = Date.now()): VictimActivity {
  for (const ts of [v.last_seen_at, v.updated_at, v.created_at]) {
    const d = toDate(ts);
    if (d) return activityFromAge(Math.max(0, now - d.getTime()));
  }
  return 'history';
}

export const parseIp = (raw: string | null | undefined): string =>
  !raw ? '—' : (raw.match(/(\d{1,3}\.){3}\d{1,3}/)?.[0] ?? raw.slice(0, 50));

export function parseInternalIps(raw: string | null | undefined): NicSegment[] {
  if (!raw) return [];
  return raw.split('|').map(p => p.trim()).filter(Boolean).map(part => {
    const m = part.match(/^\[([^\]]+)\]\s*(.*)$/);
    return m
      ? { mac: m[1]!.trim(), ips: m[2] ? m[2].split(/[,，]/).map(ip => ip.trim()).filter(Boolean) : [] }
      : { mac: part, ips: [] };
  });
}

const VM_MAC_VENDORS: Record<string, string> = {
  '00:50:56': 'VMware', '00:0c:29': 'VMware', '00:05:69': 'VMware', '08:00:27': 'VirtualBox', '00:15:5d': 'Hyper-V',
  '52:54:00': 'QEMU/KVM', '00:16:3e': 'Xen', '00:1c:42': 'Parallels', '0a:00:27': 'VirtualBox', '00:0f:4b': 'Virtual Iron',
};
const HOST_KW = ['virtual', 'sandbox', 'vmware', 'vbox', 'qemu', 'xen-', 'kvm-', 'hyperv', 'parallels', 'malware', 'analyze', 'cuckoo', 'cape-', 'anyrun', 'triage', 'joe-', 'flarevm', 'remnux'];
const USER_KW = ['sandbox', 'virustotal', 'malware', 'analyzer', 'cuckoo', 'remnux'];
const normMac = (raw: string) => raw.toLowerCase().replace(/-/g, ':').trim();
const macVendor = (mac: string) => VM_MAC_VENDORS[mac.slice(0, 8)];
const isHostSide = (mac: string) => mac.startsWith('00:50:56:c0:00:');

export function detectVM(
  hostname: string | null | undefined,
  username: string | null | undefined,
  internalIps: string | null | undefined,
  macAddress?: string | null,
): VmVerdict {
  const reasons: VmReason[] = [];
  const adapters = (internalIps ?? '').split('|').flatMap(part => {
    const m = part.trim().match(/^\[([0-9a-fA-F:-]+)\]\s+(.+)$/);
    return m?.[1] && m[2] ? [{ mac: normMac(m[1]), ip: m[2].split(',')[0]?.trim() ?? '' }] : [];
  });
  const hasPhysical = adapters.some(a => a.ip && !isHostSide(a.mac) && !macVendor(a.mac));
  const vmMac = [macAddress ? normMac(macAddress) : '', ...adapters.map(a => a.mac)]
    .find(m => m && macVendor(m) && !isHostSide(m));
  if (vmMac && !hasPhysical) reasons.push({ kind: 'mac', vendor: macVendor(vmMac), prefix: vmMac.slice(0, 8) });
  const hostToken = HOST_KW.find(k => (hostname ?? '').toLowerCase().includes(k));
  if (hostToken) reasons.push({ kind: 'hostname', token: hostToken });
  const userToken = USER_KW.find(k => (username ?? '').toLowerCase().includes(k));
  if (userToken) reasons.push({ kind: 'username', token: userToken });
  return { likely: reasons.length > 0, reasons };
}

export const formatVmReasons = (reasons: VmReason[], t: I18nContextValue['t']): string =>
  reasons
    .map(r =>
      r.kind === 'mac'
        ? t('beacon.vm.macMatch', { vendor: r.vendor ?? '', prefix: r.prefix ?? '' })
        : t(r.kind === 'hostname' ? 'beacon.vm.hostnameToken' : 'beacon.vm.usernameToken', { token: r.token ?? '' }),
    )
    .join('；');

export async function copyText(text: string, okMsg: string, failMsg?: string): Promise<void> {
  if (await copyToClipboard(text)) toast.success(okMsg);
  else if (failMsg) toast.error(failMsg);
}

export async function runDownload(fn: () => Promise<void>, fallbackErr: string, setBusy: (busy: boolean) => void): Promise<void> {
  setBusy(true);
  try { await fn(); } catch (err) { toast.error(getErrorMessage(err, fallbackErr)); } finally { setBusy(false); }
}

export function formatVictimRawJson(victim: VictimResponse, listenerName: string): string {
  let extra: unknown = victim.extra_data;
  if (typeof extra === 'string' && extra) {
    try { extra = JSON.parse(extra); } catch { /* keep raw */ }
  }
  return JSON.stringify({ ...victim, extra_data: extra, listener: listenerName }, null, 2);
}

export function useBeaconMutation<TData, TVars = void>(
  mutationFn: (vars: TVars) => Promise<TData>,
  opts: {
    successMsg: string | ((res: TData, vars: TVars) => string);
    errorMsg: string;
    invalidateKey?: readonly unknown[];
    onSuccess?: (res: TData, vars: TVars) => void;
  },
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: (res, vars) => {
      toast.success(typeof opts.successMsg === 'function' ? opts.successMsg(res, vars) : opts.successMsg);
      opts.onSuccess?.(res, vars);
      void qc.invalidateQueries({ queryKey: opts.invalidateKey ?? ['beacon'] });
    },
    onError: err => toast.error(getErrorMessage(err, opts.errorMsg)),
  });
}
