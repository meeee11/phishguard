import type { RefObject } from 'react';
import { ArrowUpRight, History, Plus, Save, Sparkles, Trash2 } from 'lucide-react';
import {
  Badge, Button, Card, CardContent, CardHeader, CardTitle,
  Combobox, Field, Input, Segmented,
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
  endpointSectionRef?: RefObject<HTMLDivElement | null>;
}

export function BuilderRecipePanel({
  recipes, behaviors, packagings, allTransports, listeners,
  recipeId, recipeRevision, recipeName, recipeDesc, recipeArch, recipeOutput, recipeRefs,
  listenerId, callbackHost, callbackPort, dirty, busy,
  onSelectRecipe, onNewRecipe, onOpenHistory, onOpenAi, onDeleteRecipe,
  onNameChange, onDescChange, onOutputChange, onArchChange, onListenerChange,
  onCallbackHostChange, onCallbackPortChange, onRefsChange, onJumpToProfile, onSaveRecipe,
  endpointSectionRef,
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
            {rec && <Badge size="sm" tone="neutral">r{rec.revision}</Badge>}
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
        <Combobox
          size="sm"
          ariaLabel={ariaLabel}
          value={ref.id}
          placeholder={t('builder.recipe.selectPlaceholder')}
          onValueChange={id => {
            onRefsChange(prev => ({
              ...prev,
              [field]: { id, revision: 0, pin: 'latest' },
            }));
          }}
          options={list.map(p => ({
            value: p.id,
            label: p.name,
            badge: `r${p.revision}`,
            description: p.description || undefined,
            keywords: [p.name, p.description].filter(Boolean),
          }))}
        />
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
          <Combobox
            size="sm"
            className="w-60"
            ariaLabel={t('builder.v4.recipeSelect')}
            value={recipeId}
            placeholder={t('builder.v4.newRecipe')}
            searchPlaceholder={t('builder.v4.recipeSearchPh')}
            onValueChange={id => {
              const rec = recipes.find(r => r.id === id);
              if (rec) onSelectRecipe(rec);
            }}
            options={recipes.map(r => ({
              value: r.id,
              label: r.name,
              badge: `r${r.revision}`,
              description: r.output_name || r.description || undefined,
              keywords: [r.name, r.description, r.output_name, r.arch].filter(Boolean),
            }))}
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
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-xs font-semibold text-ink">{t('builder.v4.transportRef')}</span>
                {selectedTransport?.builtin ? (
                  <>
                    <Badge size="sm" tone="neutral">{t('builder.v4.builtinTag')}</Badge>
                    <span className="text-[11px] text-ink-muted">{t('builder.guide.transportBuiltinNote')}</span>
                  </>
                ) : selectedTransport ? (
                  <Badge size="sm" tone="neutral">r{selectedTransport.revision}</Badge>
                ) : null}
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
            <Combobox
              size="sm"
              ariaLabel={t('builder.v4.selectTransport')}
              value={selectedTransportId}
              onValueChange={id => {
                onRefsChange(prev => ({
                  ...prev,
                  transport: { id, revision: 0, pin: 'latest' },
                }));
              }}
              options={allTransports.map(tp => ({
                value: tp.id,
                label: tp.name,
                badge: tp.builtin ? t('builder.v4.builtinTag') : `r${tp.revision}`,
                keywords: [tp.name, tp.codec, tp.id].filter(Boolean),
              }))}
            />
          </div>
        </div>

        {/* Callback Endpoint Binding */}
        <div ref={endpointSectionRef} className="space-y-3 border-t border-border pt-4">
          <h4 className="text-xs font-semibold text-ink">{t('builder.v4.readyEndpoint')}</h4>
          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={t('builder.recipe.listener')}>
              <Combobox
                size="sm"
                ariaLabel={t('builder.recipe.listener')}
                value={listenerId}
                placeholder={t('builder.recipe.listenerNone')}
                emptyLabel={t('builder.recipe.listenerNone')}
                allowEmpty
                onValueChange={onListenerChange}
                options={listeners.map(l => ({
                  value: l.id,
                  label: `${l.name} · ${l.bind_addr}:${l.port}`,
                  badge: l.status === 'running' ? t('beacon.listenerRunning') : t('beacon.listenerStopped'),
                  keywords: [l.name, l.bind_addr, l.callback_host, String(l.port)].filter(Boolean),
                }))}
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
