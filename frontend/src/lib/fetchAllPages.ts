import type { PaginatedResponse } from '@/api/generated';

export async function fetchAllPages<T>(
  fetchPage: (page: number, pageSize: number) => Promise<PaginatedResponse<T>>,
  options?: { pageSize?: number; maxPages?: number; concurrency?: number },
): Promise<T[]> {
  const pageSize = options?.pageSize ?? 100;
  const maxPages = options?.maxPages ?? 20;
  const concurrency = Math.max(1, options?.concurrency ?? 4);
  const first = await fetchPage(1, pageSize);
  const items = [...(first.data ?? [])];
  const effectivePageSize = first.page_size && first.page_size > 0 ? first.page_size : pageSize;
  const totalPages = Math.min(maxPages, Math.ceil((first.total ?? items.length) / effectivePageSize));
  if (totalPages <= 1) return items;

  for (let start = 2; start <= totalPages; start += concurrency) {
    const end = Math.min(totalPages, start + concurrency - 1);
    const batch = await Promise.all(
      Array.from({ length: end - start + 1 }, (_, i) => fetchPage(start + i, effectivePageSize)),
    );
    let stopped = false;
    for (const res of batch) {
      if (!res.data?.length) {
        stopped = true;
        break;
      }
      items.push(...res.data);
    }
    if (stopped) break;
  }
  return items;
}
