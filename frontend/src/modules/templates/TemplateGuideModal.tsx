import { Plus } from 'lucide-react';
import { toast } from 'sonner';
import { Badge, Button, CopyButton, Modal } from '@/design-system';
import { useT, type Locale, type TranslationKey } from '@/i18n';

const GUIDE_STEPS: ReadonlyArray<[TranslationKey, TranslationKey]> = [
  ['templates.guide.step1Title', 'templates.guide.step1Desc'],
  ['templates.guide.step2Title', 'templates.guide.step2Desc'],
  ['templates.guide.step3Title', 'templates.guide.step3Desc'],
  ['templates.guide.step4Title', 'templates.guide.step4Desc'],
  ['templates.guide.step5Title', 'templates.guide.step5Desc'],
];

const GUIDE_VARS: ReadonlyArray<[string, TranslationKey, TranslationKey, boolean]> = [
  ['{{.DisplayName}}', 'templates.guide.scopeAll', 'templates.guide.varDisplayName', true],
  ['{{.Email}}', 'templates.guide.scopeAll', 'templates.guide.varEmail', true],
  ['{{.OrgName}}', 'templates.guide.scopeAll', 'templates.guide.varOrgName', true],
  ['{{.CampaignName}}', 'templates.guide.scopeAll', 'templates.guide.varCampaignName', true],
  ['{{.ClickURL}}', 'templates.guide.scopeBody', 'templates.guide.varClickUrl', true],
  ['{{.ClickURL:<format>}}', 'templates.guide.scopeBody', 'templates.guide.varClickUrlFormat', false],
  ['{{.ClickURL_<label>}}', 'templates.guide.scopeBody', 'templates.guide.varLabeledClickUrl', false],
  ['{{.ClickURL_<label>:<format>}}', 'templates.guide.scopeBody', 'templates.guide.varLabeledClickUrlFormat', false],
  ['{{.TrackingBaseURL}}', 'templates.guide.scopeBody', 'templates.guide.varTrackingBase', true],
  ['{{.ClickToken}}', 'templates.guide.scopeBody', 'templates.guide.varClickToken', true],
  ['{{.ClickToken_<label>}}', 'templates.guide.scopeBody', 'templates.guide.varLabeledClick', false],
  ['{{.QRCode}}', 'templates.guide.scopeHtml', 'templates.guide.varQrCode', true],
  ['{{.QRCodeURL}}', 'templates.guide.scopeHtml', 'templates.guide.varQrCodeUrl', true],
  ['{{.QRCode_<label>}} / {{.QRCodeURL_<label>}}', 'templates.guide.scopeHtml', 'templates.guide.varLabeledQr', false],
  ['{{.AttachmentName}}', 'templates.guide.scopeAll', 'templates.guide.varAttachmentName', true],
  ['{{.AttachmentPassword}}', 'templates.guide.scopeAll', 'templates.guide.varAttachmentPassword', true],
  ['{{.OpenToken}}', 'templates.guide.scopeBody', 'templates.guide.varOpenToken', false],
];

function buildHtmlSnippets(locale: Locale): ReadonlyArray<[TranslationKey, string]> {
  const en = locale === 'en-US';
  return [
    ['templates.guide.snipCtaTitle', `<p style="margin:20px 0">\n  <a href="{{.ClickURL}}"\n     style="display:inline-block;padding:11px 22px;background:#2563eb;color:#ffffff;text-decoration:none;border-radius:6px;font-weight:600">\n    ${en ? 'Review Account Security' : '查看账号安全通知'}\n  </a>\n</p>`],
    ['templates.guide.snipEntryFmtTitle', `<p style="margin:16px 0;font-size:14px;color:#334155">\n  ${en ? 'If the button above does not open, use the direct portal link:' : '如按钮无法打开，请使用直达门户链接：'}\n  <a href="{{.ClickURL:path}}" style="color:#2563eb;text-decoration:underline">{{.ClickURL:path}}</a>\n</p>`],
    ['templates.guide.snipQrTitle', `<div style="margin:20px 0;padding:16px;border:1px solid #e2e8f0;border-radius:8px;text-align:center">\n  <p style="margin:0 0 10px;font-size:13px;color:#475569">${en ? 'Scan with your phone to complete security verification:' : '请使用手机扫码完成安全核验：'}</p>\n  {{.QRCode}}\n</div>`],
    ['templates.guide.snipPayloadTitle', `<div style="margin:18px 0;padding:14px 16px;border:1px solid #cbd5e1;border-radius:8px;background:#f8fafc;font-size:13px;color:#334155">\n  <p style="margin:0 0 6px"><strong>${en ? 'Attachment:' : '安全更新附件：'}</strong> {{.AttachmentName}}</p>\n  <p style="margin:0"><strong>${en ? 'Archive Password:' : '专属解压密码：'}</strong> <code style="padding:2px 6px;border-radius:4px;background:#e2e8f0;font-family:monospace">{{.AttachmentPassword}}</code></p>\n</div>`],
    ['templates.guide.snipMultiTitle', `<p>\n  <a href="{{.ClickURL_top}}">${en ? 'Primary Confirmation' : '主按钮确认'}</a>\n  &nbsp;|&nbsp;\n  <a href="{{.ClickURL_footer}}">${en ? 'View Details' : '查看详情说明'}</a>\n</p>`],
  ];
}

export function TemplateGuideModal({
  open, onOpenChange, onInsert,
}: { open: boolean; onOpenChange: (open: boolean) => void; onInsert?: (snippet: string) => void }) {
  const { t, locale } = useT();
  const handleInsert = (text: string) => {
    if (!onInsert) return;
    onInsert(text);
    toast.success(t('common.inserted'));
    onOpenChange(false);
  };

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={t('templates.guide.title')}
      description={t('templates.guide.desc')}
      size="xl"
      expandable
      footer={<Button variant="primary" size="sm" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>}
    >
      <div className="space-y-5 text-xs leading-relaxed text-ink-secondary">
        <section className="space-y-2.5">
          <h3 className="text-sm font-semibold text-ink">{t('templates.guide.howTitle')}</h3>
          <div className="grid gap-2.5 sm:grid-cols-2">
            {GUIDE_STEPS.map(([titleKey, descKey]) => (
              <div key={titleKey} className="rounded-lg border border-border bg-surface-muted/35 p-3">
                <div className="font-semibold text-ink">{t(titleKey)}</div>
                <p className="mt-1 text-[11px] leading-relaxed text-ink-secondary">{t(descKey)}</p>
              </div>
            ))}
          </div>
        </section>

        <section className="space-y-2">
          <h3 className="text-sm font-semibold text-ink">{t('templates.guide.varsTitle')}</h3>
          <div className="overflow-x-auto rounded-lg border border-border">
            <table className="w-full border-collapse text-left text-xs">
              <thead>
                <tr className="border-b border-border bg-surface-muted/50 text-[11px] text-ink-muted">
                  <th className="px-3 py-2 font-medium">{t('templates.guide.colTag')}</th>
                  <th className="px-3 py-2 font-medium">{t('templates.guide.colScope')}</th>
                  <th className="px-3 py-2 font-medium">{t('templates.guide.colDesc')}</th>
                  <th className="px-3 py-2 text-right font-medium">{t('common.actions')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border bg-surface">
                {GUIDE_VARS.map(([tag, scopeKey, descKey, insertable]) => (
                  <tr key={tag} className="hover:bg-surface-hover/50">
                    <td className="px-3 py-2 align-top whitespace-nowrap"><code className="rounded bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] font-medium text-brand-ink">{tag}</code></td>
                    <td className="px-3 py-2 align-top whitespace-nowrap"><Badge size="sm" tone="neutral">{t(scopeKey)}</Badge></td>
                    <td className="px-3 py-2 align-top text-ink-secondary">{t(descKey)}</td>
                    <td className="px-3 py-2 align-top text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1">
                        <CopyButton text={tag} size="xs" variant="ghost" aria-label={t('common.copy')} />
                        {onInsert && insertable && (
                          <Button size="xs" variant="secondary" onClick={() => handleInsert(tag)}><Plus className="h-3 w-3" />{t('common.insertCode')}</Button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>

        <section className="space-y-2.5">
          <h3 className="text-sm font-semibold text-ink">{t('templates.guide.snippetsTitle')}</h3>
          <div className="space-y-2.5">
            {buildHtmlSnippets(locale).map(([titleKey, code]) => (
              <div key={titleKey} className="overflow-hidden rounded-lg border border-border bg-surface">
                <div className="flex items-center justify-between gap-2 border-b border-border bg-surface-muted/40 px-3 py-1.5">
                  <span className="font-medium text-ink">{t(titleKey)}</span>
                  <div className="flex items-center gap-1.5">
                    <CopyButton text={code} label={t('common.copy')} size="xs" variant="ghost" />
                    {onInsert && <Button size="xs" variant="secondary" onClick={() => handleInsert(code)}><Plus className="h-3 w-3" />{t('common.insertCode')}</Button>}
                  </div>
                </div>
                <pre className="overflow-x-auto p-3 font-mono text-[11px] leading-relaxed text-ink">{code}</pre>
              </div>
            ))}
          </div>
        </section>

        <section className="space-y-1 rounded-lg border border-brand-border/60 bg-brand-soft/30 p-3">
          <div className="font-semibold text-ink">{t('templates.guide.tipsTitle')}</div>
          <p>{t('templates.guide.tip1')}</p><p>{t('templates.guide.tip2')}</p><p>{t('templates.guide.tip3')}</p>
        </section>
      </div>
    </Modal>
  );
}
