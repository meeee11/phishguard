import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import type { ColumnDef } from '@tanstack/react-table';
import {
  ArrowRight, CheckCircle2, ChevronDown, ChevronUp, Circle, Cpu, Hammer, KeyRound,
  Layers, Package, Pencil, Plus, Radio, RefreshCw, ShieldCheck, Sparkles, Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  ActionMenu, Alert, Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle,
  CopyButton, DataSurface, DataTable, DisclosurePanel, EmptyState, Field, Input, NumberInput,
  Pagination, SearchInput, Segmented, Select, StatCard, useConfirm,
} from '@/design-system';
import { triggerBlobDownload } from '@/api/client';
import {
  buildArtifact, checkBuild, createAgentProfile, createDeliveryProfile,
  deleteKeyringKey, deleteRecipe, rotateKeyring,
  type AgentProfile, type AgentProfileConfig, type BuildArtifactMeta, type BuildRecipe,
  type DeliveryProfile, type DeliveryProfileConfig, type KeyringResponse,
} from '@/api/builder';
import type { BeaconListener } from '@/api/beacon';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatNumber } from '@/lib/format';
import { prettyJson } from './builderShared';

const TTL_PRESETS = [
  { key: 'never', sec: 0, labelKey: 'builder.build.ttlNever' },
  { key: '24h', sec: 86_400, labelKey: 'builder.build.ttl24h' },
  { key: '7d', sec: 604_800, labelKey: 'builder.build.ttl7d' },
  { key: '30d', sec: 2_592_000, labelKey: 'builder.build.ttl30d' },
] as const;

interface BuilderWorkbenchTabProps {
  recipes: BuildRecipe[];
  agents: AgentProfile[];
  deliveries: DeliveryProfile[];
  listeners: BeaconListener[];
  keyring?: KeyringResponse;
  defaults?: { agent_profile: AgentProfileConfig; delivery_profile: DeliveryProfileConfig };
  loadingRecipes: boolean;
  fetchingRecipes: boolean;
  searchQuery: string;
  onSearchQueryChange: (q: string) => void;
  selectedRecipeId: string;
  onSelectRecipeId: (id: string) => void;
  onOpenRecipeModal: (recipe?: BuildRecipe) => void;
  onOpenWizard: () => void;
  onJumpTab: (tab: 'agents' | 'deliveries') => void;
  onRefresh: () => void;
  onRefreshKeyring: () => void;
  onError: (msg: string) => void;
}

export function BuilderWorkbenchTab({
  recipes, agents, deliveries, listeners, keyring, defaults,
  loadingRecipes, fetchingRecipes, searchQuery, onSearchQueryChange,
  selectedRecipeId, onSelectRecipeId, onOpenRecipeModal, onOpenWizard, onJumpTab,
  onRefresh, onRefreshKeyring, onError,
}: BuilderWorkbenchTabProps) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const navigate = useNavigate();

  const [archFilter, setArchFilter] = useState<'all' | 'x64' | 'x86'>('all');
  const [recipePage, setRecipePage] = useState(1);
  const recipePageSize = 10;
  const [targetLabel, setTargetLabel] = useState('test');
  const [expiresInSec, setExpiresInSec] = useState(0);
  const [customTtl, setCustomTtl] = useState(false);
  const [buildCheck, setBuildCheck] = useState<{ ok: boolean; text: string } | null>(null);
  const [buildResult, setBuildResult] = useState<BuildArtifactMeta | null>(null);
  const [keyringOpen, setKeyringOpen] = useState(false);
  const [onboardingCollapsed, setOnboardingCollapsed] = useState(false);
  const [busy, setBusy] = useState('');

  const errText = (e: unknown) => (e instanceof Error ? e.message : t('builder.opFailed'));

  const agentMap = useMemo(() => new Map(agents.map(a => [a.id, a])), [agents]);
  const deliveryMap = useMemo(() => new Map(deliveries.map(d => [d.id, d])), [deliveries]);
  const listenerMap = useMemo(() => new Map(listeners.map(l => [l.id, l])), [listeners]);

  const runningListeners = useMemo(() => listeners.filter(l => l.status === 'running').length, [listeners]);
  const selectedRecipe = useMemo(() => recipes.find(r => r.id === selectedRecipeId) ?? null, [recipes, selectedRecipeId]);

  const filteredRecipes = useMemo(() => {
    const needle = searchQuery.trim().toLowerCase();
    return recipes.filter(r => {
      if (archFilter !== 'all' && (r.arch || 'x64') !== archFilter) return false;
      if (!needle) return true;
      return r.name.toLowerCase().includes(needle)
        || r.output_name.toLowerCase().includes(needle)
        || r.description.toLowerCase().includes(needle);
    });
  }, [recipes, searchQuery, archFilter]);

  const pagedRecipes = useMemo(() => {
    const start = (recipePage - 1) * recipePageSize;
    return filteredRecipes.slice(start, start + recipePageSize);
  }, [filteredRecipes, recipePage]);

  const recipeOptions = useMemo(
    () => recipes.map(r => ({
      value: r.id,
      label: r.name,
      description: `${r.arch || 'x64'} · ${r.output_name || 'agent.exe'} · r${r.revision}`,
    })),
    [recipes],
  );

  // Onboarding readiness
  const step1Done = agents.length > 0;
  const step2Done = deliveries.length > 0;
  const step3Done = recipes.length > 0;
  const doneSteps = Number(step1Done) + Number(step2Done) + Number(step3Done);
  const showOnboarding = doneSteps < 3;

  const initSampleProfiles = async () => {
    if (!defaults) return;
    setBusy('init-defaults');
    onError('');
    try {
      if (!step1Done) {
        await createAgentProfile({
          name: 'Default Agent',
          description: t('builder.onboarding.step1Desc'),
          config: defaults.agent_profile,
        });
      }
      if (!step2Done) {
        await createDeliveryProfile({
          name: 'Default Delivery',
          description: t('builder.onboarding.step2Desc'),
          config: defaults.delivery_profile,
        });
      }
      toast.success(t('builder.onboarding.initDone'));
      onRefresh();
    } catch (e) {
      onError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const handleDeleteRecipe = async (r: BuildRecipe) => {
    const ok = await confirm({
      title: t('builder.recipe.deleteTitle'),
      description: t('builder.recipe.deleteConfirm', { name: r.name }),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`del-recipe:${r.id}`);
    onError('');
    try {
      await deleteRecipe(r.id);
      if (selectedRecipeId === r.id) onSelectRecipeId('');
      toast.success(t('builder.recipe.deleted'));
      onRefresh();
    } catch (e) {
      onError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const handleBuild = async () => {
    if (!selectedRecipeId) {
      onError(t('builder.build.recipeRequired'));
      return;
    }
    setBusy('build');
    onError('');
    setBuildResult(null);
    try {
      const res = await buildArtifact({
        recipe_id: selectedRecipeId,
        target_label: targetLabel.trim() || 'test',
        source: 'manual',
        expires_in_sec: expiresInSec > 0 ? expiresInSec : 0,
      });
      setBuildResult(res);
      toast.success(t('builder.build.success', { filename: res.filename, payloadId: res.payloadId }));
      triggerBlobDownload(res.blob, res.filename);
      onRefresh();
    } catch (e) {
      onError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const handleCheck = async () => {
    if (!selectedRecipeId) {
      onError(t('builder.build.recipeRequired'));
      return;
    }
    setBusy('check');
    onError('');
    setBuildCheck(null);
    try {
      const res = await checkBuild({
        recipe_id: selectedRecipeId,
        target_label: targetLabel.trim() || 'test',
      });
      setBuildCheck({
        ok: res.ok,
        text: res.ok
          ? t('builder.build.checkPassed', { host: res.callback_host ?? '', port: res.callback_port ?? 0, arch: res.arch ?? '', keyId: res.key_id ?? '' })
          : t('builder.build.checkFailed', { error: res.error ?? '' }),
      });
    } catch (e) {
      onError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const handleRotateKey = async () => {
    const ok = await confirm({
      title: t('builder.keyring.rotateTitle'),
      description: t('builder.keyring.rotateConfirm'),
      confirmLabel: t('builder.keyring.rotate'),
    });
    if (!ok) return;
    setBusy('rotate-key');
    onError('');
    try {
      const res = await rotateKeyring();
      toast.success(t('builder.keyring.rotated', { keyId: res.active_key_id }));
      onRefreshKeyring();
    } catch (e) {
      onError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const handleDeleteKey = async (keyId: string) => {
    const ok = await confirm({
      title: t('builder.keyring.deleteTitle'),
      description: t('builder.keyring.deleteConfirm', { keyId }),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`del-key:${keyId}`);
    onError('');
    try {
      await deleteKeyringKey(keyId);
      toast.success(t('builder.keyring.deleted', { keyId }));
      onRefreshKeyring();
    } catch (e) {
      onError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const columns = useMemo<ColumnDef<BuildRecipe, unknown>[]>(() => [
    {
      accessorKey: 'name',
      header: t('builder.recipe.colName'),
      cell: ({ row: { original: r } }) => {
        const active = r.id === selectedRecipeId;
        return (
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <span className={cn('truncate font-medium', active ? 'text-brand-ink' : 'text-ink')}>{r.name}</span>
              <Badge size="sm" tone={active ? 'brand' : 'neutral'}>r{r.revision}</Badge>
            </div>
            <div className="mt-0.5 flex items-center gap-1.5 text-[11px] text-ink-muted">
              <code className="font-mono text-ink-secondary">{r.output_name || 'agent.exe'}</code>
              {r.description && <span className="truncate">· {r.description}</span>}
            </div>
          </div>
        );
      },
    },
    {
      id: 'composition',
      header: t('builder.recipe.colComposition'),
      enableSorting: false,
      cell: ({ row: { original: r } }) => {
        const agent = agentMap.get(r.agent_profile_id);
        const delivery = deliveryMap.get(r.delivery_profile_id);
        return (
          <div className="flex flex-wrap items-center gap-1 text-[11px]">
            <Badge size="sm" tone="info">{agent?.name ?? r.agent_profile_id.slice(0, 8)}</Badge>
            <ArrowRight className="h-3 w-3 shrink-0 text-ink-muted" aria-hidden />
            <Badge size="sm" tone="neutral">{delivery?.name ?? r.delivery_profile_id.slice(0, 8)}</Badge>
          </div>
        );
      },
    },
    {
      id: 'callback',
      header: t('builder.recipe.colCallback'),
      enableSorting: false,
      cell: ({ row: { original: r } }) => {
        const lis = r.listener_id ? listenerMap.get(r.listener_id) : undefined;
        const host = r.callback_host || lis?.callback_host || lis?.bind_addr || '';
        const port = r.callback_port || lis?.port || 0;
        return (
          <div className="min-w-0">
            <div className="truncate text-xs font-medium text-ink">
              {lis ? lis.name : t('builder.recipe.overrideOnly')}
            </div>
            {(host || port > 0) && (
              <div className="truncate font-mono text-[11px] text-ink-muted">
                {host || '—'}{port > 0 ? `:${port}` : ''}
              </div>
            )}
          </div>
        );
      },
    },
    {
      accessorKey: 'arch',
      header: t('builder.recipe.colArch'),
      cell: ({ row: { original: r } }) => (
        <Badge size="sm" tone="neutral">{r.arch || 'x64'}</Badge>
      ),
    },
    {
      id: 'actions',
      header: t('common.actions'),
      enableSorting: false,
      cell: ({ row: { original: r } }) => {
        const active = r.id === selectedRecipeId;
        return (
          <div className="flex items-center justify-end gap-1" onClick={e => e.stopPropagation()}>
            <Button
              size="xs"
              variant={active ? 'soft' : 'secondary'}
              onClick={() => { onSelectRecipeId(r.id); setBuildCheck(null); }}
            >
              {active ? t('builder.recipe.selectedForBuild') : t('builder.recipe.useForBuild')}
            </Button>
            <ActionMenu
              items={[
                { label: t('common.edit'), icon: <Pencil className="h-3.5 w-3.5" />, onSelect: () => onOpenRecipeModal(r) },
                {
                  label: t('common.delete'),
                  icon: <Trash2 className="h-3.5 w-3.5" />,
                  tone: 'danger',
                  separatorBefore: true,
                  onSelect: () => void handleDeleteRecipe(r),
                },
              ]}
            />
          </div>
        );
      },
    },
  // eslint-disable-next-line react-hooks/exhaustive-deps
  ], [agentMap, deliveryMap, listenerMap, selectedRecipeId, t]);

  const activeKeyId = keyring?.active_key_id || '';
  const keyCount = keyring?.keys?.length ?? 0;

  return (
    <div className="space-y-5">
      {/* Grouped KPI Strip */}
      <section className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-border bg-border shadow-card @4xl/page:grid-cols-4">
        <StatCard
          grouped
          label={t('builder.kpi.recipes')}
          value={formatNumber(recipes.length)}
          sub={t('builder.kpi.recipesSub', { agents: agents.length, deliveries: deliveries.length })}
          icon={<Layers className="size-4" />}
          tone="brand"
        />
        <StatCard
          grouped
          label={t('builder.kpi.profiles')}
          value={formatNumber(agents.length + deliveries.length)}
          sub={t('builder.kpi.profilesSub')}
          icon={<Package className="size-4" />}
          tone="info"
          onClick={() => onJumpTab('agents')}
        />
        <StatCard
          grouped
          label={t('builder.kpi.listeners')}
          value={<span>{formatNumber(runningListeners)}<span className="text-base font-normal text-ink-muted"> / {formatNumber(listeners.length)}</span></span>}
          sub={t('builder.kpi.listenersSub', { running: runningListeners, total: listeners.length })}
          icon={<Radio className="size-4" />}
          tone={runningListeners > 0 ? 'success' : 'neutral'}
          onClick={() => void navigate('/beacon')}
        />
        <StatCard
          grouped
          label={t('builder.kpi.activeKey')}
          value={<span className="font-mono text-lg">{activeKeyId ? activeKeyId.slice(0, 10) : '—'}</span>}
          sub={t('builder.kpi.activeKeySub', { count: keyCount })}
          icon={<KeyRound className="size-4" />}
          tone="warning"
          onClick={() => setKeyringOpen(true)}
        />
      </section>

      {/* Guided 3-step Setup Card (shown until first recipe exists) */}
      {showOnboarding && (
        <Card>
          <div aria-hidden className="h-1 w-full bg-surface-muted">
            <div className="h-full bg-brand transition-[width] duration-300" style={{ width: `${(doneSteps / 3) * 100}%` }} />
          </div>
          <div className={cn('flex flex-wrap items-center justify-between gap-3 px-5 py-4', !onboardingCollapsed && 'border-b border-border')}>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-sm font-semibold text-ink">{t('builder.onboarding.title')}</h2>
                <Badge size="sm" tone="brand">{t('builder.onboarding.progress', { done: doneSteps, total: 3 })}</Badge>
              </div>
              <p className="mt-1 text-xs text-ink-muted">{t('builder.onboarding.subtitle')}</p>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {(!step1Done || !step2Done) && defaults && (
                <Button size="sm" variant="secondary" loading={busy === 'init-defaults'} onClick={() => void initSampleProfiles()}>
                  {t('builder.onboarding.initDefaults')}
                </Button>
              )}
              <Button size="sm" variant="primary" onClick={onOpenWizard}>
                <Sparkles className="h-3.5 w-3.5" />
                {t('builder.wizard.openBtn')}
              </Button>
              <Button size="xs" variant="ghost" onClick={() => setOnboardingCollapsed(c => !c)}>
                {onboardingCollapsed ? t('common.expand') : t('common.collapse')}
                {onboardingCollapsed ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronUp className="h-3.5 w-3.5" />}
              </Button>
            </div>
          </div>
          {!onboardingCollapsed && (
          <div className="grid gap-3 p-4 md:grid-cols-3">
            {[
              {
                num: '01',
                title: t('builder.onboarding.step1'),
                desc: t('builder.onboarding.step1Desc'),
                done: step1Done,
                isNext: !step1Done,
                onClick: () => onJumpTab('agents'),
              },
              {
                num: '02',
                title: t('builder.onboarding.step2'),
                desc: t('builder.onboarding.step2Desc'),
                done: step2Done,
                isNext: step1Done && !step2Done,
                onClick: () => onJumpTab('deliveries'),
              },
              {
                num: '03',
                title: t('builder.onboarding.step3'),
                desc: t('builder.onboarding.step3Desc'),
                done: step3Done,
                isNext: step1Done && step2Done && !step3Done,
                onClick: () => onOpenRecipeModal(),
              },
            ].map(step => (
              <button
                key={step.num}
                type="button"
                onClick={step.onClick}
                className={cn(
                  'flex flex-col justify-between gap-2.5 rounded-xl border p-3.5 text-left transition-[border-color,background-color,box-shadow]',
                  step.done
                    ? 'border-success-border/70 bg-success-soft/35'
                    : step.isNext
                      ? 'border-brand/70 bg-brand-soft/30 ring-1 ring-brand/20 hover:bg-brand-soft/50'
                      : 'border-border bg-surface hover:border-brand-border hover:bg-surface-hover/50',
                )}
              >
                <div className="flex items-center justify-between">
                  <span className="font-mono text-[11px] font-medium text-ink-muted">{step.num}</span>
                  {step.done
                    ? <CheckCircle2 className="h-4 w-4 text-success" />
                    : <Circle className={cn('h-4 w-4', step.isNext ? 'text-brand' : 'text-ink-muted/45')} />}
                </div>
                <div>
                  <div className="text-xs font-semibold text-ink">{step.title}</div>
                  <p className="mt-0.5 text-[11px] leading-relaxed text-ink-muted">{step.desc}</p>
                </div>
                <div className={cn('text-[11px] font-medium', step.done ? 'text-success-ink' : 'text-brand-ink')}>
                  {step.done ? t('builder.onboarding.done') : `${t('builder.onboarding.goConfig')} →`}
                </div>
              </button>
            ))}
          </div>
          )}
        </Card>
      )}

      {/* Main Split Workspace: Recipes Table (Left) + Build Launchpad (Right) */}
      <div className="grid gap-5 xl:grid-cols-[minmax(0,1.35fr)_400px]">
        <DataSurface
          toolbar={(
            <>
              <div className="flex flex-wrap items-center gap-2">
                <SearchInput
                  className="w-full sm:w-56"
                  placeholder={t('builder.recipe.searchPh')}
                  value={searchQuery}
                  onChange={val => { onSearchQueryChange(val); setRecipePage(1); }}
                />
                <Segmented<'all' | 'x64' | 'x86'>
                  size="sm"
                  value={archFilter}
                  onChange={v => { setArchFilter(v); setRecipePage(1); }}
                  options={[
                    { value: 'all', label: t('common.all') },
                    { value: 'x64', label: 'x64' },
                    { value: 'x86', label: 'x86' },
                  ]}
                />
              </div>
              <Button size="sm" variant="secondary" onClick={() => onOpenRecipeModal()}>
                <Plus className="h-3.5 w-3.5" />
                {t('builder.recipe.create')}
              </Button>
            </>
          )}
          footer={filteredRecipes.length > recipePageSize ? (
            <Pagination
              page={recipePage}
              pageSize={recipePageSize}
              total={filteredRecipes.length}
              onPageChange={setRecipePage}
            />
          ) : undefined}
        >
          <DataTable
            data={pagedRecipes}
            columns={columns}
            rowKey={r => r.id}
            loading={loadingRecipes}
            fetching={fetchingRecipes}
            onRowClick={r => { onSelectRecipeId(r.id); setBuildCheck(null); }}
            emptyState={(
              <EmptyState
                icon={<Layers className="h-5 w-5" />}
                title={searchQuery || archFilter !== 'all' ? t('common.noResults') : t('builder.recipe.emptyTitle')}
                description={searchQuery || archFilter !== 'all' ? undefined : t('builder.recipe.emptyDesc')}
                action={searchQuery || archFilter !== 'all' ? (
                  <Button size="sm" variant="secondary" onClick={() => { onSearchQueryChange(''); setArchFilter('all'); }}>
                    {t('common.resetFilters')}
                  </Button>
                ) : (
                  <div className="flex flex-wrap items-center justify-center gap-2">
                    <Button size="sm" variant="primary" onClick={onOpenWizard}>
                      <Sparkles className="h-3.5 w-3.5" />
                      {t('builder.wizard.openBtn')}
                    </Button>
                    <Button size="sm" variant="secondary" onClick={() => onOpenRecipeModal()}>
                      <Plus className="h-3.5 w-3.5" />
                      {t('builder.recipe.create')}
                    </Button>
                  </div>
                )}
              />
            )}
          />
        </DataSurface>

        {/* Right: Build & Download Launchpad */}
        <Card className="self-start xl:sticky xl:top-6">
          <CardHeader>
            <div>
              <CardTitle className="flex items-center gap-2">
                <Hammer className="h-4 w-4 text-brand" aria-hidden />
                {t('builder.build.title')}
              </CardTitle>
              <CardDescription>{t('builder.build.subtitle')}</CardDescription>
            </div>
          </CardHeader>
          <CardContent className="space-y-4">
            <Field label={t('builder.build.selectRecipe')} required>
              <Select
                value={selectedRecipeId}
                onValueChange={v => { onSelectRecipeId(v); setBuildCheck(null); }}
                options={recipeOptions}
                placeholder={t('builder.recipe.selectPlaceholder')}
                disabled={recipes.length === 0}
              />
            </Field>

            {selectedRecipe ? (
              <div className="rounded-lg border border-brand-border/60 bg-brand-soft/25 p-3 text-xs">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-semibold text-ink">{selectedRecipe.name}</span>
                  <div className="flex items-center gap-1">
                    <Badge size="sm" tone="info">{selectedRecipe.arch || 'x64'}</Badge>
                    <Badge size="sm" tone="neutral">r{selectedRecipe.revision}</Badge>
                  </div>
                </div>
                <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-[11px] text-ink-secondary">
                  <span className="inline-flex items-center gap-1 font-mono">
                    <Cpu className="h-3 w-3 text-brand" aria-hidden />
                    {selectedRecipe.output_name || 'agent.exe'}
                  </span>
                  <span>·</span>
                  <span>{agentMap.get(selectedRecipe.agent_profile_id)?.name ?? 'Agent'}</span>
                  <span>→</span>
                  <span>{deliveryMap.get(selectedRecipe.delivery_profile_id)?.name ?? 'Delivery'}</span>
                </div>
              </div>
            ) : (
              <div className="rounded-lg border border-dashed border-border bg-surface-muted/30 px-3 py-2.5 text-xs text-ink-muted">
                {t('builder.build.noRecipeHint')}
              </div>
            )}

            <Field label={t('builder.build.targetLabel')}>
              <div className="space-y-1.5">
                <Input
                  value={targetLabel}
                  onChange={e => setTargetLabel(e.target.value)}
                  placeholder="alice@example.test"
                />
                <div className="flex flex-wrap items-center gap-1">
                  <span className="text-[11px] text-ink-muted">{t('builder.build.quickLabel')}</span>
                  {['test', 'finance-drill', 'hr-demo'].map(sample => (
                    <button
                      key={sample}
                      type="button"
                      onClick={() => setTargetLabel(sample)}
                      className={cn(
                        'rounded border px-1.5 py-0.5 font-mono text-[10px] transition-colors',
                        targetLabel === sample
                          ? 'border-brand bg-brand-soft text-brand-ink'
                          : 'border-border bg-surface-muted/50 text-ink-muted hover:text-ink',
                      )}
                    >
                      {sample}
                    </button>
                  ))}
                </div>
              </div>
            </Field>

            <Field label={t('builder.build.expiresInSec')}>
              <div className="space-y-2">
                <div className="flex flex-wrap gap-1.5">
                  {TTL_PRESETS.map(p => {
                    const active = !customTtl && expiresInSec === p.sec;
                    return (
                      <button
                        key={p.key}
                        type="button"
                        onClick={() => { setCustomTtl(false); setExpiresInSec(p.sec); }}
                        className={cn(
                          'rounded-md border px-2.5 py-1 text-xs font-medium transition-colors',
                          active
                            ? 'border-brand bg-brand-soft text-brand-ink'
                            : 'border-border bg-surface text-ink-secondary hover:bg-surface-hover',
                        )}
                      >
                        {t(p.labelKey)}
                      </button>
                    );
                  })}
                  <button
                    type="button"
                    onClick={() => setCustomTtl(true)}
                    className={cn(
                      'rounded-md border px-2.5 py-1 text-xs font-medium transition-colors',
                      customTtl
                        ? 'border-brand bg-brand-soft text-brand-ink'
                        : 'border-border bg-surface text-ink-secondary hover:bg-surface-hover',
                    )}
                  >
                    {t('builder.build.ttlCustom')}
                  </button>
                </div>
                {customTtl && (
                  <NumberInput
                    min={0}
                    value={expiresInSec}
                    onValueChange={setExpiresInSec}
                    className="font-mono text-xs"
                  />
                )}
              </div>
            </Field>

            <div className="grid grid-cols-[1fr_auto] gap-2 pt-1">
              <Button
                variant="primary"
                loading={busy === 'build'}
                disabled={!selectedRecipeId}
                onClick={() => void handleBuild()}
                className="w-full"
              >
                <Hammer className="h-3.5 w-3.5" />
                {t('builder.build.action')}
              </Button>
              <Button
                variant="secondary"
                loading={busy === 'check'}
                disabled={!selectedRecipeId}
                onClick={() => void handleCheck()}
              >
                <ShieldCheck className="h-3.5 w-3.5" />
                {t('builder.build.check')}
              </Button>
            </div>

            {buildCheck && (
              <Alert tone={buildCheck.ok ? 'success' : 'danger'} title={buildCheck.text} />
            )}

            {buildResult && (
              <div className="space-y-2.5 rounded-xl border border-success-border/70 bg-success-soft/20 p-3.5 text-xs">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-semibold text-ink">{t('builder.build.resultTitle')}</span>
                  <Badge size="sm" tone="success">{buildResult.buildKind} · {buildResult.durationMs} ms</Badge>
                </div>
                <dl className="space-y-1.5 text-[11px]">
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-ink-muted">{t('builder.build.artifact')}</dt>
                    <dd className="truncate font-mono font-medium text-ink">{buildResult.filename}</dd>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-ink-muted">{t('builder.build.payloadId')}</dt>
                    <dd className="flex items-center gap-1 font-mono text-ink">
                      <span className="truncate">{buildResult.payloadId.slice(0, 14)}…</span>
                      <CopyButton text={buildResult.payloadId} className="h-5 w-5" />
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-ink-muted">{t('builder.build.sha256')}</dt>
                    <dd className="flex items-center gap-1 font-mono text-ink">
                      <span>{buildResult.sha256.slice(0, 14)}…</span>
                      <CopyButton text={buildResult.sha256} className="h-5 w-5" />
                    </dd>
                  </div>
                  {buildResult.password && (
                    <div className="flex items-center justify-between gap-2 rounded-md border border-warning-border bg-warning-soft/50 px-2 py-1">
                      <dt className="font-medium text-warning-ink">{t('builder.build.password')}</dt>
                      <dd className="flex items-center gap-1 font-mono font-semibold text-warning-ink">
                        <span>{buildResult.password}</span>
                        <CopyButton text={buildResult.password} className="h-5 w-5" />
                      </dd>
                    </div>
                  )}
                </dl>
                {buildResult.manifest != null && (
                  <DisclosurePanel title={t('builder.build.manifest')} className="bg-surface">
                    <pre className="max-h-48 overflow-auto font-mono text-[11px] text-ink-secondary">
                      {prettyJson(buildResult.manifest)}
                    </pre>
                  </DisclosurePanel>
                )}
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      {/* Compact Collapsible Callback Keyring */}
      <DisclosurePanel
        open={keyringOpen}
        onOpenChange={setKeyringOpen}
        icon={<KeyRound className="h-4 w-4" />}
        title={t('builder.keyring.title')}
        summary={t('builder.keyring.summary', { keyId: activeKeyId || '—', count: keyCount })}
        badge={activeKeyId ? <Badge size="sm" tone="success" dot>{t('builder.keyring.active')}</Badge> : undefined}
        headerAction={(
          <Button size="xs" variant="secondary" loading={busy === 'rotate-key'} onClick={() => void handleRotateKey()}>
            <RefreshCw className="h-3 w-3" />
            {t('builder.keyring.rotate')}
          </Button>
        )}
      >
        <div className="space-y-3">
          <p className="flex flex-wrap items-center gap-1.5 text-xs text-ink-muted">
            <span>{t('builder.keyring.desc')}</span>
            <code className="rounded bg-surface-muted px-1.5 py-0.5 font-mono text-ink">{activeKeyId || '—'}</code>
            {activeKeyId && <CopyButton text={activeKeyId} className="h-5 w-5" />}
            <span>{t('builder.keyring.descSuffix')}</span>
          </p>
          <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {(keyring?.keys ?? []).map(k => (
              <div
                key={k.key_id}
                className={cn(
                  'flex items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs',
                  k.active ? 'border-success-border/70 bg-success-soft/25' : 'border-border bg-surface',
                )}
              >
                <span className="flex min-w-0 items-center gap-1.5 font-mono text-ink">
                  <span className="truncate">{k.key_id}</span>
                  {k.active && <Badge size="sm" tone="success">{t('builder.keyring.active')}</Badge>}
                  <CopyButton text={k.key_id} className="h-5 w-5 shrink-0" />
                </span>
                {!k.active && (
                  <Button
                    size="iconSm"
                    variant="ghost"
                    loading={busy === `del-key:${k.key_id}`}
                    title={t('common.delete')}
                    aria-label={t('common.delete')}
                    onClick={() => void handleDeleteKey(k.key_id)}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-danger" />
                  </Button>
                )}
              </div>
            ))}
          </div>
        </div>
      </DisclosurePanel>
    </div>
  );
}
