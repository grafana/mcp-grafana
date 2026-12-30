import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { gunzipSync } from 'node:zlib';
import { afterAll, describe, expect, it, vi } from 'vitest';

import { readVizFixture } from './vizFixtures';

type Renderer = typeof import('@grafana/viz-renderer/standalone');

// uPlot, which @grafana/ui loads, reads matchMedia at import; jsdom has none.
window.matchMedia ??= (() => ({ matches: false, addEventListener() {}, removeEventListener() {} })) as never;

const global = globalThis as Record<string, unknown>;

afterAll(() => {
  delete global.__grafanaVizRenderer;
});

// Run the standalone resource without any host globals. jsdom can draw the legend without a canvas.
describe('dist/viz-renderer.js.gz', () => {
  const resource = readFileSync(join(__dirname, '..', 'dist', 'viz-renderer.js.gz'));

  it('uses a platform-independent gzip header for the content-addressed URI', () => {
    expect(resource[9]).toBe(255); // RFC 1952 OS field: unknown.
  });

  it('sets the Renderer global, draws a fixture without host modules or network requests', async () => {
    const fetch = vi.spyOn(globalThis, 'fetch');
    (0, eval)(gunzipSync(resource).toString('utf8'));

    const renderer = global.__grafanaVizRenderer as Renderer;
    expect(renderer.render).toBeTypeOf('function');

    const el = document.createElement('div');
    document.body.append(el);
    const handle = renderer.render(el, readVizFixture('prometheus-line', 'spec.json'));
    const legend = () => el.querySelectorAll('[data-testid^="data-testid VizLegend series"]');
    await vi.waitFor(() => expect(legend().length).toBeGreaterThan(0));

    handle.destroy();
    expect(fetch).not.toHaveBeenCalled();
  });
});
