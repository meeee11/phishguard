import type {
  BehaviorProfileConfig, CompileOptionsConfig, WorkspaceFile,
} from '@/api/builder';

const WORKSPACE_RESOURCE_DIR = 'resources';
const WORKSPACE_LIMITS = {
  maxFiles: 64,
  maxFileBytes: 4 << 20,
  maxTotalBytes: 8 << 20,
  maxPathLen: 200,
  maxDepth: 8,
} as const;

export type WorkspaceRole = 'resource' | 'source' | 'archive' | 'rc' | 'header' | 'include';

const HEADER_EXTS = new Set(['.h', '.hpp', '.hh', '.hxx']);
const SOURCE_EXTS = new Set(['.cpp', '.cc', '.cxx']);
const IMAGE_MIME_BY_EXT: Record<string, string> = {
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.gif': 'image/gif',
  '.webp': 'image/webp',
  '.bmp': 'image/bmp',
  '.ico': 'image/x-icon',
};

function extOf(p: string): string {
  const base = p.slice(p.lastIndexOf('/') + 1);
  const dot = base.lastIndexOf('.');
  return dot >= 0 ? base.slice(dot).toLowerCase() : '';
}

export function workspaceRole(p: string): WorkspaceRole {
  if (p.toLowerCase().startsWith(WORKSPACE_RESOURCE_DIR + '/')) return 'resource';
  const ext = extOf(p);
  if (SOURCE_EXTS.has(ext)) return 'source';
  if (ext === '.a') return 'archive';
  if (ext === '.rc') return 'rc';
  if (HEADER_EXTS.has(ext)) return 'header';
  return 'include';
}

export function isWorkspaceTextFile(f: WorkspaceFile): boolean {
  if (f.content_base64) return false;
  return true;
}

export function isImageWorkspaceFile(path: string): boolean {
  return extOf(path) in IMAGE_MIME_BY_EXT;
}

export function workspaceImageDataUrl(path: string, base64: string): string {
  const mime = IMAGE_MIME_BY_EXT[extOf(path)] ?? 'image/png';
  return `data:${mime};base64,${base64}`;
}

export function decodeBase64Bytes(b64: string): Uint8Array {
  const clean = b64.replace(/[\r\n\t ]/g, '').replace(/-/g, '+').replace(/_/g, '/');
  const padded = clean + '='.repeat((4 - (clean.length % 4)) % 4);
  const bin = atob(padded);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function encodeBytesBase64(bytes: Uint8Array): string {
  let bin = '';
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

function workspaceFileBytes(f: WorkspaceFile): Uint8Array {
  if (f.content_base64) return decodeBase64Bytes(f.content_base64);
  return new TextEncoder().encode(f.content ?? '');
}

export function workspaceFileSize(f: WorkspaceFile): number {
  if (typeof f.size === 'number' && !f.content && !f.content_base64 && f.sha256) return f.size;
  return workspaceFileBytes(f).length;
}

function isSummaryWorkspaceFile(f: WorkspaceFile): boolean {
  return Boolean(f.sha256) && f.content === undefined && f.content_base64 === undefined;
}

export function hasSummaryOnlyFiles(cfg?: BehaviorProfileConfig | null): boolean {
  return Boolean(cfg?.files?.some(isSummaryWorkspaceFile));
}

const RESERVED_BASENAMES = new Set([
  'agent.cpp', 'agent.exe', 'rsrc_stub.s', 'agent_workspace.h',
  'agent_runtime.h', 'agent_win.h', 'agent_crypto.h', 'agent_json.h',
]);
const DEVICE_NAMES = new Set([
  'con', 'prn', 'aux', 'nul',
  'com1', 'com2', 'com3', 'com4', 'com5', 'com6', 'com7', 'com8', 'com9',
  'lpt1', 'lpt2', 'lpt3', 'lpt4', 'lpt5', 'lpt6', 'lpt7', 'lpt8', 'lpt9',
]);

function normalizeWorkspaceInputPath(raw: string): string {
  return raw.replace(/\\/g, '/').trim();
}

export function validateWorkspacePathClient(path: string): string | null {
  if (!path) return 'Workspace path is required';
  if (new TextEncoder().encode(path).length > WORKSPACE_LIMITS.maxPathLen) {
    return `Workspace path exceeds ${WORKSPACE_LIMITS.maxPathLen} bytes`;
  }
  if (/[\\:*?"<>|]/.test(path)) {
    return `Workspace path "${path}" contains invalid characters (no backslash, drive colon or special chars)`;
  }
  for (let i = 0; i < path.length; i++) {
    const code = path.charCodeAt(i);
    if (code < 32 || code === 127) return `Workspace path "${path}" contains control characters`;
  }
  if (path.startsWith('/') || path.endsWith('/')) return `Workspace path "${path}" must be relative without leading/trailing slash`;
  const segs = path.split('/');
  if (segs.length > WORKSPACE_LIMITS.maxDepth) return `Workspace path exceeds max depth ${WORKSPACE_LIMITS.maxDepth}`;
  for (const seg of segs) {
    if (!seg || seg === '.' || seg === '..') return `Workspace path "${path}" has invalid segment "${seg}"`;
    if (seg.startsWith(' ') || seg.endsWith(' ') || seg.endsWith('.')) {
      return `Path segment "${seg}" must not start with space or end with space/dot`;
    }
    const stem = seg.split('.')[0]!.toLowerCase();
    if (DEVICE_NAMES.has(stem)) return `Segment "${seg}" is a reserved Windows device name`;
    if (seg === '.pgbuild') return 'Segment .pgbuild is reserved for build artifacts';
    if (RESERVED_BASENAMES.has(seg.toLowerCase())) return `"${seg}" is a reserved runtime filename`;
  }
  return null;
}

const DEFINE_RE = /^[A-Za-z_][A-Za-z0-9_]{0,63}(=[A-Za-z0-9_./+-]{0,128})?$/;
const LIB_RE = /^[A-Za-z0-9_][A-Za-z0-9_+-]{0,63}$/;
export const COMPILE_PRESETS = [
  'fno-exceptions', 'fno-rtti', 'static-libgcc', 'static-libstdc++',
  'fvisibility-hidden', 'ffunction-sections', 'fdata-sections',
] as const;

function validateCompileOptionsClient(opts?: CompileOptionsConfig | null): string | null {
  if (!opts) return null;
  if (opts.std && !['c++17', 'gnu++17', 'c++20', 'gnu++20'].includes(opts.std)) return `Invalid compile std: ${opts.std}`;
  if (opts.optimization && !['O0', 'O1', 'O2', 'O3', 'Os'].includes(opts.optimization)) return `Invalid optimization: ${opts.optimization}`;
  if (opts.subsystem && !['windows', 'console'].includes(opts.subsystem)) return `Invalid subsystem: ${opts.subsystem}`;
  const macros = new Set<string>();
  for (const d of opts.defines ?? []) {
    const s = d.trim();
    if (!DEFINE_RE.test(s)) return `Invalid define "${d}" (use NAME or NAME=value)`;
    const name = s.split('=')[0]!;
    if (macros.has(name)) return `Duplicate macro "${name}" in defines`;
    macros.add(name);
  }
  for (const dir of opts.include_dirs ?? []) {
    const clean = dir.trim().replace(/\\/g, '/').replace(/\/+$/, '');
    const perr = validateWorkspacePathClient(clean);
    if (perr) return `Invalid include dir "${dir}": ${perr}`;
    if (clean.toLowerCase().startsWith(WORKSPACE_RESOURCE_DIR + '/') || clean.toLowerCase() === WORKSPACE_RESOURCE_DIR) {
      return `Include dir "${dir}" cannot point to ${WORKSPACE_RESOURCE_DIR}/`;
    }
  }
  for (const lib of opts.libraries ?? []) {
    if (!LIB_RE.test(lib.trim())) return `Invalid library "${lib}" (bare name like crypt32, without -l)`;
  }
  for (const p of opts.flags_preset ?? []) {
    if (!(COMPILE_PRESETS as readonly string[]).includes(p)) return `Unsupported preset flag: ${p}`;
  }
  return null;
}

export function validateWorkspaceFilesClient(files: WorkspaceFile[]): string | null {
  if (files.length > WORKSPACE_LIMITS.maxFiles) return `Too many workspace files (max ${WORKSPACE_LIMITS.maxFiles})`;
  const seen = new Set<string>();
  const names = new Map<string, string>();
  let total = 0;
  for (const f of files) {
    const perr = validateWorkspacePathClient(f.path);
    if (perr) return perr;
    const lower = f.path.toLowerCase();
    if (seen.has(lower)) return `Duplicate workspace path (case-insensitive): ${f.path}`;
    seen.add(lower);
    names.set(lower, f.path);
    if (f.content && f.content_base64) return `File ${f.path} has both text content and base64 content`;
    if (f.content?.includes('\0')) return `Text file ${f.path} contains NUL byte (upload as binary)`;
    const size = workspaceFileSize(f);
    if (size > WORKSPACE_LIMITS.maxFileBytes) return `File ${f.path} exceeds ${WORKSPACE_LIMITS.maxFileBytes >> 20} MiB limit`;
    total += size;
    if (total > WORKSPACE_LIMITS.maxTotalBytes) return `Workspace total size exceeds ${WORKSPACE_LIMITS.maxTotalBytes >> 20} MiB limit`;
  }
  for (const [lower, orig] of names.entries()) {
    const parts = lower.split('/');
    let prefix = '';
    for (let i = 0; i < parts.length - 1; i++) {
      prefix = prefix ? `${prefix}/${parts[i]}` : parts[i]!;
      if (seen.has(prefix)) return `Path conflict: ${names.get(prefix)} is a file and also a parent folder of ${orig}`;
    }
  }
  return null;
}

export function validateBehaviorWorkspaceClient(cfg: BehaviorProfileConfig): string | null {
  return validateWorkspaceFilesClient(cfg.files ?? []) ?? validateCompileOptionsClient(cfg.compile);
}

/** Mirrors Go NormalizeBehaviorProfile so save/dirty comparison matches server output. */
export function normalizeBehaviorConfigClient(cfg: BehaviorProfileConfig): BehaviorProfileConfig {
  const rawFiles = (cfg.files ?? []).filter(f => f.path && f.path.trim() !== '').map(f => {
    const path = normalizeWorkspaceInputPath(f.path);
    const item: WorkspaceFile = { path };
    if (f.content_base64) item.content_base64 = f.content_base64;
    else if (f.content) item.content = f.content;
    return item;
  });
  const out: BehaviorProfileConfig = {
    schema_version: 1,
    custom_source: cfg.custom_source ?? '',
  };
  const co = cfg.compile;
  if (co) {
    const norm: CompileOptionsConfig = {
      std: co.std || 'c++17',
      optimization: co.optimization || 'O2',
      subsystem: co.subsystem || 'windows',
    };
    const cleanList = (arr?: string[], slash = false) =>
      (arr ?? []).map(s => {
        let v = s.trim();
        if (slash) v = v.replace(/\\/g, '/').replace(/\/+$/, '');
        return v;
      }).filter(Boolean);
    const defs = cleanList(co.defines);
    const incs = cleanList(co.include_dirs, true);
    const libs = cleanList(co.libraries);
    const presets = Array.from(new Set(cleanList(co.flags_preset))).sort();
    if (defs.length) norm.defines = defs;
    if (incs.length) norm.include_dirs = incs;
    if (libs.length) norm.libraries = libs;
    if (presets.length) norm.flags_preset = presets;
    const hasAny = Boolean(co.std || co.optimization || co.subsystem || defs.length || incs.length || libs.length || presets.length);
    if (hasAny) out.compile = norm;
  }
  if (rawFiles.length) out.files = rawFiles;
  return out;
}

export function canonicalStringify(value: unknown): string {
  return JSON.stringify(sortKeys(value));
}
function sortKeys(v: unknown): unknown {
  if (Array.isArray(v)) return v.map(sortKeys);
  if (v && typeof v === 'object') {
    const obj = v as Record<string, unknown>;
    const out: Record<string, unknown> = {};
    for (const k of Object.keys(obj).sort()) {
      if (obj[k] !== undefined) out[k] = sortKeys(obj[k]);
    }
    return out;
  }
  return v;
}

interface WorkspaceTreeDir {
  kind: 'dir';
  name: string;
  path: string;
  children: WorkspaceTreeNode[];
}
interface WorkspaceTreeFile {
  kind: 'file';
  name: string;
  path: string;
  index: number;
  role: WorkspaceRole;
}
export const MAIN_TAB_KEY = '__main_custom_source__';

export type WorkspaceTreeNode = WorkspaceTreeDir | WorkspaceTreeFile;

export function buildWorkspaceTree(files: WorkspaceFile[]): WorkspaceTreeNode[] {
  const root: WorkspaceTreeDir = { kind: 'dir', name: '', path: '', children: [] };
  const dirsByPath = new Map<string, WorkspaceTreeDir>([['', root]]);
  const ensureDir = (fullPath: string): WorkspaceTreeDir => {
    const existing = dirsByPath.get(fullPath);
    if (existing) return existing;
    const slash = fullPath.lastIndexOf('/');
    const parentPath = slash > 0 ? fullPath.slice(0, slash) : '';
    const name = slash > 0 ? fullPath.slice(slash + 1) : fullPath;
    const parent = ensureDir(parentPath);
    const dir: WorkspaceTreeDir = { kind: 'dir', name, path: fullPath, children: [] };
    dirsByPath.set(fullPath, dir);
    parent.children.push(dir);
    return dir;
  };
  files.forEach((f, index) => {
    const path = f.path || '';
    const slash = path.lastIndexOf('/');
    const dirPath = slash >= 0 ? path.slice(0, slash) : '';
    const name = slash >= 0 ? path.slice(slash + 1) : path || '(unnamed)';
    const dir = ensureDir(dirPath);
    dir.children.push({ kind: 'file', name, path, index, role: workspaceRole(path) });
  });
  const sortChildren = (dir: WorkspaceTreeDir) => {
    dir.children.sort((a, b) => {
      if (a.kind !== b.kind) return a.kind === 'dir' ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
    for (const child of dir.children) if (child.kind === 'dir') sortChildren(child);
  };
  sortChildren(root);
  return root.children;
}

export function filterWorkspaceTree(nodes: WorkspaceTreeNode[], query: string): WorkspaceTreeNode[] {
  const q = query.trim().toLowerCase();
  if (!q) return nodes;
  const out: WorkspaceTreeNode[] = [];
  for (const n of nodes) {
    if (n.kind === 'file') {
      if (n.path.toLowerCase().includes(q)) out.push(n);
      continue;
    }
    const kids = filterWorkspaceTree(n.children, q);
    if (kids.length > 0 || n.name.toLowerCase().includes(q)) out.push({ ...n, children: kids });
  }
  return out;
}

export function collectWorkspaceFolders(files: WorkspaceFile[]): string[] {
  const set = new Set<string>();
  for (const f of files) {
    const parts = f.path.split('/');
    let cur = '';
    for (let i = 0; i < parts.length - 1; i++) {
      cur = cur ? `${cur}/${parts[i]}` : parts[i]!;
      set.add(cur);
    }
  }
  return Array.from(set).sort();
}

export function workspaceSnippet(f: WorkspaceFile): string {
  const role = workspaceRole(f.path);
  if (role === 'resource') {
    return `std::wstring wsFile;\nif (agentws::drop_temp("${f.path}", wsFile)) {\n    ShellExecuteW(NULL, L"open", wsFile.c_str(), NULL, NULL, SW_SHOW);\n}`;
  }
  if (role === 'header' || role === 'include') return `#include "${f.path}"`;
  if (role === 'source') return `// ${f.path} is compiled and linked automatically`;
  if (role === 'rc') return `// ${f.path} is compiled via windres and linked automatically`;
  return `// ${f.path} linked automatically`;
}

const TEXT_EXTS_FOR_UPLOAD = new Set([
  '.h', '.hpp', '.hh', '.hxx', '.ipp', '.inc', '.c', '.cpp', '.cc', '.cxx',
  '.rc', '.txt', '.json', '.md', '.csv', '.xml', '.html', '.css', '.ini', '.cfg', '.toml',
]);

export async function browserFileToWorkspaceFile(file: File, targetPath?: string): Promise<WorkspaceFile> {
  const rawRel = (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name;
  let path = targetPath ? normalizeWorkspaceInputPath(targetPath) : normalizeWorkspaceInputPath(rawRel);
  if (!targetPath && (file as File & { webkitRelativePath?: string }).webkitRelativePath) {
    const segs = path.split('/');
    if (segs.length > 1) path = segs.slice(1).join('/');
  }
  const ext = extOf(path);
  const buf = new Uint8Array(await file.arrayBuffer());
  const isTextExt = TEXT_EXTS_FOR_UPLOAD.has(ext);
  if (isTextExt && !buf.includes(0)) {
    const text = new TextDecoder('utf-8', { fatal: false }).decode(buf);
    return { path, content: text };
  }
  return { path, content_base64: encodeBytesBase64(buf) };
}

/**
 * Inserts an #include into the top include block, or appends runtime statements
 * right after the opening brace of main() (fallback: end of file).
 */
export function insertSnippetIntoSource(source: string, snippet: string): string {
  const text = snippet.trim();
  if (!text) return source;
  if (text.startsWith('#include')) {
    const lines = source.split('\n');
    let lastInclude = -1;
    for (let i = 0; i < lines.length; i++) {
      if (/^\s*#\s*include\b/.test(lines[i] ?? '')) lastInclude = i;
      else if (lastInclude >= 0 && (lines[i] ?? '').trim() !== '' && !/^\s*#/.test(lines[i] ?? '')) break;
    }
    const insertAt = lastInclude >= 0 ? lastInclude + 1 : 0;
    lines.splice(insertAt, 0, text);
    return lines.join('\n');
  }
  const mainMatch = /\bint\s+main\s*\([^)]*\)\s*\{/.exec(source);
  if (mainMatch && mainMatch.index !== undefined) {
    const insertPos = mainMatch.index + mainMatch[0].length;
    const body = '\n    // Workspace snippet\n' + text.split('\n').map(l => (l ? '    ' + l : '')).join('\n');
    return source.slice(0, insertPos) + body + source.slice(insertPos);
  }
  return source.replace(/\s*$/, '\n\n') + text + '\n';
}
