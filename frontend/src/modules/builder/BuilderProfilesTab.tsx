import { useMemo, useState } from 'react';
import {
  Archive, Blocks, Code2, Cpu, PanelLeftClose, PanelLeftOpen, Plus, RotateCcw,
  Save, Sparkles, Trash2,
} from 'lucide-react';
import {
  Badge, Button, Card, CardContent, CardHeader, CardTitle, CodeEditor, CopyButton,
  EmptyState, Field, IconButton, Input, SearchInput, Segmented,
} from '@/design-system';
import type {
  AgentProfile, AgentProfileConfig, CatalogResponse, DeliveryProfile, DeliveryProfileConfig,
} from '@/api/builder';
import type { Attachment } from '@/api/generated';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { AgentProfileVisualEditor } from './AgentProfileVisualEditor';
import { DeliveryProfileVisualEditor } from './DeliveryProfileVisualEditor';

export type ProfileEditorMode = 'visual' | 'json';

interface BuilderProfilesTabProps {
  kind: 'agent' | 'delivery';
  agents: AgentProfile[];
  deliveries: DeliveryProfile[];
  searchQuery: string;
  onSearchQueryChange: (q: string) => void;
  editorMode: ProfileEditorMode;
  onSwitchEditorMode: (mode: ProfileEditorMode) => void;
  editorKey: number;
  editId: string;
  revision: number | undefined;
  name: string;
  onNameChange: (v: string) => void;
  desc: string;
  onDescChange: (v: string) => void;
  configText: string;
  onConfigTextChange: (v: string) => void;
  agentDraft: AgentProfileConfig;
  onAgentDraftChange: (next: AgentProfileConfig) => void;
  deliveryDraft: DeliveryProfileConfig;
  onDeliveryDraftChange: (next: DeliveryProfileConfig) => void;
  jsonSyntaxOk: boolean;
  onFormatJson: () => void;
  onNewProfile: () => void;
  onSelectProfile: (item: AgentProfile | DeliveryProfile) => void;
  onSaveProfile: () => void;
  onDeleteProfile: (id: string, name: string) => void;
  onOpenAiModal: () => void;
  saving: boolean;
  deletingId: string;
  catalog?: CatalogResponse;
  attachments: Attachment[];
}

export function BuilderProfilesTab({
  kind, agents, deliveries, searchQuery, onSearchQueryChange,
  editorMode, onSwitchEditorMode, editorKey, editId, revision,
  name, onNameChange, desc, onDescChange, configText, onConfigTextChange,
  agentDraft, onAgentDraftChange, deliveryDraft, onDeliveryDraftChange,
  jsonSyntaxOk, onFormatJson, onNewProfile, onSelectProfile,
  onSaveProfile, onDeleteProfile, onOpenAiModal, saving, deletingId,
  catalog, attachments,
}: BuilderProfilesTabProps) {
  const { t } = useT();
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);

  const needle = searchQuery.trim().toLowerCase();
  const filteredItems = useMemo(() => {
    if (kind === 'agent') {
      return !needle ? agents : agents.filter(a =>
        a.name.toLowerCase().includes(needle)
        || a.description.toLowerCase().includes(needle)
        || a.arch.toLowerCase().includes(needle));
    }
    return !needle ? deliveries : deliveries.filter(d =>
      d.name.toLowerCase().includes(needle)
      || d.description.toLowerCase().includes(needle));
  }, [kind, agents, deliveries, needle]);

  const isDirty = useMemo(() => {
    if (!editId) return Boolean(name.trim() || desc.trim());
    const orig = kind === 'agent'
      ? agents.find(a => a.id === editId)
      : deliveries.find(d => d.id === editId);
    if (!orig) return false;
    return orig.name !== name
      || orig.description !== desc
      || JSON.stringify(orig.config) !== JSON.stringify(kind === 'agent' ? agentDraft : deliveryDraft);
  }, [editId, kind, agents, deliveries, name, desc, agentDraft, deliveryDraft]);

  const totalCount = kind === 'agent' ? agents.length : deliveries.length;

  return (
    <div className={cn('grid gap-5', sidebarCollapsed ? 'grid-cols-1' : 'xl:grid-cols-[300px_minmax(0,1fr)]')}>
      {/* Left: Collapsible Profile List Sidebar */}
      {!sidebarCollapsed && (
        <Card className="self-start xl:sticky xl:top-6">
          <CardHeader className="py-3.5">
            <div className="flex items-center gap-2">
              <CardTitle>{kind === 'agent' ? t('builder.tab.agents') : t('builder.tab.deliveries')}</CardTitle>
              <Badge size="sm" tone="neutral">{totalCount}</Badge>
            </div>
            <div className="flex items-center gap-1">
              <Button size="xs" variant="secondary" onClick={onNewProfile}>
                <Plus className="h-3.5 w-3.5" />
                {t('builder.profile.new')}
              </Button>
              <IconButton
                label={t('builder.sidebar.collapse')}
                variant="ghost"
                onClick={() => setSidebarCollapsed(true)}
              >
                <PanelLeftClose className="h-4 w-4" />
              </IconButton>
            </div>
          </CardHeader>
        <CardContent className="space-y-3 p-3.5">
          <SearchInput
            placeholder={kind === 'agent' ? t('builder.profile.searchAgentPh') : t('builder.profile.searchDeliveryPh')}
            value={searchQuery}
            onChange={onSearchQueryChange}
          />
          <div className="max-h-[60vh] space-y-1.5 overflow-y-auto overscroll-contain pr-0.5">
            {filteredItems.map(item => {
              const selected = editId === item.id;
              const isAgent = kind === 'agent';
              const meta = isAgent
                ? t('builder.profile.agentMeta', {
                  arch: (item as AgentProfile).arch || 'x64',
                  modules: ((item as AgentProfile).config?.modules ?? []).length,
                  actions: ((item as AgentProfile).config?.actions ?? []).length,
                })
                : t('builder.profile.deliveryMeta', {
                  container: (item as DeliveryProfile).config?.container?.type === 'zip' ? 'ZIP' : 'Direct',
                  nodes: ((item as DeliveryProfile).config?.nodes ?? []).length,
                });
              return (
                <div
                  key={item.id}
                  className={cn(
                    'group flex items-start justify-between gap-2 rounded-xl border p-2.5 transition-all',
                    selected
                      ? 'border-brand bg-brand-soft/35 ring-1 ring-brand/20'
                      : 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover/50',
                  )}
                >
                  <button
                    type="button"
                    className="flex min-w-0 flex-1 items-start gap-2.5 text-left"
                    onClick={() => onSelectProfile(item)}
                  >
                    <span className={cn(
                      'mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border',
                      selected
                        ? 'border-brand-border bg-brand-soft text-brand-ink'
                        : 'border-border bg-surface-muted text-ink-secondary',
                    )} aria-hidden>
                      {isAgent ? <Cpu className="h-3.5 w-3.5" /> : <Archive className="h-3.5 w-3.5" />}
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5">
                        <span className={cn('truncate text-xs font-semibold', selected ? 'text-brand-ink' : 'text-ink')}>
                          {item.name}
                        </span>
                        <Badge size="sm" tone={selected ? 'brand' : 'neutral'}>r{item.revision}</Badge>
                      </div>
                      <p className="mt-0.5 truncate text-[11px] text-ink-muted">{meta}</p>
                      {item.description && (
                        <p className="mt-0.5 truncate text-[11px] text-ink-secondary">{item.description}</p>
                      )}
                    </div>
                  </button>
                  <Button
                    size="iconSm"
                    variant="ghost"
                    loading={deletingId === item.id}
                    title={t('common.delete')}
                    aria-label={t('common.delete')}
                    className="opacity-65 transition-opacity group-hover:opacity-100"
                    onClick={() => onDeleteProfile(item.id, item.name)}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-danger" />
                  </Button>
                </div>
              );
            })}
            {filteredItems.length === 0 && (
              <EmptyState
                className="py-10"
                icon={kind === 'agent' ? <Cpu className="h-5 w-5" /> : <Archive className="h-5 w-5" />}
                title={t('builder.profile.empty')}
              />
            )}
          </div>
        </CardContent>
      </Card>
      )}

      {/* Right: Dual-Mode Editor Canvas */}
      <Card>
        <CardHeader className="gap-3">
          <div className="flex flex-wrap items-center gap-2">
            {sidebarCollapsed && (
              <Button size="xs" variant="secondary" onClick={() => setSidebarCollapsed(false)}>
                <PanelLeftOpen className="h-3.5 w-3.5" />
                {t('builder.sidebar.expand')} ({totalCount})
              </Button>
            )}
            <CardTitle>
              {editId ? t('builder.profile.editTitle') : t('builder.profile.createTitle')}
            </CardTitle>
            {revision !== undefined && <Badge size="sm" tone="neutral">r{revision}</Badge>}
            {isDirty && <Badge size="sm" tone="warning" dot>{t('builder.profile.unsaved')}</Badge>}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {kind === 'agent' && (
              <Button size="xs" variant="secondary" onClick={onOpenAiModal}>
                <Sparkles className="h-3.5 w-3.5 text-brand" />
                {t('builder.ai.openBtn')}
              </Button>
            )}
            <Segmented<ProfileEditorMode>
              size="sm"
              value={editorMode}
              onChange={onSwitchEditorMode}
              options={[
                { value: 'visual', label: t('builder.profile.modeVisual'), icon: <Blocks className="h-3.5 w-3.5" /> },
                { value: 'json', label: t('builder.profile.modeJson'), icon: <Code2 className="h-3.5 w-3.5" /> },
              ]}
            />
            <Button size="sm" variant="primary" loading={saving} onClick={onSaveProfile}>
              <Save className="h-3.5 w-3.5" />
              {t('builder.profile.save')}
            </Button>
          </div>
        </CardHeader>

        <CardContent className="space-y-5">
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('builder.profile.name')} required>
              <Input
                value={name}
                onChange={e => onNameChange(e.target.value)}
                placeholder={t('builder.profile.namePh')}
              />
            </Field>
            <Field label={t('builder.profile.desc')}>
              <Input
                value={desc}
                onChange={e => onDescChange(e.target.value)}
                placeholder={t('builder.profile.descPh')}
              />
            </Field>
          </div>

          {editorMode === 'visual' ? (
            kind === 'agent' ? (
              <AgentProfileVisualEditor
                key={`agent-${editorKey}`}
                config={agentDraft}
                onChange={onAgentDraftChange}
                catalog={catalog}
                attachments={attachments}
                onOpenAiModal={onOpenAiModal}
              />
            ) : (
              <DeliveryProfileVisualEditor
                key={`delivery-${editorKey}`}
                config={deliveryDraft}
                onChange={onDeliveryDraftChange}
                attachments={attachments}
              />
            )
          ) : (
            <div className="space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <Badge size="sm" tone={jsonSyntaxOk ? 'success' : 'danger'} dot>
                  {jsonSyntaxOk ? t('builder.profile.jsonValid') : t('builder.profile.jsonError')}
                </Badge>
                <div className="flex items-center gap-1.5">
                  <Button size="xs" variant="secondary" onClick={onFormatJson}>
                    {t('builder.profile.formatJson')}
                  </Button>
                  <CopyButton text={configText} />
                </div>
              </div>
              <div className="overflow-hidden rounded-lg border border-border">
                <CodeEditor
                  language="plain"
                  height="480px"
                  value={configText}
                  onChange={onConfigTextChange}
                />
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center justify-end gap-2 border-t border-border pt-4">
            <Button size="sm" variant="secondary" onClick={onNewProfile}>
              <RotateCcw className="h-3.5 w-3.5" />
              {t('builder.profile.resetDefault')}
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
