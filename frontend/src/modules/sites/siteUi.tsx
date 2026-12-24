import type { ReactNode } from 'react';
import { ExternalLink } from 'lucide-react';
import { Badge, Button, CopyButton, PasswordInput, Segmented } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { safeHttpUrl } from '@/lib/format';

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

export function SecretTokenInput({ value, onChange, disabled, hasError, placeholder, extra }: {
  value: string; onChange: (value: string) => void; disabled?: boolean; hasError?: boolean;
  placeholder: string; extra?: ReactNode;
}) {
  return (
    <div className="flex items-center gap-2">
      <PasswordInput
        value={value}
        disabled={disabled}
        hasError={hasError}
        autoComplete="off"
        spellCheck={false}
        placeholder={placeholder}
        onChange={e => onChange(e.target.value)}
        wrapperClassName="min-w-0 flex-1"
        className="h-8 font-mono text-xs"
      />
      {extra}
    </div>
  );
}

export function DashedNotice({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div className={cn('rounded-lg border border-dashed border-border bg-surface-muted/25 px-4 py-5 text-center text-xs text-ink-muted', className)}>
      {children}
    </div>
  );
}

export function UrlActions({ url, extra }: { url: string; extra?: ReactNode }) {
  const { t } = useT();
  const safeHref = safeHttpUrl(url);
  return (
    <div className="flex items-center gap-1.5">
      <CopyButton text={url} label={t('common.copy')} variant="secondary" size="xs" />
      {safeHref && (
        <Button size="xs" variant="soft" asChild>
          <a href={safeHref} target="_blank" rel="noopener noreferrer"><ExternalLink className="h-3 w-3" />{t('sites.detail.openLink')}</a>
        </Button>
      )}
      {extra}
    </div>
  );
}
