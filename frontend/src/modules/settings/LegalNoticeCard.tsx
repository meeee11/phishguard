import { lazy, Suspense, useState } from 'react';
import { ChevronRight, FileText, Lock, Scale, ShieldCheck } from 'lucide-react';
import type { LegalTab } from '@/app/legalContent';
import { Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/design-system';
import { useT } from '@/i18n';

const LegalNoticeModal = lazy(() =>
  import('@/app/LegalNoticeModal').then(m => ({ default: m.LegalNoticeModal })),
);

const documents = [
  { id: 'terms', label: 'legal.tabTerms', icon: Scale },
  { id: 'privacy', label: 'legal.tabPrivacy', icon: Lock },
  { id: 'license', label: 'legal.licenseLink', icon: FileText },
] as const;

export function LegalNoticeCard() {
  const { t } = useT();
  const [doc, setDoc] = useState<LegalTab | null>(null);
  return (
    <Card>
      <CardHeader className="border-b-0 pb-3">
        <div className="min-w-0 space-y-1.5">
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle className="flex min-w-0 items-start gap-2">
              <ShieldCheck className="mt-0.5 size-4 shrink-0 text-brand-ink" aria-hidden />
              {t('legal.settingsCardTitle')}
            </CardTitle>
            <Badge size="sm" tone="neutral" className="font-mono">AGPL-3.0</Badge>
          </div>
          <CardDescription className="leading-relaxed">{t('legal.settingsCardDesc')}</CardDescription>
        </div>
      </CardHeader>
      <CardContent className="grid divide-y divide-border border-t border-border p-0">
        {documents.map(({ id, label, icon: Icon }) => (
          <Button
            key={id}
            variant="ghost"
            className="h-auto min-h-11 min-w-0 justify-start gap-2 rounded-none px-5 py-2 text-left text-[0.8125rem] whitespace-normal focus-visible:-outline-offset-2"
            aria-haspopup="dialog"
            onClick={() => setDoc(id)}
          >
            <Icon className="h-4 w-4 shrink-0 text-brand-ink" aria-hidden />
            <span className="min-w-0 flex-1">{t(label)}</span>
            <ChevronRight className="h-4 w-4 shrink-0 text-ink-muted" aria-hidden />
          </Button>
        ))}
      </CardContent>
      {doc && (
        <Suspense fallback={null}>
          <LegalNoticeModal open initialTab={doc} onOpenChange={open => { if (!open) setDoc(null); }} />
        </Suspense>
      )}
    </Card>
  );
}
