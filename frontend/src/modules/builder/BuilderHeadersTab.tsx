import { useMemo, useState } from 'react';
import {
  BookOpen, Code2, FileCode2, Lock, PanelLeftClose, PanelLeftOpen, Plus, Save, Search, Trash2,
} from 'lucide-react';
import {
  Alert, Badge, Button, Card, CardContent, CardHeader, CardTitle, CodeEditor,
  CopyButton, DisclosurePanel, Field, Input,
} from '@/design-system';
import type { RuntimeHeader } from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import {
  DEFAULT_CUSTOM_HEADER_SKELETON, parseHeaderSymbols, type HeaderSymbolKind,
} from './builderShared';

interface BuilderHeadersTabProps {
  builtinHeaders: RuntimeHeader[];
  customHeaders: RuntimeHeader[];
  selectedName: string;
  isBuiltinView: boolean;
  isNew: boolean;
  name: string;
  desc: string;
  content: string;
  dirty: boolean;
  busy: string;
  onSelectHeader: (name: string, builtin: boolean) => void;
  onNewHeader: () => void;
  onNameChange: (v: string) => void;
  onDescChange: (v: string) => void;
  onContentChange: (v: string) => void;
  onSave: () => void;
  onDelete: () => void;
}

const BUILTIN_DESC_KEYS = {
  'agent_runtime.h': 'builder.headers.builtinDesc.agent_runtime.h',
  'agent_win.h': 'builder.headers.builtinDesc.agent_win.h',
  'agent_crypto.h': 'builder.headers.builtinDesc.agent_crypto.h',
  'agent_json.h': 'builder.headers.builtinDesc.agent_json.h',
  'agent_pdf.h': 'builder.headers.builtinDesc.agent_pdf.h',
} as const;

const SYMBOL_KIND_BADGE: Record<HeaderSymbolKind, { label: string; tone: 'brand' | 'info' | 'warning' | 'neutral' }> = {
  function: { label: 'fn', tone: 'brand' },
  struct: { label: 'struct', tone: 'info' },
  enum: { label: 'enum', tone: 'warning' },
  var: { label: 'var', tone: 'neutral' },
};

export function BuilderHeadersTab({
  builtinHeaders, customHeaders, selectedName, isBuiltinView, isNew,
  name, desc, content, dirty, busy,
  onSelectHeader, onNewHeader, onNameChange, onDescChange, onContentChange, onSave, onDelete,
}: BuilderHeadersTabProps) {
  const { t } = useT();
  const [search, setSearch] = useState('');
  const [railCollapsed, setRailCollapsed] = useState(false);
  const [symbolQuery, setSymbolQuery] = useState('');
  const [symbolKind, setSymbolKind] = useState<'all' | HeaderSymbolKind>('all');

  const localizedHeaderDesc = (hdr: RuntimeHeader): string => {
    if (hdr.builtin) {
      const key = BUILTIN_DESC_KEYS[hdr.name as keyof typeof BUILTIN_DESC_KEYS];
      if (key) return t(key);
    }
    return hdr.description;
  };

  const filteredBuiltin = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return builtinHeaders;
    return builtinHeaders.filter(h =>
      h.name.toLowerCase().includes(q)
      || localizedHeaderDesc(h).toLowerCase().includes(q),
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [builtinHeaders, search, t]);

  const filteredCustom = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return customHeaders;
    return customHeaders.filter(h =>
      h.name.toLowerCase().includes(q)
      || h.description.toLowerCase().includes(q),
    );
  }, [customHeaders, search]);

  const symbols = useMemo(() => parseHeaderSymbols(content), [content]);
  const filteredSymbols = useMemo(() => {
    const q = symbolQuery.trim().toLowerCase();
    return symbols.filter(sym => {
      if (symbolKind !== 'all' && sym.kind !== symbolKind) return false;
      if (!q) return true;
      return sym.name.toLowerCase().includes(q) || sym.signature.toLowerCase().includes(q);
    });
  }, [symbols, symbolQuery, symbolKind]);

  const lineCount = content ? content.split(/\r?\n/).length : 0;
  const byteSize = new TextEncoder().encode(content).length;
  const displayTitle = isBuiltinView
    ? selectedName
    : (name.trim() || t('builder.headers.newTitle'));
  const includeTarget = isBuiltinView ? selectedName : name.trim();
  const activeBuiltin = isBuiltinView ? builtinHeaders.find(h => h.name === selectedName) : undefined;

  return (
    <div className={cn('grid items-start gap-5', railCollapsed ? 'grid-cols-1' : 'lg:grid-cols-[272px_minmax(0,1fr)]')}>
      {!railCollapsed && (
        <Card className="lg:sticky lg:top-6">
          <CardHeader className="px-3.5 py-3">
            <CardTitle>{t('builder.headers.title')}</CardTitle>
            <div className="flex items-center gap-1">
              <Button size="xs" variant="secondary" onClick={onNewHeader}>
                <Plus className="h-3 w-3" />
                {t('builder.profile.new')}
              </Button>
              <Button
                size="iconSm"
                variant="ghost"
                title={t('builder.sidebar.collapse')}
                aria-label={t('builder.sidebar.collapse')}
                onClick={() => setRailCollapsed(true)}
              >
                <PanelLeftClose className="h-3.5 w-3.5" />
              </Button>
            </div>
          </CardHeader>

          <CardContent className="space-y-4 px-3 py-3">
            <Input
              value={search}
              onChange={e => setSearch(e.target.value)}
              placeholder={t('builder.headers.searchPh')}
              className="h-8 text-xs"
            />

            <div className="space-y-1.5">
              <div className="px-1 text-[11px] font-semibold text-ink-muted">{t('builder.headers.builtinGroup')}</div>
              {filteredBuiltin.map(item => {
                const active = isBuiltinView && selectedName === item.name;
                const lines = item.content ? item.content.split(/\r?\n/).length : 0;
                return (
                  <button
                    key={item.name}
                    type="button"
                    onClick={() => onSelectHeader(item.name, true)}
                    className={cn(
                      'w-full rounded-lg border px-3 py-2 text-left transition-colors',
                      active
                        ? 'border-brand-border bg-brand-soft/35'
                        : 'border-transparent bg-surface-muted/30 hover:border-border hover:bg-surface-hover/70',
                    )}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate font-mono text-xs font-semibold text-ink">{item.name}</span>
                      <Badge size="sm" tone="neutral">{t('builder.v4.builtinTag')}</Badge>
                    </div>
                    <p className="mt-0.5 line-clamp-2 text-[11px] text-ink-muted">{localizedHeaderDesc(item)}</p>
                    <div className="mt-1 text-[10px] text-ink-faint">{t('builder.v4.cppLines', { count: lines })}</div>
                  </button>
                );
              })}
            </div>

            <div className="space-y-1.5 border-t border-border pt-3">
              <div className="px-1 text-[11px] font-semibold text-ink-muted">{t('builder.headers.customGroup')}</div>
              {filteredCustom.length === 0 ? (
                <p className="px-2 py-4 text-center text-xs text-ink-muted">{t('builder.headers.customEmpty')}</p>
              ) : (
                <div className="max-h-[42vh] space-y-1.5 overflow-y-auto pr-0.5">
                  {filteredCustom.map(item => {
                    const active = !isBuiltinView && !isNew && selectedName === item.name;
                    const lines = item.content ? item.content.split(/\r?\n/).length : 0;
                    return (
                      <button
                        key={item.name}
                        type="button"
                        onClick={() => onSelectHeader(item.name, false)}
                        className={cn(
                          'w-full rounded-lg border px-3 py-2 text-left transition-colors',
                          active
                            ? 'border-brand-border bg-brand-soft/35'
                            : 'border-transparent bg-surface-muted/30 hover:border-border hover:bg-surface-hover/70',
                        )}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate font-mono text-xs font-semibold text-ink">{item.name}</span>
                          <Badge size="sm" tone={active ? 'brand' : 'info'}>{t('builder.headers.customTag')}</Badge>
                        </div>
                        {item.description && (
                          <p className="mt-0.5 truncate text-[11px] text-ink-muted">{item.description}</p>
                        )}
                        <div className="mt-1 text-[10px] text-ink-faint">{t('builder.v4.cppLines', { count: lines })}</div>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader className="flex-wrap gap-2">
          <div className="flex flex-wrap items-center gap-2">
            {railCollapsed && (
              <Button
                size="iconSm"
                variant="ghost"
                title={t('builder.sidebar.expand')}
                aria-label={t('builder.sidebar.expand')}
                onClick={() => setRailCollapsed(false)}
              >
                <PanelLeftOpen className="h-3.5 w-3.5" />
              </Button>
            )}
            <CardTitle className={includeTarget ? 'font-mono' : undefined}>{displayTitle}</CardTitle>
            {isBuiltinView ? (
              <Badge size="sm" tone="neutral">
                <Lock className="h-2.5 w-2.5" aria-hidden />
                {t('builder.v4.builtinTag')}
              </Badge>
            ) : isNew ? (
              <Badge size="sm" tone="neutral">{t('builder.v4.unsaved')}</Badge>
            ) : (
              <Badge size="sm" tone="info">{t('builder.headers.customTag')}</Badge>
            )}
            {!isBuiltinView && dirty && <Badge size="sm" tone="warning">{t('builder.v4.dirtyBadge')}</Badge>}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {includeTarget && (
              <CopyButton
                text={`#include "${includeTarget}"`}
                label={t('builder.headers.copyInclude')}
                variant="secondary"
                size="xs"
              />
            )}
            {isBuiltinView ? (
              <Button size="xs" variant="primary" onClick={onNewHeader}>
                <Plus className="h-3 w-3" />
                {t('builder.headers.newAction')}
              </Button>
            ) : (
              <>
                <Button
                  size="iconSm"
                  variant="ghost"
                  disabled={isNew || !selectedName || busy === `del-header:${selectedName}`}
                  title={t('common.delete')}
                  aria-label={t('common.delete')}
                  onClick={onDelete}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
                <Button size="xs" variant="primary" loading={busy === 'save-header'} onClick={onSave}>
                  <Save className="h-3 w-3" />
                  {t('builder.headers.save')}
                </Button>
              </>
            )}
          </div>
        </CardHeader>

        <CardContent className="space-y-4">
          {isBuiltinView ? (
            <Alert tone="info" title={activeBuiltin ? localizedHeaderDesc(activeBuiltin) : undefined}>
              {t('builder.headers.builtinReadonlyHint')}
            </Alert>
          ) : (
            <div className="grid gap-3 sm:grid-cols-2">
              <Field
                label={t('builder.headers.name')}
                hint={t('builder.headers.nameHint')}
                required
              >
                <Input
                  value={name}
                  disabled={!isNew}
                  onChange={e => onNameChange(e.target.value)}
                  placeholder={t('builder.headers.namePh')}
                  className="font-mono text-xs"
                />
              </Field>
              <Field label={t('builder.headers.desc')}>
                <Input
                  value={desc}
                  onChange={e => onDescChange(e.target.value)}
                  placeholder={t('builder.headers.descPh')}
                />
              </Field>
            </div>
          )}

          <DisclosurePanel
            key={isBuiltinView ? 'builtin' : 'custom'}
            title={t('builder.headers.symbolsTitle')}
            summary={t('builder.headers.symbolsSummary', { count: symbols.length })}
            icon={<BookOpen className="h-3.5 w-3.5" />}
            badge={<Badge size="sm" tone="neutral">{symbols.length}</Badge>}
            defaultOpen={isBuiltinView}
          >
            <div className="space-y-2.5">
              <div className="flex flex-wrap items-center gap-2">
                <div className="relative min-w-[200px] flex-1">
                  <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" aria-hidden />
                  <Input
                    value={symbolQuery}
                    onChange={e => setSymbolQuery(e.target.value)}
                    placeholder={t('builder.headers.symbolsSearchPh')}
                    className="h-8 pl-8 text-xs"
                  />
                </div>
                <div className="flex flex-wrap items-center gap-1">
                  {([
                    ['all', t('builder.headers.kindAll')],
                    ['function', t('builder.headers.kindFunction')],
                    ['struct', t('builder.headers.kindStruct')],
                    ['enum', t('builder.headers.kindEnum')],
                    ['var', t('builder.headers.kindVar')],
                  ] as const).map(([k, label]) => (
                    <Button
                      key={k}
                      size="xs"
                      variant={symbolKind === k ? 'primary' : 'secondary'}
                      onClick={() => setSymbolKind(k)}
                    >
                      {label}
                    </Button>
                  ))}
                </div>
              </div>

              {filteredSymbols.length === 0 ? (
                <p className="py-4 text-center text-xs text-ink-muted">{t('builder.headers.symbolsEmpty')}</p>
              ) : (
                <div className="max-h-64 divide-y divide-border overflow-y-auto rounded-lg border border-border bg-surface">
                  {filteredSymbols.map(sym => {
                    const meta = SYMBOL_KIND_BADGE[sym.kind];
                    return (
                      <div
                        key={`${sym.line}:${sym.qualifiedName}`}
                        className="flex items-center justify-between gap-2 px-3 py-1.5 text-xs hover:bg-surface-hover/50"
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <Badge size="sm" tone={meta.tone} className="w-12 shrink-0 justify-center font-mono">
                            {meta.label}
                          </Badge>
                          <code className="truncate font-mono text-[11px] text-ink" title={sym.signature}>
                            {sym.signature}
                          </code>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <span className="font-mono text-[10px] text-ink-faint">L{sym.line}</span>
                          <CopyButton text={sym.copyText} className="h-6 w-6" tooltip={sym.copyText} />
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </DisclosurePanel>

          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-ink">
                  <Code2 className="h-3.5 w-3.5 text-brand" aria-hidden />
                  {t('builder.headers.sourceTitle')}
                </span>
                <Badge size="sm" tone="neutral">{t('builder.v4.cppLines', { count: lineCount })}</Badge>
                <Badge size="sm" tone="neutral">{byteSize} B</Badge>
              </div>
              <div className="flex items-center gap-1.5">
                {!isBuiltinView && (
                  <Button
                    size="xs"
                    variant="secondary"
                    onClick={() => onContentChange(DEFAULT_CUSTOM_HEADER_SKELETON)}
                  >
                    <FileCode2 className="h-3 w-3" />
                    {t('builder.headers.loadSkeleton')}
                  </Button>
                )}
                {content && <CopyButton text={content} className="h-7 w-7" />}
              </div>
            </div>

            <CodeEditor
              language="cpp"
              height="460px"
              readOnly={isBuiltinView}
              value={content}
              onChange={v => { if (!isBuiltinView) onContentChange(v); }}
              aria-label={t('builder.headers.sourceTitle')}
            />
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
