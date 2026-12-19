export interface CustomHeaderRow { _key: number; name: string; value: string; }

let headerRowSeq = 1;
export const nextHeaderRowKey = () => headerRowSeq++;

export function headersMapToRows(headers?: Record<string, string> | null): CustomHeaderRow[] {
  return headers
    ? Object.entries(headers).sort(([a], [b]) => a.localeCompare(b)).map(([name, value]) => ({ _key: nextHeaderRowKey(), name, value }))
    : [];
}

export function rowsToHeadersMap(rows: CustomHeaderRow[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const r of rows) {
    const name = r.name.trim(), value = r.value.trim();
    if (name || value) out[name] = value;
  }
  return out;
}
