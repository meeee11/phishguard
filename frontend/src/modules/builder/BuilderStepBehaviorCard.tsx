import {
  ChevronDown, History, Plus, Save, Sparkles, Trash2, Wand2,
} from 'lucide-react';
import {
  Alert, Badge, Button, Card, CardContent, CardHeader, CardTitle,
  Field, Input, Segmented, Select, Textarea,
} from '@/design-system';
import type {
  BehaviorProfileConfig, CatalogResponse, ProfileRecord,
} from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { BehaviorEditor } from './BehaviorEditor';
import { prettyJson, schemaValidationErrors } from './builderShared';

export type BuilderEditorMode = 'visual' | 'json';

interface BuilderStepBehaviorCardProps {
  behaviors: Array<ProfileRecord<BehaviorProfileConfig>>;
  catalog?: CatalogResponse;
  schema?: unknown;
  mode: BuilderEditorMode;
  editId: string;
  revision?: number;
  name: string;
  desc: string;
  draft: BehaviorProfileConfig;
  text: string;
  dirty: boolean;
  collapsed: boolean;
  busy: string;
  onToggleCollapse: () => void;
  onSelectProfile: (rec?: ProfileRecord<BehaviorProfileConfig>) => void;
  onOpenHistory: () => void;
  onOpenAi: () => void;
  onDelete: () => void;
  onNameChange: (v: string) => void;
  onDescChange: (v: string) => void;
  onModeChange: (mode: BuilderEditorMode) => void;
  onDraftChange: (cfg: BehaviorProfileConfig) => void;
  onTextChange: (text: string) => void;
  onInvalidJsonChange: (hasInvalid: boolean) => void;
  onSave: () => void;
}

function tryParseJson(text: string): unknown {
  try { return JSON.parse(text); } catch { return null; }
}

export function BuilderStepBehaviorCard({
  behaviors, catalog, schema, mode, editId, revision, name, desc, draft, text,
  dirty, collapsed, busy, onToggleCollapse, onSelectProfile, onOpenHistory,
  onOpenAi, onDelete, onNameChange, onDescChange, onModeChange, onDraftChange,
  onTextChange, onInvalidJsonChange, onSave,
}: BuilderStepBehaviorCardProps) {
  const { t } = useT();
  const parsedJson = mode === 'json' ? tryParseJson(text) : null;
  const jsonValid = Boolean(parsedJson);
  const liveSchemaErrors = mode === 'json' && parsedJson
    ? schemaValidationErrors(schema, parsedJson)
    : [];

  return (
    <Card id="builder-step-1">
      <CardHeader className="flex-wrap gap-2">
        <button
          type="button"
          aria-expanded={!collapsed}
          onClick={onToggleCollapse}
          className="group flex items-center gap-2 rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/50"
        >
          <span className="flex h-6 w-6 items-center justify-center rounded-full bg-brand text-[11px] font-semibold text-on-brand">1</span>
          <CardTitle>{t('builder.v4.step1')}</CardTitle>
          {revision ? (
            <Badge size="sm" tone="neutral">r{revision}</Badge>
          ) : (
            <Badge size="sm" tone="neutral">{t('builder.v4.unsaved')}</Badge>
          )}
          {dirty && <Badge size="sm" tone="warning">{t('builder.v4.dirtyBadge')}</Badge>}
          {collapsed && (
            <span className="hidden text-xs text-ink-muted sm:inline">
              · {name || t('builder.v4.newProfile')} ({(draft.modules ?? []).length} / {(draft.actions ?? []).length})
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
            ariaLabel={t('builder.v4.selectBehavior')}
            value={editId}
            onValueChange={id => onSelectProfile(behaviors.find(b => b.id === id))}
            options={[
              ...(editId ? [] : [{ value: '', label: t('builder.v4.newProfile') }]),
              ...behaviors.map(b => ({ value: b.id, label: `${b.name} (r${b.revision})` })),
            ]}
            allowEmpty
          />
          <Button size="xs" variant="secondary" onClick={() => onSelectProfile(undefined)}>
            <Plus className="h-3 w-3" />
            {t('builder.profile.new')}
          </Button>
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
              <Button size="xs" variant="primary" loading={busy === 'save-behavior'} onClick={onSave}>
                <Save className="h-3 w-3" />
                {t('builder.profile.save')}
              </Button>
            </div>
          </div>
          {mode === 'json' ? (
            <div className="space-y-2">
              <Textarea
                rows={14}
                className="font-mono text-xs"
                value={text}
                onChange={e => onTextChange(e.target.value)}
              />
              {liveSchemaErrors.length > 0 && (
                <Alert tone="warning" title={liveSchemaErrors[0] ?? ''} />
              )}
            </div>
          ) : (
            <BehaviorEditor
              value={draft}
              onChange={onDraftChange}
              onInvalidJsonChange={onInvalidJsonChange}
              catalog={catalog}
              schema={schema}
            />
          )}
        </CardContent>
      )}
    </Card>
  );
}
