import type { Dispatch, SetStateAction } from 'react';
import type { ICSInviteSpec } from '@/api/content';
import { Alert, Button, Field, Input, NumberInput, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { getIcsPresets, ICS_VARS } from './dynamicAttachmentPresets';

export interface DynamicIcsFormProps {
  isEditing: boolean;
  name: string;
  onNameChange: (name: string) => void;
  icsSpec: ICSInviteSpec;
  setIcsSpec: Dispatch<SetStateAction<ICSInviteSpec>>;
  icsLocalTime: string;
  onIcsLocalTimeChange: (value: string) => void;
}

export function DynamicIcsForm({
  isEditing, name, onNameChange, icsSpec, setIcsSpec, icsLocalTime, onIcsLocalTimeChange,
}: DynamicIcsFormProps) {
  const { t, locale } = useT();
  const icsPresets = getIcsPresets(locale);

  return (
    <div className="space-y-4">
      <Alert tone="info">
        {t('attachments.ics.nativeHint')}
      </Alert>

      {!isEditing && (
        <div className="rounded-lg border border-border bg-surface-muted/45 p-3">
          <div className="mb-2 text-[11px] font-medium text-ink-muted">{t('attachments.modal.presets')}</div>
          <div className="flex flex-wrap gap-1.5">
            {icsPresets.map(p => (
              <Button
                key={p.key}
                type="button"
                size="xs"
                variant={name === p.filename ? 'primary' : 'secondary'}
                onClick={() => { onNameChange(p.filename); setIcsSpec({ ...p.spec }); onIcsLocalTimeChange(''); }}
              >
                {t(p.key)}
              </Button>
            ))}
          </div>
        </div>
      )}

      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('attachments.modal.filename')} hint={t('attachments.modal.filenameHint')} required>
          <Input value={name} onChange={e => onNameChange(e.target.value)} placeholder="invite.ics" />
        </Field>
        <Field label={t('attachments.ics.summary')} required>
          <Input value={icsSpec.summary} onChange={e => setIcsSpec(s => ({ ...s, summary: e.target.value }))} />
        </Field>
      </div>

      <div className="grid gap-4 sm:grid-cols-3">
        <Field label={t('attachments.ics.startTime')}>
          <Input
            type="datetime-local"
            value={icsLocalTime}
            onChange={e => onIcsLocalTimeChange(e.target.value)}
          />
        </Field>
        <Field label={t('attachments.ics.durationMin')}>
          <NumberInput
            min={15}
            max={480}
            fallback={60}
            value={icsSpec.duration_min}
            onValueChange={v => setIcsSpec(s => ({ ...s, duration_min: v }))}
          />
        </Field>
        <Field label={t('attachments.ics.reminderMin')}>
          <NumberInput
            min={0}
            max={1440}
            fallback={0}
            value={icsSpec.reminder_min}
            onValueChange={v => setIcsSpec(s => ({ ...s, reminder_min: v }))}
          />
        </Field>
      </div>

      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('attachments.ics.organizerName')}>
          <Input value={icsSpec.organizer_name} onChange={e => setIcsSpec(s => ({ ...s, organizer_name: e.target.value }))} placeholder={t('attachments.ics.organizerNamePlaceholder')} />
        </Field>
        <Field label={t('attachments.ics.organizerEmail')}>
          <Input value={icsSpec.organizer_email} onChange={e => setIcsSpec(s => ({ ...s, organizer_email: e.target.value }))} placeholder="notice@corp.example" />
        </Field>
      </div>

      <Field label={t('attachments.ics.location')}>
        <Input value={icsSpec.location} onChange={e => setIcsSpec(s => ({ ...s, location: e.target.value }))} placeholder="{{.ClickURL}}" />
      </Field>

      <Field label={t('attachments.ics.description')}>
        <Textarea rows={4} value={icsSpec.description} onChange={e => setIcsSpec(s => ({ ...s, description: e.target.value }))} />
        <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
          <span>{t('attachments.modal.varsHint')}</span>
          {ICS_VARS.map(v => (
            <button
              key={v}
              type="button"
              onClick={() => setIcsSpec(s => ({ ...s, description: `${s.description}${s.description && !s.description.endsWith(' ') ? ' ' : ''}${v}` }))}
              className="rounded border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] text-ink-secondary hover:border-brand hover:text-brand-ink"
            >
              {v}
            </button>
          ))}
        </div>
      </Field>
    </div>
  );
}
