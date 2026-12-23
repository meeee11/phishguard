import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { BarChart3, KeyRound, Plus, RefreshCw, RotateCcw, ScrollText, Terminal, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { MCP_GROUPS, type MCPGroup, type MCPGroupInfo } from '@/api/generated';
import { createMcpToken, getMcpSettings, getMcpStats, listMcpGroups, listMcpTokens, resetMcpStats, revokeMcpToken, updateMcpSettings } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, CardContent, Checkbox, DataTable, DisclosurePanel, EmptyState, IconButton, LoadErrorAlert, Modal, SearchInput, Select, Skeleton, type SelectOption } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { getAdminPath } from '@/lib/adminPath';
import { useCopyFeedback } from '@/lib/clipboard';
import { formatDateTime } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { useUnsavedTabGuard } from '@/lib/useUnsavedChangesGuard';
import { useSavedFeedback, useSyncedDraft } from './settingsHooks';
import { CopyButton, MetricTile, QueryBody, SaveActions, SettingsCard, SettingsChangeBar, SwitchBox, TextField } from './settingsUi';

const TOOL_CONTEXT_WARN_THRESHOLD = 80;
const MONITOR_PRESET: readonly string[] = ['dashboard', 'search', 'campaigns', 'drops', 'ops', 'audit'];
const AUTHOR_PRESET: readonly string[] = ['dashboard', 'sites', 'templates', 'scenarios'];
const DRILL_PRESET: readonly string[] = ['dashboard', 'search', 'campaigns', 'sites', 'smtp', 'templates', 'scenarios', 'org-units', 'persons', 'rosters', 'drops', 'ops'];
const MCP_GROUP_SET: ReadonlySet<string> = new Set(MCP_GROUPS);
const groupLabelKey = (g: string): TranslationKey | null => (MCP_GROUP_SET.has(g) ? (`settings.int.mcpGroup.${g as MCPGroup}` satisfies TranslationKey) : null);

interface McpDraft { enabled: boolean; allowSending: boolean; groups: string[]; }
const toMcpDraft = (d: { enabled: boolean; allow_sending: boolean; groups?: string[] }): McpDraft => ({ enabled: d.enabled, allowSending: d.allow_sending, groups: d.groups ?? [] });
const mcpSig = (d: McpDraft) => JSON.stringify({ enabled: d.enabled, allow_sending: d.allowSending, groups: [...d.groups].sort() });
const buildClientSnippet = (endpoint: string, token: string) =>
  JSON.stringify({ mcpServers: { fishtool: { type: 'http', url: endpoint, headers: { Authorization: `Bearer ${token}` } } } }, null, 2);

export function McpSection() {
  const { t } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const askConfirm = useConfirmAction();
  const { copiedKey, setCopiedKey, copy } = useCopyFeedback();
  const mcpSaved = useSavedFeedback();

  const mcpQuery = useQuery({ queryKey: queryKeys.settings.mcp, queryFn: getMcpSettings });
  const groupsQuery = useQuery({ queryKey: queryKeys.mcp.groups, queryFn: listMcpGroups, staleTime: Infinity });
  const tokensQuery = useQuery({ queryKey: queryKeys.mcp.tokens, queryFn: listMcpTokens });
  const statsQuery = useQuery({ queryKey: queryKeys.mcp.stats, queryFn: () => getMcpStats() });

  const mcp = useSyncedDraft(mcpQuery.data, toMcpDraft, mcpSig);
  const enabled = mcp.draft?.enabled ?? false;
  const allowSending = mcp.draft?.allowSending ?? false;
  const groups = useMemo(() => mcp.draft?.groups ?? [], [mcp.draft]);
  const patchMcp = (patch: Partial<McpDraft>) => mcp.setDraft(prev => ({ ...(prev ?? { enabled: false, allowSending: false, groups: [] }), ...patch }));

  const [statsGroupFilter, setStatsGroupFilter] = useState('');
  const [statsSearch, setStatsSearch] = useState('');
  const [compactSnippet, setCompactSnippet] = useState(true);
  const [createModalOpen, setCreateModalOpen] = useState(false);
  const [tokenName, setTokenName] = useState('');
  const [tokenReadOnly, setTokenReadOnly] = useState(true);
  const [freshToken, setFreshToken] = useState<string | null>(null);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const tokenErrs = useFieldErrors<'name'>();

  useUnsavedTabGuard(mcp.dirty);

  const availableGroups = useMemo(() => groupsQuery.data?.groups ?? [...MCP_GROUPS], [groupsQuery.data]);
  const groupDetailMap = useMemo(() => new Map<string, MCPGroupInfo>((groupsQuery.data?.details ?? []).map(d => [d.id, d])), [groupsQuery.data]);
  const selectedToolsCount = useMemo(() => groups.reduce((acc, g) => acc + (groupDetailMap.get(g)?.tool_count ?? 0), 0), [groups, groupDetailMap]);
  const statsSummary = statsQuery.data?.summary ?? { total_calls: 0, success_calls: 0, error_calls: 0, active_tools: 0, last_called_at: null };
  const groupCallMap = useMemo(() => new Map((statsQuery.data?.groups ?? []).map(g => [g.group, g.call_count])), [statsQuery.data]);
  const tokenCallMap = useMemo(() => new Map((statsQuery.data?.tokens ?? []).map(tk => [tk.token_id, { call_count: tk.call_count, error_count: tk.error_count }])), [statsQuery.data]);
  const groupLabel = (group: string) => { const k = groupLabelKey(group); return k ? t(k) : group; };
  const statsGroupOptions = useMemo<SelectOption[]>(
    () => (statsQuery.data?.groups ?? []).map(g => { const k = groupLabelKey(g.group); return { value: g.group, label: `${k ? t(k) : g.group} (${g.call_count.toLocaleString()})` }; }),
    [statsQuery.data, t],
  );
  const allToolStats = useMemo(() => statsQuery.data?.tools ?? [], [statsQuery.data]);
  const filteredToolStats = useMemo(() => {
    const needle = statsSearch.trim().toLowerCase();
    return allToolStats.filter(item => (!statsGroupFilter || item.group === statsGroupFilter) && (!needle || item.tool_name.toLowerCase().includes(needle)));
  }, [allToolStats, statsGroupFilter, statsSearch]);
  const maxToolCalls = useMemo(() => Math.max(1, ...allToolStats.map(item => item.call_count)), [allToolStats]);

  const successRate = statsSummary.total_calls > 0 ? ((statsSummary.success_calls / statsSummary.total_calls) * 100).toFixed(1) : null;
  const errorRate = statsSummary.total_calls > 0 ? ((statsSummary.error_calls / statsSummary.total_calls) * 100).toFixed(1) : null;
  const baseEndpoint = useMemo(() => `${typeof window !== 'undefined' ? window.location.origin : ''}${getAdminPath()}/mcp`, []);
  const endpoint = useMemo(() => (compactSnippet ? `${baseEndpoint}?mode=compact` : baseEndpoint), [baseEndpoint, compactSnippet]);
  const placeholderSnippet = useMemo(() => buildClientSnippet(endpoint, t('settings.int.mcpTokenPlaceholder')), [endpoint, t]);

  const saveMutation = useAppMutation({
    mutationFn: () => updateMcpSettings({ enabled, allow_sending: allowSending, groups }),
    invalidate: [queryKeys.settings.mcp], successToast: t('settings.int.mcpSavedToast'),
    onSuccess: saved => { mcp.syncFrom(saved); mcpSaved.markSaved(); },
  });
  useSaveShortcut(Boolean(mcp.dirty && mcpQuery.data && !mcpQuery.isError && !saveMutation.isPending), () => saveMutation.mutate(), { ignoreInDialog: true });

  const savedGroupSet = useMemo(() => new Set(mcp.savedDraft?.groups ?? []), [mcp.savedDraft]);
  const mcpChanges = useMemo(() => {
    if (!mcp.dirty || !mcp.draft || !mcp.savedDraft) return [];
    const list: string[] = [];
    if (mcp.draft.enabled !== mcp.savedDraft.enabled) {
      list.push(`${t('settings.int.mcpEnableSwitch')}: ${mcp.savedDraft.enabled ? t('settings.ux.on') : t('settings.ux.off')} → ${mcp.draft.enabled ? t('settings.ux.on') : t('settings.ux.off')}`);
    }
    if (mcp.draft.allowSending !== mcp.savedDraft.allowSending) {
      list.push(`${t('settings.int.mcpAllowSendSwitch')}: ${mcp.savedDraft.allowSending ? t('settings.ux.on') : t('settings.ux.off')} → ${mcp.draft.allowSending ? t('settings.ux.on') : t('settings.ux.off')}`);
    }
    const curSet = new Set(mcp.draft.groups);
    const added = mcp.draft.groups.filter(g => !savedGroupSet.has(g)).length;
    const removed = mcp.savedDraft.groups.filter(g => !curSet.has(g)).length;
    if (added > 0 || removed > 0) list.push(t('settings.ux.mcpToolsDiff', { added, removed }));
    return list;
  }, [mcp.dirty, mcp.draft, mcp.savedDraft, savedGroupSet, t]);
  const createTokenMutation = useAppMutation({
    mutationFn: () => createMcpToken({ name: tokenName.trim(), read_only: tokenReadOnly }),
    invalidate: [queryKeys.mcp.tokens], fieldErrors: tokenErrs, successToast: t('settings.int.mcpTokenCreatedToast'),
    onSuccess: res => { setCreateModalOpen(false); setTokenName(''); setTokenReadOnly(true); setFreshToken(res.token); },
  });
  const resetStatsMutation = useAppMutation({
    mutationFn: () => resetMcpStats(), invalidate: [queryKeys.mcp.stats], successToast: t('settings.int.mcpStatsResetToast'),
    onSuccess: () => { setStatsGroupFilter(''); setStatsSearch(''); },
  });

  const toggleGroup = (g: string, checked: boolean) => patchMcp({ groups: checked ? Array.from(new Set([...groups, g])) : groups.filter(x => x !== g) });
  const applyPreset = (preset: readonly string[]) => { const allowed = new Set(availableGroups); patchMcp({ groups: preset.filter(g => allowed.has(g)) }); };
  const handleRevoke = (id: string, name: string) =>
    askConfirm({ title: t('settings.int.revokeTitle'), description: t('settings.int.revokeConfirm', { name }), danger: true }, async () => {
      setRevokingId(id);
      try { await revokeMcpToken(id); toast.success(t('settings.int.tokenRevokedToast')); void qc.invalidateQueries({ queryKey: queryKeys.mcp.tokens }); }
      catch (err) { toast.error(getErrorMessage(err)); }
      finally { setRevokingId(null); }
    });

  const hasToolCounts = groupDetailMap.size > 0;
  const closeFreshToken = () => { setFreshToken(null); setCopiedKey(null); };
  const kpiTiles = [
    { label: t('settings.int.mcpStatsTotalCalls'), value: statsSummary.total_calls.toLocaleString(), subCls: 'truncate', sub: statsSummary.last_called_at ? t('settings.int.mcpStatsLastCalledAt', { time: formatDateTime(statsSummary.last_called_at) }) : t('settings.int.mcpStatsNoCallsYet') },
    { label: t('settings.int.mcpStatsSuccessCalls'), value: statsSummary.success_calls.toLocaleString(), valCls: 'text-success', sub: successRate !== null ? t('settings.int.mcpStatsSuccessRate', { rate: successRate }) : '—' },
    { label: t('settings.int.mcpStatsErrorCalls'), value: statsSummary.error_calls.toLocaleString(), valCls: statsSummary.error_calls > 0 ? 'text-danger' : 'text-ink', sub: errorRate !== null ? t('settings.int.mcpStatsErrorRate', { rate: errorRate }) : '—' },
    { label: t('settings.int.mcpStatsActiveTools'), value: statsSummary.active_tools.toLocaleString(), sub: t('settings.int.mcpStatsActiveGroups', { count: statsQuery.data?.groups.length ?? 0 }) },
  ];

  return (
    <div className="space-y-6">
      <SettingsCard
        title={t('settings.int.mcpTitle')} description={t('settings.int.mcpDesc')}
        dirty={mcp.dirty} dirtyLabel={t('settings.int.mcpUnsavedBadge')}
        saving={saveMutation.isPending} savedAt={mcpSaved.savedAt} justSaved={mcpSaved.justSaved}
        badges={mcpQuery.data ? <Badge size="sm" tone={mcpQuery.data.enabled ? 'success' : 'neutral'} dot>{mcpQuery.data.enabled ? t('settings.int.mcpStatusEnabled') : t('settings.int.mcpStatusDisabled')}</Badge> : undefined}
        actions={
          <SaveActions
            dirty={mcp.dirty}
            onDiscard={() => { mcp.reset(); toast.info(t('settings.ux.discardDone')); }}
            disabled={!mcpQuery.data || mcpQuery.isError || !mcp.dirty}
            loading={saveMutation.isPending}
            saveLabel={t('settings.int.saveMcp')}
            onSave={() => saveMutation.mutate()}
          />
        }
        contentClassName="space-y-5"
      >
        <QueryBody
          isLoading={mcpQuery.isLoading} isError={mcpQuery.isError} error={mcpQuery.error} errorTitle={t('settings.int.mcpLoadFailed')} onRetry={() => void mcpQuery.refetch()}
          skeleton={<div className="space-y-3"><Skeleton className="h-10 w-full" /><Skeleton className="h-16 w-full" /><Skeleton className="h-32 w-full" /></div>}
        >
          <SettingsChangeBar dirty={mcp.dirty} changes={mcpChanges} />
          <div className="grid gap-4 sm:grid-cols-2">
            <SwitchBox checked={enabled} onCheckedChange={v => patchMcp({ enabled: v })} label={t('settings.int.mcpEnableSwitch')} hint={t('settings.int.mcpEnableHint')} />
            <SwitchBox
              checked={allowSending} label={t('settings.int.mcpAllowSendSwitch')} hint={t('settings.int.mcpAllowSendHint')}
              onCheckedChange={checked => {
                if (!checked) { patchMcp({ allowSending: false }); return; }
                askConfirm({ title: t('settings.int.mcpAllowSendConfirmTitle'), description: t('settings.int.mcpAllowSendConfirmDesc'), confirmLabel: t('common.confirm'), danger: true }, () => patchMcp({ allowSending: true }));
              }}
            />
          </div>
          {allowSending && <Alert tone="warning">{t('settings.int.mcpAllowSendWarn')}</Alert>}
          {!enabled && groups.length > 0 && <Alert tone="info">{t('settings.int.mcpDisabledWithGroupsHint')}</Alert>}

          <div className="rounded-lg border border-border bg-surface-muted/40 p-3.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-semibold text-ink">{t('settings.int.mcpEndpointLabel')}</span>
              <div className="flex items-center gap-1.5">
                <Button size="xs" variant={compactSnippet ? 'secondary' : 'ghost'} onClick={() => setCompactSnippet(true)}>{t('settings.int.mcpModeCompact')}</Button>
                <Button size="xs" variant={compactSnippet ? 'ghost' : 'secondary'} onClick={() => setCompactSnippet(false)}>{t('settings.int.mcpModeStandard')}</Button>
                <CopyButton copied={copiedKey === 'endpoint'} label={t('common.copy')} onClick={() => void copy(endpoint, t('settings.int.mcpEndpointCopied'), 'endpoint')} />
              </div>
            </div>
            <code className="mt-1.5 block break-all rounded-md border border-border/70 bg-surface px-2.5 py-1.5 font-mono text-xs text-ink">{endpoint}</code>
            <p className="mt-1.5 text-xs text-ink-muted">{compactSnippet ? t('settings.int.mcpEndpointCompactHint') : t('settings.int.mcpEndpointHint')}</p>
          </div>

          <div className="space-y-3 border-t border-border pt-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-semibold text-ink">
                {hasToolCounts
                  ? t('settings.int.mcpGroupsSummary', { selected: groups.length, total: availableGroups.length, tools: selectedToolsCount })
                  : t('settings.int.mcpGroupsHeader', { selected: groups.length, total: availableGroups.length })}
              </span>
              <div className="flex flex-wrap items-center gap-1.5">
                <Button size="xs" variant="secondary" onClick={() => applyPreset(MONITOR_PRESET)}>{t('settings.int.mcpPresetMonitor')}</Button>
                <Button size="xs" variant="secondary" onClick={() => applyPreset(AUTHOR_PRESET)}>{t('settings.int.mcpPresetAuthor')}</Button>
                <Button size="xs" variant="secondary" onClick={() => applyPreset(DRILL_PRESET)}>{t('settings.int.mcpPresetDrill')}</Button>
                <Button size="xs" variant="ghost" onClick={() => patchMcp({ groups: [...availableGroups] })}>{t('settings.int.selectAll')}</Button>
                <Button size="xs" variant="ghost" onClick={() => patchMcp({ groups: [] })}>{t('settings.int.clearAll')}</Button>
              </div>
            </div>
            {!compactSnippet && hasToolCounts && selectedToolsCount > TOOL_CONTEXT_WARN_THRESHOLD && (
              <Alert tone="info">{t('settings.int.mcpGroupsContextHint', { limit: TOOL_CONTEXT_WARN_THRESHOLD })}</Alert>
            )}
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
              {availableGroups.map(g => {
                const detail = groupDetailMap.get(g), groupCalls = groupCallMap.get(g) ?? 0, checked = groups.includes(g);
                const changed = Boolean(mcp.savedDraft && checked !== savedGroupSet.has(g));
                const rwMeta = detail ? t('settings.int.mcpGroupReadWriteMeta', { read: detail.read_count, write: detail.write_count }) : null;
                return (
                  <div key={g} className={`flex items-center justify-between gap-2 rounded-lg border px-3 py-2 transition-colors ${changed ? 'border-warning-border bg-warning-soft/25' : checked ? 'border-brand/40 bg-brand-soft/30' : 'border-border bg-surface-muted/25'}`}>
                    <div className="min-w-0 flex-1"><Checkbox checked={checked} onCheckedChange={val => toggleGroup(g, val)} label={groupLabel(g)} /></div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      {changed && <Badge size="sm" tone="warning">{t('settings.ux.modifiedTag')}</Badge>}
                      {groupCalls > 0 && <Badge size="sm" tone="brand">{t('settings.int.mcpGroupCallBadge', { count: groupCalls })}</Badge>}
                      {rwMeta && <span className="shrink-0 font-mono text-[11px] text-ink-muted tnum" title={rwMeta}>{rwMeta}</span>}
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        </QueryBody>
      </SettingsCard>

      <SettingsCard
        title={t('settings.int.mcpStatsTitle')} description={t('settings.int.mcpStatsDesc')} rawBody
        actions={
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            <Button size="xs" variant="secondary" disabled={statsQuery.isFetching} onClick={() => void statsQuery.refetch()}>
              <RefreshCw className={`h-3.5 w-3.5 ${statsQuery.isFetching ? 'animate-spin' : ''}`} />{t('settings.int.mcpStatsRefresh')}
            </Button>
            <Button
              size="xs" variant="ghost" disabled={statsSummary.total_calls === 0 || resetStatsMutation.isPending} loading={resetStatsMutation.isPending}
              onClick={() => askConfirm({ title: t('settings.int.mcpStatsResetTitle'), description: t('settings.int.mcpStatsResetConfirm'), confirmLabel: t('settings.int.mcpStatsResetBtn'), danger: true }, () => resetStatsMutation.mutate())}
            >
              <RotateCcw className="h-3.5 w-3.5" />{t('settings.int.mcpStatsResetBtn')}
            </Button>
          </div>
        }
      >
        {statsQuery.isError ? (
          <CardContent><LoadErrorAlert error={statsQuery.error} title={t('settings.int.mcpStatsLoadFailed')} onRetry={() => void statsQuery.refetch()} /></CardContent>
        ) : (
          <>
            <CardContent className="space-y-4">
              {statsQuery.isLoading ? (
                <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">{Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-20 w-full" />)}</div>
              ) : (
                <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
                  {kpiTiles.map(tile => (
                    <MetricTile key={tile.label} label={tile.label} value={tile.value} sub={tile.sub} className="bg-surface-muted/30 p-3.5" labelClassName="text-xs" valueClassName={`text-xl ${tile.valCls ?? ''}`} subClassName={tile.subCls} />
                  ))}
                </div>
              )}
              {allToolStats.length > 0 && (
                <div className="flex flex-wrap items-center gap-2 border-t border-border pt-4">
                  <div className="w-48 shrink-0">
                    <Select size="sm" value={statsGroupFilter} onValueChange={setStatsGroupFilter} options={statsGroupOptions} allowEmpty emptyLabel={t('settings.int.mcpStatsAllGroups')} ariaLabel={t('settings.int.mcpStatsGroupFilterAria')} />
                  </div>
                  <div className="min-w-[180px] flex-1 sm:max-w-xs">
                    <SearchInput value={statsSearch} onChange={setStatsSearch} placeholder={t('settings.int.mcpStatsSearchPlaceholder')} />
                  </div>
                  <span className="ml-auto text-xs text-ink-muted tnum">{t('settings.int.mcpStatsFilteredCount', { shown: filteredToolStats.length, total: allToolStats.length })}</span>
                </div>
              )}
            </CardContent>

            <DataTable
              data={filteredToolStats} rowKey={row => row.tool_name} loading={statsQuery.isLoading}
              emptyState={(statsGroupFilter !== '' || statsSearch.trim() !== '') && allToolStats.length > 0 ? (
                <EmptyState icon={<BarChart3 className="h-5 w-5" />} title={t('settings.int.mcpStatsNoMatchTitle')} action={<Button size="xs" variant="secondary" onClick={() => { setStatsGroupFilter(''); setStatsSearch(''); }}>{t('settings.int.mcpStatsClearFilters')}</Button>} className="py-8" />
              ) : (
                <EmptyState icon={<BarChart3 className="h-5 w-5" />} title={t('settings.int.mcpStatsEmptyTitle')} description={t('settings.int.mcpStatsEmptyDesc')} className="py-8" />
              )}
              columns={[
                { accessorKey: 'tool_name', header: t('settings.int.mcpStatsColTool'), cell: ({ row }) => <code className="font-mono text-xs font-medium text-ink">{row.original.tool_name}</code> },
                { accessorKey: 'group', header: t('settings.int.mcpStatsColGroup'), cell: ({ row }) => <Badge size="sm" tone="neutral">{groupLabel(row.original.group)}</Badge> },
                {
                  accessorKey: 'call_count', header: t('settings.int.mcpStatsColCalls'),
                  cell: ({ row }) => (
                    <div className="flex items-center gap-2.5">
                      <span className="min-w-[2.5rem] font-mono text-xs font-semibold text-ink tnum">{row.original.call_count.toLocaleString()}</span>
                      <div className="hidden h-1.5 w-20 overflow-hidden rounded-full bg-surface-muted sm:block">
                        <div className="h-full rounded-full bg-brand" style={{ width: `${Math.max(6, Math.round((row.original.call_count / maxToolCalls) * 100))}%` }} />
                      </div>
                    </div>
                  ),
                },
                {
                  accessorKey: 'success_count', header: t('settings.int.mcpStatsColOutcome'),
                  cell: ({ row }) => (
                    <span className="font-mono text-xs tnum">
                      <span className="text-success">{row.original.success_count.toLocaleString()}</span>
                      <span className="mx-1 text-ink-muted">/</span>
                      <span className={row.original.error_count > 0 ? 'font-medium text-danger' : 'text-ink-muted'}>{row.original.error_count.toLocaleString()}</span>
                    </span>
                  ),
                },
                { accessorKey: 'avg_duration_ms', header: t('settings.int.mcpStatsColAvgLatency'), cell: ({ row }) => <span className="font-mono text-xs text-ink-muted tnum">{row.original.avg_duration_ms} ms</span> },
                { accessorKey: 'last_called_at', header: t('settings.int.mcpStatsColLastCalled'), cell: ({ row }) => <span className="font-mono text-xs text-ink-muted tnum">{row.original.last_called_at ? formatDateTime(row.original.last_called_at) : '—'}</span> },
              ]}
            />
          </>
        )}
      </SettingsCard>

      <SettingsCard
        title={t('settings.int.mcpTokensTitle')} description={t('settings.int.mcpTokensDesc')} rawBody
        actions={
          <Button size="sm" variant="primary" onClick={() => { tokenErrs.clearAll(); setTokenName(''); setTokenReadOnly(true); setCreateModalOpen(true); }}>
            <Plus className="h-3.5 w-3.5" />{t('settings.int.createTokenBtn')}
          </Button>
        }
      >
        {tokensQuery.isError ? (
          <CardContent><LoadErrorAlert error={tokensQuery.error} title={t('settings.int.mcpTokensLoadFailed')} onRetry={() => void tokensQuery.refetch()} /></CardContent>
        ) : (
          <DataTable
            data={tokensQuery.data?.data ?? []} rowKey={tk => tk.id} loading={tokensQuery.isLoading} error={tokensQuery.error} onRetry={() => void tokensQuery.refetch()}
            emptyState={<EmptyState icon={<KeyRound className="h-5 w-5" />} title={t('settings.int.emptyTokens')} className="py-8" />}
            columns={[
              {
                accessorKey: 'name', header: t('settings.int.colTokenName'),
                cell: ({ row }) => <div className="min-w-0"><div className="truncate font-medium text-ink">{row.original.name}</div><div className="font-mono text-[11px] text-ink-muted">#{row.original.id.slice(0, 8)}</div></div>,
              },
              { accessorKey: 'read_only', header: t('settings.int.colPermission'), cell: ({ row }) => <Badge size="sm" tone={row.original.read_only ? 'info' : 'warning'}>{row.original.read_only ? t('settings.int.permReadOnly') : t('settings.int.permReadWrite')}</Badge> },
              { accessorKey: 'revoked_at', header: t('common.status'), cell: ({ row }) => <Badge size="sm" tone={row.original.revoked_at ? 'neutral' : 'success'} dot>{row.original.revoked_at ? t('settings.int.statusRevoked') : t('settings.int.statusActive')}</Badge> },
              {
                id: 'call_count', header: t('settings.int.colCallCount'),
                cell: ({ row }) => {
                  const stat = tokenCallMap.get(row.original.id), calls = stat?.call_count ?? 0, errs = stat?.error_count ?? 0;
                  return (
                    <div className="flex items-center gap-1.5 font-mono text-xs tnum">
                      <span className={calls > 0 ? 'font-medium text-ink' : 'text-ink-muted'}>{calls.toLocaleString()}</span>
                      {errs > 0 && <Badge size="sm" tone="danger">{t('settings.int.mcpStatsErrorTag', { count: errs })}</Badge>}
                    </div>
                  );
                },
              },
              { accessorKey: 'created_at', header: t('settings.int.colCreatedAt'), cell: ({ row }) => <span className="font-mono text-xs text-ink-muted tnum">{formatDateTime(row.original.created_at)}</span> },
              { accessorKey: 'last_used_at', header: t('settings.int.colLastUsed'), cell: ({ row }) => <span className="font-mono text-xs text-ink-muted tnum">{row.original.last_used_at ? formatDateTime(row.original.last_used_at) : t('settings.int.neverUsed')}</span> },
              {
                id: 'actions', header: t('common.actions'),
                cell: ({ row }) => (
                  <div className="flex items-center justify-end gap-1">
                    <Button size="iconSm" variant="ghost" title={t('settings.int.viewTokenAudit')} aria-label={t('settings.int.viewTokenAudit')} onClick={() => void navigate(`/audit?q=${encodeURIComponent(`mcp:${row.original.name}#${row.original.id.slice(0, 8)}`)}`)}>
                      <ScrollText className="h-3.5 w-3.5 text-ink-muted" />
                    </Button>
                    {!row.original.revoked_at && (
                      <IconButton label={t('settings.int.revokeTitle')} loading={revokingId === row.original.id} disabled={revokingId !== null} onClick={() => handleRevoke(row.original.id, row.original.name)}>
                        <Trash2 className="h-3.5 w-3.5 text-danger" />
                      </IconButton>
                    )}
                  </div>
                ),
              },
            ]}
          />
        )}

        <CardContent className="border-t border-border pt-4">
          <DisclosurePanel
            icon={<Terminal className="h-3.5 w-3.5" />}
            title={t('settings.int.mcpSnippetTitle')}
            summary={t('settings.ux.mcpSnippetSummary')}
            headerAction={<CopyButton copied={copiedKey === 'placeholder'} label={t('settings.int.mcpCopySnippetBtn')} onClick={() => void copy(placeholderSnippet, t('settings.int.mcpSnippetCopied'), 'placeholder')} />}
          >
            <p className="text-xs text-ink-muted">{t('settings.int.mcpSnippetDesc')}</p>
            <pre className="mt-2.5 overflow-x-auto rounded-md border border-border/70 bg-surface p-3 font-mono text-[11px] leading-relaxed text-ink">{placeholderSnippet}</pre>
          </DisclosurePanel>
        </CardContent>
      </SettingsCard>

      <Modal
        open={createModalOpen} onOpenChange={setCreateModalOpen} title={t('settings.int.newTokenTitle')}
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => setCreateModalOpen(false)}>{t('common.cancel')}</Button>
            <Button variant="primary" size="sm" disabled={!tokenName.trim()} loading={createTokenMutation.isPending} onClick={() => createTokenMutation.mutate()}>{t('settings.int.generateBtn')}</Button>
          </>
        }
      >
        <form className="space-y-4" onSubmit={e => { e.preventDefault(); if (tokenName.trim() && !createTokenMutation.isPending) createTokenMutation.mutate(); }}>
          <TextField label={t('settings.int.tokenPurposeLabel')} required error={tokenErrs.errors.name} value={tokenName} maxLength={64} autoFocus onChange={v => { setTokenName(v); tokenErrs.clearField('name'); }} placeholder={t('settings.int.tokenPurposePlaceholder')} />
          <SwitchBox className="p-3" checked={tokenReadOnly} onCheckedChange={setTokenReadOnly} label={t('settings.int.readOnlySwitch')} hint={t('settings.int.readOnlyHint')} />
        </form>
      </Modal>

      <Modal
        open={freshToken !== null} onOpenChange={open => { if (!open) closeFreshToken(); }} dismissible={false} size="lg" title={t('settings.int.copyTokenTitle')}
        footer={<Button variant="primary" size="sm" onClick={closeFreshToken}>{t('settings.int.savedAndClose')}</Button>}
      >
        {freshToken && (
          <div className="space-y-4">
            <Alert tone="warning" title={t('settings.int.onceAlertTitle')}>{t('settings.int.onceAlertBody')}</Alert>
            <div className="flex items-center gap-2 rounded-lg border border-border bg-surface-muted p-3">
              <code className="flex-1 cursor-text select-all break-all font-mono text-xs text-ink">{freshToken}</code>
              <CopyButton copied={copiedKey === 'token'} label={t('common.copy')} onClick={() => void copy(freshToken, t('settings.int.tokenCopiedToast'), 'token')} />
            </div>
            <div className="space-y-2 rounded-lg border border-border bg-surface-muted/40 p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs text-ink-secondary">{t('settings.int.mcpSnippetDesc')}</span>
                <CopyButton copied={copiedKey === 'snippet'} variant="soft" label={t('settings.int.mcpCopyReadySnippetBtn')} onClick={() => void copy(buildClientSnippet(endpoint, freshToken), t('settings.int.mcpSnippetCopied'), 'snippet')} />
              </div>
              <pre className="max-h-48 overflow-auto overscroll-contain select-all rounded-md border border-border/70 bg-surface p-2.5 font-mono text-[11px] leading-relaxed text-ink">{buildClientSnippet(endpoint, freshToken)}</pre>
            </div>
          </div>
        )}
      </Modal>
    </div>
  );
}
