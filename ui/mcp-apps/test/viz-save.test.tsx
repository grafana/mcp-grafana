import type { App } from '@modelcontextprotocol/ext-apps';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest';

import { GrafanaApplication } from '../app/GrafanaApplication';
import { createAppHostState } from '../app/appHostState';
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
type Options = {
  toolbarStart: HTMLElement;
  toolbarEnd: HTMLElement;
  onRefresh: (request: { id: string; cause: 'refresh' }) => void;
  onMessage: (request: unknown) => void;
  onState: (state: unknown) => void;
};

const lineArgs = readVizFixture('prometheus-line', 'args.json');
const lineResult = readVizFixture('prometheus-line', 'result.json');
const withSave = (available: boolean) => ({ ...lineResult, save: { available } });

/** The search tools of the form, and a fake save_chart. Other calls go to `other`, as a refresh. */
function tools({
  save = vi.fn(),
  hits = [],
  other = vi.fn(),
}: {
  save?: (args: Record<string, unknown>) => unknown;
  hits?: Array<Record<string, unknown>>;
  other?: (call: Call) => unknown;
} = {}) {
  return vi.fn(async (call: Call) => {
    if (call.name === 'save_chart') return save(call.arguments);
    if (call.name === 'search_dashboards')
      return { structuredContent: { dashboards: hits.filter((h) => h.type === 'dash-db') }, content: [] };
    if (call.name === 'search_folders')
      return { structuredContent: { dashboards: hits.filter((h) => h.type === 'dash-folder') }, content: [] };
    return other(call);
  });
}

/**
 * Draws prometheus-line with `result` and `args`, and puts the toolbar slot in the page, as the Renderer does. `input`
 * goes with the arguments of render_grafana_app, as orgId.
 */
async function view(
  callServerTool: ReturnType<typeof vi.fn>,
  result: object,
  args: object = lineArgs,
  {
    input = {},
    context,
    sendMessage = vi.fn(async () => ({})),
    capabilities = {},
  }: { input?: object; context?: object; sendMessage?: unknown; capabilities?: object } = {},
) {
  const app = {
    connect: vi.fn(async () => {}),
    close: vi.fn(async () => {}),
    getHostContext: () => context,
    getHostCapabilities: () => ({ serverTools: {}, ...capabilities }),
    callServerTool,
    sendMessage,
    openLink: vi.fn(async () => ({})),
    updateModelContext: vi.fn(async () => ({})),
  } as unknown as App;
  const host = createAppHostState(app);
  act(() => {
    app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: args, ...input } } as never);
    app.ontoolresult?.({ structuredContent: result, content: [] } as never);
  });
  render(<GrafanaApplication host={host} />);
  await waitFor(() => expect(renderer.render).toHaveBeenCalledTimes(1));
  const options = renderer.render.mock.calls[0][2] as Options;
  document.body.append(options.toolbarStart, options.toolbarEnd);
  onTestFinished(() => {
    options.toolbarStart.remove();
    options.toolbarEnd.remove();
  });
  return { app, host, options };
}

const saveButton = () => screen.queryByRole('button', { name: 'Save' });
const form = () => screen.getByRole('dialog', { name: 'Save to a dashboard' });
const refresh = async (options: Options, call: ReturnType<typeof vi.fn>) => {
  const before = call.mock.calls.length;
  act(() => options.onRefresh({ id: `r${before}`, cause: 'refresh' }));
  await waitFor(() => expect(call.mock.calls.length).toBe(before + 1));
  // The answer goes to update or to setRefreshed.
  await waitFor(() => expect(renderer.update.mock.calls.length + renderer.setRefreshed.mock.calls.length).toBe(1));
};

/** Picks the target of save-args.json in the form: a dashboard of the search, or a title and a folder. */
async function pickTarget(target: { dashboardUid?: string; title?: string; folderUid?: string }) {
  if (target.dashboardUid) {
    fireEvent.click(within(form()).getByRole('radio', { name: 'Existing dashboard' }));
    fireEvent.click(await within(form()).findByRole('option', { name: `Dashboard ${target.dashboardUid}` }));
    return;
  }
  fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: target.title } });
  if (target.folderUid) {
    fireEvent.click(await within(form()).findByRole('option', { name: `Folder ${target.folderUid}` }));
  }
}

const targetHits = (target: { dashboardUid?: string; folderUid?: string }) => [
  ...(target.dashboardUid ? [{ uid: target.dashboardUid, title: `Dashboard ${target.dashboardUid}`, type: 'dash-db' }] : []),
  ...(target.folderUid ? [{ uid: target.folderUid, title: `Folder ${target.folderUid}`, type: 'dash-folder' }] : []),
];

describe('Save control (save.58, fixtures.37)', () => {
  it('shows at the end of the toolbar for a result whose save is available, the picker at the start', async () => {
    const { options } = await view(tools(), withSave(true));
    expect(within(options.toolbarStart).getAllByRole('button').map((b) => b.textContent)).toEqual(['Time series']);
    expect(within(options.toolbarEnd).getAllByRole('button').map((b) => b.textContent)).toEqual(['Save']);
  });

  it('keeps its place when Download debug report comes: the space of the button is there from the start', async () => {
    const { options } = await view(tools(), withSave(true));
    const slot = options.toolbarEnd;
    // Before the first final state: Save, then a space that no one sees, reads or focuses (state.46).
    const placeholder = within(options.toolbarEnd).getByTestId('debug-report-placeholder');
    expect(slot.childElementCount).toBe(2);
    expect(slot.lastElementChild).toBe(placeholder);
    expect(placeholder.getAttribute('aria-hidden')).toBe('true');
    expect(placeholder.hasAttribute('inert')).toBe(true);
    expect(within(options.toolbarEnd).getAllByRole('button').map((b) => b.textContent)).toEqual(['Save']);

    act(() => options.onState({ state: 'ready', notices: [] }));
    expect(slot.childElementCount).toBe(2);
    expect(within(options.toolbarEnd).queryByTestId('debug-report-placeholder')).toBeNull();
    expect(slot.firstElementChild!.contains(saveButton())).toBe(true);
  });

  it('comes before Download debug report, which ends the toolbar (renderer.113)', async () => {
    const { options } = await view(tools(), withSave(true));
    act(() => options.onState({ state: 'ready', notices: [] }));
    const names = within(options.toolbarEnd)
      .getAllByRole('button')
      .map((b) => b.getAttribute('aria-label') ?? b.textContent);
    expect(names).toEqual(['Save', 'Download debug report']);
  });

  it.each([
    ['save-not-available', withSave(false)],
    ['no save, as from an older Source', lineResult],
  ])('shows none for %s', async (_name, result) => {
    const { options } = await view(tools(), result);
    // The picker shows, so the slot is drawn.
    expect(within(options.toolbarStart).getByRole('button', { name: /^Chart:/ })).toBeTruthy();
    expect(saveButton()).toBeNull();
  });

  it('goes when a refresh gives a save that is not available, and comes back when it is', async () => {
    const other = vi.fn(async () => ({ structuredContent: withSave(false), content: [] }));
    const call = tools({ other });
    const { options } = await view(call, withSave(true));
    expect(saveButton()).toBeTruthy();

    await refresh(options, call);
    await waitFor(() => expect(saveButton()).toBeNull());

    other.mockImplementation(async () => ({ structuredContent: withSave(true), content: [] }));
    renderer.update.mockClear();
    await refresh(options, call);
    expect(await screen.findByRole('button', { name: 'Save' })).toBeTruthy();
  });

  it('keeps an open form after a refresh that hides the control, and goes when the form closes', async () => {
    const save = vi.fn(async () => ({ isError: true, content: [{ type: 'text', text: 'save-forbidden: No.' }] }));
    const other = vi.fn(async () => ({ structuredContent: withSave(false), content: [] }));
    const call = tools({ save, other });
    const { options } = await view(call, withSave(true));
    fireEvent.click(saveButton()!);
    await refresh(options, call);

    // The user can still save from the form.
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    expect(await within(form()).findByRole('alert')).toHaveProperty('textContent', 'No.');
    expect(save).toHaveBeenCalledTimes(1);

    fireEvent.click(within(form()).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(saveButton()).toBeNull();
  });

  it.each([true, false])('stays as it was after a refresh that fails (available %s)', async (available) => {
    const other = vi.fn(async () => ({ isError: true, content: [{ type: 'text', text: 'boom' }] }));
    const call = tools({ other });
    const { options } = await view(call, withSave(available));
    // The picker shows, so the slot is drawn.
    expect(within(options.toolbarStart).getByRole('button', { name: /^Chart:/ })).toBeTruthy();
    expect(!!saveButton()).toBe(available);

    await refresh(options, call);
    expect(renderer.setRefreshed).toHaveBeenCalledWith(expect.any(String), false, 'boom');
    expect(!!saveButton()).toBe(available);
  });
});

// fixtures.33
describe.each([
  'save-conflict',
  'save-forbidden',
  'save-forbidden-read',
  'save-invalid-options',
  'save-not-found',
  'save-not-found-folder',
  'save-result',
  'save-result-new',
  'save-result-new-folder',
])('save of the set %s (fixtures.33)', (set) => {
  const saveArgs = readVizFixture(set, 'save-args.json');
  const { chart, ...target } = saveArgs;
  let retryArgs: unknown;
  try {
    retryArgs = readVizFixture(set, 'save-retry-args.json');
  } catch {
    // With no save-retry-args.json, the App makes no second call.
  }
  // The second call of a retry saves the chart (save.51).
  const saveResult = retryArgs
    ? readVizFixture('save-result', 'save-result.json')
    : readVizFixture(set, 'save-result.json');

  it('calls save_chart with save-args.json, and with save-retry-args.json, and shows the answer', async () => {
    const save = vi.fn(async (_args: Record<string, unknown>) => saveResult);
    if (retryArgs) save.mockImplementationOnce(async () => readVizFixture(set, 'save-result.json'));
    let args = chart;
    try {
      args = readVizFixture(set, 'args.json');
    } catch {
      // With no args.json, the last tool arguments are the chart of save-args.json.
    }
    const { app } = await view(tools({ save, hits: targetHits(target) }), withSave(true), args);
    fireEvent.click(saveButton()!);
    await pickTarget(target);
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(save).toHaveBeenCalledTimes(retryArgs ? 2 : 1));
    expect(save.mock.calls.map(([args]) => args)).toEqual(retryArgs ? [saveArgs, retryArgs] : [saveArgs]);
    if (saveResult.isError) {
      const message = saveResult.content[0].text.replace(/^[a-z][a-z-]*: /, '');
      expect(await within(form()).findByRole('alert')).toHaveProperty('textContent', message);
      return;
    }
    // A save closes the form, and the banner shows the dashboard, its link and the dropped options.
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const { dashboard, dropped } = saveResult.structuredContent;
    expect(screen.getByText(new RegExp(`Saved to ${dashboard.title}\\.`))).toBeTruthy();
    const link = screen.queryByRole('button', { name: 'Open dashboard' });
    expect(!!link).toBe(!!dashboard.url);
    for (const path of dropped) expect(screen.getByText(new RegExp(path.replaceAll('.', '\\.')))).toBeTruthy();
    expect(!!screen.queryByText(/The panel has the default options\./)).toBe(!!retryArgs);
    if (link) {
      fireEvent.click(link);
      expect(app.openLink).toHaveBeenCalledWith({ url: dashboard.url });
    }
  });
});

describe('saved dashboard link', () => {
  it.each(['javascript:alert(1)', 'data:text/html,x', 'https://user:pass@grafana.example/d/x'])(
    'shows no Open dashboard for %s',
    async (url) => {
      const saved = readVizFixture('save-result', 'save-result.json');
      const saveResult = {
        ...saved,
        structuredContent: { ...saved.structuredContent, dashboard: { ...saved.structuredContent.dashboard, url } },
      };
      const { chart, ...target } = readVizFixture('save-result', 'save-args.json');
      await view(tools({ save: async () => saveResult, hits: targetHits(target) }), withSave(true), chart);
      fireEvent.click(saveButton()!);
      await pickTarget(target);
      fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));

      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      expect(screen.queryByRole('button', { name: 'Open dashboard' })).toBeNull();
    },
  );
});

describe('save retry (save.51)', () => {
  const invalid = readVizFixture('save-invalid-options', 'save-result.json');

  it('shows the tool error of the second call, and makes no third call', async () => {
    const save = vi.fn(async (_args: Record<string, unknown>) => invalid);
    await view(tools({ save }), withSave(true), readVizFixture('save-invalid-options', 'save-args.json').chart);
    fireEvent.click(saveButton()!);
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));

    expect(await within(form()).findByRole('alert')).toHaveProperty(
      'textContent',
      invalid.content[0].text.replace(/^invalid-options: /, ''),
    );
    expect(save).toHaveBeenCalledTimes(2);
    expect(save.mock.calls[1][0]).toEqual({
      title: 'Mine',
      chart: expect.not.objectContaining({ options: expect.anything() }),
    });
  });
});

describe('save wait (save.56)', () => {
  /** Starts a save to a new dashboard whose answer comes only with the resolve of the call. */
  async function waitingSave() {
    const answers: Array<(result: object) => void> = [];
    const refusals: Array<(cause: Error) => void> = [];
    const save = vi.fn(
      () =>
        new Promise((resolve, reject) => {
          answers.push(resolve);
          refusals.push(reject);
        }),
    );
    await view(tools({ save }), withSave(true));
    fireEvent.click(saveButton()!);
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    vi.useFakeTimers();
    try {
      fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
      await act(async () => vi.advanceTimersByTimeAsync(60_000));
    } finally {
      vi.useRealTimers();
    }
    return { save, answers, refusals };
  }
  const noAnswer = /The App got no answer to the save/;

  it('stops the wait after saveTimeoutMs, tells the user, and lets the user save again', async () => {
    const { save } = await waitingSave();
    expect(within(form()).getByRole('alert').textContent).toMatch(noAnswer);
    expect(within(form()).getByRole('alert').textContent).toMatch(/another save can add a second panel/);
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    expect(save).toHaveBeenCalledTimes(2);
  });

  it('shows a late result as a saved panel while a newer save waits, and after that save fails', async () => {
    const { answers } = await waitingSave();
    vi.useFakeTimers();
    try {
      fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
      await act(async () => answers[0](readVizFixture('save-result-new', 'save-result.json')));
      expect(screen.getByText(/Saved to HTTP requests\./)).toBeTruthy();
      // The newer save still waits.
      expect(within(form()).getByRole('button', { name: 'Saving…' })).toBeTruthy();

      await act(async () => vi.advanceTimersByTimeAsync(60_000));
    } finally {
      vi.useRealTimers();
    }
    expect(within(form()).getByRole('alert').textContent).toMatch(noAnswer);
    expect(screen.getByText(/Saved to HTTP requests\./)).toBeTruthy();
  });

  it('keeps a late saved panel through a newer save that fails', async () => {
    const { answers } = await waitingSave();
    await act(async () => answers[0](readVizFixture('save-result-new', 'save-result.json')));
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    expect(screen.getByText(/Saved to HTTP requests\./)).toBeTruthy();
    await act(async () => answers[1]({ isError: true, content: [{ type: 'text', text: 'save-conflict: Changed.' }] }));
    expect(screen.getByText(/Saved to HTTP requests\./)).toBeTruthy();
  });

  it('shows a newer save that fails after Cancel over a late saved panel', async () => {
    const { answers } = await waitingSave();
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    await act(async () => answers[0](readVizFixture('save-result-new', 'save-result.json')));
    fireEvent.click(within(form()).getByRole('button', { name: 'Cancel' }));
    await act(async () => answers[1]({ isError: true, content: [{ type: 'text', text: 'save-conflict: Changed.' }] }));
    expect(screen.getByRole('alert').textContent).toMatch(/Changed\./);
    expect(screen.queryByText(/Saved to HTTP requests\./)).toBeNull();
  });

  it('does not replace the panel of a newer save with a late result', async () => {
    const { answers } = await waitingSave();
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    await act(async () => answers[1](readVizFixture('save-result', 'save-result.json')));
    await act(async () => answers[0](readVizFixture('save-result-new', 'save-result.json')));
    expect(screen.getByText(/Saved to HTTP overview\./)).toBeTruthy();
    expect(screen.queryByText(/Saved to HTTP requests\./)).toBeNull();
  });

  it('does nothing for a late tool error or a late JSON-RPC error', async () => {
    const { answers, refusals } = await waitingSave();
    await act(async () => answers[0]({ isError: true, content: [{ type: 'text', text: 'save-conflict: Changed.' }] }));
    expect(within(form()).getByRole('alert').textContent).toMatch(noAnswer);

    // A second save also waits past saveTimeoutMs, and then the Host refuses it.
    vi.useFakeTimers();
    try {
      fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
      await act(async () => vi.advanceTimersByTimeAsync(60_000));
    } finally {
      vi.useRealTimers();
    }
    await act(async () => refusals[1](new Error('Method not found')));
    expect(within(form()).getByRole('alert').textContent).toMatch(noAnswer);
  });
});

describe('save', () => {
  it('saves one time while it waits for the Host (save.49)', async () => {
    let answer!: (result: object) => void;
    const save = vi.fn(() => new Promise((resolve) => (answer = resolve)));
    await view(tools({ save }), withSave(true));
    fireEvent.click(saveButton()!);
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    const submit = within(form()).getByRole('button', { name: 'Save' });
    fireEvent.click(submit);
    await waitFor(() => expect(within(form()).getByRole('button', { name: 'Saving…' })).toBeTruthy());
    fireEvent.click(within(form()).getByRole('button', { name: 'Saving…' }));
    expect(save).toHaveBeenCalledTimes(1);

    await act(async () => answer(readVizFixture('save-result-new', 'save-result.json')));
    expect(await screen.findByText(/Saved to HTTP requests\./)).toBeTruthy();
  });

  it('shows that it could not save when the Host answers with a JSON-RPC error (save.53)', async () => {
    const save = vi.fn(async () => {
      throw new Error('Method not found');
    });
    await view(tools({ save }), withSave(true));
    fireEvent.click(saveButton()!);
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    expect(await within(form()).findByRole('alert')).toHaveProperty(
      'textContent',
      'The App could not save the chart. Ask in the chat to save it.',
    );
  });

  it('needs a title for a new dashboard, and a picked dashboard for one that exists', async () => {
    await view(tools({ hits: targetHits({ dashboardUid: 'd1' }) }), withSave(true));
    fireEvent.click(saveButton()!);
    const submit = () => within(form()).getByRole('button', { name: 'Save' }) as HTMLButtonElement;
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: '  ' } });
    expect(submit().disabled).toBe(true);

    fireEvent.click(within(form()).getByRole('radio', { name: 'Existing dashboard' }));
    expect(submit().disabled).toBe(true);
    fireEvent.click(await within(form()).findByRole('option', { name: 'Dashboard d1' }));
    expect(submit().disabled).toBe(false);
  });

  it('searches the dashboards with the typed text, and shows a failed search', async () => {
    const call = tools();
    await view(call, withSave(true));
    fireEvent.click(saveButton()!);
    fireEvent.click(within(form()).getByRole('radio', { name: 'Existing dashboard' }));
    fireEvent.change(within(form()).getByRole('searchbox', { name: 'Search dashboards' }), {
      target: { value: ' http ' },
    });
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith({ name: 'search_dashboards', arguments: { query: 'http', limit: 20 } }),
    );

    call.mockImplementation(async () => ({ isError: true, content: [{ type: 'text', text: 'search is off' }] }));
    fireEvent.change(within(form()).getByRole('searchbox', { name: 'Search dashboards' }), {
      target: { value: 'api' },
    });
    expect(await within(form()).findByText('search is off')).toBeTruthy();
  });

  it('does not submit the form on Enter in a search', async () => {
    const save = vi.fn();
    await view(tools({ save }), withSave(true));
    fireEvent.click(saveButton()!);
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    const search = within(form()).getByRole('searchbox', { name: 'Search folders' });
    // false: the default action, the submit of the form, is prevented.
    expect(fireEvent.keyDown(search, { key: 'Enter' })).toBe(false);
    expect(save).not.toHaveBeenCalled();
  });

  it('clears the pick when the search text changes', async () => {
    await view(tools({ hits: targetHits({ dashboardUid: 'd1', folderUid: 'f1' }) }), withSave(true));
    fireEvent.click(saveButton()!);
    const folder = await within(form()).findByRole('option', { name: 'Folder f1' });
    fireEvent.click(folder);
    expect(folder.getAttribute('aria-selected')).toBe('true');
    fireEvent.change(within(form()).getByRole('searchbox', { name: 'Search folders' }), { target: { value: 'x' } });
    expect(within(form()).getByRole('option', { name: 'Dashboards (no folder)' }).getAttribute('aria-selected')).toBe(
      'true',
    );

    fireEvent.click(within(form()).getByRole('radio', { name: 'Existing dashboard' }));
    fireEvent.click(await within(form()).findByRole('option', { name: 'Dashboard d1' }));
    fireEvent.change(within(form()).getByRole('searchbox', { name: 'Search dashboards' }), { target: { value: 'x' } });
    expect((within(form()).getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('searches and saves in the org of the chart', async () => {
    const save = vi.fn(async () => readVizFixture('save-result-new', 'save-result.json'));
    const call = tools({ save });
    await view(call, withSave(true), lineArgs, { input: { orgId: 2 } });
    fireEvent.click(saveButton()!);
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith({ name: 'search_folders', arguments: { query: '', orgId: 2 } }),
    );
    fireEvent.click(within(form()).getByRole('radio', { name: 'Existing dashboard' }));
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith({ name: 'search_dashboards', arguments: { limit: 20, orgId: 2 } }),
    );
    fireEvent.click(within(form()).getByRole('radio', { name: 'New dashboard' }));
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({ title: 'Mine', orgId: 2 })));
  });

  it('says that search is not available when the server has no search tools', async () => {
    const call = tools();
    call.mockImplementation(async () => {
      throw new Error('MCP error -32602: unknown tool "search_folders"');
    });
    await view(call, withSave(true));
    fireEvent.click(saveButton()!);
    expect(await within(form()).findByText('Search is not available on this server.')).toBeTruthy();
  });

  it('takes the color mode of the shell, out of it on the body', async () => {
    await view(tools(), withSave(true), lineArgs, { context: { theme: 'dark' } });
    await waitFor(() => expect(document.querySelector('[data-color-mode="dark"]')).toBeTruthy());
    fireEvent.click(saveButton()!);
    expect(form().getAttribute('data-color-mode')).toBe('dark');
  });

  it('shows a save after an Ask in chat that failed', async () => {
    const sendMessage = vi.fn(async () => Promise.reject(new Error('Method not found')));
    const save = vi.fn(async () => readVizFixture('save-result-new', 'save-result.json'));
    const { options } = await view(tools({ save }), withSave(true), lineArgs, { sendMessage });
    const request = readVizFixture('hostile-message', 'message.json').cases[3].request;
    act(() => options.onMessage(request));
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('The chat did not take the message.'));

    fireEvent.click(saveButton()!);
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    expect(await screen.findByText(/Saved to HTTP requests\./)).toBeTruthy();
  });
});

// fixtures.34
describe.each([
  'save-conflict',
  'save-forbidden',
  'save-forbidden-read',
  'save-invalid-options',
  'save-not-found',
  'save-not-found-folder',
  'save-result',
  'save-result-new',
  'save-result-new-folder',
])('refused save of the set %s (fixtures.34)', (set) => {
  const saveArgs = readVizFixture(set, 'save-args.json');
  const { chart, ...target } = saveArgs;

  it('sends the save to the chat only when the user asks, with the arguments of save-args.json (save.53, save.54)', async () => {
    const save = vi.fn(async () => {
      throw new Error('Method not found');
    });
    const { app } = await view(tools({ save, hits: targetHits(target) }), withSave(true), chart);
    fireEvent.click(saveButton()!);
    await pickTarget(target);
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    expect(await within(form()).findByRole('alert')).toHaveProperty(
      'textContent',
      'The App could not save the chart. Ask in the chat to save it.',
    );
    expect(app.sendMessage).not.toHaveBeenCalled();

    fireEvent.click(within(form()).getByRole('button', { name: 'Send to chat' }));
    expect(app.sendMessage).toHaveBeenCalledTimes(1);
    const [{ role, content }] = vi.mocked(app.sendMessage).mock.calls[0];
    expect(role).toBe('user');
    expect(content).toHaveLength(1);
    const text = (content[0] as { text: string }).text;
    const [prefix, json] = text.split('Arguments: ');
    expect(prefix).toBe(
      'Save this chart to Grafana. Call save_chart with the arguments below. If you do not have the save_chart ' +
        'tool, do not save the chart with another tool, and tell me that save is not available. ',
    );
    expect(JSON.parse(json)).toEqual(saveArgs);
    // JSON with no white space, as JSON.stringify gives it.
    expect(json).toBe(JSON.stringify(JSON.parse(json)));
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

describe('refused save', () => {
  const refuse = vi.fn(async () => {
    throw new Error('Method not found');
  });
  /** Saves to a new dashboard, and the Host refuses the call. */
  async function refusedSave(chart: object = lineArgs, capabilities: object = {}, save = refuse) {
    const shown = await view(tools({ save }), withSave(true), chart, { capabilities });
    fireEvent.click(saveButton()!);
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    await within(form()).findByRole('alert');
    return shown;
  }

  it('shows no Send to chat for a Host that takes no text messages (state.20)', async () => {
    await refusedSave(lineArgs, { message: {} });
    expect(within(form()).getByRole('alert').textContent).toMatch(/Ask in the chat to save it/);
    expect(within(form()).queryByRole('button', { name: 'Send to chat' })).toBeNull();
  });

  it('shows no Send to chat when the text is longer than maxSaveMessageChars (save.55)', async () => {
    const long = { ...lineArgs, queries: [{ ...lineArgs.queries[0], expr: 'x'.repeat(4_000) }] };
    await refusedSave(long);
    expect(within(form()).getByRole('alert').textContent).toMatch(/Ask in the chat to save it/);
    expect(within(form()).queryByRole('button', { name: 'Send to chat' })).toBeNull();
  });

  it('sends the arguments of the refused retry after invalid-options', async () => {
    const invalid = readVizFixture('save-invalid-options', 'save-result.json');
    const save = vi.fn().mockResolvedValueOnce(invalid).mockRejectedValueOnce(new Error('Method not found'));
    const chart = readVizFixture('save-invalid-options', 'save-args.json').chart;
    const { app } = await refusedSave(chart, {}, save);
    fireEvent.click(within(form()).getByRole('button', { name: 'Send to chat' }));
    const text = (vi.mocked(app.sendMessage).mock.calls[0][0].content[0] as { text: string }).text;
    expect(JSON.parse(text.split('Arguments: ')[1])).toEqual({
      title: 'Mine',
      chart: readVizFixture('save-invalid-options', 'save-retry-args.json').chart,
    });
  });

  it('gives the text to copy when the Host does not take the message (state.27)', async () => {
    const { app } = await refusedSave();
    vi.mocked(app.sendMessage).mockResolvedValueOnce({ isError: true });
    fireEvent.click(within(form()).getByRole('button', { name: 'Send to chat' }));
    const box = (await screen.findByRole('textbox', { name: 'Message text' })) as HTMLTextAreaElement;
    expect(box.value).toMatch(/^Save this chart to Grafana\./);
    expect(box.readOnly).toBe(true);
  });

  it('shows no Send to chat while Ask in chat waits for the Host (state.26)', async () => {
    const { app, options } = await view(tools({ save: refuse }), withSave(true), lineArgs);
    vi.mocked(app.sendMessage).mockImplementationOnce(() => new Promise(() => {}));
    const { onMessage } = options as unknown as { onMessage: (request: unknown) => void };
    act(() => onMessage(readVizFixture('hostile-message', 'message.json').cases[3].request));
    fireEvent.click(saveButton()!);
    fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: 'Mine' } });
    fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
    await within(form()).findByRole('alert');
    expect(within(form()).queryByRole('button', { name: 'Send to chat' })).toBeNull();
    expect(app.sendMessage).toHaveBeenCalledTimes(1);
  });

  it('gives Close, not Send to chat, in the banner after the form closes', async () => {
    const { app } = await refusedSave();
    fireEvent.click(within(form()).getByRole('button', { name: 'Cancel' }));
    expect(screen.getByText('The App could not save the chart. Ask in the chat to save it.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Send to chat' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByText('The App could not save the chart. Ask in the chat to save it.')).toBeNull();
    expect(app.sendMessage).not.toHaveBeenCalled();
  });

  it('shows Send to chat only for the target of the refused save', async () => {
    await refusedSave();
    const title = within(form()).getByRole('textbox', { name: 'Title' });
    fireEvent.change(title, { target: { value: 'Other' } });
    expect(within(form()).queryByRole('button', { name: 'Send to chat' })).toBeNull();
    fireEvent.change(title, { target: { value: 'Mine' } });
    expect(within(form()).getByRole('button', { name: 'Send to chat' })).toBeTruthy();
  });
});

describe('options on a switch (fixtures.46)', () => {
  const args = readVizFixture('options', 'args.json');
  const result = { ...readVizFixture('options', 'result.json'), save: { available: true } };
  const { preset: _preset, options: _options, fieldConfig: _fieldConfig, ...bare } = args;

  it('saves no options for an alternative, and the options again after a switch back', async () => {
    const save = vi.fn(async (_args: Record<string, unknown>) => ({
      isError: true,
      content: [{ type: 'text', text: 'save-failed: The dashboard is gone.' }],
    }));
    const { host } = await view(tools({ save }), result, args);
    const saveTo = async (title: string) => {
      fireEvent.click(saveButton()!);
      fireEvent.change(within(form()).getByRole('textbox', { name: 'Title' }), { target: { value: title } });
      fireEvent.click(within(form()).getByRole('button', { name: 'Save' }));
      await within(form()).findByRole('alert');
    };

    act(() => host.pickVizChart('barchart'));
    await saveTo('One');
    expect(save.mock.calls[0][0].chart).toEqual({ ...bare, type: 'barchart' });

    // The form stays open after the tool error (save.52).
    fireEvent.click(within(form()).getByRole('button', { name: 'Cancel' }));
    act(() => host.pickVizChart('timeseries'));
    await saveTo('Two');
    expect(save.mock.calls[1][0].chart).toEqual(args);
  });
});
