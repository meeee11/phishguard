import type { AgentProfileConfig, DeliveryProfileConfig } from '@/api/builder';

export type BuilderTab = 'build' | 'agents' | 'deliveries' | 'history' | 'payloads' | 'petools';

const VALID_BUILDER_TABS: ReadonlySet<string> = new Set([
  'build', 'agents', 'deliveries', 'history', 'payloads', 'petools',
]);

export function parseBuilderTab(raw: string | null): BuilderTab {
  return raw && VALID_BUILDER_TABS.has(raw) ? (raw as BuilderTab) : 'build';
}

export function prettyJson(v: unknown): string {
  try {
    return JSON.stringify(v, null, 2);
  } catch {
    return String(v);
  }
}

export function parseJsonOrRaw(raw: string | undefined): unknown {
  if (!raw) return {};
  try {
    return JSON.parse(raw);
  } catch {
    return raw;
  }
}

export const DEFAULT_AGENT_FALLBACK: AgentProfileConfig = {
  schema_version: 1,
  arch: 'x64',
  modules: [],
  actions: [],
  wire: {
    transport: 'https_post',
    method: 'POST',
    path: '/',
    content_type: 'application/json',
    body_format: 'json',
    layout: { records: '$records' },
  },
};

export const DEFAULT_DELIVERY_FALLBACK: DeliveryProfileConfig = {
  schema_version: 1,
  entry: 'exe',
  nodes: [{ id: 'exe', type: 'executable', filename: 'report.exe' }],
};
