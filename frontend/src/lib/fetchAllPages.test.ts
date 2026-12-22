import { describe, expect, it, vi } from 'vitest';
import { fetchAllPages } from './fetchAllPages';

describe('fetchAllPages', () => {
  it('uses server-returned page_size when smaller than requested so all items are fetched', async () => {
    const allItems = Array.from({ length: 250 }, (_, i) => ({ id: `item-${i + 1}` }));
    const fetchPage = vi.fn((page: number, requestedSize: number) => {
      // Simulate backend clamping requested page_size (e.g. 200) to 100
      const pageSize = Math.min(requestedSize, 100);
      const start = (page - 1) * pageSize;
      return Promise.resolve({
        data: allItems.slice(start, start + pageSize),
        total: allItems.length,
        page,
        page_size: pageSize,
      });
    });

    const result = await fetchAllPages(fetchPage, { pageSize: 200, maxPages: 10 });
    expect(result).toHaveLength(250);
    expect(result[0]?.id).toBe('item-1');
    expect(result[249]?.id).toBe('item-250');
    expect(fetchPage).toHaveBeenCalledTimes(3);
    expect(fetchPage).toHaveBeenNthCalledWith(2, 2, 100);
    expect(fetchPage).toHaveBeenNthCalledWith(3, 3, 100);
  });
});
