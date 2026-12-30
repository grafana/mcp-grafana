// @vitest-environment node
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { parsePin, sha256, tagVersion } from '../scripts/renderer.mjs';

const dir = join(__dirname, '..', 'node_modules/@grafana/viz-renderer');
const read = (name: string) => readFileSync(join(dir, name), 'utf8');

const pin = parsePin(readFileSync(join(__dirname, '../renderer/RENDERER'), 'utf8'));
const manifest = JSON.parse(read('renderer.manifest.json'));

describe('Renderer release', () => {
  it('matches the npm renderer and pinned chart metadata', () => {
    const pkg = JSON.parse(read('package.json'));
    expect(pkg.version).toBe(tagVersion(pin.tag));
    expect(manifest.version).toBe(pkg.version);
    expect(manifest.contractVersion).toBe(pin.contractVersion);
    for (const name of ['renderer.manifest.json', 'chart-options.json', 'icons.json', 'panel-specs.json']) {
      expect(sha256(read(name)), name).toBe(pin.files[name]);
    }
    expect(sha256(read('chart-options.json'))).toBe(manifest.chartOptionsSha256);
  });
});
