import { ArrowUpRight, History, Plus, Save, Sparkles, Trash2 } from 'lucide-react';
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

export interface TransportOption {
  id: string;
  name: string;
  revision: number;
  builtin: boolean;
  codec: string;
}

interface BuilderRecipePanelProps {
  recipes: BuildRecipe[];
  behaviors: Array<ProfileRecord<BehaviorProfileConfig>>;
  packagings: Array<ProfileRecord<PackagingProfileConfig>>;
  allTransports: TransportOption[];
  listeners: BeaconListener[];
  recipeId: string;
  recipeRevision?: number;
  recipeName: string;
  recipeDesc: string;
  recipeArch: 'x64' | 'x86';
  recipeOutput: string;
  recipeRefs: RecipeRefsDraft;
  listenerId: string;
  callbackHost: string;
  callbackPort: number;
  dirty: boolean;
  busy: string;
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
  onJumpToProfile: (kind: 'behavior' | 'packaging' | 'transport', id: string) => void;
  onSaveRecipe: () => void;
}

export function BuilderRecipePanel({
  recipes, behaviors, packagings, allTransports, listeners,
  recipeId, recipeRevision, recipeName, recipeDesc, recipeArch, recipeOutput, recipeRefs,
  listenerId, callbackHost, callbackPort, dirty, busy,
  onSelectRecipe, onNewRecipe, onOpenHistory, onOpenAi, onDeleteRecipe,
  onNameChange, onDescChange, onOutputChange, onArchChange, onListenerChange,
  onCallbackHostChange, onCallbackPortChange, onRefsChange, onJumpToProfile, onSaveRecipe,
}: BuilderRecipePanelProps) {
  const { t } = useT();

  const renderProfileRefRow = (
    field: 'behavior' | 'packaging',
    label: string,
    ariaLabel: string,
    list: Array<ProfileRecord<unknown>>,
  ) => {
    const ref = recipeRefs[field];
    const rec = list.find(p => p.id === ref.id);
    return (
      <div className="space-y-2 rounded-xl border border-border bg-surface-muted/20 p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <span className="text-xs font-semibold text-ink">{label}</span>
            {rec && ref.pin === 'pinned' && rec.revision > (ref.revision ?? 0) && (
              <Button
                size="xs"
                variant="secondary"
                onClick={() => onRefsChange(prev => ({
                  ...prev,
                  [field]: { ...prev[field], revision: rec.revision },
                }))}
              >
                {t('builder.v4.pinnedHint', { rev: ref.revision ?? 0, latest: rec.revision })}
              </Button>
            )}
            {rec && ref.pin === 'latest' && (
              <Badge size="sm" tone="info">{t('builder.v4.latestIs', { rev: rec.revision })}</Badge>
            )}
            {rec && ref.pin === 'pinned' && rec.revision <= (ref.revision ?? 0) && (
              <Badge size="sm" tone="neutral">r{ref.revision || rec.revision}</Badge>
            )}
          </div>
          <Button
            size="xs"
            variant="ghost"
            onClick={() => onJumpToProfile(field, ref.id)}
          >
            {t('builder.v4.editInTab')}
            <ArrowUpRight className="h-3 w-3" />
          </Button>
        </div>
        <div className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_128px]">
          <Select
            size="sm"
            ariaLabel={ariaLabel}
            value={ref.id}
            onValueChange={id => {
              const target = list.find(p => p.id === id);
              onRefsChange(prev => ({
                ...prev,
                [field]: {
                  id,
                  revision: target?.revision ?? 1,
                  pin: prev[field].id === id ? prev[field].pin : 'pinned',
                },
              }));
            }}
            options={[
              { value: '', label: t('builder.recipe.selectPlaceholder') },
              ...list.map(p => ({ value: p.id, label: `${p.name} (r${p.revision})` })),
            ]}
            allowEmpty
          />
          <Select
            size="sm"
            value={ref.pin}
            disabled={!ref.id}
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
    );
  };

  const selectedTransportId = recipeRefs.transport.id || 'builtin-https-raw@v1';
  const selectedTransport = allTransports.find(tp => tp.id === selectedTransportId);

  return (
    <Card>
      <CardHeader className="flex-wrap gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <CardTitle>{t('builder.recipe.title')}</CardTitle>
          {recipeRevision ? (
            <Badge size="sm" tone="neutral">r{recipeRevision}</Badge>
          ) : (
            <Badge size="sm" tone="neutral">{t('builder.v4.unsaved')}</Badge>
          )}
          <Badge size="sm" tone="info">{recipeArch}</Badge>
          {dirty && <Badge size="sm" tone="warning">{t('builder.v4.dirtyBadge')}</Badge>}
        </div>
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

      <CardContent className="space-y-5">
        {/* Basic Metadata */}
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('builder.recipe.name')} required>
            <Input value={recipeName} onChange={e => onNameChange(e.target.value)} placeholder={t('builder.recipe.namePh')} />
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

        {/* Declarative References */}
        <div className="space-y-2.5 border-t border-border pt-4">
          <div>
            <h4 className="text-xs font-semibold text-ink">{t('builder.v4.refs')}</h4>
            <p className="text-[11px] text-ink-muted">{t('builder.v4.recipeRefsHint')}</p>
          </div>
          {renderProfileRefRow('behavior', t('builder.v4.behaviorRef'), t('builder.v4.selectBehavior'), behaviors)}
          {renderProfileRefRow('packaging', t('builder.v4.packagingRef'), t('builder.v4.selectPackaging'), packagings)}

          {/* Transport Ref */}
          <div className="space-y-2 rounded-xl border border-border bg-surface-muted/20 p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <span className="text-xs font-semibold text-ink">{t('builder.v4.transportRef')}</span>
                {selectedTransport?.builtin ? (
                  <Badge size="sm" tone="neutral">{t('builder.v4.builtinTag')}</Badge>
                ) : selectedTransport && recipeRefs.transport.pin === 'pinned' && selectedTransport.revision > (recipeRefs.transport.revision ?? 0) ? (
                  <Button
                    size="xs"
                    variant="secondary"
                    onClick={() => onRefsChange(prev => ({
                      ...prev,
                      transport: { ...prev.transport, revision: selectedTransport.revision },
                    }))}
                  >
                    {t('builder.v4.pinnedHint', { rev: recipeRefs.transport.revision ?? 0, latest: selectedTransport.revision })}
                  </Button>
                ) : selectedTransport && recipeRefs.transport.pin === 'latest' ? (
                  <Badge size="sm" tone="info">{t('builder.v4.latestIs', { rev: selectedTransport.revision })}</Badge>
                ) : (
                  <Badge size="sm" tone="neutral">r{recipeRefs.transport.revision || 1}</Badge>
                )}
              </div>
              <Button
                size="xs"
                variant="ghost"
                onClick={() => onJumpToProfile('transport', selectedTransportId)}
              >
                {t('builder.v4.editInTab')}
                <ArrowUpRight className="h-3 w-3" />
              </Button>
            </div>
            <div className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_128px]">
              <Select
                size="sm"
                ariaLabel={t('builder.v4.selectTransport')}
                value={selectedTransportId}
                onValueChange={id => {
                  const opt = allTransports.find(x => x.id === id);
                  onRefsChange(prev => ({
                    ...prev,
                    transport: {
                      id,
                      revision: opt?.revision ?? 1,
                      pin: opt?.builtin ? 'pinned' : (prev.transport.id === id ? prev.transport.pin : 'pinned'),
                    },
                  }));
                }}
                options={allTransports.map(tp => ({
                  value: tp.id,
                  label: tp.builtin ? tp.name : `${tp.name} (r${tp.revision})`,
                }))}
              />
              <Select
                size="sm"
                value={recipeRefs.transport.pin}
                disabled={Boolean(selectedTransport?.builtin)}
                onValueChange={pin => onRefsChange(prev => ({
                  ...prev,
                  transport: {
                    ...prev.transport,
                    pin: pin as 'pinned' | 'latest',
                    revision: pin === 'latest' ? 0 : (selectedTransport?.revision ?? prev.transport.revision),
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

        {/* Callback Endpoint Binding */}
        <div className="space-y-3 border-t border-border pt-4">
          <h4 className="text-xs font-semibold text-ink">{t('builder.v4.readyEndpoint')}</h4>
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
        </div>

        {/* Save Bar */}
        <div className="flex items-center justify-end border-t border-border pt-3">
          <Button size="sm" variant="primary" loading={busy === 'save-recipe'} onClick={onSaveRecipe}>
            <Save className="h-3.5 w-3.5" />
            {recipeId ? t('builder.recipe.update') : t('builder.recipe.create')}
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}
