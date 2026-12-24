import { useCallback, useRef, useState } from 'react';
import { toast } from 'sonner';
import { getErrorMessage, triggerBlobDownload, type ApiRowError } from '@/api/client';
import type { Campaign, CampaignSenderRoute, CampaignSenderRouteRequest } from '@/api/generated';
import type { useConfirm } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { splitTokenList, toDatetimeLocalValue, toRFC3339 } from '@/lib/format';

export type TFunc = ReturnType<typeof useT>['t'];
export type ConfirmFn = ReturnType<typeof useConfirm>['confirm'];
export type SenderKind = 'account' | 'pool';
export type TargetSource = 'emails' | 'org' | 'roster' | 'people';
export interface PickedPerson { id: string; label: string; email: string }
export interface BatchWaveRow { _key?: string; time: string; targetIds: string[]; batchSize: number }
interface CampaignImpact { targets: number; targets_with_credentials: number; events: number; send_logs: number }

export const pctInt = (num: number, den: number): number => (den > 0 ? Math.min(100, Math.round((num / den) * 100)) : 0);
export const fmtRate = (rate: number): string => (Number.isFinite(rate) ? `${rate.toFixed(1)}%` : '0.0%');

export const parseEmailList = (raw: string, lowercase = false): string[] =>
  Array.from(new Set(splitTokenList(raw).map(s => (lowercase ? s.toLowerCase() : s))));

export function useExportAction() {
  const { t } = useT();
  const [activeKeys, setActiveKeys] = useState<ReadonlySet<string>>(() => new Set());
  const inFlightRef = useRef<Set<string>>(new Set());

  const runExport = useCallback(
    async (key: string, fn: () => Promise<void>): Promise<boolean> => {
      if (inFlightRef.current.has(key)) return false;
      inFlightRef.current.add(key);
      setActiveKeys(prev => new Set(prev).add(key));
      const tid = toast.loading(t('common.exporting'));
      try {
        await fn();
        toast.success(t('common.exported'), { id: tid });
        return true;
      } catch (err) {
        toast.error(getErrorMessage(err), { id: tid });
        return false;
      } finally {
        inFlightRef.current.delete(key);
        setActiveKeys(prev => {
          const next = new Set(prev);
          next.delete(key);
          return next;
        });
      }
    },
    [t],
  );

  const isExporting = useCallback((key: string) => activeKeys.has(key), [activeKeys]);
  return { runExport, isExporting };
}

export async function runBlobDownload(
  fn: () => Promise<{ blob: Blob; filename: string }>,
  opts?: { loadingMsg?: string; successMsg?: string; errorMsg?: string },
): Promise<boolean> {
  const tid = opts?.loadingMsg ? toast.loading(opts.loadingMsg) : undefined;
  try {
    const { blob, filename } = await fn();
    triggerBlobDownload(blob, filename);
    if (opts?.successMsg) toast.success(opts.successMsg, tid ? { id: tid } : undefined);
    else if (tid !== undefined) toast.dismiss(tid);
    return true;
  } catch (err) {
    toast.error(getErrorMessage(err, opts?.errorMsg), tid ? { id: tid } : undefined);
    return false;
  }
}

export const confirmStartCampaign = (name: string, status: string, confirm: ConfirmFn, t: TFunc) =>
  confirm({
    title: t('campaign.action.startConfirmTitle'),
    description: t('campaign.action.startConfirmDesc', { name }),
    confirmLabel: t(status === 'paused' ? 'campaign.action.resume' : 'campaign.action.start'),
  });

export const confirmArchiveAction = (kind: 'archive' | 'restore', name: string, confirm: ConfirmFn, t: TFunc) =>
  confirm({
    title: t(kind === 'archive' ? 'campaign.archive.confirmTitle' : 'campaign.archive.restoreConfirmTitle'),
    description: t(kind === 'archive' ? 'campaign.archive.confirmDesc' : 'campaign.archive.restoreConfirmDesc', { name }),
    confirmLabel: t(kind === 'archive' ? 'campaign.action.archive' : 'campaign.action.restore'),
  });

export async function confirmDeleteWithImpact(
  name: string,
  fetchImpact: () => Promise<CampaignImpact>,
  confirm: ConfirmFn,
  t: TFunc,
): Promise<boolean> {
  let description = t('campaign.deleteConfirm', { name });
  try {
    const imp = await fetchImpact();
    description = t('campaign.deleteImpact', { name, targets: imp.targets, credentials: imp.targets_with_credentials, events: imp.events, logs: imp.send_logs });
  } catch { /* fallback */ }
  return confirm({ title: t('common.confirmDeleteTitle'), description, confirmLabel: t('common.delete'), danger: true });
}

export function useTargetSourceState(lowercaseCount = false) {
  const [source, setSource] = useState<TargetSource>('emails');
  const [emails, setEmails] = useState('');
  const [orgUnitId, setOrgUnitId] = useState('');
  const [includeDesc, setIncludeDesc] = useState(true);
  const [rosterId, setRosterId] = useState('');
  const [rosterVerId, setRosterVerId] = useState('');
  const [pickedPeople, setPickedPeople] = useState<PickedPerson[]>([]);
  const [rowErrors, setRowErrors] = useState<ApiRowError[]>([]);

  const reset = useCallback(() => {
    setSource('emails'); setEmails(''); setOrgUnitId(''); setIncludeDesc(true);
    setRosterId(''); setRosterVerId(''); setPickedPeople([]); setRowErrors([]);
  }, []);

  const parsedEmails = parseEmailList(emails, lowercaseCount);
  const invalidEmails = parsedEmails.filter(tok => !isValidEmailToken(tok));
  const validEmailCount = parsedEmails.length - invalidEmails.length;
  const isDirty = Boolean(emails.trim() || orgUnitId || rosterId || pickedPeople.length > 0);
  return {
    source, setSource, emails, setEmails, orgUnitId, setOrgUnitId, includeDesc, setIncludeDesc,
    rosterId, setRosterId, rosterVerId, setRosterVerId, pickedPeople, setPickedPeople,
    rowErrors, setRowErrors, parsedEmails, invalidEmails, validEmailCount, isDirty, reset,
  };
}
export type TargetSourceController = ReturnType<typeof useTargetSourceState>;

let waveKeySeq = 1;
export const nextWaveKey = (): string => `wave-${waveKeySeq++}`;
interface WireBatchEntry { scheduled_at?: string; target_ids?: string[]; batch_size?: number }

export function parseBatchSchedule(raw: string | undefined | null): BatchWaveRow[] {
  if (!raw?.trim()) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return (parsed as WireBatchEntry[]).map(e => {
      const targetIds = Array.isArray(e.target_ids) ? e.target_ids.filter((id): id is string => typeof id === 'string') : [];
      const batchSize = typeof e.batch_size === 'number' && e.batch_size > 0 ? e.batch_size : targetIds.length || 20;
      return { _key: nextWaveKey(), time: toDatetimeLocalValue(e.scheduled_at ?? ''), targetIds, batchSize };
    });
  } catch { return []; }
}

export function validateBatchWaves(rows: BatchWaveRow[]): { index: number; reason: 'time' | 'size' } | null {
  for (let i = 0; i < rows.length; i++) {
    const r = rows[i]!;
    if (!r.time.trim()) return { index: i, reason: 'time' };
    if (r.targetIds.length === 0 && (!Number.isFinite(r.batchSize) || r.batchSize < 1)) return { index: i, reason: 'size' };
  }
  return null;
}

export function serializeBatchSchedule(rows: BatchWaveRow[]): string {
  const valid = rows
    .filter(r => r.time.trim() && (r.targetIds.length > 0 || r.batchSize >= 1))
    .map((row, idx) => { const rfc = toRFC3339(row.time); return { row, idx, rfc, ms: Date.parse(rfc) }; })
    .sort((a, b) => (Number.isFinite(a.ms) && Number.isFinite(b.ms) && a.ms !== b.ms ? a.ms - b.ms : a.idx - b.idx));
  if (valid.length === 0) return '';
  return JSON.stringify(
    valid.map(({ row, rfc }) =>
      row.targetIds.length > 0 ? { scheduled_at: rfc, target_ids: row.targetIds } : { scheduled_at: rfc, batch_size: Math.max(1, Math.floor(row.batchSize)) },
    ),
  );
}

const CANARY_EMAIL_RE = /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/;
const CANARY_NAMED_EMAIL_RE = /^([^<>]+?)\s*<([^<>\s@]+@[^<>\s@]+\.[^<>\s@]+)>$/;
const isValidEmailToken = (token: string): boolean => CANARY_EMAIL_RE.test(token) || CANARY_NAMED_EMAIL_RE.test(token);

export function parseCanaryRecipients(raw: string): { recipients: { email: string; display_name?: string }[]; invalid: string[] } {
  const tokens = splitTokenList(raw);
  const seen = new Set<string>();
  const recipients: { email: string; display_name?: string }[] = [];
  const invalid: string[] = [];

  for (const token of tokens) {
    let email: string;
    let displayName = '';
    const named = CANARY_NAMED_EMAIL_RE.exec(token);
    if (named) {
      displayName = named[1]!.trim().replace(/^["']|["']$/g, '');
      email = named[2]!.trim();
    } else if (CANARY_EMAIL_RE.test(token)) {
      email = token;
    } else {
      invalid.push(token);
      continue;
    }
    const key = email.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    recipients.push(displayName ? { email, display_name: displayName } : { email });
  }
  return { recipients, invalid };
}

export type DrillTypeFilter = '' | 'credential' | 'beacon' | 'click';

export function resolveDrillType(c: Pick<Campaign, 'drill_type' | 'build_recipe_id' | 'site_service_id'>): Exclude<DrillTypeFilter, ''> {
  if (c.drill_type === 'beacon' || c.drill_type === 'credential' || c.drill_type === 'click') return c.drill_type;
  if (c.build_recipe_id) return 'beacon';
  if (c.site_service_id) return 'credential';
  return 'click';
}

export function drillTypeLabelKey(drillType: string): TranslationKey {
  if (drillType === 'beacon') return 'campaign.list.typeBeacon';
  if (drillType === 'credential') return 'campaign.list.typeCredential';
  return 'campaign.list.typeClick';
}

export function formatSenderLabel(c: Pick<Campaign, 'smtp_pool_name' | 'smtp_account_name'>): string {
  return c.smtp_pool_name || c.smtp_account_name || '';
}

export interface SenderRouteRow {
  _key: number;
  org_unit_id: string;
  smtp_account_id: string;
}

let routeRowSeq = 1;
export const nextRouteRowKey = () => routeRowSeq++;

export function routesFromApi(routes?: CampaignSenderRoute[]): SenderRouteRow[] {
  return (routes ?? []).map(r => ({
    _key: nextRouteRowKey(),
    org_unit_id: r.org_unit_id,
    smtp_account_id: r.smtp_account_id,
  }));
}

export function routesToApi(rows: SenderRouteRow[]): CampaignSenderRouteRequest[] {
  return rows
    .filter(r => r.org_unit_id && r.smtp_account_id)
    .map(({ org_unit_id, smtp_account_id }) => ({ org_unit_id, smtp_account_id }));
}

export function routesSig(rows: Array<{ org_unit_id: string; smtp_account_id: string }>): string {
  return JSON.stringify(
    rows
      .filter(r => r.org_unit_id || r.smtp_account_id)
      .map(r => [r.org_unit_id, r.smtp_account_id]),
  );
}

export function formatSiteEndpoint(publicUrl?: string, siteName?: string): string {
  const raw = (publicUrl ?? '').trim();
  if (raw) {
    try {
      const u = new URL(raw);
      return u.host || siteName || raw;
    } catch {
      return raw.replace(/^https?:\/\//i, '').replace(/\/.*$/, '') || siteName || '';
    }
  }
  return siteName ?? '';
}
