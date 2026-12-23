import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { registerApiLocaleProvider, registerServerMessageResolver } from '@/api/localeBridge';
import type { TranslationKey } from './zh-CN';

export type Locale = 'zh-CN' | 'en-US';
export type I18nNamespace = 'core' | 'scenarios' | 'campaign' | 'settings' | 'sites' | 'audience' | 'content' | 'smtp' | 'redteam';
export type InterpolationParams = Record<string, string | number>;
export type { TranslationKey };
export const LOCALE_STORAGE_KEY = 'pg:locale';

type DictMap = Record<TranslationKey, string>;
type PartialDict = Record<string, string>;

const NAMESPACE_LOADERS: Record<Locale, Record<I18nNamespace, () => Promise<PartialDict>>> = {
  'zh-CN': {
    core: () => import('./chunks/zh-CN/core').then(m => m.core),
    scenarios: () => import('./chunks/zh-CN/scenarios').then(m => m.scenarios),
    campaign: () => import('./chunks/zh-CN/campaign').then(m => m.campaign),
    settings: () => import('./chunks/zh-CN/settings').then(m => m.settings),
    sites: () => import('./chunks/zh-CN/sites').then(m => m.sites),
    audience: () => import('./chunks/zh-CN/audience').then(m => m.audience),
    content: () => import('./chunks/zh-CN/content').then(m => m.content),
    smtp: () => import('./chunks/zh-CN/smtp').then(m => m.smtp),
    redteam: () => import('./chunks/zh-CN/redteam').then(m => m.redteam),
  },
  'en-US': {
    core: () => import('./chunks/en-US/core').then(m => m.core),
    scenarios: () => import('./chunks/en-US/scenarios').then(m => m.scenarios),
    campaign: () => import('./chunks/en-US/campaign').then(m => m.campaign),
    settings: () => import('./chunks/en-US/settings').then(m => m.settings),
    sites: () => import('./chunks/en-US/sites').then(m => m.sites),
    audience: () => import('./chunks/en-US/audience').then(m => m.audience),
    content: () => import('./chunks/en-US/content').then(m => m.content),
    smtp: () => import('./chunks/en-US/smtp').then(m => m.smtp),
    redteam: () => import('./chunks/en-US/redteam').then(m => m.redteam),
  },
};

const dictCache = new Map<Locale, PartialDict>();
const loadedByLocale = new Map<Locale, Set<I18nNamespace>>();
const inflightLoads = new Map<string, Promise<void>>();
const primedLocales = new Set<Locale>();
const activeNamespaces = new Set<I18nNamespace>(['core']);
const dictListeners = new Set<() => void>();

function notifyDictListeners() {
  for (const fn of dictListeners) fn();
}

function getLocaleLoadedSet(locale: Locale): Set<I18nNamespace> {
  let set = loadedByLocale.get(locale);
  if (!set) { set = new Set(); loadedByLocale.set(locale, set); }
  return set;
}

async function loadNamespacesForLocale(locale: Locale, namespaces: Iterable<I18nNamespace>): Promise<PartialDict> {
  if (primedLocales.has(locale)) return dictCache.get(locale) ?? {};
  const loaded = getLocaleLoadedSet(locale);
  const missing: I18nNamespace[] = [];
  for (const ns of namespaces) {
    if (!loaded.has(ns)) missing.push(ns);
  }
  if (missing.length === 0) return dictCache.get(locale) ?? {};

  await Promise.all(missing.map(ns => {
    const key = `${locale}:${ns}`;
    let p = inflightLoads.get(key);
    if (!p) {
      p = NAMESPACE_LOADERS[locale][ns]()
        .then(chunk => {
          const prev = dictCache.get(locale);
          const merged = prev ? { ...prev, ...chunk } : { ...chunk };
          dictCache.set(locale, merged);
          loaded.add(ns);
          if (activeLocaleSnapshot === locale) {
            activeDictSnapshot = merged;
            notifyDictListeners();
          }
        })
        .finally(() => { inflightLoads.delete(key); });
      inflightLoads.set(key, p);
    }
    return p;
  }));
  return dictCache.get(locale) ?? {};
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

function syncDocumentMeta(locale: Locale, dict: PartialDict) {
  if (typeof document === 'undefined') return;
  document.documentElement.lang = locale;
  const appName = dict['app.name'];
  const appSub = dict['app.subtitle'];
  if (appName && appSub) document.title = `${appName} · ${appSub}`;
}

registerApiLocaleProvider(() => activeLocaleSnapshot);
registerServerMessageResolver((key, params) => {
  const tpl = lookupTemplate(activeDictSnapshot, `server.${key}`);
  return tpl ? formatMessage(tpl, params) : null;
});

// eslint-disable-next-line react-refresh/only-export-components
export async function ensureI18nNamespaces(namespaces: readonly I18nNamespace[]): Promise<void> {
  for (const ns of namespaces) activeNamespaces.add(ns);
  await loadNamespacesForLocale(activeLocaleSnapshot, namespaces);
}

// eslint-disable-next-line react-refresh/only-export-components
export async function initI18n(): Promise<void> {
  const locale = readInitialLocale();
  activeLocaleSnapshot = locale;
  const dict = await loadNamespacesForLocale(locale, activeNamespaces);
  activeDictSnapshot = dict;
  syncDocumentMeta(locale, dict);
}

// eslint-disable-next-line react-refresh/only-export-components
export function primeLocaleDict(locale: Locale, dict: DictMap): void {
  primedLocales.add(locale);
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
    const onDictUpdate = () => {
      setDict(dictCache.get(activeLocaleSnapshot) ?? activeDictSnapshot);
    };
    dictListeners.add(onDictUpdate);
    return () => { dictListeners.delete(onDictUpdate); };
  }, []);

  useEffect(() => {
    let cancelled = false;
    activeLocaleSnapshot = locale;
    document.documentElement.lang = locale;
    const apply = (loaded: PartialDict) => {
      activeDictSnapshot = loaded;
      setDict(loaded);
      syncDocumentMeta(locale, loaded);
    };
    void loadNamespacesForLocale(locale, activeNamespaces).then(loaded => { if (!cancelled) apply(loaded); });
    return () => { cancelled = true; };
  }, [locale]);

  const localeReqIdRef = useRef(0);
  const setLocale = useCallback((next: Locale) => {
    const reqId = ++localeReqIdRef.current;
    void loadNamespacesForLocale(next, activeNamespaces).then(loaded => {
      if (reqId !== localeReqIdRef.current) return;
      activeLocaleSnapshot = next;
      try { localStorage.setItem(LOCALE_STORAGE_KEY, next); } catch { /* ignore */ }
      activeDictSnapshot = loaded;
      setDict(loaded);
      syncDocumentMeta(next, loaded);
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
