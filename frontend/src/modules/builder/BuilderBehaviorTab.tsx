import { Plus } from 'lucide-react';
import {
  Button, Card, CardContent, Combobox, Field, Input,
} from '@/design-system';
import type { BehaviorProfileConfig, ProfileRecord, RuntimeHeader } from '@/api/builder';
import { useT } from '@/i18n';
import { BehaviorEditor } from './BehaviorEditor';
import { BuilderProfileToolbarActions, BuilderRevisionBadges } from './BuilderRailLayout';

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
  const selectedId = editId && behaviors.some(b => b.id === editId) ? editId : '';
  const options = behaviors.map(b => ({
    value: b.id,
    label: b.name,
    badge: `r${b.revision}`,
    description: b.description || undefined,
    keywords: [b.name, b.description].filter(Boolean),
  }));

  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-semibold text-ink-muted">{t('builder.tab.behavior')}</span>
            <Combobox
              size="sm"
              className="w-[260px]"
              value={selectedId}
              placeholder={t('builder.newProfile')}
              ariaLabel={t('builder.ide.profilePickerLabel')}
              onValueChange={id => {
                const hit = behaviors.find(b => b.id === id);
                if (hit) onSelectProfile(hit);
              }}
              options={options}
            />
            <Button size="xs" variant="secondary" onClick={() => onSelectProfile(undefined)}>
              <Plus className="h-3 w-3" />
              {t('builder.profile.new')}
            </Button>
            <BuilderRevisionBadges revision={revision ?? 0} dirty={dirty} />
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <BuilderProfileToolbarActions
              hasId={Boolean(editId)}
              deleting={busy === `del:${editId}`}
              saving={busy === 'save-behavior'}
              aiLabel={t('builder.aiCppTitle')}
              saveLabel={t('builder.profile.save')}
              onOpenHistory={onOpenHistory}
              onOpenAi={onOpenAi}
              onDelete={onDelete}
              onSave={onSave}
            />
          </div>
        </div>

        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('builder.profile.name')} required>
            <Input value={name} onChange={e => onNameChange(e.target.value)} className="h-9 text-xs" />
          </Field>
          <Field label={t('common.description')}>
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
