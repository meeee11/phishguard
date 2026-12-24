import { useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import {
  ArrowRight, Check, Copy, Download, Layers, Mail, Monitor, Pencil, Smartphone, Trash2, Workflow,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { instantiateDrillKit, type DrillKit, type InstantiateDrillKitResponse } from '@/api/kits';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Checkbox, Field, Input, Modal, Segmented } from '@/design-system';
import { useT } from '@/i18n';
import { PREVIEW_CSP_POLICY } from '@/modules/templates/TemplatePreviewFrame';
import {
  renderTemplatePreviewHtml, substituteTemplatePreviewText, useSampleQrDataUrl,
} from '@/modules/templates/templatePreviewUtils';
import { ACTION_KEY, TRIGGER_KEY, labelOf } from '@/modules/scenarios/scenarioFlowUtils';
import {
  applyPreviewAccent, composeKitScenarioPagePreview, DEFAULT_KIT_ACCENT,
  KIT_ACCENT_SWATCHES, kitCategoryLabelKey, kitChannelLabelKey,
  kitDifficultyLabelKey, kitKindLabelKey, kitKindTone, pickScenarioPreviewPage,
} from './kitMeta';

interface KitPreviewModalProps {
  kit: DrillKit | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onClone?: (kit: DrillKit) => void;
  onExport?: (kit: DrillKit) => void;
  onEdit?: (kit: DrillKit) => void;
  onDelete?: (kit: DrillKit) => void;
  onInstantiated?: (res: InstantiateDrillKitResponse) => void;
}

export function KitPreviewModal({
  kit, open, onOpenChange, onClone, onExport, onEdit, onDelete, onInstantiated,
}: KitPreviewModalProps) {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();

  const [previewTab, setPreviewTab] = useState<'email' | 'scenario'>('email');
  const [viewport, setViewport] = useState<'desktop' | 'mobile'>('desktop');
  const [pageIdx, setPageIdx] = useState(0);
  const [namePrefix, setNamePrefix] = useState('');
  const [accentColor, setAccentColor] = useState(DEFAULT_KIT_ACCENT);
  const [createEmail, setCreateEmail] = useState(true);
  const [createScenario, setCreateScenario] = useState(true);
  const [createdResult, setCreatedResult] = useState<InstantiateDrillKitResponse | null>(null);

  useEffect(() => {
    if (!kit || !open) return;
    setPreviewTab(kit.has_email ? 'email' : 'scenario');
    setViewport('desktop');
    setPageIdx(pickScenarioPreviewPage(kit.scenario).index);
    setNamePrefix('');
    setAccentColor(kit.accent_color || DEFAULT_KIT_ACCENT);
    setCreateEmail(kit.has_email);
    setCreateScenario(kit.has_scenario);
    setCreatedResult(null);
  }, [kit, open]);

  const sampleQrDataUrl = useSampleQrDataUrl(open && Boolean(kit?.email?.html_body?.includes('{{.QRCode')));

  const instantiateMutation = useMutation({
    mutationFn: () => {
      if (!kit) throw new Error('missing kit');
      return instantiateDrillKit(kit.id, {
        create_email: kit.has_email ? createEmail : false,
        create_scenario: kit.has_scenario ? createScenario : false,
        name_prefix: namePrefix.trim() || undefined,
        accent_color: accentColor,
        locale,
      });
    },
    onSuccess: res => {
      setCreatedResult(res);
      toast.success(t('kits.preview.createdSuccess'));
      void qc.invalidateQueries({ queryKey: queryKeys.templates.all });
      void qc.invalidateQueries({ queryKey: queryKeys.scenarios.all });
      onInstantiated?.(res);
    },
    onError: err => toast.error(getErrorMessage(err, t('common.opFailed'))),
  });

  const emailPreviewDoc = useMemo(
    () =>
      kit?.email
        ? renderTemplatePreviewHtml(
            applyPreviewAccent(kit.email.html_body, kit.accent_color, accentColor),
            true,
            kit.email.text_body,
            t('templates.previewEmpty'),
            { sampleQrDataUrl, fallbackCampaign: kit.name },
          )
        : '',
    [kit, accentColor, sampleQrDataUrl, t],
  );

  const pages = kit?.scenario?.pages ?? [];
  const activePage = pages[pageIdx] ?? pages[0];
  const scenarioPreviewDoc = useMemo(
    () =>
      kit?.scenario && activePage
        ? composeKitScenarioPagePreview(activePage.html_content, kit.scenario.theme_css ?? '', kit.scenario.layout_html ?? '', kit.accent_color, accentColor)
        : '',
    [kit, activePage, accentColor],
  );

  if (!kit) return null;

  const canInstantiate = (kit.has_email && createEmail) || (kit.has_scenario && createScenario);
  const frameWidth = viewport === 'mobile' ? 'w-[360px] max-w-full' : 'w-full';

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={kit.name}
      description={kit.description || undefined}
      size="2xl"
      expandable
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5">
            {onClone && <Button size="sm" variant="secondary" onClick={() => onClone(kit)}><Copy className="h-3.5 w-3.5" />{t('kits.card.cloneCustom')}</Button>}
            {onExport && <Button size="sm" variant="ghost" onClick={() => onExport(kit)}><Download className="h-3.5 w-3.5" />{t('kits.card.exportJson')}</Button>}
            {kit.source === 'custom' && onEdit && (
              <Button size="sm" variant="ghost" onClick={() => { onOpenChange(false); onEdit(kit); }}><Pencil className="h-3.5 w-3.5" />{t('common.edit')}</Button>
            )}
            {kit.source === 'custom' && onDelete && (
              <Button size="sm" variant="ghost" onClick={() => onDelete(kit)}><Trash2 className="h-3.5 w-3.5 text-danger" />{t('common.delete')}</Button>
            )}
          </div>
          <Button variant="secondary" size="sm" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>
        </div>
      }
    >
      <div className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge size="sm" tone={kit.source === 'builtin' ? 'neutral' : 'success'}>{kit.source === 'builtin' ? t('kits.source.builtin') : t('kits.source.custom')}</Badge>
            <Badge size="sm" tone={kitKindTone(kit.kind)}>{t(kitKindLabelKey(kit.kind))}</Badge>
            <Badge size="sm" tone="neutral">{t(kitCategoryLabelKey(kit.category))}</Badge>
            {kit.channel && <Badge size="sm" tone="neutral">{t(kitChannelLabelKey(kit.channel))}</Badge>}
            {kit.difficulty && <Badge size="sm" tone="neutral">{t(kitDifficultyLabelKey(kit.difficulty))}</Badge>}
          </div>
          <Segmented<'desktop' | 'mobile'>
            size="sm"
            value={viewport}
            onChange={setViewport}
            options={[
              { value: 'desktop', ariaLabel: t('common.viewportDesktop'), title: t('common.viewportDesktop'), label: <Monitor className="h-3.5 w-3.5" aria-hidden /> },
              { value: 'mobile', ariaLabel: t('common.viewportMobile'), title: t('common.viewportMobile'), label: <Smartphone className="h-3.5 w-3.5" aria-hidden /> },
            ]}
          />
        </div>

        <div className="grid items-start gap-4 lg:grid-cols-12">
          <div className="min-w-0 space-y-3 lg:col-span-8">
            {kit.has_email && kit.has_scenario && (
              <Segmented<'email' | 'scenario'>
                size="sm"
                value={previewTab}
                onChange={setPreviewTab}
                options={[
                  { value: 'email', label: <span className="inline-flex items-center gap-1.5"><Mail className="h-3.5 w-3.5" />{t('kits.preview.tabEmail')}</span> },
                  { value: 'scenario', label: <span className="inline-flex items-center gap-1.5"><Workflow className="h-3.5 w-3.5" />{t('kits.preview.tabScenario', { count: kit.page_count })}</span> },
                ]}
              />
            )}

            {previewTab === 'email' && kit.email && (
              <div className="space-y-2.5">
                <div className="rounded-lg border border-border bg-surface-muted/35 px-3 py-2 text-xs">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium text-ink-muted">{t('kits.preview.subject')}:</span>
                    <span className="font-medium text-ink">{substituteTemplatePreviewText(kit.email.subject, true, kit.name)}</span>
                  </div>
                  {kit.email.link_labels && (
                    <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
                      <span>{t('kits.preview.linkLabels')}:</span>
                      <span className="font-mono text-ink-secondary">{kit.email.link_labels}</span>
                    </div>
                  )}
                </div>
                <div className="flex justify-center rounded-xl border border-border bg-surface-muted/30 p-3">
                  <iframe title={t('kits.preview.emailFrameTitle')} sandbox="" referrerPolicy="no-referrer" srcDoc={PREVIEW_CSP_POLICY + emailPreviewDoc} className={`h-[430px] rounded-lg border border-border-strong bg-white shadow-xs transition-[width] duration-200 group-data-[expanded=true]/modal:h-[calc(94vh-260px)] ${frameWidth}`} />
                </div>
              </div>
            )}

            {previewTab === 'scenario' && kit.scenario && (
              <div className="space-y-2.5">
                <div className="rounded-lg border border-border bg-surface-muted/30 p-2.5">
                  <div className="mb-1.5 text-[11px] font-medium text-ink-muted">{t('kits.preview.flowSteps')}</div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {pages.map((p, idx) => (
                      <div key={p.path} className="inline-flex items-center gap-1.5">
                        {idx > 0 && <ArrowRight className="h-3 w-3 text-ink-muted" />}
                        <button
                          type="button"
                          aria-current={idx === pageIdx ? 'step' : undefined}
                          onClick={() => setPageIdx(idx)}
                          className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${idx === pageIdx ? 'border-brand bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-secondary hover:border-border-strong hover:text-ink'}`}
                        >
                          <span className="font-mono text-[10px] opacity-75">/{p.path.replace(/^\//, '')}</span>
                          <span>{p.title || p.path}</span>
                        </button>
                      </div>
                    ))}
                  </div>
                  {activePage && (
                    <div className="mt-2 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
                      {activePage.transitions?.length
                        ? activePage.transitions.map((tr, i) => (
                          <span key={i} className="rounded border border-border bg-surface px-1.5 py-0.5 text-[10px] text-ink-secondary">
                            {labelOf(t, TRIGGER_KEY, tr.trigger_type)} → {labelOf(t, ACTION_KEY, tr.action_type)}
                          </span>
                        ))
                        : <span>{t('kits.preview.noTransitions')}</span>}
                    </div>
                  )}
                </div>
                <div className="flex justify-center rounded-xl border border-border bg-surface-muted/30 p-3">
                  <iframe title={t('kits.preview.scenarioFrameTitle')} sandbox="" referrerPolicy="no-referrer" srcDoc={PREVIEW_CSP_POLICY + scenarioPreviewDoc} className={`h-[400px] rounded-lg border border-border-strong bg-white shadow-xs transition-[width] duration-200 group-data-[expanded=true]/modal:h-[calc(94vh-310px)] ${frameWidth}`} />
                </div>
              </div>
            )}
          </div>

          <div className="space-y-4 rounded-xl border border-border bg-surface-muted/25 p-4 lg:col-span-4">
            <div className="flex items-center gap-2 text-sm font-semibold text-ink"><Layers className="h-4 w-4 text-brand" /><span>{t('kits.preview.instantiateTitle')}</span></div>
            <Field label={t('kits.preview.namePrefix')}><Input value={namePrefix} onChange={e => setNamePrefix(e.target.value)} placeholder={t('kits.preview.namePlaceholder')} /></Field>
            <Field label={t('kits.preview.accentColor')}>
              <div className="flex flex-wrap items-center gap-2">
                {KIT_ACCENT_SWATCHES.map(hex => {
                  const selected = accentColor.toLowerCase() === hex.toLowerCase();
                  return (
                    <button key={hex} type="button" aria-pressed={selected} onClick={() => setAccentColor(hex)} aria-label={hex} style={{ backgroundColor: hex }} className={`inline-flex h-7 w-7 items-center justify-center rounded-full border-2 transition-transform ${selected ? 'scale-110 border-ink' : 'border-surface hover:scale-105'}`}>
                      {selected && <Check className="h-3.5 w-3.5 text-on-brand" />}
                    </button>
                  );
                })}
              </div>
            </Field>
            {kit.kind === 'bundle' && (
              <div className="flex flex-col gap-2 rounded-lg border border-border bg-surface p-3">
                <Checkbox checked={createEmail} onCheckedChange={setCreateEmail} label={t('kits.preview.createEmail')} />
                <Checkbox checked={createScenario} onCheckedChange={setCreateScenario} label={t('kits.preview.createScenario', { count: kit.page_count })} />
              </div>
            )}
            <Button variant="primary" className="w-full" disabled={!canInstantiate} loading={instantiateMutation.isPending} onClick={() => instantiateMutation.mutate()}>
              <Check className="h-3.5 w-3.5" />{t('kits.preview.applyBtn')}
            </Button>
            {createdResult && (
              <Alert tone="success" title={t('kits.preview.createdSuccess')}>
                <div className="mt-2 flex flex-col gap-1.5">
                  {createdResult.email_template && (
                    <Button size="xs" variant="secondary" onClick={() => { onOpenChange(false); void navigate('/templates'); }}><Mail className="h-3 w-3" />{t('kits.preview.goEmail')}</Button>
                  )}
                  {createdResult.scenario && (
                    <Button size="xs" variant="secondary" onClick={() => { onOpenChange(false); void navigate(`/scenarios/${createdResult.scenario!.id}`); }}><Workflow className="h-3 w-3" />{t('kits.preview.goScenario')}</Button>
                  )}
                </div>
              </Alert>
            )}
          </div>
        </div>
      </div>
    </Modal>
  );
}
