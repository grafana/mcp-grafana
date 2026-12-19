import { test, expect } from '@playwright/test';
import args from '@grafana/viz-contract/fixtures/prometheus-line/args.json' with { type: 'json' };

const browserErrors = new WeakMap<object, string[]>();

test.beforeEach(async ({ page }) => {
  const diagnostics: string[] = [];
  page.on('pageerror', error => diagnostics.push(`pageerror: ${error.message}`));
  page.on('console', message => { if (message.type() === 'error') diagnostics.push(`console: ${message.text()}`); });
  browserErrors.set(page, diagnostics);
  await page.clock.setFixedTime(new Date('2026-01-01T12:00:00Z'));
});
test.afterEach(async ({ page }, info) => {
  await info.attach('browser-errors', { body: (browserErrors.get(page) ?? []).join('\n'), contentType: 'text/plain' });
  await info.attach('host-log', { body: await page.locator('#log').textContent() ?? '', contentType: 'text/plain' });
});

// forward and tool-declared are resource policies; no-app-only-call and ignore-visibility are
// tool-call policies of #1662. cached-tools has its own test below.
for (const policy of ['forward', 'tool-declared', 'no-app-only-call', 'ignore-visibility']) {
  test(`renders chart under ${policy} host policy`, async ({ page }) => {
    await page.goto(`/?policy=${policy}`);
    await expect(page.locator('#log')).toContainText('initialized');
    await expect(page.locator('#log')).toContainText('result-delivered');
    const app = page.frameLocator('#app').frameLocator('iframe');
    await expect(app.locator('canvas').first()).toBeVisible();
    await expect.poll(() => app.locator('canvas').first().evaluate((canvas: HTMLCanvasElement) => {
      const pixels = canvas.getContext('2d')!.getImageData(0, 0, canvas.width, canvas.height).data;
      const colors = new Set<number>();
      for (let i = 0; i < pixels.length; i += 4) {
        if (pixels[i + 3]) colors.add((pixels[i] << 16) | (pixels[i + 1] << 8) | pixels[i + 2]);
      }
      return colors.size;
    })).toBeGreaterThan(10);
    await expect(app.getByText(/Could not read the chart script/)).toHaveCount(0);
  });
}

test('cached-tools host policy rejects the Renderer read of a newer server', async ({ page }) => {
  await page.goto('/?policy=cached-tools');
  await expect(page.locator('#log')).toContainText('initialized');
  await expect(page.locator('#log')).toContainText('resource-rejected "ui://grafana/viz-renderer-');
  const app = page.frameLocator('#app').frameLocator('iframe');
  await expect(app.getByText(/Could not read the chart script/)).toBeVisible();
  await expect(page.locator('#log')).not.toContainText('resource-forwarded "ui://grafana/viz-renderer-');
});

test('a host that caches the App by URI draws the chart of a new build', async ({ page }) => {
  // The cache holds the App of an older build at ui://grafana/app.html, which asks for a Renderer
  // that the server no longer serves (#1705). The tool declares the App URI of this build instead.
  await page.goto('/?policy=tool-declared&app-cache=stale');
  await expect(page.locator('#log')).toContainText('result-delivered');
  await expect(page.locator('#log')).toContainText('app-cache-miss "ui://grafana/app-');
  await expect(page.locator('#log')).not.toContainText('app-cache-hit');
  const app = page.frameLocator('#app').frameLocator('iframe');
  await expect(app.locator('canvas').first()).toBeVisible();
  await expect(app.getByText(/chart script/)).toHaveCount(0);
});

test('no-app-only-call host policy rejects an App call to an app-only tool', async ({ page }) => {
  await page.goto('/?policy=no-app-only-call');
  await expect(page.locator('#log')).toContainText('initialized');
  const app = page.frameLocator('#app').frameLocator('iframe');
  // The App never calls grafana_app_viz_renderer, so the test sends the call from the App frame.
  // The sandbox proxy relays it to the host bridge and relays the answer back.
  const response: any = await app.locator('body').evaluate(() => new Promise(resolve => {
    const id = 'app-only-call';
    window.addEventListener('message', event => { if (event.data?.id === id) resolve(event.data); });
    window.parent.postMessage({ jsonrpc: '2.0', id, method: 'tools/call',
      params: { name: 'grafana_app_viz_renderer', arguments: {} } }, '*');
  }));
  expect(response.result).toBeUndefined();
  expect(response.error.message).toContain('IPC not available for MCP tool call');
  const log = (await page.locator('#log').textContent())!;
  expect(log).toContain('tool-call-rejected {"name":"grafana_app_viz_renderer"');
  expect(log.split('\n').filter(line => line.startsWith('tool-call ') || line.startsWith('go-result '))).toEqual([]);
});

test('app-only renderer tool returns text and opens no view under ignore-visibility', async ({ page }) => {
  await page.goto('/?policy=ignore-visibility&tool=grafana_app_viz_renderer');
  await expect(page.locator('#log')).toContainText('view-skipped');
  const log = (await page.locator('#log').textContent())!;
  const [result] = log.split('\n').filter(line => line.startsWith('go-result ')).map(line => JSON.parse(line.slice(10)));
  expect(result.isError).not.toBe(true);
  expect(result.content[0].text).toBe('The Grafana App reads its chart script from the UI resource of this tool. The tool returns no data.');
  expect(log.split('\n').filter(line => line.startsWith('view-skipped ')).map(line => JSON.parse(line.slice(13))))
    .toEqual([{ uri: expect.stringContaining('ui://grafana/viz-renderer-'), mimeType: 'text/javascript' }]);
  // The assertions above test the server: its text result and its text/javascript resource. The two
  // below test the harness, which opens no view for a ?tool= call, so they hold for any server.
  expect(log).not.toContain('initialized');
  expect(await page.locator('#app').getAttribute('src')).toBeNull();
});

test('refresh calls query tool and displays replacement title', async ({ page }) => {
  await page.goto('/?policy=no-app-only-call');
  const app = page.frameLocator('#app').frameLocator('iframe');
  await expect(app.locator('canvas').first()).toBeVisible();
  await app.getByRole('button', { name: /Refresh/ }).click();
  await expect(page.locator('#log')).toContainText('tool-call');
  const calls = await page.locator('#log').textContent();
  const { name, arguments: actualArguments } = JSON.parse(calls!.split('\n').find(line => line.startsWith('tool-call '))!.slice(10));
  expect({ name, arguments: actualArguments }).toEqual({ name: 'render_grafana_app', arguments: { toolName: 'query_datasource', arguments: args } });
  await expect(page.locator('#log')).toContainText('"name":"render_grafana_app"');
  await expect(page.locator('#log')).toContainText('"toolName":"query_datasource"');
  await expect(app.getByText('Refreshed request rate')).toBeVisible();
});

test('trace selection updates span details', async ({ page }) => {
  await page.goto('/?scenario=trace');
  const app = page.frameLocator('#app').frameLocator('iframe');
  await expect(app.getByRole('region', { name: 'Selected span' })).toContainText('authorize payment');
  await app.getByRole('option', { name: 'frontend, POST /checkout/batch', exact: true }).click();
  await expect(app.getByRole('region', { name: 'Selected span' })).toContainText('POST /checkout/batch');
});

test('theme and width updates keep chart usable', async ({ page }) => {
  await page.goto('/');
  const app = page.frameLocator('#app').frameLocator('iframe');
  await expect(app.locator('canvas').first()).toBeVisible();
  await expect(app.locator('[data-color-mode]').first()).toHaveAttribute('data-color-mode', 'light');
  await page.getByRole('button', { name: 'Toggle theme' }).click();
  await expect(app.locator('[data-color-mode]').first()).toHaveAttribute('data-color-mode', 'dark');
  await page.getByRole('button', { name: 'Resize', exact: true }).click();
  await expect(page.locator('#app')).toHaveCSS('width', '520px');
  await expect(app.locator('canvas').first()).toBeVisible();
});

test('panel viewer displays decoded image and opens Grafana through host', async ({ page }) => {
  await page.goto('/?scenario=panel');
  const app = page.frameLocator('#app').frameLocator('iframe');
  const image = app.getByRole('img', { name: 'Grafana panel' });
  await expect(image).toBeVisible();
  await expect.poll(() => image.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(1);
  await app.getByRole('link', { name: 'Open in Grafana' }).click();
  await expect(page.locator('#log')).toContainText('open-link {"url":"https://example.grafana.net/d/example?viewPanel=1"}');
});

test('panel viewer reports tool errors', async ({ page }) => {
  await page.goto('/?scenario=panel-error');
  await expect(page.frameLocator('#app').frameLocator('iframe').getByText('Panel rendering failed: fixture error')).toBeVisible();
});

for (const scenario of ['empty', 'error']) {
  test(`query ${scenario} has usable feedback`, async ({ page }) => {
    await page.goto(`/?scenario=${scenario}`);
    const app = page.frameLocator('#app').frameLocator('iframe');
    await expect(app.getByText(scenario === 'empty' ? /No data/i : /The query failed. Check the query inputs/).first()).toBeVisible();
  });
}

test('the schema answer of a query_datasource call with no arguments is not a failed query', async ({ page }) => {
  await page.goto('/?scenario=schema');
  const app = page.frameLocator('#app').frameLocator('iframe');
  await expect(app.getByText(/Preparing the data source query/).first()).toBeVisible();
  await expect(app.getByText(/The query failed/)).toHaveCount(0);
});

test('interactive preview switches between Beyond and trace using shared host', async ({ page }) => {
  await page.goto('/?scenario=viz');
  const app = page.frameLocator('#app').frameLocator('iframe');
  await expect(app.locator('canvas').first()).toBeVisible();
  await page.getByLabel('Scenario').selectOption('trace');
  await expect(app.getByRole('region', { name: 'Selected span' })).toContainText('authorize payment');
  await page.getByLabel('Scenario').selectOption('chart:barchart');
  await expect(app.getByTestId('viz-renderer')).toHaveAttribute('data-viz-state', 'ready');
  await expect(app.locator('canvas').first()).toBeVisible();
});
