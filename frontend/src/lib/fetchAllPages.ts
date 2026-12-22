import type { PaginatedResponse } from '@/api/generated';

export async function fetchAllPages<T>(
  fetchPage: (page: number, pageSize: number) => Promise<PaginatedResponse<T>>,
  options?: { pageSize?: number; maxPages?: number },
): Promise<T[]> {
  const pageSize = options?.pageSize ?? 100;
  const maxPages = options?.maxPages ?? 20;
  const first = await fetchPage(1, pageSize);
  const items = [...(first.data ?? [])];
  const effectivePageSize = first.page_size && first.page_size > 0 ? first.page_size : pageSize;
  const totalPages = Math.min(maxPages, Math.ceil((first.total ?? items.length) / effectivePageSize));
  for (let page = 2; page <= totalPages; page++) {
    const res = await fetchPage(page, effectivePageSize);
    if (!res.data?.length) break;
    items.push(...res.data);
  }
  return items;
}
