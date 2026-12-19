import * as Tabs from '@radix-ui/react-tabs';
import { FileText, Lock, Scale } from 'lucide-react';
import { Alert, Badge, Button, Modal } from '@/design-system';
import { useT } from '@/i18n';
import { APP_VERSION } from '@/version';
import { getLegalDocument, type LegalTab } from './legalContent';

const TABS: ReadonlyArray<{
  id: LegalTab;
  labelKey: 'legal.tabTerms' | 'legal.tabPrivacy' | 'legal.tabLicense';
  icon: typeof Scale;
}> = [
  { id: 'terms', labelKey: 'legal.tabTerms', icon: Scale },
  { id: 'privacy', labelKey: 'legal.tabPrivacy', icon: Lock },
  { id: 'license', labelKey: 'legal.tabLicense', icon: FileText },
];

export function LegalNoticeModal({
  open, onOpenChange, initialTab = 'terms',
}: { open: boolean; onOpenChange: (open: boolean) => void; initialTab?: LegalTab }) {
  const { t, locale } = useT();
  return (
    <Modal
      open={open} onOpenChange={onOpenChange} size="lg" expandable restoreFocus
      description={t('legal.modalDesc')}
      title={
        <div className="flex flex-wrap items-center gap-2">
          <span>{t('legal.modalTitle')}</span>
          <Badge size="sm" tone="neutral" className="font-mono">{APP_VERSION}</Badge>
        </div>
      }
      footer={<Button variant="secondary" size="sm" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>}
    >
      <Tabs.Root key={initialTab} defaultValue={initialTab} className="mx-auto max-w-[48rem] space-y-4">
        <Tabs.List
          aria-label={t('legal.modalTitle')}
          className="flex flex-wrap gap-1 rounded-lg border border-border bg-surface-muted/50 p-1"
        >
          {TABS.map(({ id, icon: Icon, labelKey }) => (
            <Tabs.Trigger
              key={id} value={id}
              className="inline-flex min-w-0 flex-auto items-center justify-center gap-1.5 rounded-md px-2 py-2 text-sm font-medium text-ink-secondary hover:text-ink data-[state=active]:bg-surface data-[state=active]:text-brand-ink data-[state=active]:shadow-xs data-[state=active]:ring-1 data-[state=active]:ring-border"
            >
              <Icon aria-hidden className="h-4 w-4 shrink-0" />
              {t(labelKey)}
            </Tabs.Trigger>
          ))}
        </Tabs.List>
        {TABS.map(({ id }) => {
          const doc = getLegalDocument(locale, id);
          return (
            <Tabs.Content key={id} value={id} className="space-y-4">
              <Alert tone={doc.bannerTone} title={doc.bannerTitle}>{doc.bannerBody}</Alert>
              <div className="divide-y divide-border">
                {doc.clauses.map(clause => (
                  <section key={clause.heading} className="py-4 first:pt-0 last:pb-0">
                    <h3 className="text-sm font-semibold text-ink">{clause.heading}</h3>
                    <p className="mt-1.5 text-sm leading-6 break-words text-ink-secondary">{clause.body}</p>
                  </section>
                ))}
              </div>
              <p className="border-t border-border pt-3 text-xs leading-relaxed text-ink-secondary">{doc.footnote}</p>
            </Tabs.Content>
          );
        })}
      </Tabs.Root>
    </Modal>
  );
}
