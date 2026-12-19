import { useNavigate } from 'react-router-dom';
import { Globe, MapPin, Monitor } from 'lucide-react';
import { Badge } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { CopyIconButton } from './campaignUi';

export interface SubmissionClientMetaData {
  ip?: string; country?: string; province?: string; city?: string; district?: string; isp?: string; location?: string; user_agent?: string;
}

const GEO_KEYS: ReadonlyArray<readonly [keyof SubmissionClientMetaData, TranslationKey]> = [
  ['country', 'settings.sec.geoipCountry'], ['province', 'settings.sec.geoipProvince'],
  ['city', 'settings.sec.geoipCity'], ['district', 'settings.sec.geoipDistrict'], ['isp', 'settings.sec.geoipIsp'],
];

export function SubmissionClientMeta({ meta, onNavigateSettings }: { meta: SubmissionClientMetaData; onNavigateSettings?: () => void }) {
  const { t } = useT();
  const navigate = useNavigate();
  const ip = meta.ip?.trim() ?? '';
  const ua = meta.user_agent?.trim() ?? '';
  const locationText = meta.location?.trim() ?? '';
  const geoChips = GEO_KEYS.flatMap(([k, tk]) => { const val = meta[k]; return val ? [{ label: t(tk), value: val }] : []; });
  if (!ip && !ua && geoChips.length === 0 && !locationText) return null;

  return (
    <div className="space-y-2 border-b border-border bg-surface-muted/20 px-3.5 py-2.5 text-xs">
      {ip && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted"><Globe className="h-3 w-3 shrink-0" />{t('campaign.detail.forms.ipLabel')}</span>
            <span className="font-mono text-xs font-medium text-ink tnum">{ip}</span>
          </div>
          <CopyIconButton value={ip} iconClass="h-3 w-3" />
        </div>
      )}
      {(geoChips.length > 0 || locationText || ip) && (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted"><MapPin className="h-3 w-3 shrink-0" />{t('campaign.detail.forms.locationLabel')}</span>
          {geoChips.length > 0 ? geoChips.map(c => (
            <Badge key={`${c.label}-${c.value}`} size="sm" tone="neutral">
              <span className="text-ink-muted">{c.label}:</span> <span className="font-medium text-ink">{c.value}</span>
            </Badge>
          )) : locationText ? (
            <Badge size="sm" tone="neutral">{locationText}</Badge>
          ) : (
            <span className="inline-flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
              <span>{t('campaign.detail.forms.geoipNotInstalledHint')}</span>
              <button type="button" onClick={() => { onNavigateSettings?.(); void navigate('/settings?tab=network'); }} className="font-medium text-brand-ink underline-offset-2 hover:underline">
                {t('campaign.detail.forms.goInstallGeoip')}
              </button>
            </span>
          )}
        </div>
      )}
      {ua && (
        <div className="flex items-start justify-between gap-2">
          <div className="min-w-0 flex-1">
            <div className="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted"><Monitor className="h-3 w-3 shrink-0" />{t('campaign.detail.forms.uaLabel')}</div>
            <div className="mt-0.5 font-mono text-[11px] leading-relaxed break-all text-ink-secondary">{ua}</div>
          </div>
          <CopyIconButton value={ua} iconClass="h-3 w-3" />
        </div>
      )}
    </div>
  );
}
