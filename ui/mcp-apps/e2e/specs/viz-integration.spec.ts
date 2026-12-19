import { test, expect, type Page, type FrameLocator } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import args from '@grafana/viz-contract/fixtures/prometheus-line/args.json' with { type: 'json' };
import result from '@grafana/viz-contract/fixtures/prometheus-line/result.json' with { type: 'json' };
import staleArgs from '@grafana/viz-contract/fixtures/options-stale/args.json' with { type: 'json' };
import retryArgs from '@grafana/viz-contract/fixtures/options-stale/retry-args.json' with { type: 'json' };
import bucketArgs from '@grafana/viz-contract/fixtures/pick-histogram-buckets-time-series/args.json' with { type: 'json' };
import bucketResult from '@grafana/viz-contract/fixtures/pick-histogram-buckets-time-series/result.json' with { type: 'json' };

const browserErrors = new WeakMap<Page, string[]>();

const appFrame = (page: Page) => page.frameLocator('#app').frameLocator('iframe');
const events = async (page: Page, name: string) => (await page.locator('#log').innerText())
  .split('\n').filter(line => line.startsWith(`${name} `)).map(line => JSON.parse(line.slice(name.length + 1)));

/** Every option of the open chart picker is on screen: a click at its center lands on it, not clipped or cut off. */
async function expectOptionsOnScreen(app: FrameLocator) {
  const list = app.getByRole('listbox', { name: 'Chart' });
  await expect(list).toBeVisible();
  const hidden = await list.evaluate((ul) =>
    Array.from(ul.querySelectorAll('[role="option"]'))
      .filter((option) => {
        const r = option.getBoundingClientRect();
        return !option.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
      })
      .map((option) => option.textContent),
  );
  expect(hidden).toEqual([]);
}

async function rendered(app: FrameLocator) {
  await expect(app.getByTestId('viz-renderer')).toHaveAttribute('data-viz-state', 'ready');
  await expect.poll(() => app.locator('canvas').first().evaluate((canvas: HTMLCanvasElement) => {
    const pixels = canvas.getContext('2d')!.getImageData(0, 0, canvas.width, canvas.height).data;
    const colors = new Set<number>();
    for (let i = 0; i < pixels.length; i += 4) {
      if (pixels[i + 3]) colors.add((pixels[i] << 16) | (pixels[i + 1] << 8) | pixels[i + 2]);
    }
    return colors.size;
  })).toBeGreaterThan(10);
}

test.beforeEach(async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', error => errors.push(error.message));
  browserErrors.set(page, errors);
  await page.clock.setSystemTime(new Date('2026-09-25T16:24:38Z'));
});

test.afterEach(async ({ page }, info) => {
  await info.attach('browser-errors', { body: (browserErrors.get(page) ?? []).join('\n'), contentType: 'text/plain' });
  await info.attach('host-log', { body: await page.locator('#log').innerText(), contentType: 'text/plain' });
  expect(browserErrors.get(page)).toEqual([]);
});

test('strict opaque-origin sandbox renders with localStorage denied (renderer.6, renderer.8)', async ({ page }) => {
  await page.goto('/?sandbox=strict');
  const app = page.frameLocator('#app');
  await expect(page.locator('#app')).toHaveAttribute('sandbox', 'allow-scripts');
  await rendered(app);
  expect(await app.locator('body').evaluate(() => {
    try { localStorage.getItem('probe'); return 'allowed'; }
    catch (error) { return (error as DOMException).name; }
  })).toBe('SecurityError');
  await app.getByRole('button', { name: 'Refresh', exact: true }).click();
  await expect(app.getByText('Refreshed request rate')).toBeVisible();
  await rendered(app);
});

test('time picker sends range through bridge and updates model context (refresh.3, state.14)', async ({ page }) => {
  await page.goto('/');
  const app = appFrame(page);
  await rendered(app);
  await app.getByTestId('data-testid TimePicker Open Button').click();
  await app.getByText('6 hours', { exact: true }).click();
  await expect.poll(() => events(page, 'tool-call')).toEqual([
    expect.objectContaining({ name: 'render_grafana_app', arguments: {
      toolName: 'query_datasource', arguments: { ...args, from: 'now-6h', to: 'now' },
    } }),
  ]);
  await expect(app.getByText('Refreshed request rate')).toBeVisible();
  await rendered(app);
  await expect(app.getByRole('button', { name: 'Refresh', exact: true })).toBeEnabled();
  await expect.poll(() => events(page, 'model-context')).toContainEqual({ content: [{ type: 'text', text:
    expect.stringContaining(
      `The Grafana App shows a timeseries chart of data source ${args.datasourceUid}.\n` +
      'Time range of the arguments: now-6h to now.\n' +
      `Time range of the data: ${new Date(result.data.range.from).toISOString()} to ${new Date(result.data.range.to).toISOString()}.\n` +
      'State: ready.\n',
    ),
  }] });
  const context = (await events(page, 'model-context')).at(-1) as { content: Array<{ text: string }> };
  // state.53: the chart report follows the text of state.15.
  expect(context.content[0].text).toMatch(/\nOptions: \{/);
  expect(context.content[0].text).toContain('\nLegend: ');
  expect(context.content[0].text).toContain('\nSeries: ');
});

test('the model context of a ready chart has the chart report after a time range refresh (state.53)', async ({ page }) => {
  await page.goto('/');
  const app = appFrame(page);
  await rendered(app);
  await app.getByTestId('data-testid TimePicker Open Button').click();
  await app.getByText('6 hours', { exact: true }).click();
  await expect(app.getByText('Refreshed request rate')).toBeVisible();
  await rendered(app);
  await expect.poll(async () => {
    const last = (await events(page, 'model-context')).at(-1) as { content?: Array<{ text: string }> } | undefined;
    return last?.content?.[0]?.text ?? '';
  }).toMatch(/State: ready\.\nOptions: \{/);
});

test('a saved view returns after a remount with no tool call, and the model learns its range (#1845)', async ({ page }) => {
  await page.goto('/?view=remount');
  const app = appFrame(page);
  await rendered(app);
  await app.getByTestId('data-testid TimePicker Open Button').click();
  await app.getByText('6 hours', { exact: true }).click();
  await expect(app.getByText('Refreshed request rate')).toBeVisible();
  await rendered(app);

  // A reload is a remount: the host gives the tool call and its first result again, with the same view id.
  await page.reload();
  await rendered(app);
  await expect(app.getByText('Refreshed request rate')).toBeVisible();
  await expect.poll(() => events(page, 'model-context')).toContainEqual({ content: [{ type: 'text', text:
    expect.stringContaining('Time range of the arguments: now-6h to now.'),
  }] });
  expect(await events(page, 'tool-call')).toEqual([]);

  // A picked chart returns too.
  await app.getByRole('button', { name: 'Chart: Time series' }).click();
  await app.getByRole('option', { name: 'Bar chart' }).click();
  await expect(app.getByRole('button', { name: 'Chart: Bar chart' })).toBeVisible();
  await page.reload();
  await rendered(app);
  await expect(app.getByRole('button', { name: 'Chart: Bar chart' })).toBeVisible();
  expect(await events(page, 'tool-call')).toEqual([]);
});

test('chart picker is at the start of the Renderer toolbar, on the row of Refresh (renderer.81)', async ({ page }, info) => {
  await page.goto('/');
  const app = appFrame(page);
  await rendered(app);
  const picker = app.getByRole('button', { name: 'Chart: Time series' });
  const refresh = app.getByRole('button', { name: 'Refresh', exact: true });
  const timePicker = app.getByTestId('data-testid TimePicker Open Button');
  const sameRow = async () => {
    const [p, r, t] = [(await picker.boundingBox())!, (await refresh.boundingBox())!, (await timePicker.boundingBox())!];
    expect(Math.abs((p.y + p.height / 2) - (r.y + r.height / 2))).toBeLessThan(2);
    expect(p.x + p.width).toBeLessThanOrEqual(t.x);
    const frame = (await page.locator('#app').boundingBox())!;
    expect(r.x + r.width).toBeLessThanOrEqual(frame.x + frame.width);
  };
  await sameRow();
  await expect(app.locator('header').getByRole('button', { name: /^Chart:/ })).toHaveCount(0);
  await info.attach('toolbar', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });

  await picker.click();
  await expectOptionsOnScreen(app);
  // The trigger matches the Renderer toolbar typography and corners despite its button reset.
  const look = (el: Element) => {
    const s = getComputedStyle(el);
    return [s.fontFamily, s.fontSize, s.fontWeight, s.lineHeight, s.letterSpacing, s.color, s.borderRadius];
  };
  expect(await picker.evaluate(look)).toEqual(await refresh.evaluate(look));
  await app.getByRole('option', { name: 'Bar chart' }).click();
  await expect(app.getByRole('button', { name: 'Chart: Bar chart' })).toBeVisible();
  await rendered(app);

  // The narrow width of the chat panel.
  await page.getByRole('button', { name: 'Resize', exact: true }).click();
  await expect(page.locator('#app')).toHaveCSS('width', '520px');
  await expect(app.getByRole('button', { name: 'Chart: Bar chart' })).toBeVisible();
  const [p, r] = [(await app.getByRole('button', { name: 'Chart: Bar chart' }).boundingBox())!, (await refresh.boundingBox())!];
  expect(Math.abs((p.y + p.height / 2) - (r.y + r.height / 2))).toBeLessThan(2);
  const frame = (await page.locator('#app').boundingBox())!;
  expect(r.x + r.width).toBeLessThanOrEqual(frame.x + frame.width);
  await app.getByRole('button', { name: 'Chart: Bar chart' }).click();
  await expectOptionsOnScreen(app);
  await info.attach('toolbar-narrow', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
});

test('the toolbar and the chart sit on the card, in the dark theme too', async ({ page }, info) => {
  await page.goto('/');
  const app = appFrame(page);
  await rendered(app);
  await page.getByRole('button', { name: 'Toggle theme' }).click();
  await expect(app.locator('article[data-color-mode]')).toHaveAttribute('data-color-mode', 'dark');
  // The first background that an element has or shows through from an ancestor.
  const shownBackground = (el: Element) => {
    for (let at: Element | null = el; at; at = at.parentElement) {
      const color = getComputedStyle(at).backgroundColor;
      if (color !== 'rgba(0, 0, 0, 0)' && color !== 'transparent') return color;
    }
    return '';
  };
  const card = await app.getByTestId('viz-renderer').evaluate(shownBackground);
  // Behind the Refresh button, not the button itself.
  const refresh = app.getByRole('button', { name: 'Refresh', exact: true });
  expect(await refresh.locator('xpath=..').evaluate(shownBackground)).toBe(card);
  expect(await app.locator('canvas').first().evaluate(shownBackground)).toBe(card);
  await info.attach('toolbar-dark', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
});

test('chart picker menu, on the body, takes the color mode of the shell, not of the root', async ({ page }, info) => {
  await page.goto('/');
  const app = appFrame(page);
  await rendered(app);
  await page.getByRole('button', { name: 'Toggle theme' }).click();
  const shell = app.locator('article[data-color-mode]');
  await expect(shell).toHaveAttribute('data-color-mode', 'dark');
  // The App themes the root too; a page that embeds the shell from the package may not.
  await app.locator('html').evaluate((el) => el.removeAttribute('data-color-mode'));

  await app.getByRole('button', { name: 'Chart: Time series' }).click();
  const list = app.getByRole('listbox', { name: 'Chart' });
  await expect(list).toBeVisible();
  // The menu draws with the shell's tokens, not the light ones of the root.
  const look = (el: Element) => {
    const s = getComputedStyle(el);
    return [s.getPropertyValue('--mcp-background'), s.getPropertyValue('--mcp-foreground')];
  };
  const dark = await shell.evaluate(look);
  expect(dark).not.toEqual(await app.locator('html').evaluate(look));
  expect(await list.evaluate(look)).toEqual(dark);
  await info.attach('menu-dark', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
});

test('save form, on the body, takes the color mode of the shell, not of the root', async ({ page }, info) => {
  await page.goto('/?save=available');
  const app = appFrame(page);
  await rendered(app);
  await page.getByRole('button', { name: 'Toggle theme' }).click();
  const shell = app.locator('article[data-color-mode]');
  await expect(shell).toHaveAttribute('data-color-mode', 'dark');
  await app.locator('html').evaluate((el) => el.removeAttribute('data-color-mode'));

  await app.getByRole('button', { name: 'Save', exact: true }).click();
  const form = app.getByRole('dialog', { name: 'Save to a dashboard' });
  await expect(form).toBeVisible();
  const look = (el: Element) => {
    const s = getComputedStyle(el);
    return [s.getPropertyValue('--mcp-background'), s.getPropertyValue('--mcp-foreground')];
  };
  const dark = await shell.evaluate(look);
  expect(dark).not.toEqual(await app.locator('html').evaluate(look));
  expect(await form.evaluate(look)).toEqual(dark);
  await info.attach('save-form-dark', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
});

test('chart picker works from the keyboard, in the tab order of the toolbar', async ({ page }) => {
  await page.goto('/');
  const app = appFrame(page);
  await rendered(app);
  const picker = app.getByRole('button', { name: 'Chart: Time series' });
  await picker.focus();
  await page.keyboard.press('Enter');
  await expect(app.getByRole('option', { name: 'Time series' })).toBeFocused();
  await page.keyboard.press('ArrowDown');
  const next = app.getByRole('option').nth(1);
  await expect(next).toBeFocused();
  const name = (await next.textContent())!;
  await page.keyboard.press('Enter');
  const picked = app.getByRole('button', { name: `Chart: ${name}` });
  await expect(picked).toBeFocused();
  await expect(app.getByRole('listbox')).toHaveCount(0);
  await rendered(app);

  // Escape closes with no pick; Tab from the menu goes on to the control after the picker, as from the trigger.
  await page.keyboard.press('Enter');
  await page.keyboard.press('Escape');
  await expect(app.getByRole('listbox')).toHaveCount(0);
  await expect(picked).toBeFocused();
  await page.keyboard.press('Tab');
  const afterPicker = await app.locator(':focus').evaluate((el) => el.outerHTML);
  expect(afterPicker).not.toContain('Chart:');
  await picked.focus();
  await page.keyboard.press('Enter');
  await page.keyboard.press('Tab');
  await expect(app.getByRole('listbox')).toHaveCount(0);
  expect(await app.locator(':focus').evaluate((el) => el.outerHTML)).toBe(afterPicker);
});

test('failed refresh preserves chart and successful retry clears error (refresh.5, refresh.11)', async ({ page }) => {
  await page.goto('/?refresh=fail-once');
  const app = appFrame(page);
  await rendered(app);
  const refresh = app.getByRole('button', { name: 'Refresh', exact: true });
  await refresh.click();
  await expect(app.getByText(/The data source did not answer/)).toBeVisible();
  await rendered(app);
  await expect(app.getByText('Refreshed request rate')).toHaveCount(0);
  await expect(refresh).toBeEnabled();
  await refresh.click();
  await expect(app.getByText('Refreshed request rate')).toBeVisible();
  await expect(app.getByText(/The data source did not answer/)).toHaveCount(0);
  await expect(refresh).toBeEnabled();
  await rendered(app);
  await expect.poll(() => events(page, 'tool-call')).toHaveLength(2);
});

test('a refresh that gets invalid-options calls again with no options and says so (refresh.19)', async ({ page }, info) => {
  await page.goto('/?refresh=invalid-options');
  const app = appFrame(page);
  await rendered(app);
  const refresh = app.getByRole('button', { name: 'Refresh', exact: true });
  await refresh.click();
  await expect(app.getByText('Refreshed request rate')).toBeVisible();
  await rendered(app);
  const refreshes = async () => (await events(page, 'tool-call')).map((call) => call.arguments.arguments);
  await expect.poll(refreshes).toEqual([staleArgs, retryArgs]);
  const dropped = 'The options of this chart are not valid now. The chart shows with its default options.';
  // The Renderer gets the notice, and labels its notice icon with the message (state.7). The test does not ask for a
  // visible icon: Renderer v0.22.1 draws info-circle for this notice, and its icons.json does not have that icon.
  const notice = app.getByRole('note', { name: dropped });
  await expect(notice).toBeAttached();
  await info.attach('options-dropped', { body: await page.screenshot(), contentType: 'image/png' });
  // The model reads the notice too (state.14).
  await expect.poll(async () => JSON.stringify(await events(page, 'model-context'))).toContain(dropped);

  // The App does not keep the options, and the notice is of that refresh only.
  await expect(refresh).toBeEnabled();
  await refresh.click();
  await expect.poll(refreshes).toEqual([staleArgs, retryArgs, retryArgs]);
  await expect(notice).toHaveCount(0);
});

test('a save sends the options only with the chart of the model on screen (tool.36)', async ({ page }) => {
  // With refresh=invalid-options, the arguments of the chart have options.
  await page.goto('/?refresh=invalid-options&save=available');
  const app = appFrame(page);
  await rendered(app);
  const pick = async (from: string, to: string) => {
    await app.getByRole('button', { name: `Chart: ${from}` }).click();
    await app.getByRole('option', { name: to, exact: true }).click();
    await rendered(app);
  };
  const save = async (title: string) => {
    await app.getByRole('button', { name: 'Save', exact: true }).click();
    const form = app.getByRole('dialog', { name: 'Save to a dashboard' });
    await form.getByRole('textbox', { name: 'Title' }).fill(title);
    await form.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(form).toHaveCount(0);
  };
  const saved = async () => (await events(page, 'tool-call'))
    .filter((call) => call.name === 'save_chart').map(({ arguments: a }) => a.chart);

  await pick('Time series', 'Bar chart');
  await save('Bars');
  // After a switch back, the chart of the model still shows its options, so the save has them.
  await pick('Bar chart', 'Time series');
  await save('Lines');
  await expect.poll(saved).toEqual([{ ...retryArgs, type: 'barchart' }, staleArgs]);
});

test('a heatmap of buckets saves the heatmap queries, and an alternative the queries of the arguments (save.48)', async ({ page }, info) => {
  await page.goto('/?set=pick-histogram-buckets-time-series&save=available');
  const app = appFrame(page);
  await rendered(app);
  await info.attach('histogram-heatmap', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
  const save = async (title: string) => {
    await app.getByRole('button', { name: 'Save', exact: true }).click();
    const form = app.getByRole('dialog', { name: 'Save to a dashboard' });
    await form.getByRole('textbox', { name: 'Title' }).fill(title);
    await form.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(form).toHaveCount(0);
  };
  const saved = async () => (await events(page, 'tool-call'))
    .filter((call) => call.name === 'save_chart').map(({ arguments: a }) => a.chart);

  await save('Heatmap');
  await app.getByRole('button', { name: 'Chart: Heatmap' }).click();
  await app.getByRole('option', { name: 'Time series', exact: true }).click();
  await rendered(app);
  await save('Lines');
  await expect.poll(saved).toEqual([
    { ...bucketArgs, type: 'heatmap', queries: bucketResult.queries },
    { ...bucketArgs, type: 'timeseries' },
  ]);
});

test('real Go tool result renders and refreshes through MCP', async ({ page }) => {
  const datasourceUid = `e2e-${randomUUID()}`;
  await page.goto(`/?scenario=go&datasource=${datasourceUid}`);
  const app = appFrame(page);
  await rendered(app);
  await expect(app.getByText('Go integration chart')).toBeVisible();
  // The chip shows the name that the fake Grafana gives, and keeps the UID in its tooltip.
  const chip = app.getByRole('region', { name: 'Query' }).getByTitle(datasourceUid, { exact: true });
  await expect(chip).toHaveText(`E2E ${datasourceUid}`);
  const expectedRequest = {
    from: String(result.data.range.from), to: String(result.data.range.to),
    queries: args.queries.map(query => ({ ...query, datasource: { uid: datasourceUid }, maxDataPoints: 1000, intervalMs: 1000 })),
  };
  await expect.poll(() => events(page, 'grafana-requests')).toEqual([[expectedRequest]]);
  const [initial] = await events(page, 'go-result');
  expect(initial.isError).not.toBe(true);
  expect(initial.structuredContent).toMatchObject({
    chart: 'timeseries', panel: { ...result.panel, title: 'Go integration chart' }, datasourceName: `E2E ${datasourceUid}`,
    data: { range: result.data.range, results: result.data.results },
  });
  await app.getByRole('button', { name: 'Refresh', exact: true }).click();
  await expect.poll(() => events(page, 'grafana-requests')).toEqual([[expectedRequest], [expectedRequest, expectedRequest]]);
  await expect(app.getByRole('button', { name: 'Refresh', exact: true })).toBeEnabled();
  await rendered(app);
});

// Exercise browser-only overlay states that the jsdom icon tests cannot render.
test('interactive chart controls render icons without network requests (delivery.7, delivery.8)', async ({ page }) => {
  await page.addInitScript(() => {
    const diagnostics = window as unknown as { cspViolations: string[] };
    diagnostics.cspViolations = [];
    document.addEventListener('securitypolicyviolation', event => {
      diagnostics.cspViolations.push(`${event.effectiveDirective}: ${event.blockedURI}`);
    });
  });
  const requests: string[] = [];
  page.on('request', request => {
    if (request.frame().parentFrame()?.parentFrame()) requests.push(request.url());
  });
  await page.goto('/');
  const app = appFrame(page);
  await rendered(app);
  await page.getByRole('button', { name: 'Resize', exact: true }).click();
  await expect(page.locator('#app')).toHaveCSS('width', '520px');
  await app.getByTestId('data-testid TimePicker Open Button').click();
  await expect(app.locator('#TimeRangeSelector')).toBeVisible();
  await app.getByRole('tab', { name: 'Absolute' }).click();
  expect(await app.locator('body').evaluate(body => body.style.minHeight)).toBe('');
  await expect(app.getByRole('button', { name: 'Open calendar' }).first().locator('svg path')).not.toHaveCount(0);
  await page.keyboard.press('Escape');
  const canvas = app.locator('canvas').first();
  const bounds = (await canvas.boundingBox())!;
  // Inside the plot of the fixed fixture; no ECharts internals or synthetic events.
  const point = { x: bounds.width * 0.4, y: bounds.height * 0.25 };
  await canvas.hover({ position: point });
  await expect(app.getByText('2026-09-25 16:14:00', { exact: true })).toBeVisible();
  await canvas.click({ position: point });
  await expect(app.getByTestId('icon-times')).toBeVisible();
  await expect(app.getByTestId('icon-times').locator('path')).not.toHaveCount(0);
  await app.getByRole('button', { name: 'Close', exact: true }).click();
  await app.getByRole('button', { name: /Edit color for/ }).first().click();
  await expect(app.getByRole('tab', { name: 'Colors', exact: true })).toBeVisible();
  await expect(app.getByRole('button', { name: 'red color', exact: true })).toBeVisible();
  await expect.poll(() => app.locator('[data-testid^="icon-"]').evaluateAll(icons =>
    icons.filter(icon => !icon.querySelector('path, circle, rect, line, polyline, polygon')).map(icon => icon.getAttribute('data-testid'))
  )).toEqual([]);
  expect(requests).toEqual([]);
  expect(await app.locator('body').evaluate(() => (window as unknown as { cspViolations: string[] }).cspViolations)).toEqual([]);
});

test('Save in the Renderer toolbar saves the chart to a dashboard and links to it (save.47 to save.50)', async ({ page }, info) => {
  await page.goto('/?save=available');
  const app = appFrame(page);
  await rendered(app);
  const save = app.getByRole('button', { name: 'Save', exact: true });
  const picker = app.getByRole('button', { name: 'Chart: Time series' });
  const [s, p] = [(await save.boundingBox())!, (await picker.boundingBox())!];
  expect(Math.abs((s.y + s.height / 2) - (p.y + p.height / 2))).toBeLessThan(2);
  expect(p.x + p.width).toBeLessThanOrEqual(s.x);

  // The narrow width of the chat panel: the form stays in the frame.
  await page.getByRole('button', { name: 'Resize', exact: true }).click();
  await save.click();
  const form = app.getByRole('dialog', { name: 'Save to a dashboard' });
  await expect(form).toBeVisible();
  await expect(form.getByRole('textbox', { name: 'Title' })).toBeFocused();
  const [f, frame] = [(await form.boundingBox())!, (await page.locator('#app').boundingBox())!];
  expect(f.x).toBeGreaterThanOrEqual(frame.x);
  expect(f.x + f.width).toBeLessThanOrEqual(frame.x + frame.width);
  await page.keyboard.press('Escape');
  await expect(form).toHaveCount(0);
  await expect(save).toBeFocused();

  await save.click();
  await form.getByRole('radio', { name: 'Existing dashboard' }).check();
  await form.getByRole('option', { name: /HTTP overview/ }).click();
  await info.attach('save-form', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
  await form.getByRole('button', { name: 'Save', exact: true }).click();

  const saves = async () => (await events(page, 'tool-call'))
    .filter((call) => call.name === 'save_chart').map(({ name, arguments: a }) => ({ name, arguments: a }));
  await expect.poll(saves).toEqual([
    { name: 'save_chart', arguments: { dashboardUid: 'save-target', chart: { ...args, type: 'timeseries' } } },
  ]);
  await expect(form).toHaveCount(0);
  await expect(app.getByText(/Saved to HTTP overview\./)).toBeVisible();
  await expect(app.getByText(/Options not saved: options\.animation\.enabled/)).toBeVisible();
  await info.attach('saved', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
  await app.getByRole('button', { name: 'Open dashboard' }).click();
  await expect.poll(() => events(page, 'open-link')).toEqual([
    { url: 'http://localhost:3000/d/save-target?from=now-15m&to=now' },
  ]);
});

test('Enter in a search of the save form does not save', async ({ page }) => {
  await page.goto('/?save=available');
  const app = appFrame(page);
  await rendered(app);
  await app.getByRole('button', { name: 'Save', exact: true }).click();
  const form = app.getByRole('dialog', { name: 'Save to a dashboard' });
  await form.getByRole('textbox', { name: 'Title' }).fill('Mine');
  await form.getByRole('searchbox', { name: 'Search folders' }).press('Enter');
  await form.getByRole('radio', { name: 'Existing dashboard' }).check();
  await form.getByRole('option', { name: /HTTP overview/ }).click();
  const search = form.getByRole('searchbox', { name: 'Search dashboards' });
  await search.fill('http');
  await search.press('Enter');
  // The search answers, and the form stays open with no save.
  await expect(form.getByRole('option', { name: /HTTP overview/ })).toBeVisible();
  await expect(form).toBeVisible();
  expect((await events(page, 'tool-call')).filter((call) => call.name === 'save_chart')).toEqual([]);
});

test('no Save control for a result with no save (save.58)', async ({ page }) => {
  await page.goto('/');
  const app = appFrame(page);
  await rendered(app);
  await expect(app.getByRole('button', { name: 'Chart: Time series' })).toBeVisible();
  await expect(app.getByRole('button', { name: 'Save', exact: true })).toHaveCount(0);
});

test('a save that gets invalid-options saves again with no options and says so (save.51)', async ({ page }) => {
  await page.goto('/?save=available&save-answer=invalid-options');
  const app = appFrame(page);
  await rendered(app);
  await app.getByRole('button', { name: 'Save', exact: true }).click();
  const form = app.getByRole('dialog', { name: 'Save to a dashboard' });
  await form.getByRole('textbox', { name: 'Title' }).fill('HTTP requests');
  await form.getByRole('button', { name: 'Save', exact: true }).click();

  const saves = async () => (await events(page, 'tool-call'))
    .filter((call) => call.name === 'save_chart').map(({ arguments: a }) => a);
  await expect.poll(saves).toEqual([
    { title: 'HTTP requests', chart: { ...args, type: 'timeseries' } },
    { title: 'HTTP requests', chart: { ...args, type: 'timeseries' } },
  ]);
  await expect(form).toHaveCount(0);
  await expect(app.getByText(/Saved to HTTP requests\./)).toBeVisible();
  await expect(app.getByText('The options of this chart are not valid now. The panel has the default options.')).toBeVisible();
});

test('the banner of a refused save closes with Close (save.53)', async ({ page }) => {
  await page.goto('/?save=available&save-answer=refuse');
  const app = appFrame(page);
  await rendered(app);
  await app.getByRole('button', { name: 'Save', exact: true }).click();
  const form = app.getByRole('dialog', { name: 'Save to a dashboard' });
  await form.getByRole('textbox', { name: 'Title' }).fill('HTTP requests');
  await form.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(form.getByRole('alert')).toBeVisible();
  await form.getByRole('button', { name: 'Cancel' }).click();
  const banner = app.getByText('The App could not save the chart. Ask in the chat to save it.');
  await expect(banner).toBeVisible();
  await expect(app.getByRole('button', { name: 'Send to chat' })).toHaveCount(0);
  // With no action, no empty track keeps a second gap before Close or a row under the message, also when narrow.
  const close = app.getByRole('button', { name: 'Close' });
  const alert = close.locator('..');
  const fits = async () => {
    const [a, c, m] = await Promise.all([alert, close, banner].map(async (l) => (await l.boundingBox())!));
    expect(c.x - (m.x + m.width)).toBeLessThanOrEqual(9);
    expect(a.y + a.height - Math.max(m.y + m.height, c.y + c.height)).toBeLessThanOrEqual(9);
  };
  await fits();
  await page.getByRole('button', { name: 'Resize', exact: true }).click();
  await fits();
  await close.click();
  await expect(banner).toHaveCount(0);
  expect(await events(page, 'message')).toEqual([]);
});

test('a refused save goes to the chat only when the user asks (save.53, save.54)', async ({ page }, info) => {
  await page.goto('/?save=available&save-answer=refuse');
  const app = appFrame(page);
  await rendered(app);
  await app.getByRole('button', { name: 'Save', exact: true }).click();
  const form = app.getByRole('dialog', { name: 'Save to a dashboard' });
  await form.getByRole('textbox', { name: 'Title' }).fill('HTTP requests');
  // The folder search answers while the Host refuses only save_chart.
  await expect(form.getByRole('option', { name: 'Ops' })).toBeVisible();
  await form.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(form.getByRole('alert')).toHaveText('The App could not save the chart. Ask in the chat to save it.');
  expect(await events(page, 'message')).toEqual([]);
  await info.attach('refused-save', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });

  await form.getByRole('button', { name: 'Send to chat' }).click();
  await expect(form).toHaveCount(0);
  await expect.poll(() => events(page, 'message')).toHaveLength(1);
  const [message] = await events(page, 'message');
  expect(message.role).toBe('user');
  const text: string = message.content[0].text;
  expect(JSON.parse(text.split('Arguments: ')[1])).toEqual({ title: 'HTTP requests', chart: { ...args, type: 'timeseries' } });
});

test('Save opens a menu of targets, and saves the chart to a notebook', async ({ page }, info) => {
  await page.goto('/?save=available&save-notebook');
  const app = appFrame(page);
  await rendered(app);
  const save = app.getByRole('button', { name: 'Save', exact: true });
  await save.click();
  const menu = app.getByRole('menu', { name: 'Save to' });
  await expect(menu).toBeVisible();
  await expect(menu.getByRole('menuitem', { name: 'To dashboard' })).toBeFocused();
  await info.attach('save-menu', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });

  // From the keyboard: down to the notebook, and into its form.
  await page.keyboard.press('ArrowDown');
  await expect(menu.getByRole('menuitem', { name: 'To notebook' })).toBeFocused();
  await page.keyboard.press('Enter');
  const form = app.getByRole('dialog', { name: 'Save to a notebook' });
  await expect(form).toBeVisible();
  await expect(menu).toHaveCount(0);
  await expect(form.getByRole('textbox', { name: 'Title' })).toBeFocused();
  await expect(form.getByRole('listbox', { name: 'Folders' })).toHaveCount(0);

  // Back to the menu, and to the dashboard form.
  await form.getByRole('button', { name: 'Back to the targets' }).click();
  await menu.getByRole('menuitem', { name: 'To dashboard' }).click();
  await expect(app.getByRole('dialog', { name: 'Save to a dashboard' })).toBeVisible();
  await app.getByRole('button', { name: 'Back to the targets' }).click();
  await menu.getByRole('menuitem', { name: 'To notebook' }).click();

  await form.getByRole('radio', { name: 'Existing notebook' }).check();
  await form.getByRole('searchbox', { name: 'Search notebooks' }).fill('error');
  await expect(form.getByRole('option', { name: 'Latency investigation' })).toHaveCount(0);
  await form.getByRole('option', { name: 'Error budget' }).click();
  await info.attach('save-notebook-form', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
  await form.getByRole('button', { name: 'Save', exact: true }).click();

  const saves = async () => (await events(page, 'tool-call'))
    .filter((call) => call.name === 'save_chart').map(({ arguments: a }) => a);
  await expect.poll(saves).toEqual([{ notebookUid: 'nb-2', chart: { ...args, type: 'timeseries' } }]);
  await expect(form).toHaveCount(0);
  await expect(app.getByText(/Saved to Error budget\./)).toBeVisible();
  // The message, Open notebook and Close sit level on one line.
  const banner = app.getByRole('status').filter({ hasText: 'Saved to Error budget.' });
  const middle = async (l: typeof banner) => { const b = (await l.boundingBox())!; return b.y + b.height / 2; };
  const line = await middle(banner);
  expect(Math.abs(line - await middle(app.getByRole('button', { name: 'Close' })))).toBeLessThan(2);
  expect(Math.abs(line - await middle(app.getByRole('button', { name: 'Open notebook' })))).toBeLessThan(2);
  await info.attach('saved-notebook', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
  await app.getByRole('button', { name: 'Open notebook' }).click();
  await expect.poll(() => events(page, 'open-link')).toEqual([
    { url: 'http://localhost:3000/notebooks/nb-2?from=now-15m&to=now' },
  ]);
});

test('a notebook save with an unreadable result tells the user to check the notebook', async ({ page }, info) => {
  await page.goto('/?save=available&save-notebook&save-answer=unreadable');
  const app = appFrame(page);
  await rendered(app);
  await app.getByRole('button', { name: 'Save', exact: true }).click();
  await app.getByRole('menu').getByRole('menuitem', { name: 'To notebook' }).click();
  const form = app.getByRole('dialog', { name: 'Save to a notebook' });
  await form.getByRole('radio', { name: 'Existing notebook' }).check();
  await form.getByRole('searchbox', { name: 'Search notebooks' }).fill('error');
  await form.getByRole('option', { name: 'Error budget' }).click();
  await form.getByRole('button', { name: 'Save', exact: true }).click();
  const alert = form.getByRole('alert');
  await expect(alert).toContainText('Check the notebook before you save again.');
  await expect(alert).not.toContainText('dashboard');
  await info.attach('save-notebook-unreadable', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
});

test('Ask in chat in the query block sends the queries to the chat (state.38, state.39)', async ({ page }) => {
  await page.goto('/');
  const app = appFrame(page);
  await rendered(app);
  await app.getByRole('button', { name: 'Explain' }).click();
  await expect.poll(() => events(page, 'message')).toHaveLength(1);
  const [message] = await events(page, 'message');
  expect(message.role).toBe('user');
  expect(message.content).toEqual([{ type: 'text', text: expect.stringContaining(`Explain the queries ${JSON.stringify(args.queries).slice(0, 20)}`) }]);
  expect(message.content[0].text).toContain(`of the data source ${JSON.stringify(args.datasourceUid)}`);
});

test('toolbar popovers dismiss outside and switch with one click', async ({ page }) => {
  await page.goto('/?save=available');
  const app = appFrame(page);
  await rendered(app);
  const picker = app.getByRole('button', { name: 'Chart: Time series' });
  const save = app.getByRole('button', { name: 'Save', exact: true });
  const form = app.getByRole('dialog', { name: 'Save to a dashboard' });
  const time = app.getByTestId('data-testid TimePicker Open Button');
  await picker.click();
  await expect(app.getByRole('option', { name: 'Bar chart' })).toBeVisible();
  await save.click();
  await expect(form).toBeVisible();
  await expect(app.getByRole('option', { name: 'Bar chart' })).toHaveCount(0);
  await form.getByRole('textbox', { name: 'Title' }).fill('Keep my draft');
  await picker.click();
  await expect(app.getByRole('option', { name: 'Bar chart' })).toBeVisible();
  await expect(form).toHaveCount(0);
  await save.click();
  await expect(form).toBeVisible();
  await expect(form.getByRole('textbox', { name: 'Title' })).toHaveValue('Keep my draft');
  await time.click();
  await expect(form).toHaveCount(0);
  await expect(app.getByPlaceholder('Type quick ranges e.g. 3h')).toBeVisible();
  await save.click();
  await expect(form).toBeVisible();
  await expect(app.getByPlaceholder('Type quick ranges e.g. 3h')).toHaveCount(0);
  await time.click();
  await expect(app.getByPlaceholder('Type quick ranges e.g. 3h')).toBeVisible();
  await app.getByRole('button', { name: 'Download debug report' }).click();
  await expect(app.getByRole('dialog', { name: 'Debug report' })).toBeVisible();
  await expect(app.getByPlaceholder('Type quick ranges e.g. 3h')).toHaveCount(0);
});

test('Download debug report tells the user what the file has, and downloads it with no data values (state.46 to state.51)', async ({ page }, info) => {
  await page.goto('/?download=available');
  const app = appFrame(page);
  await rendered(app);
  const trigger = app.getByRole('button', { name: 'Download debug report' });
  const dialog = app.getByRole('dialog', { name: 'Debug report' });

  // The narrow width of the chat panel: the dialog stays in the frame.
  await page.getByRole('button', { name: 'Resize', exact: true }).click();
  await trigger.click();
  await expect(dialog).toBeVisible();
  await expect(dialog.getByText(/The file has the Grafana address, the query and label values/)).toBeVisible();
  const values = dialog.getByRole('checkbox', { name: 'Include data values' });
  await expect(values).not.toBeChecked();
  const [d, frame] = [(await dialog.boundingBox())!, (await page.locator('#app').boundingBox())!];
  expect(d.x).toBeGreaterThanOrEqual(frame.x);
  expect(d.x + d.width).toBeLessThanOrEqual(frame.x + frame.width);
  await info.attach('debug-report-dialog', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(trigger).toBeFocused();

  // With data values on, the dialog says so; the next report starts with them off again (state.49, state.50).
  await trigger.click();
  await values.check();
  await expect(dialog.getByText('The file also has the values of the data.')).toBeVisible();
  await dialog.getByRole('button', { name: 'Close' }).click();
  await trigger.click();
  await expect(values).not.toBeChecked();

  await dialog.getByRole('button', { name: 'Download', exact: true }).click();
  await expect.poll(async () => (await events(page, 'download-file')).length).toBe(1);
  const [{ contents }] = await events(page, 'download-file');
  expect(contents).toHaveLength(1);
  expect(contents[0].resource).toMatchObject({ uri: 'file:///grafana-chart-debug-report.json', mimeType: 'application/json' });
  const report = JSON.parse(contents[0].resource.text);
  expect(report.dataValues).toBe(false);
  expect(report.state).toMatchObject({ state: 'ready' });
  expect(report.args).toEqual(args);
  for (const result of Object.values(report.spec.data.results) as Array<{ frames: Array<{ fields: object[] }> }>) {
    for (const f of result.frames) for (const field of f.fields) expect(field).toHaveProperty('valueCount');
  }
  await expect(dialog).toHaveCount(0);
  // state.52: the report goes to no message and no model context.
  for (const name of ['message', 'model-context']) {
    for (const event of await events(page, name)) expect(JSON.stringify(event)).not.toContain('"dataValues"');
  }
});

test('Save > Download as PNG saves the image of the Renderer, and tells the model nothing', async ({ page }, info) => {
  await page.goto('/?download=available&save=available');
  const app = appFrame(page);
  await rendered(app);
  await app.getByRole('button', { name: 'Save', exact: true }).click();
  const menu = app.getByRole('menu', { name: 'Save to' });
  await expect(menu.getByRole('menuitem')).toHaveText(['To dashboard', 'Download as PNG']);
  await info.attach('save-menu', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
  await menu.getByRole('menuitem', { name: 'Download as PNG' }).click();
  await expect(menu).toHaveCount(0);
  await expect.poll(async () => (await events(page, 'download-file')).length).toBe(1);
  const [{ contents }] = await events(page, 'download-file');
  expect(contents).toHaveLength(1);
  expect(contents[0].resource).toMatchObject({ uri: 'file:///grafana-echartscartesian-panel.png', mimeType: 'image/png' });
  const png = Buffer.from(contents[0].resource.blob, 'base64');
  expect(png.subarray(0, 8)).toEqual(Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]));
  expect(png.readUInt32BE(16)).toBeGreaterThan(0);
  expect(png.readUInt32BE(20)).toBeGreaterThan(0);
  await expect(app.getByRole('alert')).toHaveCount(0);
  for (const event of await events(page, 'model-context')) expect(JSON.stringify(event)).not.toContain('image/png');
});

test('Save has no Download as PNG when the host cannot save files', async ({ page }) => {
  await page.goto('/?save=available');
  const app = appFrame(page);
  await rendered(app);
  // With the dashboard as the only target, Save opens its form, as before.
  await app.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(app.getByRole('dialog', { name: 'Save to a dashboard' })).toBeVisible();
  await expect(app.getByRole('menuitem', { name: 'Download as PNG' })).toHaveCount(0);
});

for (const download of ['none', 'refused']) {
  test(`Download debug report shows the report in a text box when the host download is ${download} (state.51)`, async ({ page }, info) => {
    await page.goto(download === 'none' ? '/' : '/?download=refused');
    const app = appFrame(page);
    await rendered(app);
    await app.getByRole('button', { name: 'Download debug report' }).click();
    const dialog = app.getByRole('dialog', { name: 'Debug report' });
    await dialog.getByRole('button', { name: 'Download', exact: true }).click();
    const box = dialog.getByRole('textbox', { name: 'Debug report text' });
    await expect(box).toBeVisible();
    await expect(box).toHaveAttribute('readonly', '');
    const text = await box.inputValue();
    expect(JSON.parse(text)).toMatchObject({ dataValues: false, args });
    expect(await box.evaluate((el: HTMLTextAreaElement) => [el.selectionStart, el.selectionEnd])).toEqual([0, text.length]);
    expect((await events(page, 'download-file')).length).toBe(download === 'none' ? 0 : 1);
    await info.attach('debug-report-text', { body: await page.locator('#app').screenshot(), contentType: 'image/png' });
  });
}

for (const mode of ['light', 'dark']) {
  test(`App toolbar buttons match Renderer states in ${mode} mode`, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    await page.goto('/?save=available');
    const app = appFrame(page);
    await rendered(app);
    if (mode === 'dark') await page.getByRole('button', { name: 'Toggle theme' }).click();
    const refresh = app.getByRole('button', { name: 'Refresh', exact: true });
    const properties = (el: Element) => {
      const s = getComputedStyle(el);
      return [s.height, s.padding, s.fontSize, s.fontWeight, s.lineHeight, s.borderRadius,
        s.borderColor, s.backgroundColor, s.color, s.transition, s.boxShadow, s.outline];
    };
    for (const name of ['Chart: Time series', 'Save']) {
      const button = app.getByRole('button', { name, exact: true });
      await page.mouse.move(0, 0);
      await expect(async () => {
        expect(await button.evaluate(properties)).toEqual(await refresh.evaluate(properties));
      }).toPass({ timeout: 5000 });
      await refresh.hover();
      await expect.poll(() => refresh.evaluate(el => getComputedStyle(el).borderColor))
        .not.toBe(await button.evaluate(el => getComputedStyle(el).borderColor));
      // Finish the Renderer's transition before comparing its settled hover state.
      await refresh.evaluate(async el => { await Promise.all(el.getAnimations().map(a => a.finished)); });
      const hover = await refresh.evaluate(properties);
      await button.hover();
      await expect.poll(() => button.evaluate(properties)).toEqual(hover);
      await page.mouse.move(0, 0);
      await page.keyboard.press('Tab');
      await refresh.focus();
      await refresh.evaluate(async el => { await Promise.all(el.getAnimations().map(a => a.finished)); });
      const focus = await refresh.evaluate(properties);
      await button.focus();
      await expect.poll(() => button.evaluate(properties)).toEqual(focus);
      await button.blur();
    }
  });
}
