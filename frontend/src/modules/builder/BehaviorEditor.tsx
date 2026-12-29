import { BookOpen } from 'lucide-react';
import { Button, DisclosurePanel } from '@/design-system';
import type { BehaviorProfileConfig, RuntimeHeader } from '@/api/builder';
import { useT } from '@/i18n';
import { BehaviorWorkspaceIde } from './BehaviorWorkspaceIde';

interface BehaviorEditorProps {
  value: BehaviorProfileConfig;
  onChange: (next: BehaviorProfileConfig) => void;
  builtinHeaders?: RuntimeHeader[];
  customHeaders?: RuntimeHeader[];
  onOpenHeaders?: (headerName?: string, builtin?: boolean) => void;
}

export function BehaviorEditor({
  value, onChange, builtinHeaders = [], customHeaders = [], onOpenHeaders,
}: BehaviorEditorProps) {
  const { t } = useT();

  return (
    <div className="space-y-3">
      <BehaviorWorkspaceIde
        value={value}
        onChange={onChange}
        onOpenHeaders={onOpenHeaders}
      />

      <DisclosurePanel
        title={t('builder.v4.cppGuideTitle')}
        summary={t('builder.v4.cppGuideSummary')}
        icon={<BookOpen className="h-3.5 w-3.5" />}
      >
        <div className="space-y-3 text-xs leading-relaxed text-ink-secondary">
          <div className="space-y-1">
            <div className="font-semibold text-ink">{t('builder.v4.cppGuideEntryTitle')}</div>
            <p>{t('builder.v4.cppGuideEntryDesc')}</p>
          </div>
          <div className="space-y-1">
            <div className="font-semibold text-ink">{t('builder.v4.cppGuideIncludeTitle')}</div>
            <p>{t('builder.v4.cppGuideIncludeDesc')}</p>
          </div>
          {(builtinHeaders.length > 0 || customHeaders.length > 0) && onOpenHeaders && (
            <div className="space-y-1.5">
              <div className="font-semibold text-ink">{t('builder.headers.guideHeadersTitle')}</div>
              <div className="flex flex-wrap gap-1.5">
                {builtinHeaders.map(h => (
                  <Button key={h.name} size="xs" variant="secondary" onClick={() => onOpenHeaders(h.name, true)} className="font-mono">
                    {h.name}
                  </Button>
                ))}
                {customHeaders.map(h => (
                  <Button
                    key={h.name}
                    size="xs"
                    variant="ghost"
                    onClick={() => onOpenHeaders(h.name, false)}
                    className="border border-brand-border/50 bg-brand-soft/25 font-mono text-brand-ink"
                  >
                    {h.name}
                  </Button>
                ))}
              </div>
            </div>
          )}
          <div className="space-y-1">
            <div className="font-semibold text-ink">{t('builder.v4.cppGuideRuntimeTitle')}</div>
            <p>{t('builder.v4.cppGuideRuntimeDesc')}</p>
            <div className="grid gap-1.5 rounded-lg border border-border bg-surface-muted/30 p-2.5 font-mono text-[11px] text-ink">
              <div>agentrt::load_config() / agentrt::config()</div>
              <div>agentrt::Sink · agentrt::Record · agentrt::str_field / int_field / bool_field</div>
              <div>agentrt::send_events_frame(cfg.payload_id, agentrt::records_json(sink.records))</div>
              <div>agentws::exists(path) · agentws::read(path, bytes) · agentws::drop_temp(path, out)</div>
              <div>#include "agent_pdf.h" → agentpdf::open_workspace / open_rcdata / open_relative</div>
            </div>
          </div>
        </div>
      </DisclosurePanel>
    </div>
  );
}
