import { useRef, useState, type ReactNode } from 'react';
import { BadgeCheck, FileCode2, Package, Play, Stamp, Upload, X } from 'lucide-react';
import { toast } from 'sonner';
import {
  addSignature, checkSignature, copyResources, copySignature, extractSignature,
  fullProcess, removeSignature, replaceIcon, stripManifest, type SignatureCheckResponse,
} from '@/api/exetools';
import { getErrorMessage, triggerBlobDownload, type BlobDownloadResult } from '@/api/client';
import { Alert, Badge, Button, Card, CardContent, CardHeader, CardTitle } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { formatBytes } from '@/lib/format';

type PeFieldKey = 'file' | 'source' | 'target' | 'sig' | 'icon';
type FileMap = Partial<Record<PeFieldKey, File>>;
type PeFieldSpec = { key: PeFieldKey; labelKey: TranslationKey; accept: string; optional?: boolean };
type PeOpId =
  | 'checkSignature' | 'extractSignature' | 'removeSignature' | 'copySignature'
  | 'addSignature' | 'replaceIcon' | 'copyResources' | 'stripManifest' | 'fullProcess';
type PeOpDef = { id: PeOpId; fields: PeFieldSpec[]; download?: (f: FileMap) => Promise<BlobDownloadResult> };

const F: Record<'exe' | 'src' | 'srcOpt' | 'tgt' | 'sig' | 'ico', PeFieldSpec> = {
  exe: { key: 'file', labelKey: 'exetools.pe.fileExe', accept: '.exe' },
  src: { key: 'source', labelKey: 'exetools.pe.fileSource', accept: '.exe' },
  srcOpt: { key: 'source', labelKey: 'exetools.pe.fileSourceOptional', accept: '.exe', optional: true },
  tgt: { key: 'target', labelKey: 'exetools.pe.fileTarget', accept: '.exe' },
  sig: { key: 'sig', labelKey: 'exetools.pe.fileSig', accept: '.sig,.der,.pem' },
  ico: { key: 'icon', labelKey: 'exetools.pe.fileIcon', accept: '.ico' },
};

const GROUPS: Array<{ titleKey: TranslationKey; icon: ReactNode; iconTone: string; ops: PeOpDef[] }> = [
  {
    titleKey: 'exetools.pe.groupSign', icon: <Stamp className="h-3.5 w-3.5" />, iconTone: 'bg-brand-soft text-brand-ink',
    ops: [
      { id: 'checkSignature', fields: [F.exe] },
      { id: 'extractSignature', fields: [F.exe], download: f => extractSignature(f.file!) },
      { id: 'removeSignature', fields: [F.exe], download: f => removeSignature(f.file!) },
      { id: 'copySignature', fields: [F.src, F.tgt], download: f => copySignature(f.source!, f.target!) },
      { id: 'addSignature', fields: [F.exe, F.sig], download: f => addSignature(f.file!, f.sig!) },
    ],
  },
  {
    titleKey: 'exetools.pe.groupResource', icon: <Package className="h-3.5 w-3.5" />, iconTone: 'bg-info-soft text-info-ink',
    ops: [
      { id: 'replaceIcon', fields: [F.exe, F.ico], download: f => replaceIcon(f.file!, f.icon!) },
      { id: 'copyResources', fields: [F.exe, F.src], download: f => copyResources(f.file!, f.source!) },
      { id: 'stripManifest', fields: [F.exe], download: f => stripManifest(f.file!) },
    ],
  },
  {
    titleKey: 'exetools.pe.groupFull', icon: <BadgeCheck className="h-3.5 w-3.5" />, iconTone: 'bg-success-soft text-success-ink',
    ops: [{ id: 'fullProcess', fields: [F.exe, F.ico, F.srcOpt], download: f => fullProcess(f.file!, f.icon!, f.source) }],
  },
];

export function PeToolsTab() {
  const { t } = useT();
  return (
    <div className="space-y-6">
      <p className="text-xs text-ink-muted">{t('exetools.pe.subtitle')}</p>
      {GROUPS.map(group => (
        <section key={group.titleKey} className="space-y-3">
          <div className="flex items-center gap-2">
            <span className={`flex h-6 w-6 items-center justify-center rounded-md ${group.iconTone}`}>{group.icon}</span>
            <h3 className="text-sm font-semibold text-ink">{t(group.titleKey)}</h3>
            <Badge size="sm" tone="neutral">{group.ops.length}</Badge>
          </div>
          <div className="grid gap-4 @2xl/page:grid-cols-2 @5xl/page:grid-cols-3">{group.ops.map(op => <PeOpCard key={op.id} op={op} />)}</div>
        </section>
      ))}
    </div>
  );
}

function PeOpCard({ op }: { op: PeOpDef }) {
  const { t } = useT();
  const [files, setFiles] = useState<FileMap>({});
  const [busy, setBusy] = useState(false);
  const [cert, setCert] = useState<SignatureCheckResponse | null>(null);
  const ready = op.fields.every(f => f.optional || files[f.key]);

  const run = async () => {
    setBusy(true); setCert(null);
    try {
      if (!op.download) { setCert(await checkSignature(files.file!)); } else {
        const res = await op.download(files);
        triggerBlobDownload(res.blob, res.filename);
        if (res.warning) toast.warning(res.warning);
        toast.success(t('exetools.pe.done'));
      }
    } catch (err) { toast.error(getErrorMessage(err, t('exetools.pe.failed'))); } finally { setBusy(false); }
  };

  return (
    <Card className="flex h-full flex-col transition-[border-color,box-shadow] hover:border-border-strong hover:shadow-sm">
      <CardHeader className="pb-2">
        <CardTitle className="flex items-center gap-2 text-sm"><FileCode2 className="h-3.5 w-3.5 text-brand-ink" />{t(`exetools.pe.op.${op.id}`)}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-1 flex-col gap-3">
        <p className="text-xs leading-relaxed text-ink-muted">{t(`exetools.pe.opDesc.${op.id}`)}</p>
        <div className="space-y-2">
          {op.fields.map(field => (
            <FilePick
              key={field.key} accept={field.accept} file={files[field.key]}
              label={`${t(field.labelKey)}${field.optional ? `（${t('common.optional')}）` : ''}`}
              onPick={file => setFiles(prev => ({ ...prev, [field.key]: file }))}
            />
          ))}
        </div>
        {cert && <div aria-live="polite"><Alert tone={cert.signed ? 'success' : 'warning'}>{cert.signed ? t('exetools.pe.signedYes', { size: cert.size }) : t('exetools.pe.signedNo')}</Alert></div>}
        <div className="mt-auto pt-1">
          <Button variant="primary" size="sm" className="w-full" disabled={!ready} loading={busy} onClick={() => void run()}>
            <Play className="h-3.5 w-3.5" />{busy ? t('exetools.pe.running') : t('exetools.pe.run')}
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}

function FilePick({ label, accept, file, onPick }: { label: string; accept: string; file?: File; onPick: (file: File | undefined) => void }) {
  const { t } = useT();
  const inputRef = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);
  return (
    <label
      onDragOver={e => { e.preventDefault(); if (!dragging) setDragging(true); }}
      onDragLeave={() => setDragging(false)}
      onDrop={e => { e.preventDefault(); setDragging(false); const d = e.dataTransfer.files?.[0]; if (d) onPick(d); }}
      title={t('exetools.pe.dropHint')}
      className={`flex cursor-pointer items-center gap-2 rounded-lg border border-dashed px-3 py-2 text-xs transition-colors focus-within:border-brand focus-within:ring-2 focus-within:ring-brand/40 ${
        dragging ? 'border-brand bg-brand-soft/60' : file ? 'border-brand/50 bg-surface-muted/40' : 'border-border hover:border-border-strong'
      }`}
    >
      <input ref={inputRef} type="file" accept={accept} className="sr-only" onChange={e => onPick(e.target.files?.[0])} />
      <Upload className={`h-3.5 w-3.5 shrink-0 ${file ? 'text-brand-ink' : 'text-ink-muted'}`} />
      {file ? (
        <>
          <span className="min-w-0 flex-1 truncate font-medium text-brand-ink" title={file.name}>{file.name}</span>
          <span className="shrink-0 font-mono text-[10px] text-ink-muted tnum">{formatBytes(file.size)}</span>
          <button type="button" aria-label={t('exetools.pe.clearFile')} title={t('exetools.pe.clearFile')} onClick={e => { e.preventDefault(); e.stopPropagation(); if (inputRef.current) inputRef.current.value = ''; onPick(undefined); }} className="hit-target rounded p-0.5 text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink">
            <X className="h-3 w-3" />
          </button>
        </>
      ) : (
        <>
          <span className="flex-1 truncate text-ink-muted">{label}</span>
          <span className="shrink-0 rounded bg-surface-muted px-1.5 py-0.5 font-mono text-[10px] uppercase text-ink-placeholder">{accept.replace(/^\./, '').split(',')[0]}</span>
        </>
      )}
    </label>
  );
}
