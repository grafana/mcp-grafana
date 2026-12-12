// @vitest-environment node
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

// @ts-expect-error shared plain-ESM build helper outside package root
import { buildLicenseBanner } from '../../licenseNotices.mjs';

const distDir = fileURLToPath(new URL('../dist', import.meta.url));

describe('bundle third-party license notices (#1616)', () => {
  it('deduplicates identical license texts and escapes comment/script terminators', () => {
    const dir = mkdtempSync(join(tmpdir(), 'mcp-licenses-'));
    try {
      const nm = join(dir, 'node_modules');
      for (const name of ['pkg-a', 'pkg-b']) {
        const pkgDir = join(nm, name);
        mkdirSync(pkgDir, { recursive: true });
        writeFileSync(join(pkgDir, 'package.json'), JSON.stringify({ name, version: '1.0.0', license: 'MIT' }));
        writeFileSync(
          join(pkgDir, 'LICENSE'),
          'MIT License\nCopyright (c) Example /* comment */ </script>\nPermission is hereby granted...',
        );
      }
      const banner = buildLicenseBanner([join(nm, 'pkg-a', 'index.js'), join(nm, 'pkg-b', 'index.js')]);
      expect(banner).toContain('Packages (MIT): pkg-a@1.0.0, pkg-b@1.0.0');
      expect(banner.match(/Permission is hereby granted/g)).toHaveLength(1);
      expect(banner.slice(0, -4)).not.toContain('*/');
      expect(banner.toLowerCase()).not.toContain('</script');
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it('embeds third-party license notices in dist/app.html and dist/viz-renderer.js', () => {
    const appHtml = readFileSync(resolve(distDir, 'app.html'), 'utf8');
    expect(appHtml).toContain('Third-party license notices');
    expect(appHtml).toContain('react@');
    expect(appHtml).toContain('@modelcontextprotocol/ext-apps@');
    expect(appHtml).toContain('@fontsource/inter@');
    expect(appHtml).toContain('SIL OPEN FONT LICENSE');

    const rendererJs = readFileSync(resolve(distDir, 'viz-renderer.js'), 'utf8');
    expect(rendererJs).toContain('Third-party license notices');
    expect(rendererJs).toContain('echarts@');
    expect(rendererJs).toContain('Apache ECharts');
    expect(rendererJs).toContain('topojson-client');
    expect(rendererJs).toContain('@grafana/ui@');
  });
});
