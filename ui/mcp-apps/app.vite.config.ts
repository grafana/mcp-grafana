import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gunzipSync } from 'node:zlib';
import { defineConfig } from 'vite';
import { viteSingleFile } from 'vite-plugin-singlefile';
import { VIZ_RENDERER_FILE, vizRendererUri } from './vizRenderer.config';

const packageRoot = fileURLToPath(new URL('.', import.meta.url));

/** Build config for one app bundle, `app/<entry>` → `dist/<entry>`. */
export function appBuildConfig(entry: string) {
  const renderer = readFileSync(resolve(packageRoot, 'dist', VIZ_RENDERER_FILE));
  const resourceHash = createHash('sha256').update(renderer).digest('hex');
  const scriptHash = createHash('sha256').update(gunzipSync(renderer)).digest('hex');
  return defineConfig({
    base: './',
    define: {
      __VIZ_RENDERER_URI__: JSON.stringify(vizRendererUri(resourceHash)),
      __VIZ_RENDERER_SHA256__: JSON.stringify(scriptHash),
    },
    plugins: [viteSingleFile()],
    root: resolve(packageRoot, 'app'),
    build: {
      // MCP hosts read this app as one text resource. Force every font, image,
      // style, and script into the HTML so the resource needs no CSP exceptions.
      assetsInlineLimit: Number.MAX_SAFE_INTEGER,
      cssMinify: true,
      emptyOutDir: false,
      minify: true,
      outDir: resolve(packageRoot, 'dist'),
      rollupOptions: {
        input: resolve(packageRoot, 'app', entry),
      },
    },
  });
}
