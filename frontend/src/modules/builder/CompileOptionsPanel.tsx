import { Checkbox, Field, Select, Textarea } from '@/design-system';
import type { CompileOptionsConfig } from '@/api/builder';
import { useT } from '@/i18n';
import { COMPILE_PRESETS } from './workspaceShared';

interface CompileOptionsFormProps {
  value?: CompileOptionsConfig;
  onChange: (next?: CompileOptionsConfig) => void;
}

const PRESET_FLAG_LABEL: Record<string, string> = {
  'fno-exceptions': '-fno-exceptions',
  'fno-rtti': '-fno-rtti',
  'static-libgcc': '-static-libgcc',
  'static-libstdc++': '-static-libstdc++',
  'fvisibility-hidden': '-fvisibility=hidden',
  'ffunction-sections': '-ffunction-sections',
  'fdata-sections': '-fdata-sections',
};

function linesFromList(items?: string[]): string {
  return (items ?? []).join('\n');
}
function listFromLines(text: string): string[] | undefined {
  const arr = text.split(/[\r\n,]+/).map(s => s.trim()).filter(Boolean);
  return arr.length ? arr : undefined;
}

export function CompileOptionsForm({ value, onChange }: CompileOptionsFormProps) {
  const { t } = useT();
  const std = value?.std || 'c++17';
  const optimization = value?.optimization || 'O2';
  const subsystem = value?.subsystem || 'windows';

  const update = (patch: Partial<CompileOptionsConfig>) => {
    onChange({ ...value, ...patch });
  };

  const togglePreset = (key: string, checked: boolean) => {
    const prev = value?.flags_preset ?? [];
    const next = checked ? Array.from(new Set([...prev, key])) : prev.filter(k => k !== key);
    update({ flags_preset: next.length ? next : undefined });
  };

  return (
    <div className="space-y-3 text-xs">
      <p className="rounded-lg bg-surface-muted/40 px-3 py-2 text-[11px] leading-relaxed text-ink-muted">{t('builder.compile.hint')}</p>
      <div className="grid gap-3 sm:grid-cols-3">
        <Field label={t('builder.compile.std')}>
          <Select
            size="sm"
            value={std}
            ariaLabel={t('builder.compile.std')}
            onValueChange={v => update({ std: v })}
            options={['c++17', 'gnu++17', 'c++20', 'gnu++20'].map(v => ({ value: v, label: `-std=${v}` }))}
          />
        </Field>
        <Field label={t('builder.compile.optimization')}>
          <Select
            size="sm"
            value={optimization}
            ariaLabel={t('builder.compile.optimization')}
            onValueChange={v => update({ optimization: v })}
            options={['O0', 'O1', 'O2', 'O3', 'Os'].map(v => ({ value: v, label: `-${v}` }))}
          />
        </Field>
        <Field label={t('builder.compile.subsystem')}>
          <Select
            size="sm"
            value={subsystem}
            ariaLabel={t('builder.compile.subsystem')}
            onValueChange={v => update({ subsystem: v })}
            options={[
              { value: 'windows', label: t('builder.compile.subsystemWindows') },
              { value: 'console', label: t('builder.compile.subsystemConsole') },
            ]}
          />
        </Field>
      </div>

      <div className="grid gap-3 sm:grid-cols-3">
        <Field label={t('builder.compile.defines')}>
          <Textarea
            rows={4}
            className="font-mono text-xs"
            placeholder={'WS_MODE=1\nDEBUG_FLAG'}
            value={linesFromList(value?.defines)}
            onChange={e => update({ defines: listFromLines(e.target.value) })}
          />
        </Field>
        <Field label={t('builder.compile.includeDirs')}>
          <Textarea
            rows={4}
            className="font-mono text-xs"
            placeholder={'include\nthird_party/inc'}
            value={linesFromList(value?.include_dirs)}
            onChange={e => update({ include_dirs: listFromLines(e.target.value) })}
          />
        </Field>
        <Field label={t('builder.compile.libraries')}>
          <Textarea
            rows={4}
            className="font-mono text-xs"
            placeholder={'crypt32, winmm'}
            value={(value?.libraries ?? []).join(', ')}
            onChange={e => update({ libraries: listFromLines(e.target.value) })}
          />
        </Field>
      </div>

      <div className="space-y-1.5">
        <div className="font-semibold text-ink-secondary">{t('builder.compile.presets')}</div>
        <div className="flex flex-wrap gap-x-4 gap-y-2 rounded-lg border border-border bg-surface p-2.5">
          {COMPILE_PRESETS.map(key => (
            <Checkbox
              key={key}
              checked={(value?.flags_preset ?? []).includes(key)}
              onCheckedChange={checked => togglePreset(key, checked)}
              label={<span className="font-mono text-[11px]">{PRESET_FLAG_LABEL[key] ?? key}</span>}
              aria-label={PRESET_FLAG_LABEL[key] ?? key}
            />
          ))}
        </div>
        <p className="text-[11px] text-ink-muted">{t('builder.compile.archivesNote')}</p>
      </div>
    </div>
  );
}
