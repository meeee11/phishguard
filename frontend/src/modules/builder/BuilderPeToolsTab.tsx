import { useRef, useState, type DragEvent } from 'react';
import {
  CheckCircle2, Download, FileCode2, FileKey2, Image as ImageIcon, Layers,
  ShieldAlert, ShieldOff, Sparkles, Upload, Wrench, X,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle,
} from '@/design-system';
import { triggerBlobDownload } from '@/api/client';
import { peInspect, peTransform, type PeTransformAction } from '@/api/builder';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatBytes } from '@/lib/format';

interface PeOpMeta {
  id: PeTransformAction;
  labelKey: TranslationKey;
  descKey: TranslationKey;
  icon: typeof Wrench;
  group: 'sign' | 'resource';
  extra?: 'icon' | 'source' | 'sig';
}

const PE_OPS: readonly PeOpMeta[] = [
  { id: 'strip_manifest', labelKey: 'builder.pe.op.strip_manifest', descKey: 'builder.pe.opDesc.strip_manifest', icon: ShieldOff, group: 'resource' },
  { id: 'replace_icon', labelKey: 'builder.pe.op.replace_icon', descKey: 'builder.pe.opDesc.replace_icon', icon: ImageIcon, group: 'resource', extra: 'icon' },
  { id: 'copy_resources', labelKey: 'builder.pe.op.copy_resources', descKey: 'builder.pe.opDesc.copy_resources', icon: Layers, group: 'resource', extra: 'source' },
  { id: 'extract_signature', labelKey: 'builder.pe.op.extract_signature', descKey: 'builder.pe.opDesc.extract_signature', icon: FileKey2, group: 'sign' },
  { id: 'remove_signature', labelKey: 'builder.pe.op.remove_signature', descKey: 'builder.pe.opDesc.remove_signature', icon: ShieldAlert, group: 'sign' },
  { id: 'add_signature', labelKey: 'builder.pe.op.add_signature', descKey: 'builder.pe.opDesc.add_signature', icon: Sparkles, group: 'sign', extra: 'sig' },
];

interface FileDropzoneProps {
  label: string;
  accept?: string;
  file: File | null;
  onChange: (file: File | null) => void;
}

function FileDropzone({ label, accept, file, onChange }: FileDropzoneProps) {
  const { t } = useT();
  const inputRef = useRef<HTMLInputElement | null>(null);
  const [dragging, setDragging] = useState(false);

  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragging(false);
    const dropped = e.dataTransfer.files?.[0];
    if (dropped) onChange(dropped);
  };

  return (
    <div className="space-y-1.5">
      <div className="text-xs font-medium text-ink">{label}</div>
      <input
        ref={inputRef}
        type="file"
        accept={accept}
        className="hidden"
        onChange={e => onChange(e.target.files?.[0] ?? null)}
      />
      <div
        role="button"
        tabIndex={0}
        onClick={() => inputRef.current?.click()}
        onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); inputRef.current?.click(); } }}
        onDragOver={e => { e.preventDefault(); setDragging(true); }}
        onDragLeave={() => setDragging(false)}
        onDrop={onDrop}
        className={cn(
          'flex items-center justify-between gap-3 rounded-xl border border-dashed px-4 py-3.5 transition-colors',
          dragging
            ? 'border-brand bg-brand-soft/45'
            : file
              ? 'border-brand-border bg-brand-soft/20'
              : 'border-border-strong bg-surface-muted/25 hover:border-brand/60 hover:bg-surface-hover/50',
        )}
      >
        {file ? (
          <>
            <div className="flex min-w-0 items-center gap-3">
              <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-brand-border bg-brand-soft text-brand-ink" aria-hidden>
                <FileCode2 className="h-4 w-4" />
              </span>
              <div className="min-w-0">
                <p className="truncate text-sm font-medium text-ink">{file.name}</p>
                <p className="font-mono text-[11px] text-ink-muted tnum">{formatBytes(file.size)}</p>
              </div>
            </div>
            <Button
              size="iconSm"
              variant="ghost"
              title={t('exetools.pe.clearFile')}
              aria-label={t('exetools.pe.clearFile')}
              onClick={e => { e.stopPropagation(); onChange(null); if (inputRef.current) inputRef.current.value = ''; }}
            >
              <X className="h-3.5 w-3.5" />
            </Button>
          </>
        ) : (
          <div className="flex w-full items-center gap-3 text-left">
            <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-border bg-surface text-ink-muted" aria-hidden>
              <Upload className="h-4 w-4" />
            </span>
            <div className="min-w-0">
              <p className="text-xs font-medium text-ink">{t('exetools.pe.dropHint')}</p>
              {accept && <p className="mt-0.5 font-mono text-[11px] text-ink-muted">{accept}</p>}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

interface BuilderPeToolsTabProps {
  onError: (msg: string) => void;
}

export function BuilderPeToolsTab({ onError }: BuilderPeToolsTabProps) {
  const { t } = useT();
  const [peAction, setPeAction] = useState<PeTransformAction>('strip_manifest');
  const [peFile, setPeFile] = useState<File | null>(null);
  const [peIcon, setPeIcon] = useState<File | null>(null);
  const [peSource, setPeSource] = useState<File | null>(null);
  const [peSig, setPeSig] = useState<File | null>(null);
  const [inspectResult, setInspectResult] = useState<{ signed: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState('');

  const activeOp = PE_OPS.find(op => op.id === peAction) ?? PE_OPS[0]!;
  const extraMissing =
    (activeOp.extra === 'icon' && !peIcon)
    || (activeOp.extra === 'source' && !peSource)
    || (activeOp.extra === 'sig' && !peSig);

  const runInspect = async () => {
    if (!peFile) return;
    setBusy('inspect');
    onError('');
    try {
      const res = await peInspect(peFile);
      setInspectResult({
        signed: res.signed,
        text: res.signed ? t('builder.pe.signed', { size: res.size }) : t('builder.pe.unsigned'),
      });
    } catch (e) {
      onError(e instanceof Error ? e.message : t('builder.opFailed'));
    } finally {
      setBusy('');
    }
  };

  const runTransform = async () => {
    if (!peFile) return;
    setBusy('transform');
    onError('');
    try {
      const res = await peTransform(peAction, peFile, {
        icon: peIcon ?? undefined,
        source: peSource ?? undefined,
        sig: peSig ?? undefined,
      });
      triggerBlobDownload(res.blob, res.filename);
      toast.success(t('builder.pe.done', { filename: res.filename }));
    } catch (e) {
      onError(e instanceof Error ? e.message : t('builder.opFailed'));
    } finally {
      setBusy('');
    }
  };

  const renderOpGroup = (title: string, ops: PeOpMeta[]) => (
    <div className="space-y-2">
      <div className="text-[11px] font-semibold tracking-wide text-ink-muted uppercase">{title}</div>
      <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-1">
        {ops.map(op => {
          const Icon = op.icon;
          const active = op.id === peAction;
          return (
            <button
              key={op.id}
              type="button"
              onClick={() => { setPeAction(op.id); onError(''); }}
              className={cn(
                'flex items-start gap-3 rounded-xl border p-3 text-left transition-all',
                active
                  ? 'border-brand bg-brand-soft/40 shadow-xs ring-1 ring-brand/25'
                  : 'border-border bg-surface hover:border-border-strong hover:bg-surface-hover/50',
              )}
            >
              <span className={cn(
                'mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border',
                active ? 'border-brand-border bg-brand-soft text-brand-ink' : 'border-border bg-surface-muted text-ink-secondary',
              )} aria-hidden>
                <Icon className="h-4 w-4" />
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-ink">{t(op.labelKey)}</span>
                  {active && <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-brand" aria-hidden />}
                </div>
                <p className="mt-0.5 text-[11px] leading-relaxed text-ink-muted">{t(op.descKey)}</p>
              </div>
            </button>
          );
        })}
      </div>
    </div>
  );

  return (
    <div className="grid gap-5 lg:grid-cols-[360px_minmax(0,1fr)]">
      <Card>
        <CardHeader>
          <div>
            <CardTitle>{t('builder.pe.selectOp')}</CardTitle>
            <CardDescription>{t('builder.pe.subtitle')}</CardDescription>
          </div>
        </CardHeader>
        <CardContent className="space-y-4">
          {renderOpGroup(t('exetools.pe.groupResource'), PE_OPS.filter(o => o.group === 'resource'))}
          {renderOpGroup(t('exetools.pe.groupSign'), PE_OPS.filter(o => o.group === 'sign'))}
        </CardContent>
      </Card>

      <Card className="self-start">
        <CardHeader>
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle>{t('builder.pe.workspace')}</CardTitle>
            <Badge size="sm" tone="brand">{t(activeOp.labelKey)}</Badge>
          </div>
          <CardDescription>{t(activeOp.descKey)}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <FileDropzone
            label={t('builder.pe.targetFile')}
            accept=".exe,.dll"
            file={peFile}
            onChange={f => { setPeFile(f); setInspectResult(null); }}
          />

          {activeOp.extra === 'icon' && (
            <FileDropzone label={t('exetools.pe.fileIcon')} accept=".ico" file={peIcon} onChange={setPeIcon} />
          )}
          {activeOp.extra === 'source' && (
            <FileDropzone label={t('exetools.pe.fileSourceOptional')} accept=".exe,.dll" file={peSource} onChange={setPeSource} />
          )}
          {activeOp.extra === 'sig' && (
            <FileDropzone label={t('exetools.pe.fileSig')} accept=".sig,.pem,.der" file={peSig} onChange={setPeSig} />
          )}

          <div className="flex flex-wrap items-center gap-2 border-t border-border pt-4">
            <Button
              size="sm"
              variant="primary"
              loading={busy === 'transform'}
              disabled={!peFile || extraMissing}
              onClick={() => void runTransform()}
            >
              <Download className="h-3.5 w-3.5" />
              {t('builder.pe.transform')}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              loading={busy === 'inspect'}
              disabled={!peFile}
              onClick={() => void runInspect()}
            >
              <Wrench className="h-3.5 w-3.5" />
              {t('builder.pe.inspect')}
            </Button>
          </div>

          {inspectResult && (
            <Alert
              tone={inspectResult.signed ? 'success' : 'info'}
              title={inspectResult.text}
            />
          )}
        </CardContent>
      </Card>
    </div>
  );
}
