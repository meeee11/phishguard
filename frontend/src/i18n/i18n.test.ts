import { describe, expect, it } from 'vitest';
import { zhCN } from './zh-CN';
import { enUS } from './en-US';

const PLACEHOLDER_RE = /\{([a-zA-Z_][a-zA-Z0-9_]*)\}/g;

function extractPlaceholders(text: string): string[] {
  return [...text.matchAll(PLACEHOLDER_RE)].map(m => m[1]!).sort();
}

describe('i18n dictionary contract', () => {
  it('maintains exact key parity between zh-CN and en-US', () => {
    const zhKeys = Object.keys(zhCN).sort();
    const enKeys = Object.keys(enUS).sort();
    expect(enKeys).toEqual(zhKeys);
  });

  it('maintains matching {placeholder} tokens across both locales', () => {
    const mismatches: string[] = [];
    for (const key of Object.keys(zhCN) as Array<keyof typeof zhCN>) {
      const zhTokens = extractPlaceholders(zhCN[key]);
      const enTokens = extractPlaceholders(enUS[key]);
      if (zhTokens.join(',') !== enTokens.join(',')) {
        mismatches.push(`${key}: zh=[${zhTokens.join(',')}] vs en=[${enTokens.join(',')}]`);
      }
    }
    expect(mismatches).toEqual([]);
  });

  it('contains no untranslated CJK characters in en-US', () => {
    const cjkLeaks: string[] = [];
    for (const key of Object.keys(enUS) as Array<keyof typeof enUS>) {
      if (/[\u4e00-\u9fff]/.test(enUS[key])) {
        cjkLeaks.push(`${key}: ${enUS[key]}`);
      }
    }
    expect(cjkLeaks).toEqual([]);
  });
});
