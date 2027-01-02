import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { registerApiLocaleProvider, registerServerMessageResolver } from '@/api/localeBridge';
import type { TranslationKey } from './zh-CN';

export type Locale = 'zh-CN' | 'en-US';
export type I18nChunk = 'core' | 'campaign' | 'scenarios' | 'sites' | 'audience' | 'content' | 'smtp' | 'settings' | 'redteam';
export type InterpolationParams = Record<string, string | number>;
export type { TranslationKey };
export const LOCALE_STORAGE_KEY = 'pg:locale';

type DictMap = Record<TranslationKey, string>;
type PartialDict = Record<string, string>;

const ALL_CHUNKS: readonly I18nChunk[] = [
  'core', 'campaign', 'scenarios', 'sites', 'audience', 'content', 'smtp', 'settings', 'redteam',
];

const CHUNK_LOADERS: Record<Locale, Record<I18nChunk, () => Promise<PartialDict>>> = {
  'zh-CN': {
    core: () => import('./chunks/zh-CN/core').then(m => m.core),
    campaign: () => import('./chunks/zh-CN/campaign').then(m => m.campaign),
    scenarios: () => import('./chunks/zh-CN/scenarios').then(m => m.scenarios),
    sites: () => import('./chunks/zh-CN/sites').then(m => m.sites),
    audience: () => import('./chunks/zh-CN/audience').then(m => m.audience),
    content: () => import('./chunks/zh-CN/content').then(m => m.content),
    smtp: () => import('./chunks/zh-CN/smtp').then(m => m.smtp),
    settings: () => import('./chunks/zh-CN/settings').then(m => m.settings),
    redteam: () => import('./chunks/zh-CN/redteam').then(m => m.redteam),
  },
  'en-US': {
    core: () => import('./chunks/en-US/core').then(m => m.core),
    campaign: () => import('./chunks/en-US/campaign').then(m => m.campaign),
    scenarios: () => import('./chunks/en-US/scenarios').then(m => m.scenarios),
    sites: () => import('./chunks/en-US/sites').then(m => m.sites),
    audience: () => import('./chunks/en-US/audience').then(m => m.audience),
    content: () => import('./chunks/en-US/content').then(m => m.content),
    smtp: () => import('./chunks/en-US/smtp').then(m => m.smtp),
    settings: () => import('./chunks/en-US/settings').then(m => m.settings),
    redteam: () => import('./chunks/en-US/redteam').then(m => m.redteam),
  },
};

const dictCache = new Map<Locale, PartialDict>();
const loadedChunks = new Map<Locale, Set<I18nChunk>>();
const inflightChunks = new Map<string, Promise<PartialDict>>();
const requestedChunks = new Set<I18nChunk>(['core']);
const dictListeners = new Set<() => void>();

function notifyDictUpdated(): void {
  for (const fn of dictListeners) fn();
}

function getLoadedSet(locale: Locale): Set<I18nChunk> {
  let s = loadedChunks.get(locale);
  if (!s) {
    s = new Set<I18nChunk>();
    loadedChunks.set(locale, s);
  }
  return s;
}

async function ensureLocaleChunks(locale: Locale, chunks: readonly I18nChunk[]): Promise<PartialDict> {
  const loaded = getLoadedSet(locale);
  const missing = chunks.filter(c => !loaded.has(c));
  if (missing.length === 0) {
    return dictCache.get(locale) ?? {};
  }
  const parts = await Promise.all(missing.map(chunk => {
    const inflightKey = `${locale}:${chunk}`;
    let pending = inflightChunks.get(inflightKey);
    if (!pending) {
      pending = CHUNK_LOADERS[locale][chunk]()
        .finally(() => { inflightChunks.delete(inflightKey); });
      inflightChunks.set(inflightKey, pending);
    }
    return pending;
  }));
  const merged: PartialDict = { ...(dictCache.get(locale) ?? {}) };
  for (let i = 0; i < missing.length; i++) {
    Object.assign(merged, parts[i]);
    loaded.add(missing[i]!);
  }
  dictCache.set(locale, merged);
  if (activeLocaleSnapshot === locale) {
    activeDictSnapshot = merged;
    notifyDictUpdated();
  }
  return merged;
}

function readInitialLocale(): Locale {
  try {
    const saved = localStorage.getItem(LOCALE_STORAGE_KEY);
    if (saved === 'zh-CN' || saved === 'en-US') return saved;
  } catch { /* ignore */ }
  return 'zh-CN';
}

const INTERPOLATE_RE = /\{([a-zA-Z0-9_]+)\}/g;
const formatMessage = (template: string, params?: InterpolationParams): string =>
  !params || !template.includes('{')
    ? template
    : template.replace(INTERPOLATE_RE, (m, k: string) => (Object.prototype.hasOwnProperty.call(params, k) ? String(params[k]) : m));

export interface I18nContextValue {
  locale: Locale;
  setLocale: (locale: Locale) => void;
  t: (key: TranslationKey, params?: InterpolationParams) => string;
  dynamicT: (key: string, params?: InterpolationParams) => string | undefined;
}

let activeLocaleSnapshot: Locale = readInitialLocale();
let activeDictSnapshot: PartialDict = {};

function lookupTemplate(dict: PartialDict, key: string): string | undefined {
  const fromActive = dict[key];
  return fromActive !== undefined ? fromActive : dictCache.get('zh-CN')?.[key];
}

function syncDocumentLang(locale: Locale) {
  document.documentElement.lang = locale;
}

registerApiLocaleProvider(() => activeLocaleSnapshot);
registerServerMessageResolver((key, params) => {
  const tpl = lookupTemplate(activeDictSnapshot, `server.${key}`);
  return tpl ? formatMessage(tpl, params) : null;
});

// eslint-disable-next-line react-refresh/only-export-components
export async function loadI18nChunks(...chunks: I18nChunk[]): Promise<void> {
  if (chunks.length === 0) return;
  for (const c of chunks) requestedChunks.add(c);
  await ensureLocaleChunks(activeLocaleSnapshot, chunks);
}

// eslint-disable-next-line react-refresh/only-export-components
export async function initI18n(): Promise<void> {
  const locale = readInitialLocale();
  activeLocaleSnapshot = locale;
  const dict = await ensureLocaleChunks(locale, [...requestedChunks]);
  activeDictSnapshot = dict;
  syncDocumentLang(locale);
  if (!document.title) {
    const appName = dict['app.name'];
    const appSub = dict['app.subtitle'];
    if (appName && appSub) document.title = `${appName} · ${appSub}`;
  }
}

// eslint-disable-next-line react-refresh/only-export-components
export function primeLocaleDict(locale: Locale, dict: DictMap): void {
  dictCache.set(locale, dict);
  const loaded = getLoadedSet(locale);
  for (const c of ALL_CHUNKS) loaded.add(c);
  if (activeLocaleSnapshot === locale || Object.keys(activeDictSnapshot).length === 0) activeDictSnapshot = dict;
}

// eslint-disable-next-line react-refresh/only-export-components
export const getActiveLocale = (): Locale => activeLocaleSnapshot;

const I18nContext = createContext<I18nContextValue>({
  locale: 'zh-CN', setLocale: () => {},
  t: (k, p) => formatMessage(lookupTemplate(activeDictSnapshot, k) ?? k, p),
  dynamicT: (k, p) => { const tpl = lookupTemplate(activeDictSnapshot, k); return tpl ? formatMessage(tpl, p) : undefined; },
});

export function I18nProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(readInitialLocale);
  const [dict, setDict] = useState<PartialDict>(() => dictCache.get(locale) ?? activeDictSnapshot);

  useEffect(() => {
    let cancelled = false;
    activeLocaleSnapshot = locale;
    syncDocumentLang(locale);
    const onUpdate = () => {
      if (!cancelled && activeLocaleSnapshot === locale) {
        setDict(dictCache.get(locale) ?? activeDictSnapshot);
      }
    };
    dictListeners.add(onUpdate);
    void ensureLocaleChunks(locale, [...requestedChunks]).then(loaded => {
      if (cancelled) return;
      activeDictSnapshot = loaded;
      setDict(loaded);
    });
    return () => {
      cancelled = true;
      dictListeners.delete(onUpdate);
    };
  }, [locale]);

  const localeReqIdRef = useRef(0);
  const setLocale = useCallback((next: Locale) => {
    const reqId = ++localeReqIdRef.current;
    void ensureLocaleChunks(next, [...requestedChunks]).then(loaded => {
      if (reqId !== localeReqIdRef.current) return;
      activeLocaleSnapshot = next;
      try { localStorage.setItem(LOCALE_STORAGE_KEY, next); } catch { /* ignore */ }
      activeDictSnapshot = loaded;
      setDict(loaded);
      syncDocumentLang(next);
      setLocaleState(next);
    }).catch(() => {});
  }, []);

  const t = useCallback((key: TranslationKey, params?: InterpolationParams) => formatMessage(lookupTemplate(dict, key) ?? key, params), [dict]);
  const dynamicT = useCallback((key: string, params?: InterpolationParams) => {
    const tpl = lookupTemplate(dict, key);
    return tpl ? formatMessage(tpl, params) : undefined;
  }, [dict]);

  const value = useMemo<I18nContextValue>(() => ({ locale, setLocale, t, dynamicT }), [locale, setLocale, t, dynamicT]);
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

// eslint-disable-next-line react-refresh/only-export-components
export const useT = (): I18nContextValue => useContext(I18nContext);
