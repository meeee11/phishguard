#!/usr/bin/env node
/**
 * Unified single-source version manager for PHISHGUARD.
 *
 * Canonical source of truth: <repo-root>/VERSION (bare SemVer, e.g. "2.12.0").
 *
 * Usage:
 *   node deploy/scripts/sync-version.mjs              # sync all files from VERSION
 *   node deploy/scripts/sync-version.mjs --check      # verify lockstep (CI guard)
 *   node deploy/scripts/sync-version.mjs --set 2.13.0 # bump VERSION and sync all
 */
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const SEMVER_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;
const repoRoot = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const versionFile = join(repoRoot, 'VERSION');

function parseSemver(raw, sourceLabel) {
  const cleaned = raw.trim().replace(/^v/i, '');
  if (!SEMVER_RE.test(cleaned)) {
    console.error(`sync-version: invalid SemVer "${raw.trim()}" in ${sourceLabel}`);
    process.exit(1);
  }
  return cleaned;
}

const args = process.argv.slice(2);
let checkOnly = false;
let frontendOnly = false;
let setTarget = null;

for (let i = 0; i < args.length; i += 1) {
  const arg = args[i];
  if (arg === '--check') {
    checkOnly = true;
  } else if (arg === '--frontend-only') {
    frontendOnly = true;
  } else if (arg === '--set') {
    const next = args[i + 1];
    if (!next) {
      console.error('sync-version: --set requires a SemVer value (e.g. --set 2.12.0)');
      process.exit(2);
    }
    setTarget = parseSemver(next, '--set');
    i += 1;
  } else if (arg === '-h' || arg === '--help') {
    console.log(
      'Usage: node deploy/scripts/sync-version.mjs [--check | --frontend-only | --set <X.Y.Z>]',
    );
    process.exit(0);
  } else {
    console.error(`sync-version: unknown argument "${arg}"`);
    process.exit(2);
  }
}

if (checkOnly && setTarget) {
  console.error('sync-version: --check and --set cannot be combined');
  process.exit(2);
}

let version;
if (setTarget) {
  version = setTarget;
  const desired = `${version}\n`;
  const current = existsSync(versionFile) ? readFileSync(versionFile, 'utf8') : '';
  if (current !== desired) {
    writeFileSync(versionFile, desired, 'utf8');
    console.log(`sync-version: VERSION -> ${version}`);
  }
} else {
  if (!existsSync(versionFile)) {
    console.error(`sync-version: missing root VERSION file at ${versionFile}`);
    process.exit(1);
  }
  version = parseSemver(readFileSync(versionFile, 'utf8'), 'VERSION');
}

const vVersion = `v${version}`;
const drifted = [];

function syncText(relPath, transform) {
  const absPath = join(repoRoot, relPath);
  if (!existsSync(absPath)) return;
  const before = readFileSync(absPath, 'utf8');
  const after = transform(before);
  if (after === null) {
    console.error(`sync-version: expected version anchor not found in ${relPath}`);
    process.exit(1);
  }
  if (after !== before) {
    if (checkOnly) {
      drifted.push(relPath);
    } else {
      writeFileSync(absPath, after, 'utf8');
      console.log(`sync-version: ${relPath} -> ${vVersion}`);
    }
  }
}

function syncJson(relPath, apply) {
  const absPath = join(repoRoot, relPath);
  if (!existsSync(absPath)) return;
  const raw = readFileSync(absPath, 'utf8');
  const data = JSON.parse(raw);
  const before = JSON.stringify(data);
  apply(data);
  if (JSON.stringify(data) !== before) {
    if (checkOnly) {
      drifted.push(relPath);
    } else {
      writeFileSync(absPath, `${JSON.stringify(data, null, 2)}\n`, 'utf8');
      console.log(`sync-version: ${relPath} -> ${version}`);
    }
  }
}

// 1. Go backend base version
if (!frontendOnly) {
  syncText('backend/internal/version/version.go', text => {
    const re = /(Version\s*=\s*")([^"]*)(")/;
    if (!re.test(text)) return null;
    return text.replace(re, `$1${vVersion}$3`);
  });
}

// 2. Frontend TS source + npm manifests
syncText('frontend/src/version.ts', text => {
  const re = /(APP_VERSION\s*=\s*['"])([^'"]*)(['"])/;
  if (!re.test(text)) return null;
  return text.replace(re, `$1${vVersion}$3`);
});

syncJson('frontend/package.json', pkg => {
  pkg.version = version;
});

syncJson('frontend/package-lock.json', lock => {
  lock.version = version;
  if (lock.packages && Object.prototype.hasOwnProperty.call(lock.packages, '')) {
    lock.packages[''].version = version;
  }
});

// 3. Root README version badges (shields.io Version-vX.Y.Z badge + release archive examples)
if (!frontendOnly) {
  const badgeVer = version.replace(/-/g, '--');
  for (const readme of ['README.md', 'README_EN.md']) {
    syncText(readme, text => {
      const badgeRe = /(img\.shields\.io\/badge\/Version-v)([^?\s]+?)(-[0-9A-Fa-f]{6}\?)/;
      if (!badgeRe.test(text)) return null;
      let next = text.replace(badgeRe, `$1${badgeVer}$3`);
      next = next.replace(/(phishguard-v)\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(-(?:linux|windows)-)/g, `$1${version}$2`);
      return next;
    });
  }
}

if (checkOnly) {
  if (drifted.length > 0) {
    console.error(
      `sync-version: version drift detected against VERSION (${version}) in:\n  - ${drifted.join('\n  - ')}`,
    );
    console.error('Run: node deploy/scripts/sync-version.mjs');
    process.exit(1);
  }
  console.log(`sync-version: OK (all targets match VERSION ${vVersion})`);
} else {
  console.log(`sync-version: complete (${vVersion})`);
}
