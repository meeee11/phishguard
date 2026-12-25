import { useMemo, useState } from 'react';
import {
  History, PanelLeftClose, PanelLeftOpen, Plus, Save, Sparkles, Trash2,
} from 'lucide-react';
import {
  Badge, Button, Card, CardContent, CardHeader, CardTitle, Field, Input,
} from '@/design-system';
import type { BehaviorProfileConfig, ProfileRecord } from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { BehaviorEditor } from './BehaviorEditor';

interface BuilderBehaviorTabProps {
  behaviors: Array<ProfileRecord<BehaviorProfileConfig>>;
  editId: string;
  revision?: number;
  name: string;
  desc: string;
  draft: BehaviorProfileConfig;
  dirty: boolean;
  busy: string;
  onSelectProfile: (rec?: ProfileRecord<BehaviorProfileConfig>) => void;
  onOpenHistory: () => void;
  onOpenAi: () => void;
  onDelete: () => void;
  onNameChange: (v: string) => void;
  onDescChange: (v: string) => void;
  onDraftChange: (cfg: BehaviorProfileConfig) => void;
  onSave: () => void;
}

export function BuilderBehaviorTab({
  behaviors, editId, revision, name, desc, draft, dirty, busy,
  onSelectProfile, onOpenHistory, onOpenAi, onDelete,
  onNameChange, onDescChange, onDraftChange, onSave,
}: BuilderBehaviorTabProps) {
  const { t } = useT();
  const [search, setSearch] = useState('');
  const [railCollapsed, setRailCollapsed] = useState(false);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return behaviors;
    return behaviors.filter(b =>
      b.name.toLowerCase().includes(q) || b.description.toLowerCase().includes(q),
    );
  }, [behaviors, search]);

  return (
    <div className={cn('grid items-start gap-5', railCollapsed ? 'grid-cols-1' : 'lg:grid-cols-[272px_minmax(0,1fr)]')}>
      {!railCollapsed && (
        <Card className="lg:sticky lg:top-6">
          <CardHeader className="px-3.5 py-3">
            <CardTitle>{t('builder.tab.behavior')}</CardTitle>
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
                  const src = item.config.custom_source ?? '';
                  const isCustom = item.config.source_mode === 'custom' && src.trim().length > 0;
                  const lines = isCustom ? src.split(/\r?\n/).length : 0;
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
                        {isCustom ? (
                          <>
                            <Badge size="sm" tone="info">C++</Badge>
                            <span>{t('builder.v4.cppLines', { count: lines })}</span>
                          </>
                        ) : (
                          <Badge size="sm" tone="neutral">{t('builder.v4.cppLegacyTag')}</Badge>
                        )}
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
              {t('builder.v4.aiCppTitle')}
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
            <Button size="xs" variant="primary" loading={busy === 'save-behavior'} onClick={onSave}>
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

          <BehaviorEditor
            value={draft}
            onChange={onDraftChange}
          />
        </CardContent>
      </Card>
    </div>
  );
}
