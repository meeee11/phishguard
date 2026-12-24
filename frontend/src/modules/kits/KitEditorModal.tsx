import { useEffect, useMemo, useRef, useState, type DragEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Upload } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { listEmailTemplates, listScenarioCatalog } from '@/api/content';
import {
  createDrillKit, updateDrillKit,
  type CreateDrillKitRequest, type DrillKit, type DrillKitKind,
  type ScenarioSnapshot, type UpdateDrillKitRequest,
} from '@/api/kits';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Combobox, Field, Input, Modal, ModalClose, Segmented, Select, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { splitTokenList } from '@/lib/format';
import { readJsonFile } from '@/lib/jsonFile';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import {
  DEFAULT_KIT_ACCENT, KIT_ACCENT_SWATCHES, KIT_CATEGORIES, KIT_CHANNELS, KIT_DIFFICULTIES,
  kitCategoryLabelKey, kitChannelLabelKey, kitDifficultyLabelKey,
} from './kitMeta';

export interface KitEditorInitialSource {
  kind?: DrillKitKind;
  name?: string;
  description?: string;
  fromEmailTemplateId?: string;
  fromScenarioId?: string;
  fromCampaignId?: string;
}

interface KitEditorModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editing?: DrillKit | null;
  initialSource?: KitEditorInitialSource | null;
  onSaved?: (saved: DrillKit) => void;
}

interface KitFormState {
  kind: DrillKitKind; name: string; description: string; category: string; channel: string;
  difficulty: string; accentColor: string; tagsText: string; emailMode: 'existing' | 'manual';
  fromEmailId: string; emailSubject: string; emailHtml: string; emailText: string; emailLinkLabels: string;
  fromScenarioId: string; uploadedScenario: ScenarioSnapshot | null; fromCampaignId: string;
}

const EMPTY_FORM: KitFormState = {
  kind: 'bundle', name: '', description: '', category: 'general', channel: 'link', difficulty: 'easy',
  accentColor: DEFAULT_KIT_ACCENT, tagsText: '', emailMode: 'existing', fromEmailId: '',
  emailSubject: '', emailHtml: '', emailText: '', emailLinkLabels: '',
  fromScenarioId: '', uploadedScenario: null, fromCampaignId: '',
};

function buildInitialForm(editing?: DrillKit | null, src?: KitEditorInitialSource | null): KitFormState {
  if (editing) {
    return {
      ...EMPTY_FORM,
      kind: editing.kind, name: editing.name, description: editing.description || '',
      category: editing.category || 'general', channel: editing.channel || 'link',
      difficulty: editing.difficulty || 'easy', accentColor: editing.accent_color || DEFAULT_KIT_ACCENT,
      tagsText: (editing.tags ?? []).join(', '), emailMode: editing.has_email ? 'manual' : 'existing',
      emailSubject: editing.email?.subject ?? '', emailHtml: editing.email?.html_body ?? '',
      emailText: editing.email?.text_body ?? '', emailLinkLabels: editing.email?.link_labels ?? '',
    };
  }
  const initKind: DrillKitKind =
    src?.kind ?? (src?.fromCampaignId ? 'bundle'
      : src?.fromEmailTemplateId && !src?.fromScenarioId ? 'email'
        : src?.fromScenarioId && !src?.fromEmailTemplateId ? 'scenario' : 'bundle');
  return {
    ...EMPTY_FORM, kind: initKind, name: src?.name ?? '', description: src?.description ?? '', tagsText: 'custom',
    emailMode: src?.fromEmailTemplateId ? 'existing' : 'manual',
    fromEmailId: src?.fromEmailTemplateId ?? '', fromScenarioId: src?.fromScenarioId ?? '',
    fromCampaignId: src?.fromCampaignId ?? '',
  };
}

export function KitEditorModal({ open, onOpenChange, editing, initialSource, onSaved }: KitEditorModalProps) {
  const { t } = useT();
  const qc = useQueryClient();
  const scenarioJsonInputRef = useRef<HTMLInputElement>(null);
  const scenarioDragDepthRef = useRef(0);
  const hydratedKeyRef = useRef<string | null>(null);
  const [f, setF] = useState<KitFormState>(EMPTY_FORM);
  const [initialSig, setInitialSig] = useState('');
  const [scenarioDragActive, setScenarioDragActive] = useState(false);
  const patch = (next: Partial<KitFormState>) => setF(prev => ({ ...prev, ...next }));

  const emailsQuery = useQuery({
    queryKey: queryKeys.templates.picker('kits'),
    queryFn: () => fetchAllPages((page, pageSize) => listEmailTemplates(page, pageSize)),
    enabled: open && (f.kind === 'bundle' || f.kind === 'email'),
  });
  const scenariosQuery = useQuery({
    queryKey: queryKeys.scenarios.picker('kits'),
    queryFn: () => fetchAllPages((page, pageSize) => listScenarioCatalog(page, pageSize)),
    enabled: open && (f.kind === 'bundle' || f.kind === 'scenario'),
  });

  useEffect(() => {
    if (!open) { hydratedKeyRef.current = null; setInitialSig(''); return; }
    const nextKey = editing?.id ?? `new:${initialSource?.fromCampaignId ?? ''}:${initialSource?.fromEmailTemplateId ?? ''}:${initialSource?.fromScenarioId ?? ''}:${initialSource?.kind ?? ''}`;
    if (hydratedKeyRef.current === nextKey) return;
    hydratedKeyRef.current = nextKey;
    const init = buildInitialForm(editing, initialSource);
    setF(init);
    setInitialSig(JSON.stringify(init));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editing?.id, initialSource?.fromCampaignId, initialSource?.fromEmailTemplateId, initialSource?.fromScenarioId, initialSource?.kind]);

  const handleUploadScenarioJson = async (file: File) => {
    try {
      const parsed = await readJsonFile<ScenarioSnapshot>(file);
      if (!parsed || !Array.isArray(parsed.pages) || !parsed.pages.length) {
        toast.error(t('kits.editor.scenarioJsonInvalid'));
        return;
      }
      const normalized: ScenarioSnapshot = {
        ...parsed,
        pages: parsed.pages.map(p => ({ ...p, transitions: Array.isArray(p.transitions) ? p.transitions : [] })),
      };
      patch({ uploadedScenario: normalized, fromScenarioId: '', ...(!f.name.trim() && parsed.name ? { name: parsed.name } : {}) });
      toast.success(t('kits.editor.scenarioJsonLoaded', { count: parsed.pages.length }));
    } catch {
      toast.error(t('kits.editor.scenarioJsonInvalid'));
    }
  };

  const saveMutation = useMutation({
    mutationFn: () => {
      const base = {
        name: f.name.trim(), description: f.description.trim(), category: f.category,
        channel: f.channel, difficulty: f.difficulty, accent_color: f.accentColor,
        tags: splitTokenList(f.tagsText, /[,，]/),
      };
      const wantEmail = f.kind === 'bundle' || f.kind === 'email';
      const wantScenario = f.kind === 'bundle' || f.kind === 'scenario';
      const manualEmail = { subject: f.emailSubject.trim(), html_body: f.emailHtml, text_body: f.emailText, link_labels: f.emailLinkLabels.trim() };

      if (editing) {
        const body: UpdateDrillKitRequest = { ...base };
        if (!wantEmail) body.clear_email = true;
        else if (f.emailMode === 'existing' && f.fromEmailId) body.from_email_template_id = f.fromEmailId;
        else if (f.emailMode === 'manual') body.email = manualEmail;
        if (!wantScenario) body.clear_scenario = true;
        else if (f.uploadedScenario) body.scenario = f.uploadedScenario;
        else if (f.fromScenarioId) body.from_scenario_id = f.fromScenarioId;
        return updateDrillKit(editing.id, body);
      }

      const body: CreateDrillKitRequest = { ...base };
      if (f.fromCampaignId) {
        body.from_campaign_id = f.fromCampaignId;
      } else {
        if (wantEmail) {
          if (f.emailMode === 'existing' && f.fromEmailId) body.from_email_template_id = f.fromEmailId;
          else if (f.emailSubject.trim() || f.emailHtml.trim() || f.emailText.trim()) body.email = manualEmail;
        }
        if (wantScenario) {
          if (f.uploadedScenario) body.scenario = f.uploadedScenario;
          else if (f.fromScenarioId) body.from_scenario_id = f.fromScenarioId;
        }
      }
      return createDrillKit(body);
    },
    onSuccess: saved => {
      toast.success(t('kits.editor.savedToast'));
      void qc.invalidateQueries({ queryKey: queryKeys.kits.all });
      onSaved?.(saved);
      onOpenChange(false);
    },
    onError: err => toast.error(getErrorMessage(err, t('common.opFailed'))),
  });

  const showEmail = !f.fromCampaignId && (f.kind === 'bundle' || f.kind === 'email');
  const showScenario = !f.fromCampaignId && (f.kind === 'bundle' || f.kind === 'scenario');
  const hasEmailContent = Boolean(f.fromCampaignId) || (showEmail && ((f.emailMode === 'existing' && Boolean(f.fromEmailId)) || (f.emailMode === 'manual' && Boolean(f.emailSubject.trim())) || Boolean(editing?.has_email && f.emailMode === 'existing' && !f.fromEmailId)));
  const hasScenarioContent = Boolean(f.fromCampaignId) || (showScenario && (Boolean(f.fromScenarioId) || Boolean(f.uploadedScenario) || Boolean(editing?.has_scenario)));
  const canSubmit = Boolean(f.name.trim()) && (Boolean(f.fromCampaignId) || (f.kind === 'bundle' ? hasEmailContent && hasScenarioContent : f.kind === 'email' ? hasEmailContent : hasScenarioContent));
  const missingFields = useMemo(() => {
    const missing: string[] = [];
    if (!f.name.trim()) missing.push(t('kits.editor.missingName'));
    if (showEmail && !hasEmailContent) missing.push(t('kits.editor.missingEmail'));
    if (showScenario && !hasScenarioContent) missing.push(t('kits.editor.missingScenario'));
    return missing;
  }, [f.name, showEmail, hasEmailContent, showScenario, hasScenarioContent, t]);
  const isDirty = useMemo(() => Boolean(open && initialSig && JSON.stringify(f) !== initialSig), [open, initialSig, f]);
  useSaveShortcut(Boolean(open && canSubmit && !saveMutation.isPending), () => saveMutation.mutate(), { active: open });

  const scenarioDragHandlers = {
    onDragEnter: (e: DragEvent<HTMLDivElement>) => {
      if (!Array.from(e.dataTransfer.types).includes('Files')) return;
      e.preventDefault();
      scenarioDragDepthRef.current += 1;
      setScenarioDragActive(true);
    },
    onDragOver: (e: DragEvent<HTMLDivElement>) => {
      if (!Array.from(e.dataTransfer.types).includes('Files')) return;
      e.preventDefault();
      if (!scenarioDragActive) setScenarioDragActive(true);
    },
    onDragLeave: (e: DragEvent<HTMLDivElement>) => {
      e.preventDefault();
      scenarioDragDepthRef.current = Math.max(0, scenarioDragDepthRef.current - 1);
      if (scenarioDragDepthRef.current === 0) setScenarioDragActive(false);
    },
    onDrop: (e: DragEvent<HTMLDivElement>) => {
      e.preventDefault();
      scenarioDragDepthRef.current = 0;
      setScenarioDragActive(false);
      const file = e.dataTransfer.files?.[0];
      if (file) void handleUploadScenarioJson(file);
    },
  };

  return (
    <Modal
      open={open}
      dirty={isDirty && !saveMutation.isPending}
      onOpenChange={onOpenChange}
      title={editing ? t('kits.editor.editTitle') : t('kits.editor.createTitle')}
      description={t('kits.editor.desc')}
      size="lg"
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            {isDirty && <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge>}
            {!canSubmit && missingFields.length > 0 && (
              <span className="text-[11px] text-ink-muted">
                {t('kits.editor.missingFieldsHint', { fields: missingFields.join(' · ') })}
              </span>
            )}
          </div>
          <div className="flex items-center gap-2">
            <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
            <Button variant="primary" size="sm" disabled={!canSubmit} loading={saveMutation.isPending} onClick={() => saveMutation.mutate()}>{t('common.save')}</Button>
          </div>
        </div>
      }
    >
      <div className="space-y-4">
        {f.fromCampaignId ? (
          <Alert tone="info">{t('kits.editor.fromCampaignHint')}</Alert>
        ) : (
          <Field label={t('kits.editor.kindLabel')}>
            <Segmented<DrillKitKind> value={f.kind} onChange={kind => patch({ kind })} options={[{ value: 'bundle', label: t('kits.kind.bundle') }, { value: 'email', label: t('kits.kind.email') }, { value: 'scenario', label: t('kits.kind.scenario') }]} />
          </Field>
        )}

        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('kits.editor.nameLabel')} required><Input value={f.name} onChange={e => patch({ name: e.target.value })} placeholder={t('kits.editor.namePlaceholder')} /></Field>
          <Field label={t('kits.editor.tagsLabel')}><Input value={f.tagsText} onChange={e => patch({ tagsText: e.target.value })} placeholder={t('kits.editor.tagsPlaceholder')} /></Field>
        </div>

        <Field label={t('kits.editor.descLabel')}>
          <Textarea rows={2} value={f.description} onChange={e => patch({ description: e.target.value })} placeholder={t('kits.editor.descPlaceholder')} />
        </Field>

        <div className="grid gap-3 sm:grid-cols-4">
          <Field label={t('kits.editor.categoryLabel')}><Select value={f.category} onValueChange={category => patch({ category })} options={KIT_CATEGORIES.map(c => ({ value: c, label: t(kitCategoryLabelKey(c)) }))} /></Field>
          <Field label={t('kits.editor.channelLabel')}><Select value={f.channel} onValueChange={channel => patch({ channel })} options={KIT_CHANNELS.map(ch => ({ value: ch, label: t(kitChannelLabelKey(ch)) }))} /></Field>
          <Field label={t('kits.editor.difficultyLabel')}><Select value={f.difficulty} onValueChange={difficulty => patch({ difficulty })} options={KIT_DIFFICULTIES.map(d => ({ value: d, label: t(kitDifficultyLabelKey(d)) }))} /></Field>
          <Field label={t('kits.preview.accentColor')}>
            <div className="flex h-9 items-center gap-1.5">
              {KIT_ACCENT_SWATCHES.map(hex => {
                const selected = f.accentColor.toLowerCase() === hex.toLowerCase();
                return (
                  <button key={hex} type="button" aria-pressed={selected} onClick={() => patch({ accentColor: hex })} aria-label={hex} style={{ backgroundColor: hex }} className={`inline-flex h-6 w-6 items-center justify-center rounded-full border-2 transition-transform ${selected ? 'scale-110 border-ink' : 'border-surface hover:scale-105'}`}>
                    {selected && <Check className="h-3 w-3 text-on-brand" />}
                  </button>
                );
              })}
            </div>
          </Field>
        </div>

        {showEmail && (
          <div className="space-y-3 rounded-xl border border-border bg-surface-muted/25 p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="text-xs font-semibold text-ink">{t('kits.editor.emailSection')}</div>
              <Segmented<'existing' | 'manual'> size="sm" value={f.emailMode} onChange={emailMode => patch({ emailMode })} options={[{ value: 'existing', label: t('kits.editor.emailSourceExisting') }, { value: 'manual', label: t('kits.editor.emailSourceManual') }]} />
            </div>
            {f.emailMode === 'existing' ? (
              <Field label={t('kits.editor.selectEmail')} required={!editing?.has_email}>
                <Combobox value={f.fromEmailId} onValueChange={fromEmailId => patch({ fromEmailId })} allowEmpty searchPlaceholder={t('kits.editor.searchEmail')} options={(emailsQuery.data ?? []).map(tpl => ({ value: tpl.id, label: tpl.name, description: tpl.subject }))} />
              </Field>
            ) : (
              <div className="space-y-3">
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t('kits.editor.emailSubject')} required><Input value={f.emailSubject} onChange={e => patch({ emailSubject: e.target.value })} placeholder={t('kits.editor.emailSubjectPlaceholder')} /></Field>
                  <Field label={t('kits.editor.emailLinkLabels')}><Input value={f.emailLinkLabels} onChange={e => patch({ emailLinkLabels: e.target.value })} placeholder={t('kits.editor.linkLabelsPlaceholder')} /></Field>
                </div>
                <Field label={t('kits.editor.emailHtml')}><Textarea rows={5} className="font-mono text-xs" value={f.emailHtml} onChange={e => patch({ emailHtml: e.target.value })} placeholder={t('kits.editor.emailHtmlPlaceholder')} /></Field>
                <Field label={t('kits.editor.emailText')}><Textarea rows={2} className="font-mono text-xs" value={f.emailText} onChange={e => patch({ emailText: e.target.value })} placeholder={t('kits.editor.emailTextPlaceholder')} /></Field>
              </div>
            )}
          </div>
        )}

        {showScenario && (
          <div
            {...scenarioDragHandlers}
            className={cn(
              'space-y-3 rounded-xl border p-4 transition-colors',
              scenarioDragActive ? 'border-brand border-dashed bg-brand-soft/35 ring-2 ring-brand/15' : 'border-border bg-surface-muted/25',
            )}
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="text-xs font-semibold text-ink">{t('kits.editor.scenarioSection')}</div>
              <div>
                <input ref={scenarioJsonInputRef} type="file" accept="application/json,.json" className="hidden" onChange={e => { const file = e.target.files?.[0]; if (file) void handleUploadScenarioJson(file); e.target.value = ''; }} />
                <Button size="xs" variant="secondary" onClick={() => scenarioJsonInputRef.current?.click()}>
                  <Upload className="h-3 w-3" />{t('kits.editor.scenarioUploadJson')}
                </Button>
              </div>
            </div>
            {(f.uploadedScenario || (editing?.has_scenario && !f.fromScenarioId)) && (
              <Badge size="sm" tone="success">
                {t('kits.editor.scenarioCaptured', {
                  name: f.uploadedScenario?.name || editing?.scenario?.name || editing?.name || '—',
                  count: f.uploadedScenario?.pages.length ?? editing?.page_count ?? 0,
                })}
              </Badge>
            )}
            <Field label={t('kits.editor.selectScenario')} required={!f.uploadedScenario && !editing?.has_scenario}>
              <Combobox
                value={f.fromScenarioId}
                onValueChange={fromScenarioId => patch({ fromScenarioId, ...(fromScenarioId ? { uploadedScenario: null } : {}) })}
                allowEmpty
                searchPlaceholder={t('kits.editor.searchScenario')}
                options={(scenariosQuery.data ?? []).map(sc => ({ value: sc.id, label: sc.name, badge: `${sc.page_count}p`, description: sc.description || sc.entry_path || undefined }))}
              />
            </Field>
            <p className="text-[11px] text-ink-muted">{t('kits.editor.scenarioDropHint')}</p>
          </div>
        )}
      </div>
    </Modal>
  );
}
