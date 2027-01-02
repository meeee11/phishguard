import { loadEnv } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vitest/config';
import { readFileSync } from 'node:fs';
import { readdir, readFile, unlink, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { promisify } from 'node:util';
import { brotliCompress, constants as zlibConstants, gzip } from 'node:zlib';

const brotliCompressAsync = promisify(brotliCompress);
const gzipAsync = promisify(gzip);
import {
  APPEARANCE_PREPAINT_MARKER,
  appearancePrePaintScript,
} from './src/lib/appearancePrePaint.ts';

function normalizeAdminPath(value: string | undefined): string {
  const trimmed = value?.trim().replace(/^['"]|['"]$/g, '') ?? '';
  if (!trimmed) return '';
  return `/${trimmed.replace(/^\/+|\/+$/g, '')}`;
}

function readAdminPath(configPath: string): string {
  try {
    const config = readFileSync(configPath, 'utf8');
    return normalizeAdminPath(config.match(/^\s*admin_path\s*=\s*["']([^"']+)["']/m)?.[1]);
  } catch {
    return '';
  }
}

const PRECOMPRESS_TEXT_EXTS = new Set([
  '.js',
  '.mjs',
  '.css',
  '.svg',
  '.json',
  '.html',
  '.txt',
  '.xml',
]);

const PRECOMPRESS_EXTS = new Set([
  ...PRECOMPRESS_TEXT_EXTS,
  '.wasm',
  '.ico',
]);

async function precompressAssetsDir(outDir: string): Promise<void> {
  const assetsDir = path.join(outDir, 'assets');
  let entries: string[];
  try {
    entries = await readdir(assetsDir);
  } catch {
    return;
  }
  const files = entries.filter((name) => {
    const ext = path.extname(name).toLowerCase();
    return PRECOMPRESS_EXTS.has(ext) && !name.endsWith('.map') && !name.endsWith('.br') && !name.endsWith('.gz');
  });
  const concurrency = 8;
  let cursor = 0;
  const worker = async () => {
    while (cursor < files.length) {
      const name = files[cursor++];
      if (!name) continue;
      const fullPath = path.join(assetsDir, name);
      const raw = await readFile(fullPath);
      if (raw.length < 256) continue;
      const ext = path.extname(name).toLowerCase();
      const brotliMode = PRECOMPRESS_TEXT_EXTS.has(ext)
        ? zlibConstants.BROTLI_MODE_TEXT
        : zlibConstants.BROTLI_MODE_GENERIC;
      const [br, gz] = await Promise.all([
        brotliCompressAsync(raw, {
          params: {
            [zlibConstants.BROTLI_PARAM_QUALITY]: 11,
            [zlibConstants.BROTLI_PARAM_MODE]: brotliMode,
          },
        }),
        gzipAsync(raw, { level: 9 }),
      ]);
      const writes: Promise<void>[] = [];
      const hasBr = br.length > 0 && br.length < raw.length;
      const hasGz = gz.length > 0 && gz.length < raw.length;
      if (hasBr) writes.push(writeFile(`${fullPath}.br`, br));
      if (hasGz) writes.push(writeFile(`${fullPath}.gz`, gz));
      if (writes.length > 0) {
        await Promise.all(writes);
        // Drop the uncompressed original once a .gz sidecar is persisted so the Go binary
        // doesn't embed three copies of every JS/CSS bundle; backend streams gzip.NewReader
        // on the rare uncompressed or Range request.
        if (hasGz) await unlink(fullPath);
      }
    }
  };
  await Promise.all(Array.from({ length: Math.min(concurrency, files.length) }, worker));
}

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  const defaultConfigPath = path.resolve(import.meta.dirname, '../backend/data/config.toml');
  const configuredPath = env.VITE_PHISHGUARD_CONFIG
    ? path.resolve(process.cwd(), env.VITE_PHISHGUARD_CONFIG)
    : defaultConfigPath;
  const envAdminPath = normalizeAdminPath(env.VITE_ADMIN_PATH);
  const configAdminPath = readAdminPath(configuredPath);

  if (envAdminPath && configAdminPath && envAdminPath !== configAdminPath) {
    throw new Error(
      `admin path mismatch: VITE_ADMIN_PATH is ${envAdminPath} but admin_path in ${configuredPath} is ${configAdminPath}.`,
    );
  }

  const devAdminPath = envAdminPath || configAdminPath;
  const apiProxyPrefix = `${devAdminPath}/api`;
  const apiProxyTarget = env.VITE_API_TARGET || 'http://127.0.0.1:8080';
  const embedMode = mode === 'embed';

  return {
    plugins: [
      tailwindcss(),
      react(),
      {
        name: 'phishguard-appearance-prepaint',
        transformIndexHtml(html: string) {
          return html.replace(APPEARANCE_PREPAINT_MARKER, appearancePrePaintScript());
        },
      },
      {
        name: 'phishguard-dev-admin-path',
        apply: 'serve' as const,
        transformIndexHtml() {
          return [
            {
              tag: 'script',
              children: `window.__PHISHGUARD_ADMIN_PATH__=${JSON.stringify(devAdminPath)}`,
              injectTo: 'head-prepend' as const,
            },
          ];
        },
      },
      ...(embedMode
        ? [
            {
              name: 'phishguard-embed-precompress',
              apply: 'build' as const,
              async closeBundle() {
                await precompressAssetsDir(
                  path.resolve(import.meta.dirname, '../backend/internal/frontend/frontend_dist'),
                );
              },
            },
          ]
        : []),
    ],
    base: '/',
    experimental: {
      renderBuiltUrl(filename, { hostType }) {
        return hostType === 'html' ? `/${filename}` : { relative: true };
      },
    },
    resolve: {
      alias: {
        '@': path.resolve(import.meta.dirname, 'src'),
      },
    },
    build: {
      outDir: embedMode ? '../backend/internal/frontend/frontend_dist' : 'dist',
      emptyOutDir: true,
      sourcemap: embedMode ? false : env.VITE_SOURCEMAP === '1' ? 'hidden' : false,
      rolldownOptions: {
        output: {
          codeSplitting: {
            groups: [
              // 1. Core runtime framework chunks (strict priority prevents dep leakage).
              {
                name: 'vendor-react',
                test: /[\\/]node_modules[\\/](react|react-dom|scheduler)[\\/]/,
                priority: 100,
              },
              {
                name: 'vendor-router',
                test: /[\\/]node_modules[\\/]react-router/,
                priority: 90,
              },
              {
                name: 'vendor-query',
                test: /[\\/]node_modules[\\/]@tanstack[\\/](react-query|query-core)[\\/]/,
                priority: 85,
              },
              // Keep ONLY the entry-imported icon runtime, ~8 shell icons, Slot, and cn()
              // in the initial path so route-only icons & Radix overlays stay 100% lazy.
              {
                name: 'vendor-ui-base',
                test: /[\\/]node_modules[\\/](lucide-react|@radix-ui[\\/]react-(slot|compose-refs)|class-variance-authority|clsx|tailwind-merge)[\\/]/,
                tags: ['$initial'],
                priority: 80,
              },
              // 2. Heavy lazy-only libraries (never preloaded on initial entry).
              // Give core libraries HIGHER priority than language/feature wrappers so
              // C++ editors never pull HTML grammar and Popover never pulls cmdk/Dialog.
              {
                name: 'vendor-xyflow',
                test: /[\\/]node_modules[\\/](@xyflow|d3-)[\\/]/,
                priority: 65,
              },
              {
                name: 'codemirror-core',
                test: /[\\/]node_modules[\\/](@codemirror[\\/](state|view|language|commands|search|autocomplete|theme-one-dark)|@lezer[\\/](common|highlight|lr)|@marijn|style-mod|w3c-keyname|crelt)[\\/]/,
                priority: 65,
              },
              {
                name: 'codemirror-html',
                test: /[\\/]node_modules[\\/](@codemirror[\\/]lang-(html|css|javascript)|@lezer[\\/](html|css|javascript))[\\/]/,
                priority: 55,
              },
              {
                name: 'codemirror-cpp',
                test: /[\\/]node_modules[\\/](@codemirror[\\/]lang-cpp|@lezer[\\/]cpp)[\\/]/,
                priority: 55,
              },
              {
                name: 'vendor-toast',
                test: /[\\/]node_modules[\\/]sonner[\\/]/,
                priority: 55,
              },
              // 3. Lazy Radix overlay sub-layers (higher priority than cmdk/Dialog/Popover
              // so Popover on Login/AppShell never pulls cmdk or Dialog, and ds-primitives
              // Checkbox/Switch/Tabs only depend on radix-core, never popper or dialog).
              {
                name: 'radix-core',
                test: /[\\/]node_modules[\\/]@radix-ui[\\/](primitive|number|react-(context|use-layout-effect|primitive|use-effect-event|use-controllable-state|id|use-callback-ref|collection|direction|roving-focus|use-is-hydrated|use-size|presence))[\\/]/,
                priority: 52,
              },
              {
                name: 'radix-popper',
                test: /[\\/]node_modules[\\/](@floating-ui|@radix-ui[\\/]react-(popper|arrow))[\\/]/,
                priority: 50,
              },
              {
                name: 'radix-layer',
                test: /[\\/]node_modules[\\/](react-remove-scroll|aria-hidden|use-sidecar|use-callback-ref|react-style-singleton|get-nonce|tslib|@radix-ui[\\/]react-(dialog|dismissable-layer|focus-scope|focus-guards|portal|visually-hidden))[\\/]/,
                priority: 48,
              },
              {
                name: 'vendor-cmdk',
                test: /[\\/]node_modules[\\/]cmdk[\\/]/,
                priority: 30,
              },
              // 4. Coalesce non-initial route icons into one cacheable lazy chunk
              // (avoids 80+ micro-requests while staying completely off initial HTML preload).
              {
                name: 'ui-icons',
                test: /[\\/]node_modules[\\/]lucide-react[\\/]/,
                priority: 20,
              },
              // 5. Coalesce micro-chunks across design-system & shared app utilities
              // so route navigations issue ~10-14 requests instead of 40+ sub-2KB files,
              // while keeping initial HTML preload and /login 100% free of Radix overlays,
              // cmdk, DataTable, ui-icons, and CodeEditor.
              {
                name: 'ds-entry',
                test: /[\\/]src[\\/](design-system[\\/](Button|Card|Feedback|FieldInput|fieldContext|ConfirmContext)\.(ts|tsx)|lib[\\/](cn|adminPath|appearance)\.(ts|tsx)|api[\\/](localeBridge|errors)\.ts)$/,
                priority: 19,
              },
              {
                name: 'ds-primitives',
                test: /[\\/]src[\\/](design-system[\\/](Badge|Checkbox|CopyButton|DisclosurePanel|FormControls|PageLayout|Segmented|Switch|Tabs)\.(ts|tsx))$/,
                priority: 18,
              },
              // Keep lightweight Popover/Tooltip separate from heavy Dialog/cmdk/DateTimePicker
              // overlays so AppShell never pulls vendor-cmdk or radix-layer onto initial routes.
              {
                name: 'ds-popovers',
                test: /[\\/]src[\\/]design-system[\\/](Popover|Tooltip)\.(ts|tsx)$/,
                priority: 17.5,
              },
              {
                name: 'ds-overlays',
                test: /[\\/]src[\\/](design-system[\\/](ActionMenu|Combobox|ConfirmDialog|DateTimePicker|ModalSheet|Select)\.(ts|tsx))$/,
                priority: 17,
              },
              {
                name: 'app-shared',
                test: /[\\/]src[\\/](lib[\\/](clipboard|csv|fetchAllPages|format|htmlUtils|jsonFile|sse|useAppMutation|useBatchAction|useConfirmAction|useDebouncedValue|useFieldErrors|useLocalStorageState|usePageSize|useSaveShortcut|useTableState|useUnsavedChangesGuard|useUrlSearchState|useVirtualWindow)\.ts|api[\\/](client|endpoints|queryKeys)\.ts)$/,
                priority: 15,
              },
            ],
          },
        },
      },
    },
    server: {
      open: devAdminPath ? `${devAdminPath}/` : '/',
      proxy: {
        '/healthz': apiProxyTarget,
        [apiProxyPrefix]: {
          target: apiProxyTarget,
          changeOrigin: true,
          headers: {
            origin: apiProxyTarget,
            referer: `${apiProxyTarget}/`,
          },
        },
      },
    },
    test: {
      environment: 'jsdom',
      globals: true,
      testTimeout: 15_000,
      setupFiles: ['./src/test/setup.ts'],
    },
  };
});
