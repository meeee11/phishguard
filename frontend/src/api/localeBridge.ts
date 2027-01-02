// Lightweight locale bridge decoupled from endpoints.ts
// so i18n initialization does not pull the API endpoint catalog into initial preload.

type LocaleProvider = () => string;

let localeProvider: LocaleProvider = () => 'zh-CN';

export const registerApiLocaleProvider = (fn: LocaleProvider): void => { localeProvider = fn; };
export const getApiLocale = (): string => localeProvider();
