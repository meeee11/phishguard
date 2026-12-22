import type { ReactNode } from 'react';
import { Plus } from 'lucide-react';
import { Alert, Badge, Button, Skeleton, Switch } from '@/design-system';

export function IconBtn(p: { label: string; onClick: () => void; icon: ReactNode; disabled?: boolean; size?: 'icon' | 'iconSm'; className?: string }) {
  return (
    <Button type="button" size={p.size ?? 'iconSm'} variant="ghost" disabled={p.disabled} className={p.className} title={p.label} aria-label={p.label} onClick={p.onClick}>
      {p.icon}
    </Button>
  );
}

export function ToggleSectionCard(p: {
  icon: ReactNode; title: string; desc: string; badges?: ReactNode;
  checked: boolean; onCheckedChange: (next: boolean) => void; switchLabel: string; expanded: boolean; children: ReactNode;
}) {
  return (
    <div className="space-y-3 rounded-lg border border-border bg-surface-muted/30 p-3.5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-0.5">
          <div className="flex flex-wrap items-center gap-1.5">
            {p.icon}
            <span className="text-xs font-semibold text-ink">{p.title}</span>
            {p.badges}
          </div>
          <p className="text-[11px] leading-relaxed text-ink-muted">{p.desc}</p>
        </div>
        <Switch checked={p.checked} onCheckedChange={p.onCheckedChange} label={<span className="text-xs font-medium">{p.switchLabel}</span>} />
      </div>
      {p.expanded && <div className="space-y-3 border-t border-border/70 pt-3">{p.children}</div>}
    </div>
  );
}

export function OverflowBadges({ items, max }: { items: Array<{ key: string; label: string }>; max: number }) {
  if (items.length === 0) return <span className="text-xs text-ink-muted">—</span>;
  const overflow = items.length - max;
  return (
    <div className="flex flex-wrap gap-1">
      {items.slice(0, max).map(it => <Badge key={it.key} size="sm" tone="neutral">{it.label}</Badge>)}
      {overflow > 0 && <Badge size="sm" tone="info">+{overflow}</Badge>}
    </div>
  );
}

export function ListSection(p: {
  title: string; addLabel: string; addDisabled: boolean; onAdd: () => void; error?: string;
  empty: boolean; emptyHint: string; emptyPad?: string; headers: ReactNode; headerGridClassName?: string; hint?: ReactNode; bordered?: boolean; children: ReactNode;
}) {
  return (
    <div className={p.bordered ? 'space-y-2 border-t border-border pt-3' : 'space-y-2'}>
      <div className="flex items-center justify-between">
        <span className="text-xs font-semibold text-ink">{p.title}</span>
        <Button size="xs" variant="secondary" disabled={p.addDisabled} onClick={p.onAdd}>
          <Plus className="h-3 w-3" />{p.addLabel}
        </Button>
      </div>
      {p.hint && <p className="text-[11px] leading-relaxed text-ink-muted">{p.hint}</p>}
      {p.error && <p className="text-xs text-danger-ink" role="alert">{p.error}</p>}
      {p.empty ? (
        <div className={`rounded-lg border border-dashed border-border px-3 ${p.emptyPad ?? 'py-4'} text-center text-xs text-ink-muted`}>{p.emptyHint}</div>
      ) : (
        <>
          <div className={`hidden ${p.headerGridClassName ?? 'grid-cols-12'} gap-2 px-0.5 text-[11px] font-medium text-ink-muted sm:grid`}>{p.headers}</div>
          {p.children}
        </>
      )}
    </div>
  );
}

export function ProbeStateView(p: { isPending: boolean; pendingText: string; skeletonCount: number; skeletonHeight: string; error: string | null; errorTitle: string; children: ReactNode }) {
  if (p.isPending) {
    return (
      <div className="space-y-3">
        <div className="text-xs text-ink-muted">{p.pendingText}</div>
        {Array.from({ length: p.skeletonCount }, (_, i) => <Skeleton key={i} className={`${p.skeletonHeight} w-full rounded-lg`} />)}
      </div>
    );
  }
  if (p.error) return <Alert tone="danger" title={p.errorTitle}>{p.error}</Alert>;
  return <>{p.children}</>;
}
