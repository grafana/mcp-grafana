import { fireEvent, screen } from '@testing-library/react';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { afterAll, describe, expect, it, vi } from 'vitest';

import { exposeSharedModules, SHARED_MODULES_GLOBAL } from '../app/sharedModules';
import icons from '../renderer/icons.json';
import { readVizFixture, vizSpecFixtureSets } from './vizFixtures';

type Renderer = typeof import('../renderer/renderer.js');

// uPlot, which @grafana/ui loads, reads matchMedia at import; jsdom has none.
window.matchMedia ??= (() => ({ matches: false, addEventListener() {}, removeEventListener() {} })) as never;

// Icons of icons.json that only a state with layout or a canvas shows: the close button, the Ask in chat link and the
// action button of a pinned tooltip.
const NOT_IN_JSDOM = ['unicons/times', 'unicons/link', 'unicons/comment-alt'];

// Icons of icons.json that the Renderer does not show: the compact time picker has no time shift buttons and no
// clipboard controls. Remove an entry when a Renderer release drops it from icons.json.
const UNUSED = ['unicons/angle-double-left', 'unicons/angle-double-right', 'unicons/clipboard-alt', 'unicons/copy'];

// Icons that the Renderer shows in states no fixture set reaches: an info notice and loading.
const NOT_IN_FIXTURES = [
  'unicons/info-circle', 'unicons/spinner',
  // Table column controls are absent from the chart fixtures.
  'unicons/arrow-down', 'unicons/arrow-up', 'unicons/ellipsis-v', 'unicons/eye', 'unicons/filter', 'unicons/text-fields',
];

const global = globalThis as Record<string, unknown>;

afterAll(() => {
  delete global.__grafanaVizRenderer;
  delete global[SHARED_MODULES_GLOBAL];
});

/** The icons in the document that have their SVG. Icon of @grafana/ui draws it only from the cache. */
const drawnIcons = () =>
  [...document.querySelectorAll('[data-testid^="icon-"]')]
    .filter((icon) => icon.querySelector('path'))
    .map((icon) => icon.getAttribute('data-testid')!.slice('icon-'.length));

/** Waits until the drawn icons stop changing, then returns them. */
async function settledIcons() {
  let last: string | undefined;
  return vi.waitFor(
    () => {
      const now = drawnIcons();
      const same = now.join() === last;
      last = now.join();
      expect(same).toBe(true);
      return now;
    },
    { interval: 25 }
  );
}

// delivery.7, in the states of delivery.8 that jsdom can show: the built Renderer resource fills its icon cache, then
// draws each fixture with and with no onRefresh, and opens the time picker. The narrow toolbar and the tooltip states
// need layout or a canvas, so they are left to the Renderer CI (delivery.8).
describe('dist/viz-renderer.js', () => {
  it('draws each icon of icons.json from its cache, with no other request', { timeout: 60_000 }, async () => {
    // jsdom has no canvas; ECharts then draws nothing, without an error for each chart.
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
    const requests: string[] = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      requests.push(input instanceof Request ? input.url : String(input));
      throw new Error('no network in the sandbox');
    });
    exposeSharedModules(globalThis);
    (0, eval)(readFileSync(join(__dirname, '..', 'dist', 'viz-renderer.js'), 'utf8'));
    const renderer = global.__grafanaVizRenderer as Renderer;

    const drawn = new Set<string>();
    const draw = async (set: string, refresh: boolean, openTimePicker = false) => {
      const el = document.createElement('div');
      document.body.append(el);
      const handle = renderer.render(el, readVizFixture(set, 'spec.json'), refresh ? { onRefresh() {} } : {});
      await vi.waitFor(() => expect(el.childElementCount).toBeGreaterThan(0));
      if (refresh) await vi.waitFor(() => expect(el.querySelector('[aria-label="Refresh"]')).not.toBeNull());
      if (openTimePicker) {
        fireEvent.click(el.querySelector('[data-testid="data-testid TimePicker Open Button"]')!);
        await vi.waitFor(() => expect(document.getElementById('TimeRangeSelector')).not.toBeNull());
        for (const icon of await settledIcons()) drawn.add(icon);
        // The calendar button is on the Absolute tab.
        fireEvent.click(screen.getByRole('tab', { name: 'Absolute' }));
        await vi.waitFor(() => expect(screen.queryAllByRole('button', { name: 'Open calendar' })).not.toHaveLength(0));
        for (const icon of await settledIcons()) drawn.add(icon);
        fireEvent.click(screen.getAllByRole('button', { name: 'Open calendar' })[0]);
      }
      for (const icon of await settledIcons()) drawn.add(icon);
      handle.destroy();
      el.remove();
    };

    for (const set of vizSpecFixtureSets) {
      await draw(set, false);
      await draw(set, true);
    }
    await draw('prometheus-line', true, true);

    const names = (keys: string[]) => keys.map((key) => key.slice(key.indexOf('/') + 1)).sort();
    const skipped = [...NOT_IN_JSDOM, ...UNUSED, ...NOT_IN_FIXTURES];
    expect([...drawn].sort()).toEqual(names(Object.keys(icons).filter((key) => !skipped.includes(key))));
    // Each icon comes from icons.json, so Icon requests none.
    expect(requests).toEqual([]);
  });
});
