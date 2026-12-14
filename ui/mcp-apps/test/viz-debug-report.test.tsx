import type { App } from '@modelcontextprotocol/ext-apps';
import schema from '@grafana/viz-contract/schemas/debug-report.schema.json';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest';

import { GrafanaApplication } from '../app/GrafanaApplication';
import { createAppHostState } from '../app/appHostState';
import { specWithoutValues } from '../app/vizDebugReport';
import type { VizSpec } from '../app/vizSpec';
import { readVizFixture } from './vizFixtures';

const renderer = vi.hoisted(() => ({ render: vi.fn(), update: vi.fn(), setRefreshed: vi.fn(), destroy: vi.fn() }));

vi.mock('../app/loadRenderer', () => ({
  loadRenderer: async () => ({
    render: (...args: unknown[]) => {
      renderer.render(...args);
      return { update: renderer.update, setRefreshed: renderer.setRefreshed, destroy: renderer.destroy };
    },
  }),
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

const expected = readVizFixture('debug', 'debug-report.json');
type Download = { contents: Array<{ type: string; resource: { uri: string; mimeType: string; text: string } }> };

/** Draws the set debug with the Host of debug-report.json, and gives the Renderer the state of state.json. */
async function view(
  downloadFile = vi.fn(async (_params: Download) => ({})),
  hostCapabilities: object = expected.hostCapabilities,
) {
  const sendMessage = vi.fn();
  const updateModelContext = vi.fn(async () => ({}));
  const app = {
    connect: vi.fn(async () => {}),
    close: vi.fn(async () => {}),
    getHostContext: () => undefined,
    getHostVersion: () => expected.hostInfo,
    getHostCapabilities: () => hostCapabilities,
    callServerTool: vi.fn(),
    sendMessage,
    updateModelContext,
    downloadFile,
    openLink: vi.fn(async () => ({})),
  } as unknown as App;
  const host = createAppHostState(app);
  act(() => {
    app.ontoolinput?.({
      arguments: { toolName: 'query_datasource', arguments: readVizFixture('debug', 'args.json') },
    } as never);
    app.ontoolresult?.({ structuredContent: readVizFixture('debug', 'result.json'), content: [] } as never);
  });
  render(<GrafanaApplication host={host} />);
  await waitFor(() => expect(renderer.render).toHaveBeenCalledTimes(1));
  const options = renderer.render.mock.calls[0][2] as { toolbarStart: HTMLElement; onState: (s: unknown) => void };
  document.body.appendChild(options.toolbarStart);
  onTestFinished(() => options.toolbarStart.remove());
  act(() => options.onState(readVizFixture('debug', 'state.json')));
  return { downloadFile, sendMessage, updateModelContext };
}

const trigger = () => screen.getByRole('button', { name: 'Download debug report' });
const dialog = () => screen.getByRole('dialog', { name: 'Debug report' });
const download = () => fireEvent.click(within(dialog()).getByRole('button', { name: 'Download' }));
/**
 * The report of a download. The App gives the Renderer its color mode as theme also when the Host gives none (light by
 * default), and the viz spec of the contract has no theme, so the theme is not compared.
 */
const sentReport = (call: ReturnType<typeof vi.fn>, i = 0) => {
  const params = call.mock.calls[i][0] as Download;
  const report = JSON.parse(params.contents[0].resource.text);
  if (report.spec) delete report.spec.theme;
  return report;
};

/** The rules of schemas/debug-report.schema.json that a report can break. */
function expectValidReport(report: Record<string, unknown>) {
  expect(Object.keys(report).sort()).toEqual([...schema.required].sort());
  expect(Object.keys(report.renderer as object).sort()).toEqual([...schema.properties.renderer.required].sort());
  const state = report.state as { state: string } | null;
  if (state) expect(schema.properties.state.properties.state.enum).toContain(state.state);
  expect(typeof report.dataValues).toBe('boolean');
  const entries = report.entries as string[];
  expect(entries.length).toBeLessThanOrEqual(schema.properties.entries.maxItems);
  for (const entry of entries) {
    expect(entry).toMatch(new RegExp(schema.properties.entries.items.pattern));
    expect([...entry].length).toBeLessThanOrEqual(schema.properties.entries.items.maxLength);
  }
}

describe('Download debug report (fixtures.44)', () => {
  it('downloads the report of debug-report.json, with no data values, and sends nothing to the model', async () => {
    const { downloadFile, sendMessage, updateModelContext } = await view();
    fireEvent.click(trigger());
    expect(within(dialog()).getByRole('checkbox', { name: 'Include data values' })).toHaveProperty('checked', false);
    expect(within(dialog()).getByText('Check the file before you share it publicly.')).toBeTruthy();
    expect(within(dialog()).getByRole('button', { name: 'What the file has' }).getAttribute('aria-describedby')).toBe(
      within(dialog()).getByRole('tooltip', { hidden: true }).id,
    );
    download();
    await waitFor(() => expect(downloadFile).toHaveBeenCalledTimes(1));

    const params = downloadFile.mock.calls[0][0];
    expect(params.contents).toHaveLength(1);
    expect(params.contents[0].type).toBe('resource');
    expect(params.contents[0].resource).toMatchObject({
      uri: 'file:///grafana-chart-debug-report.json',
      mimeType: 'application/json',
    });
    const report = sentReport(downloadFile);
    expectValidReport(report);
    for (const key of ['hostInfo', 'hostCapabilities', 'args', 'state', 'spec', 'dataValues']) {
      expect(report[key], key).toEqual(expected[key]);
    }
    // No entry has a value of a number field of spec.json (tool.62).
    const spec = readVizFixture('debug', 'spec.json');
    const frame = spec.data.results.A.frames[0];
    const values = frame.schema.fields.flatMap((field: { type: string }, i: number) =>
      field.type === 'number' ? frame.data.values[i].map((v: number) => JSON.stringify(v)) : [],
    );
    expect(values.length).toBeGreaterThan(0);
    for (const value of values) expect(report.entries.join('\n')).not.toContain(value);
    // state.52: not as a message, and not in a model context.
    expect(sendMessage).not.toHaveBeenCalled();
    for (const [params] of updateModelContext.mock.calls as unknown as Array<[{ content: Array<{ text: string }> }]>) {
      expect(params.content.map((c) => c.text).join('\n')).not.toContain('"entries"');
    }
  });

  it('has the spec with its values only after the user turns on Include data values, for that report only', async () => {
    const { downloadFile } = await view();
    fireEvent.click(trigger());
    fireEvent.click(within(dialog()).getByRole('checkbox', { name: 'Include data values' }));
    expect(within(dialog()).queryByText('The file also has the values of the data.')).toBeNull();
    download();
    await waitFor(() => expect(downloadFile).toHaveBeenCalledTimes(1));
    const report = sentReport(downloadFile);
    expect(report.dataValues).toBe(true);
    expect(report.spec).toEqual(readVizFixture('debug', 'spec.json'));

    // The dialog closed after the download; a new report starts with the control off (state.49).
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Debug report' })).toBeNull());
    fireEvent.click(trigger());
    expect(within(dialog()).getByRole('checkbox', { name: 'Include data values' })).toHaveProperty('checked', false);
  });

  it('shows the report in a text box that the user cannot edit when the Host refuses the download (state.51)', async () => {
    const downloadFile = vi.fn(async (_params: Download) => ({ isError: true }));
    await view(downloadFile);
    fireEvent.click(trigger());
    download();
    const box = (await within(dialog()).findByRole('textbox', { name: 'Debug report text' })) as HTMLTextAreaElement;
    expect(box.readOnly).toBe(true);
    expect(JSON.parse(box.value)).toEqual(JSON.parse(downloadFile.mock.calls[0][0].contents[0].resource.text));
    expect([box.selectionStart, box.selectionEnd]).toEqual([0, box.value.length]);
  });

  it('drops the shown text when the user changes Include data values', async () => {
    const downloadFile = vi.fn(async (_params: Download) => ({ isError: true }));
    await view(downloadFile);
    fireEvent.click(trigger());
    const check = within(dialog()).getByRole('checkbox', { name: 'Include data values' });
    fireEvent.click(check);
    download();
    await within(dialog()).findByRole('textbox', { name: 'Debug report text' });
    fireEvent.click(check);
    expect(within(dialog()).queryByRole('textbox', { name: 'Debug report text' })).toBeNull();
  });

  it('shows the report in the text box with no call when the Host has no downloadFile (state.51)', async () => {
    const downloadFile = vi.fn(async (_params: Download) => ({}));
    await view(downloadFile, {});
    fireEvent.click(trigger());
    download();
    const box = (await within(dialog()).findByRole('textbox', { name: 'Debug report text' })) as HTMLTextAreaElement;
    expect(downloadFile).not.toHaveBeenCalled();
    expect(JSON.parse(box.value).hostCapabilities).toEqual({});
  });
});

describe('specWithoutValues (state.48)', () => {
  it('gives a spec with no data when the App cannot read its frames', () => {
    const spec = readVizFixture('debug', 'spec.json');
    const broken = { ...spec, data: { ...spec.data, results: { A: { frames: [{ schema: {} }] } } } };
    const { data: _data, ...rest } = spec;
    expect(specWithoutValues(broken as VizSpec)).toEqual(rest);
  });
});
