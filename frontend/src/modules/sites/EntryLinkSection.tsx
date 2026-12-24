import { AlertTriangle, Info, Link2, Plus, X } from 'lucide-react';
import { Alert, Button, CopyButton, Field, IconButton, Input, SectionCard, Segmented, Switch } from '@/design-system';
import { useT } from '@/i18n';
import {
  type EntryLinkDraft,
  type EntryLinkFormatRow,
  type EntryLinkSessionMode,
  type EntryLinkValidation,
  upsertEntryLinkFormat,
} from './entryLinkDraft';
import { DashedNotice } from './siteUi';

const SAMPLE_TOKEN = 'k8m2p9x4';

function buildEntryLinkPreview(template: string, siteBaseUrl: string, sampleEntryPath: string): string {
  const entry = sampleEntryPath.startsWith('/') ? sampleEntryPath : `/${sampleEntryPath}`;
  const replaced = template
    .replace(/\{entry\}/g, entry)
    .replace(/\{token\}/g, SAMPLE_TOKEN);
  if (/^https?:\/\//i.test(replaced)) return replaced;
  const path = replaced.startsWith('/') ? replaced : `/${replaced}`;
  const base = siteBaseUrl.replace(/\/+$/, '');
  return base ? `${base}${path}` : path;
}

interface EntryLinkSectionProps {
  value: EntryLinkDraft;
  validation: EntryLinkValidation;
  onChange: (updater: (prev: EntryLinkDraft) => EntryLinkDraft) => void;
  siteBaseUrl?: string;
  sampleEntryPath?: string;
}

export function EntryLinkSection({
  value,
  validation,
  onChange,
  siteBaseUrl = '',
  sampleEntryPath = '/portal',
}: EntryLinkSectionProps) {
  const { t } = useT();
  const addFormat = (name = '', template = '') =>
    onChange(el => upsertEntryLinkFormat(el, name, template));
  const updateFormat = (key: number, patch: Partial<Omit<EntryLinkFormatRow, '_key'>>) =>
    onChange(el => ({ ...el, formats: el.formats.map(f => (f._key === key ? { ...f, ...patch } : f)) }));
  const removeFormat = (key: number) =>
    onChange(el => ({ ...el, formats: el.formats.filter(f => f._key !== key) }));

  return (
    <SectionCard
      icon={<Link2 className="h-4 w-4 text-brand" />}
      title={t('sites.config.entryLinkTitle')}
      description={t('sites.config.entryLinkDesc')}
      contentClassName="space-y-4"
    >
      <Switch
        checked={value.enabled}
        onCheckedChange={enabled => onChange(el => ({ ...el, enabled }))}
        label={t('sites.config.entryLinkEnable')}
        className="text-xs text-ink-secondary"
      />
      {value.enabled && (
        <>
          <div className="flex flex-wrap items-end gap-4">
            <Field label={t('sites.config.entryLinkSessionMode')}>
              <Segmented<EntryLinkSessionMode>
                size="sm"
                value={value.session_mode}
                onChange={session_mode => onChange(el => ({ ...el, session_mode }))}
                options={[
                  { value: 'url', label: t('sites.config.entryLinkModeUrl') },
                  { value: 'cookie', label: t('sites.config.entryLinkModeCookie') },
                ]}
              />
            </Field>
            {value.session_mode === 'url' && (
              <Field label={t('sites.config.entryLinkUrlParam')}>
                <Input
                  value={value.url_param}
                  onChange={e => onChange(el => ({ ...el, url_param: e.target.value }))}
                  placeholder="t"
                  className="h-8 w-40 font-mono text-xs"
                />
              </Field>
            )}
          </div>
          <div className="space-y-2.5">
            {value.formats.length === 0 && (
              <DashedNotice className="py-3">{t('sites.config.entryLinkNoFormats')}</DashedNotice>
            )}
            {value.formats.map(row => {
              const name = row.name.trim();
              const tpl = row.template.trim();
              const isDup = Boolean(name) && value.formats.filter(r => r.name.trim() === name).length > 1;
              const nameMissing = !name && Boolean(tpl);
              const tplMissing = Boolean(name) && !tpl;
              const previewUrl = name && tpl && !isDup
                ? buildEntryLinkPreview(tpl, siteBaseUrl, sampleEntryPath || '/portal')
                : '';
              const emailVarTag = name === 'default' ? '{{.ClickURL}}' : `{{.ClickURL:${name}}}`;
              return (
                <div key={row._key} className="space-y-1.5">
                  <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,3fr)_auto] items-center gap-2">
                    <Input
                      value={row.name}
                      hasError={isDup || nameMissing}
                      aria-label={t('sites.config.entryLinkNamePlaceholder')}
                      onChange={e => updateFormat(row._key, { name: e.target.value })}
                      placeholder={t('sites.config.entryLinkNamePlaceholder')}
                      className="h-8 font-mono text-xs"
                    />
                    <Input
                      value={row.template}
                      hasError={tplMissing}
                      aria-label={t('sites.config.entryLinkTemplatePlaceholder')}
                      onChange={e => updateFormat(row._key, { template: e.target.value })}
                      placeholder={t('sites.config.entryLinkTemplatePlaceholder')}
                      className="h-8 font-mono text-xs"
                    />
                    <IconButton label={t('common.delete')} onClick={() => removeFormat(row._key)}><X className="h-3.5 w-3.5 text-ink-muted" /></IconButton>
                  </div>
                  {previewUrl && (
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/70 bg-surface-muted/35 px-2.5 py-1 text-[11px]">
                      <div className="flex min-w-0 flex-1 items-center gap-1.5">
                        <span className="shrink-0 text-ink-muted">{t('sites.config.entryLinkPreview')}</span>
                        <code className="truncate font-mono text-ink-secondary" title={previewUrl}>{previewUrl}</code>
                        <CopyButton text={previewUrl} tooltip={t('common.copyUrl')} className="h-6 w-6 shrink-0" />
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5 border-l border-border/70 pl-2">
                        <span className="text-ink-muted">{t('sites.config.entryLinkEmailVar')}</span>
                        <code className="rounded bg-brand-soft/60 px-1.5 py-0.5 font-mono text-[11px] font-medium text-brand-ink">{emailVarTag}</code>
                        <CopyButton text={emailVarTag} tooltip={t('sites.config.entryLinkCopyVar')} className="h-6 w-6 shrink-0" />
                      </div>
                    </div>
                  )}
                </div>
              );
            })}
            {validation.duplicateFormat && (
              <Alert tone="danger">
                <span className="inline-flex items-center gap-1.5">
                  <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                  {t('sites.config.entryLinkDupWarn', { name: validation.duplicateFormat })}
                </span>
              </Alert>
            )}
            {validation.incompleteFormat && (
              <Alert tone="danger">
                <span className="inline-flex items-center gap-1.5">
                  <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                  {t('sites.config.entryLinkIncompleteWarn')}
                </span>
              </Alert>
            )}
            <div className="flex flex-wrap items-center gap-1.5">
              <Button size="xs" variant="secondary" onClick={() => addFormat()}>
                <Plus className="h-3 w-3" />
                {t('sites.config.entryLinkAddFormat')}
              </Button>
              <Button size="xs" variant="soft" onClick={() => addFormat('default', '{entry}?state={token}')}>
                {t('sites.config.entryLinkPresetState')}
              </Button>
              <Button size="xs" variant="soft" onClick={() => addFormat('path', '/sso/{token}')}>
                {t('sites.config.entryLinkPresetPath')}
              </Button>
            </div>
          </div>
          <div className="flex items-start gap-2 rounded-lg border border-brand-border/60 bg-brand-soft/30 px-3 py-2 text-xs text-ink-secondary">
            <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-brand" />
            <span>{t('sites.config.entryLinkHint')}</span>
          </div>
        </>
      )}
    </SectionCard>
  );
}
