import type { App } from '@modelcontextprotocol/ext-apps';
import { afterEach, beforeEach, describe, expect, it, type Mock, vi } from 'vitest';

import { createAppHostState } from '../app/appHostState';
import { vectorSingleUnbounded } from './metricsFixtures';
import { readVizFixture } from './vizFixtures';

type Handlers = {
  ontoolinput?: (params: unknown) => void;
  ontoolresult?: (response: unknown) => void;
  onhostcontextchanged?: (context: unknown) => void;
};

const fixture = (file: string) => readVizFixture('prometheus-line', file);

function host(callServerTool: Mock = vi.fn()) {
  const app = {
    connect: () => Promise.resolve(),
    getHostContext: () => undefined,
    getHostCapabilities: () => ({ serverTools: {} }),
    callServerTool,
  } as unknown as App & Handlers;
  return { app, state: createAppHostState(app), callServerTool };
}

const ok = (payload: unknown) => ({ structuredContent: payload, content: [] });
const vizCall = { arguments: { toolName: 'query_datasource', arguments: fixture('args.json') } };

describe('createAppHostState with query_datasource', () => {
  it('keeps the result and the arguments of the viz spec', () => {
    const { app, state } = host();
    app.ontoolinput?.(vizCall);
    app.ontoolresult?.(ok(fixture('result.json')));
    const snapshot = state.getSnapshot();
    expect(snapshot.isError).toBe(false);
    expect(snapshot.viz?.chart).toBe('timeseries');
    expect(snapshot.vizArgs?.datasourceUid).toBe('lgtm-prometheus');
    expect(snapshot.result).toBeUndefined();
  });

  it('does not read a Prometheus payload as a viz result', () => {
    const { app, state } = host();
    app.ontoolinput?.(vizCall);
    app.ontoolresult?.(ok(vectorSingleUnbounded));
    expect(state.getSnapshot().viz).toBeUndefined();
    expect(state.getSnapshot().isError).toBe(true);
  });

  it('shows a neutral line for the schema answer of a call with no arguments (#1826)', () => {
    const { app, state } = host();
    const schemaAnswer = { isError: true, content: [{ type: 'text', text: 'Schema of arguments: {}' }] };
    app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: {} } });
    app.ontoolresult?.(schemaAnswer);
    expect(state.getSnapshot().isError).toBe(false);
    expect(state.getSnapshot().status).toMatch(/Preparing the data source query/);

  });

  it('knows the schema answer when the call has no arguments field', () => {
    const { app, state } = host();
    app.ontoolinput?.({ arguments: { toolName: 'query_datasource' } });
    app.ontoolresult?.({ isError: true, content: [{ type: 'text', text: 'Schema of arguments: {}' }] });
    expect(state.getSnapshot().isError).toBe(false);
    expect(state.getSnapshot().status).toMatch(/Preparing the data source query/);
  });

  it('shows another error of a call with no arguments as an error', () => {
    const { app, state } = host();
    app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: {}, orgId: 2 } });
    app.ontoolresult?.({ isError: true, content: [{ type: 'text', text: 'orgId belongs on render_grafana_app, outside arguments' }] });
    expect(state.getSnapshot().isError).toBe(true);
    expect(state.getSnapshot().status).toMatch(/The query failed/);
  });

  it('clears the viz view when the next call is another tool', () => {
    const { app, state } = host();
    app.ontoolinput?.(vizCall);
    app.ontoolresult?.(ok(fixture('result.json')));
    app.ontoolinput?.({ arguments: { toolName: 'query_prometheus', arguments: { expr: 'up', datasourceUid: 'prom' } } });
    expect(state.getSnapshot().viz).toBeUndefined();
    expect(state.getSnapshot().vizArgs).toBeUndefined();
    app.ontoolresult?.(ok(vectorSingleUnbounded));
    expect(state.getSnapshot().viz).toBeUndefined();
    expect(state.getSnapshot().result).toBeDefined();
  });

  it('keeps the time zone of the host context (spec.6)', () => {
    const { app, state } = host();
    app.onhostcontextchanged?.({ theme: 'dark', timeZone: 'Europe/Paris' });
    app.onhostcontextchanged?.({ theme: 'light' });
    expect(state.getSnapshot().timeZone).toBe('Europe/Paris');
    expect(state.getSnapshot().colorMode).toBe('light');
  });
});

describe('refreshViz', () => {
  function shown(callServerTool: Mock = vi.fn(async () => ok(fixture('result.json')))) {
    const h = host(callServerTool);
    h.app.ontoolinput?.(vizCall);
    h.app.ontoolresult?.(ok(fixture('result.json')));
    return h;
  }

  it('calls render_grafana_app with query_datasource and the last arguments (refresh.9)', async () => {
    const { state, callServerTool } = shown();
    const before = state.getSnapshot();

    expect(await state.refreshViz({ id: 'r1', cause: 'timeRange', from: 'now-6h', to: 'now' })).toBeUndefined();
    expect(callServerTool).toHaveBeenCalledWith({
      name: 'render_grafana_app',
      arguments: { toolName: 'query_datasource', arguments: { ...fixture('args.json'), from: 'now-6h', to: 'now' } },
    });
    const after = state.getSnapshot();
    expect(after.viz).not.toBe(before.viz);
    expect(after.vizArgs).toMatchObject({ from: 'now-6h', to: 'now' });
    expect(after.generation).toBe(before.generation);
  });

  it('sends the orgId of the tool input outside the arguments', async () => {
    const { app, state, callServerTool } = shown();
    app.ontoolinput?.({ arguments: { ...vizCall.arguments, orgId: 3 } });
    app.ontoolresult?.(ok(fixture('result.json')));
    await state.refreshViz({ id: 'r1', cause: 'refresh' });
    expect(callServerTool.mock.calls.at(-1)?.[0]).toMatchObject({ arguments: { orgId: 3 } });
  });

  it('gives the error and keeps the chart when the call fails (refresh.11)', async () => {
    const { state } = shown(vi.fn(async () => ({ isError: true, content: [{ type: 'text', text: 'boom' }] })));
    const before = state.getSnapshot();
    expect(await state.refreshViz({ id: 'r1', cause: 'refresh' })).toEqual({ error: 'boom' });
    expect(state.getSnapshot().viz).toBe(before.viz);
    expect(state.getSnapshot().isError).toBe(false);
  });

  it('gives the error when the host declines the call', async () => {
    const { state } = shown(vi.fn(async () => Promise.reject(new Error('The user declined.'))));
    expect(await state.refreshViz({ id: 'r1', cause: 'refresh' })).toEqual({ error: 'The user declined.' });
  });

  it('draws the last request only (refresh.14)', async () => {
    let finishFirst: (value: unknown) => void = () => {};
    const callServerTool = vi
      .fn()
      .mockImplementationOnce(() => new Promise((resolve) => (finishFirst = resolve)))
      .mockImplementationOnce(async () => ok({ ...fixture('result.json'), chart: 'barchart' }));
    const { state } = shown(callServerTool);

    const first = state.refreshViz({ id: 'r1', cause: 'refresh' });
    await state.refreshViz({ id: 'r2', cause: 'refresh' });
    finishFirst(ok(fixture('result.json')));

    expect(await first).toBeUndefined();
    expect(state.getSnapshot().viz?.chart).toBe('barchart');
  });

  it('drops a refresh that ends after a new tool call', async () => {
    let finish: (value: unknown) => void = () => {};
    const { app, state } = shown(vi.fn(() => new Promise((resolve) => (finish = resolve))));
    const pending = state.refreshViz({ id: 'r1', cause: 'refresh' });
    app.ontoolinput?.(vizCall);
    finish({ isError: true, content: [{ type: 'text', text: 'boom' }] });

    expect(await pending).toBeUndefined();
    expect(state.getSnapshot().viz).toBeUndefined();
  });
});

describe('saved view state (#1845)', () => {
  afterEach(() => localStorage.clear());

  const refreshed = { ...fixture('result.json'), grafanaUrl: 'https://refreshed.example' };

  /** A mount of the App: the host gives the tool call and its result, with the view id of the server. */
  function mount(viewUUID: string | undefined, callServerTool: Mock = vi.fn(async () => ok(refreshed))) {
    const updateModelContext: Mock = vi.fn(async () => ({}));
    const app = {
      connect: () => Promise.resolve(),
      getHostContext: () => undefined,
      getHostCapabilities: () => ({ serverTools: {}, updateModelContext: {} }),
      callServerTool,
      updateModelContext,
    } as unknown as App & Handlers;
    const state = createAppHostState(app);
    // The result of each update that the listeners get.
    const seen: unknown[] = [];
    state.subscribe(() => seen.push(state.getSnapshot().viz));
    app.ontoolinput?.(vizCall);
    app.ontoolresult?.({ ...ok(fixture('result.json')), ...(viewUUID && { _meta: { viewUUID } }) });
    return { app, state, callServerTool, updateModelContext, seen };
  }

  /** A store with space for `most` saved views: one more view gives the quota error. */
  function storeOf(most: number) {
    const setItem = Storage.prototype.setItem;
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key, value) {
      const views = Array.from({ length: this.length }, (_, i) => this.key(i)).filter((k) => k?.startsWith(VIEW));
      if (!views.includes(key) && views.length >= most) throw new DOMException('full', 'QuotaExceededError');
      setItem.call(this, key, value);
    });
  }

  const VIEW = 'grafana-viz-view:';
  /** Sets the clock to a number of hours after the start of the test. */
  let now: ReturnType<typeof vi.spyOn>;
  beforeEach(() => {
    now = vi.spyOn(Date, 'now').mockReturnValue(1_800_000_000_000);
  });
  const at = (hours: number) => now.mockReturnValue(1_800_000_000_000 + hours * 3_600_000);

  async function changed(viewUUID: string | undefined) {
    const { state } = mount(viewUUID);
    await state.refreshViz({ id: 'r1', cause: 'timeRange', from: 'now-6h', to: 'now' });
    state.pickVizChart('barchart');
  }

  it('restores the range, the pick and the result after a remount, with no query', async () => {
    await changed('view-1');
    const { state, callServerTool } = mount('view-1');
    const snapshot = state.getSnapshot();
    expect(snapshot.vizArgs).toEqual({ ...fixture('args.json'), from: 'now-6h', to: 'now' });
    expect(snapshot.vizChart).toBe('barchart');
    expect(snapshot.viz).toEqual(refreshed);
    expect(callServerTool).not.toHaveBeenCalled();
  });

  it.each([
    ['another view', 'view-1', 'view-2'],
    ['a host that gives no view id', undefined, undefined],
  ])('starts from the tool call for %s', async (_name, saved, mounted) => {
    await changed(saved);
    const snapshot = mount(mounted).state.getSnapshot();
    expect(snapshot.vizArgs).toEqual(fixture('args.json'));
    expect(snapshot.vizChart).toBeUndefined();
    expect(snapshot.viz).toEqual(fixture('result.json'));
  });

  it('tells the model of a restored view at its first draw, which is not what the model asked for (state.16)', async () => {
    // A range only: a picked chart sends the model context with no saved view too.
    await mount('view-1').state.refreshViz({ id: 'r1', cause: 'timeRange', from: 'now-6h', to: 'now' });
    const { state, updateModelContext } = mount('view-1');
    state.reportVizState({ state: 'ready', notices: [] }, state.getSnapshot().generation);
    expect(updateModelContext).toHaveBeenCalledTimes(1);
    expect(updateModelContext.mock.calls[0][0].content[0].text).toContain('Time range of the arguments: now-6h to now.');
  });

  it('gives the saved view in the same update as the result, never the replayed result first', async () => {
    await changed('view-1');
    expect(mount('view-1').seen).toEqual([undefined, refreshed]);
  });

  it('removes only the oldest other view when the store is full', async () => {
    await changed('view-1');
    at(1);
    await changed('view-2');
    storeOf(2);
    at(2);
    await changed('view-3');

    expect(localStorage.getItem(`${VIEW}view-1`)).toBeNull();
    expect(mount('view-2').state.getSnapshot().vizChart).toBe('barchart');
    expect(mount('view-3').state.getSnapshot().vizChart).toBe('barchart');
  });

  it('keeps the older record of the view when the store is full with no other view to remove', async () => {
    const { state } = mount('view-1');
    await state.refreshViz({ id: 'r1', cause: 'timeRange', from: 'now-6h', to: 'now' });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError');
    });
    state.pickVizChart('barchart');

    const restored = mount('view-1').state.getSnapshot();
    expect(restored.vizArgs).toMatchObject({ from: 'now-6h' });
    expect(restored.vizChart).toBeUndefined();
  });

  it('removes no view for an error that is not a full store', async () => {
    await changed('view-1');
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });
    await changed('view-2');

    expect(localStorage.getItem(`${VIEW}view-1`)).not.toBeNull();
    expect(mount('view-2').state.getSnapshot().viz).toEqual(fixture('result.json'));
  });

  it('does not save a view over the size limit, and keeps its older record and the other views', async () => {
    await changed('view-1');
    const large = { ...refreshed, grafanaUrl: 'x'.repeat(2 << 20) };
    const { state } = mount('view-2', vi.fn().mockResolvedValueOnce(ok(refreshed)).mockResolvedValueOnce(ok(large)));
    await state.refreshViz({ id: 'r1', cause: 'timeRange', from: 'now-6h', to: 'now' });
    await state.refreshViz({ id: 'r2', cause: 'timeRange', from: 'now-12h', to: 'now' });
    expect(state.getSnapshot().viz).toEqual(large);

    expect(mount('view-2').state.getSnapshot().vizArgs).toMatchObject({ from: 'now-6h' });
    expect(localStorage.getItem(`${VIEW}view-1`)).not.toBeNull();
  });

  /** The view ids of the records in the store. */
  const savedIds = () =>
    Array.from({ length: localStorage.length }, (_, i) => localStorage.key(i)!.slice(VIEW.length)).sort();

  it('keeps the 10 views that the user changed last, and removes the older ones', async () => {
    for (let i = 0; i < 12; i++) {
      at(i);
      await changed(`view-${String(i).padStart(2, '0')}`);
    }
    expect(savedIds()).toEqual(['02', '03', '04', '05', '06', '07', '08', '09', '10', '11'].map((n) => `view-${n}`));
  });

  it('counts a restored view as the newest, so a later save removes another view', async () => {
    for (let i = 0; i < 10; i++) {
      at(i);
      await changed(`view-${String(i).padStart(2, '0')}`);
    }
    at(100);
    expect(mount('view-00').state.getSnapshot().vizChart).toBe('barchart');
    at(101);
    await changed('view-10');
    expect(savedIds()).toEqual(['00', '02', '03', '04', '05', '06', '07', '08', '09', '10'].map((n) => `view-${n}`));
  });

  it('removes no view when the Apps of many old views start, whatever their age (#1854)', async () => {
    for (let i = 0; i < 5; i++) {
      at(i);
      await changed(`view-0${i}`);
    }
    // A session with five charts, opened again after a long time: each App starts before the next one loads.
    at(1000);
    for (let i = 0; i < 5; i++) expect(mount(`view-0${i}`).state.getSnapshot().vizChart).toBe('barchart');
  });

  it('ignores a record that is not JSON', () => {
    localStorage.setItem(`${VIEW}view-1`, '{');
    expect(mount('view-1').state.getSnapshot().viz).toEqual(fixture('result.json'));
  });

  it('refreshes an old restored relative view when the host has serverTools, and clears vizRestoredAt (#1877)', async () => {
    await changed('view-1');
    const latest = { ...refreshed, grafanaUrl: 'https://fresh-after-restore.example' };
    at(2);
    const callServerTool = vi.fn(async () => ok(latest));
    const { state, updateModelContext } = mount('view-1', callServerTool);
    // Before handshake/refresh settles, vizRestoredAt exposes the original save time.
    expect(state.getSnapshot().vizRestoredAt).toBe(1_800_000_000_000);
    state.reportVizState({ state: 'ready', notices: [] }, state.getSnapshot().generation);
    expect(updateModelContext).toHaveBeenLastCalledWith({
      content: [{ type: 'text', text: expect.stringContaining(`Saved at: ${new Date(1_800_000_000_000).toISOString()}.`) }],
    });

    await vi.waitFor(() => expect(callServerTool).toHaveBeenCalledTimes(1));
    await vi.waitFor(() => expect(state.getSnapshot().vizRestoredAt).toBeUndefined());
    expect(state.getSnapshot().viz).toEqual(latest);
    expect(state.getSnapshot().vizChart).toBe('barchart');
    expect(updateModelContext.mock.calls.at(-1)?.[0].content[0].text).not.toContain('Saved at:');
  });

  it('keeps vizRestoredAt and the original save time across remounts when the host has no serverTools (#1877)', async () => {
    await changed('view-1');
    const mountWithoutRefresh = () => {
      const callServerTool = vi.fn(async () => ok(refreshed));
      const updateModelContext = vi.fn(async () => ({}));
      const app = {
        connect: () => Promise.resolve(),
        getHostContext: () => undefined,
        getHostCapabilities: () => ({ updateModelContext: {} }),
        callServerTool,
        updateModelContext,
      } as unknown as App & Handlers;
      const state = createAppHostState(app);
      app.ontoolinput?.(vizCall);
      app.ontoolresult?.({ ...ok(fixture('result.json')), _meta: { viewUUID: 'view-1' } });
      return { state, callServerTool, updateModelContext };
    };

    at(5);
    const first = mountWithoutRefresh();
    await Promise.resolve();
    expect(first.callServerTool).not.toHaveBeenCalled();
    expect(first.state.getSnapshot().vizRestoredAt).toBe(1_800_000_000_000);

    // A second remount hours later still shows the original data save time, not the time of the first remount.
    at(10);
    const second = mountWithoutRefresh();
    await Promise.resolve();
    expect(second.callServerTool).not.toHaveBeenCalled();
    expect(second.state.getSnapshot().vizRestoredAt).toBe(1_800_000_000_000);
    second.state.reportVizState({ state: 'ready', notices: [] }, second.state.getSnapshot().generation);
    expect(second.updateModelContext).toHaveBeenCalledWith({
      content: [{ type: 'text', text: expect.stringContaining(`Saved at: ${new Date(1_800_000_000_000).toISOString()}.`) }],
    });
  });

  it('keeps vizRestoredAt when the automatic refresh on restore fails (#1877)', async () => {
    await changed('view-1');
    at(2);
    const callServerTool = vi.fn(async () => {
      throw new Error('Host declined refresh');
    });
    const { state } = mount('view-1', callServerTool);
    await vi.waitFor(() => expect(callServerTool).toHaveBeenCalledTimes(1));
    expect(state.getSnapshot().vizRestoredAt).toBe(1_800_000_000_000);
    expect(state.getSnapshot().viz).toEqual(refreshed);
  });

  it('treats a legacy record without dataSavedAt as unknown age and refreshes it even if savedAt is recent (#1877)', async () => {
    const legacyNow = 1_800_000_000_000;
    vi.spyOn(Date, 'now').mockReturnValue(legacyNow + 5_000);
    localStorage.setItem(
      `${VIEW}view-legacy`,
      JSON.stringify({ savedAt: legacyNow, vizArgs: { ...fixture('args.json'), from: 'now-6h', to: 'now' }, viz: refreshed }),
    );
    const latest = { ...refreshed, grafanaUrl: 'https://fresh-legacy.example' };
    const callServerTool = vi.fn(async () => ok(latest));
    const { state, updateModelContext } = mount('view-legacy', callServerTool);
    // Legacy savedAt must not be treated as dataSavedAt or persisted as dataSavedAt before refresh completes.
    expect(state.getSnapshot().vizRestoredAt).toBe(0);
    const storedBeforeRefresh = JSON.parse(localStorage.getItem(`${VIEW}view-legacy`) ?? '{}');
    expect(storedBeforeRefresh.dataSavedAt).toBeUndefined();
    state.reportVizState({ state: 'ready', notices: [] }, state.getSnapshot().generation);
    expect(updateModelContext).toHaveBeenLastCalledWith({
      content: [{ type: 'text', text: expect.stringContaining('Saved data from an earlier session.') }],
    });

    await vi.waitFor(() => expect(callServerTool).toHaveBeenCalledTimes(1));
    await vi.waitFor(() => expect(state.getSnapshot().vizRestoredAt).toBeUndefined());
    const storedAfterRefresh = JSON.parse(localStorage.getItem(`${VIEW}view-legacy`) ?? '{}');
    expect(storedAfterRefresh.dataSavedAt).toBe(legacyNow + 5_000);
  });

  it('neither marks nor refreshes a restored view with an absolute time range (#1877)', async () => {
    const { state } = mount('view-abs');
    await state.refreshViz({
      id: 'r1',
      cause: 'timeRange',
      from: '2026-10-14T00:00:00Z',
      to: '2026-10-14T06:00:00Z',
    });
    at(48);
    const callServerTool = vi.fn(async () => ok(refreshed));
    const restored = mount('view-abs', callServerTool);
    await Promise.resolve();
    expect(restored.state.getSnapshot().vizRestoredAt).toBeUndefined();
    expect(callServerTool).not.toHaveBeenCalled();
  });
});

describe('pickVizChart', () => {
  const mismatch = { isError: true, content: [{ type: 'text', text: 'type-mismatch: barchart needs categories.' }] };

  function shown(callServerTool: Mock = vi.fn(async () => ok(fixture('result.json')))) {
    const h = host(callServerTool);
    h.app.ontoolinput?.(vizCall);
    h.app.ontoolresult?.(ok(fixture('result.json')));
    return h;
  }

  it('keeps an alternative of the result, and ignores a chart it does not have (spec.2)', () => {
    const { state } = shown();
    state.pickVizChart('nodeGraph');
    expect(state.getSnapshot().vizChart).toBeUndefined();
    state.pickVizChart('barchart');
    expect(state.getSnapshot().vizChart).toBe('barchart');
    expect(state.getSnapshot().vizArgs).toEqual(fixture('args.json'));
  });

  describe('with options of the chart of the model (refresh.20)', () => {
    const typed = { ...fixture('args.json'), type: 'timeseries' };
    const withOptions = { ...typed, options: { lineWidth: 2 }, fieldConfig: {} };

    function shownWithOptions() {
      const h = shown();
      h.app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: withOptions } });
      h.app.ontoolresult?.(ok(fixture('result.json')));
      return h;
    }
    const refreshed = (h: ReturnType<typeof shown>) => h.callServerTool.mock.calls.at(-1)![0].arguments.arguments;

    it('sends no options for another chart, and then does not keep them', async () => {
      const h = shownWithOptions();
      h.state.pickVizChart('barchart');
      expect(h.state.getSnapshot().vizArgs).toEqual(withOptions);
      await h.state.refreshViz({ id: 'r1', cause: 'refresh' });
      expect(refreshed(h)).toEqual({ ...typed, type: 'barchart' });
      // The new result has no options for a chart, so the kept arguments have none.
      expect(h.state.getSnapshot().vizArgs).toEqual(typed);
    });

    it('sends the options again after a switch back to the chart of the model, which still shows them', async () => {
      const h = shownWithOptions();
      h.state.pickVizChart('barchart');
      h.state.pickVizChart('timeseries');
      await h.state.refreshViz({ id: 'r1', cause: 'refresh' });
      expect(refreshed(h)).toEqual(withOptions);
      expect(h.state.getSnapshot().vizArgs).toEqual(withOptions);
    });
  });

  describe('options on a switch (fixtures.47)', () => {
    const args = readVizFixture('options', 'args.json');
    const { preset: _preset, options: _options, fieldConfig: _fieldConfig, ...bare } = args;

    function shownOptions(callServerTool: Mock) {
      const h = shown(callServerTool);
      h.app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: args } });
      h.app.ontoolresult?.(ok(readVizFixture('options', 'result.json')));
      return h;
    }
    const sent = (call: Mock, i: number) => call.mock.calls[i][0].arguments.arguments;

    it('keeps the options after a refresh of an alternative that fails (refresh.11)', async () => {
      const call = vi.fn(async () => ({ isError: true, content: [{ type: 'text', text: 'query-failed: down' }] }));
      const { state } = shownOptions(call);
      state.pickVizChart('barchart');
      await state.refreshViz({ id: 'r1', cause: 'refresh' });
      expect(sent(call, 0)).toEqual({ ...bare, type: 'barchart' });
      state.pickVizChart('timeseries');
      await state.refreshViz({ id: 'r2', cause: 'refresh' });
      expect(sent(call, 1)).toEqual(args);
    });

    it('drops the options after a refresh of an alternative that draws (refresh.20)', async () => {
      // The answer of the Source: prometheus-line with barchart as the chart and timeseries as an alternative.
      const line = fixture('result.json');
      const bar = line.alternatives.find((a: { chart: string }) => a.chart === 'barchart');
      const answer = {
        ...line,
        chart: bar.chart,
        panel: bar.panel,
        alternatives: line.alternatives.map((a: { chart: string }) =>
          a.chart === 'barchart' ? { chart: line.chart, panel: line.panel } : a,
        ),
      };
      const call = vi.fn(async () => ok(answer));
      const { state } = shownOptions(call);
      state.pickVizChart('barchart');
      await state.refreshViz({ id: 'r1', cause: 'refresh' });
      state.pickVizChart('timeseries');
      await state.refreshViz({ id: 'r2', cause: 'refresh' });
      expect(sent(call, 1)).toEqual(bare);
    });
  });

  it('refreshes with the picked chart as type, apart from the last arguments (refresh.8, refresh.9)', async () => {
    const { state, callServerTool } = shown(vi.fn(async () => ok({ ...fixture('result.json'), chart: 'barchart' })));
    state.pickVizChart('barchart');
    expect(await state.refreshViz({ id: 'r1', cause: 'refresh' })).toBeUndefined();
    expect(callServerTool.mock.calls[0][0].arguments.arguments).toEqual({ ...fixture('args.json'), type: 'barchart' });
    expect(state.getSnapshot().vizArgs).toEqual(fixture('args.json'));
    expect(state.getSnapshot().vizChart).toBe('barchart');
  });

  it('keeps the type of the model in the last arguments', async () => {
    const { app, state } = shown(vi.fn(async () => ok({ ...fixture('result.json'), chart: 'barchart' })));
    const typed = { ...fixture('args.json'), type: 'timeseries' };
    app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: typed } });
    app.ontoolresult?.(ok(fixture('result.json')));
    state.pickVizChart('barchart');
    await state.refreshViz({ id: 'r1', cause: 'timeRange', from: 'now-6h', to: 'now' });
    expect(state.getSnapshot().vizArgs).toEqual({ ...typed, from: 'now-6h', to: 'now' });
  });

  it('drops the pick when the Source picks the chart after type-mismatch (refresh.10)', async () => {
    const callServerTool = vi.fn().mockResolvedValueOnce(mismatch).mockResolvedValueOnce(ok(fixture('result.json')));
    const { state } = shown(callServerTool);
    state.pickVizChart('barchart');
    await state.refreshViz({ id: 'r1', cause: 'refresh' });
    const snapshot = state.getSnapshot();
    expect(callServerTool.mock.calls[1][0].arguments.arguments).toEqual(fixture('args.json'));
    expect(snapshot.vizChart).toBeUndefined();
    expect(snapshot.vizNotices).toEqual([expect.objectContaining({ code: 'chart-changed' })]);
    expect(snapshot.vizNotices?.[0].message).toContain('barchart');
  });

  it('clears the notices of the last refresh (spec.8)', async () => {
    const callServerTool = vi.fn().mockResolvedValueOnce(mismatch).mockResolvedValueOnce(ok(fixture('result.json')));
    const { state } = shown(callServerTool);
    state.pickVizChart('barchart');
    await state.refreshViz({ id: 'r1', cause: 'refresh' });
    state.pickVizChart('histogram');
    expect(state.getSnapshot().vizNotices).toBeUndefined();
  });

  it('keeps a pick made while a refresh ran', async () => {
    let finish: (value: unknown) => void = () => {};
    const { state } = shown(vi.fn(() => new Promise((resolve) => (finish = resolve))));
    const pending = state.refreshViz({ id: 'r1', cause: 'refresh' });
    state.pickVizChart('histogram');
    finish(ok(fixture('result.json')));
    await pending;
    expect(state.getSnapshot().vizChart).toBe('histogram');
  });

  it('drops a pick made while a refresh ran when the new result does not have it (refresh.9)', async () => {
    let finish: (value: unknown) => void = () => {};
    const { state, callServerTool } = shown(vi.fn(() => new Promise((resolve) => (finish = resolve))));
    const pending = state.refreshViz({ id: 'r1', cause: 'refresh' });
    state.pickVizChart('histogram');
    finish(ok({ ...fixture('result.json'), alternatives: [] }));
    await pending;
    expect(state.getSnapshot().vizChart).toBeUndefined();
    callServerTool.mockResolvedValueOnce(ok(fixture('result.json')));
    await state.refreshViz({ id: 'r2', cause: 'refresh' });
    expect(callServerTool.mock.calls[1][0].arguments.arguments).toEqual(fixture('args.json'));
  });

  it('keeps the pick of a refresh when a later pick is not in its result (refresh.9)', async () => {
    let finish: (value: unknown) => void = () => {};
    const { state, callServerTool } = shown(vi.fn(() => new Promise((resolve) => (finish = resolve))));
    state.pickVizChart('barchart');
    const pending = state.refreshViz({ id: 'r1', cause: 'refresh' });
    state.pickVizChart('histogram');
    finish(ok({ ...fixture('result.json'), chart: 'barchart', alternatives: [] }));
    await pending;
    expect(state.getSnapshot().vizChart).toBe('barchart');
    callServerTool.mockResolvedValueOnce(ok({ ...fixture('result.json'), chart: 'barchart' }));
    await state.refreshViz({ id: 'r2', cause: 'refresh' });
    expect(callServerTool.mock.calls[1][0].arguments.arguments).toEqual({ ...fixture('args.json'), type: 'barchart' });
  });

  it('drops the type of the model too after type-mismatch, since the Source picked the chart (refresh.10)', async () => {
    const typed = { ...fixture('args.json'), type: 'timeseries' };
    const callServerTool = vi.fn().mockResolvedValueOnce(mismatch).mockResolvedValue(ok(fixture('result.json')));
    const { app, state } = shown(callServerTool);
    app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: typed } });
    app.ontoolresult?.(ok(fixture('result.json')));
    state.pickVizChart('barchart');
    await state.refreshViz({ id: 'r1', cause: 'refresh' });
    expect(callServerTool.mock.calls.map((call) => call[0].arguments.arguments)).toEqual([
      { ...typed, type: 'barchart' },
      fixture('args.json'),
    ]);
    expect(state.getSnapshot().vizArgs).toEqual(fixture('args.json'));
  });

  it('starts with no pick for a new tool call', () => {
    const { app, state } = shown();
    state.pickVizChart('barchart');
    app.ontoolinput?.(vizCall);
    app.ontoolresult?.(ok(fixture('result.json')));
    expect(state.getSnapshot().vizChart).toBeUndefined();
  });
});
