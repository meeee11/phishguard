import { Component, type ReactNode } from 'react';
import { isRouteErrorResponse, useRouteError } from 'react-router-dom';
import { AlertTriangle, Home, RotateCw } from 'lucide-react';
import { Button } from '@/design-system';
import { useT } from '@/i18n';
import { getAdminPath } from '@/lib/adminPath';

function isChunkLoadFailure(error: unknown): boolean {
  if (!(error instanceof Error)) return false;
  const msg = `${error.name} ${error.message}`.toLowerCase();
  return msg.includes('dynamically imported module') || msg.includes('loading chunk') || msg.includes('chunkloaderror') || msg.includes('failed to fetch');
}

function ErrorFallbackView({ error, onReset }: { error: unknown; onReset?: () => void }) {
  const { t } = useT();
  // Raw messages and route status text may include personal data or private URLs.
  const status = isRouteErrorResponse(error) && Number.isInteger(error.status) ? error.status : null;
  const homeUrl = `${getAdminPath() || ''}/dashboard`;
  return (
    <div className="flex min-h-[60vh] items-center justify-center px-6 py-12">
      <div className="w-full max-w-md rounded-xl border border-border bg-surface p-6 shadow-card">
        <div className="flex items-start gap-3">
          <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-danger-soft text-danger-ink">
            <AlertTriangle className="h-5 w-5" aria-hidden />
          </div>
          <div className="min-w-0 flex-1">
            <h1 className="text-base font-semibold text-ink">{t('error.boundaryTitle')}</h1>
            <p className="mt-1 text-xs leading-relaxed text-ink-secondary">
              {isChunkLoadFailure(error) ? t('error.chunkLoadDesc') : t('error.boundaryDesc')}
            </p>
            {status !== null && <p className="mt-3 font-mono text-xs text-ink-secondary">HTTP {status}</p>}
          </div>
        </div>
        <div className="mt-5 flex items-center justify-end gap-2">
          <Button size="sm" variant="secondary" onClick={() => { onReset?.(); window.location.assign(homeUrl); }}>
            <Home className="h-3.5 w-3.5" />{t('error.goHome')}
          </Button>
          <Button size="sm" variant="primary" onClick={() => window.location.reload()}>
            <RotateCw className="h-3.5 w-3.5" />{t('error.reload')}
          </Button>
        </div>
      </div>
    </div>
  );
}

export class AppErrorBoundary extends Component<{ children: ReactNode }, { error: unknown }> {
  state: { error: unknown } = { error: null };
  static getDerivedStateFromError(error: unknown) { return { error }; }
  render() {
    return this.state.error
      ? <ErrorFallbackView error={this.state.error} onReset={() => this.setState({ error: null })} />
      : this.props.children;
  }
}

export function RouteErrorFallback() {
  return <ErrorFallbackView error={useRouteError()} />;
}
