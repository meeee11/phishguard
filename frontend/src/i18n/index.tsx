import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { registerApiLocaleProvider, registerServerMessageResolver } from '@/api/localeBridge';
import type { TranslationKey } from './zh-CN';

export type Locale = 'zh-CN' | 'en-US';
export type InterpolationParams = Record<string, string | number>;
export type { TranslationKey };
export const LOCALE_STORAGE_KEY = 'pg:locale';

type DictMap = Record<TranslationKey, string>;
type PartialDict = Record<string, string>;

const LOCALE_LOADERS: Record<Locale, () => Promise<DictMap>> = {
  'zh-CN': () => import('./zh-CN').then(m => m.zhCN),
  'en-US': () => import('./en-US').then(m => m.enUS),
};

const dictCache = new Map<Locale, PartialDict>();
const inflightLoads = new Map<Locale, Promise<PartialDict>>();

async function loadLocaleDict(locale: Locale): Promise<PartialDict> {
  const cached = dictCache.get(locale);
  if (cached) return cached;
  let pending = inflightLoads.get(locale);
  if (!pending) {
    pending = LOCALE_LOADERS[locale]()
      .then(dict => {
        dictCache.set(locale, dict);
        return dict;
      })
      .finally(() => { inflightLoads.delete(locale); });
    inflightLoads.set(locale, pending);
  }
  return pending;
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
export async function initI18n(): Promise<void> {
  const locale = readInitialLocale();
  activeLocaleSnapshot = locale;
  const dict = await loadLocaleDict(locale);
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
    void loadLocaleDict(locale).then(loaded => {
      if (cancelled) return;
      activeDictSnapshot = loaded;
      setDict(loaded);
    });
    return () => { cancelled = true; };
  }, [locale]);

  const localeReqIdRef = useRef(0);
  const setLocale = useCallback((next: Locale) => {
    const reqId = ++localeReqIdRef.current;
    void loadLocaleDict(next).then(loaded => {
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
