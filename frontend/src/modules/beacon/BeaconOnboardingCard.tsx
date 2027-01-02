import { Hammer, Plus, Radio, Server } from 'lucide-react';
import { Button, Card } from '@/design-system';
import { useT } from '@/i18n';
import type { ListenerPreset } from './ListenerFormModal';

interface BeaconOnboardingCardProps {
  showSteps?: boolean;
  onOpenCreate: (preset?: ListenerPreset) => void;
}

export function BeaconOnboardingCard({ showSteps = false, onOpenCreate }: BeaconOnboardingCardProps) {
  const { t } = useT();
  return (
    <Card>
      <div className={`flex flex-wrap items-center justify-between gap-3 px-5 ${showSteps ? 'border-b border-border py-4' : 'py-3.5'}`}>
        <div className="min-w-0">
          <h3 className="text-sm font-semibold text-ink">{t('beacon.onboardingTitle')}</h3>
          <p className="mt-0.5 text-xs text-ink-muted">{t('beacon.onboardingDesc')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="secondary" onClick={() => onOpenCreate({ name: 'HTTPS-443', port: 443 })}>
            <Radio className="h-3.5 w-3.5" />{t('beacon.quickPreset443')}
          </Button>
          <Button size="sm" variant="secondary" onClick={() => onOpenCreate({ name: 'Test-8443', port: 8443 })}>
            <Radio className="h-3.5 w-3.5" />{t('beacon.quickPreset8443')}
          </Button>
          <Button size="sm" variant="primary" onClick={() => onOpenCreate()}>
            <Plus className="h-3.5 w-3.5" />{t('beacon.newListener')}
          </Button>
        </div>
      </div>
      {showSteps && (
        <div className="grid gap-3 p-4 md:grid-cols-3">
          {[
            { num: '01', title: t('beacon.onboardingStep1Title'), desc: t('beacon.onboardingStep1Desc'), icon: Radio },
            { num: '02', title: t('beacon.onboardingStep2Title'), desc: t('beacon.onboardingStep2Desc'), icon: Hammer },
            { num: '03', title: t('beacon.onboardingStep3Title'), desc: t('beacon.onboardingStep3Desc'), icon: Server },
          ].map(step => {
            const Icon = step.icon;
            return (
              <div key={step.num} className="rounded-xl border border-border bg-surface-muted/25 p-3.5">
                <div className="flex items-center justify-between">
                  <span className="font-mono text-[11px] font-semibold text-brand-ink">{step.num}</span>
                  <Icon className="h-4 w-4 text-ink-muted" aria-hidden />
                </div>
                <p className="mt-2 text-xs font-semibold text-ink">{step.title}</p>
                <p className="mt-1 text-[11px] leading-relaxed text-ink-muted">{step.desc}</p>
              </div>
            );
          })}
        </div>
      )}
    </Card>
  );
}
