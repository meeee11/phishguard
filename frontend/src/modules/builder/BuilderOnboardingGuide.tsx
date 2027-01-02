import { ArrowRight, CheckCircle2, Wand2, X } from 'lucide-react';
import { Badge, Button, Card } from '@/design-system';
import { useT } from '@/i18n';

interface BuilderOnboardingGuideProps {
  behaviorCount: number;
  packagingCount: number;
  recipeCount: number;
  listenerCount: number;
  endpointReady: boolean;
  busy: string;
  onQuickInit: () => void;
  onHide: () => void;
  onGoBehavior: () => void;
  onGoPackaging: () => void;
  onGoBuildOrListener: () => void;
}

export function BuilderOnboardingGuide({
  behaviorCount, packagingCount, recipeCount, listenerCount,
  endpointReady, busy,
  onQuickInit, onHide, onGoBehavior, onGoPackaging, onGoBuildOrListener,
}: BuilderOnboardingGuideProps) {
  const { t } = useT();

  const steps = [
    {
      num: '01',
      title: t('builder.guide.step1Title'),
      desc: t('builder.guide.step1Desc'),
      done: behaviorCount > 0,
      statusText: behaviorCount > 0 ? t('builder.guide.stepCount', { count: behaviorCount }) : t('builder.guide.stepPending'),
      cta: t('builder.guide.goBehavior'),
      onClick: onGoBehavior,
    },
    {
      num: '02',
      title: t('builder.guide.step2Title'),
      desc: t('builder.guide.step2Desc'),
      done: packagingCount > 0,
      statusText: packagingCount > 0 ? t('builder.guide.stepCount', { count: packagingCount }) : t('builder.guide.stepPending'),
      cta: t('builder.guide.goPackaging'),
      onClick: onGoPackaging,
    },
    {
      num: '03',
      title: t('builder.guide.step3Title'),
      desc: t('builder.guide.step3Desc'),
      done: recipeCount > 0 && endpointReady,
      statusText: recipeCount > 0 && endpointReady ? t('builder.statusReady') : t('builder.guide.stepPending'),
      cta: listenerCount === 0 ? t('builder.guide.goListener') : t('builder.tab.build'),
      onClick: onGoBuildOrListener,
    },
  ] as const;

  return (
    <Card className="mb-5">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-3.5">
        <div className="min-w-0">
          <h3 className="text-sm font-semibold text-ink">{t('builder.guide.title')}</h3>
          <p className="mt-0.5 text-xs text-ink-muted">{t('builder.guide.subtitle')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            variant="primary"
            loading={busy === 'quick-init'}
            onClick={onQuickInit}
          >
            <Wand2 className="h-3.5 w-3.5" />
            {t('builder.guide.quickInit')}
          </Button>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('builder.guide.hide')}
            onClick={onHide}
          >
            <X className="h-3.5 w-3.5" />
            {t('builder.guide.hide')}
          </Button>
        </div>
      </div>
      <div className="grid gap-3 p-4 md:grid-cols-3">
        {steps.map(step => (
          <div key={step.num} className="flex flex-col justify-between gap-3 rounded-xl border border-border bg-surface-muted/25 p-3.5">
            <div>
              <div className="flex items-center justify-between gap-2">
                <span className="font-mono text-[11px] font-semibold text-brand-ink">{step.num}</span>
                <Badge size="sm" tone={step.done ? 'success' : 'neutral'}>
                  {step.done && <CheckCircle2 className="h-3 w-3" />}
                  {step.statusText}
                </Badge>
              </div>
              <p className="mt-2 text-xs font-semibold text-ink">{step.title}</p>
              <p className="mt-1 text-[11px] leading-relaxed text-ink-muted">{step.desc}</p>
            </div>
            <div>
              <Button size="xs" variant="secondary" onClick={step.onClick}>
                {step.cta}
                <ArrowRight className="h-3 w-3" />
              </Button>
            </div>
          </div>
        ))}
      </div>
    </Card>
  );
}
