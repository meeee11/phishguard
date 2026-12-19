import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { registerApiLocaleProvider, registerServerMessageResolver } from '@/api/localeBridge';
import type { TranslationKey } from './zh-CN';

export type Locale = 'zh-CN' | 'en-US';
export type InterpolationParams = Record<string, string | number>;
export type { TranslationKey };
export const LOCALE_STORAGE_KEY = 'fishtool.v3.locale';

type DictMap = Record<TranslationKey, string>;
const dictCache = new Map<Locale, DictMap>();

async function loadDict(locale: Locale): Promise<DictMap> {
  const cached = dictCache.get(locale);
  if (cached) return cached;
  const dict = locale === 'en-US' ? (await import('./en-US')).enUS : (await import('./zh-CN')).zhCN;
  dictCache.set(locale, dict);
  return dict;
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
let activeDictSnapshot: Partial<DictMap> = {};

function lookupTemplate(dict: Partial<DictMap>, key: string): string | undefined {
  const fromActive = (dict as Record<string, string | undefined>)[key];
  return fromActive !== undefined ? fromActive : (dictCache.get('zh-CN') as Record<string, string | undefined> | undefined)?.[key];
}

function syncDocumentMeta(locale: Locale, dict: DictMap) {
  if (typeof document === 'undefined') return;
  document.documentElement.lang = locale;
  document.title = `${dict['app.name']} · ${dict['app.subtitle']}`;
}

registerApiLocaleProvider(() => activeLocaleSnapshot);
registerServerMessageResolver((key, params) => {
  const tpl = lookupTemplate(activeDictSnapshot, `server.${key}`);
  return tpl ? formatMessage(tpl, params) : null;
});

// eslint-disable-next-line react-refresh/only-export-components
export async function initI18n(): Promise<void> {
  const locale = readInitialLocale();
  activeLocaleSnapshot = locale;
  const dict = await loadDict(locale);
  activeDictSnapshot = dict;
  syncDocumentMeta(locale, dict);
}

// eslint-disable-next-line react-refresh/only-export-components
export function primeLocaleDict(locale: Locale, dict: DictMap): void {
  dictCache.set(locale, dict);
  if (activeLocaleSnapshot === locale || Object.keys(activeDictSnapshot).length === 0) activeDictSnapshot = dict;
}

// eslint-disable-next-line react-refresh/only-export-components
export const getActiveLocale = (): Locale => activeLocaleSnapshot;
// eslint-disable-next-line react-refresh/only-export-components
export const tStatic = (key: TranslationKey, params?: InterpolationParams): string =>
  formatMessage(lookupTemplate(activeDictSnapshot, key) ?? key, params);
// eslint-disable-next-line react-refresh/only-export-components
export const dynamicTStatic = (key: string, params?: InterpolationParams): string | undefined => {
  const tpl = lookupTemplate(activeDictSnapshot, key);
  return tpl ? formatMessage(tpl, params) : undefined;
};

const I18nContext = createContext<I18nContextValue>({
  locale: 'zh-CN', setLocale: () => {},
  t: (k, p) => formatMessage(lookupTemplate(activeDictSnapshot, k) ?? k, p),
  dynamicT: (k, p) => { const tpl = lookupTemplate(activeDictSnapshot, k); return tpl ? formatMessage(tpl, p) : undefined; },
});

export function I18nProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(readInitialLocale);
  const [dict, setDict] = useState<Partial<DictMap>>(() => dictCache.get(locale) ?? activeDictSnapshot);

  useEffect(() => {
    let cancelled = false;
    activeLocaleSnapshot = locale;
    document.documentElement.lang = locale;
    const apply = (loaded: DictMap) => {
      activeDictSnapshot = loaded;
      setDict(loaded);
      syncDocumentMeta(locale, loaded);
    };
    const cached = dictCache.get(locale);
    if (cached) { apply(cached); return; }
    void loadDict(locale).then(loaded => { if (!cancelled) apply(loaded); });
    return () => { cancelled = true; };
  }, [locale]);

  const localeReqIdRef = useRef(0);
  const setLocale = useCallback((next: Locale) => {
    const reqId = ++localeReqIdRef.current;
    void loadDict(next).then(loaded => {
      if (reqId !== localeReqIdRef.current) return;
      activeLocaleSnapshot = next;
      try { localStorage.setItem(LOCALE_STORAGE_KEY, next); } catch { /* ignore */ }
      activeDictSnapshot = loaded;
      setDict(loaded);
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
