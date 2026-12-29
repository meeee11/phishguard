import { History, Plus, Save, Sparkles, Trash2 } from 'lucide-react';
import {
  Badge, Button, Card, CardContent, Field, Input, Select,
} from '@/design-system';
import type { BehaviorProfileConfig, ProfileRecord, RuntimeHeader } from '@/api/builder';
import { useT } from '@/i18n';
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
  builtinHeaders: RuntimeHeader[];
  customHeaders: RuntimeHeader[];
  onOpenHeaders: (headerName?: string, builtin?: boolean) => void;
  onSelectProfile: (rec?: ProfileRecord<BehaviorProfileConfig>) => void;
  onOpenHistory: () => void;
  onOpenAi: () => void;
  onDelete: () => void;
  onNameChange: (v: string) => void;
  onDescChange: (v: string) => void;
  onDraftChange: (cfg: BehaviorProfileConfig) => void;
  onSave: () => void;
}

const NEW_PROFILE_VALUE = '__new_behavior__';

export function BuilderBehaviorTab({
  behaviors, editId, revision, name, desc, draft, dirty, busy,
  builtinHeaders, customHeaders, onOpenHeaders,
  onSelectProfile, onOpenHistory, onOpenAi, onDelete,
  onNameChange, onDescChange, onDraftChange, onSave,
}: BuilderBehaviorTabProps) {
  const { t } = useT();
  const pickerValue = editId && behaviors.some(b => b.id === editId) ? editId : NEW_PROFILE_VALUE;
  const options = [
    ...behaviors.map(b => ({ value: b.id, label: `${b.name} (r${b.revision})` })),
    ...(pickerValue === NEW_PROFILE_VALUE ? [{ value: NEW_PROFILE_VALUE, label: t('builder.v4.newProfile') }] : []),
  ];

  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-semibold text-ink-muted">{t('builder.tab.behavior')}</span>
            <Select
              size="sm"
              className="w-[240px]"
              value={pickerValue}
              ariaLabel={t('builder.ide.profilePickerLabel')}
              onValueChange={id => {
                if (id === NEW_PROFILE_VALUE) onSelectProfile(undefined);
                else onSelectProfile(behaviors.find(b => b.id === id));
              }}
              options={options}
            />
            <Button size="xs" variant="secondary" onClick={() => onSelectProfile(undefined)}>
              <Plus className="h-3 w-3" />
              {t('builder.profile.new')}
            </Button>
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
        </div>

        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('builder.profile.name')} required>
            <Input value={name} onChange={e => onNameChange(e.target.value)} className="h-9 text-xs" />
          </Field>
          <Field label={t('builder.profile.desc')}>
            <Input value={desc} onChange={e => onDescChange(e.target.value)} className="h-9 text-xs" />
          </Field>
        </div>

        <BehaviorEditor
          key={editId || NEW_PROFILE_VALUE}
          value={draft}
          onChange={onDraftChange}
          builtinHeaders={builtinHeaders}
          customHeaders={customHeaders}
          onOpenHeaders={onOpenHeaders}
        />
      </CardContent>
    </Card>
  );
}
