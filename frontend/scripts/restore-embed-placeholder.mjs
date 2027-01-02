import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const distDir = join(here, '..', '..', 'backend', 'internal', 'frontend', 'frontend_dist');
const placeholder = join(distDir, 'embed-placeholder.txt');

const PLACEHOLDER = `This file is not part of the built frontend.

It exists only so that \`//go:embed frontend_dist\` compiles on a clean
checkout: go:embed rejects a directory that holds no embeddable files, and the
actual build output is gitignored.

Vite (emptyOutDir: true) deletes this file during \`npm run build:embed\`; this
script regenerates it so the working tree stays clean. It is never served —
every root-level path outside assets/ falls through to index.html.

Run \`npm run build:embed\` (or deploy/scripts/build.sh) to produce the real bundle.
`;

mkdirSync(distDir, { recursive: true });
writeFileSync(placeholder, PLACEHOLDER, 'utf8');
process.stdout.write(`restore-embed-placeholder: wrote ${placeholder}\n`);
