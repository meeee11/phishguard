import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { ChevronDown, Monitor, Redo2, Smartphone, Tablet, Undo2 } from 'lucide-react';
import { SCENARIO_SUBMIT_POLICIES, type ScenarioPage } from '@/api/generated';
import { Alert, Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, Field, Input, ModalClose, Segmented, Select, Switch, Tooltip } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { PAGE_TYPE_KEY, SUBMIT_POLICY_KEY, labelOf, parseJsonObj, posInt, selectOpts } from './scenarioFlowUtils';

export function ModalFooter(p: {
  onCancel?: () => void; onConfirm?: () => void; confirmLabel?: string; confirmIcon?: ReactNode;
  confirmDisabled?: boolean; confirmLoading?: boolean; closeOnly?: boolean;
}) {
  const { t } = useT();
  if (p.closeOnly) return <ModalClose asChild><Button variant="primary" size="sm">{t('common.close')}</Button></ModalClose>;
  return (
    <>
      <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
      <Button variant="primary" size="sm" disabled={p.confirmDisabled} loading={p.confirmLoading} onClick={p.onConfirm}>
        {p.confirmIcon}{p.confirmLabel ?? t('common.save')}
      </Button>
    </>
  );
}

export function SectionCard({ title, description, className, contentClassName, children }: {
  title: string; description: string; className?: string; contentClassName?: string; children: ReactNode;
}) {
  return (
    <Card className={className}>
      <CardHeader><div><CardTitle>{title}</CardTitle><CardDescription>{description}</CardDescription></div></CardHeader>
      <CardContent className={contentClassName}>{children}</CardContent>
    </Card>
  );
}

export function UndoRedoButtons({ disabled, canUndo, canRedo, onUndo, onRedo }: {
  disabled?: boolean; canUndo: boolean; canRedo: boolean; onUndo: () => void; onRedo: () => void;
}) {
  const { t } = useT();
  return (
    <div className="flex items-center gap-1">
      <Tooltip content={`${t('common.undo')} (Ctrl+Z)`} side="bottom">
        <Button size="iconSm" variant="secondary" aria-label={t('common.undo')} disabled={disabled || !canUndo} onClick={onUndo}><Undo2 className="h-3.5 w-3.5" /></Button>
      </Tooltip>
      <Tooltip content={`${t('common.redo')} (Ctrl+Shift+Z)`} side="bottom">
        <Button size="iconSm" variant="secondary" aria-label={t('common.redo')} disabled={disabled || !canRedo} onClick={onRedo}><Redo2 className="h-3.5 w-3.5" /></Button>
      </Tooltip>
    </div>
  );
}

export function ViewportSegmented<T extends 'desktop' | 'tablet' | 'mobile'>({ value, onChange, includeTablet, showLabels }: {
  value: T; onChange: (v: T) => void; includeTablet?: boolean; showLabels?: boolean;
}) {
  const { t } = useT();
  return (
    <Segmented<T>
      size="sm"
      value={value}
      onChange={onChange}
      options={[
        { value: 'desktop' as T, ariaLabel: t('common.viewportDesktop'), title: t('common.viewportDesktop'), label: showLabels ? <span className="inline-flex items-center gap-1"><Monitor className="h-3.5 w-3.5" />{t('scenarios.editor.previewDesktop')}</span> : <Monitor className="h-3.5 w-3.5" aria-hidden /> },
        ...(includeTablet ? [{ value: 'tablet' as T, ariaLabel: t('common.viewportTablet'), title: t('common.viewportTablet'), label: <Tablet className="h-3.5 w-3.5" aria-hidden /> }] : []),
        { value: 'mobile' as T, ariaLabel: t('common.viewportMobile'), title: t('common.viewportMobile'), label: showLabels ? <span className="inline-flex items-center gap-1"><Smartphone className="h-3.5 w-3.5" />{t('scenarios.editor.previewMobile')}</span> : <Smartphone className="h-3.5 w-3.5" aria-hidden /> },
      ]}
    />
  );
}

export function PageMetaBadges({ page, isEntry, defaultMaxSubmits = 5 }: { page: ScenarioPage; isEntry: boolean; defaultMaxSubmits?: number }) {
  const { t } = useT();
  const cfg = parseJsonObj(page.config_json);
  const sp = typeof cfg.submit_policy === 'string' ? cfg.submit_policy : '';
  return (
    <>
      {isEntry && <Badge size="sm" tone="brand">{t('scenarios.editor.entryBadge')}</Badge>}
      <Badge size="sm" tone="neutral">{labelOf(t, PAGE_TYPE_KEY, page.page_type)}</Badge>
      {page.page_type === 'form' && sp === 'allow_retry' && <Badge size="sm" tone="info">{t('scenarios.submitPolicy.badgeRetry', { max: posInt(cfg.max_submits, defaultMaxSubmits) })}</Badge>}
      {page.page_type === 'form' && sp === 'unlimited' && <Badge size="sm" tone="warning">{t('scenarios.submitPolicy.badgeUnlimited')}</Badge>}
    </>
  );
}

export function PageRouteTargetFields(p: {
  pageType: string; configUrl: string; configSandbox: string; disabled?: boolean; error?: string;
  onUrlChange: (v: string) => void; onSandboxChange: (v: string) => void; twoCol?: boolean;
}) {
  const { t } = useT();
  const label = t(p.pageType === 'proxy' ? 'scenarios.pageEditor.config.proxyTargetUrl' : p.pageType === 'external' ? 'scenarios.pageEditor.config.externalUrl' : 'scenarios.pageEditor.config.redirectUrl');
  return (
    <div className={p.twoCol ? 'grid gap-4 md:grid-cols-2' : 'space-y-4'}>
      <Field label={label} error={p.error}>
        <Input value={p.configUrl} disabled={p.disabled} onChange={e => p.onUrlChange(e.target.value)} placeholder="https://example.com" className="font-mono" />
      </Field>
      {p.pageType === 'external' && (
        <Field label={t('scenarios.pageEditor.config.sandbox')}>
          <Input value={p.configSandbox} disabled={p.disabled} onChange={e => p.onSandboxChange(e.target.value)} placeholder="allow-scripts allow-forms" className="font-mono" />
        </Field>
      )}
    </div>
  );
}

export function PageDelayFields(p: {
  seconds: string; message: string; disabled?: boolean; error?: string;
  onSecondsChange: (v: string) => void; onMessageChange: (v: string) => void;
}) {
  const { t } = useT();
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label={t('scenarios.pageEditor.config.delaySeconds')} error={p.error}>
        <Input type="number" min={1} max={3600} disabled={p.disabled} value={p.seconds} onChange={e => p.onSecondsChange(e.target.value)} />
      </Field>
      <Field label={t('scenarios.pageEditor.config.delayMessage')}>
        <Input disabled={p.disabled} value={p.message} onChange={e => p.onMessageChange(e.target.value)} placeholder={t('scenarios.pageEditor.config.delayMessagePlaceholder')} />
      </Field>
    </div>
  );
}

export function PageSubmitPolicyFields(p: {
  submitPolicy: string; maxSubmits: string; maxSubmitMessage?: string; showMaxSubmitMessage?: boolean;
  redactPasswords?: boolean; onRedactPasswordsChange?: (v: boolean) => void;
  disabled?: boolean; error?: string; onPolicyChange: (v: string) => void; onMaxSubmitsChange: (v: string) => void; onMaxSubmitMessageChange?: (v: string) => void;
}) {
  const { t } = useT();
  const selectField = (
    <Field label={t('scenarios.submitPolicy.label')} error={p.error}>
      <Select value={p.submitPolicy} disabled={p.disabled} onValueChange={p.onPolicyChange} options={selectOpts(t, SCENARIO_SUBMIT_POLICIES, SUBMIT_POLICY_KEY)} />
    </Field>
  );
  const maxField = (
    <Field label={t('scenarios.submitPolicy.maxSubmits')}>
      <Input type="number" min={1} max={50} disabled={p.disabled} value={p.maxSubmits} onChange={e => p.onMaxSubmitsChange(e.target.value)} />
    </Field>
  );
  const redactBox = p.onRedactPasswordsChange ? (
    <div className="flex items-start justify-between gap-4 rounded-xl border border-border bg-surface-muted/30 p-3.5">
      <div className="space-y-1">
        <div className="text-sm font-medium text-ink">{t('scenarios.pageEditor.redactPasswords')}</div>
        <p className="text-xs leading-relaxed text-ink-muted">{t('scenarios.pageEditor.redactPasswordsHint')}</p>
      </div>
      <Switch checked={Boolean(p.redactPasswords)} disabled={p.disabled} aria-label={t('scenarios.pageEditor.redactPasswords')} onCheckedChange={p.onRedactPasswordsChange} />
    </div>
  ) : null;
  if (!p.showMaxSubmitMessage) {
    return (
      <div className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2">{selectField}{p.submitPolicy === 'allow_retry' && maxField}</div>
        {redactBox}
      </div>
    );
  }
  return (
    <div className="space-y-4">
      {selectField}
      {p.submitPolicy === 'allow_retry' && (
        <div className="grid gap-3 sm:grid-cols-2">
          {maxField}
          <Field label={t('scenarios.submitPolicy.maxSubmitMsg')}>
            <Input disabled={p.disabled} value={p.maxSubmitMessage ?? ''} onChange={e => p.onMaxSubmitMessageChange?.(e.target.value)} placeholder={t('scenarios.submitPolicy.maxSubmitMsgPlaceholder')} />
          </Field>
        </div>
      )}
      {redactBox}
    </div>
  );
}

export function BoundRunningAlert({ sites, extraNames = [], action }: { sites: ReadonlyArray<{ id: string; name: string }>; extraNames?: string[]; action?: ReactNode }) {
  const { t } = useT();
  return (
    <Alert tone="warning" className="mb-4" title={t('scenarios.editor.boundRunningTitle')} action={action}>
      <div className="flex flex-wrap items-center gap-1.5">
        <span>{t('scenarios.editor.boundRunningPrefix')}</span>
        {sites.map(s => <Link key={s.id} to={`/sites/${s.id}`} className="font-medium underline underline-offset-2 hover:text-ink">{s.name}</Link>)}
        {extraNames.map(n => <span key={n} className="font-medium text-ink">{n}</span>)}
      </div>
    </Alert>
  );
}

export function CollapsibleSection({ open, onToggle, icon, title, badge, hint, children }: {
  open: boolean; onToggle: () => void; icon: ReactNode; title: string; badge?: ReactNode; hint: string; children: ReactNode;
}) {
  return (
    <div className="overflow-hidden rounded-xl border border-border bg-surface-muted/20">
      <button type="button" aria-expanded={open} onClick={onToggle} className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left transition-colors hover:bg-surface-hover/50">
        <div className="flex min-w-0 items-center gap-2.5">
          {icon}
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2"><span className="text-xs font-semibold text-ink">{title}</span>{badge}</div>
            <p className="mt-0.5 text-[11px] text-ink-muted">{hint}</p>
          </div>
        </div>
        <ChevronDown className={cn('h-4 w-4 shrink-0 text-ink-muted transition-transform duration-150', open && 'rotate-180')} aria-hidden />
      </button>
      {open && <div className="space-y-3.5 border-t border-border bg-surface p-4">{children}</div>}
    </div>
  );
}
