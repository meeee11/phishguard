import { Link, Navigate, Outlet, useLocation } from 'react-router-dom';
import { RefreshCw } from 'lucide-react';
import { Alert, Button, Card, CardContent, Spinner } from '@/design-system';
import { useT } from '@/i18n';
import { useAuth } from '@/modules/auth/AuthContext';

export function ProtectedRoute() {
  const { user, loading, authError, refresh } = useAuth();
  const { t } = useT();
  const location = useLocation();

  if (loading) return <div className="flex min-h-screen items-center justify-center bg-canvas"><Spinner size={28} /></div>;
  if (!user && authError) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-canvas p-6">
        <Card className="w-full max-w-md">
          <CardContent className="space-y-4 py-6">
            <Alert tone="danger" title={t('auth.sessionCheckFailed')}>{authError}</Alert>
            <div className="flex items-center justify-between gap-2">
              <Button variant="ghost" size="sm" asChild><Link to="/login">{t('auth.backToLogin')}</Link></Button>
              <Button variant="primary" size="sm" onClick={() => { void refresh(); }}><RefreshCw className="h-3.5 w-3.5" />{t('common.retry')}</Button>
            </div>
          </CardContent>
        </Card>
      </div>
    );
  }
  if (!user) return <Navigate to="/login" state={{ from: location.pathname + location.search }} replace />;
  return <Outlet />;
}
