import { triggerBlobDownload } from '@/api/client';

type CsvCell = string | number | boolean | null | undefined;

function escapeCsvCell(value: CsvCell): string {
  let text = value == null ? '' : String(value);
  if (/^[\t\r\n|]/.test(text) || /^[\s\r\n]*[=+\-@|]/.test(text)) text = `'${text}`;
  return /[",\r\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
}

export function downloadCsv(filename: string, headers: string[], rows: Array<Array<CsvCell>>): void {
  const lines = [headers.map(escapeCsvCell).join(','), ...rows.map(r => r.map(escapeCsvCell).join(','))];
  const blob = new Blob([`\uFEFF${lines.join('\r\n')}\r\n`], { type: 'text/csv;charset=utf-8;' });
  triggerBlobDownload(blob, filename.endsWith('.csv') ? filename : `${filename}.csv`);
}

export function exportSelectedCsv<T>(
  selectedIds: ReadonlyArray<string> | ReadonlySet<string>,
  rows: readonly T[],
  getId: (row: T) => string,
  filename: string,
  headers: string[],
  mapRow: (row: T) => CsvCell[],
): void {
  const idSet = selectedIds instanceof Set ? selectedIds : new Set(selectedIds);
  const picked = rows.filter(r => idSet.has(getId(r)));
  if (picked.length > 0) downloadCsv(filename, headers, picked.map(mapRow));
}
