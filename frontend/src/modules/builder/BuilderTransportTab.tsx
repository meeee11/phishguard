import { Copy } from 'lucide-react';
import {
  Alert, Badge, Button, Field, Input,
} from '@/design-system';
import type { ProfileRecord, TransportProfileConfig } from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { BuilderProfileToolbarActions, BuilderRailLayout, BuilderRevisionBadges } from './BuilderRailLayout';
import type { TransportOption } from './BuilderRecipePanel';
import { TransportEditor } from './TransportEditor';

interface BuilderTransportTabProps {
  allTransports: TransportOption[];
  customTransports: Array<ProfileRecord<TransportProfileConfig>>;
  selectedId: string;
  isBuiltinView: boolean;
  revision?: number;
  name: string;
  desc: string;
  draft: TransportProfileConfig;
  dirty: boolean;
  schema?: unknown;
  busy: string;
  onSelectTransport: (id: string) => void;
  onNewTransport: (baseConfig?: TransportProfileConfig, baseLabel?: string) => void;
  onOpenHistory: () => void;
  onOpenAi: () => void;
  onDelete: () => void;
  onNameChange: (v: string) => void;
  onDescChange: (v: string) => void;
  onDraftChange: (cfg: TransportProfileConfig) => void;
  onInvalidJsonChange: (hasInvalid: boolean) => void;
  onSave: () => void;
}

export function BuilderTransportTab({
  allTransports, customTransports, selectedId, isBuiltinView, revision,
  name, desc, draft, dirty, schema, busy,
  onSelectTransport, onNewTransport, onOpenHistory, onOpenAi, onDelete,
  onNameChange, onDescChange, onDraftChange, onInvalidJsonChange, onSave,
}: BuilderTransportTabProps) {
  const { t } = useT();

  const builtins = allTransports.filter(x => x.builtin);

  return (
    <BuilderRailLayout
      railTitle={t('builder.tab.transport')}
      onNew={() => onNewTransport()}
      railContentClassName="space-y-4"
      railContent={(
        <>
          <div className="space-y-1.5">
            <div className="px-1 text-[11px] font-semibold text-ink-muted">{t('builder.builtinGroup')}</div>
            {builtins.map(item => {
              const active = selectedId === item.id;
              return (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => onSelectTransport(item.id)}
                  className={cn(
                    'w-full rounded-lg border px-3 py-2 text-left transition-colors',
                    active
                      ? 'border-brand-border bg-brand-soft/35'
                      : 'border-transparent bg-surface-muted/30 hover:border-border hover:bg-surface-hover/70',
                  )}
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="truncate text-xs font-semibold text-ink">{item.name}</span>
                    <Badge size="sm" tone="neutral">{t('builder.builtinTag')}</Badge>
                  </div>
                  <div className="mt-0.5 font-mono text-[10px] text-ink-muted">{item.id}</div>
                </button>
              );
            })}
          </div>

          <div className="space-y-1.5 border-t border-border pt-3">
            <div className="px-1 text-[11px] font-semibold text-ink-muted">{t('builder.customGroup')}</div>
            {customTransports.length === 0 ? (
              <p className="px-2 py-4 text-center text-xs text-ink-muted">{t('builder.emptyProfiles')}</p>
            ) : (
              customTransports.map(item => {
                const active = selectedId === item.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => onSelectTransport(item.id)}
                    className={cn(
                      'w-full rounded-lg border px-3 py-2 text-left transition-colors',
                      active
                        ? 'border-brand-border bg-brand-soft/35'
                        : 'border-transparent bg-surface-muted/30 hover:border-border hover:bg-surface-hover/70',
                    )}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate text-xs font-semibold text-ink">{item.name}</span>
                      <Badge size="sm" tone={active ? 'brand' : 'neutral'}>r{item.revision}</Badge>
                    </div>
                    <div className="mt-0.5 font-mono text-[10px] text-ink-muted">
                      {item.config.method || 'POST'} {item.config.path || '/api/v1/telemetry'} · {item.config.codec}
                    </div>
                  </button>
                );
              })
            )}
          </div>
        </>
      )}
      mainTitle={isBuiltinView ? selectedId : (name || t('builder.newTransport'))}
      mainBadges={isBuiltinView
        ? <Badge size="sm" tone="neutral">{t('builder.builtinTag')}</Badge>
        : <BuilderRevisionBadges revision={revision ?? 0} dirty={dirty} />}
      mainActions={isBuiltinView ? (
        <Button
          size="xs"
          variant="primary"
          onClick={() => onNewTransport({ ...draft, builtin: false }, t('builder.customTransportCloneName', { codec: draft.codec }))}
        >
          <Copy className="h-3 w-3" />
          {t('builder.cloneAsCustom')}
        </Button>
      ) : (
        <BuilderProfileToolbarActions
          hasId={Boolean(selectedId)}
          deleting={busy === `del:${selectedId}`}
          saving={busy === 'save-transport'}
          aiLabel={t('builder.aiDraft')}
          saveLabel={t('builder.saveTransport')}
          onOpenHistory={onOpenHistory}
          onOpenAi={onOpenAi}
          onDelete={onDelete}
          onSave={onSave}
        />
      )}
      mainContentClassName="space-y-4"
    >
          {isBuiltinView ? (
            <>
              <Alert tone="info" title={t('builder.builtinReadonlyHint')} />
              <div className="grid gap-3 rounded-xl border border-border bg-surface-muted/20 p-4 text-xs sm:grid-cols-2 lg:grid-cols-4">
                <div>
                  <div className="text-[11px] text-ink-muted">{t('builder.agent.wireMethod')}</div>
                  <div className="mt-0.5 font-mono font-semibold text-ink">{draft.method || 'POST'}</div>
                </div>
                <div>
                  <div className="text-[11px] text-ink-muted">{t('builder.agent.wirePath')}</div>
                  <div className="mt-0.5 font-mono font-semibold text-ink">{draft.path || '/api/v1/telemetry'}</div>
                </div>
                <div>
                  <div className="text-[11px] text-ink-muted">{t('builder.codec')}</div>
                  <div className="mt-0.5 font-mono font-semibold text-ink">{draft.codec}</div>
                </div>
                <div>
                  <div className="text-[11px] text-ink-muted">{t('builder.maxRetries')}</div>
                  <div className="mt-0.5 font-mono font-semibold text-ink">
                    {draft.response?.max_retries ?? 3} · {draft.response?.base_backoff_ms ?? 1000}–{draft.response?.max_backoff_ms ?? 30000} ms
                  </div>
                </div>
              </div>
            </>
          ) : (
            <>
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('builder.transportName')} required>
                  <Input value={name} onChange={e => onNameChange(e.target.value)} />
                </Field>
                <Field label={t('common.description')}>
                  <Input value={desc} onChange={e => onDescChange(e.target.value)} />
                </Field>
              </div>
              <TransportEditor
                value={draft}
                onChange={onDraftChange}
                onInvalidJsonChange={onInvalidJsonChange}
                schema={schema}
              />
            </>
          )}
    </BuilderRailLayout>
  );
}
