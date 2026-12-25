import { ChevronDown, History, Plus, Save, Sparkles, Trash2 } from 'lucide-react';
import {
  Badge, Button, Card, CardContent, CardHeader, CardTitle,
  Field, Input, Segmented, Select,
} from '@/design-system';
import type {
  BehaviorProfileConfig, BuildRecipe,
  PackagingProfileConfig, ProfileRecord, ResourceRef,
} from '@/api/builder';
import type { BeaconListener } from '@/api/beacon';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

export interface RecipeRefsDraft {
  behavior: ResourceRef;
  packaging: ResourceRef;
  transport: ResourceRef;
}

export interface BuildResultSummary {
  filename: string;
  payloadId: string;
  sha256: string;
  hitTier: string;
  durationMs: number;
  password: string;
}

interface BuilderStepRecipeCardProps {
  recipes: BuildRecipe[];
  behaviors: Array<ProfileRecord<BehaviorProfileConfig>>;
  packagings: Array<ProfileRecord<PackagingProfileConfig>>;
  listeners: BeaconListener[];
  recipeId: string;
  recipeRevision?: number;
  recipeName: string;
  recipeDesc: string;
  recipeArch: 'x64' | 'x86';
  recipeOutput: string;
  recipeRefs: RecipeRefsDraft;
  selectedTransportId: string;
  listenerId: string;
  callbackHost: string;
  callbackPort: number;
  dirty: boolean;
  collapsed: boolean;
  busy: string;
  onToggleCollapse: () => void;
  onSelectRecipe: (recipe: BuildRecipe) => void;
  onNewRecipe: () => void;
  onOpenHistory: () => void;
  onOpenAi: () => void;
  onDeleteRecipe: () => void;
  onNameChange: (v: string) => void;
  onDescChange: (v: string) => void;
  onOutputChange: (v: string) => void;
  onArchChange: (arch: 'x64' | 'x86') => void;
  onListenerChange: (id: string) => void;
  onCallbackHostChange: (v: string) => void;
  onCallbackPortChange: (v: number) => void;
  onRefsChange: (updater: (prev: RecipeRefsDraft) => RecipeRefsDraft) => void;
  onSaveRecipe: () => void;
}

export function BuilderStepRecipeCard({
  recipes, behaviors, packagings, listeners,
  recipeId, recipeRevision, recipeName, recipeDesc, recipeArch, recipeOutput, recipeRefs,
  selectedTransportId, listenerId, callbackHost, callbackPort, dirty, collapsed, busy,
  onToggleCollapse, onSelectRecipe, onNewRecipe, onOpenHistory, onOpenAi, onDeleteRecipe,
  onNameChange, onDescChange, onOutputChange, onArchChange, onListenerChange,
  onCallbackHostChange, onCallbackPortChange, onRefsChange, onSaveRecipe,
}: BuilderStepRecipeCardProps) {
  const { t } = useT();

  const renderRefRow = (
    labelKey: 'builder.v4.behaviorRef' | 'builder.v4.packagingRef',
    field: 'behavior' | 'packaging',
    list: Array<ProfileRecord<unknown>>,
  ) => {
    const ref = recipeRefs[field];
    if (!ref.id) return null;
    const rec = list.find(p => p.id === ref.id);
    return (
      <div className="space-y-1.5 rounded-lg border border-border bg-surface-muted/25 p-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs font-medium text-ink">{t(labelKey)} · {rec?.name ?? ref.id}</span>
          <div className="flex items-center gap-1.5">
            {rec && ref.pin === 'pinned' && rec.revision > (ref.revision ?? 0) && (
              <Button
                size="xs"
                variant="secondary"
                onClick={() => onRefsChange(prev => ({ ...prev, [field]: { ...prev[field], revision: rec.revision } }))}
              >
                {t('builder.v4.pinnedHint', { rev: ref.revision ?? 0, latest: rec.revision })}
              </Button>
            )}
            {rec && ref.pin === 'latest' && (
              <Badge size="sm" tone="info">{t('builder.v4.latestIs', { rev: rec.revision })}</Badge>
            )}
            <Select
              size="sm"
              className="w-28"
              value={ref.pin}
              onValueChange={pin => onRefsChange(prev => ({
                ...prev,
                [field]: {
                  ...prev[field],
                  pin: pin as 'pinned' | 'latest',
                  revision: pin === 'latest' ? 0 : (rec?.revision ?? prev[field].revision),
                },
              }))}
              options={[
                { value: 'pinned', label: t('builder.v4.pinPinned') },
                { value: 'latest', label: t('builder.v4.pinLatest') },
              ]}
            />
          </div>
        </div>
      </div>
    );
  };

  return (
    <Card id="builder-step-3">
      <CardHeader className="flex-wrap gap-2">
        <button
          type="button"
          aria-expanded={!collapsed}
          onClick={onToggleCollapse}
          className="group flex items-center gap-2 rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/50"
        >
          <span className="flex h-6 w-6 items-center justify-center rounded-full bg-brand text-[11px] font-semibold text-on-brand">3</span>
          <CardTitle>{t('builder.v4.step3')}</CardTitle>
          {recipeRevision ? (
            <Badge size="sm" tone="neutral">r{recipeRevision}</Badge>
          ) : (
            <Badge size="sm" tone="neutral">{t('builder.v4.unsaved')}</Badge>
          )}
          <Badge size="sm" tone="info">{recipeArch}</Badge>
          {dirty && <Badge size="sm" tone="warning">{t('builder.v4.dirtyBadge')}</Badge>}
          <ChevronDown
            className={cn('h-4 w-4 text-ink-muted transition-transform duration-150', !collapsed && 'rotate-180')}
            aria-hidden
          />
        </button>
        <div className="flex flex-wrap items-center gap-1.5">
          <Select
            size="sm"
            className="w-52"
            ariaLabel={t('builder.v4.recipeSelect')}
            value={recipeId}
            onValueChange={id => {
              const rec = recipes.find(r => r.id === id);
              if (rec) onSelectRecipe(rec);
            }}
            options={[
              ...(recipeId ? [] : [{ value: '', label: t('builder.v4.newRecipe') }]),
              ...recipes.map(r => ({ value: r.id, label: `${r.name} (r${r.revision})` })),
            ]}
            allowEmpty
          />
          <Button size="xs" variant="secondary" onClick={onNewRecipe}>
            <Plus className="h-3 w-3" />
            {t('builder.v4.newRecipe')}
          </Button>
          <Button size="xs" variant="secondary" disabled={!recipeId} onClick={onOpenHistory}>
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
            disabled={!recipeId}
            title={t('common.delete')}
            aria-label={t('common.delete')}
            onClick={onDeleteRecipe}
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      </CardHeader>
      {!collapsed && (
        <CardContent className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Field label={t('builder.recipe.name')} required>
              <Input value={recipeName} onChange={e => onNameChange(e.target.value)} />
            </Field>
            <Field label={t('builder.recipe.desc')}>
              <Input value={recipeDesc} onChange={e => onDescChange(e.target.value)} />
            </Field>
            <Field label={t('builder.recipe.outputName')}>
              <Input value={recipeOutput} onChange={e => onOutputChange(e.target.value)} />
            </Field>
            <Field label={t('builder.recipe.arch')}>
              <Segmented<'x64' | 'x86'>
                size="sm"
                ariaLabel={t('builder.recipe.arch')}
                value={recipeArch}
                onChange={onArchChange}
                options={[{ value: 'x64', label: 'x64' }, { value: 'x86', label: 'x86' }]}
              />
            </Field>
          </div>

          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={t('builder.recipe.listener')}>
              <Select
                size="sm"
                ariaLabel={t('builder.recipe.listener')}
                value={listenerId}
                onValueChange={onListenerChange}
                options={[
                  { value: '', label: t('builder.recipe.listenerNone') },
                  ...listeners.map(l => ({ value: l.id, label: `${l.name} · ${l.bind_addr}:${l.port}` })),
                ]}
                allowEmpty
              />
            </Field>
            <Field label={t('builder.recipe.callbackHost')}>
              <Input value={callbackHost} onChange={e => onCallbackHostChange(e.target.value)} placeholder={t('builder.recipe.callbackHostPh')} />
            </Field>
            <Field label={t('builder.recipe.callbackPort')}>
              <Input type="number" min={0} max={65535} value={String(callbackPort || '')} onChange={e => onCallbackPortChange(Number(e.target.value) || 0)} />
            </Field>
          </div>

          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h4 className="text-xs font-semibold text-ink">{t('builder.v4.refs')}</h4>
              <Button size="xs" variant="primary" loading={busy === 'save-recipe'} onClick={onSaveRecipe}>
                <Save className="h-3 w-3" />
                {recipeId ? t('builder.recipe.update') : t('builder.recipe.create')}
              </Button>
            </div>
            {renderRefRow('builder.v4.behaviorRef', 'behavior', behaviors)}
            {renderRefRow('builder.v4.packagingRef', 'packaging', packagings)}
            <div className="rounded-lg border border-border bg-surface-muted/25 p-2.5 text-xs text-ink-secondary">
              {t('builder.v4.transportRef')} · {selectedTransportId} · r{recipeRefs.transport.revision || 1} · {recipeRefs.transport.pin}
            </div>
          </div>
        </CardContent>
      )}
    </Card>
  );
}
