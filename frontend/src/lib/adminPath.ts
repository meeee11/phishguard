declare global {
  interface Window { __FISHTOOL_ADMIN_PATH__?: string }
}

let cachedAdminPath = '';
const normalizePrefix = (value: string): string => {
  const trimmed = value.trim().replace(/\/+$/, '');
  return !trimmed || trimmed === '/' ? '' : trimmed.startsWith('/') ? trimmed : `/${trimmed}`;
};

export const setAdminPath = (path: string): void => { cachedAdminPath = normalizePrefix(path); };
export function getAdminPath(): string {
  if (!cachedAdminPath && typeof window !== 'undefined') cachedAdminPath = normalizePrefix(window.__FISHTOOL_ADMIN_PATH__ ?? '');
  return cachedAdminPath;
}
export const withAdminApiPath = (apiPath: string): string => `${getAdminPath()}/api${apiPath.startsWith('/') ? apiPath : `/${apiPath}`}`;
