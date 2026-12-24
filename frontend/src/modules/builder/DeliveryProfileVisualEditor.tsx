import { useMemo, useState } from 'react';
import {
  AlertTriangle, Archive, ChevronDown, ChevronUp, Cpu, Eye, FileCode, FileText,
  Folder, Link2, Lock, Plus, Star, Trash2,
} from 'lucide-react';
import {
  Alert, Badge, Button, DisclosurePanel, Field, Input, PasswordInput, Segmented, Select, Textarea,
} from '@/design-system';
import { useT } from '@/i18n';
import type { DeliveryProfileConfig } from '@/api/builder';
import type { Attachment } from '@/api/generated';

type DeliveryNode = DeliveryProfileConfig['nodes'][number];

function renderPreviewVars(raw: string, sampleLabel: string): string {
  return raw
    .replaceAll('{{target_label}}', sampleLabel || 'alice@example.test')
    .replaceAll('{{payload_id}}', '0123456789abcdef0123456789abcdef')
    .replaceAll('{{password}}', 'P@ssW0rdSample16')
    .replaceAll('{{date}}', new Date().toISOString().slice(0, 10))
    .replaceAll('{{timestamp}}', String(Math.floor(Date.now() / 1000)));
}

function previewTransform(filename: string, transform?: string): { stored: string; visual: string; isRlo: boolean } {
  const tr = (transform ?? '').trim();
  if (!tr || tr === 'none' || tr === 'plain') {
    return { stored: filename, visual: filename, isRlo: false };
  }
  if (tr === 'rlo' || tr.startsWith('rlo:')) {
    const extRaw = tr.includes(':') ? tr.slice(tr.indexOf(':') + 1).trim().replace(/^\./, '') : 'pdf';
    const displayExt = extRaw || 'pdf';
    const dotIdx = filename.lastIndexOf('.');
    const base = dotIdx > 0 ? filename.slice(0, dotIdx) : filename;
    const reversedDisplay = [...displayExt].reverse().join('');
    const stored = `${base}\u202e${reversedDisplay}.exe`;
    const tailReversed = [...`${reversedDisplay}.exe`].reverse().join('');
    const visual = `${base}${tailReversed}`;
    return { stored, visual, isRlo: true };
  }
  return { stored: filename, visual: filename, isRlo: false };
}

function nodeIcon(type: string) {
  switch (type) {
    case 'executable': return <Cpu className="h-3.5 w-3.5 text-brand" aria-hidden />;
    case 'document': return <FileText className="h-3.5 w-3.5 text-info" aria-hidden />;
    case 'shortcut': return <Link2 className="h-3.5 w-3.5 text-warning" aria-hidden />;
    default: return <FileCode className="h-3.5 w-3.5 text-ink-muted" aria-hidden />;
  }
}

interface DeliveryProfileVisualEditorProps {
  config: DeliveryProfileConfig;
  onChange: (next: DeliveryProfileConfig) => void;
  attachments: Attachment[];
}

export function DeliveryProfileVisualEditor({ config, onChange, attachments }: DeliveryProfileVisualEditorProps) {
  const { t } = useT();
  const [sampleLabel, setSampleLabel] = useState('alice@example.test');
  const [previewOpen, setPreviewOpen] = useState(true);
  const [containerOpen, setContainerOpen] = useState(true);
  const [nodesOpen, setNodesOpen] = useState(true);
  const allExpanded = previewOpen && containerOpen && nodesOpen;
  const toggleAll = () => {
    const next = !allExpanded;
    setPreviewOpen(next);
    setContainerOpen(next);
    setNodesOpen(next);
  };
  const nodes = useMemo(() => config.nodes ?? [], [config.nodes]);
  const container = config.container;
  const containerType = container?.type === 'zip' ? 'zip' : 'none';
  const entryId = config.entry || nodes[0]?.id || '';

  const patch = (partial: Partial<DeliveryProfileConfig>) => onChange({ ...config, ...partial });
  const patchContainer = (partial: Partial<NonNullable<DeliveryProfileConfig['container']>>) => {
    const next = { ...(container ?? { type: 'zip' }), ...partial };
    patch({ container: next.type === 'none' ? undefined : next });
  };

  const addNode = (type: 'executable' | 'document' | 'text' | 'shortcut') => {
    const baseId = type === 'executable' ? 'exe' : type === 'document' ? 'doc' : type === 'shortcut' ? 'lnk' : 'readme';
    const existing = new Set(nodes.map(n => n.id));
    let id = baseId;
    let i = 2;
    while (existing.has(id)) id = `${baseId}${i++}`;
    const targetCandidate = nodes.find(n => n.type === 'executable' || n.type === 'document')?.id ?? '';
    const created: DeliveryNode = {
      id,
      type,
      filename: type === 'executable' ? 'report.exe' : type === 'document' ? 'notice.pdf' : type === 'shortcut' ? 'notice.lnk' : 'README.txt',
      ...(type === 'text' ? { content: 'Password: {{password}}\nFor: {{target_label}}' } : {}),
      ...(type === 'shortcut' && targetCandidate ? { target: targetCandidate } : {}),
    };
    const nextNodes = [...nodes, created];
    const nextContainer = nextNodes.length > 1 && containerType === 'none'
      ? { type: 'zip', filename: '{{target_label}}-package.zip', compression: 'deflate', encryption: 'none', password_mode: 'none' }
      : container;
    patch({ nodes: nextNodes, entry: config.entry || id, container: nextContainer });
  };

  const updateNode = (idx: number, partial: Partial<DeliveryNode>) => {
    patch({ nodes: nodes.map((n, i) => (i === idx ? { ...n, ...partial } : n)) });
  };

  const removeNode = (idx: number) => {
    const removed = nodes[idx];
    const nextNodes = nodes.filter((_, i) => i !== idx);
    const nextEntry = removed?.id === config.entry ? (nextNodes[0]?.id ?? '') : config.entry;
    patch({ nodes: nextNodes, entry: nextEntry || undefined });
  };

  const linkTargets = useMemo(() => nodes.filter(n => n.type === 'executable' || n.type === 'document'), [nodes]);

  const transformOptions = useMemo(
    () => [
      { value: '', label: t('builder.delivery.transformNone') },
      { value: 'rlo:pdf', label: 'RLO → .pdf' },
      { value: 'rlo:docx', label: 'RLO → .docx' },
      { value: 'rlo:xlsx', label: 'RLO → .xlsx' },
      { value: 'rlo:txt', label: 'RLO → .txt' },
    ],
    [t],
  );

  const attachmentOptions = useMemo(
    () => [
      { value: '', label: t('builder.recipe.selectPlaceholder') },
      ...attachments.map(a => ({ value: a.id, label: a.name, description: a.id.slice(0, 12) })),
    ],
    [attachments, t],
  );

  const linkTargetOptions = useMemo(
    () => [
      { value: '', label: t('builder.recipe.selectPlaceholder') },
      ...linkTargets.map(lt => ({ value: lt.id, label: lt.id, description: lt.filename || lt.type })),
    ],
    [linkTargets, t],
  );

  const preview = useMemo(() => {
    const items = nodes.map(n => {
      const dir = renderPreviewVars(n.directory ?? '', sampleLabel).replaceAll('\\', '/').replace(/^\/+|\/+$/g, '');
      const rawName = renderPreviewVars(n.filename || `${n.id}.${n.type === 'shortcut' ? 'lnk' : 'bin'}`, sampleLabel);
      const tf = previewTransform(rawName, n.name_transform);
      const storedPath = dir ? `${dir}/${tf.stored}` : tf.stored;
      const visualPath = dir ? `${dir}/${tf.visual}` : tf.visual;
      return {
        node: n,
        dir,
        storedPath,
        visualPath,
        visualName: tf.visual,
        isRlo: tf.isRlo,
        isEntry: n.id === entryId,
      };
    });
    const zipName = containerType === 'zip'
      ? (renderPreviewVars(container?.filename || 'package.zip', sampleLabel).replace(/\.zip$/i, '') + '.zip')
      : '';
    return { items, zipName };
  }, [nodes, sampleLabel, entryId, containerType, container?.filename]);

  return (
    <div className="space-y-4">
      <div className="flex justify-end">
        <Button size="xs" variant="ghost" onClick={toggleAll}>
          {allExpanded ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
          {allExpanded ? t('builder.section.collapseAll') : t('builder.section.expandAll')}
        </Button>
      </div>

      {/* Collapsible Live Explorer-Style Delivery Tree & RLO Preview */}
      <DisclosurePanel
        open={previewOpen}
        onOpenChange={setPreviewOpen}
        icon={<Eye className="h-4 w-4 text-brand" />}
        title={t('builder.delivery.previewTitle')}
        summary={!previewOpen
          ? (containerType === 'zip' ? preview.zipName : (preview.items[0]?.visualName || t('builder.delivery.previewSubtitle')))
          : t('builder.delivery.previewSubtitle')}
        className="border-brand-border/60 bg-brand-soft/15"
        headerAction={(
          <label className="inline-flex items-center gap-1.5 text-xs text-ink-muted">
            <span className="hidden sm:inline">{t('builder.delivery.previewSampleLabel')}</span>
            <Input className="h-7 w-40 font-mono text-xs" value={sampleLabel} onChange={e => setSampleLabel(e.target.value)} />
          </label>
        )}
      >
        <div className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
          {containerType === 'zip' && (
            <div className="flex flex-wrap items-center gap-2 border-b border-border bg-surface-muted/45 px-3.5 py-2.5 font-mono text-xs text-ink">
              <Archive className="h-4 w-4 text-brand" aria-hidden />
              <span className="font-semibold">{preview.zipName}</span>
              <Badge size="sm" tone="neutral">{container?.compression || 'deflate'}</Badge>
              {container?.encryption === 'aes256' && (
                <Badge size="sm" tone="warning">
                  <Lock className="h-3 w-3" />AES-256 · {container.password_mode}
                </Badge>
              )}
            </div>
          )}

          <div className="divide-y divide-border/70 p-2">
            {preview.items.map((item, idx) => (
              <div key={`${item.node.id}-${idx}`} className="rounded-lg px-2.5 py-2 transition-colors hover:bg-surface-hover/40">
                <div className="flex flex-wrap items-center gap-2 font-mono text-xs">
                  {containerType === 'zip' && (
                    <span className="select-none text-ink-muted/60">
                      {idx === preview.items.length - 1 ? '└─' : '├─'}
                    </span>
                  )}
                  {item.dir && (
                    <span className="inline-flex items-center gap-1 text-ink-muted">
                      <Folder className="h-3.5 w-3.5" aria-hidden />{item.dir}/
                    </span>
                  )}
                  {nodeIcon(item.node.type)}
                  <span className="font-semibold text-ink">{item.visualName}</span>
                  {item.isEntry && <Badge size="sm" tone="brand">{t('builder.delivery.nodeIsEntry')}</Badge>}
                  {item.isRlo && (
                    <Badge size="sm" tone="warning">
                      <AlertTriangle className="h-3 w-3" />{t('builder.delivery.previewRloBadge')}
                    </Badge>
                  )}
                  {item.node.type === 'shortcut' && item.node.target && (
                    <span className="text-[11px] text-ink-muted">→ {item.node.target}</span>
                  )}
                </div>

                {item.isRlo && (
                  <div className="mt-2 grid gap-2 rounded-lg border border-warning-border/60 bg-warning-soft/25 p-2.5 text-[11px] sm:grid-cols-2">
                    <div className="space-y-0.5">
                      <div className="font-sans font-medium text-ink-secondary">{t('builder.delivery.previewRendered')}</div>
                      <div className="font-mono font-semibold text-brand-ink">{item.visualPath}</div>
                    </div>
                    <div className="space-y-0.5">
                      <div className="font-sans font-medium text-ink-secondary">{t('builder.delivery.previewLogical')}</div>
                      <div className="break-all font-mono text-ink-muted">{item.storedPath.replace('\u202e', '[U+202E]')}</div>
                    </div>
                  </div>
                )}
              </div>
            ))}
          </div>
        </div>
      </DisclosurePanel>

      {/* Section 1: Collapsible Container & Encryption */}
      <DisclosurePanel
        open={containerOpen}
        onOpenChange={setContainerOpen}
        icon={<Archive className="h-4 w-4 text-brand" />}
        title={t('builder.delivery.containerTitle')}
        summary={containerType === 'zip'
          ? `ZIP · ${container?.encryption === 'aes256' ? 'AES-256' : t('builder.delivery.pwNone')}`
          : t('builder.delivery.containerNone')}
        headerAction={(
          <Segmented<'none' | 'zip'>
            size="sm"
            ariaLabel={t('builder.delivery.containerType')}
            value={containerType}
            onChange={v => {
              if (v === 'none') patch({ container: undefined });
              else patchContainer({ type: 'zip', compression: container?.compression || 'deflate', encryption: container?.encryption || 'none', password_mode: container?.password_mode || 'none' });
            }}
            options={[
              { value: 'none', label: t('builder.delivery.containerNone') },
              { value: 'zip', label: t('builder.delivery.containerZip') },
            ]}
          />
        )}
        bodyClassName="space-y-4"
      >

        {containerType === 'zip' && (
          <div className="grid gap-3.5 sm:grid-cols-2">
            <Field label={t('builder.delivery.zipFilename')} className="sm:col-span-2">
              <Input
                className="font-mono text-xs"
                value={container?.filename ?? ''}
                placeholder="{{target_label}}-package.zip"
                onChange={e => patchContainer({ filename: e.target.value })}
              />
            </Field>
            <Field label={t('builder.delivery.compression')}>
              <Segmented<string>
                size="sm"
                ariaLabel={t('builder.delivery.compression')}
                value={container?.compression || 'deflate'}
                onChange={v => patchContainer({ compression: v })}
                options={[
                  { value: 'deflate', label: 'Deflate' },
                  { value: 'store', label: 'Store' },
                ]}
              />
            </Field>
            <Field label={t('builder.delivery.encryption')}>
              <Segmented<string>
                size="sm"
                ariaLabel={t('builder.delivery.encryption')}
                value={container?.encryption || 'none'}
                onChange={enc => patchContainer({
                  encryption: enc,
                  password_mode: enc === 'none' ? 'none' : (container?.password_mode === 'fixed' ? 'fixed' : 'per_target'),
                })}
                options={[
                  { value: 'none', label: t('builder.delivery.pwNone') },
                  { value: 'aes256', label: 'AES-256' },
                ]}
              />
            </Field>
            <Field label={t('builder.delivery.passwordMode')} className={container?.password_mode === 'fixed' ? undefined : 'sm:col-span-2'}>
              <Segmented<string>
                size="sm"
                ariaLabel={t('builder.delivery.passwordMode')}
                value={container?.password_mode || 'none'}
                onChange={pm => patchContainer({
                  password_mode: pm,
                  encryption: pm === 'none' ? 'none' : 'aes256',
                })}
                options={[
                  { value: 'none', label: t('builder.delivery.pwNone') },
                  { value: 'per_target', label: t('builder.delivery.pwPerTarget') },
                  { value: 'fixed', label: t('builder.delivery.pwFixed') },
                ]}
              />
            </Field>
            {container?.password_mode === 'fixed' && (
              <Field label={t('builder.delivery.fixedPassword')}>
                <PasswordInput
                  value={container.password ?? ''}
                  onChange={e => patchContainer({ password: e.target.value })}
                />
              </Field>
            )}
          </div>
        )}

        {containerType === 'none' && nodes.length > 1 && (
          <Alert tone="warning" title={t('builder.delivery.previewWarnMulti')} />
        )}
      </DisclosurePanel>

      {/* Section 2: Collapsible Delivery Tree Nodes */}
      <DisclosurePanel
        open={nodesOpen}
        onOpenChange={setNodesOpen}
        icon={<Folder className="h-4 w-4 text-info-ink" />}
        title={t('builder.delivery.nodesTitle', { count: nodes.length })}
        summary={nodes.map(n => n.filename || n.id).join(' · ')}
        headerAction={(
          <div className="flex flex-wrap items-center gap-1">
            {([
              ['executable', 'builder.delivery.nodeExecutable'],
              ['document', 'builder.delivery.nodeDocument'],
              ['text', 'builder.delivery.nodeText'],
              ['shortcut', 'builder.delivery.nodeShortcut'],
            ] as const).map(([typ, key]) => (
              <Button key={typ} size="xs" variant="secondary" onClick={() => { addNode(typ); setNodesOpen(true); }}>
                <Plus className="h-3 w-3" />{t(key)}
              </Button>
            ))}
          </div>
        )}
      >

        <div className="space-y-2.5">
          {nodes.map((node, idx) => {
            const isEntry = node.id === entryId;
            return (
              <div key={`${node.id}-${idx}`} className="space-y-3 rounded-xl border border-border bg-surface-muted/20 p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="flex h-7 w-7 items-center justify-center rounded-lg border border-border bg-surface" aria-hidden>
                      {nodeIcon(node.type)}
                    </span>
                    <Badge size="sm" tone="neutral">{node.type}</Badge>
                    {isEntry ? (
                      <Badge size="sm" tone="brand"><Star className="h-3 w-3" />{t('builder.delivery.nodeIsEntry')}</Badge>
                    ) : (
                      <Button size="xs" variant="ghost" onClick={() => patch({ entry: node.id })}>{t('builder.delivery.nodeEntry')}</Button>
                    )}
                  </div>
                  <Button
                    size="iconSm"
                    variant="ghost"
                    title={t('common.delete')}
                    aria-label={t('common.delete')}
                    onClick={() => removeNode(idx)}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-danger" />
                  </Button>
                </div>

                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t('builder.delivery.nodeFilename')}>
                    <Input className="font-mono text-xs" value={node.filename ?? ''} onChange={e => updateNode(idx, { filename: e.target.value })} />
                  </Field>
                  <Field label={t('builder.delivery.nodeTransform')}>
                    <Select
                      size="sm"
                      ariaLabel={t('builder.delivery.nodeTransform')}
                      value={node.name_transform ?? ''}
                      onValueChange={v => updateNode(idx, { name_transform: v || undefined })}
                      options={transformOptions}
                    />
                  </Field>
                </div>

                {node.type === 'document' && (
                  <Field label={t('builder.delivery.nodeAsset')}>
                    <Select
                      size="sm"
                      ariaLabel={t('builder.delivery.nodeAsset')}
                      value={node.asset_id ?? ''}
                      onValueChange={v => updateNode(idx, { asset_id: v })}
                      options={attachmentOptions}
                    />
                  </Field>
                )}

                {node.type === 'text' && (
                  <Field label={t('builder.delivery.nodeTextContent')}>
                    <Textarea rows={3} value={node.content ?? ''} onChange={e => updateNode(idx, { content: e.target.value })} />
                  </Field>
                )}

                {node.type === 'shortcut' && (
                  <Field label={t('builder.delivery.nodeTarget')}>
                    <Select
                      size="sm"
                      ariaLabel={t('builder.delivery.nodeTarget')}
                      value={node.target ?? ''}
                      onValueChange={v => updateNode(idx, { target: v })}
                      options={linkTargetOptions}
                    />
                  </Field>
                )}

                <DisclosurePanel
                  title={t('builder.delivery.nodeAdvanced')}
                  defaultOpen={Boolean(node.directory || node.arguments || node.working_dir || node.description)}
                  className="rounded-lg bg-surface"
                >
                  <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('builder.delivery.nodeId')}>
                      <Input className="font-mono text-xs" value={node.id} onChange={e => updateNode(idx, { id: e.target.value })} />
                    </Field>
                    <Field label={t('builder.delivery.nodeDir')}>
                      <Input className="font-mono text-xs" value={node.directory ?? ''} placeholder="docs" onChange={e => updateNode(idx, { directory: e.target.value || undefined })} />
                    </Field>
                    {node.type === 'shortcut' && (
                      <>
                        <Field label={t('builder.delivery.nodeArgs')}>
                          <Input className="font-mono text-xs" value={node.arguments ?? ''} onChange={e => updateNode(idx, { arguments: e.target.value || undefined })} />
                        </Field>
                        <Field label={t('builder.delivery.nodeWorkDir')}>
                          <Input className="font-mono text-xs" value={node.working_dir ?? ''} onChange={e => updateNode(idx, { working_dir: e.target.value || undefined })} />
                        </Field>
                        <Field label={t('builder.delivery.nodeDesc')} className="sm:col-span-2">
                          <Input value={node.description ?? ''} onChange={e => updateNode(idx, { description: e.target.value || undefined })} />
                        </Field>
                      </>
                    )}
                  </div>
                </DisclosurePanel>
              </div>
            );
          })}
        </div>
      </DisclosurePanel>
    </div>
  );
}
