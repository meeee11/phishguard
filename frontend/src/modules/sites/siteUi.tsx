import type { ReactNode } from 'react';
import { Copy, ExternalLink, Eye, EyeOff, Trash2, X } from 'lucide-react';
import { Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, Input, Segmented } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { safeHttpUrl } from '@/lib/format';
import { copyWithToast } from './siteShared';

export function SiteStatusBadge({ status, size }: { status: string; size?: 'sm' | 'md' }) {
  const { t } = useT();
  const running = status === 'running';
  return (
    <Badge size={size} tone={running ? 'success' : status === 'error' ? 'danger' : 'neutral'} dot pulse={running}>
      {running ? t('sites.running') : status === 'error' ? t('sites.statusError') : t('sites.stopped')}
    </Badge>
  );
}

export function ProtocolSegmented({ value, onChange }: { value: 'http2' | 'quic'; onChange: (v: 'http2' | 'quic') => void }) {
  const { t } = useT();
  return (
    <Segmented<'http2' | 'quic'>
      size="sm"
      value={value}
      onChange={onChange}
      options={[{ value: 'http2', label: t('sites.tunnel.protocolHttp2') }, { value: 'quic', label: t('sites.tunnel.protocolQuic') }]}
    />
  );
}

export function SecretTokenInput({ value, onChange, disabled, hasError, placeholder, show, onToggleShow, extra }: {
  value: string; onChange: (value: string) => void; disabled?: boolean; hasError?: boolean;
  placeholder: string; show: boolean; onToggleShow: () => void; extra?: ReactNode;
}) {
  const { t } = useT();
  const label = t(show ? 'sites.tunnel.hideToken' : 'sites.tunnel.showToken');
  return (
    <div className="flex items-center gap-2">
      <Input type={show ? 'text' : 'password'} value={value} disabled={disabled} hasError={hasError} autoComplete="off" spellCheck={false} placeholder={placeholder} onChange={e => onChange(e.target.value)} className="h-8 font-mono text-xs" />
      <Button type="button" size="iconSm" variant="secondary" disabled={disabled} aria-label={label} title={label} onClick={onToggleShow}>
        {show ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
      </Button>
      {extra}
    </div>
  );
}

export function SectionCard({ icon, title, badge, description, actions, className, contentClassName, children }: {
  icon: ReactNode; title: string; badge?: ReactNode; description?: string;
  actions?: ReactNode; className?: string; contentClassName?: string; children: ReactNode;
}) {
  return (
    <Card className={className}>
      <CardHeader>
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle className="flex items-center gap-2">{icon}{title}</CardTitle>
            {badge}
          </div>
          {description && <CardDescription>{description}</CardDescription>}
        </div>
        {actions}
      </CardHeader>
      <CardContent className={contentClassName}>{children}</CardContent>
    </Card>
  );
}

export function DashedNotice({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div className={cn('rounded-lg border border-dashed border-border bg-surface-muted/25 px-4 py-5 text-center text-xs text-ink-muted', className)}>
      {children}
    </div>
  );
}

export function DeleteIconBtn({ onClick, danger = false }: { onClick: () => void; danger?: boolean }) {
  const { t } = useT();
  return (
    <Button size="iconSm" variant="ghost" aria-label={t('common.delete')} title={t('common.delete')} onClick={onClick}>
      {danger ? <Trash2 className="h-3.5 w-3.5 text-danger" /> : <X className="h-3.5 w-3.5 text-ink-muted" />}
    </Button>
  );
}

export function UrlActions({ url, extra }: { url: string; extra?: ReactNode }) {
  const { t } = useT();
  const safeHref = safeHttpUrl(url);
  return (
    <div className="flex items-center gap-1.5">
      <Button size="xs" variant="secondary" onClick={() => copyWithToast(url, t)}><Copy className="h-3 w-3" />{t('common.copy')}</Button>
      {safeHref && (
        <Button size="xs" variant="soft" asChild>
          <a href={safeHref} target="_blank" rel="noopener noreferrer"><ExternalLink className="h-3 w-3" />{t('sites.detail.openLink')}</a>
        </Button>
      )}
      {extra}
    </div>
  );
}
