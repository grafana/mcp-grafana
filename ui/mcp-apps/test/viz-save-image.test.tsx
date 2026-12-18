import type { App } from '@modelcontextprotocol/ext-apps';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest';

import { GrafanaApplication } from '../app/GrafanaApplication';
import constants from '@grafana/viz-contract/registry/constants.json';

import { createAppHostState, vizImageUri } from '../app/appHostState';
import { readVizFixture, vizImageFixtureSets } from './vizFixtures';

const PNG = 'iVBORw0KGgo=';

const renderer = vi.hoisted(() => ({
  render: vi.fn(),
  update: vi.fn(),
  setRefreshed: vi.fn(),
  destroy: vi.fn(),
  toImage: vi.fn(),
}));

vi.mock('../app/loadRenderer', () => ({
  loadRenderer: async () => ({
    render: (...args: unknown[]) => {
      renderer.render(...args);
      return {
        update: renderer.update,
        setRefreshed: renderer.setRefreshed,
        destroy: renderer.destroy,
        toImage: renderer.toImage,
      };
    },
  }),
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

type Download = { contents: Array<{ type: string; resource: { uri: string; mimeType: string; blob: string } }> };

async function view({
  downloadFile = vi.fn(async (_params: Download) => ({})),
  hostCapabilities = { downloadFile: {} } as object,
  state = 'ready',
  save,
}: { downloadFile?: ReturnType<typeof vi.fn>; hostCapabilities?: object; state?: string; save?: object } = {}) {
  const updateModelContext = vi.fn(async () => ({}));
  const sendMessage = vi.fn();
  const app = {
    connect: vi.fn(async () => {}),
    close: vi.fn(async () => {}),
    getHostContext: () => undefined,
    getHostVersion: () => undefined,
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
    const result = readVizFixture('debug', 'result.json');
    app.ontoolresult?.({ structuredContent: save ? { ...result, save } : result, content: [] } as never);
  });
  render(<GrafanaApplication host={host} />);
  await waitFor(() => expect(renderer.render).toHaveBeenCalledTimes(1));
  const options = renderer.render.mock.calls[0][2] as {
    toolbarStart: HTMLElement;
    toolbarEnd: HTMLElement;
    onState: (s: unknown) => void;
  };
  document.body.append(options.toolbarStart, options.toolbarEnd);
  onTestFinished(() => {
    options.toolbarStart.remove();
    options.toolbarEnd.remove();
  });
  act(() => options.onState({ state, notices: [] }));
  updateModelContext.mockClear();
  sendMessage.mockClear();
  return { downloadFile, updateModelContext, sendMessage };
}

const saveButton = () => screen.queryByRole('button', { name: 'Save' });
const pngItem = () => screen.queryByRole('menuitem', { name: 'Download as PNG' });
const downloadPng = () => {
  fireEvent.click(saveButton()!);
  fireEvent.click(pngItem()!);
};

describe('Download as PNG in the Save menu', () => {
  it('saves the image of the Renderer as a PNG file, and tells the model nothing', async () => {
    renderer.toImage.mockResolvedValue({ data: PNG, width: 800, height: 400 });
    const { downloadFile, updateModelContext, sendMessage } = await view();

    downloadPng();

    await waitFor(() => expect(downloadFile).toHaveBeenCalledTimes(1));
    expect(downloadFile.mock.calls[0][0]).toEqual({
      contents: [{ type: 'resource', resource: { uri: 'file:///grafana-echartscartesian-panel.png', mimeType: 'image/png', blob: PNG } }],
    });
    expect(updateModelContext).not.toHaveBeenCalled();
    expect(sendMessage).not.toHaveBeenCalled();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('shows only the PNG entry, with no divider, and closes the menu when the server cannot save the chart', async () => {
    renderer.toImage.mockResolvedValue({ data: PNG, width: 800, height: 400 });
    await view();
    fireEvent.click(saveButton()!);
    expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['Download as PNG']);
    expect(screen.queryByRole('separator')).toBeNull();
    fireEvent.click(pngItem()!);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('ends the menu of Grafana targets with a divider and the PNG entry', async () => {
    await view({
      hostCapabilities: { downloadFile: {}, serverTools: {} },
      save: { available: true, dashboard: true, notebook: true },
    });
    fireEvent.click(saveButton()!);
    const menu = screen.getByRole('menu', { name: 'Save to' });
    expect(Array.from(menu.children).map((c) => c.getAttribute('role') ?? c.tagName.toLowerCase())).toEqual([
      'menuitem',
      'menuitem',
      'hr',
      'menuitem',
    ]);
    expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
      'To dashboard',
      'To notebook',
      'Download as PNG',
    ]);
  });

  it('opens the menu, not the dashboard form, when the dashboard is the only Grafana target', async () => {
    await view({ hostCapabilities: { downloadFile: {}, serverTools: {} }, save: { available: true } });
    expect(saveButton()!.getAttribute('aria-haspopup')).toBe('menu');
    fireEvent.click(saveButton()!);
    fireEvent.click(screen.getByRole('menuitem', { name: 'To dashboard' }));
    const form = screen.getByRole('dialog', { name: 'Save to a dashboard' });
    fireEvent.click(within(form).getByRole('button', { name: 'Back to the targets' }));
    expect(screen.getByRole('menu', { name: 'Save to' })).toBeTruthy();
  });

  it('is not offered, and Save is not shown, when the Host cannot save files', async () => {
    await view({ hostCapabilities: {} });
    expect(saveButton()).toBeNull();
  });

  it.each(['no-data', 'error'])('is not offered when the chart state is %s', async (state) => {
    await view({ state });
    expect(saveButton()).toBeNull();
  });

  it('shows an error when the Renderer gives no image, and saves nothing', async () => {
    renderer.toImage.mockRejectedValue(new Error('not ready'));
    const { downloadFile } = await view();

    downloadPng();

    expect((await screen.findByRole('alert')).textContent).toBe('Could not make an image of the chart.');
    expect(downloadFile).not.toHaveBeenCalled();
  });

  it('shows an error in the banner when the Host refuses the file, and clears it on the next download', async () => {
    renderer.toImage.mockResolvedValue({ data: PNG, width: 800, height: 400 });
    const downloadFile = vi.fn(async (_params: Download) => ({ isError: true }));
    await view({ downloadFile });

    downloadPng();
    expect((await screen.findByRole('alert')).textContent).toBe('The chart image was not saved.');

    downloadFile.mockResolvedValueOnce({ isError: false });
    downloadPng();
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(downloadFile).toHaveBeenCalledTimes(2);
  });
});

describe('the banner of a PNG download', () => {
  const MESSAGE_FAILED = 'The chat did not take the message. Copy the text into the chat.';

  it('shows a refused download at once, over an older Ask in chat error', async () => {
    renderer.toImage.mockResolvedValue({ data: PNG, width: 800, height: 400 });
    const { sendMessage } = await view({ downloadFile: vi.fn(async (_params: Download) => ({ isError: true })) });
    sendMessage.mockResolvedValue({ isError: true });

    fireEvent.click(screen.getByRole('button', { name: 'Explain' }));
    expect((await screen.findByRole('alert')).textContent).toContain(MESSAGE_FAILED);

    downloadPng();
    await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('The chart image was not saved.'));
    expect(screen.queryByText(MESSAGE_FAILED, { exact: false })).toBeNull();
  });

  it('gives way to a new Ask in chat after a failed download', async () => {
    renderer.toImage.mockRejectedValue(new Error('not ready'));
    const { sendMessage } = await view();
    sendMessage.mockResolvedValue({ isError: true });

    downloadPng();
    expect((await screen.findByRole('alert')).textContent).toBe('Could not make an image of the chart.');

    fireEvent.click(screen.getByRole('button', { name: 'Explain' }));
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain(MESSAGE_FAILED));
    expect(screen.queryByText('Could not make an image of the chart.')).toBeNull();
  });
  it('gives way to a new Ask in chat while it waits, and a later refusal does not hide the chat error', async () => {
    renderer.toImage.mockResolvedValue({ data: PNG, width: 800, height: 400 });
    let refuse!: (result: { isError: boolean }) => void;
    const downloadFile = vi.fn((_params: Download) => new Promise((r) => (refuse = r)));
    const { sendMessage } = await view({ downloadFile });
    sendMessage.mockResolvedValue({ isError: true });

    downloadPng();
    expect(await screen.findByText('Making the image of the chart…')).toBeTruthy();
    await waitFor(() => expect(downloadFile).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: 'Explain' }));
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain(MESSAGE_FAILED));
    await act(async () => refuse({ isError: true }));
    expect(screen.getByRole('alert').textContent).toContain(MESSAGE_FAILED);
    expect(screen.queryByText('The chart image was not saved.')).toBeNull();
  });
});

describe('an open Save menu', () => {
  it('closes when it loses its last entry', async () => {
    await view();
    fireEvent.click(saveButton()!);
    expect(screen.getByRole('menu', { name: 'Save to' })).toBeTruthy();

    const options = renderer.render.mock.calls[0][2] as { onState: (s: unknown) => void };
    act(() => options.onState({ state: 'error', notices: [] }));

    expect(screen.queryByRole('menu')).toBeNull();
    expect(saveButton()).toBeNull();
  });
});

// fixtures.41: the uri of each set with an image.json.
describe('vizImageUri', () => {
  it('has fixture sets', () => {
    expect(vizImageFixtureSets.length).toBeGreaterThan(0);
  });

  it.each(vizImageFixtureSets)('%s', (set) => {
    expect(vizImageUri(readVizFixture(set, 'spec.json'))).toBe(readVizFixture(set, 'image.json').uri);
  });

  const spec = readVizFixture('message-no-title', 'spec.json');
  const named = (title: string) => vizImageUri({ ...spec, panel: { ...spec.panel, title } });
  const max = constants.maxImageNameChars.value;

  it.each([
    ['CPU / Memory (%)', 'file:///CPU---Memory-(%25).png'],
    ['a\uD800b', 'file:///ab.png'],
    ['///', 'file:///---.png'],
    ['\u200B', 'file:///chart.png'],
  ])('names %j as %s (state.32)', (title, uri) => {
    expect(named(title)).toBe(uri);
  });

  it('cuts the name to maxImageNameChars code points', () => {
    expect(named('😀'.repeat(max + 1))).toBe(`file:///${encodeURIComponent('😀'.repeat(max))}.png`);
  });
});

describe('downloadVizImage', () => {
  function hostWith(downloadFile = vi.fn(async (_params: Download) => ({}))) {
    const app = {
      connect: vi.fn(async () => {}),
      close: vi.fn(async () => {}),
      getHostContext: () => undefined,
      getHostCapabilities: () => ({ downloadFile: {} }),
      callServerTool: vi.fn(),
      sendMessage: vi.fn(),
      updateModelContext: vi.fn(async () => ({})),
      downloadFile,
    } as unknown as App;
    const host = createAppHostState(app);
    return { app, host, downloadFile };
  }
  const spec = readVizFixture('debug', 'spec.json');
  const showChart = (app: App) =>
    act(() => {
      app.ontoolinput?.({
        arguments: { toolName: 'query_datasource', arguments: readVizFixture('debug', 'args.json') },
      } as never);
      app.ontoolresult?.({ structuredContent: readVizFixture('debug', 'result.json'), content: [] } as never);
    });

  it('starts no second download while one runs', async () => {
    const { app, host, downloadFile } = hostWith();
    await waitFor(() => expect(host.getSnapshot().downloads).toBe(true));
    showChart(app);
    let finish!: (image: { data: string; width: number; height: number }) => void;
    const capture = vi.fn(() => new Promise<{ data: string; width: number; height: number }>((r) => (finish = r)));
    const first = host.downloadVizImage(spec, capture);
    await host.downloadVizImage(spec, capture);
    expect(capture).toHaveBeenCalledTimes(1);
    expect(host.getSnapshot().vizImage).toEqual({ saving: true });
    finish({ data: PNG, width: 1, height: 1 });
    await first;
    expect(downloadFile).toHaveBeenCalledTimes(1);
    expect(host.getSnapshot().vizImage).toBeUndefined();
  });

  const never = () => new Promise<never>(() => {});

  it('closes a PNG error when a save that started before it works', async () => {
    let save!: (result: unknown) => void;
    const { app, host } = hostWith(vi.fn(async () => ({ isError: true })));
    (app.callServerTool as ReturnType<typeof vi.fn>).mockImplementation(() => new Promise((r) => (save = r)));
    await waitFor(() => expect(host.getSnapshot().downloads).toBe(true));
    showChart(app);
    const saving = host.saveViz({ dashboardUid: 'd1' });
    await host.downloadVizImage(spec, async () => ({ data: PNG, width: 1, height: 1 }));
    expect(host.getSnapshot().vizImage).toEqual({ error: 'The chart image was not saved.' });

    save(readVizFixture('save-result', 'save-result.json'));
    await saving;
    expect(host.getSnapshot().vizSave?.saved).toBeDefined();
    expect(host.getSnapshot().vizImage).toBeUndefined();
  });

  it('ends a wait the Host never answers after imageTimeoutMs, with no error, and lets the user download again', async () => {
    const { app, host, downloadFile } = hostWith(vi.fn(never));
    await waitFor(() => expect(host.getSnapshot().downloads).toBe(true));
    showChart(app);
    vi.useFakeTimers();
    try {
      void host.downloadVizImage(spec, async () => ({ data: PNG, width: 1, height: 1 }));
      await vi.advanceTimersByTimeAsync(constants.imageTimeoutMs.value - 1);
      expect(host.getSnapshot().vizImage).toEqual({ saving: true });
      await vi.advanceTimersByTimeAsync(1);
    } finally {
      vi.useRealTimers();
    }
    expect(host.getSnapshot().vizImage).toBeUndefined();
    void host.downloadVizImage(spec, async () => ({ data: PNG, width: 1, height: 1 }));
    await waitFor(() => expect(downloadFile).toHaveBeenCalledTimes(2));
  });

  it('gives way to a save while it waits, and its later refusal shows nothing', async () => {
    let refuse!: (result: { isError: boolean }) => void;
    const { app, host } = hostWith(vi.fn(() => new Promise((r) => (refuse = r))));
    (app.callServerTool as ReturnType<typeof vi.fn>).mockImplementation(never);
    await waitFor(() => expect(host.getSnapshot().downloads).toBe(true));
    showChart(app);
    const pending = host.downloadVizImage(spec, async () => ({ data: PNG, width: 1, height: 1 }));
    await waitFor(() => expect(refuse).toBeDefined());

    void host.saveViz({ dashboardUid: 'd1' });
    expect(host.getSnapshot().vizImage).toBeUndefined();
    refuse({ isError: true });
    await pending;
    expect(host.getSnapshot().vizImage).toBeUndefined();
  });

  it('drops the outcome of a download after a new tool call', async () => {
    const { app, host } = hostWith();
    await waitFor(() => expect(host.getSnapshot().downloads).toBe(true));
    showChart(app);
    let fail!: (cause: Error) => void;
    const pending = host.downloadVizImage(spec, () => new Promise((_, reject) => (fail = reject)));
    showChart(app);
    expect(host.getSnapshot().vizImage).toBeUndefined();
    fail(new Error('destroyed'));
    await pending;
    expect(host.getSnapshot().vizImage).toBeUndefined();
  });
});
