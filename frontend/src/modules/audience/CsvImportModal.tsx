import { useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Download, FileSpreadsheet, Upload, X } from 'lucide-react';
import { importPeopleCsv, listRosters, type ImportPeopleCsvResponse } from '@/api/audience';
import { ApiError, triggerBlobDownload } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Button, Combobox, Field, IconButton, Input, Modal, ModalFooter, Segmented, Select } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { formatBytes } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { generateUUID } from '@/lib/uuid';
import { toRosterOptions } from './audienceUtils';

const INITIAL_CSV = {
  rosterMode: 'none' as 'none' | 'new' | 'existing',
  rosterName: '',
  rosterId: '',
  note: '',
  placementMode: 'move' as 'move' | 'add',
};

function CsvRowAlert({ tone, title, rows }: { tone: 'warning' | 'danger'; title: string; rows: Array<{ line: number; email?: string; text: string }> }) {
  const { t } = useT();
  return (
    <Alert tone={tone} title={title}>
      <ul className="mt-1 max-h-36 space-y-0.5 overflow-y-auto overscroll-contain font-mono text-[11px]">
        {rows.map((r, i) => <li key={i}>{t('audience.csv.errorLine', { line: r.line })} {r.email ? `(${r.email})` : ''}: {r.text}</li>)}
      </ul>
    </Alert>
  );
}

export function CsvImportModal({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useT();
  const fileInputRef = useRef<HTMLInputElement>(null);
  const [csvFile, setCsvFile] = useState<File | null>(null);
  const [commandId, setCommandId] = useState('');
  const [dragging, setDragging] = useState(false);
  const [form, setForm] = useState(INITIAL_CSV);
  const [result, setResult] = useState<ImportPeopleCsvResponse | null>(null);
  const [rowErrors, setRowErrors] = useState<Array<{ line: number; email?: string; message: string }>>([]);

  const selectFile = (file: File | null) => { setCsvFile(file); setCommandId(file ? generateUUID() : ''); setResult(null); setRowErrors([]); };
  const patchForm = (fn: (prev: typeof INITIAL_CSV) => typeof INITIAL_CSV) => {
    setForm(fn);
    if (csvFile) setCommandId(generateUUID());
  };
  useEffect(() => { if (open) { setCsvFile(null); setCommandId(''); setForm(INITIAL_CSV); setResult(null); setRowErrors([]); } }, [open]);

  const csvRostersQuery = useQuery({
    queryKey: queryKeys.rosters.picker,
    queryFn: () => fetchAllPages((page, pageSize) => listRosters(page, pageSize)),
    enabled: open && form.rosterMode === 'existing',
  });
  const csvImportMutation = useAppMutation({
    mutationFn: () => importPeopleCsv(csvFile!, {
      rosterName: form.rosterMode === 'new' ? form.rosterName.trim() || undefined : undefined,
      rosterId: form.rosterMode === 'existing' ? form.rosterId || undefined : undefined,
      note: form.note.trim() || undefined, placementMode: form.placementMode, commandId: commandId || undefined,
    }),
    successToast: res => t('audience.csv.importedToast', { created: res.created, updated: res.updated }),
    invalidate: [queryKeys.people.all, queryKeys.orgUnits.all, queryKeys.rosters.all],
    onSuccess: res => { setResult(res); setRowErrors([]); setCommandId(generateUUID()); },
    onError: err => {
      if (err instanceof ApiError && err.rowErrors?.length) setRowErrors(err.rowErrors);
      if (err instanceof ApiError && err.status >= 400 && err.status < 500) setCommandId(generateUUID());
    },
  });

  const handleDownloadSampleCsv = () => {
    const sample = '\uFEFFemail,name,org_path,tags\nalice@example.com,Alice Chen,HQ/Engineering,"security,vip"\nbob@example.com,Bob Wang,HQ/Finance,finance\n';
    triggerBlobDownload(new Blob([sample], { type: 'text/csv;charset=utf-8' }), 'audience-sample.csv');
  };

  return (
    <Modal
      open={open} dirty={Boolean(csvFile && !result) && !csvImportMutation.isPending} onOpenChange={onOpenChange} title={t('audience.people.importCsv')} description={t('audience.csv.desc')} size="lg"
      footer={
        <ModalFooter
          left={<Button variant="ghost" size="sm" onClick={handleDownloadSampleCsv}><Download className="h-3.5 w-3.5" />{t('audience.csv.downloadSample')}</Button>}
          cancelLabel={t('common.close')}
          confirmLabel={t('audience.csv.startImport')} confirmDisabled={!csvFile} confirmLoading={csvImportMutation.isPending} onConfirm={() => csvImportMutation.mutate()}
        />
      }
    >
      <div className="space-y-4">
        <Field label={t('audience.csv.selectFile')} required>
          <input ref={fileInputRef} type="file" accept=".csv,.txt" className="hidden" onChange={e => { selectFile(e.target.files?.[0] ?? null); e.target.value = ''; }} />
          {csvFile ? (
            <div className="flex items-center justify-between gap-3 rounded-xl border border-brand-border bg-brand-soft/30 px-4 py-3">
              <div className="flex min-w-0 items-center gap-3">
                <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-brand-border/60 bg-surface text-brand-ink"><FileSpreadsheet className="h-4 w-4" aria-hidden /></div>
                <div className="min-w-0">
                  <div className="truncate text-sm font-medium text-ink">{csvFile.name}</div>
                  <div className="font-mono text-xs text-ink-muted tnum">{formatBytes(csvFile.size)}</div>
                </div>
              </div>
              <IconButton label={t('common.delete')} onClick={() => selectFile(null)}><X className="h-4 w-4" /></IconButton>
            </div>
          ) : (
            <button
              type="button" onClick={() => fileInputRef.current?.click()}
              onDragOver={e => { e.preventDefault(); setDragging(true); }} onDragLeave={() => setDragging(false)}
              onDrop={e => { e.preventDefault(); setDragging(false); const f = e.dataTransfer.files?.[0]; if (f) selectFile(f); }}
              className={cn('flex w-full flex-col items-center justify-center gap-2 rounded-xl border border-dashed px-4 py-7 text-center transition-colors', dragging ? 'border-brand bg-brand-soft/35' : 'border-border-strong bg-surface-muted/35 hover:border-brand/60 hover:bg-surface-hover/70')}
            >
              <span className="flex h-10 w-10 items-center justify-center rounded-xl border border-border bg-surface text-ink-muted shadow-xs"><Upload className="h-4 w-4" aria-hidden /></span>
              <span className="text-xs font-medium text-ink">{t('audience.csv.dropHint')}</span>
              <span className="text-[11px] text-ink-muted">{t('audience.csv.dropSub')}</span>
            </button>
          )}
        </Field>
        <Field label={t('audience.csv.rosterLabel')} hint={t('audience.csv.rosterHint')}>
          <div className="space-y-2.5">
            <Segmented<'none' | 'new' | 'existing'>
              size="sm" value={form.rosterMode} onChange={rosterMode => patchForm(s => ({ ...s, rosterMode }))}
              options={[{ value: 'none', label: t('audience.csv.rosterModeNone') }, { value: 'new', label: t('audience.csv.rosterModeNew') }, { value: 'existing', label: t('audience.csv.rosterModeExisting') }]}
            />
            {form.rosterMode === 'new' && <Input value={form.rosterName} onChange={e => patchForm(s => ({ ...s, rosterName: e.target.value }))} placeholder={t('audience.csv.rosterPlaceholder')} />}
            {form.rosterMode === 'existing' && (
              <Combobox value={form.rosterId} onValueChange={rosterId => patchForm(s => ({ ...s, rosterId }))} searchPlaceholder={t('campaign.wizard.searchRoster')} placeholder={t('audience.csv.selectRoster')} options={toRosterOptions(csvRostersQuery.data ?? [], t)} />
            )}
          </div>
        </Field>
        <Field label={t('audience.csv.placementModeLabel')}>
          <Select
            value={form.placementMode} onValueChange={v => patchForm(s => ({ ...s, placementMode: v === 'add' ? 'add' : 'move' }))}
            options={[{ value: 'move', label: t('audience.csv.placementMoveTitle'), description: t('audience.csv.placementMoveDesc') }, { value: 'add', label: t('audience.csv.placementAddTitle'), description: t('audience.csv.placementAddDesc') }]}
          />
        </Field>
        <Field label={t('audience.people.importNote')}>
          <Input value={form.note} onChange={e => patchForm(s => ({ ...s, note: e.target.value }))} placeholder={t('roster.detail.verNotePlaceholder')} />
        </Field>
        {result && (
          <div className="space-y-2">
            <Alert tone="success" title={t('audience.csv.successTitle')}>
              {t('audience.csv.successBody', { created: result.created, updated: result.updated, unplaced: result.unplaced })}
              {result.skipped?.length ? t('audience.csv.skippedSuffix', { count: result.skipped.length }) : ''}
            </Alert>
            {result.skipped && result.skipped.length > 0 && (
              <CsvRowAlert tone="warning" title={t('audience.csv.skippedDetailTitle', { count: result.skipped.length })} rows={result.skipped.map(r => ({ line: r.line, email: r.email, text: r.reason }))} />
            )}
          </div>
        )}
        {rowErrors.length > 0 && (
          <CsvRowAlert tone="danger" title={t('audience.csv.errorTitle', { count: rowErrors.length })} rows={rowErrors.map(e => ({ line: e.line, email: e.email, text: e.message }))} />
        )}
      </div>
    </Modal>
  );
}
