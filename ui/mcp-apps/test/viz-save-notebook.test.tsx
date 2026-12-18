import type { App } from '@modelcontextprotocol/ext-apps';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest';

import { GrafanaApplication } from '../app/GrafanaApplication';
import { createAppHostState } from '../app/appHostState';
import { parseSaveResult, parseSearchHits, runVizSave, saveKinds } from '../app/vizSave';
import type { VizResult } from '../app/vizSpec';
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

type Call = { name: string; arguments: Record<string, unknown> };

const lineArgs = readVizFixture('prometheus-line', 'args.json');
const lineResult = readVizFixture('prometheus-line', 'result.json');
const withTargets = (dashboard: boolean, notebook: boolean) => ({
  ...lineResult,
  save: { available: dashboard || notebook, dashboard, notebook },
});

const notebooks = [
  { uid: 'nb-1', title: 'Latency investigation' },
  { uid: 'nb-2', title: 'Errors' },
];
const notebookSaved = {
  structuredContent: {
    notebook: { uid: 'nb-1', title: 'Latency investigation', url: 'https://grafana.example/notebooks/nb-1' },
    panel: { id: 4, type: 'timeseries' },
    dropped: [],
  },
  content: [],
};

function tools(save = vi.fn(async (_args: Record<string, unknown>) => notebookSaved)) {
  const call = vi.fn(async (c: Call) => {
    if (c.name === 'save_chart') return save(c.arguments);
    if (c.name === 'list_notebooks') return { structuredContent: { notebooks }, content: [] };
    if (c.name === 'search_notebooks')
      return { content: [{ type: 'text', text: JSON.stringify(notebooks.filter((n) => n.title.includes('Err'))) }] };
    if (c.name === 'search_dashboards' || c.name === 'search_folders')
      return { structuredContent: { dashboards: [] }, content: [] };
    return {};
  });
  return { call, save };
}

async function view(callServerTool: ReturnType<typeof vi.fn>, result: object) {
  const app = {
    connect: vi.fn(async () => {}),
    close: vi.fn(async () => {}),
    getHostContext: () => undefined,
    getHostCapabilities: () => ({ serverTools: {} }),
    callServerTool,
    sendMessage: vi.fn(async () => ({})),
    openLink: vi.fn(async () => ({})),
    updateModelContext: vi.fn(async () => ({})),
  } as unknown as App;
  const host = createAppHostState(app);
  act(() => {
    app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: lineArgs } } as never);
    app.ontoolresult?.({ structuredContent: result, content: [] } as never);
  });
  render(<GrafanaApplication host={host} />);
  await waitFor(() => expect(renderer.render).toHaveBeenCalledTimes(1));
  const options = renderer.render.mock.calls[0][2] as { toolbarStart: HTMLElement; toolbarEnd: HTMLElement };
  document.body.append(options.toolbarStart, options.toolbarEnd);
  onTestFinished(() => {
    options.toolbarStart.remove();
    options.toolbarEnd.remove();
  });
  return { app };
}

const saveButton = () => screen.getByRole('button', { name: 'Save' });
const menu = () => screen.getByRole('menu', { name: 'Save to' });
const notebookForm = () => screen.getByRole('dialog', { name: 'Save to a notebook' });

describe('save targets', () => {
  it.each([
    [{ available: true }, ['dashboard']],
    [{ available: true, dashboard: true, notebook: true }, ['dashboard', 'notebook']],
    [{ available: true, dashboard: false, notebook: true }, ['notebook']],
    [{ available: false, dashboard: true, notebook: true }, []],
  ])('of %j are %j', (save, kinds) => {
    expect(saveKinds({ save } as unknown as VizResult)).toEqual(kinds);
  });

  it('reads notebooks of list_notebooks and of search_notebooks', () => {
    expect(parseSearchHits({ notebooks }, 'notebook')).toEqual(notebooks);
    expect(parseSearchHits([{ uid: 'x', title: '' }], 'notebook')).toEqual([{ uid: 'x', title: 'x' }]);
    expect(parseSearchHits({ dashboards: [] }, 'notebook')).toBeUndefined();
  });

  it('reads a save to a notebook', () => {
    expect(parseSaveResult(notebookSaved.structuredContent)).toEqual(notebookSaved.structuredContent);
  });
});

describe('Save menu', () => {
  it('opens a menu of targets when both are available', async () => {
    await view(tools().call, withTargets(true, true));
    expect(saveButton().getAttribute('aria-haspopup')).toBe('menu');
    fireEvent.click(saveButton());
    const items = within(menu()).getAllByRole('menuitem');
    expect(items.map((i) => i.textContent)).toEqual(['To dashboard', 'To notebook']);
    await waitFor(() => expect(document.activeElement).toBe(items[0]));
  });

  it('moves with the arrow keys and closes with Escape', async () => {
    await view(tools().call, withTargets(true, true));
    fireEvent.click(saveButton());
    const items = within(menu()).getAllByRole('menuitem');
    await waitFor(() => expect(document.activeElement).toBe(items[0]));
    fireEvent.keyDown(menu(), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(items[1]);
    fireEvent.keyDown(menu(), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(items[0]);
    fireEvent.keyDown(menu(), { key: 'End' });
    expect(document.activeElement).toBe(items[1]);
    fireEvent.keyDown(menu(), { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(saveButton());
  });

  it('closes on a click out of it', async () => {
    await view(tools().call, withTargets(true, true));
    fireEvent.click(saveButton());
    fireEvent.pointerDown(document.body);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('opens the form of a target in its place, with a way back', async () => {
    await view(tools().call, withTargets(true, true));
    fireEvent.click(saveButton());
    fireEvent.click(within(menu()).getByRole('menuitem', { name: 'To dashboard' }));
    expect(screen.queryByRole('menu')).toBeNull();
    const dashboardForm = screen.getByRole('dialog', { name: 'Save to a dashboard' });
    fireEvent.click(within(dashboardForm).getByRole('button', { name: 'Back to the targets' }));
    expect(menu()).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('starts at the menu each time Save opens', async () => {
    await view(tools().call, withTargets(true, true));
    fireEvent.click(saveButton());
    fireEvent.click(within(menu()).getByRole('menuitem', { name: 'To notebook' }));
    fireEvent.click(within(notebookForm()).getByRole('button', { name: 'Cancel' }));
    fireEvent.click(saveButton());
    expect(menu()).toBeTruthy();
  });

  it.each([
    [true, false, 'Save to a dashboard'],
    [false, true, 'Save to a notebook'],
  ])('skips the menu with one target (dashboard %s, notebook %s)', async (dashboard, notebook, name) => {
    await view(tools().call, withTargets(dashboard, notebook));
    expect(saveButton().getAttribute('aria-haspopup')).toBe('dialog');
    fireEvent.click(saveButton());
    expect(screen.queryByRole('menu')).toBeNull();
    const dialog = screen.getByRole('dialog', { name });
    expect(within(dialog).queryByRole('button', { name: 'Back to the targets' })).toBeNull();
  });
});

describe('save to a notebook', () => {
  const openNotebookForm = async (call: ReturnType<typeof vi.fn>) => {
    const viewed = await view(call, withTargets(true, true));
    fireEvent.click(saveButton());
    fireEvent.click(within(menu()).getByRole('menuitem', { name: 'To notebook' }));
    return viewed;
  };

  it('saves to a new notebook with the title, and has no folder', async () => {
    const { call, save } = tools();
    await openNotebookForm(call);
    expect(within(notebookForm()).queryByRole('listbox', { name: 'Folders' })).toBeNull();
    fireEvent.change(within(notebookForm()).getByRole('textbox', { name: 'Title' }), {
      target: { value: ' Latency ' },
    });
    fireEvent.click(within(notebookForm()).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(save.mock.calls[0][0]).toMatchObject({ notebookTitle: 'Latency' });
    expect(save.mock.calls[0][0]).not.toHaveProperty('title');
  });

  it('lists the newest notebooks, searches by title, and saves to the one picked', async () => {
    const { call, save } = tools();
    const { app } = await openNotebookForm(call);
    fireEvent.click(within(notebookForm()).getByRole('radio', { name: 'Existing notebook' }));
    const list = within(notebookForm()).getByRole('listbox', { name: 'Notebooks' });
    await within(list).findByRole('option', { name: 'Latency investigation' });
    expect(call).toHaveBeenCalledWith(expect.objectContaining({ name: 'list_notebooks' }));

    fireEvent.change(within(notebookForm()).getByRole('searchbox', { name: 'Search notebooks' }), {
      target: { value: 'Err' },
    });
    await waitFor(() => expect(within(list).queryByRole('option', { name: 'Latency investigation' })).toBeNull());
    expect(call).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'search_notebooks', arguments: expect.objectContaining({ query: 'Err' }) }),
    );
    const submit = within(notebookForm()).getByRole('button', { name: 'Save' });
    expect(submit).toHaveProperty('disabled', true);
    fireEvent.click(within(list).getByRole('option', { name: 'Errors' }));
    fireEvent.click(submit);

    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(save.mock.calls[0][0]).toMatchObject({ notebookUid: 'nb-2' });
    // The banner names the notebook, and its action opens it.
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByText(/Saved to Latency investigation\./)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Open notebook' }));
    expect(app.openLink).toHaveBeenCalledWith({ url: 'https://grafana.example/notebooks/nb-1' });
  });

  it('keeps the form open with the message of a refused save', async () => {
    const save = vi.fn(async () => ({
      isError: true,
      content: [{ type: 'text', text: 'save-conflict: The notebook changed during the save.' }],
    }));
    const { call } = tools(save as never);
    await openNotebookForm(call);
    fireEvent.change(within(notebookForm()).getByRole('textbox', { name: 'Title' }), { target: { value: 'T' } });
    fireEvent.click(within(notebookForm()).getByRole('button', { name: 'Save' }));
    expect(await within(notebookForm()).findByRole('alert')).toHaveProperty(
      'textContent',
      'The notebook changed during the save.',
    );
  });
});

describe('notebook save failures', () => {
  const run = (answer: unknown) =>
    runVizSave(
      () => (answer === undefined ? new Promise(() => {}) : Promise.resolve(answer)) as never,
      { notebookUid: 'nb', chart: {} },
      { timeoutMs: 10, stale: () => false, late: () => {} },
    );

  it('names the notebook when the save gets no answer', async () => {
    const { error } = await run(undefined);
    expect(error).toMatch(/Check the notebook: another save/);
  });

  it('names the notebook when the result cannot be read', async () => {
    const { error } = await run({ content: [] });
    expect(error).toMatch(/Check the notebook before you save again/);
  });
});
