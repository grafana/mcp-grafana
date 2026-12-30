import { defineConfig } from 'vitest/config';

export default defineConfig({
  define: {
    // Use a fixed digest so debug report tests can run without building the renderer.
    // In production, app.vite.config.ts hashes the uncompressed script and sets the resource URI.
    __VIZ_RENDERER_SHA256__: JSON.stringify('a'.repeat(64)),
    __VIZ_RENDERER_URI__: JSON.stringify('ui://grafana/viz-renderer-test.js.gz'),
  },
  test: {
    environment: 'jsdom',
    include: ['test/**/*.test.{ts,tsx}'],
    restoreMocks: true,
    // Let Vite transform token CSS imports from @grafana/data in jsdom.
    server: { deps: { inline: ['@grafana/data'] } },
  },
});
