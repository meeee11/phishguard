import { useEffect, useState } from 'react';
import { Calendar, Eye, FileCode2, FileText, Sparkles } from 'lucide-react';
import { toast } from 'sonner';
import {
  createDynamicAttachment, parseAttachmentSpec, updateAttachment, uploadAttachment,
  type DocxTemplateSpec, type ICSInviteSpec, type PDFDocSpec,
} from '@/api/content';
import { getErrorMessage } from '@/api/client';
import type { Attachment } from '@/api/generated';
import { Button, Modal, ModalClose, Segmented } from '@/design-system';
import { useT } from '@/i18n';
import {
  getDefaultIcs, getDefaultPdf, getIcsPresets, getPdfPresets, localInputToRFC3339,
  rfc3339ToLocalInput, type DynamicMode,
} from './dynamicAttachmentPresets';
import { DynamicDocxForm } from './DynamicDocxForm';
import { DynamicIcsForm } from './DynamicIcsForm';
import { DynamicPdfForm } from './DynamicPdfForm';

export interface DynamicAttachmentModalProps {
  open: boolean;
  editing: Attachment | null;
  onOpenChange: (open: boolean) => void;
  onSaved: (item: Attachment, openPreview?: boolean) => void;
}

export function DynamicAttachmentModal({ open, editing, onOpenChange, onSaved }: DynamicAttachmentModalProps) {
  const { t, locale } = useT();

  const [mode, setMode] = useState<DynamicMode>('pdf_doc');
  const [name, setName] = useState(() => getPdfPresets(locale)[0]!.filename);
  const [pdfSpec, setPdfSpec] = useState<PDFDocSpec>(() => getDefaultPdf(locale));
  const [icsSpec, setIcsSpec] = useState<ICSInviteSpec>(() => getDefaultIcs(locale));
  const [icsLocalTime, setIcsLocalTime] = useState('');
  const [docxDynamicEnabled, setDocxDynamicEnabled] = useState(true);
  const [saving, setSaving] = useState(false);
  const [initialSig, setInitialSig] = useState('');

  const isEditing = editing !== null;
  const editingDocxSpec = editing ? parseAttachmentSpec<DocxTemplateSpec>(editing.spec_json) : null;

  useEffect(() => {
    if (!open) { setInitialSig(''); return; }
    const defaultPdf = getDefaultPdf(locale);
    const defaultIcs = getDefaultIcs(locale);
    if (!editing) {
      const defPdf = { ...defaultPdf };
      const defIcs = { ...defaultIcs };
      const defName = getPdfPresets(locale)[0]!.filename;
      setMode('pdf_doc');
      setName(defName);
      setPdfSpec(defPdf);
      setIcsSpec(defIcs);
      setIcsLocalTime('');
      setDocxDynamicEnabled(true);
      setInitialSig(JSON.stringify({ mode: 'pdf_doc', name: defName, pdfSpec: defPdf, icsSpec: defIcs, icsLocalTime: '', docxDynamicEnabled: true }));
      return;
    }
    setName(editing.name);
    if (editing.kind === 'pdf_doc') {
      const parsedPdf = { ...defaultPdf, ...(parseAttachmentSpec<Partial<PDFDocSpec>>(editing.spec_json) ?? {}) };
      setMode('pdf_doc');
      setPdfSpec(parsedPdf);
      setInitialSig(JSON.stringify({ mode: 'pdf_doc', name: editing.name, pdfSpec: parsedPdf, icsSpec: defaultIcs, icsLocalTime: '', docxDynamicEnabled: true }));
    } else if (editing.kind === 'ics_invite') {
      const parsed = { ...defaultIcs, ...(parseAttachmentSpec<Partial<ICSInviteSpec>>(editing.spec_json) ?? {}) };
      const localTime = rfc3339ToLocalInput(parsed.start_time);
      setMode('ics_invite');
      setIcsSpec(parsed);
      setIcsLocalTime(localTime);
      setInitialSig(JSON.stringify({ mode: 'ics_invite', name: editing.name, pdfSpec: defaultPdf, icsSpec: parsed, icsLocalTime: localTime, docxDynamicEnabled: true }));
    } else {
      const dynEnabled = editing.kind === 'docx_template';
      setMode('docx_template');
      setDocxDynamicEnabled(dynEnabled);
      setInitialSig(JSON.stringify({ mode: 'docx_template', name: editing.name, pdfSpec: defaultPdf, icsSpec: defaultIcs, icsLocalTime: '', docxDynamicEnabled: dynEnabled }));
    }
  }, [open, editing, locale]);

  const handleModeChange = (next: DynamicMode) => {
    setMode(next);
    if (!isEditing) {
      if (next === 'pdf_doc') setName(getPdfPresets(locale)[0]!.filename);
      else if (next === 'ics_invite') setName(getIcsPresets(locale)[0]!.filename);
    }
  };

  const handleSave = async (previewAfter = false) => {
    if (!name.trim()) {
      toast.error(t('attachments.modal.filename'));
      return;
    }
    setSaving(true);
    try {
      let saved: Attachment;
      if (mode === 'pdf_doc') {
        if (!pdfSpec.title.trim()) {
          toast.error(t('attachments.pdf.title'));
          setSaving(false);
          return;
        }
        const specStr = JSON.stringify(pdfSpec);
        saved = isEditing
          ? await updateAttachment(editing.id, { name: name.trim(), kind: 'pdf_doc', spec: specStr })
          : await createDynamicAttachment({ name: name.trim(), kind: 'pdf_doc', spec: specStr });
      } else if (mode === 'ics_invite') {
        if (!icsSpec.summary.trim()) {
          toast.error(t('attachments.ics.summary'));
          setSaving(false);
          return;
        }
        const payload: ICSInviteSpec = {
          ...icsSpec,
          start_time: localInputToRFC3339(icsLocalTime),
          duration_min: Math.max(15, Math.min(480, Number(icsSpec.duration_min) || 60)),
          reminder_min: Math.max(0, Math.min(1440, Number(icsSpec.reminder_min) || 0)),
        };
        const specStr = JSON.stringify(payload);
        saved = isEditing
          ? await updateAttachment(editing.id, { name: name.trim(), kind: 'ics_invite', spec: specStr })
          : await createDynamicAttachment({ name: name.trim(), kind: 'ics_invite', spec: specStr });
      } else if (isEditing) {
        saved = await updateAttachment(editing.id, {
          name: name.trim(),
          kind: docxDynamicEnabled ? 'docx_template' : 'static',
        });
      } else {
        setSaving(false);
        return;
      }
      toast.success(isEditing ? t('attachments.modal.updated') : t('attachments.modal.created'));
      onSaved(saved, previewAfter);
      onOpenChange(false);
    } catch (err) {
      toast.error(getErrorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const handleUploadDocx = async (file: File) => {
    if (!file.name.toLowerCase().endsWith('.docx')) {
      toast.error(t('attachments.docx.onlyDocx'));
      return;
    }
    if (file.size > 25 * 1024 * 1024) {
      toast.error(t('attachments.tooLarge', { name: file.name, maxMb: 25 }));
      return;
    }
    setSaving(true);
    try {
      const created = await uploadAttachment(file, { kind: 'docx_template' });
      const spec = parseAttachmentSpec<DocxTemplateSpec>(created.spec_json);
      toast.success(t('attachments.docx.uploaded', { count: spec?.detected_vars?.length ?? 0 }));
      onSaved(created, false);
      onOpenChange(false);
    } catch (err) {
      toast.error(getErrorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const canSaveForm = mode !== 'docx_template' || isEditing;
  const isDirty = Boolean(
    open &&
    initialSig &&
    JSON.stringify({ mode, name, pdfSpec, icsSpec, icsLocalTime, docxDynamicEnabled }) !== initialSig,
  );

  return (
    <Modal
      open={open}
      dirty={isDirty && !saving}
      onOpenChange={onOpenChange}
      title={isEditing ? t('attachments.modal.editTitle') : t('attachments.modal.createTitle')}
      description={t('attachments.modal.desc')}
      size="xl"
      expandable
      footer={
        <>
          <ModalClose asChild>
            <Button variant="secondary" size="sm">
              {t('common.cancel')}
            </Button>
          </ModalClose>
          {canSaveForm && mode !== 'docx_template' && (
            <Button variant="secondary" size="sm" loading={saving} onClick={() => void handleSave(true)}>
              <Eye className="h-3.5 w-3.5" />
              {t('attachments.modal.saveAndPreview')}
            </Button>
          )}
          {canSaveForm && (
            <Button variant="primary" size="sm" loading={saving} onClick={() => void handleSave(false)}>
              <Sparkles className="h-3.5 w-3.5" />
              {isEditing ? t('common.save') : t('attachments.modal.saveCreate')}
            </Button>
          )}
        </>
      }
    >
      <div className="space-y-5">
        {!isEditing && (
          <div className="flex flex-wrap items-center justify-between gap-3">
            <Segmented<DynamicMode>
              value={mode}
              onChange={handleModeChange}
              options={[
                { value: 'pdf_doc', label: t('attachments.modal.modePdf'), icon: <FileText className="h-3.5 w-3.5" /> },
                { value: 'ics_invite', label: t('attachments.modal.modeIcs'), icon: <Calendar className="h-3.5 w-3.5" /> },
                { value: 'docx_template', label: t('attachments.modal.modeDocx'), icon: <FileCode2 className="h-3.5 w-3.5" /> },
              ]}
            />
          </div>
        )}

        {mode === 'pdf_doc' && (
          <DynamicPdfForm
            isEditing={isEditing}
            name={name}
            onNameChange={setName}
            pdfSpec={pdfSpec}
            setPdfSpec={setPdfSpec}
          />
        )}

        {mode === 'ics_invite' && (
          <DynamicIcsForm
            isEditing={isEditing}
            name={name}
            onNameChange={setName}
            icsSpec={icsSpec}
            setIcsSpec={setIcsSpec}
            icsLocalTime={icsLocalTime}
            onIcsLocalTimeChange={setIcsLocalTime}
          />
        )}

        {mode === 'docx_template' && (
          <DynamicDocxForm
            isEditing={isEditing}
            saving={saving}
            name={name}
            onNameChange={setName}
            docxDynamicEnabled={docxDynamicEnabled}
            onDocxDynamicEnabledChange={setDocxDynamicEnabled}
            editingDocxSpec={editingDocxSpec}
            onUploadDocx={f => void handleUploadDocx(f)}
          />
        )}
      </div>
    </Modal>
  );
}
