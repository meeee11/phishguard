import { FileText, Plus, Trash2 } from 'lucide-react';
import {
  Badge, Button, Checkbox, DisclosurePanel, Field, Input, PasswordInput, Select, Textarea,
} from '@/design-system';
import type { CatalogResponse, DeliveryProfileConfig, PackagingProfileConfig } from '@/api/builder';
import { useT } from '@/i18n';
import { DEFAULT_PACKAGING_FALLBACK, sampleDeliveryPath } from './builderShared';

type VersionInfo = NonNullable<PackagingProfileConfig['metadata']['version_info']>;

interface PackagingEditorProps {
  value: PackagingProfileConfig;
  onChange: (next: PackagingProfileConfig) => void;
  catalog?: CatalogResponse;
  attachments: Array<{ id: string; name: string }>;
  schema?: unknown;
}

export function PackagingEditor({ value, onChange, catalog, attachments, schema }: PackagingEditorProps) {
  const { t } = useT();
  const cfg: PackagingProfileConfig = { ...DEFAULT_PACKAGING_FALLBACK, ...value };
  const delivery: DeliveryProfileConfig = { ...DEFAULT_PACKAGING_FALLBACK.delivery, ...(cfg.delivery ?? {}) };
  const setMeta = (patch: Partial<PackagingProfileConfig['metadata']>) =>
    onChange({ ...cfg, metadata: { ...(cfg.metadata ?? {}), ...patch } });
  const versionInfo: VersionInfo = cfg.metadata?.version_info ?? {};
  const setVersionInfoField = (field: keyof VersionInfo, val: string) => {
    const next: VersionInfo = { ...versionInfo, [field]: val };
    const cleaned = Object.fromEntries(
      Object.entries(next).filter(([, v]) => typeof v === 'string' && v.trim() !== ''),
    ) as VersionInfo;
    setMeta({ version_info: Object.keys(cleaned).length > 0 ? cleaned : undefined });
  };
  const versionInfoCount = Object.values(versionInfo).filter(v => typeof v === 'string' && v.trim() !== '').length;
  const setDelivery = (patch: Partial<DeliveryProfileConfig>) =>
    onChange({ ...cfg, delivery: { ...delivery, ...patch } });
  const nodes = delivery.nodes ?? [];
  const setNodes = (next: DeliveryProfileConfig['nodes']) => setDelivery({ nodes: next });
  const nodeTypes = catalog?.delivery_node_types ?? ['executable', 'document', 'text', 'shortcut'];
  const attachmentOptions = [
    { value: '', label: t('builder.agent.assetNone') },
    ...attachments.map(a => ({ value: a.id, label: `${a.name} (${a.id.slice(0, 8)})` })),
  ];
  const container = delivery.container;

  const addNode = () => {
    let n = 1;
    const used = new Set(nodes.map(x => x.id));
    while (used.has(`node${n}`)) n++;
    setNodes([...nodes, { id: `node${n}`, type: 'text', filename: `note${n}.txt`, content: '' }]);
  };
  const patchNode = (idx: number, patch: Partial<DeliveryProfileConfig['nodes'][number]>) => {
    const copy = [...nodes];
    copy[idx] = { ...copy[idx]!, ...patch };
    setNodes(copy);
  };
  const removeNode = (idx: number) => {
    const removed = nodes[idx];
    const remaining = nodes.filter((_, i) => i !== idx).map(n => (
      removed && n.type === 'shortcut' && n.target === removed.id ? { ...n, target: '' } : n
    ));
    const currentEntry = delivery.entry || '';
    const entryStillExists = remaining.some(n => n.id === currentEntry);
    setDelivery({
      nodes: remaining,
      entry: entryStillExists ? currentEntry : (remaining[0]?.id ?? ''),
    });
  };

  return (
    <div className="space-y-4">
      {typeof schema === 'object' && schema && (
        <Badge size="sm" tone="info">schema · Draft 2020-12</Badge>
      )}
      <section className="space-y-2.5">
        <h4 className="text-xs font-semibold text-ink">{t('builder.v4.metadata')}</h4>
        <div className="grid gap-3 rounded-xl border border-border bg-surface-muted/25 p-3 sm:grid-cols-2">
          <Field label={t('builder.agent.iconAsset')}>
            <Select
              size="sm"
              value={cfg.metadata?.icon_attachment_id ?? ''}
              onValueChange={v => setMeta({ icon_attachment_id: v })}
              options={attachmentOptions}
              allowEmpty
            />
          </Field>
          <Field label={t('builder.agent.resourcesAsset')}>
            <Select
              size="sm"
              value={cfg.metadata?.resources_attachment_id ?? ''}
              onValueChange={v => setMeta({ resources_attachment_id: v })}
              options={attachmentOptions}
              allowEmpty
            />
          </Field>
          <Field label={t('builder.agent.sigAsset')}>
            <Select
              size="sm"
              value={cfg.metadata?.signature_attachment_id ?? ''}
              onValueChange={v => setMeta({ signature_attachment_id: v })}
              options={attachmentOptions}
              allowEmpty
            />
          </Field>
          <label className="flex items-center gap-2 self-end pb-2 text-xs text-ink">
            <Checkbox
              checked={Boolean(cfg.metadata?.strip_manifest)}
              onCheckedChange={checked => setMeta({ strip_manifest: checked })}
            />
            {t('builder.agent.stripManifest')}
          </label>
        </div>
        <DisclosurePanel
          title={t('builder.v4.versionInfo')}
          summary={versionInfoCount > 0 ? t('builder.v4.versionInfoConfigured', { count: versionInfoCount }) : t('builder.v4.versionInfoSummary')}
          icon={<FileText className="h-3.5 w-3.5" />}
        >
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('builder.v4.viFileDescription')}>
              <Input value={versionInfo.file_description ?? ''} onChange={e => setVersionInfoField('file_description', e.target.value)} />
            </Field>
            <Field label={t('builder.v4.viProductName')}>
              <Input value={versionInfo.product_name ?? ''} onChange={e => setVersionInfoField('product_name', e.target.value)} />
            </Field>
            <Field label={t('builder.v4.viCompanyName')}>
              <Input value={versionInfo.company_name ?? ''} onChange={e => setVersionInfoField('company_name', e.target.value)} />
            </Field>
            <Field label={t('builder.v4.viOriginalFilename')}>
              <Input value={versionInfo.original_filename ?? ''} onChange={e => setVersionInfoField('original_filename', e.target.value)} />
            </Field>
            <Field label={t('builder.v4.viFileVersion')}>
              <Input value={versionInfo.file_version ?? ''} placeholder="1.0.0.0" onChange={e => setVersionInfoField('file_version', e.target.value)} />
            </Field>
            <Field label={t('builder.v4.viProductVersion')}>
              <Input value={versionInfo.product_version ?? ''} placeholder="1.0.0.0" onChange={e => setVersionInfoField('product_version', e.target.value)} />
            </Field>
          </div>
        </DisclosurePanel>
      </section>

      <section className="space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <h4 className="text-xs font-semibold text-ink">{t('builder.delivery.nodesTitle', { count: nodes.length })}</h4>
          <Button size="xs" variant="secondary" onClick={addNode}>
            <Plus className="h-3 w-3" />
            {t('builder.v4.addNode')}
          </Button>
        </div>
        {nodes.map((n, idx) => (
          <div key={idx} className="space-y-2.5 rounded-xl border border-border bg-surface-muted/25 p-3">
            <div className="flex flex-wrap items-end gap-2">
              <Field label={t('builder.delivery.nodeId')} className="w-28">
                <Input value={n.id} onChange={e => patchNode(idx, { id: e.target.value })} />
              </Field>
              <Field label={t('builder.v4.nodeType')} className="w-36">
                <Select
                  size="sm"
                  value={n.type}
                  onValueChange={type => patchNode(idx, { type })}
                  options={nodeTypes.map(x => ({ value: x, label: x }))}
                />
              </Field>
              <Field label={t('builder.delivery.nodeFilename')} className="min-w-44 flex-1">
                <Input value={n.filename ?? ''} onChange={e => patchNode(idx, { filename: e.target.value })} />
              </Field>
              <Field label={t('builder.delivery.nodeDir')} className="w-40">
                <Input value={n.directory ?? ''} onChange={e => patchNode(idx, { directory: e.target.value })} />
              </Field>
              <label className="flex items-center gap-1.5 pb-2 text-xs text-ink">
                <input
                  type="radio"
                  name="delivery-entry"
                  checked={(delivery.entry || nodes[0]?.id) === n.id}
                  onChange={() => setDelivery({ entry: n.id })}
                />
                {t('builder.delivery.nodeEntry')}
              </label>
              <Button size="iconSm" variant="ghost" title={t('common.delete')} aria-label={t('common.delete')} onClick={() => removeNode(idx)}>
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              {n.type === 'document' && (
                <Field label={t('builder.delivery.nodeAsset')}>
                  <Select
                    size="sm"
                    value={n.asset_id ?? ''}
                    onValueChange={v => patchNode(idx, { asset_id: v })}
                    options={attachmentOptions}
                    allowEmpty
                  />
                </Field>
              )}
              {n.type === 'text' && (
                <Field label={t('builder.delivery.nodeTextContent')} className="sm:col-span-2">
                  <Textarea rows={2} value={n.content ?? ''} onChange={e => patchNode(idx, { content: e.target.value })} />
                </Field>
              )}
              {n.type === 'shortcut' && (
                <>
                  <Field label={t('builder.delivery.nodeTarget')}>
                    <Select
                      size="sm"
                      value={n.target ?? ''}
                      onValueChange={v => patchNode(idx, { target: v })}
                      options={nodes.filter(x => x.type === 'executable' || x.type === 'document').map(x => ({ value: x.id, label: x.id }))}
                    />
                  </Field>
                  <Field label={t('builder.delivery.nodeArgs')}>
                    <Input value={n.arguments ?? ''} onChange={e => patchNode(idx, { arguments: e.target.value })} />
                  </Field>
                </>
              )}
              {(n.type === 'executable' || n.type === 'document') && (
                <Field label={t('builder.delivery.nodeTransform')}>
                  <Select
                    size="sm"
                    value={n.name_transform ?? ''}
                    onValueChange={v => patchNode(idx, { name_transform: v })}
                    options={[
                      { value: '', label: t('builder.delivery.transformNone') },
                      { value: 'rlo:pdf', label: 'rlo:pdf' },
                      { value: 'rlo:docx', label: 'rlo:docx' },
                    ]}
                  />
                </Field>
              )}
            </div>
          </div>
        ))}
      </section>

      <section className="space-y-2.5">
        <h4 className="text-xs font-semibold text-ink">{t('builder.delivery.containerTitle')}</h4>
        <div className="grid gap-3 rounded-xl border border-border bg-surface-muted/25 p-3 sm:grid-cols-2">
          <Field label={t('builder.delivery.containerType')}>
            <Select
              size="sm"
              value={container?.type || 'none'}
              onValueChange={v => setDelivery({
                container: v === 'none' ? { type: 'none' } : { ...(container ?? {}), type: v },
              })}
              options={[
                { value: 'none', label: t('builder.delivery.containerNone') },
                { value: 'zip', label: t('builder.delivery.containerZip') },
              ]}
            />
          </Field>
          {container?.type === 'zip' && (
            <>
              <Field label={t('builder.delivery.zipFilename')}>
                <Input
                  value={container.filename ?? ''}
                  placeholder="{{target_label}}-bundle.zip"
                  onChange={e => setDelivery({ container: { ...container, filename: e.target.value } })}
                />
              </Field>
              <Field label={t('builder.delivery.encryption')}>
                <Select
                  size="sm"
                  value={container.encryption || 'none'}
                  onValueChange={v => setDelivery({
                    container: v === 'none'
                      ? { ...container, encryption: 'none', password_mode: 'none', password: '' }
                      : { ...container, encryption: v },
                  })}
                  options={[
                    { value: 'none', label: t('builder.delivery.pwNone') },
                    { value: 'aes256', label: 'aes256' },
                  ]}
                />
              </Field>
              <Field label={t('builder.delivery.passwordMode')}>
                <Select
                  size="sm"
                  value={container.password_mode || 'none'}
                  onValueChange={v => setDelivery({
                    container: v === 'fixed'
                      ? { ...container, password_mode: v }
                      : { ...container, password_mode: v, password: '' },
                  })}
                  options={[
                    { value: 'none', label: t('builder.delivery.pwNone') },
                    { value: 'fixed', label: t('builder.delivery.pwFixed') },
                    { value: 'per_target', label: t('builder.delivery.pwPerTarget') },
                  ]}
                />
              </Field>
              {container.password_mode === 'fixed' && (
                <Field label={t('builder.delivery.fixedPassword')}>
                  <PasswordInput
                    value={container.password ?? ''}
                    onChange={e => setDelivery({ container: { ...container, password: e.target.value } })}
                  />
                </Field>
              )}
            </>
          )}
        </div>
      </section>

      <section className="space-y-2 rounded-xl border border-border bg-surface-muted/25 p-3">
        <h4 className="text-xs font-semibold text-ink">{t('builder.delivery.previewTitle')}</h4>
        <div className="space-y-1 font-mono text-[11px] text-ink-secondary">
          {sampleDeliveryPath(nodes, 'alice@example.test', container?.password_mode === 'per_target' ? 'PER-TARGET' : (container?.password || '')).map((p, i) => (
            <div key={i} className={i === 0 ? 'text-brand-ink' : ''}>{p}</div>
          ))}
        </div>
      </section>
    </div>
  );
}
