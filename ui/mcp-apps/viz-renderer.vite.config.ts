import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';
import { defineConfig, type Plugin } from 'vite';
import { VIZ_RENDERER_FILE, VIZ_RENDERER_GLOBAL, VIZ_RENDERER_HASH_FILE } from './vizRenderer.config';

const scriptFile = 'viz-renderer.js';
const packageRoot = fileURLToPath(new URL('.', import.meta.url));

// Wrap the standalone ESM entry as one classic script for the MCP sandbox.
function singleScript(): Plugin {
  return {
    name: 'grafana-viz-renderer-single-script',
    enforce: 'post',
    generateBundle(_options, bundle) {
      const chunk = bundle[scriptFile];
      if (chunk?.type !== 'chunk' || Object.keys(bundle).length !== 1) {
        return this.error('The Renderer resource must be a single script');
      }
      const entry = fileURLToPath(import.meta.resolve('@grafana/viz-renderer/standalone'));
      const notices = readFileSync(entry + '.LICENSE.txt', 'utf8');
      chunk.code += '\n' + notices.trimEnd().replace(/^/gm, '//') + '\n';
      // Send one gzip blob. MCP base64-encodes binary resources on the wire.
      delete bundle[scriptFile];
      this.emitFile({ type: 'asset', fileName: VIZ_RENDERER_FILE, source: gzipSync(chunk.code) });
      const hash = createHash('sha256').update(chunk.code).digest('hex').slice(0, 16);
      this.emitFile({ type: 'asset', fileName: VIZ_RENDERER_HASH_FILE, source: `${hash}\n` });
      // Go embeds the chart options of the same Renderer release, byte for byte (viz-contract tool.37), and the
      // manifest that has their hash (tool.48).
      for (const fileName of ['chart-options.json', 'renderer.manifest.json']) {
        const artifact = import.meta.resolve(`@grafana/viz-renderer/artifacts/${fileName}`);
        this.emitFile({ type: 'asset', fileName, source: readFileSync(fileURLToPath(artifact)) });
      }
    },
  };
}

export default defineConfig({
  plugins: [singleScript()],
  build: {
    emptyOutDir: false,
    minify: true,
    outDir: resolve(packageRoot, 'dist'),
    lib: {
      entry: resolve(packageRoot, 'app', 'vizRenderer.entry.ts'),
      formats: ['iife'],
      name: VIZ_RENDERER_GLOBAL,
      fileName: () => scriptFile,
    },
    rollupOptions: { output: { inlineDynamicImports: true } },
  },
});
