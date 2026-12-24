import { useEffect, useMemo, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { RefreshCw, Sparkles, Terminal } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, CopyButton, PageContainer, PageHeader, PageTabs,
  Popover, PopoverContent, PopoverTrigger, useConfirm,
} from '@/design-system';
import {
  checkMingw, createAgentProfile, createDeliveryProfile, deleteAgentProfile,
  deleteDeliveryProfile, getBuilderCatalog, getBuilderDefaults, listAgentProfiles,
  listDeliveryProfiles, listKeyring, listRecipes, updateAgentProfile, updateDeliveryProfile,
  type AgentProfile, type AgentProfileConfig, type BuildRecipe, type DeliveryProfile,
  type DeliveryProfileConfig,
} from '@/api/builder';
import { listListeners } from '@/api/beacon';
import { listAttachments } from '@/api/content';
import { queryKeys } from '@/api/queryKeys';
import { useT } from '@/i18n';
import { AiSourceModal } from './AiSourceModal';
import { BuilderHistoryTab } from './BuilderHistoryTab';
import { BuilderPayloadsTab } from './BuilderPayloadsTab';
import { BuilderPeToolsTab } from './BuilderPeToolsTab';
import { BuilderProfilesTab, type ProfileEditorMode } from './BuilderProfilesTab';
import { BuilderWorkbenchTab } from './BuilderWorkbenchTab';
import {
  DEFAULT_AGENT_FALLBACK, DEFAULT_DELIVERY_FALLBACK, parseBuilderTab, prettyJson,
  type BuilderTab,
} from './builderShared';
import { QuickRecipeWizardModal } from './QuickRecipeWizardModal';
import { RecipeFormModal } from './RecipeFormModal';

export function BuilderPage() {
  const { t } = useT();
  const { confirm } = useConfirm();
  const qc = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();

  const [tab, setTab] = useState<BuilderTab>(() => parseBuilderTab(searchParams.get('tab')));
  const [q, setQ] = useState(() => searchParams.get('q') ?? '');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState('');

  const [selectedRecipeId, setSelectedRecipeId] = useState('');
  const [recipeModalOpen, setRecipeModalOpen] = useState(false);
  const [editingRecipe, setEditingRecipe] = useState<BuildRecipe | null>(null);
  const [wizardOpen, setWizardOpen] = useState(false);
  const [wizardListenerId, setWizardListenerId] = useState('');
  const [aiModalOpen, setAiModalOpen] = useState(false);

  const errText = (e: unknown): string => (e instanceof Error ? e.message : t('builder.opFailed'));

  const catalogQuery = useQuery({ queryKey: ['builder', 'catalog'], queryFn: getBuilderCatalog, staleTime: 60_000 });
  const toolchainQuery = useQuery({ queryKey: queryKeys.builder.mingw, queryFn: checkMingw, staleTime: 30_000, retry: 0 });
  const defaultsQuery = useQuery({ queryKey: ['builder', 'defaults'], queryFn: getBuilderDefaults, staleTime: 60_000 });
  const recipesQuery = useQuery({ queryKey: ['builder', 'recipes'], queryFn: () => listRecipes(1, 100, '') });
  const agentsQuery = useQuery({ queryKey: ['builder', 'agents'], queryFn: () => listAgentProfiles(1, 100, '') });
  const deliveriesQuery = useQuery({ queryKey: ['builder', 'deliveries'], queryFn: () => listDeliveryProfiles(1, 100, '') });
  const listenersQuery = useQuery({ queryKey: ['builder', 'listeners'], queryFn: () => listListeners(1, 100, ''), staleTime: 30_000 });
  const keyringQuery = useQuery({ queryKey: ['builder', 'keyring'], queryFn: listKeyring, staleTime: 15_000 });
  const attachmentsQuery = useQuery({
    queryKey: queryKeys.attachments.picker,
    queryFn: () => listAttachments(1, 200, ''),
    staleTime: 60_000,
    enabled: tab === 'agents' || tab === 'deliveries',
  });

  const recipes = useMemo(() => recipesQuery.data?.data ?? [], [recipesQuery.data]);
  const agents = useMemo(() => agentsQuery.data?.data ?? [], [agentsQuery.data]);
  const deliveries = useMemo(() => deliveriesQuery.data?.data ?? [], [deliveriesQuery.data]);
  const listeners = useMemo(() => listenersQuery.data?.data ?? [], [listenersQuery.data]);
  const attachments = useMemo(() => attachmentsQuery.data?.data ?? [], [attachmentsQuery.data]);

  const refresh = () => {
    void qc.invalidateQueries({ queryKey: queryKeys.builder.all });
    setError('');
  };

  // ---- Dual-mode profile studio state ----
  const [profileKind, setProfileKind] = useState<'agent' | 'delivery'>(() => (parseBuilderTab(searchParams.get('tab')) === 'deliveries' ? 'delivery' : 'agent'));
  const [editorMode, setEditorMode] = useState<ProfileEditorMode>('visual');
  const [editorKey, setEditorKey] = useState(0);
  const [profileEditId, setProfileEditId] = useState('');
  const [profileRevision, setProfileRevision] = useState<number | undefined>(undefined);
  const [profileName, setProfileName] = useState('');
  const [profileDesc, setProfileDesc] = useState('');
  const [profileConfigText, setProfileConfigText] = useState(() => prettyJson(DEFAULT_AGENT_FALLBACK));
  const [agentDraft, setAgentDraft] = useState<AgentProfileConfig>(DEFAULT_AGENT_FALLBACK);
  const [deliveryDraft, setDeliveryDraft] = useState<DeliveryProfileConfig>(DEFAULT_DELIVERY_FALLBACK);

  const jsonSyntaxOk = useMemo(() => {
    try { JSON.parse(profileConfigText); return true; } catch { return false; }
  }, [profileConfigText]);

  const openProfileEditor = (kind: 'agent' | 'delivery', item?: AgentProfile | DeliveryProfile) => {
    setProfileKind(kind);
    setProfileEditId(item?.id ?? '');
    setProfileRevision(item?.revision);
    setProfileName(item?.name ?? '');
    setProfileDesc(item?.description ?? '');
    setEditorKey(k => k + 1);
    if (kind === 'agent') {
      const cfg = (item as AgentProfile | undefined)?.config ?? defaultsQuery.data?.agent_profile ?? DEFAULT_AGENT_FALLBACK;
      setAgentDraft(cfg);
      setProfileConfigText(prettyJson(cfg));
    } else {
      const cfg = (item as DeliveryProfile | undefined)?.config ?? defaultsQuery.data?.delivery_profile ?? DEFAULT_DELIVERY_FALLBACK;
      setDeliveryDraft(cfg);
      setProfileConfigText(prettyJson(cfg));
    }
  };

  const handleAgentDraftChange = (next: AgentProfileConfig) => {
    setAgentDraft(next);
    setProfileConfigText(prettyJson(next));
  };

  const handleDeliveryDraftChange = (next: DeliveryProfileConfig) => {
    setDeliveryDraft(next);
    setProfileConfigText(prettyJson(next));
  };

  const switchEditorMode = (nextMode: ProfileEditorMode) => {
    if (nextMode === editorMode) return;
    setError('');
    if (nextMode === 'json') {
      setProfileConfigText(prettyJson(profileKind === 'agent' ? agentDraft : deliveryDraft));
      setEditorMode('json');
      return;
    }
    try {
      const parsed = JSON.parse(profileConfigText) as unknown;
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        setError(t('builder.profile.jsonInvalid'));
        return;
      }
      if (profileKind === 'agent') setAgentDraft(parsed as AgentProfileConfig);
      else setDeliveryDraft(parsed as DeliveryProfileConfig);
      setEditorKey(k => k + 1);
      setEditorMode('visual');
    } catch {
      setError(t('builder.profile.jsonInvalid'));
    }
  };

  const formatJsonEditor = () => {
    try {
      setProfileConfigText(prettyJson(JSON.parse(profileConfigText)));
      setError('');
    } catch {
      setError(t('builder.profile.jsonInvalid'));
    }
  };

  const saveProfile = async () => {
    setBusy('save-profile');
    setError('');
    try {
      let parsed: unknown;
      if (editorMode === 'visual') {
        parsed = profileKind === 'agent' ? agentDraft : deliveryDraft;
      } else {
        try { parsed = JSON.parse(profileConfigText); } catch { throw new Error(t('builder.profile.jsonInvalid')); }
      }
      if (profileKind === 'agent') {
        const body = {
          name: profileName,
          description: profileDesc,
          config: parsed as AgentProfileConfig,
          ...(profileEditId && profileRevision !== undefined ? { expected_revision: profileRevision } : {}),
        };
        if (profileEditId) {
          const saved = await updateAgentProfile(profileEditId, body);
          setProfileRevision(saved.revision);
        } else {
          const created = await createAgentProfile(body);
          setProfileEditId(created.id);
          setProfileRevision(created.revision);
        }
      } else {
        const body = {
          name: profileName,
          description: profileDesc,
          config: parsed as DeliveryProfileConfig,
          ...(profileEditId && profileRevision !== undefined ? { expected_revision: profileRevision } : {}),
        };
        if (profileEditId) {
          const saved = await updateDeliveryProfile(profileEditId, body);
          setProfileRevision(saved.revision);
        } else {
          const created = await createDeliveryProfile(body);
          setProfileEditId(created.id);
          setProfileRevision(created.revision);
        }
      }
      toast.success(t('builder.profile.saved', { kind: profileKind === 'agent' ? 'Agent' : t('builder.tab.deliveries') }));
      refresh();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const removeProfile = async (kind: 'agent' | 'delivery', id: string, name: string) => {
    const ok = await confirm({
      title: t('builder.profile.deleteTitle'),
      description: t('builder.profile.deleteConfirm', { name }),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`del-profile:${id}`);
    setError('');
    try {
      if (kind === 'agent') await deleteAgentProfile(id);
      else await deleteDeliveryProfile(id);
      if (profileEditId === id) {
        setProfileEditId('');
        setProfileRevision(undefined);
      }
      toast.success(t('builder.profile.deleted'));
      refresh();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const updateUrlQuery = (nextTab: BuilderTab, nextQ: string) => {
    const sp = new URLSearchParams(searchParams);
    if (nextTab === 'build') sp.delete('tab'); else sp.set('tab', nextTab);
    if (nextQ) sp.set('q', nextQ); else sp.delete('q');
    setSearchParams(sp, { replace: true });
  };

  const switchTab = (next: BuilderTab) => {
    setTab(next);
    if (next === 'agents' && profileKind !== 'agent') openProfileEditor('agent');
    else if (next === 'deliveries' && profileKind !== 'delivery') openProfileEditor('delivery');
    updateUrlQuery(next, q);
  };

  const applyGeneratedToAgent = (source: string) => {
    const customCfg: AgentProfileConfig = {
      ...(defaultsQuery.data?.agent_profile ?? DEFAULT_AGENT_FALLBACK),
      source_mode: 'custom',
      custom_source: source,
    };
    setProfileKind('agent');
    setProfileEditId('');
    setProfileRevision(undefined);
    setProfileName('Custom AI Agent');
    setProfileDesc('');
    setAgentDraft(customCfg);
    setProfileConfigText(prettyJson(customCfg));
    setEditorKey(k => k + 1);
    setEditorMode('visual');
    switchTab('agents');
  };

  useEffect(() => {
    const paramTab = parseBuilderTab(searchParams.get('tab'));
    const paramQ = searchParams.get('q') ?? '';
    setTab(prev => (prev === paramTab ? prev : paramTab));
    setQ(prev => (prev === paramQ ? prev : paramQ));
    if (paramTab === 'agents' && profileKind !== 'agent') openProfileEditor('agent');
    else if (paramTab === 'deliveries' && profileKind !== 'delivery') openProfileEditor('delivery');
    if (searchParams.get('wizard') === '1') {
      setWizardListenerId(searchParams.get('listener') ?? '');
      setWizardOpen(true);
      const next = new URLSearchParams(searchParams);
      next.delete('wizard');
      next.delete('listener');
      setSearchParams(next, { replace: true });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [searchParams]);

  useEffect(() => {
    if (!defaultsQuery.data || profileEditId || profileName) return;
    if (profileKind === 'agent' && agentDraft === DEFAULT_AGENT_FALLBACK) {
      setAgentDraft(defaultsQuery.data.agent_profile);
      setProfileConfigText(prettyJson(defaultsQuery.data.agent_profile));
      setEditorKey(k => k + 1);
    } else if (profileKind === 'delivery' && deliveryDraft === DEFAULT_DELIVERY_FALLBACK) {
      setDeliveryDraft(defaultsQuery.data.delivery_profile);
      setProfileConfigText(prettyJson(defaultsQuery.data.delivery_profile));
      setEditorKey(k => k + 1);
    }
  }, [defaultsQuery.data, profileEditId, profileName, profileKind, agentDraft, deliveryDraft]);

  useEffect(() => {
    if ((!selectedRecipeId || !recipes.some(r => r.id === selectedRecipeId)) && recipes.length > 0) {
      setSelectedRecipeId(recipes[0]!.id);
    }
  }, [recipes, selectedRecipeId]);

  const openRecipeModal = (recipe?: BuildRecipe) => {
    setEditingRecipe(recipe ?? null);
    setRecipeModalOpen(true);
  };

  const toolchainBadge = toolchainQuery.data ? (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" className="focus-visible:outline-none">
          <Badge tone={toolchainQuery.data.ok ? 'success' : 'danger'} dot size="sm">
            {toolchainQuery.data.ok ? t('builder.mingwShortReady') : t('builder.mingwUnavailable')}
          </Badge>
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-80 space-y-2 p-3 text-xs">
        <div className="flex items-center gap-1.5 font-semibold text-ink">
          <Terminal className="h-3.5 w-3.5 text-brand" aria-hidden />
          {t('builder.mingwCompilerPath')}
        </div>
        {toolchainQuery.data.ok ? (
          <div className="flex items-start justify-between gap-2 rounded-lg border border-border bg-surface-muted/40 p-2">
            <code className="break-all font-mono text-[11px] text-ink-secondary">{toolchainQuery.data.compiler}</code>
            <CopyButton text={toolchainQuery.data.compiler} className="h-5 w-5 shrink-0" />
          </div>
        ) : (
          <p className="text-danger-ink">{toolchainQuery.data.error || t('builder.mingwUnavailable')}</p>
        )}
      </PopoverContent>
    </Popover>
  ) : (
    <Badge tone="neutral" size="sm">{t('builder.mingwChecking')}</Badge>
  );

  return (
    <PageContainer>
      <PageHeader
        layout="responsive"
        title={t('builder.title')}
        description={t('builder.subtitle')}
        badge={toolchainBadge}
        actions={(
          <>
            <Button size="sm" variant="secondary" loading={recipesQuery.isFetching} onClick={refresh}>
              {!recipesQuery.isFetching && <RefreshCw className="h-3.5 w-3.5" />}
              {t('builder.refresh')}
            </Button>
            {tab === 'build' && (
              <Button size="sm" variant="primary" onClick={() => { setWizardListenerId(''); setWizardOpen(true); }}>
                <Sparkles className="h-3.5 w-3.5" />
                {t('builder.wizard.openBtn')}
              </Button>
            )}
          </>
        )}
      />

      {error && (
        <div className="mb-4">
          <Alert tone="danger" title={error} />
        </div>
      )}

      <PageTabs
        value={tab}
        onValueChange={v => switchTab(v as BuilderTab)}
        className="mb-5"
        items={[
          { value: 'build', label: t('builder.tab.build'), count: recipes.length },
          { value: 'agents', label: t('builder.tab.agents'), count: agents.length },
          { value: 'deliveries', label: t('builder.tab.deliveries'), count: deliveries.length },
          { value: 'history', label: t('builder.tab.history') },
          { value: 'payloads', label: t('builder.tab.payloads') },
          { value: 'petools', label: t('builder.tab.petools') },
        ]}
      />

      {tab === 'build' && (
        <BuilderWorkbenchTab
          recipes={recipes}
          agents={agents}
          deliveries={deliveries}
          listeners={listeners}
          keyring={keyringQuery.data}
          defaults={defaultsQuery.data}
          loadingRecipes={recipesQuery.isLoading}
          fetchingRecipes={recipesQuery.isFetching}
          searchQuery={q}
          onSearchQueryChange={val => { setQ(val); updateUrlQuery(tab, val); }}
          selectedRecipeId={selectedRecipeId}
          onSelectRecipeId={setSelectedRecipeId}
          onOpenRecipeModal={openRecipeModal}
          onOpenWizard={() => { setWizardListenerId(''); setWizardOpen(true); }}
          onJumpTab={switchTab}
          onRefresh={refresh}
          onRefreshKeyring={() => void keyringQuery.refetch()}
          onError={setError}
        />
      )}

      {(tab === 'agents' || tab === 'deliveries') && (
        <BuilderProfilesTab
          kind={tab === 'agents' ? 'agent' : 'delivery'}
          agents={agents}
          deliveries={deliveries}
          searchQuery={q}
          onSearchQueryChange={val => { setQ(val); updateUrlQuery(tab, val); }}
          editorMode={editorMode}
          onSwitchEditorMode={switchEditorMode}
          editorKey={editorKey}
          editId={profileEditId}
          revision={profileRevision}
          name={profileName}
          onNameChange={setProfileName}
          desc={profileDesc}
          onDescChange={setProfileDesc}
          configText={profileConfigText}
          onConfigTextChange={setProfileConfigText}
          agentDraft={agentDraft}
          onAgentDraftChange={handleAgentDraftChange}
          deliveryDraft={deliveryDraft}
          onDeliveryDraftChange={handleDeliveryDraftChange}
          jsonSyntaxOk={jsonSyntaxOk}
          onFormatJson={formatJsonEditor}
          onNewProfile={() => openProfileEditor(tab === 'agents' ? 'agent' : 'delivery')}
          onSelectProfile={item => openProfileEditor(tab === 'agents' ? 'agent' : 'delivery', item)}
          onSaveProfile={() => void saveProfile()}
          onDeleteProfile={(id, name) => void removeProfile(tab === 'agents' ? 'agent' : 'delivery', id, name)}
          onOpenAiModal={() => setAiModalOpen(true)}
          saving={busy === 'save-profile'}
          deletingId={busy.startsWith('del-profile:') ? busy.slice('del-profile:'.length) : ''}
          catalog={catalogQuery.data}
          attachments={attachments}
        />
      )}

      {tab === 'history' && <BuilderHistoryTab recipes={recipes} />}

      {tab === 'payloads' && <BuilderPayloadsTab onError={setError} />}

      {tab === 'petools' && <BuilderPeToolsTab onError={setError} />}

      <RecipeFormModal
        open={recipeModalOpen}
        onOpenChange={setRecipeModalOpen}
        editing={editingRecipe}
        agents={agents}
        deliveries={deliveries}
        listeners={listeners}
        onSaved={saved => {
          setSelectedRecipeId(saved.id);
          refresh();
        }}
        onJumpTab={switchTab}
      />

      <QuickRecipeWizardModal
        open={wizardOpen}
        onOpenChange={setWizardOpen}
        initialListenerId={wizardListenerId}
        catalog={catalogQuery.data}
        defaults={defaultsQuery.data}
        agents={agents}
        deliveries={deliveries}
        listeners={listeners}
        onCompleted={saved => {
          setSelectedRecipeId(saved.id);
          refresh();
        }}
      />

      <AiSourceModal
        open={aiModalOpen}
        onOpenChange={setAiModalOpen}
        onApplySource={applyGeneratedToAgent}
      />
    </PageContainer>
  );
}
