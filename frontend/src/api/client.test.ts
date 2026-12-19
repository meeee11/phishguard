import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  ApiError, apiRequest, extractFieldErrors, normalizeWirePayload,
  registerApiLocaleProvider, registerServerMessageResolver,
} from './client';
import { setAdminPath } from '@/lib/adminPath';

afterEach(() => {
  vi.restoreAllMocks();
  registerServerMessageResolver(() => null);
  registerApiLocaleProvider(() => 'zh-CN');
  setAdminPath('');
});

describe('api/client contract & boundary helpers', () => {
  it('normalizes Go nil slices on known collection keys without mutating valid payloads', () => {
    const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const raw = { data: null, total: 0, page: 1, page_size: 20 };
    const normalized = normalizeWirePayload(raw, 'campaignsList') as typeof raw;
    expect(normalized.data).toEqual([]);
    expect(normalized.total).toBe(0);
    expect(warnSpy).toHaveBeenCalledTimes(1);
    const valid = { data: [{ id: '1' }], total: 1 };
    expect(normalizeWirePayload(valid, 'campaignsList')).toBe(valid);
  });

  it('extracts first validation message per field from RFC 9457 422 ApiError', () => {
    const err = new ApiError(422, 'Validation failed', {
      fields: { name: ['名称不能为空', '名称过短'], port: ['端口必须在 1 到 65535 之间'], empty: [] },
    });
    expect(extractFieldErrors(err)).toEqual({ name: '名称不能为空', port: '端口必须在 1 到 65535 之间' });
    expect(extractFieldErrors(new Error('plain'))).toEqual({});
  });

  it('resolves server error key through registered i18n mirror resolver before detail fallback', async () => {
    setAdminPath('/manage-abc');
    registerApiLocaleProvider(() => 'en-US');
    registerServerMessageResolver((key, params) =>
      key === 'campaign.enroll_limit' ? `Enroll at most ${params?.max} targets` : null,
    );
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(
      JSON.stringify({ status: 422, detail: '单次入列不能超过 500 个目标', key: 'campaign.enroll_limit', params: { max: 500 }, fields: { targets: ['too many'] } }),
      { status: 422, headers: { 'Content-Type': 'application/problem+json' } },
    ));
    await expect(apiRequest('campaignsCreate', { body: { name: 'demo' } })).rejects.toMatchObject({
      name: 'ApiError', status: 422, message: 'Enroll at most 500 targets',
      key: 'campaign.enroll_limit', fields: { targets: ['too many'] },
    });
    expect(fetchMock).toHaveBeenCalledWith('/manage-abc/api/campaigns', expect.objectContaining({ method: 'POST' }));
  });
});
