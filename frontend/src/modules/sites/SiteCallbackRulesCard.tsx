import { Copy, Plus, Save, Trash2, Webhook } from 'lucide-react';
import { toast } from 'sonner';
import {
  Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, Field, Input, Switch,
} from '@/design-system';
import { useT } from '@/i18n';
import { copyToClipboard } from '@/lib/clipboard';
import { cn } from '@/lib/cn';
import type { RuleDraft } from './siteCallbackUtils';

const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD'] as const;

export interface SiteCallbackRulesCardProps {
  enabled: boolean;
  onEnabledChange: (enabled: boolean) => void;
  maxPerMin: string;
  onMaxPerMinChange: (value: string) => void;
  redactKeysText: string;
  onRedactKeysTextChange: (value: string) => void;
  rules: RuleDraft[];
  onAddPreset: (preset: 'redirect' | 'cors' | 'csrf') => void;
  onAddRule: () => void;
  onRemoveRule: (idx: number) => void;
  onPatchRule: (idx: number, patch: Partial<RuleDraft>) => void;
  onToggleMethod: (idx: number, method: string) => void;
  siteBaseUrl: string;
  isDirty: boolean;
  saving: boolean;
  onSave: () => void;
}

export function SiteCallbackRulesCard({
  enabled, onEnabledChange, maxPerMin, onMaxPerMinChange, redactKeysText, onRedactKeysTextChange,
  rules, onAddPreset, onAddRule, onRemoveRule, onPatchRule, onToggleMethod,
  siteBaseUrl, isDirty, saving, onSave,
}: SiteCallbackRulesCardProps) {
  const { t } = useT();

  return (
    <Card>
      <CardHeader className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <CardTitle className="flex items-center gap-2">
            <Webhook className="h-4 w-4 text-brand" />
            <span>{t('sites.callbacks.configTitle')}</span>
            <Badge size="sm" tone={enabled ? 'success' : 'neutral'}>
              {enabled ? t('sites.callbacks.statusEnabled', { count: rules.length }) : t('sites.callbacks.statusDisabled')}
            </Badge>
          </CardTitle>
          <CardDescription>{t('sites.callbacks.configDesc')}</CardDescription>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          {isDirty && <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge>}
          <Switch
            checked={enabled}
            onCheckedChange={onEnabledChange}
            label={t('sites.callbacks.enableSwitch')}
          />
          <Button size="sm" variant="primary" loading={saving} onClick={onSave}>
            <Save className="h-3.5 w-3.5" />
            {t('common.save')}
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-surface-muted/40 p-3">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-[11px] font-medium text-ink-muted">{t('sites.callbacks.presetsLabel')}</span>
            <Button type="button" size="xs" variant="secondary" onClick={() => onAddPreset('redirect')}>
              <Plus className="h-3 w-3" />
              {t('sites.callbacks.preset.redirect')}
            </Button>
            <Button type="button" size="xs" variant="secondary" onClick={() => onAddPreset('cors')}>
              <Plus className="h-3 w-3" />
              {t('sites.callbacks.preset.cors')}
            </Button>
            <Button type="button" size="xs" variant="secondary" onClick={() => onAddPreset('csrf')}>
              <Plus className="h-3 w-3" />
              {t('sites.callbacks.preset.csrf')}
            </Button>
          </div>
          <Button type="button" size="xs" variant="secondary" onClick={onAddRule}>
            <Plus className="h-3 w-3" />
            {t('sites.callbacks.addRule')}
          </Button>
        </div>

        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('sites.callbacks.maxPerMin')} hint={t('sites.callbacks.maxPerMinHint')}>
            <Input type="number" min={1} max={1200} value={maxPerMin} onChange={e => onMaxPerMinChange(e.target.value)} />
          </Field>
          <Field label={t('sites.callbacks.redactKeys')} hint={t('sites.callbacks.redactKeysHint')}>
            <Input value={redactKeysText} onChange={e => onRedactKeysTextChange(e.target.value)} placeholder="corp_ticket, internal_cookie" className="font-mono" />
          </Field>
        </div>

        {rules.length === 0 ? (
          <div className="rounded-lg border border-dashed border-border bg-surface-muted/25 px-4 py-6 text-center text-xs text-ink-muted">
            {t('sites.callbacks.noRulesHint')}
          </div>
        ) : (
          <div className="space-y-3">
            {rules.map((r, idx) => {
              const samplePath = r.path.replace(/\/\*$/, '/sample') || '/cb/hook';
              const sampleUrl = siteBaseUrl
                ? `${siteBaseUrl}${samplePath}?${r.token_param || 't'}={{.ClickToken}}`
                : `${samplePath}?${r.token_param || 't'}={{.ClickToken}}`;
              return (
                <div key={idx} className="space-y-3 rounded-xl border border-border bg-surface-muted/20 p-3.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-1 items-center gap-2">
                      <Badge size="sm" tone="neutral">#{idx + 1}</Badge>
                      <code className="truncate font-mono text-[11px] text-brand-ink" title={sampleUrl}>{sampleUrl}</code>
                      <Button
                        type="button"
                        size="iconSm"
                        variant="ghost"
                        title={t('common.copy')}
                        aria-label={t('common.copy')}
                        onClick={() => void copyToClipboard(sampleUrl).then(ok => (ok ? toast.success(t('common.copied')) : toast.error(t('common.copyFailed'))))}
                      >
                        <Copy className="h-3 w-3" />
                      </Button>
                    </div>
                    <Button type="button" size="xs" variant="ghost" onClick={() => onRemoveRule(idx)}>
                      <Trash2 className="h-3.5 w-3.5 text-danger" />
                      {t('common.delete')}
                    </Button>
                  </div>

                  <div className="grid gap-3 sm:grid-cols-3">
                    <Field label={t('sites.callbacks.rule.path')} required>
                      <Input value={r.path} onChange={e => onPatchRule(idx, { path: e.target.value })} placeholder={t('sites.callbacks.rule.pathPlaceholder')} className="font-mono" />
                    </Field>
                    <Field label={t('sites.callbacks.rule.tokenParam')}>
                      <Input value={r.token_param} onChange={e => onPatchRule(idx, { token_param: e.target.value })} placeholder="t" className="font-mono" />
                    </Field>
                    <Field label={t('sites.callbacks.rule.note')}>
                      <Input value={r.note} onChange={e => onPatchRule(idx, { note: e.target.value })} placeholder={t('sites.callbacks.rule.notePlaceholder')} />
                    </Field>
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-[11px] font-medium text-ink-muted">{t('sites.callbacks.rule.methods')}:</span>
                    {HTTP_METHODS.map(m => {
                      const on = r.methods.includes(m);
                      return (
                        <button
                          key={m}
                          type="button"
                          onClick={() => onToggleMethod(idx, m)}
                          className={cn(
                            'rounded-md border px-2 py-0.5 font-mono text-[11px] font-medium transition-colors',
                            on ? 'border-brand bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-muted hover:text-ink',
                          )}
                        >
                          {m}
                        </button>
                      );
                    })}
                  </div>

                  <div className="grid gap-3 sm:grid-cols-3">
                    <Field label={t('sites.callbacks.rule.cors')}>
                      <Input value={r.cors_allow_origin} onChange={e => onPatchRule(idx, { cors_allow_origin: e.target.value })} placeholder="reflect / * / https://..." className="font-mono" />
                    </Field>
                    <Field label={t('sites.callbacks.rule.captureHeaders')}>
                      <Input value={r.capture_headers} onChange={e => onPatchRule(idx, { capture_headers: e.target.value })} placeholder="Authorization, Origin" className="font-mono" />
                    </Field>
                    <Field label={t('sites.callbacks.rule.redirectUrl')}>
                      <Input value={r.redirect_url} onChange={e => onPatchRule(idx, { redirect_url: e.target.value })} placeholder="https://..." className="font-mono" />
                    </Field>
                  </div>

                  <div className="flex flex-wrap items-center gap-4">
                    <Switch
                      checked={r.capture_body}
                      onCheckedChange={v => onPatchRule(idx, { capture_body: v })}
                      label={t('sites.callbacks.rule.captureBody')}
                    />
                    {r.capture_body && (
                      <div className="flex items-center gap-2">
                        <span className="text-xs text-ink-muted">{t('sites.callbacks.rule.maxBodyBytes')}</span>
                        <Input
                          type="number"
                          min={64}
                          max={16384}
                          value={r.max_body_bytes}
                          onChange={e => onPatchRule(idx, { max_body_bytes: e.target.value })}
                          className="w-28 font-mono"
                        />
                      </div>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
