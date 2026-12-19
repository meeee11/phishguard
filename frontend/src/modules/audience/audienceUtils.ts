import { useCallback, useEffect, useState } from 'react';
import { useMutation, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { deleteOrgUnit, getOrgUnitDeletionImpact } from '@/api/audience';
import { getErrorMessage } from '@/api/client';
import type { OrgDeletionImpact, OrgUnitResponse, RosterResponse, RosterVersionResponse } from '@/api/generated';
import { useConfirm } from '@/design-system';
import { useT, type InterpolationParams, type TranslationKey } from '@/i18n';
import { downloadCsv } from '@/lib/csv';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';

export type TFunc = (key: TranslationKey, params?: InterpolationParams) => string;
export interface EditableAddressRow { address: string; kind: 'work' | 'personal' | 'other'; is_primary: boolean }
export interface PurgeTarget { unit: { id: string; name: string }; impact: OrgDeletionImpact }
export type TableState = ReturnType<typeof useTableState>;

export const normalizeAddressKind = (kind?: string): 'work' | 'personal' | 'other' =>
  kind === 'personal' || kind === 'other' ? kind : 'work';

export const splitList = (raw: string, sep = /[,，]+/): string[] =>
  raw.split(sep).map(s => s.trim()).filter(Boolean);

export function parseDateMs(raw: string, endOfDay = false): number | null {
  if (!raw) return null;
  const ms = Date.parse(`${raw}${endOfDay ? 'T23:59:59.999+08:00' : 'T00:00:00.000+08:00'}`);
  return Number.isFinite(ms) ? ms : null;
}
export const parseEndOfDayMs = (raw: string): number | undefined => parseDateMs(raw, true) ?? undefined;

const NAME_COLLATOR = new Intl.Collator();
export function sortOrgUnitsHierarchy(list: OrgUnitResponse[]): OrgUnitResponse[] {
  if (list.length <= 1) return list;
  const byId = new Map(list.map(u => [u.id, u]));
  const childrenMap = new Map<string, OrgUnitResponse[]>();
  const roots: OrgUnitResponse[] = [];
  for (const u of list) {
    if (u.parent_id && byId.has(u.parent_id) && u.parent_id !== u.id) {
      const arr = childrenMap.get(u.parent_id) ?? [];
      arr.push(u);
      childrenMap.set(u.parent_id, arr);
    } else roots.push(u);
  }
  const byName = (a: OrgUnitResponse, b: OrgUnitResponse) => NAME_COLLATOR.compare(a.name, b.name);
  roots.sort(byName);
  for (const arr of childrenMap.values()) arr.sort(byName);
  const out: OrgUnitResponse[] = [];
  const visited = new Set<string>();
  const visit = (node: OrgUnitResponse) => {
    if (visited.has(node.id)) return;
    visited.add(node.id);
    out.push(node);
    for (const child of childrenMap.get(node.id) ?? []) visit(child);
  };
  for (const r of roots) visit(r);
  for (const u of list) visit(u);
  return out;
}

export const toOrgOptions = (
  units: OrgUnitResponse[],
  extra?: (u: OrgUnitResponse) => { badge?: string; description?: string },
) => units.map(u => ({ value: u.id, label: u.name_path || u.name, ...(extra ? extra(u) : undefined) }));

export const toRosterOptions = (rosters: RosterResponse[], t: TFunc) =>
  rosters.map(r => ({
    value: r.id, label: r.name,
    description: t('campaign.wizard.rosterDesc', { latest: r.latest_version_no, count: r.version_count }),
  }));

export const toVersionOptions = (versions: RosterVersionResponse[], t: TFunc) =>
  versions.map(v => ({
    value: v.id,
    label: t('campaign.wizard.versionLabel', {
      no: v.version_no, count: v.member_count,
      status: v.status === 'published' ? t('roster.detail.statusPublished') : t('roster.detail.statusDraft'),
    }),
  }));

export function invalidateKeys(qc: QueryClient, ...keys: readonly (readonly unknown[])[]) {
  for (const queryKey of keys) void qc.invalidateQueries({ queryKey });
}

export async function runToastAction<T>(fn: () => Promise<T>, okMsg: string, onOk?: (res: T) => void) {
  try { const res = await fn(); toast.success(okMsg); onOk?.(res); }
  catch (err) { toast.error(getErrorMessage(err)); }
}

export function useConfirmRun() {
  const { confirm } = useConfirm();
  return useCallback(
    (opts: Parameters<typeof confirm>[0], action: () => unknown) => {
      void (async () => { if (await confirm(opts)) await action(); })();
    },
    [confirm],
  );
}

export function useTableState(storageKey: string, defaultSize: number, initialSearch = '', resetKey = '') {
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePageSize(storageKey, defaultSize);
  const [search, setSearch] = useState(initialSearch);
  const debouncedSearch = useDebouncedValue(search, 280);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const setSearchReset = useCallback((v: string) => { setSearch(v); setPage(1); }, []);
  useEffect(() => { setSelectedIds([]); }, [page, pageSize, debouncedSearch, resetKey]);
  return { page, setPage, pageSize, setPageSize, search, setSearch, setSearchReset, debouncedSearch, selectedIds, setSelectedIds };
}

export function useToastMutation<TData, TVars = void>(opts: {
  mutationFn: (vars: TVars) => Promise<TData>;
  successMessage?: string | ((data: TData, vars: TVars) => string);
  invalidate?: readonly (readonly unknown[])[];
  onSuccess?: (data: TData, vars: TVars) => void;
  onError?: (err: unknown) => void;
}) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: opts.mutationFn,
    onSuccess: (data, vars) => {
      if (opts.successMessage) toast.success(typeof opts.successMessage === 'function' ? opts.successMessage(data, vars) : opts.successMessage);
      opts.onSuccess?.(data, vars);
      if (opts.invalidate?.length) invalidateKeys(qc, ...opts.invalidate);
    },
    onError: err => { opts.onError?.(err); toast.error(getErrorMessage(err)); },
  });
}

export function exportSelectedCsv<T>(
  selectedIds: string[], rows: T[], getId: (row: T) => string,
  filename: string, headers: string[], mapRow: (row: T) => string[],
) {
  const idSet = new Set(selectedIds);
  const picked = rows.filter(r => idSet.has(getId(r)));
  if (picked.length > 0) downloadCsv(filename, headers, picked.map(mapRow));
}

export function useOrgUnitDelete(onDeleted?: () => void) {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [purgeTarget, setPurgeTarget] = useState<PurgeTarget | null>(null);
  const [purgeChecked, setPurgeChecked] = useState(false);
  const [purging, setPurging] = useState(false);

  const requestDelete = useCallback(async (unit: { id: string; name: string }) => {
    let impact: OrgDeletionImpact | null = null;
    try {
      impact = await getOrgUnitDeletionImpact(unit.id);
      if (impact.children > 0 || impact.active_memberships > 0) {
        toast.error(t('audience.org.deleteBlocked', { children: impact.children, members: impact.active_memberships }));
        return;
      }
    } catch { /* fall back to simple confirm */ }
    if (impact && (impact.ended_memberships > 0 || impact.rosters_scoped > 0 || impact.campaigns_scoped > 0)) {
      setPurgeChecked(false); setPurgeTarget({ unit, impact }); return;
    }
    const ok = await confirm({ title: t('common.confirmDeleteTitle'), description: t('audience.org.deleteConfirm', { name: unit.name }), confirmLabel: t('common.delete'), danger: true });
    if (!ok) return;
    await runToastAction(() => deleteOrgUnit(unit.id), t('common.deleted'), () => { invalidateKeys(qc, ['org-units']); onDeleted?.(); });
  }, [confirm, onDeleted, qc, t]);

  const confirmPurge = async () => {
    if (!purgeTarget) return;
    setPurging(true);
    try {
      await runToastAction(() => deleteOrgUnit(purgeTarget.unit.id, true), t('common.deleted'), () => {
        setPurgeTarget(null); invalidateKeys(qc, ['org-units'], ['rosters']); onDeleted?.();
      });
    } finally { setPurging(false); }
  };

  return { requestDelete, purgeTarget, closePurge: () => setPurgeTarget(null), purgeChecked, setPurgeChecked, purging, confirmPurge };
}
