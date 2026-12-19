import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { ACCENT_STORAGE_KEY, FONT_SIZE_STORAGE_KEY, THEME_META_COLOR, THEME_STORAGE_KEY } from './appearancePrePaint';

export type ThemeMode = 'light' | 'dark' | 'system';
export type ResolvedTheme = 'light' | 'dark';
export type AccentTheme = 'cobalt' | 'indigo';
export type FontSizeScale = 'compact' | 'default' | 'comfortable';

// eslint-disable-next-line react-refresh/only-export-components
export const ACCENT_OPTIONS: readonly {
  value: AccentTheme; labelKey: 'appearance.accent.cobalt' | 'appearance.accent.indigo'; swatchClass: string;
}[] = [
  { value: 'cobalt', labelKey: 'appearance.accent.cobalt', swatchClass: 'accent-swatch-cobalt' },
  { value: 'indigo', labelKey: 'appearance.accent.indigo', swatchClass: 'accent-swatch-indigo' },
];

// eslint-disable-next-line react-refresh/only-export-components
export const FONT_SIZE_OPTIONS: readonly {
  value: FontSizeScale; labelKey: 'appearance.font.compact' | 'appearance.font.default' | 'appearance.font.comfortable'; pxLabel: string;
}[] = [
  { value: 'compact', labelKey: 'appearance.font.compact', pxLabel: '13px' },
  { value: 'default', labelKey: 'appearance.font.default', pxLabel: '14px' },
  { value: 'comfortable', labelKey: 'appearance.font.comfortable', pxLabel: '16px' },
];

interface AppearanceContextValue {
  theme: ThemeMode; resolvedTheme: ResolvedTheme; accent: AccentTheme; fontSize: FontSizeScale;
  setTheme: (theme: ThemeMode) => void; toggleTheme: () => void;
  setAccent: (accent: AccentTheme) => void; setFontSize: (scale: FontSizeScale) => void;
}

const noop = () => {};
const AppearanceContext = createContext<AppearanceContextValue>({
  theme: 'system', resolvedTheme: 'light', accent: 'cobalt', fontSize: 'default',
  setTheme: noop, toggleTheme: noop, setAccent: noop, setFontSize: noop,
});

const getSystemTheme = (): ResolvedTheme =>
  typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
const resolveTheme = (mode: ThemeMode): ResolvedTheme => (mode === 'system' ? getSystemTheme() : mode);

function readOption<T extends string>(storageKey: string, allowed: readonly T[], fallback: T, domAttr?: string): T {
  if (domAttr && typeof document !== 'undefined') {
    const attr = document.documentElement.getAttribute(domAttr);
    if (attr && (allowed as readonly string[]).includes(attr)) return attr as T;
  }
  try {
    const saved = localStorage.getItem(storageKey);
    if (saved && (allowed as readonly string[]).includes(saved)) return saved as T;
  } catch { /* ignore */ }
  return fallback;
}

const saveStorage = (key: string, val: string) => { try { localStorage.setItem(key, val); } catch { /* ignore */ } };
const setRootAttr = (attr: string, val: string) => {
  if (typeof document !== 'undefined') document.documentElement.setAttribute(attr, val);
};

function applyThemeToDOM(resolved: ResolvedTheme): void {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  root.setAttribute('data-theme', resolved);
  root.classList.toggle('dark', resolved === 'dark');
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', THEME_META_COLOR[resolved]);
}

export function AppearanceProvider({ children }: { children: ReactNode }) {
  const [theme, setThemeState] = useState<ThemeMode>(() => readOption(THEME_STORAGE_KEY, ['light', 'dark', 'system'] as const, 'system'));
  const [resolvedTheme, setResolvedTheme] = useState<ResolvedTheme>(() => resolveTheme(theme));
  const [accent, setAccentState] = useState<AccentTheme>(() => readOption(ACCENT_STORAGE_KEY, ['cobalt', 'indigo'] as const, 'cobalt', 'data-accent'));
  const [fontSize, setFontSizeState] = useState<FontSizeScale>(() => readOption(FONT_SIZE_STORAGE_KEY, ['compact', 'default', 'comfortable'] as const, 'default', 'data-font-size'));

  const setTheme = useCallback((next: ThemeMode) => {
    setThemeState(next);
    const resolved = resolveTheme(next);
    setResolvedTheme(resolved);
    applyThemeToDOM(resolved);
    saveStorage(THEME_STORAGE_KEY, next);
  }, []);

  const toggleTheme = useCallback(() => setTheme(resolvedTheme === 'light' ? 'dark' : 'light'), [resolvedTheme, setTheme]);
  const setAccent = useCallback((next: AccentTheme) => { setAccentState(next); setRootAttr('data-accent', next); saveStorage(ACCENT_STORAGE_KEY, next); }, []);
  const setFontSize = useCallback((next: FontSizeScale) => { setFontSizeState(next); setRootAttr('data-font-size', next); saveStorage(FONT_SIZE_STORAGE_KEY, next); }, []);

  useEffect(() => {
    const resolved = resolveTheme(theme);
    setResolvedTheme(resolved);
    applyThemeToDOM(resolved);
    if (theme !== 'system' || typeof window === 'undefined' || !window.matchMedia) return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = (e: MediaQueryListEvent) => {
      const next: ResolvedTheme = e.matches ? 'dark' : 'light';
      setResolvedTheme(next);
      applyThemeToDOM(next);
    };
    mq.addEventListener?.('change', onChange);
    return () => mq.removeEventListener?.('change', onChange);
  }, [theme]);

  useEffect(() => { setRootAttr('data-accent', accent); }, [accent]);
  useEffect(() => { setRootAttr('data-font-size', fontSize); }, [fontSize]);

  const value = useMemo<AppearanceContextValue>(
    () => ({ theme, resolvedTheme, accent, fontSize, setTheme, toggleTheme, setAccent, setFontSize }),
    [theme, resolvedTheme, accent, fontSize, setTheme, toggleTheme, setAccent, setFontSize],
  );
  return <AppearanceContext.Provider value={value}>{children}</AppearanceContext.Provider>;
}

// eslint-disable-next-line react-refresh/only-export-components
export const useAppearance = (): AppearanceContextValue => useContext(AppearanceContext);
