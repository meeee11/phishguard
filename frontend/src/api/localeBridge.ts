// Lightweight locale & server-message resolver bridge decoupled from endpoints.ts
// so i18n initialization does not pull the API endpoint catalog into initial preload.

type LocaleProvider = () => string;
type ServerMessageResolver = (key: string, params?: Record<string, string | number>) => string | null;

let localeProvider: LocaleProvider = () => 'zh-CN';
let serverKeyResolver: ServerMessageResolver | null = null;

export const registerApiLocaleProvider = (fn: LocaleProvider): void => { localeProvider = fn; };
export const registerServerMessageResolver = (fn: ServerMessageResolver): void => { serverKeyResolver = fn; };
export const getApiLocale = (): string => localeProvider();
export const resolveServerMessage = (key: string, params?: Record<string, string | number>): string | null =>
  serverKeyResolver ? serverKeyResolver(key, params) : null;
