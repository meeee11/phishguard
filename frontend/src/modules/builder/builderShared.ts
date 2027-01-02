import type {
  BehaviorProfileConfig, PackagingProfileConfig, TransportProfileConfig,
} from '@/api/builder';

export type BuilderEditorMode = 'visual' | 'json';

export type BuilderTab =
  | 'build'
  | 'behavior'
  | 'headers'
  | 'packaging'
  | 'transport'
  | 'history'
  | 'payloads';

const VALID_BUILDER_TABS: ReadonlySet<string> = new Set([
  'build', 'behavior', 'headers', 'packaging', 'transport', 'history', 'payloads',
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

export const DEFAULT_CUSTOM_HEADER_SKELETON = `#pragma once
#include "agent_runtime.h"

namespace custom {

inline std::string tag_label() {
    return agentrt::config().target_label;
}

} // namespace custom
`;

export interface PackagingPresetItem {
  id: 'direct_exe' | 'plain_zip' | 'aes_zip';
  labelKey: 'builder.guide.presetDirect' | 'builder.guide.presetPlainZip' | 'builder.guide.presetAesZip';
  config: PackagingProfileConfig;
}

export const PACKAGING_QUICK_PRESETS: readonly PackagingPresetItem[] = [
  {
    id: 'direct_exe',
    labelKey: 'builder.guide.presetDirect',
    config: {
      schema_version: 1,
      metadata: { strip_manifest: true },
      delivery: {
        schema_version: 1,
        entry: 'exe',
        nodes: [{ id: 'exe', type: 'executable', filename: 'report.exe' }],
        container: { type: 'none' },
      },
    },
  },
  {
    id: 'plain_zip',
    labelKey: 'builder.guide.presetPlainZip',
    config: {
      schema_version: 1,
      metadata: { strip_manifest: true },
      delivery: {
        schema_version: 1,
        entry: 'exe',
        nodes: [
          { id: 'exe', type: 'executable', filename: 'report.exe' },
          { id: 'readme', type: 'text', filename: 'README.txt', content: 'Target: {{target_label}}\nDate: {{date}}\n' },
        ],
        container: {
          type: 'zip',
          filename: '{{target_label}}-bundle.zip',
          compression: 'deflate',
          encryption: 'none',
          password_mode: 'none',
        },
      },
    },
  },
  {
    id: 'aes_zip',
    labelKey: 'builder.guide.presetAesZip',
    config: {
      schema_version: 1,
      metadata: { strip_manifest: true },
      delivery: {
        schema_version: 1,
        entry: 'exe',
        nodes: [
          { id: 'exe', type: 'executable', filename: 'report.exe' },
          { id: 'readme', type: 'text', filename: 'README.txt', content: 'Password: {{password}}\nTarget: {{target_label}}\n' },
        ],
        container: {
          type: 'zip',
          filename: '{{target_label}}-secure.zip',
          compression: 'deflate',
          encryption: 'aes256',
          password_mode: 'per_target',
        },
      },
    },
  },
];

export type HeaderSymbolKind = 'function' | 'struct' | 'enum' | 'var';

export interface HeaderSymbol {
  kind: HeaderSymbolKind;
  name: string;
  qualifiedName: string;
  signature: string;
  copyText: string;
  line: number;
}

/**
 * Extracts namespace-level and top-level C++ functions, structs/classes, enums,
 * and inline global variables from a runtime header for the API quick-reference.
 */
export function parseHeaderSymbols(source: string): HeaderSymbol[] {
  if (!source.trim()) return [];
  const lines = source.split(/\r?\n/);
  const out: HeaderSymbol[] = [];
  const nsStack: Array<{ name: string; depth: number }> = [];
  let braceDepth = 0;
  let inBlockComment = false;
  let pendingSig = '';
  let pendingLine = 0;

  const currentNs = () => nsStack.map(n => n.name).filter(Boolean).join('::');
  const qualify = (name: string) => {
    const ns = currentNs();
    return ns ? `${ns}::${name}` : name;
  };
  const isNamespaceScope = () => {
    const topNsDepth = nsStack.length > 0 ? nsStack[nsStack.length - 1]!.depth : 0;
    return braceDepth === topNsDepth;
  };

  const stripCommentsAndCountBraces = (raw: string): { code: string; delta: number } => {
    let code = '';
    let delta = 0;
    let inStr: '"' | "'" | null = null;
    for (let i = 0; i < raw.length; i++) {
      const ch = raw[i]!;
      const next = raw[i + 1];
      if (inBlockComment) {
        if (ch === '*' && next === '/') {
          inBlockComment = false;
          i++;
        }
        continue;
      }
      if (inStr) {
        code += ch;
        if (ch === '\\' && i + 1 < raw.length) {
          code += raw[++i]!;
        } else if (ch === inStr) {
          inStr = null;
        }
        continue;
      }
      if (ch === '/' && next === '/') break;
      if (ch === '/' && next === '*') {
        inBlockComment = true;
        i++;
        continue;
      }
      if (ch === '"' || ch === "'") {
        inStr = ch;
        code += ch;
        continue;
      }
      if (ch === '{') delta++;
      else if (ch === '}') delta--;
      code += ch;
    }
    return { code: code.trim(), delta };
  };

  const tryParseDecl = (stmt: string, lineNo: number) => {
    const clean = stmt.replace(/\s+/g, ' ').trim();
    if (!clean || clean.startsWith('#') || clean.startsWith('using ') || clean.startsWith('typedef ')) return;

    const structMatch = /^(struct|class)\s+([A-Za-z_][A-Za-z0-9_]*)\b/.exec(clean);
    if (structMatch) {
      const name = structMatch[2]!;
      const qn = qualify(name);
      out.push({ kind: 'struct', name, qualifiedName: qn, signature: `${structMatch[1]} ${qn}`, copyText: qn, line: lineNo });
      return;
    }

    const enumMatch = /^enum(?:\s+class)?\s+([A-Za-z_][A-Za-z0-9_]*)\b/.exec(clean);
    if (enumMatch) {
      const name = enumMatch[1]!;
      const qn = qualify(name);
      out.push({ kind: 'enum', name, qualifiedName: qn, signature: clean.replace(/\s*\{.*$/, ''), copyText: qn, line: lineNo });
      return;
    }

    const fnPrefix = clean.replace(/\s*\{.*$/, '').replace(/;\s*$/, '').trim();
    const fnMatch = /^((?:inline|static|constexpr|extern)\s+)*([A-Za-z_][\w:<>,*& ]*?)\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(([^)]*)\)(?:\s*const)?$/.exec(fnPrefix);
    if (fnMatch) {
      const name = fnMatch[3]!;
      if (name === 'if' || name === 'for' || name === 'while' || name === 'switch' || name === 'return') return;
      const ret = fnMatch[2]!.trim();
      const params = fnMatch[4]!.trim();
      const qn = qualify(name);
      out.push({
        kind: 'function',
        name,
        qualifiedName: qn,
        signature: `${ret} ${qn}(${params})`,
        copyText: `${qn}()`,
        line: lineNo,
      });
      return;
    }

    const varMatch = /^(?:inline|static|constexpr)\s+([A-Za-z_][\w:<>,*& ]*?)\s+([A-Za-z_][A-Za-z0-9_]*)(\[[^\]]*\])?\s*(?:=[^;]+)?;/.exec(clean);
    if (varMatch && !clean.includes('(')) {
      const name = varMatch[2]!;
      const arr = varMatch[3] ?? '';
      const qn = qualify(name);
      out.push({
        kind: 'var',
        name,
        qualifiedName: qn,
        signature: `${varMatch[1]!.trim()} ${qn}${arr}`,
        copyText: qn,
        line: lineNo,
      });
    }
  };

  for (let i = 0; i < lines.length; i++) {
    const lineNo = i + 1;
    const { code, delta } = stripCommentsAndCountBraces(lines[i]!);
    const prevDepth = braceDepth;

    if (isNamespaceScope() && code) {
      const nsMatch = /^namespace\s+([A-Za-z_][A-Za-z0-9_:]*)\s*\{/.exec(code);
      if (nsMatch) {
        braceDepth += delta;
        nsStack.push({ name: nsMatch[1]!, depth: prevDepth + 1 });
        pendingSig = '';
        continue;
      }

      if (pendingSig) {
        pendingSig = `${pendingSig} ${code}`;
        if (pendingSig.includes('{') || pendingSig.includes(';')) {
          tryParseDecl(pendingSig, pendingLine);
          pendingSig = '';
        }
      } else if (!code.startsWith('#') && !code.startsWith('}')) {
        if (code.includes('{') || code.includes(';')) {
          tryParseDecl(code, lineNo);
        } else if (code.includes('(') && !code.includes(')')) {
          pendingSig = code;
          pendingLine = lineNo;
        }
      }
    }

    braceDepth = Math.max(0, braceDepth + delta);
    while (nsStack.length > 0 && braceDepth < nsStack[nsStack.length - 1]!.depth) {
      nsStack.pop();
    }
  }

  return out;
}

export const DEFAULT_BEHAVIOR_FALLBACK: BehaviorProfileConfig = {
  schema_version: 1,
  custom_source: DEFAULT_CPP_SKELETON,
};

export const DEFAULT_TRANSPORT_FALLBACK: TransportProfileConfig = {
  schema_version: 1,
  transport: 'https_post',
  method: 'POST',
  path: '/api/v1/telemetry',
  codec: 'raw',
  headers: {},
  response: { max_retries: 3, base_backoff_ms: 1000, max_backoff_ms: 30000, jitter: true },
};

export const DEFAULT_PACKAGING_FALLBACK: PackagingProfileConfig = {
  schema_version: 1,
  metadata: {},
  delivery: {
    schema_version: 1,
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

type JsonSchemaNode = Record<string, unknown>;

function jsonDeepEqual(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (typeof a !== typeof b || a === null || b === null) return false;
  if (Array.isArray(a)) {
    if (!Array.isArray(b) || a.length !== b.length) return false;
    return a.every((v, i) => jsonDeepEqual(v, b[i]));
  }
  if (typeof a === 'object' && typeof b === 'object') {
    if (Array.isArray(b)) return false;
    const ka = Object.keys(a);
    const kb = Object.keys(b);
    if (ka.length !== kb.length) return false;
    return ka.every(k => Object.prototype.hasOwnProperty.call(b, k)
      && jsonDeepEqual((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k]));
  }
  return false;
}

function matchesSchemaType(expected: string, value: unknown): boolean {
  switch (expected) {
    case 'null': return value === null;
    case 'boolean': return typeof value === 'boolean';
    case 'string': return typeof value === 'string';
    case 'number': return typeof value === 'number' && Number.isFinite(value);
    case 'integer': return typeof value === 'number' && Number.isInteger(value);
    case 'array': return Array.isArray(value);
    case 'object': return typeof value === 'object' && value !== null && !Array.isArray(value);
    default: return true;
  }
}

function resolveLocalRef(root: JsonSchemaNode, ref: string): JsonSchemaNode | null {
  if (!ref.startsWith('#/')) return null;
  let cur: unknown = root;
  for (const rawSeg of ref.slice(2).split('/')) {
    const seg = rawSeg.replace(/~1/g, '/').replace(/~0/g, '~');
    if (!cur || typeof cur !== 'object' || Array.isArray(cur)) return null;
    cur = (cur as Record<string, unknown>)[seg];
  }
  return cur && typeof cur === 'object' && !Array.isArray(cur) ? (cur as JsonSchemaNode) : null;
}

function validateSchemaNode(
  root: JsonSchemaNode,
  schema: unknown,
  value: unknown,
  path: string,
  errors: string[],
  depth: number,
): void {
  if (depth > 32 || schema === null || schema === undefined) return;
  if (typeof schema === 'boolean') {
    if (!schema) errors.push(`${path || '/'} is disallowed`);
    return;
  }
  if (typeof schema !== 'object' || Array.isArray(schema)) return;
  const node = schema as JsonSchemaNode;
  const loc = path || '/';

  if (typeof node.$ref === 'string') {
    const target = resolveLocalRef(root, node.$ref);
    if (target) validateSchemaNode(root, target, value, path, errors, depth + 1);
  }

  if (node.const !== undefined && !jsonDeepEqual(value, node.const)) {
    errors.push(`${loc} must be equal to constant ${JSON.stringify(node.const)}`);
    return;
  }

  if (Array.isArray(node.enum) && !node.enum.some(opt => jsonDeepEqual(value, opt))) {
    errors.push(`${loc} must be one of ${node.enum.map(v => JSON.stringify(v)).join(', ')}`);
    return;
  }

  if (typeof node.type === 'string') {
    if (!matchesSchemaType(node.type, value)) {
      errors.push(`${loc} must be ${node.type}`);
      return;
    }
  } else if (Array.isArray(node.type)) {
    const allowed = node.type.filter((t): t is string => typeof t === 'string');
    if (allowed.length > 0 && !allowed.some(t => matchesSchemaType(t, value))) {
      errors.push(`${loc} must be ${allowed.join(' or ')}`);
      return;
    }
  }

  if (typeof value === 'string') {
    const charLen = Array.from(value).length;
    if (typeof node.minLength === 'number' && charLen < node.minLength) {
      errors.push(`${loc} must NOT have fewer than ${node.minLength} characters`);
    }
    if (typeof node.maxLength === 'number' && charLen > node.maxLength) {
      errors.push(`${loc} must NOT have more than ${node.maxLength} characters`);
    }
    if (typeof node.pattern === 'string') {
      try {
        if (!new RegExp(node.pattern).test(value)) {
          errors.push(`${loc} must match pattern "${node.pattern}"`);
        }
      } catch { /* ignore invalid regex in schema */ }
    }
  }

  if (typeof value === 'number' && Number.isFinite(value)) {
    if (typeof node.minimum === 'number' && value < node.minimum) {
      errors.push(`${loc} must be >= ${node.minimum}`);
    }
    if (typeof node.maximum === 'number' && value > node.maximum) {
      errors.push(`${loc} must be <= ${node.maximum}`);
    }
    if (typeof node.exclusiveMinimum === 'number' && value <= node.exclusiveMinimum) {
      errors.push(`${loc} must be > ${node.exclusiveMinimum}`);
    }
    if (typeof node.exclusiveMaximum === 'number' && value >= node.exclusiveMaximum) {
      errors.push(`${loc} must be < ${node.exclusiveMaximum}`);
    }
  }

  if (Array.isArray(value)) {
    if (typeof node.minItems === 'number' && value.length < node.minItems) {
      errors.push(`${loc} must NOT have fewer than ${node.minItems} items`);
    }
    if (typeof node.maxItems === 'number' && value.length > node.maxItems) {
      errors.push(`${loc} must NOT have more than ${node.maxItems} items`);
    }
    if (node.items !== undefined) {
      for (let i = 0; i < value.length; i++) {
        validateSchemaNode(root, node.items, value[i], `${path}/${i}`, errors, depth + 1);
      }
    }
  } else if (typeof value === 'object' && value !== null) {
    const obj = value as Record<string, unknown>;
    if (Array.isArray(node.required)) {
      for (const req of node.required) {
        if (typeof req === 'string' && (!Object.prototype.hasOwnProperty.call(obj, req) || obj[req] === undefined)) {
          errors.push(`${loc} must have required property '${req}'`);
        }
      }
    }
    const props = (node.properties && typeof node.properties === 'object' && !Array.isArray(node.properties))
      ? (node.properties as Record<string, unknown>)
      : null;
    const patProps = (node.patternProperties && typeof node.patternProperties === 'object' && !Array.isArray(node.patternProperties))
      ? Object.entries(node.patternProperties as Record<string, unknown>).flatMap(([pat, sub]) => {
          try { return [[new RegExp(pat), sub] as const]; } catch { return []; }
        })
      : [];

    for (const [k, v] of Object.entries(obj)) {
      if (v === undefined) continue;
      const childPath = `${path}/${k}`;
      let matched = false;
      if (props && Object.prototype.hasOwnProperty.call(props, k)) {
        matched = true;
        validateSchemaNode(root, props[k], v, childPath, errors, depth + 1);
      }
      for (const [re, sub] of patProps) {
        if (re.test(k)) {
          matched = true;
          validateSchemaNode(root, sub, v, childPath, errors, depth + 1);
        }
      }
      if (!matched && node.additionalProperties !== undefined) {
        if (node.additionalProperties === false) {
          errors.push(`${loc} must NOT have additional property '${k}'`);
        } else if (typeof node.additionalProperties === 'object' && node.additionalProperties !== null) {
          validateSchemaNode(root, node.additionalProperties, v, childPath, errors, depth + 1);
        }
      }
    }
  }

  if (Array.isArray(node.allOf)) {
    for (const sub of node.allOf) {
      validateSchemaNode(root, sub, value, path, errors, depth + 1);
    }
  }
  if (Array.isArray(node.anyOf) && node.anyOf.length > 0) {
    const ok = node.anyOf.some(sub => {
      const subErrs: string[] = [];
      validateSchemaNode(root, sub, value, path, subErrs, depth + 1);
      return subErrs.length === 0;
    });
    if (!ok) errors.push(`${loc} must match at least one schema in anyOf`);
  }
  if (Array.isArray(node.oneOf) && node.oneOf.length > 0) {
    let matches = 0;
    for (const sub of node.oneOf) {
      const subErrs: string[] = [];
      validateSchemaNode(root, sub, value, path, subErrs, depth + 1);
      if (subErrs.length === 0) matches++;
    }
    if (matches !== 1) errors.push(`${loc} must match exactly one schema in oneOf`);
  }
  if (node.not !== undefined) {
    const subErrs: string[] = [];
    validateSchemaNode(root, node.not, value, path, subErrs, depth + 1);
    if (subErrs.length === 0) errors.push(`${loc} must NOT match disallowed schema`);
  }
  if (node.if !== undefined) {
    const ifErrs: string[] = [];
    validateSchemaNode(root, node.if, value, path, ifErrs, depth + 1);
    if (ifErrs.length === 0 && node.then !== undefined) {
      validateSchemaNode(root, node.then, value, path, errors, depth + 1);
    } else if (ifErrs.length > 0 && node.else !== undefined) {
      validateSchemaNode(root, node.else, value, path, errors, depth + 1);
    }
  }
}

/** Pure TypeScript, CSP-safe (zero eval / Function) Draft 2020-12 JSON Schema validator. */
export function schemaValidationErrors(schema: unknown, value: unknown): string[] {
  if (!schema || typeof schema !== 'object' || Array.isArray(schema)) return [];
  const errors: string[] = [];
  validateSchemaNode(schema as JsonSchemaNode, schema, value, '', errors, 0);
  return errors;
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
    const dotIdx = filename.lastIndexOf('.');
    const base = dotIdx > 0 ? filename.slice(0, dotIdx) : filename;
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
