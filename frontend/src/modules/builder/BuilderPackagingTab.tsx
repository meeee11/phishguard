import { useMemo, useState } from 'react';
import {
  FolderTree, History, PanelLeftClose, PanelLeftOpen, Plus, Save, Sparkles, Trash2, Wand2,
} from 'lucide-react';
import {
  Alert, Badge, Button, Card, CardContent, CardHeader, CardTitle,
  Field, Input, Segmented, Textarea,
} from '@/design-system';
import type {
  CatalogResponse, PackagingProfileConfig, ProfileRecord,
} from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import type { BuilderEditorMode } from './builderShared';
import { PackagingEditor } from './PackagingEditor';
import { PACKAGING_QUICK_PRESETS, prettyJson, sampleDeliveryPath, schemaValidationErrors } from './builderShared';

interface BuilderPackagingTabProps {
  packagings: Array<ProfileRecord<PackagingProfileConfig>>;
  attachments: Array<{ id: string; name: string }>;
  catalog?: CatalogResponse;
  schema?: unknown;
  mode: BuilderEditorMode;
  editId: string;
  revision?: number;
  name: string;
  desc: string;
  draft: PackagingProfileConfig;
  text: string;
  dirty: boolean;
  busy: string;
  onSelectProfile: (rec?: ProfileRecord<PackagingProfileConfig>) => void;
  onOpenHistory: () => void;
  onOpenAi: () => void;
  onDelete: () => void;
  onNameChange: (v: string) => void;
  onDescChange: (v: string) => void;
  onModeChange: (mode: BuilderEditorMode) => void;
  onDraftChange: (cfg: PackagingProfileConfig) => void;
  onTextChange: (text: string) => void;
  onSave: () => void;
}

function tryParseJson(text: string): unknown {
  try { return JSON.parse(text); } catch { return null; }
}

export function BuilderPackagingTab({
  packagings, attachments, catalog, schema, mode, editId, revision, name, desc,
  draft, text, dirty, busy, onSelectProfile, onOpenHistory, onOpenAi, onDelete,
  onNameChange, onDescChange, onModeChange, onDraftChange, onTextChange, onSave,
}: BuilderPackagingTabProps) {
  const { t } = useT();
  const [search, setSearch] = useState('');
  const [railCollapsed, setRailCollapsed] = useState(false);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return packagings;
    return packagings.filter(p =>
      p.name.toLowerCase().includes(q) || p.description.toLowerCase().includes(q),
    );
  }, [packagings, search]);

  const parsedJson = mode === 'json' ? tryParseJson(text) : null;
  const jsonValid = Boolean(parsedJson);
  const liveSchemaErrors = mode === 'json' && parsedJson
    ? schemaValidationErrors(schema, parsedJson)
    : [];

  const previewDelivery = useMemo(() => {
    if (mode === 'json' && liveSchemaErrors.length === 0 && parsedJson && typeof parsedJson === 'object' && !Array.isArray(parsedJson)) {
      const candidate = (parsedJson as Partial<PackagingProfileConfig>).delivery;
      if (candidate && typeof candidate === 'object' && !Array.isArray(candidate) && Array.isArray(candidate.nodes)) {
        const safeNodes = candidate.nodes
          .filter((n): n is PackagingProfileConfig['delivery']['nodes'][number] => Boolean(n && typeof n === 'object' && !Array.isArray(n)))
          .map(n => ({
            id: typeof n.id === 'string' ? n.id : '',
            type: typeof n.type === 'string' ? n.type : '',
            filename: typeof n.filename === 'string' ? n.filename : undefined,
            directory: typeof n.directory === 'string' ? n.directory : undefined,
            name_transform: typeof n.name_transform === 'string' ? n.name_transform : undefined,
          }));
        const c = candidate.container && typeof candidate.container === 'object' && !Array.isArray(candidate.container)
          ? {
              type: typeof candidate.container.type === 'string' ? candidate.container.type : undefined,
              filename: typeof candidate.container.filename === 'string' ? candidate.container.filename : undefined,
              encryption: typeof candidate.container.encryption === 'string' ? candidate.container.encryption : undefined,
              password_mode: typeof candidate.container.password_mode === 'string' ? candidate.container.password_mode : undefined,
              password: typeof candidate.container.password === 'string' ? candidate.container.password : undefined,
            }
          : undefined;
        return {
          entry: typeof candidate.entry === 'string' ? candidate.entry : undefined,
          nodes: safeNodes,
          container: c,
        };
      }
    }
    return draft.delivery;
  }, [mode, liveSchemaErrors.length, parsedJson, draft.delivery]);

  const container = previewDelivery.container;
  const previewNodes = previewDelivery.nodes ?? [];
  const previewPaths = sampleDeliveryPath(
    previewNodes,
    'alice@example.test',
    container?.password_mode === 'per_target' ? 'PER-TARGET' : (container?.password || ''),
  );
  const entryId = previewDelivery.entry || previewNodes[0]?.id;

  return (
    <div className={cn('grid items-start gap-5', railCollapsed ? 'grid-cols-1' : 'lg:grid-cols-[272px_minmax(0,1fr)]')}>
      {!railCollapsed && (
        <Card className="lg:sticky lg:top-6">
          <CardHeader className="px-3.5 py-3">
            <CardTitle>{t('builder.tab.packaging')}</CardTitle>
            <div className="flex items-center gap-1">
              <Button size="xs" variant="secondary" onClick={() => onSelectProfile(undefined)}>
                <Plus className="h-3 w-3" />
                {t('builder.profile.new')}
              </Button>
              <Button
                size="iconSm"
                variant="ghost"
                title={t('builder.sidebar.collapse')}
                aria-label={t('builder.sidebar.collapse')}
                onClick={() => setRailCollapsed(true)}
              >
                <PanelLeftClose className="h-3.5 w-3.5" />
              </Button>
            </div>
          </CardHeader>
          <CardContent className="space-y-2.5 px-3 py-3">
            <Input
              value={search}
              onChange={e => setSearch(e.target.value)}
              placeholder={t('builder.v4.searchProfiles')}
              className="h-8 text-xs"
            />
            {filtered.length === 0 ? (
              <p className="px-2 py-6 text-center text-xs text-ink-muted">{t('builder.v4.emptyProfiles')}</p>
            ) : (
              <div className="max-h-[60vh] space-y-1.5 overflow-y-auto pr-0.5">
                {filtered.map(item => {
                  const active = item.id === editId;
                  const isZip = item.config.delivery?.container?.type === 'zip';
                  const nodesCount = item.config.delivery?.nodes?.length ?? 0;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => onSelectProfile(item)}
                      className={cn(
                        'w-full rounded-lg border px-3 py-2.5 text-left transition-colors',
                        active
                          ? 'border-brand-border bg-brand-soft/35'
                          : 'border-transparent bg-surface-muted/30 hover:border-border hover:bg-surface-hover/70',
                      )}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="truncate text-xs font-semibold text-ink">{item.name}</span>
                        <Badge size="sm" tone={active ? 'brand' : 'neutral'}>r{item.revision}</Badge>
                      </div>
                      <div className="mt-1 flex items-center gap-2 text-[11px] text-ink-muted">
                        <Badge size="sm" tone="neutral">{isZip ? 'ZIP' : 'EXE'}</Badge>
                        <span>{nodesCount} nodes</span>
                      </div>
                    </button>
                  );
                })}
              </div>
            )}
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader className="flex-wrap gap-2">
          <div className="flex flex-wrap items-center gap-2">
            {railCollapsed && (
              <Button
                size="iconSm"
                variant="ghost"
                title={t('builder.sidebar.expand')}
                aria-label={t('builder.sidebar.expand')}
                onClick={() => setRailCollapsed(false)}
              >
                <PanelLeftOpen className="h-3.5 w-3.5" />
              </Button>
            )}
            <CardTitle>{name || t('builder.v4.newProfile')}</CardTitle>
            {revision ? (
              <Badge size="sm" tone="neutral">r{revision}</Badge>
            ) : (
              <Badge size="sm" tone="neutral">{t('builder.v4.unsaved')}</Badge>
            )}
            {dirty && <Badge size="sm" tone="warning">{t('builder.v4.dirtyBadge')}</Badge>}
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button size="xs" variant="secondary" disabled={!editId} onClick={onOpenHistory}>
              <History className="h-3 w-3" />
              {t('builder.v4.revisionHistory')}
            </Button>
            <Button size="xs" variant="secondary" onClick={onOpenAi}>
              <Sparkles className="h-3 w-3" />
              {t('builder.v4.aiDraft')}
            </Button>
            <Button
              size="iconSm"
              variant="ghost"
              disabled={!editId || busy === `del:${editId}`}
              title={t('common.delete')}
              aria-label={t('common.delete')}
              onClick={onDelete}
            >
              <Trash2 className="h-3.5 w-3.5" />
            </Button>
            <Button size="xs" variant="primary" loading={busy === 'save-packaging'} onClick={onSave}>
              <Save className="h-3 w-3" />
              {t('builder.profile.save')}
            </Button>
          </div>
        </CardHeader>

        <CardContent className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('builder.profile.name')} required>
              <Input value={name} onChange={e => onNameChange(e.target.value)} />
            </Field>
            <Field label={t('builder.profile.desc')}>
              <Input value={desc} onChange={e => onDescChange(e.target.value)} />
            </Field>
          </div>

          {/* Quick Packaging Presets */}
          <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-border bg-surface-muted/20 px-3 py-2 text-xs">
            <span className="text-[11px] font-medium text-ink-muted">{t('builder.guide.presetBarLabel')}</span>
            {PACKAGING_QUICK_PRESETS.map(preset => (
              <Button
                key={preset.id}
                size="xs"
                variant="secondary"
                onClick={() => {
                  const cloned: PackagingProfileConfig = JSON.parse(JSON.stringify(preset.config)) as PackagingProfileConfig;
                  onDraftChange(cloned);
                  onTextChange(prettyJson(cloned));
                }}
              >
                {t(preset.labelKey)}
              </Button>
            ))}
          </div>

          {/* Live Delivery Tree Preview Strip */}
          <div className="rounded-xl border border-border bg-surface-muted/20 p-3">
            <div className="mb-2 flex items-center justify-between gap-2">
              <span className="flex items-center gap-1.5 text-xs font-semibold text-ink">
                <FolderTree className="h-3.5 w-3.5 text-brand" aria-hidden />
                {t('builder.v4.deliveryPreview')}
              </span>
              {container?.type === 'zip' && (
                <div className="flex items-center gap-1.5 font-mono text-[11px] text-ink-muted">
                  <span>ZIP · {container.filename || 'package.zip'}</span>
                  <Badge size="sm" tone={container.encryption === 'aes256' ? 'warning' : 'neutral'}>
                    {container.encryption || 'none'}
                  </Badge>
                </div>
              )}
            </div>
            <div className="grid gap-1 font-mono text-[11px] sm:grid-cols-2">
              {previewNodes.map((n, idx) => (
                <div key={n.id || idx} className="flex items-center justify-between gap-2 rounded bg-surface px-2 py-1">
                  <span className={cn('truncate', n.id === entryId ? 'font-semibold text-brand-ink' : 'text-ink-secondary')}>
                    {previewPaths[idx] ?? n.filename ?? n.id}
                  </span>
                  <Badge size="sm" tone={n.id === entryId ? 'brand' : 'neutral'}>{n.type}</Badge>
                </div>
              ))}
            </div>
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
            {mode === 'json' && (
              <div className="flex items-center gap-2">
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
              </div>
            )}
          </div>

          {mode === 'json' ? (
            <div className="space-y-2">
              <Textarea
                rows={16}
                className="font-mono text-xs"
                value={text}
                onChange={e => onTextChange(e.target.value)}
              />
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
              schema={schema}
            />
          )}
        </CardContent>
      </Card>
    </div>
  );
}
