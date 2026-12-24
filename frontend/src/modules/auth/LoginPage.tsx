import { Fragment, lazy, Suspense, useEffect, useState, type FormEvent, type MouseEvent } from 'react';
import { Navigate, useLocation, useNavigate } from 'react-router-dom';
import { ApiError, getErrorMessage } from '@/api/client';
import { Button } from '@/design-system/Button';
import { Alert } from '@/design-system/Feedback';
import { Field, Input } from '@/design-system/FormControls';
import { BrandMark } from '@/app/BrandMark';
import type { LegalTab } from '@/app/legalContent';
import { prefetchAppShell } from '@/app/routeLoaders';
import { useT, type TranslationKey } from '@/i18n';
import { useAppearance } from '@/lib/appearance';
import { APP_VERSION } from '@/version';
import { useAuth } from './AuthContext';

const LegalNoticeModal = lazy(() => import('@/app/LegalNoticeModal').then(m => ({ default: m.LegalNoticeModal })));
const LEGAL_TABS: Array<[LegalTab, TranslationKey]> = [['terms', 'legal.tabTerms'], ['privacy', 'legal.tabPrivacy'], ['license', 'legal.licenseLink']];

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

/** Zero-overlay quick theme + language toggle keeps Radix Popover & ui-icons off /login. */
function LoginQuickPrefs() {
  const { resolvedTheme, setTheme } = useAppearance();
  const { locale, setLocale, t } = useT();
  const isDark = resolvedTheme === 'dark';
  return (
    <div className="flex items-center gap-1">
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
        type="button"
        onClick={() => setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN')}
        title={t('appearance.language')}
        aria-label={t('appearance.language')}
        className="inline-flex h-8 items-center justify-center rounded-lg px-2 text-xs font-medium text-ink-secondary transition-colors hover:bg-surface-hover hover:text-ink"
      >
        {locale === 'zh-CN' ? 'EN' : '中文'}
      </button>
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

function LegalFooterLinks({ onOpen, linkClass }: { onOpen: (tab: LegalTab, e: MouseEvent) => void; linkClass: string }) {
  const { t } = useT();
  return (
    <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-[11px]">
      {LEGAL_TABS.map(([tab, key], i) => (
        <Fragment key={tab}>
          {i > 0 && <span aria-hidden className="text-border-strong">·</span>}
          <button type="button" onClick={e => onOpen(tab, e)} className={linkClass}>{t(key)}</button>
        </Fragment>
      ))}
    </div>
  );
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

  const endpoint = window.location.host || 'localhost';
  const metaRows = [
    [t('auth.metaEndpoint'), endpoint, 'truncate font-mono text-ink'],
    [t('auth.metaRelease'), APP_VERSION, 'font-mono text-ink-secondary'],
    [t('auth.metaSession'), t('auth.metaSessionValue'), 'font-mono text-ink-secondary'],
    [t('auth.metaAudit'), t('auth.metaAuditValue'), 'text-ink-secondary'],
  ] as const;

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!noticeAccepted) return setError(t('auth.noticeRequired'));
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
    <div className="grid min-h-screen grid-cols-1 bg-surface lg:grid-cols-[minmax(0,1.08fr)_minmax(440px,0.92fr)]">
      <aside className="login-draft-pane hidden lg:flex lg:border-r lg:border-border">
        <div className="relative z-10 mx-auto flex h-full w-full max-w-[520px] flex-col justify-between px-10 py-10 xl:px-12 xl:py-12">
          <div className="flex items-center gap-2.5"><BrandMark /><span className="text-xs font-bold tracking-[0.14em] text-ink">{t('app.name')}</span></div>
          <div className="my-auto py-10">
            <h2 className="text-2xl font-semibold leading-tight tracking-[-0.03em] text-ink xl:text-3xl">{t('auth.heroTitle')}</h2>
            <p className="mt-3.5 text-sm leading-relaxed text-ink-secondary">{t('auth.heroDesc')}</p>
            <dl className="mt-10 divide-y divide-border border-y border-border">
              {metaRows.map(([dt, dd, cls]) => (
                <div key={dt} className="grid grid-cols-[7rem_1fr] items-baseline gap-4 py-3 text-xs">
                  <dt className="text-ink-muted">{dt}</dt><dd className={cls}>{dd}</dd>
                </div>
              ))}
            </dl>
          </div>
          <div className="space-y-2 border-t border-border pt-4 text-xs leading-relaxed text-ink-muted">
            <p>{t('auth.noticeBanner')}</p>
            <LegalFooterLinks onOpen={openLegal} linkClass="text-ink-secondary underline decoration-border-strong underline-offset-4 transition-colors hover:text-brand-ink hover:decoration-brand" />
          </div>
        </div>
      </aside>

      <main className="flex min-h-screen flex-col justify-between bg-surface lg:min-h-0">
        <div className="flex items-center justify-between px-6 py-5 sm:px-10">
          <div className="flex items-center gap-2.5 lg:hidden">
            <BrandMark />
            <div className="flex items-baseline gap-2">
              <span className="text-xs font-bold tracking-[0.14em] text-ink">{t('app.name')}</span>
              <span className="font-mono text-xs text-ink-muted">{APP_VERSION}</span>
            </div>
          </div>
          <div className="ml-auto"><LoginQuickPrefs /></div>
        </div>

        <div className="flex flex-1 items-center justify-center px-6 py-8 sm:px-10">
          <div className="w-full max-w-[360px]">
            <header>
              <h1 className="text-2xl font-semibold tracking-[-0.025em] text-ink">{t('auth.title')}</h1>
              <p className="mt-1.5 text-sm leading-relaxed text-ink-secondary">{t('auth.subtitle')}</p>
            </header>
            <form onSubmit={e => { void handleSubmit(e); }} className="mt-7 space-y-5">
              {sessionExpired && !displayError && <Alert tone="info">{t('auth.sessionExpired')}</Alert>}
              {displayError && <Alert tone="danger">{displayError}</Alert>}
              <Field label={t('auth.username')} htmlFor="login-username">
                <Input id="login-username" autoComplete="username" autoFocus value={username} onChange={e => { setUsername(e.target.value); clearErr(); }} placeholder={t('auth.usernamePlaceholder')} className="h-10" />
              </Field>
              <Field label={t('auth.password')} htmlFor="login-password" hint={capsLockOn ? t('auth.capsLockOn') : undefined}>
                <Input
                  id="login-password"
                  type={showPassword ? 'text' : 'password'}
                  autoComplete="current-password"
                  value={password}
                  onChange={e => { setPassword(e.target.value); clearErr(); }}
                  onKeyUp={e => setCapsLockOn(e.getModifierState('CapsLock'))}
                  onKeyDown={e => setCapsLockOn(e.getModifierState('CapsLock'))}
                  placeholder={t('auth.passwordPlaceholder')}
                  className="h-10"
                  rightSlot={
                    <button type="button" aria-pressed={showPassword} onClick={() => setShowPassword(v => !v)} title={pwdLabel} aria-label={pwdLabel} className="hit-target rounded p-1 text-ink-muted transition-colors hover:text-ink focus-visible:outline-2 focus-visible:outline-brand">
                      <EyeIcon crossed={showPassword} />
                    </button>
                  }
                />
              </Field>
              <div className="space-y-2.5 rounded-lg border border-border bg-surface-muted/50 p-3">
                <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs font-medium text-brand-ink">
                  <button type="button" onClick={e => openLegal('terms', e)} className="py-1 underline underline-offset-4">{t('legal.termsLink')}</button>
                  <button type="button" onClick={e => openLegal('privacy', e)} className="py-1 underline underline-offset-4">{t('legal.privacyLink')}</button>
                </div>
                <label htmlFor="login-notice" className="flex cursor-pointer items-start gap-2.5 text-sm leading-relaxed text-ink-secondary select-none">
                  <input
                    id="login-notice"
                    type="checkbox"
                    checked={noticeAccepted}
                    onChange={e => setNoticeAccepted(e.target.checked)}
                    className="mt-1 h-4 w-4 shrink-0 cursor-pointer rounded border-border-strong accent-brand"
                  />
                  <span>{t('legal.writtenAuthorization')}</span>
                </label>
              </div>
              <Button type="submit" variant="ink" size="lg" loading={submitting} disabled={!noticeAccepted || cooldown > 0} className="w-full">
                {cooldown > 0 ? t('auth.retryAfter', { seconds: cooldown }) : submitting ? t('auth.submitting') : t('auth.submit')}
              </Button>
            </form>
          </div>
        </div>

        <footer className="space-y-1.5 border-t border-border px-6 py-4 text-xs leading-relaxed text-ink-muted sm:px-10 lg:hidden">
          <p>{t('auth.noticeBanner')}</p>
          <LegalFooterLinks onOpen={openLegal} linkClass="text-ink-secondary underline decoration-border-strong underline-offset-4 hover:text-brand-ink" />
        </footer>
      </main>

      <Suspense fallback={null}>
        {legal.open && <LegalNoticeModal open={legal.open} onOpenChange={open => setLegal(p => ({ ...p, open }))} initialTab={legal.tab} />}
      </Suspense>
    </div>
  );
}
