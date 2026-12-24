import { memo, type ReactNode } from 'react';
import { Languages, Monitor, Moon, Palette, SlidersHorizontal, Sun, Type } from 'lucide-react';
import { Button, Popover, PopoverContent, PopoverTrigger, Segmented, Tooltip } from '@/design-system';
import { ACCENT_OPTIONS, FONT_SIZE_OPTIONS, useAppearance, type AccentTheme, type FontSizeScale, type ThemeMode } from '@/lib/appearance';
import { cn } from '@/lib/cn';
import { useT, type Locale } from '@/i18n';

const SEG_CLS = 'w-full [&>button]:flex-1 [&>button]:justify-center';

function Section({ icon, label, borderTop, children }: { icon: ReactNode; label: string; borderTop?: boolean; children: ReactNode }) {
  return (
    <div className={cn('space-y-1.5', borderTop && 'border-t border-border pt-3')}>
      <div className="flex items-center gap-1.5 text-xs font-medium text-ink-secondary">{icon}<span>{label}</span></div>
      {children}
    </div>
  );
}

export const AppearanceMenu = memo(function AppearanceMenu() {
  const { theme, resolvedTheme, accent, fontSize, setTheme, setAccent, setFontSize } = useAppearance();
  const { locale, setLocale, t } = useT();
  const themeIcon = theme === 'system' ? <Monitor className="h-3.5 w-3.5" aria-hidden />
    : resolvedTheme === 'dark' ? <Moon className="h-3.5 w-3.5" aria-hidden /> : <Sun className="h-3.5 w-3.5" aria-hidden />;

  return (
    <Popover>
      <Tooltip content={t('appearance.title')} side="bottom">
        <PopoverTrigger asChild>
          <Button variant="ghost" size="sm" aria-label={t('appearance.title')} className="h-8 gap-1.5 px-2.5 text-ink-secondary hover:text-ink">
            {themeIcon}<SlidersHorizontal className="h-3.5 w-3.5 opacity-70" aria-hidden />
          </Button>
        </PopoverTrigger>
      </Tooltip>
      <PopoverContent className="w-76 max-w-[calc(100vw-1.5rem)] space-y-4 p-4">
        <div className="flex items-center justify-between">
          <span className="text-xs font-semibold text-ink">{t('appearance.title')}</span>
          <span className="font-mono text-[11px] text-ink-muted tnum">{FONT_SIZE_OPTIONS.find(o => o.value === fontSize)?.pxLabel}</span>
        </div>
        <Section icon={themeIcon} label={t('appearance.theme')}>
          <Segmented<ThemeMode>
            size="sm" value={theme} onChange={setTheme} ariaLabel={t('appearance.theme')} className={SEG_CLS}
            options={[
              { value: 'light', label: t('appearance.theme.light'), icon: <Sun className="h-3.5 w-3.5" /> },
              { value: 'dark', label: t('appearance.theme.dark'), icon: <Moon className="h-3.5 w-3.5" /> },
              { value: 'system', label: t('appearance.theme.system'), icon: <Monitor className="h-3.5 w-3.5" /> },
            ]}
          />
        </Section>
        <Section icon={<Palette className="h-3.5 w-3.5" />} label={t('appearance.accent')}>
          <Segmented<AccentTheme>
            size="sm" value={accent} onChange={setAccent} ariaLabel={t('appearance.accent')} className={SEG_CLS}
            options={ACCENT_OPTIONS.map(opt => ({
              value: opt.value, label: t(opt.labelKey),
              icon: <span aria-hidden className={cn('h-2.5 w-2.5 shrink-0 rounded-full ring-1 ring-border-strong', opt.swatchClass)} />,
            }))}
          />
        </Section>
        <Section icon={<Type className="h-3.5 w-3.5" />} label={t('appearance.fontSize')}>
          <Segmented<FontSizeScale>
            size="sm" value={fontSize} onChange={setFontSize} ariaLabel={t('appearance.fontSize')} className={SEG_CLS}
            options={FONT_SIZE_OPTIONS.map(opt => ({ value: opt.value, label: t(opt.labelKey) }))}
          />
        </Section>
        <Section icon={<Languages className="h-3.5 w-3.5" />} label={t('appearance.language')} borderTop>
          <Segmented<Locale> size="sm" value={locale} onChange={setLocale} ariaLabel={t('appearance.language')} className={SEG_CLS} options={[{ value: 'zh-CN', label: '简体中文' }, { value: 'en-US', label: 'English' }]} />
        </Section>
      </PopoverContent>
    </Popover>
  );
});
