import { useState } from 'react';
import {
  Copy, History, PanelLeftClose, PanelLeftOpen, Plus, Save, Sparkles, Trash2,
} from 'lucide-react';
import {
  Alert, Badge, Button, Card, CardContent, CardHeader, CardTitle, Field, Input,
} from '@/design-system';
import type { ProfileRecord, TransportProfileConfig } from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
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
  const [railCollapsed, setRailCollapsed] = useState(false);

  const builtins = allTransports.filter(x => x.builtin);

  return (
    <div className={cn('grid items-start gap-5', railCollapsed ? 'grid-cols-1' : 'lg:grid-cols-[272px_minmax(0,1fr)]')}>
      {!railCollapsed && (
        <Card className="lg:sticky lg:top-6">
          <CardHeader className="px-3.5 py-3">
            <CardTitle>{t('builder.tab.transport')}</CardTitle>
            <div className="flex items-center gap-1">
              <Button size="xs" variant="secondary" onClick={() => onNewTransport()}>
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
          <CardContent className="space-y-4 px-3 py-3">
            <div className="space-y-1.5">
              <div className="px-1 text-[11px] font-semibold text-ink-muted">{t('builder.v4.builtinGroup')}</div>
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
                      <Badge size="sm" tone="neutral">{t('builder.v4.builtinTag')}</Badge>
                    </div>
                    <div className="mt-0.5 font-mono text-[10px] text-ink-muted">{item.id}</div>
                  </button>
                );
              })}
            </div>

            <div className="space-y-1.5 border-t border-border pt-3">
              <div className="px-1 text-[11px] font-semibold text-ink-muted">{t('builder.v4.customGroup')}</div>
              {customTransports.length === 0 ? (
                <p className="px-2 py-4 text-center text-xs text-ink-muted">{t('builder.v4.emptyProfiles')}</p>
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
            <CardTitle>{isBuiltinView ? selectedId : (name || t('builder.v4.newTransport'))}</CardTitle>
            {isBuiltinView ? (
              <Badge size="sm" tone="neutral">{t('builder.v4.builtinTag')}</Badge>
            ) : revision ? (
              <Badge size="sm" tone="neutral">r{revision}</Badge>
            ) : (
              <Badge size="sm" tone="neutral">{t('builder.v4.unsaved')}</Badge>
            )}
            {!isBuiltinView && dirty && <Badge size="sm" tone="warning">{t('builder.v4.dirtyBadge')}</Badge>}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {isBuiltinView ? (
              <Button
                size="xs"
                variant="primary"
                onClick={() => onNewTransport({ ...draft, builtin: false }, t('builder.v4.customTransportCloneName', { codec: draft.codec }))}
              >
                <Copy className="h-3 w-3" />
                {t('builder.v4.cloneAsCustom')}
              </Button>
            ) : (
              <>
                <Button size="xs" variant="secondary" disabled={!selectedId} onClick={onOpenHistory}>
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
                  disabled={!selectedId || busy === `del:${selectedId}`}
                  title={t('common.delete')}
                  aria-label={t('common.delete')}
                  onClick={onDelete}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
                <Button size="xs" variant="primary" loading={busy === 'save-transport'} onClick={onSave}>
                  <Save className="h-3 w-3" />
                  {t('builder.v4.saveTransport')}
                </Button>
              </>
            )}
          </div>
        </CardHeader>

        <CardContent className="space-y-4">
          {isBuiltinView ? (
            <>
              <Alert tone="info" title={t('builder.v4.builtinReadonlyHint')} />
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
                  <div className="text-[11px] text-ink-muted">{t('builder.v4.codec')}</div>
                  <div className="mt-0.5 font-mono font-semibold text-ink">{draft.codec}</div>
                </div>
                <div>
                  <div className="text-[11px] text-ink-muted">{t('builder.v4.maxRetries')}</div>
                  <div className="mt-0.5 font-mono font-semibold text-ink">
                    {draft.response?.max_retries ?? 3} · {draft.response?.base_backoff_ms ?? 1000}–{draft.response?.max_backoff_ms ?? 30000} ms
                  </div>
                </div>
              </div>
            </>
          ) : (
            <>
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('builder.v4.transportName')} required>
                  <Input value={name} onChange={e => onNameChange(e.target.value)} />
                </Field>
                <Field label={t('builder.profile.desc')}>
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
        </CardContent>
      </Card>
    </div>
  );
}
