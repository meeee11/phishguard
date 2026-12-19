/// <reference types="node" />
import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { ApiError, getErrorMessage } from '@/api/client';
import { enUS } from './en-US';
import './index';
import { zhCN } from './zh-CN';

const BACKEND_ZH_CATALOG = resolve(process.cwd(), '../backend/pkg/i18n/translations/zh.json');
const BACKEND_EN_CATALOG = resolve(process.cwd(), '../backend/pkg/i18n/translations/en.json');
const BACKEND_CONTRACT_KEYS = resolve(process.cwd(), '../backend/pkg/contract/keys.go');
const MIRROR_PREFIX = 'server.';
const PLACEHOLDER_RE = /\{([a-zA-Z_][a-zA-Z0-9_]*)\}/g;

function extractPlaceholders(text: string): string[] {
  return [...text.matchAll(PLACEHOLDER_RE)].map(m => m[1]!).sort();
}

/**
 * Layer-4 cross-end error & i18n contract guard:
 * 1. Every `server.*` mirror in frontend must exist in the backend i18n catalog
 *    AND carry the exact same `{param}` placeholder set (prevents silent typos and
 *    dropped interpolation values).
 * 2. Every parameterized contract key declared in `backend/pkg/contract/keys.go`
 *    must be mirrored in both `zh-CN` and `en-US` with matching placeholders.
 */
describe('server.* error mirrors & backend contract keys', () => {
  it('every frontend server.* mirror exists in backend catalog with matching placeholders', () => {
    if (!existsSync(BACKEND_ZH_CATALOG)) return;

    const backendCatalog = JSON.parse(readFileSync(BACKEND_ZH_CATALOG, 'utf8')) as Record<
      string,
      string
    >;
    const mirrors = (Object.keys(zhCN) as Array<keyof typeof zhCN>).filter(k =>
      k.startsWith(MIRROR_PREFIX),
    );
    expect(mirrors.length).toBeGreaterThan(0);

    const orphans: string[] = [];
    const placeholderMismatches: string[] = [];

    for (const mirrorKey of mirrors) {
      const backendKey = mirrorKey.slice(MIRROR_PREFIX.length);
      const backendTemplate = backendCatalog[backendKey];
      if (backendTemplate === undefined) {
        orphans.push(mirrorKey);
        continue;
      }

      const wantTokens = extractPlaceholders(backendTemplate).join(',');
      const zhTokens = extractPlaceholders(zhCN[mirrorKey]).join(',');
      const enTokens = extractPlaceholders(enUS[mirrorKey]).join(',');
      if (zhTokens !== wantTokens || enTokens !== wantTokens) {
        placeholderMismatches.push(
          `${mirrorKey}: backend=[${wantTokens}] zh=[${zhTokens}] en=[${enTokens}]`,
        );
      }
    }

    expect(orphans).toEqual([]);
    expect(placeholderMismatches).toEqual([]);
  });

  it('mirrors every parameterized contract key declared in backend/pkg/contract/keys.go', () => {
    if (!existsSync(BACKEND_CONTRACT_KEYS) || !existsSync(BACKEND_ZH_CATALOG)) return;

    const contractSrc = readFileSync(BACKEND_CONTRACT_KEYS, 'utf8');
    const backendCatalog = JSON.parse(readFileSync(BACKEND_ZH_CATALOG, 'utf8')) as Record<
      string,
      string
    >;
    const keyRe = /\b[A-Z]\w*\s*=\s*msg\.Key\("([^"]+)"\)/g;
    const contractKeys = [...contractSrc.matchAll(keyRe)].map(m => m[1]!);
    expect(contractKeys.length).toBeGreaterThan(30);

    const missing: string[] = [];
    const placeholderMismatches: string[] = [];

    for (const key of contractKeys) {
      const mirrorKey = `${MIRROR_PREFIX}${key}` as keyof typeof zhCN;
      if (!(mirrorKey in zhCN) || !(mirrorKey in enUS)) {
        missing.push(mirrorKey);
        continue;
      }
      const backendTemplate = backendCatalog[key] ?? '';
      const wantTokens = extractPlaceholders(backendTemplate).join(',');
      const zhTokens = extractPlaceholders(zhCN[mirrorKey]).join(',');
      const enTokens = extractPlaceholders(enUS[mirrorKey]).join(',');
      if (zhTokens !== wantTokens || enTokens !== wantTokens) {
        placeholderMismatches.push(
          `${mirrorKey}: backend=[${wantTokens}] zh=[${zhTokens}] en=[${enTokens}]`,
        );
      }
    }

    expect(missing).toEqual([]);
    expect(placeholderMismatches).toEqual([]);
  });

  it('matches backend en.json catalog placeholders and resolves parameterized ApiError at runtime', () => {
    if (existsSync(BACKEND_EN_CATALOG)) {
      const enCatalog = JSON.parse(readFileSync(BACKEND_EN_CATALOG, 'utf8')) as Record<
        string,
        string
      >;
      const mirrors = (Object.keys(enUS) as Array<keyof typeof enUS>).filter(k =>
        k.startsWith(MIRROR_PREFIX),
      );
      const mismatches: string[] = [];
      for (const mirrorKey of mirrors) {
        const backendKey = mirrorKey.slice(MIRROR_PREFIX.length);
        const backendEn = enCatalog[backendKey];
        if (backendEn === undefined) continue;
        const wantTokens = extractPlaceholders(backendEn).join(',');
        const enTokens = extractPlaceholders(enUS[mirrorKey]).join(',');
        if (enTokens !== wantTokens) {
          mismatches.push(`${mirrorKey}: backend_en=[${wantTokens}] frontend_en=[${enTokens}]`);
        }
      }
      expect(mismatches).toEqual([]);
    }

    const err = new ApiError(422, 'fallback raw detail', {
      key: 'campaign.enroll_limit',
      params: { max: 500 },
    });
    expect(getErrorMessage(err)).toContain('500');
  });
});
