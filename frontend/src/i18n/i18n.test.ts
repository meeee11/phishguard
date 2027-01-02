import { readdirSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { zhCN } from './zh-CN';
import { enUS } from './en-US';
import { core as zhCore } from './chunks/zh-CN/core';
import { scenarios as zhScenarios } from './chunks/zh-CN/scenarios';
import { campaign as zhCampaign } from './chunks/zh-CN/campaign';
import { settings as zhSettings } from './chunks/zh-CN/settings';
import { sites as zhSites } from './chunks/zh-CN/sites';
import { audience as zhAudience } from './chunks/zh-CN/audience';
import { content as zhContent } from './chunks/zh-CN/content';
import { smtp as zhSmtp } from './chunks/zh-CN/smtp';
import { redteam as zhRedteam } from './chunks/zh-CN/redteam';
import { core as enCore } from './chunks/en-US/core';
import { scenarios as enScenarios } from './chunks/en-US/scenarios';
import { campaign as enCampaign } from './chunks/en-US/campaign';
import { settings as enSettings } from './chunks/en-US/settings';
import { sites as enSites } from './chunks/en-US/sites';
import { audience as enAudience } from './chunks/en-US/audience';
import { content as enContent } from './chunks/en-US/content';
import { smtp as enSmtp } from './chunks/en-US/smtp';
import { redteam as enRedteam } from './chunks/en-US/redteam';

const ZH_CHUNKS: Record<string, Record<string, string>> = {
  core: zhCore, scenarios: zhScenarios, campaign: zhCampaign, settings: zhSettings,
  sites: zhSites, audience: zhAudience, content: zhContent, smtp: zhSmtp, redteam: zhRedteam,
};

const EN_CHUNKS: Record<string, Record<string, string>> = {
  core: enCore, scenarios: enScenarios, campaign: enCampaign, settings: enSettings,
  sites: enSites, audience: enAudience, content: enContent, smtp: enSmtp, redteam: enRedteam,
};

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

  it('keeps namespace chunks disjoint and aligned across locales', () => {
    const seen = new Map<string, string>();
    const duplicates: string[] = [];
    for (const [ns, dict] of Object.entries(ZH_CHUNKS)) {
      const zhKeys = Object.keys(dict).sort();
      const enKeys = Object.keys(EN_CHUNKS[ns]!).sort();
      expect(enKeys).toEqual(zhKeys);
      for (const k of zhKeys) {
        const prev = seen.get(k);
        if (prev) duplicates.push(`${k} (${prev}, ${ns})`);
        seen.set(k, ns);
      }
    }
    expect(duplicates).toEqual([]);
    expect(seen.size).toBe(Object.keys(zhCN).length);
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

  it('loads core chunk via initI18n and merges domain chunks on demand via loadI18nChunks', async () => {
    const { initI18n, loadI18nChunks, LOCALE_STORAGE_KEY } = await import('./index');
    const prev = localStorage.getItem(LOCALE_STORAGE_KEY);
    try {
      localStorage.setItem(LOCALE_STORAGE_KEY, 'en-US');
      await initI18n();
      await loadI18nChunks('content');
      expect(enUS['attachments.previewTruncated']).toContain('{kb}');
      expect(enUS['attachments.previewTextEmpty']).toBeTruthy();
      expect(document.documentElement.lang).toBe('en-US');
    } finally {
      if (prev === null) localStorage.removeItem(LOCALE_STORAGE_KEY);
      else localStorage.setItem(LOCALE_STORAGE_KEY, prev);
      await initI18n();
    }
  });

  it('has no unreferenced translation keys in frontend source', () => {
    const srcDir = path.resolve(process.cwd(), 'src');
    const excludeFiles = new Set([
      'i18n/zh-CN.ts',
      'i18n/en-US.ts',
      'i18n/i18n.test.ts',
      'i18n/serverMirrors.test.ts',
    ]);
    const walk = (dir: string): string[] => {
      const out: string[] = [];
      for (const entry of readdirSync(dir)) {
        const full = path.join(dir, entry);
        if (statSync(full).isDirectory()) out.push(...walk(full));
        else if (/\.(ts|tsx)$/.test(entry)) out.push(full);
      }
      return out;
    };
    const consumerText = walk(srcDir)
      .filter(f => {
        const rel = path.relative(srcDir, f).replace(/\\/g, '/');
        return !rel.startsWith('i18n/chunks/') && !excludeFiles.has(rel);
      })
      .map(f => readFileSync(f, 'utf8'))
      .join('\n');

    const dynPrefixes = new Set<string>(['server.']);
    for (const m of consumerText.matchAll(/`([a-zA-Z0-9_.-]+\.)\$\{/g)) dynPrefixes.add(m[1]!);
    for (const m of consumerText.matchAll(/['"]([a-zA-Z0-9_.-]+\.)['"]\s*\+/g)) dynPrefixes.add(m[1]!);

    const unused: string[] = [];
    for (const key of Object.keys(zhCN)) {
      if (consumerText.includes(key)) continue;
      if ([...dynPrefixes].some(p => key.startsWith(p))) continue;
      unused.push(key);
    }
    expect(unused).toEqual([]);
  });
});
