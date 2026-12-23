import { describe, expect, it, vi } from 'vitest';

vi.mock('./client', async () => {
  const actual = await vi.importActual<typeof import('./client')>('./client');
  return { ...actual, apiRequest: vi.fn() };
});

import { apiRequest } from './client';
import { importEmailTemplates } from './content';

describe('importEmailTemplates', () => {
  it('returns imported items and count from single-template envelope response', async () => {
    vi.mocked(apiRequest).mockResolvedValueOnce({
      count: 1,
      items: [{ id: 'tpl-1', name: 'Reset Password' }],
    });
    const res = await importEmailTemplates({ template: { name: 'Reset Password' } });
    expect(res.count).toBe(1);
    expect(res.imported).toHaveLength(1);
    expect(res.imported[0]?.id).toBe('tpl-1');
  });

  it('returns imported items and count from batch envelope response', async () => {
    vi.mocked(apiRequest).mockResolvedValueOnce({
      count: 2,
      items: [{ id: 'tpl-1', name: 'A' }, { id: 'tpl-2', name: 'B' }],
    });
    const res = await importEmailTemplates({ templates: [{ name: 'A' }, { name: 'B' }] });
    expect(res.count).toBe(2);
    expect(res.imported).toHaveLength(2);
  });
});
