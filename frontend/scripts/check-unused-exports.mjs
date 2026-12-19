import { readdirSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';

const ROOT = path.resolve(import.meta.dirname, '..');
const SRC = path.join(ROOT, 'src');

const SKIP_FILES = new Set([
  'src/api/generated.ts',
  'src/api/endpoints.ts',
  'src/version.ts',
  'src/design-system/index.ts',
  'src/i18n/zh-CN.ts',
  'src/i18n/en-US.ts',
]);

// Exports consumed by Vite config, runtime fallback paths, or unit-test-verified public contracts
const ALLOWLIST = new Set([
  'src/api/client.ts:normalizeWirePayload',
  'src/api/system.ts:generateLlmContent',
  'src/api/content.ts:listScenarios',
  'src/api/audience.ts:getPerson',
  'src/api/audience.ts:listOrgUnitMembers',
  'src/lib/appearancePrePaint.ts:APPEARANCE_PREPAINT_MARKER',
  'src/lib/appearancePrePaint.ts:appearancePrePaintScript',
  'src/lib/adminPath.ts:withAdminPath',
  'src/lib/format.ts:toDate',
  'src/lib/format.ts:formatDate',
  'src/lib/format.ts:formatShortTime',
  'src/lib/format.ts:toDatetimeLocalValue',
]);

function walk(dir) {
  const out = [];
  for (const entry of readdirSync(dir)) {
    const full = path.join(dir, entry);
    const st = statSync(full);
    if (st.isDirectory()) out.push(...walk(full));
    else if (/\.(ts|tsx)$/.test(entry)) out.push(full);
  }
  return out;
}

const allFiles = walk(SRC);
const prodFiles = allFiles.filter(f => !/\.test\.(ts|tsx)$/.test(f));
const prodContents = new Map(prodFiles.map(f => [f, readFileSync(f, 'utf8')]));

const EXPORT_RE = /^export\s+(?:async\s+)?(?:function|const|class)\s+([A-Za-z_][A-Za-z0-9_]*)/gm;
const dead = [];

for (const file of prodFiles) {
  const rel = path.relative(ROOT, file).replace(/\\/g, '/');
  if (SKIP_FILES.has(rel)) continue;
  if (!rel.startsWith('src/api/') && !rel.startsWith('src/lib/')) continue;

  const content = prodContents.get(file) ?? '';
  for (const match of content.matchAll(EXPORT_RE)) {
    const name = match[1];
    if (!name) continue;
    const key = `${rel}:${name}`;
    if (ALLOWLIST.has(key)) continue;

    const wordRe = new RegExp(`\\b${name}\\b`);
    let usedElsewhere = false;
    for (const [otherFile, otherContent] of prodContents.entries()) {
      if (otherFile === file) continue;
      if (wordRe.test(otherContent)) {
        usedElsewhere = true;
        break;
      }
    }
    if (!usedElsewhere) {
      dead.push(key);
    }
  }
}

if (dead.length > 0) {
  console.error('Unused exports detected in src/api or src/lib:');
  for (const item of dead) console.error(`  - ${item}`);
  process.exit(1);
}

console.log(`check-unused-exports: OK (checked ${prodFiles.length} source files, 0 dead exports)`);
