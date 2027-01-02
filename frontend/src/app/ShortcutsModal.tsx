import { Button, Modal } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';

const CHORD_ROWS: ReadonlyArray<readonly [string, TranslationKey]> = [
  ['D', 'nav.dashboard'], ['C', 'nav.campaigns'], ['K', 'nav.kits'], ['T', 'nav.audience'],
  ['M', 'nav.templates'], ['F', 'nav.scenarios'], ['S', 'nav.sites'], ['E', 'nav.smtp'],
  ['B', 'nav.beacon'], ['X', 'nav.builder'], ['A', 'nav.audit'], [',', 'nav.settings'],
];

export function ShortcutsModal({ open, onOpenChange, isMac }: { open: boolean; onOpenChange: (open: boolean) => void; isMac: boolean }) {
  const { t } = useT();
  const rows: Array<{ keys: string[]; label: string }> = [
    { keys: [isMac ? '⌘' : 'Ctrl', 'K'], label: t('nav.quickSearch') },
    { keys: [isMac ? '⌘' : 'Ctrl', 'I'], label: t('ai.global.title') },
    { keys: [isMac ? '⌘' : 'Ctrl', 'S'], label: t('common.save') },
    { keys: ['?'], label: t('nav.shortcutsTitle') },
    { keys: ['N'], label: t('campaign.new') },
    ...CHORD_ROWS.map(([k, key]) => ({ keys: ['G', k], label: t(key) })),
  ];
  return (
    <Modal
      open={open} onOpenChange={onOpenChange} title={t('nav.shortcutsTitle')} description={t('nav.shortcutsDesc')} size="sm"
      footer={<Button variant="secondary" size="sm" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>}
    >
      <div className="space-y-3 text-xs">
        {rows.map(row => (
          <div key={row.keys.join('+')} className="flex items-center justify-between gap-2">
            <span className="text-ink-secondary">{row.label}</span>
            <span className="flex items-center gap-1">
              {row.keys.map(k => (
                <kbd key={k} className="rounded border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] font-medium text-ink">{k}</kbd>
              ))}
            </span>
          </div>
        ))}
      </div>
    </Modal>
  );
}
