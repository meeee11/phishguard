/** Keeps frontend/src/version.ts, package.json, and package-lock.json in
 *  lockstep with the repository-root VERSION file (falling back to src/version.ts
 *  only when built outside the monorepo). Wired into prebuild and build:embed. */
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const SEMVER_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;
const pkgRoot = join(dirname(fileURLToPath(import.meta.url)), '..');
const repoVersionFile = join(pkgRoot, '..', 'VERSION');
const versionTsPath = join(pkgRoot, 'src', 'version.ts');

function readCanonicalVersion() {
  if (existsSync(repoVersionFile)) {
    const raw = readFileSync(repoVersionFile, 'utf8').trim().replace(/^v/i, '');
    if (!SEMVER_RE.test(raw)) {
      console.error(`sync-version: invalid SemVer "${raw}" in ${repoVersionFile}`);
      process.exit(1);
    }
    return raw;
  }
  const versionTs = readFileSync(versionTsPath, 'utf8');
  const match = versionTs.match(/APP_VERSION\s*=\s*['"]v?([^'"]+)['"]/);
  if (!match) {
    console.error('sync-version: APP_VERSION not found in src/version.ts');
    process.exit(1);
  }
  return match[1];
}

const version = readCanonicalVersion();
const vVersion = `v${version}`;

if (existsSync(versionTsPath)) {
  const before = readFileSync(versionTsPath, 'utf8');
  const re = /(APP_VERSION\s*=\s*['"])([^'"]*)(['"])/;
  const after = before.replace(re, `$1${vVersion}$3`);
  if (after !== before) {
    writeFileSync(versionTsPath, after, 'utf8');
    console.log(`sync-version: src/version.ts -> ${vVersion}`);
  }
}

function syncFile(relPath, apply) {
  const path = join(pkgRoot, relPath);
  if (!existsSync(path)) return;
  const json = JSON.parse(readFileSync(path, 'utf8'));
  const before = JSON.stringify(json);
  apply(json);
  if (JSON.stringify(json) !== before) {
    writeFileSync(path, JSON.stringify(json, null, 2) + '\n', 'utf8');
    console.log(`sync-version: ${relPath} -> ${version}`);
  }
}

syncFile('package.json', pkg => {
  pkg.version = version;
});
syncFile('package-lock.json', lock => {
  lock.version = version;
  if (lock.packages && Object.prototype.hasOwnProperty.call(lock.packages, '')) {
    lock.packages[''].version = version;
  }
});
