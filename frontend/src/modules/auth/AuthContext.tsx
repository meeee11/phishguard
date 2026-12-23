import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { getMe, login as apiLogin, logout as apiLogout, type AuthUser } from '@/api/auth';
import { ApiError, getErrorMessage, registerUnauthorizedHandler } from '@/api/client';

let initialMePromise: Promise<{ user: AuthUser }> | null = null;

// eslint-disable-next-line react-refresh/only-export-components
export function primeInitialAuth(): void {
  if (initialMePromise) return;
  initialMePromise = getMe();
  initialMePromise.catch(() => {});
}

interface AuthContextValue {
  user: AuthUser | null;
  loading: boolean;
  authError: string | null;
  login: (username: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
  refresh: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue>({
  user: null, loading: true, authError: null,
  login: async () => {}, logout: async () => {}, refresh: async () => {},
});

const trySession = (fn: () => void) => { try { fn(); } catch { /* storage unavailable */ } };
const toAuthError = (err: unknown) => (err instanceof ApiError && err.status === 401 ? null : getErrorMessage(err));

export function AuthProvider({ children }: { children: ReactNode }) {
  const qc = useQueryClient();
  const [user, setUser] = useState<AuthUser | null>(null);
  const [loading, setLoading] = useState(true);
  const [authError, setAuthError] = useState<string | null>(null);

  const resetAuth = useCallback((clearCache = false) => {
    setUser(null);
    setAuthError(null);
    if (clearCache) qc.clear();
  }, [qc]);

  const refresh = useCallback(async () => {
    setLoading(true);
    setAuthError(null);
    try { setUser((await getMe()).user); }
    catch (err) { setUser(null); setAuthError(toAuthError(err)); }
    finally { setLoading(false); }
  }, []);

  useEffect(() => {
    let active = true;
    const ctrl = new AbortController();
    const req = initialMePromise ?? getMe(ctrl.signal);
    initialMePromise = null;
    req
      .then(res => { if (active && !ctrl.signal.aborted) { setUser(res.user); setAuthError(null); } })
      .catch(err => { if (active && !ctrl.signal.aborted) { setUser(null); setAuthError(toAuthError(err)); } })
      .finally(() => { if (active && !ctrl.signal.aborted) setLoading(false); });
    return () => { active = false; ctrl.abort(); };
  }, []);

  useEffect(() => {
    registerUnauthorizedHandler(() => {
      trySession(() => window.sessionStorage.setItem('pg:session-expired', '1'));
      resetAuth(true);
    });
    return () => registerUnauthorizedHandler(null);
  }, [resetAuth]);

  const login = useCallback(async (username: string, password: string) => {
    const res = await apiLogin(username, password);
    trySession(() => window.sessionStorage.removeItem('pg:session-expired'));
    setUser(res.user);
    setAuthError(null);
  }, []);

  const logout = useCallback(async () => {
    try { await apiLogout(); } finally { resetAuth(true); }
  }, [resetAuth]);

  const value = useMemo<AuthContextValue>(
    () => ({ user, loading, authError, login, logout, refresh }),
    [user, loading, authError, login, logout, refresh],
  );
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

// eslint-disable-next-line react-refresh/only-export-components
export function useAuth(): AuthContextValue {
  return useContext(AuthContext);
}
