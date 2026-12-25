import {
  ChevronDown, History, Plus, Save, Sparkles, Trash2, Wand2,
} from 'lucide-react';
import {
  Alert, Badge, Button, Card, CardContent, CardHeader, CardTitle, DisclosurePanel,
  Field, Input, Segmented, Select, Textarea,
} from '@/design-system';
import type {
  CatalogResponse, PackagingProfileConfig, ProfileRecord, ResourceRef,
  TransportProfileConfig,
} from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import type { BuilderEditorMode } from './BuilderStepBehaviorCard';
import { PackagingEditor } from './PackagingEditor';
import { TransportEditor } from './TransportEditor';
import { prettyJson, schemaValidationErrors } from './builderShared';

interface TransportOption {
  id: string;
  name: string;
  revision: number;
  builtin: boolean;
}

interface BuilderStepPackagingCardProps {
  packagings: Array<ProfileRecord<PackagingProfileConfig>>;
  allTransports: TransportOption[];
  attachments: Array<{ id: string; name: string }>;
  catalog?: CatalogResponse;
  schemaPackaging?: unknown;
  schemaTransport?: unknown;
  mode: BuilderEditorMode;
  editId: string;
  revision?: number;
  name: string;
  desc: string;
  draft: PackagingProfileConfig;
  text: string;
  dirty: boolean;
  collapsed: boolean;
  selectedTransportId: string;
  transportRef: ResourceRef;
  transportEditId: string;
  transportName: string;
  transportDesc: string;
  transportDraft: TransportProfileConfig;
  transportCustomize: boolean;
  busy: string;
  onToggleCollapse: () => void;
  onSelectPackaging: (rec?: ProfileRecord<PackagingProfileConfig>) => void;
  onOpenPackagingHistory: () => void;
  onOpenPackagingAi: () => void;
  onDeletePackaging: () => void;
  onNameChange: (v: string) => void;
  onDescChange: (v: string) => void;
  onModeChange: (mode: BuilderEditorMode) => void;
  onDraftChange: (cfg: PackagingProfileConfig) => void;
  onTextChange: (text: string) => void;
  onSavePackaging: () => void;
  onSelectTransport: (id: string) => void;
  onNewTransport: () => void;
  onOpenTransportHistory: () => void;
  onOpenTransportAi: () => void;
  onTransportNameChange: (v: string) => void;
  onTransportDescChange: (v: string) => void;
  onTransportDraftChange: (cfg: TransportProfileConfig) => void;
  onTransportInvalidJsonChange: (hasInvalid: boolean) => void;
  onSaveTransport: () => void;
}

function tryParseJson(text: string): unknown {
  try { return JSON.parse(text); } catch { return null; }
}

export function BuilderStepPackagingCard({
  packagings, allTransports, attachments, catalog, schemaPackaging, schemaTransport,
  mode, editId, revision, name, desc, draft, text, dirty, collapsed,
  selectedTransportId, transportRef, transportEditId, transportName, transportDesc,
  transportDraft, transportCustomize, busy, onToggleCollapse,
  onSelectPackaging, onOpenPackagingHistory, onOpenPackagingAi, onDeletePackaging,
  onNameChange, onDescChange, onModeChange, onDraftChange, onTextChange, onSavePackaging,
  onSelectTransport, onNewTransport, onOpenTransportHistory, onOpenTransportAi,
  onTransportNameChange, onTransportDescChange, onTransportDraftChange,
  onTransportInvalidJsonChange, onSaveTransport,
}: BuilderStepPackagingCardProps) {
  const { t } = useT();
  const parsedJson = mode === 'json' ? tryParseJson(text) : null;
  const jsonValid = Boolean(parsedJson);
  const liveSchemaErrors = mode === 'json' && parsedJson
    ? schemaValidationErrors(schemaPackaging, parsedJson)
    : [];

  return (
    <Card id="builder-step-2">
      <CardHeader className="flex-wrap gap-2">
        <button
          type="button"
          aria-expanded={!collapsed}
          onClick={onToggleCollapse}
          className="group flex items-center gap-2 rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/50"
        >
          <span className="flex h-6 w-6 items-center justify-center rounded-full bg-brand text-[11px] font-semibold text-on-brand">2</span>
          <CardTitle>{t('builder.v4.step2')}</CardTitle>
          {revision ? (
            <Badge size="sm" tone="neutral">r{revision}</Badge>
          ) : (
            <Badge size="sm" tone="neutral">{t('builder.v4.unsaved')}</Badge>
          )}
          {dirty && <Badge size="sm" tone="warning">{t('builder.v4.dirtyBadge')}</Badge>}
          {collapsed && (
            <span className="hidden text-xs text-ink-muted sm:inline">
              · {name || t('builder.v4.newProfile')} ({draft.delivery.container?.type === 'zip' ? 'ZIP' : 'EXE'})
            </span>
          )}
          <ChevronDown
            className={cn('h-4 w-4 text-ink-muted transition-transform duration-150', !collapsed && 'rotate-180')}
            aria-hidden
          />
        </button>
        <div className="flex flex-wrap items-center gap-1.5">
          <Select
            size="sm"
            className="w-52"
            ariaLabel={t('builder.v4.selectPackaging')}
            value={editId}
            onValueChange={id => onSelectPackaging(packagings.find(p => p.id === id))}
            options={[
              ...(editId ? [] : [{ value: '', label: t('builder.v4.newProfile') }]),
              ...packagings.map(p => ({ value: p.id, label: `${p.name} (r${p.revision})` })),
            ]}
            allowEmpty
          />
          <Button size="xs" variant="secondary" onClick={() => onSelectPackaging(undefined)}>
            <Plus className="h-3 w-3" />
            {t('builder.profile.new')}
          </Button>
          <Button size="xs" variant="secondary" disabled={!editId} onClick={onOpenPackagingHistory}>
            <History className="h-3 w-3" />
            {t('builder.v4.revisionHistory')}
          </Button>
          <Button size="xs" variant="secondary" onClick={onOpenPackagingAi}>
            <Sparkles className="h-3 w-3" />
            {t('builder.v4.aiDraft')}
          </Button>
          <Button
            size="iconSm"
            variant="ghost"
            disabled={!editId}
            title={t('common.delete')}
            aria-label={t('common.delete')}
            onClick={onDeletePackaging}
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      </CardHeader>
      {!collapsed && (
        <CardContent className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('builder.profile.name')} required>
              <Input value={name} onChange={e => onNameChange(e.target.value)} />
            </Field>
            <Field label={t('builder.profile.desc')}>
              <Input value={desc} onChange={e => onDescChange(e.target.value)} />
            </Field>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Segmented<BuilderEditorMode>
              size="sm"
              ariaLabel={t('builder.profile.modeVisual')}
              value={mode}
              onChange={onModeChange}
              options={[
                { value: 'visual', label: t('builder.profile.modeVisual') },
                { value: 'json', label: t('builder.profile.modeJson') },
              ]}
            />
            <div className="flex items-center gap-2">
              {mode === 'json' && (
                <>
                  <Badge size="sm" tone={jsonValid ? 'success' : 'danger'}>
                    {jsonValid ? t('builder.profile.jsonValid') : t('builder.profile.jsonError')}
                  </Badge>
                  <Button
                    size="xs"
                    variant="secondary"
                    disabled={!jsonValid}
                    onClick={() => { if (parsedJson) onTextChange(prettyJson(parsedJson)); }}
                  >
                    <Wand2 className="h-3 w-3" />
                    {t('builder.v4.formatJson')}
                  </Button>
                </>
              )}
              <Button size="xs" variant="primary" loading={busy === 'save-packaging'} onClick={onSavePackaging}>
                <Save className="h-3 w-3" />
                {t('builder.profile.save')}
              </Button>
            </div>
          </div>
          {mode === 'json' ? (
            <div className="space-y-2">
              <Textarea rows={12} className="font-mono text-xs" value={text} onChange={e => onTextChange(e.target.value)} />
              {liveSchemaErrors.length > 0 && (
                <Alert tone="warning" title={liveSchemaErrors[0] ?? ''} />
              )}
            </div>
          ) : (
            <PackagingEditor
              value={draft}
              onChange={onDraftChange}
              catalog={catalog}
              attachments={attachments}
              schema={schemaPackaging}
            />
          )}

          <DisclosurePanel
            title={t('builder.v4.transportTitle')}
            summary={`${selectedTransportId} · r${transportRef.revision || 1} · ${transportRef.pin}`}
            icon={<Sparkles className="h-3.5 w-3.5" />}
          >
            <div className="space-y-3">
              <Field label={t('builder.v4.selectTransport')}>
                <Select
                  size="sm"
                  ariaLabel={t('builder.v4.selectTransport')}
                  value={selectedTransportId}
                  onValueChange={onSelectTransport}
                  options={allTransports.map(tp => ({
                    value: tp.id,
                    label: tp.builtin ? tp.name : `${tp.name} (r${tp.revision})`,
                  }))}
                />
              </Field>
              <div className="flex flex-wrap items-center gap-1.5">
                <Button size="xs" variant="secondary" onClick={onNewTransport}>
                  <Plus className="h-3 w-3" />
                  {t('builder.v4.newTransport')}
                </Button>
                <Button size="xs" variant="secondary" disabled={!transportEditId} onClick={onOpenTransportHistory}>
                  <History className="h-3 w-3" />
                  {t('builder.v4.revisionHistory')}
                </Button>
                <Button size="xs" variant="secondary" onClick={onOpenTransportAi}>
                  <Sparkles className="h-3 w-3" />
                  {t('builder.v4.aiDraft')}
                </Button>
                <Badge size="sm" tone="neutral">Draft 2020-12 schema</Badge>
              </div>
              {transportCustomize && (
                <div className="space-y-3 rounded-xl border border-border bg-surface p-3">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('builder.v4.transportName')} required>
                      <Input value={transportName} onChange={e => onTransportNameChange(e.target.value)} />
                    </Field>
                    <Field label={t('builder.profile.desc')}>
                      <Input value={transportDesc} onChange={e => onTransportDescChange(e.target.value)} />
                    </Field>
                  </div>
                  <TransportEditor
                    value={transportDraft}
                    onChange={onTransportDraftChange}
                    onInvalidJsonChange={onTransportInvalidJsonChange}
                    schema={schemaTransport}
                  />
                  <div className="flex justify-end">
                    <Button size="xs" variant="primary" loading={busy === 'save-transport'} onClick={onSaveTransport}>
                      <Save className="h-3 w-3" />
                      {t('builder.v4.saveTransport')}
                    </Button>
                  </div>
                </div>
              )}
            </div>
          </DisclosurePanel>
        </CardContent>
      )}
    </Card>
  );
}
