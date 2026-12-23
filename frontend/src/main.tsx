import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import '@/design-system/styles/fonts.css';
import '@/design-system/styles/base.css';
import { App } from '@/app/App';
import { prefetchInitialRoute } from '@/app/routeLoaders';
import { initI18n } from '@/i18n';
import { setAdminPath } from '@/lib/adminPath';
import { primeInitialAuth } from '@/modules/auth/AuthContext';

const rootEl = document.getElementById('root');
if (!rootEl) throw new Error('Root element #root not found');

const adminPath = typeof window !== 'undefined' ? window.__FISHTOOL_ADMIN_PATH__ || '' : '';
setAdminPath(adminPath);

const i18nReady = initI18n();
if (typeof window !== 'undefined') {
  // Prioritize /api/auth/me ahead of JS route chunks so auth never queues behind
  // 10+ chunk fetches on HTTP/1.1's 6-connection limit.
  primeInitialAuth();
  prefetchInitialRoute(window.location.pathname, adminPath);
}

void i18nReady.catch(() => {}).finally(() => {
  createRoot(rootEl).render(<StrictMode><App /></StrictMode>);
});
