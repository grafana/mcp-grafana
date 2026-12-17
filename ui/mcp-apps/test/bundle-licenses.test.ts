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

  it('extracts verbatim license text from README when no LICENSE file is shipped', () => {
    const dir = mkdtempSync(join(tmpdir(), 'mcp-licenses-readme-'));
    try {
      const nm = join(dir, 'node_modules');
      const atxDir = join(nm, 'atx-pkg');
      mkdirSync(atxDir, { recursive: true });
      writeFileSync(join(atxDir, 'package.json'), JSON.stringify({ name: 'atx-pkg', version: '2.0.0', license: 'MIT' }));
      writeFileSync(
        join(atxDir, 'README.md'),
        '# atx-pkg\n\n## License\n\nCopyright (c) 2024 Example &lt;a@b.c&gt;\n\nPermission is hereby granted, free of charge...\n\n## Contributing\n\nPRs welcome.\n',
      );

      const setextDir = join(nm, 'setext-pkg');
      mkdirSync(setextDir, { recursive: true });
      writeFileSync(
        join(setextDir, 'package.json'),
        JSON.stringify({ name: 'setext-pkg', version: '1.1.0', license: 'CC0-1.0' }),
      );
      writeFileSync(
        join(setextDir, 'README.md'),
        'setext-pkg\n==========\n\nLicense\n-------\n\nThe Author has waived all copyright and related rights.\n',
      );

      const banner = buildLicenseBanner([join(atxDir, 'index.js'), join(setextDir, 'index.js')]);
      expect(banner).toContain('Packages (MIT): atx-pkg@2.0.0');
      expect(banner).toContain('Copyright (c) 2024 Example <a@b.c>');
      expect(banner).toContain('Permission is hereby granted, free of charge...');
      expect(banner).not.toContain('PRs welcome.');
      expect(banner).toContain('Packages (CC0-1.0): setext-pkg@1.1.0');
      expect(banner).toContain('The Author has waived all copyright and related rights.');
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it('fails the build naming package and version when required license text is missing', () => {
    const dir = mkdtempSync(join(tmpdir(), 'mcp-licenses-missing-'));
    try {
      const nm = join(dir, 'node_modules');
      const bareDir = join(nm, 'no-license-pkg');
      mkdirSync(bareDir, { recursive: true });
      writeFileSync(
        join(bareDir, 'package.json'),
        JSON.stringify({ name: 'no-license-pkg', version: '3.2.1', license: 'MIT' }),
      );
      expect(() => buildLicenseBanner([join(bareDir, 'index.js')])).toThrow(/no-license-pkg@3\.2\.1/);

      const stubDir = join(nm, 'stub-readme-pkg');
      mkdirSync(stubDir, { recursive: true });
      writeFileSync(
        join(stubDir, 'package.json'),
        JSON.stringify({ name: 'stub-readme-pkg', version: '0.4.0', license: 'MIT' }),
      );
      writeFileSync(join(stubDir, 'README.md'), '# stub-readme-pkg\n\n## License\n\nMIT\n');
      expect(() => buildLicenseBanner([join(stubDir, 'index.js')])).toThrow(/stub-readme-pkg@0\.4\.0/);

      const fontDir = join(nm, '@fontsource', 'inter');
      mkdirSync(fontDir, { recursive: true });
      writeFileSync(
        join(fontDir, 'package.json'),
        JSON.stringify({ name: '@fontsource/inter', version: '5.2.0', license: 'OFL-1.1' }),
      );
      const appPkgJson = join(dir, 'package.json');
      writeFileSync(appPkgJson, JSON.stringify({ name: 'test-app', version: '0.0.0' }));
      expect(() =>
        buildLicenseBanner([], { extraPackages: ['@fontsource/inter'], resolveFrom: appPkgJson }),
      ).toThrow(/@fontsource\/inter@5\.2\.0/);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it('embeds third-party license notices in dist/app.html, dist/viz-renderer.js, and panel-viewer', () => {
    const appHtml = readFileSync(resolve(distDir, 'app.html'), 'utf8');
    expect(appHtml).toContain('Third-party license notices');
    expect(appHtml).toContain('react@');
    expect(appHtml).toContain('@modelcontextprotocol/ext-apps@');
    expect(appHtml).toContain('@fontsource/inter@');
    expect(appHtml).toContain('SIL OPEN FONT LICENSE');
    expect(appHtml).not.toMatch(/\n \* License: /);

    const rendererJs = readFileSync(resolve(distDir, 'viz-renderer.js'), 'utf8');
    expect(rendererJs).toContain('Third-party license notices');
    expect(rendererJs).toContain('echarts@');
    expect(rendererJs).toContain('Apache ECharts');
    expect(rendererJs).toContain('topojson-client');
    expect(rendererJs).toContain('@grafana/ui@');
    expect(rendererJs).toContain('react-calendar@');
    expect(rendererJs).toContain('@react-aria/focus@');
    expect(rendererJs).toContain('@react-aria/dialog@');
    expect(rendererJs).toContain('is-mobile@');
    expect(rendererJs).toContain('Copyright (c) 2013 Julian Gruber');
    expect(rendererJs).toContain('string-hash@');
    expect(rendererJs).toContain('The Dark Sky Company');
    expect(rendererJs).not.toMatch(/\n \* License: /);

    const panelViewerHtml = readFileSync(resolve(distDir, '../../panel-viewer/dist/mcp-app.html'), 'utf8');
    expect(panelViewerHtml).toContain('Third-party license notices');
    expect(panelViewerHtml).not.toMatch(/\n \* License: /);
  });
});
