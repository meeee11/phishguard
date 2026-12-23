import { triggerBlobDownload } from '@/api/client';

export function downloadJsonFile(data: unknown, filename: string): void {
  const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' });
  triggerBlobDownload(blob, filename.endsWith('.json') ? filename : `${filename}.json`);
}

export async function readJsonFile<T = Record<string, unknown>>(file: File): Promise<T> {
  return JSON.parse(await file.text()) as T;
}
