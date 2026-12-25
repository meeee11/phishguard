import { BookOpen, Code2, FileCode2 } from 'lucide-react';
import {
  Alert, Badge, Button, CodeEditor, CopyButton, DisclosurePanel,
} from '@/design-system';
import type { BehaviorProfileConfig } from '@/api/builder';
import { useT } from '@/i18n';
import { DEFAULT_CPP_SKELETON } from './builderShared';

interface BehaviorEditorProps {
  value: BehaviorProfileConfig;
  onChange: (next: BehaviorProfileConfig) => void;
}

export function BehaviorEditor({ value, onChange }: BehaviorEditorProps) {
  const { t } = useT();
  const isLegacyDeclarative = value.source_mode !== 'custom' && !(value.custom_source ?? '').trim();
  const source = value.custom_source ?? '';
  const lineCount = source ? source.split(/\r?\n/).length : 0;
  const byteSize = new TextEncoder().encode(source).length;

  const setSource = (nextSource: string) => {
    onChange({
      schema_version: 4,
      source_mode: 'custom',
      custom_source: nextSource,
      modules: [],
      actions: [],
      runtime: {},
    });
  };

  return (
    <div className="space-y-3">
      {isLegacyDeclarative && (
        <Alert tone="info" title={t('builder.v4.cppLegacyNotice')} />
      )}

      <div className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-ink">
              <Code2 className="h-3.5 w-3.5 text-brand" aria-hidden />
              {t('builder.v4.cppEditorTitle')}
            </span>
            <Badge size="sm" tone="neutral">{t('builder.v4.cppLines', { count: lineCount })}</Badge>
            <Badge size="sm" tone="neutral">{byteSize} B</Badge>
          </div>
          <div className="flex items-center gap-1.5">
            <Button
              size="xs"
              variant="secondary"
              onClick={() => setSource(DEFAULT_CPP_SKELETON)}
            >
              <FileCode2 className="h-3 w-3" />
              {t('builder.v4.cppLoadSkeleton')}
            </Button>
            {source && <CopyButton text={source} className="h-7 w-7" />}
          </div>
        </div>

        <p className="text-[11px] text-ink-muted">
          {t('builder.v4.cppCacheHint')}
        </p>

        <CodeEditor
          language="cpp"
          height="420px"
          value={source}
          onChange={setSource}
          aria-label={t('builder.v4.cppEditorTitle')}
        />
      </div>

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
          <div className="space-y-1">
            <div className="font-semibold text-ink">{t('builder.v4.cppGuideRuntimeTitle')}</div>
            <p>{t('builder.v4.cppGuideRuntimeDesc')}</p>
            <div className="grid gap-1.5 rounded-lg border border-border bg-surface-muted/30 p-2.5 font-mono text-[11px] text-ink">
              <div>agentrt::load_config() / agentrt::config()</div>
              <div>agentrt::Sink · agentrt::Record · agentrt::str_field / int_field / bool_field</div>
              <div>agentrt::send_events_frame(cfg.payload_id, agentrt::records_json(sink.records))</div>
              <div>agentrt::send_pending_artifacts(cfg.payload_id, sink)</div>
            </div>
          </div>
        </div>
      </DisclosurePanel>
    </div>
  );
}
