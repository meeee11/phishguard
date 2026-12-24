import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  BookOpen, Check, FileText, Maximize2, Monitor, Moon, Paperclip,
  QrCode, Smartphone, Sparkles, Square, Sun, Undo2,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { createEmailTemplate, listAttachments, updateEmailTemplate } from '@/api/content';
import type { EmailTemplate } from '@/api/generated';
import { generateLlmContentStream } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, CodeEditor, Field, Input, Modal, ModalClose, Segmented, Select,
  Sheet, Switch, Textarea, useConfirm, type CodeEditorHandle,
} from '@/design-system';
import { useT } from '@/i18n';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { splitTokenList } from '@/lib/format';
import { stripHtmlCodeFence } from '@/lib/htmlUtils';
import { consumeThrottledStream } from '@/lib/sseStream';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { useFieldErrors } from '@/lib/useFieldErrors';
import { useLlmConfigOptions } from '@/lib/useLlmConfigOptions';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { TemplateBlueprintsModal, type EmailBlueprint } from './TemplateBlueprintsModal';
import { TemplateGuideModal } from './TemplateGuideModal';
import { TemplateSpamPanel } from './TemplateSpamPanel';
import {
  normalizeTemplateStatus, renderTemplatePreviewHtml, substituteTemplatePreviewText, useSampleQrDataUrl, type TemplateStatus,
} from './templatePreviewUtils';
import { TemplatePreviewFrame } from './TemplatePreviewFrame';

const TEMPLATE_VARS = [
  '{{.DisplayName}}', '{{.Email}}', '{{.OrgName}}', '{{.CampaignName}}', '{{.ClickURL}}',
  '{{.TrackingBaseURL}}', '{{.ClickToken}}', '{{.OpenToken}}', '{{.QRCode}}', '{{.QRCodeURL}}',
];
const TEXT_TEMPLATE_VARS = TEMPLATE_VARS.filter(v => !v.startsWith('{{.QRCode'));
const SUBJECT_VARS = ['{{.DisplayName}}', '{{.OrgName}}', '{{.CampaignName}}'] as const;

interface TemplateForm {
  name: string; subject: string; htmlBody: string; textBody: string; notes: string;
  linkLabels: string; status: TemplateStatus; attachmentIds: string[];
}
const EMPTY_FORM: TemplateForm = {
  name: '', subject: '', htmlBody: '', textBody: '', notes: '',
  linkLabels: '', status: 'active', attachmentIds: [],
};

const EMAIL_AI_SYSTEM_PROMPT = `You are a Principal Email Design Engineer crafting internal enterprise security-awareness drill email templates for PHISHGUARD.
STRICT OUTPUT RULES:
1. Return ONLY raw HTML (no markdown code fences, no commentary).
2. Email-client compatible: use clean 600px-max table-based layout with inline CSS only (compatible with Outlook, Apple Mail, Gmail, Foxmail). Zero external scripts, external stylesheets, or external image URLs.
3. Use ONLY exact PHISHGUARD template tokens: {{.DisplayName}}, {{.Email}}, {{.OrgName}}, {{.CampaignName}}, {{.ClickURL}} (for primary CTA links), {{.QRCode}} (optional QR block). Do NOT hand-write {{.TrackingPixel}} (injected automatically) and NEVER invent {{name}} or {{email}}.
4. Authorized internal drill scope: keep copy professional, grounded in {{.OrgName}} internal notifications, with clear call-to-action button using href="{{.ClickURL}}" and balanced whitespace.`;

const htmlToPlainText = (html: string) =>
  html
    .replace(/<(style|script)[\s\S]*?<\/\1>/gi, '')
    .replace(/<br\s*\/?>|<\/(p|div|li|tr|h[1-6])>/gi, '\n')
    .replace(/<[^>]+>/g, '')
    .replace(/&nbsp;/gi, ' ').replace(/&amp;/gi, '&').replace(/&lt;/gi, '<').replace(/&gt;/gi, '>').replace(/&quot;/gi, '"')
    .replace(/\n{3,}/g, '\n\n')
    .trim();

function buildLinkLabelVars(raw: string): string[] {
  const used = new Set<string>();
  const out: string[] = [];
  for (const label of splitTokenList(raw, /[,，]/)) {
    const clean = label.replace(/[^\p{L}\p{N}_]/gu, '_').replace(/_+$/, '');
    if (!clean) continue;
    let sfx = clean;
    for (let n = 2; used.has(sfx); n++) sfx = `${clean}_${n}`;
    used.add(sfx);
    out.push(`{{.ClickURL_${sfx}}}`, `{{.ClickToken_${sfx}}}`, `{{.QRCode_${sfx}}}`);
  }
  return out;
}

const formsEqual = (a: TemplateForm, b: TemplateForm) =>
  a.name === b.name && a.subject === b.subject && a.htmlBody === b.htmlBody && a.textBody === b.textBody &&
  a.notes === b.notes && a.linkLabels === b.linkLabels && a.status === b.status &&
  a.attachmentIds.length === b.attachmentIds.length &&
  a.attachmentIds.every((id, i) => id === b.attachmentIds[i]);

export function TemplateEditorSheet({
  open, onOpenChange, editing, seedBlueprint = null,
}: {
  open: boolean; onOpenChange: (open: boolean) => void; editing: EmailTemplate | null;
  seedBlueprint?: { blueprint: EmailBlueprint; title: string } | null;
}) {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();

  const [form, setForm] = useState<TemplateForm>(EMPTY_FORM);
  const [initialSnapshot, setInitialSnapshot] = useState<TemplateForm | null>(null);
  const patch = useCallback((next: Partial<TemplateForm>) => setForm(prev => ({ ...prev, ...next })), []);
  const attachmentIdSet = useMemo(() => new Set(form.attachmentIds), [form.attachmentIds]);

  const [ai, setAi] = useState({ prompt: '', configId: '', model: '', streaming: false, prevHtml: null as string | null });
  const aiAbortRef = useRef<AbortController | null>(null);
  const editorRef = useRef<CodeEditorHandle>(null);
  const subjectInputRef = useRef<HTMLInputElement>(null);
  const textAreaRef = useRef<HTMLTextAreaElement>(null);

  const [editorTab, setEditorTab] = useState<'code' | 'split' | 'preview' | 'text'>('code');
  const [previewViewport, setPreviewViewport] = useState<'desktop' | 'mobile'>('desktop');
  const [previewSampleData, setPreviewSampleData] = useState(true);
  const [darkPreview, setDarkPreview] = useState(false);
  const [customQrText, setCustomQrText] = useState('');
  const [blueprintsOpen, setBlueprintsOpen] = useState(false);
  const [guideOpen, setGuideOpen] = useState(false);
  const [fullscreenPreviewOpen, setFullscreenPreviewOpen] = useState(false);
  const [sessionKey, setSessionKey] = useState(0);

  const debouncedQrText = useDebouncedValue(customQrText, 300);
  const debouncedHtmlBody = useDebouncedValue(form.htmlBody, 200);
  const debouncedTextBody = useDebouncedValue(form.textBody, 200);
  const debouncedName = useDebouncedValue(form.name, 200);
  const formErrs = useFieldErrors<'name' | 'subject' | 'html_body' | 'text_body' | 'notes' | 'link_labels'>();

  useEffect(() => {
    aiAbortRef.current?.abort();
    aiAbortRef.current = null;
    if (!open) {
      setAi(prev => ({ ...prev, streaming: false }));
      return;
    }
    formErrs.clearAll();
    const snap: TemplateForm = {
      name: editing ? editing.name : seedBlueprint?.title ?? '',
      subject: editing ? editing.subject : seedBlueprint?.blueprint.subject ?? '',
      htmlBody: editing ? editing.html_body : seedBlueprint?.blueprint.htmlBody ?? t('templates.defaultHtml'),
      textBody: editing ? editing.text_body : seedBlueprint?.blueprint.textBody ?? '',
      notes: editing?.notes ?? '',
      linkLabels: editing?.link_labels ?? '',
      status: normalizeTemplateStatus(editing?.status),
      attachmentIds: editing?.attachment_ids ?? [],
    };
    setForm(snap);
    setInitialSnapshot(snap);
    setAi(prev => ({ ...prev, prompt: '', prevHtml: null, streaming: false }));
    setCustomQrText('');
    setFullscreenPreviewOpen(false);
    setSessionKey(k => k + 1);
    setEditorTab('code');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editing, seedBlueprint]);

  useEffect(() => () => { aiAbortRef.current?.abort(); aiAbortRef.current = null; }, []);

  const isDirty = useMemo(() => Boolean(open && initialSnapshot && !formsEqual(form, initialSnapshot)), [open, initialSnapshot, form]);
  const needsSampleQr = open && form.htmlBody.includes('{{.QRCode');
  const sampleQrDataUrl = useSampleQrDataUrl(needsSampleQr, debouncedQrText);

  const attachmentsQuery = useQuery({ queryKey: queryKeys.attachments.picker, queryFn: () => fetchAllPages((page, pageSize) => listAttachments(page, pageSize)), enabled: open });
  const { options: llmConfigOptions } = useLlmConfigOptions(open);

  const customLinkVars = useMemo(() => buildLinkLabelVars(form.linkLabels), [form.linkLabels]);
  const statusOptions = useMemo(
    () => [
      { value: 'active', label: t('templates.status.active') },
      { value: 'draft', label: t('templates.status.draft') },
      { value: 'archived', label: t('templates.status.archived') },
    ],
    [t],
  );
  const editorTabOptions = useMemo(
    () => [
      { value: 'code' as const, label: t('templates.tab.code') },
      { value: 'split' as const, label: t('templates.tab.split') },
      { value: 'preview' as const, label: t('templates.tab.preview') },
      { value: 'text' as const, label: t('templates.tab.text') },
    ],
    [t],
  );
  const viewportOptions = useMemo(
    () => [
      { value: 'desktop' as const, ariaLabel: t('common.viewportDesktop'), title: t('common.viewportDesktop'), label: <Monitor className="h-3.5 w-3.5" aria-hidden /> },
      { value: 'mobile' as const, ariaLabel: t('common.viewportMobile'), title: t('common.viewportMobile'), label: <Smartphone className="h-3.5 w-3.5" aria-hidden /> },
    ],
    [t],
  );
  const previewSrcDoc = useMemo(
    () =>
      renderTemplatePreviewHtml(debouncedHtmlBody, previewSampleData, debouncedTextBody, t('templates.previewEmpty'), {
        sampleQrDataUrl, fallbackCampaign: debouncedName.trim() || undefined, darkMode: darkPreview,
      }),
    [debouncedHtmlBody, debouncedTextBody, previewSampleData, sampleQrDataUrl, debouncedName, darkPreview, t],
  );
  const previewSubject = useMemo(
    () => substituteTemplatePreviewText(form.subject.trim(), previewSampleData, form.name.trim() || undefined),
    [form.subject, previewSampleData, form.name],
  );

  const insertIntoTextControl = useCallback((
    el: HTMLInputElement | HTMLTextAreaElement | null,
    fieldKey: 'subject' | 'textBody',
    token: string,
  ) => {
    const start = el?.selectionStart;
    const end = el?.selectionEnd;
    let caretPos: number | null = null;
    setForm(prev => {
      const current = prev[fieldKey];
      const s = typeof start === 'number' ? start : current.length;
      const e = typeof end === 'number' ? end : s;
      caretPos = s + token.length;
      return { ...prev, [fieldKey]: `${current.slice(0, s)}${token}${current.slice(e)}` };
    });
    if (el && caretPos !== null) {
      const pos = caretPos;
      window.requestAnimationFrame(() => {
        el.focus();
        try { el.setSelectionRange(pos, pos); } catch { /* ignore */ }
      });
    }
  }, []);

  const insertBodyVar = (token: string) => {
    if (editorTab === 'text') {
      insertIntoTextControl(textAreaRef.current, 'textBody', token);
      formErrs.clearField('text_body');
      return;
    }
    if (editorRef.current && (editorTab === 'code' || editorTab === 'split')) {
      editorRef.current.insertAtCursor(token);
      return;
    }
    setForm(prev => ({ ...prev, htmlBody: `${prev.htmlBody}${token}` }));
    if (editorTab !== 'code' && editorTab !== 'split') setEditorTab('code');
  };

  const saveMutation = useMutation({
    mutationFn: () => {
      const payload = {
        name: form.name.trim(), subject: form.subject.trim(), html_body: form.htmlBody,
        text_body: form.textBody, notes: form.notes.trim(), link_labels: form.linkLabels.trim(),
        status: form.status, attachment_ids: form.attachmentIds,
      };
      return editing
        ? updateEmailTemplate(editing.id, { ...payload, expected_revision: editing.updated_at ?? undefined })
        : createEmailTemplate({ ...payload, type: 'email' });
    },
    onSuccess: () => {
      formErrs.clearAll();
      toast.success(t('common.saved'));
      onOpenChange(false);
      void qc.invalidateQueries({ queryKey: queryKeys.templates.all });
    },
    onError: err => { formErrs.setFromError(err); toast.error(getErrorMessage(err)); },
  });

  useSaveShortcut(Boolean(open && form.name.trim() && form.subject.trim() && !saveMutation.isPending), () => saveMutation.mutate(), { active: open });

  const handleAiStream = async () => {
    const prompt = ai.prompt.trim();
    if (!prompt || ai.streaming) return;
    aiAbortRef.current?.abort();
    const ctrl = new AbortController();
    aiAbortRef.current = ctrl;
    setAi(prev => ({ ...prev, prevHtml: form.htmlBody, streaming: true }));
    try {
      const overrides = {
        config_id: ai.configId || undefined,
        model: ai.model.trim() || undefined,
        system_prompt: EMAIL_AI_SYSTEM_PROMPT,
        max_tokens: 4096,
      };
      const acc = await consumeThrottledStream(generateLlmContentStream(prompt, ctrl.signal, overrides), {
        isActive: () => aiAbortRef.current === ctrl && !ctrl.signal.aborted,
        onFlush: htmlBody => patch({ htmlBody }),
      });
      if (aiAbortRef.current === ctrl && !ctrl.signal.aborted && acc) {
        patch({ htmlBody: stripHtmlCodeFence(acc) });
        toast.success(t('templates.aiGenerated'));
      }
    } catch (err) {
      if ((err as { name?: string })?.name !== 'AbortError' && aiAbortRef.current === ctrl) toast.error(getErrorMessage(err));
    } finally {
      if (aiAbortRef.current === ctrl) {
        aiAbortRef.current = null;
        setAi(prev => ({ ...prev, streaming: false }));
      }
    }
  };

  const renderPreviewControls = (showViewport: boolean) => (
    <>
      <Button size="xs" variant="ghost" onClick={() => setDarkPreview(prev => !prev)} title={darkPreview ? t('templates.lightPreview') : t('templates.darkPreview')}>
        {darkPreview ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
        {darkPreview ? t('templates.lightPreview') : t('templates.darkPreview')}
      </Button>
      <Switch checked={previewSampleData} onCheckedChange={setPreviewSampleData} label={<span className="text-xs">{t('templates.previewSampleData')}</span>} />
      {showViewport && (
        <Segmented<'desktop' | 'mobile'>
          size="sm"
          value={previewViewport}
          onChange={setPreviewViewport}
          options={viewportOptions}
        />
      )}
    </>
  );

  const renderVarChips = (vars: readonly string[]) =>
    vars.map(v => (
      <button key={v} type="button" onMouseDown={e => e.preventDefault()} onClick={() => insertBodyVar(v)} className="rounded-md border border-border bg-surface-muted px-2 py-0.5 font-mono text-[11px] text-brand-ink transition-colors hover:border-brand">
        {v}
      </button>
    ));

  const renderPreviewSubjectStrip = () =>
    previewSubject ? (
      <div className="mb-2 flex items-center gap-2 rounded-lg border border-border bg-surface px-2.5 py-1.5 text-xs">
        <span className="shrink-0 text-[11px] font-medium text-ink-muted">{t('templates.previewSubjectLabel')}:</span>
        <span className="min-w-0 truncate font-medium text-ink" title={previewSubject}>{previewSubject}</span>
      </div>
    ) : null;

  const handleApplyBlueprint = async (bp: EmailBlueprint, title: string): Promise<boolean> => {
    const defaultHtml = t('templates.defaultHtml').trim();
    const hasCustomContent = Boolean(
      form.subject.trim() ||
      form.textBody.trim() ||
      (form.htmlBody.trim() && form.htmlBody.trim() !== defaultHtml),
    );
    if (hasCustomContent) {
      const ok = await confirm({
        title: t('templates.blueprints.overwriteConfirmTitle'),
        description: t('templates.blueprints.overwriteConfirmDesc'),
        confirmLabel: t('templates.blueprints.overwriteConfirmBtn'),
        danger: true,
      });
      if (!ok) return false;
    }
    setForm(prev => ({
      ...prev,
      name: prev.name.trim() ? prev.name : title,
      subject: bp.subject,
      htmlBody: bp.htmlBody,
      textBody: bp.textBody,
    }));
    return true;
  };

  return (
    <>
      <Sheet
        open={open}
        onOpenChange={onOpenChange}
        title={editing ? t('templates.edit') : t('templates.new')}
        description={t('templates.editorDesc')}
        width={editorTab === 'split' ? 'full' : 'xl'}
        expandable
        dirty={isDirty}
        footer={
          <>
            <Button variant="ghost" size="sm" onClick={() => setBlueprintsOpen(true)}><FileText className="h-3.5 w-3.5" />{t('templates.blueprints.title')}</Button>
            {isDirty && <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge>}
            <div className="flex-1" />
            <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
            <Button variant="primary" size="sm" loading={saveMutation.isPending} disabled={!form.name.trim() || !form.subject.trim()} onClick={() => saveMutation.mutate()}>{t('common.save')}</Button>
          </>
        }
      >
        <div className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('templates.name')} required error={formErrs.errors.name}>
              <Input value={form.name} hasError={Boolean(formErrs.errors.name)} onChange={e => { patch({ name: e.target.value }); formErrs.clearField('name'); }} placeholder={t('templates.namePlaceholder')} />
            </Field>
            <Field label={t('templates.subject')} required error={formErrs.errors.subject}>
              <div className="space-y-1.5">
                <Input ref={subjectInputRef} value={form.subject} hasError={Boolean(formErrs.errors.subject)} onChange={e => { patch({ subject: e.target.value }); formErrs.clearField('subject'); }} placeholder={t('templates.subjectPlaceholder')} />
                <div className="flex flex-wrap items-center gap-1">
                  {SUBJECT_VARS.map(v => (
                    <button key={v} type="button" onMouseDown={e => e.preventDefault()} onClick={() => { insertIntoTextControl(subjectInputRef.current, 'subject', v); formErrs.clearField('subject'); }} className="rounded border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-[10px] text-ink-secondary transition-colors hover:border-brand hover:text-brand-ink">+{v}</button>
                  ))}
                </div>
              </div>
            </Field>
          </div>

          <div className="space-y-2 rounded-lg border border-brand-border/60 bg-brand-soft/35 p-2.5">
            <div className="flex flex-wrap items-center gap-2">
              <Input
                value={ai.prompt}
                onChange={e => setAi(prev => ({ ...prev, prompt: e.target.value }))}
                onKeyDown={e => { if (e.key === 'Enter' && ai.prompt.trim() && !ai.streaming) { e.preventDefault(); void handleAiStream(); } }}
                placeholder={t('templates.aiPromptPlaceholder')}
                className="h-8 min-w-[200px] flex-1 bg-surface text-xs"
              />
              {ai.streaming ? (
                <Button size="sm" variant="dangerOutline" onClick={() => { aiAbortRef.current?.abort(); aiAbortRef.current = null; setAi(prev => ({ ...prev, streaming: false })); toast.info(t('templates.aiStoppedToast')); }}>
                  <Square className="h-3 w-3 fill-current" />{t('templates.aiStop')}
                </Button>
              ) : (
                <Button size="sm" variant="primary" disabled={!ai.prompt.trim()} onClick={() => void handleAiStream()}>
                  <Sparkles className="h-3.5 w-3.5" />{t('templates.aiGenerate')}
                </Button>
              )}
            </div>
            {llmConfigOptions.length > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                <Select size="sm" value={ai.configId} onValueChange={configId => setAi(prev => ({ ...prev, configId }))} allowEmpty emptyLabel={t('llm.overrideConfigDefault')} className="w-44 bg-surface" options={llmConfigOptions} />
                <Input value={ai.model} onChange={e => setAi(prev => ({ ...prev, model: e.target.value }))} placeholder={t('llm.overrideModelPlaceholder')} className="h-8 w-44 bg-surface font-mono text-xs" />
              </div>
            )}
            {ai.prevHtml !== null && !ai.streaming && (
              <div className="flex items-center justify-between gap-2 text-xs text-ink-secondary">
                <span>{t('templates.aiReplacedHint')}</span>
                <Button size="xs" variant="ghost" onClick={() => { patch({ htmlBody: ai.prevHtml! }); setAi(prev => ({ ...prev, prevHtml: null })); }}>
                  <Undo2 className="h-3 w-3" />{t('templates.aiUndo')}
                </Button>
              </div>
            )}
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <Segmented<'code' | 'split' | 'preview' | 'text'>
              size="sm"
              value={editorTab}
              onChange={setEditorTab}
              options={editorTabOptions}
            />
            <div className="flex flex-wrap items-center gap-2">
              <Button size="xs" variant="ghost" onClick={() => setGuideOpen(true)}><BookOpen className="h-3.5 w-3.5" />{t('templates.guide.btn')}</Button>
              <Button size="xs" variant="secondary" onClick={() => setFullscreenPreviewOpen(true)}><Maximize2 className="h-3.5 w-3.5" />{t('common.fullscreenPreview')}</Button>
              {(editorTab === 'preview' || editorTab === 'split') && (
                <>
                  {sampleQrDataUrl && form.htmlBody.includes('{{.QRCode') && (
                    <span className="inline-flex items-center gap-1 text-[11px] font-medium text-success-ink"><QrCode className="h-3 w-3" />{t('templates.qrPreviewActive')}</span>
                  )}
                  {renderPreviewControls(true)}
                </>
              )}
            </div>
          </div>

          {needsSampleQr && (editorTab === 'preview' || editorTab === 'split') && (
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs text-ink-muted">{t('templates.qrCustomText')}:</span>
              <Input value={customQrText} onChange={e => setCustomQrText(e.target.value)} placeholder={t('templates.qrCustomPlaceholder')} className="h-7 max-w-sm font-mono text-xs" />
            </div>
          )}

          {(editorTab === 'code' || editorTab === 'split') && (
            <div className="space-y-3">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-xs text-ink-muted">{t('templates.insertVariable')}</span>
                {renderVarChips(TEMPLATE_VARS)}
              </div>
              <div className={editorTab === 'split' ? 'grid gap-3 lg:grid-cols-2' : ''}>
                <Field label={t('templates.htmlBody')} error={formErrs.errors.html_body}>
                  <div className="h-[320px] group-data-[expanded=true]/sheet:h-[52vh]">
                    <CodeEditor ref={editorRef} value={form.htmlBody} onChange={htmlBody => { patch({ htmlBody }); formErrs.clearField('html_body'); }} language="html" height="100%" />
                  </div>
                </Field>
                {editorTab === 'split' && !fullscreenPreviewOpen && (
                  <Field label={t('templates.tab.preview')}>
                    <div className="overflow-hidden rounded-xl border border-border bg-surface-muted/45 p-2">
                      {renderPreviewSubjectStrip()}
                      <div className="flex justify-center">
                        <TemplatePreviewFrame srcDoc={previewSrcDoc} className={`h-[320px] w-full rounded-lg border border-border-strong bg-white shadow-xs transition-[max-width] duration-200 group-data-[expanded=true]/sheet:h-[52vh] ${previewViewport === 'mobile' ? 'max-w-[390px]' : ''}`} />
                      </div>
                    </div>
                  </Field>
                )}
              </div>
            </div>
          )}

          {editorTab === 'preview' && !fullscreenPreviewOpen && (
            <div className="rounded-xl border border-border bg-surface-muted/45 p-3">
              {renderPreviewSubjectStrip()}
              <div className="flex justify-center">
                <TemplatePreviewFrame srcDoc={previewSrcDoc} className={`h-[380px] w-full rounded-lg border border-border-strong bg-white shadow-xs transition-[max-width] duration-200 group-data-[expanded=true]/sheet:h-[60vh] ${previewViewport === 'mobile' ? 'max-w-[390px]' : ''}`} />
              </div>
            </div>
          )}

          {editorTab === 'text' && (
            <div className="space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-xs text-ink-muted">{t('templates.insertVariable')}</span>
                  {renderVarChips(TEXT_TEMPLATE_VARS)}
                </div>
                <Button size="xs" variant="secondary" disabled={!form.htmlBody.trim()} onClick={() => { patch({ textBody: htmlToPlainText(form.htmlBody) }); formErrs.clearField('text_body'); }}>
                  <FileText className="h-3 w-3" />{t('templates.extractTextFromHtml')}
                </Button>
              </div>
              <Field label={t('templates.textBody')} error={formErrs.errors.text_body}>
                <Textarea ref={textAreaRef} rows={8} value={form.textBody} hasError={Boolean(formErrs.errors.text_body)} onChange={e => { patch({ textBody: e.target.value }); formErrs.clearField('text_body'); }} placeholder={t('templates.textPlaceholder')} />
              </Field>
            </div>
          )}

          <TemplateSpamPanel key={`${editing?.id ?? 'new'}-${sessionKey}`} subject={form.subject} htmlBody={form.htmlBody} textBody={form.textBody} />

          <div className="space-y-4 border-t border-border pt-4">
            <Field label={t('templates.linkLabels')} hint={t('templates.linkLabelsHint')} error={formErrs.errors.link_labels}>
              <Input value={form.linkLabels} hasError={Boolean(formErrs.errors.link_labels)} onChange={e => { patch({ linkLabels: e.target.value }); formErrs.clearField('link_labels'); }} placeholder={t('templates.linkLabelsPlaceholder')} className="font-mono text-xs" />
              {customLinkVars.length > 0 && (
                <div className="mt-2 flex flex-wrap items-center gap-1.5">
                  <span className="text-[11px] text-ink-muted">{t('templates.linkVarsLabel')}</span>
                  {renderVarChips(customLinkVars)}
                </div>
              )}
            </Field>

            <Field label={t('common.remark')} error={formErrs.errors.notes}>
              <Textarea rows={2} value={form.notes} hasError={Boolean(formErrs.errors.notes)} onChange={e => { patch({ notes: e.target.value }); formErrs.clearField('notes'); }} placeholder={t('templates.notesPlaceholder')} />
            </Field>

            {(attachmentsQuery.data ?? []).length > 0 && (
              <Field label={t('templates.bindAttachments')}>
                <div className="flex flex-wrap gap-2">
                  {(attachmentsQuery.data ?? []).map(att => {
                    const picked = attachmentIdSet.has(att.id);
                    return (
                      <button
                        key={att.id}
                        type="button"
                        aria-pressed={picked}
                        onClick={() => setForm(prev => ({ ...prev, attachmentIds: picked ? prev.attachmentIds.filter(x => x !== att.id) : [...prev.attachmentIds, att.id] }))}
                        className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs transition-colors ${picked ? 'border-brand bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-secondary hover:bg-surface-hover'}`}
                      >
                        {picked ? <Check className="h-3 w-3 shrink-0" aria-hidden /> : <Paperclip className="h-3 w-3 shrink-0 opacity-70" aria-hidden />}
                        <span>{att.name}</span>
                      </button>
                    );
                  })}
                </div>
              </Field>
            )}

            <Field label={t('templates.col.status')}>
              <Select value={form.status} onValueChange={v => patch({ status: normalizeTemplateStatus(v) })} options={statusOptions} />
            </Field>
          </div>
        </div>
      </Sheet>

      <TemplateBlueprintsModal
        open={blueprintsOpen}
        onOpenChange={setBlueprintsOpen}
        onApply={handleApplyBlueprint}
      />
      <TemplateGuideModal open={guideOpen} onOpenChange={setGuideOpen} onInsert={insertBodyVar} />

      <Modal
        open={fullscreenPreviewOpen}
        onOpenChange={setFullscreenPreviewOpen}
        title={`${t('common.fullscreenPreview')} · ${form.name.trim() || t('templates.new')}`}
        description={substituteTemplatePreviewText(form.subject, previewSampleData, form.name).trim() || undefined}
        size="xl"
        expandable
        defaultExpanded
        footer={<Button variant="primary" size="sm" onClick={() => setFullscreenPreviewOpen(false)}>{t('common.close')}</Button>}
      >
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-end gap-2">{renderPreviewControls(true)}</div>
          <div className="flex justify-center rounded-xl border border-border bg-surface-muted/45 p-3">
            <TemplatePreviewFrame srcDoc={previewSrcDoc} className={`h-[calc(94vh-220px)] min-h-[460px] w-full rounded-lg border border-border-strong bg-white shadow-sm ${previewViewport === 'mobile' ? 'max-w-[390px]' : ''}`} />
          </div>
        </div>
      </Modal>
    </>
  );
}
