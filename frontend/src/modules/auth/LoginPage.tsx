import { lazy, Suspense, useEffect, useRef, useState, type FormEvent, type MouseEvent } from 'react';
import { Navigate, useLocation, useNavigate } from 'react-router-dom';
import { ApiError, getErrorMessage } from '@/api/errors';
import { Button } from '@/design-system/Button';
import { Alert } from '@/design-system/Feedback';
import { Field, Input } from '@/design-system/FieldInput';
import { BrandMark } from '@/app/BrandMark';
import type { LegalTab } from '@/app/legalContent';
import { prefetchAppShell } from '@/app/routeLoaders';
import { useT, type TranslationKey } from '@/i18n';
import { ACCENT_OPTIONS, FONT_SIZE_OPTIONS, useAppearance, type ThemeMode } from '@/lib/appearance';
import { APP_VERSION } from '@/version';
import { useAuth } from './AuthContext';

const LegalNoticeModal = lazy(() => import('@/app/LegalNoticeModal').then(m => ({ default: m.LegalNoticeModal })));
const THEME_OPTIONS: readonly { value: ThemeMode; labelKey: TranslationKey }[] = [
  { value: 'light', labelKey: 'appearance.theme.light' },
  { value: 'dark', labelKey: 'appearance.theme.dark' },
  { value: 'system', labelKey: 'appearance.theme.system' },
];

function EyeIcon({ crossed }: { crossed: boolean }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="h-4 w-4" aria-hidden>
      <path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0" />
      <circle cx="12" cy="12" r="3" />
      {crossed && <path d="m2 2 20 20" />}
    </svg>
  );
}

function ThemeIcon({ dark }: { dark: boolean }) {
  return dark ? (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="h-3.5 w-3.5" aria-hidden>
      <path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z" />
    </svg>
  ) : (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="h-3.5 w-3.5" aria-hidden>
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2v2m0 16v2M4.93 4.93l1.41 1.41m11.32 11.32 1.41 1.41M2 12h2m16 0h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
    </svg>
  );
}

function SlidersIcon() {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="h-3.5 w-3.5" aria-hidden>
      <path d="M21 4h-7M10 4H3M21 12h-9M8 12H3M21 20h-5M12 20H3M14 2v4M8 10v4M16 18v4" />
    </svg>
  );
}

/** Lightweight theme, accent, font-size & language switcher keeps Radix overlays off /login. */
function LoginQuickPrefs() {
  const { theme, resolvedTheme, accent, fontSize, setTheme, setAccent, setFontSize } = useAppearance();
  const { locale, setLocale, t } = useT();
  const [open, setOpen] = useState(false);
  const panelRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const isDark = resolvedTheme === 'dark';

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: PointerEvent) => {
      if (panelRef.current && !panelRef.current.contains(e.target as Node)) setOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  const segBtn = (active: boolean) =>
    `inline-flex flex-1 items-center justify-center gap-1.5 rounded-md px-2 py-1.5 text-xs font-medium transition-colors ${
      active
        ? 'bg-segment-active text-ink shadow-xs ring-1 ring-segment-active-border'
        : 'text-ink-muted hover:text-ink'
    }`;

  return (
    <div ref={panelRef} className="relative flex items-center gap-1">
      <button
        type="button"
        onClick={() => setTheme(isDark ? 'light' : 'dark')}
        title={t('appearance.theme')}
        aria-label={t('appearance.theme')}
        className="inline-flex h-8 w-8 items-center justify-center rounded-lg text-ink-secondary transition-colors hover:bg-surface-hover hover:text-ink"
      >
        <ThemeIcon dark={isDark} />
      </button>
      <button
        ref={triggerRef}
        type="button"
        onClick={() => setOpen(v => !v)}
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-label={t('appearance.title')}
        title={t('appearance.title')}
        className={`inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs font-medium transition-colors ${
          open ? 'bg-surface-hover text-ink' : 'text-ink-secondary hover:bg-surface-hover hover:text-ink'
        }`}
      >
        <SlidersIcon />
        <span>{t('appearance.title')}</span>
      </button>
      <span aria-hidden className="mx-0.5 h-3.5 w-px bg-border" />
      <button
        type="button"
        onClick={() => setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN')}
        title={t('appearance.language')}
        aria-label={t('appearance.language')}
        className="inline-flex h-8 items-center justify-center rounded-lg px-2 text-xs font-medium text-ink-secondary transition-colors hover:bg-surface-hover hover:text-ink"
      >
        {locale === 'zh-CN' ? 'EN' : '中文'}
      </button>

      {open && (
        <div
          role="dialog"
          aria-label={t('appearance.title')}
          className="animate-pop-in absolute top-full right-0 z-50 mt-2 w-72 max-w-[calc(100vw-2rem)] space-y-3.5 rounded-xl border border-border-strong bg-surface p-4 shadow-popover"
        >
          <div className="flex items-center justify-between">
            <span className="text-xs font-semibold text-ink">{t('appearance.title')}</span>
            <span className="font-mono text-[11px] text-ink-muted tnum">
              {FONT_SIZE_OPTIONS.find(o => o.value === fontSize)?.pxLabel}
            </span>
          </div>

          <div className="space-y-1.5">
            <div className="text-xs font-medium text-ink-secondary">{t('appearance.theme')}</div>
            <div role="radiogroup" aria-label={t('appearance.theme')} className="flex items-center gap-0.5 rounded-lg border border-border bg-surface-muted/90 p-[3px]">
              {THEME_OPTIONS.map(opt => (
                <button
                  key={opt.value}
                  type="button"
                  role="radio"
                  aria-checked={theme === opt.value}
                  onClick={() => setTheme(opt.value)}
                  className={segBtn(theme === opt.value)}
                >
                  {t(opt.labelKey)}
                </button>
              ))}
            </div>
          </div>

          <div className="space-y-1.5">
            <div className="text-xs font-medium text-ink-secondary">{t('appearance.accent')}</div>
            <div role="radiogroup" aria-label={t('appearance.accent')} className="flex items-center gap-0.5 rounded-lg border border-border bg-surface-muted/90 p-[3px]">
              {ACCENT_OPTIONS.map(opt => (
                <button
                  key={opt.value}
                  type="button"
                  role="radio"
                  aria-checked={accent === opt.value}
                  onClick={() => setAccent(opt.value)}
                  className={segBtn(accent === opt.value)}
                >
                  <span aria-hidden className={`h-2.5 w-2.5 shrink-0 rounded-full ring-1 ring-border-strong ${opt.swatchClass}`} />
                  <span>{t(opt.labelKey)}</span>
                </button>
              ))}
            </div>
          </div>

          <div className="space-y-1.5">
            <div className="text-xs font-medium text-ink-secondary">{t('appearance.fontSize')}</div>
            <div role="radiogroup" aria-label={t('appearance.fontSize')} className="flex items-center gap-0.5 rounded-lg border border-border bg-surface-muted/90 p-[3px]">
              {FONT_SIZE_OPTIONS.map(opt => (
                <button
                  key={opt.value}
                  type="button"
                  role="radio"
                  aria-checked={fontSize === opt.value}
                  onClick={() => setFontSize(opt.value)}
                  className={segBtn(fontSize === opt.value)}
                >
                  {t(opt.labelKey)}
                </button>
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

function consumeSessionFlag(key: string): boolean {
  try {
    const ok = window.sessionStorage.getItem(key) === '1';
    if (ok) window.sessionStorage.removeItem(key);
    return ok;
  } catch { return false; }
}

export function LoginPage() {
  const { user, loading, login } = useAuth();
  const { t } = useT();
  const navigate = useNavigate();

  useEffect(() => {
    document.title = `${t('auth.title')} · ${t('app.name')}`;
  }, [t]);
  const location = useLocation();
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  // Confirmation belongs to this form, never to a previous user of this tab.
  const [noticeAccepted, setNoticeAccepted] = useState(false);
  const [sessionExpired] = useState(() => consumeSessionFlag('pg:session-expired'));
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [cooldown, setCooldown] = useState(0);
  const [capsLockOn, setCapsLockOn] = useState(false);
  const [legal, setLegal] = useState<{ open: boolean; tab: LegalTab }>({ open: false, tab: 'terms' });

  const openLegal = (tab: LegalTab, e?: MouseEvent) => { e?.preventDefault(); e?.stopPropagation(); setLegal({ open: true, tab }); };
  useEffect(() => { if (username || password) prefetchAppShell(); }, [username, password]);
  const hasCooldown = cooldown > 0;
  useEffect(() => {
    if (!hasCooldown) return;
    const id = window.setInterval(() => setCooldown(c => Math.max(0, c - 1)), 1000);
    return () => window.clearInterval(id);
  }, [hasCooldown]);

  const rawFrom = (location.state as { from?: unknown } | null)?.from;
  const from = typeof rawFrom === 'string' && rawFrom.startsWith('/') && !rawFrom.startsWith('//') && !rawFrom.startsWith('/\\')
    ? rawFrom
    : '/dashboard';
  if (!loading && user) return <Navigate to={from} replace />;

  const featureRows = [
    [t('auth.featurePrep'), t('auth.featurePrepDesc')],
    [t('auth.featureDelivery'), t('auth.featureDeliveryDesc')],
    [t('auth.featureReview'), t('auth.featureReviewDesc')],
    [t('auth.featureLocal'), t('auth.featureLocalDesc')],
  ] as const;

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!noticeAccepted) return;
    if (!username.trim() || !password) return setError(t('common.required'));
    setSubmitting(true);
    try {
      await login(username.trim(), password);
      void navigate(from, { replace: true });
    } catch (err) {
      if (err instanceof ApiError && err.status === 429) {
        const waitSec = err.retryAfter && err.retryAfter > 0 ? err.retryAfter : 60;
        setCooldown(waitSec);
        setError(null);
      } else setError(getErrorMessage(err, t('common.opFailed')));
    } finally { setSubmitting(false); }
  };

  const clearErr = () => { if (error && cooldown === 0) setError(null); };
  const displayError = cooldown > 0 ? t('auth.retryAfter', { seconds: cooldown }) : error;
  const pwdLabel = showPassword ? t('auth.hidePassword') : t('auth.showPassword');

  return (
    <div className="login-form-pane grid min-h-screen grid-cols-1 lg:grid-cols-[minmax(0,1.08fr)_minmax(440px,0.92fr)]">
      <aside className="login-draft-pane hidden lg:flex lg:border-r lg:border-border">
        <div className="absolute top-[clamp(28px,4.2svh,48px)] left-[clamp(36px,4.1vw,80px)] z-10 flex items-center gap-[11px]">
          <BrandMark className="h-[34px] w-[34px]" />
          <span className="text-[17.5px] leading-none font-bold tracking-[0.08em] text-ink">{t('app.name')}</span>
        </div>
        <div className="relative z-10 mx-auto flex h-full w-full max-w-[520px] flex-col justify-center px-10 py-24 xl:px-12">
          <div>
            <h2 className="text-2xl font-semibold leading-tight tracking-[-0.03em] text-ink xl:text-3xl">{t('auth.heroTitle')}</h2>
            <p className="mt-3.5 text-sm leading-relaxed text-ink-secondary">{t('auth.heroDesc')}</p>
            <dl className="mt-10 divide-y divide-border border-y border-border">
              {featureRows.map(([dt, dd]) => (
                <div key={dt} className="grid grid-cols-[5.5rem_1fr] items-baseline gap-4 py-3.5 text-[13px]">
                  <dt className="font-medium text-ink">{dt}</dt>
                  <dd className="text-ink-secondary">{dd}</dd>
                </div>
              ))}
            </dl>
          </div>
        </div>
        <div className="absolute bottom-[clamp(24px,4svh,44px)] left-[clamp(36px,4.1vw,80px)] z-10 font-mono text-[13px] text-ink-muted">
          {APP_VERSION}
        </div>
      </aside>

      <main className="login-form-pane relative flex min-h-screen flex-col justify-between lg:min-h-0">
        <div className="z-10 flex items-center justify-between px-6 py-5 sm:px-10 lg:pointer-events-none lg:absolute lg:inset-x-0 lg:top-[clamp(29px,4.2svh,49px)] lg:px-[clamp(24px,3.1vw,60px)] lg:py-0">
          <div className="flex items-center gap-2.5 lg:hidden">
            <BrandMark className="h-[30px] w-[30px]" />
            <span className="text-[15px] leading-none font-bold tracking-[0.08em] text-ink">{t('app.name')}</span>
          </div>
          <div className="pointer-events-auto ml-auto"><LoginQuickPrefs /></div>
        </div>

        <div className="flex flex-1 items-center justify-center px-6 py-10 sm:px-10 lg:py-20">
          <div className="w-full max-w-[420px]">
            <header>
              <h1 className="text-[28px] font-semibold leading-tight tracking-[-0.025em] text-ink">{t('auth.title')}</h1>
            </header>
            <form onSubmit={e => { void handleSubmit(e); }} className="mt-8 space-y-5">
              {sessionExpired && !displayError && <Alert tone="info">{t('auth.sessionExpired')}</Alert>}
              {displayError && <Alert tone="danger">{displayError}</Alert>}
              <Field label={<span className="text-sm font-medium text-ink">{t('auth.username')}</span>} htmlFor="login-username">
                <Input id="login-username" autoComplete="username" autoFocus value={username} onChange={e => { setUsername(e.target.value); clearErr(); }} placeholder={t('auth.usernamePlaceholder')} className="h-11 text-[15px]" />
              </Field>
              <Field label={<span className="text-sm font-medium text-ink">{t('auth.password')}</span>} htmlFor="login-password" hint={capsLockOn ? t('auth.capsLockOn') : undefined}>
                <Input
                  id="login-password"
                  type={showPassword ? 'text' : 'password'}
                  autoComplete="current-password"
                  value={password}
                  onChange={e => { setPassword(e.target.value); clearErr(); }}
                  onKeyUp={e => setCapsLockOn(e.getModifierState('CapsLock'))}
                  onKeyDown={e => setCapsLockOn(e.getModifierState('CapsLock'))}
                  placeholder={t('auth.passwordPlaceholder')}
                  className="h-11 text-[15px]"
                  rightSlot={
                    <button type="button" aria-pressed={showPassword} onClick={() => setShowPassword(v => !v)} title={pwdLabel} aria-label={pwdLabel} className="hit-target rounded p-1 text-ink-muted transition-colors hover:text-ink focus-visible:outline-2 focus-visible:outline-brand">
                      <EyeIcon crossed={showPassword} />
                    </button>
                  }
                />
              </Field>
              <div className="pt-0.5">
                <div className="flex items-start gap-2.5 text-sm leading-6 text-ink-secondary">
                  <input
                    id="login-notice"
                    type="checkbox"
                    checked={noticeAccepted}
                    aria-labelledby="login-notice-text"
                    onChange={e => setNoticeAccepted(e.target.checked)}
                    className="login-checkbox mt-[3.5px] shrink-0"
                  />
                  <span id="login-notice-text" className="select-none">
                    {t('legal.readAgreement').split(/(\{terms\}|\{privacy\})/).map((part, idx) => {
                      if (part === '{terms}') {
                        return (
                          <button
                            key={idx}
                            type="button"
                            onClick={e => openLegal('terms', e)}
                            className="cursor-pointer rounded-sm font-medium text-brand-ink transition-colors hover:underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand"
                          >
                            {t('legal.termsLink')}
                          </button>
                        );
                      }
                      if (part === '{privacy}') {
                        return (
                          <button
                            key={idx}
                            type="button"
                            onClick={e => openLegal('privacy', e)}
                            className="cursor-pointer rounded-sm font-medium text-brand-ink transition-colors hover:underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand"
                          >
                            {t('legal.privacyLink')}
                          </button>
                        );
                      }
                      return part ? <label key={idx} htmlFor="login-notice" className="cursor-pointer">{part}</label> : null;
                    })}
                  </span>
                </div>
              </div>
              <Button type="submit" variant="primary" size="lg" loading={submitting} disabled={!noticeAccepted || cooldown > 0} className="h-11 w-full text-[15px]">
                {cooldown > 0 ? t('auth.retryAfter', { seconds: cooldown }) : submitting ? t('auth.submitting') : t('auth.submit')}
              </Button>
            </form>
          </div>
        </div>

      </main>

      <Suspense fallback={null}>
        {legal.open && <LegalNoticeModal open={legal.open} onOpenChange={open => setLegal(p => ({ ...p, open }))} initialTab={legal.tab} />}
      </Suspense>
    </div>
  );
}
