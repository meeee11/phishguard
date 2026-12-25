import Ajv2020 from 'ajv/dist/2020';
import type { ValidateFunction } from 'ajv';
import type {
  BehaviorProfileConfig, PackagingProfileConfig, TransportProfileConfig,
} from '@/api/builder';

export type BuilderEditorMode = 'visual' | 'json';

export type BuilderTab =
  | 'build'
  | 'behavior'
  | 'packaging'
  | 'transport'
  | 'history'
  | 'payloads'
  | 'petools';

const VALID_BUILDER_TABS: ReadonlySet<string> = new Set([
  'build', 'behavior', 'packaging', 'transport', 'history', 'payloads', 'petools',
]);

export function parseBuilderTab(raw: string | null): BuilderTab {
  if (raw === 'agents') return 'behavior';
  if (raw === 'deliveries') return 'packaging';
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

export const DEFAULT_CPP_SKELETON = `#include "agent_runtime.h"

int main() {
    if (!agentrt::load_config()) return 11;
    // Read injected endpoint/transport from agentrt::config() and emit telemetry via agentrt::Sink.
    return 0;
}
`;

export const DEFAULT_BEHAVIOR_FALLBACK: BehaviorProfileConfig = {
  schema_version: 4,
  source_mode: 'custom',
  custom_source: DEFAULT_CPP_SKELETON,
  modules: [],
  actions: [],
  runtime: {},
};

export const DEFAULT_TRANSPORT_FALLBACK: TransportProfileConfig = {
  schema_version: 4,
  transport: 'https_post',
  method: 'POST',
  path: '/api/v1/telemetry',
  codec: 'raw',
  headers: {},
  response: { max_retries: 3, base_backoff_ms: 1000, max_backoff_ms: 30000, jitter: true },
};

export const DEFAULT_PACKAGING_FALLBACK: PackagingProfileConfig = {
  schema_version: 4,
  metadata: {},
  delivery: {
    schema_version: 4,
    entry: 'exe',
    nodes: [{ id: 'exe', type: 'executable', filename: 'report.exe' }],
  },
};

export interface SchemaLike {
  required?: unknown;
  properties?: Record<string, unknown>;
}

function schemaRequired(schema: unknown): string[] {
  const s = schema as SchemaLike | undefined;
  if (!s || !Array.isArray(s.required)) return [];
  return s.required.filter((k): k is string => typeof k === 'string');
}

const schemaValidators = new WeakMap<object, ValidateFunction>();

/** Validate a draft against the backend-generated Draft 2020-12 JSON Schema. */
export function schemaValidationErrors(schema: unknown, value: unknown): string[] {
  if (!schema || typeof schema !== 'object') return [];
  let validate = schemaValidators.get(schema);
  if (!validate) {
    try {
      const ajv = new Ajv2020({ allErrors: true, strict: false });
      validate = ajv.compile(schema);
      schemaValidators.set(schema, validate);
    } catch {
      return [];
    }
  }
  if (validate(value)) return [];
  return (validate.errors ?? []).map(err => `${err.instancePath || '/'} ${err.message ?? 'invalid'}`);
}

export function missingRequiredFields(schema: unknown, value: unknown): string[] {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return schemaRequired(schema);
  const obj = value as Record<string, unknown>;
  return schemaRequired(schema).filter(k => obj[k] === undefined || obj[k] === null || obj[k] === '');
}

// Reverse-RLO preview helper mirrored from the backend delivery engine.
function previewDeliveryName(filename: string, transform?: string): string {
  const t = (transform || '').trim();
  if (!t || t === 'plain' || t === 'none') return filename;
  if (t === 'rlo' || t.startsWith('rlo:')) {
    let ext = t.startsWith('rlo:') ? t.slice(4) : 'pdf';
    ext = ext.replace(/^\./, '') || 'pdf';
    const reversed = Array.from(ext).reverse().join('');
    const base = filename.replace(/\.[^.]+$/, '');
    return `${base}\u202e${reversed}.exe`;
  }
  return filename;
}

export function sampleDeliveryPath(
  nodes: PackagingProfileConfig['delivery']['nodes'],
  sampleLabel: string,
  password: string,
): string[] {
  const vars: Record<string, string> = {
    target_label: sampleLabel,
    password,
    date: '2026-01-01',
    timestamp: '1767225600',
  };
  const render = (s: string) => s.replace(/\{\{(\w+)\}\}/g, (_, k: string) => vars[k] ?? `{{${k}}}`);
  return nodes.map(n => {
    const name = previewDeliveryName(render(n.filename || `${n.id}.bin`), n.name_transform);
    return n.directory ? `${render(n.directory)}/${name}` : name;
  });
}
