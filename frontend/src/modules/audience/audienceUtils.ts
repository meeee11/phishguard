import { useCallback, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { deleteOrgUnit, getOrgUnitDeletionImpact } from '@/api/audience';
import { getErrorMessage } from '@/api/client';
import type { OrgDeletionImpact, OrgUnitResponse, RosterResponse, RosterVersionResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { useConfirm } from '@/design-system';
import { useT, type InterpolationParams, type TranslationKey } from '@/i18n';
import { invalidateQueryKeys } from '@/lib/useAppMutation';
import { runConfirmedDelete } from '@/lib/useConfirmAction';

export type TFunc = (key: TranslationKey, params?: InterpolationParams) => string;
export interface EditableAddressRow { address: string; kind: 'work' | 'personal' | 'other'; is_primary: boolean }
export interface PurgeTarget { unit: { id: string; name: string }; impact: OrgDeletionImpact }

export const normalizeAddressKind = (kind?: string): 'work' | 'personal' | 'other' =>
  kind === 'personal' || kind === 'other' ? kind : 'work';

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

export const toVersionOptions = (versions: RosterVersionResponse[], t: TFunc, includeNote = false) =>
  versions.map(v => ({
    value: v.id,
    label: t('campaign.wizard.versionLabel', {
      no: v.version_no, count: v.member_count,
      status: v.status === 'published' ? t('roster.detail.statusPublished') : t('roster.detail.statusDraft'),
    }),
    ...(includeNote && v.note ? { description: v.note } : undefined),
  }));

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
    await runConfirmedDelete(confirm, qc, t, {
      description: t('audience.org.deleteConfirm', { name: unit.name }),
      run: () => deleteOrgUnit(unit.id),
      invalidate: [queryKeys.orgUnits.all],
      onDeleted,
    });
  }, [confirm, onDeleted, qc, t]);

  const confirmPurge = async () => {
    if (!purgeTarget) return;
    setPurging(true);
    try {
      await deleteOrgUnit(purgeTarget.unit.id, true);
      toast.success(t('common.deleted'));
      setPurgeTarget(null);
      invalidateQueryKeys(qc, queryKeys.orgUnits.all, queryKeys.rosters.all);
      onDeleted?.();
    } catch (err) {
      toast.error(getErrorMessage(err));
    } finally { setPurging(false); }
  };

  return { requestDelete, purgeTarget, closePurge: () => setPurgeTarget(null), purgeChecked, setPurgeChecked, purging, confirmPurge };
}
