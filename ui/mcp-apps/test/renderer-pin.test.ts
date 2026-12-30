// @vitest-environment node
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { parsePin, sha256, tagVersion } from '../scripts/renderer.mjs';

const dir = join(__dirname, '..', 'renderer');
const read = (name: string) => readFileSync(join(dir, name), 'utf8');

const pin = parsePin(read('RENDERER'));
const manifest = JSON.parse(read('renderer.manifest.json'));

describe('Renderer release', () => {
  it('matches the npm renderer and pinned chart metadata', () => {
    const pkg = JSON.parse(readFileSync(join(__dirname, '..', 'node_modules/@grafana/viz-renderer/package.json'), 'utf8'));
    expect(pkg.version).toBe(tagVersion(pin.tag));
    expect(manifest.version).toBe(pkg.version);
    expect(manifest.contractVersion).toBe(pin.contractVersion);
    expect(sha256(read('renderer.manifest.json'))).toBe(pin.files['renderer.manifest.json']);
    expect(sha256(read('chart-options.json'))).toBe(manifest.chartOptionsSha256);
  });
});
