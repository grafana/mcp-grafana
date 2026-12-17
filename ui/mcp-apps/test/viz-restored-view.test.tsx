import type { App } from '@modelcontextprotocol/ext-apps';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { createAppHostState } from '../app/appHostState';
import { VizApplication } from '../app/VizApplication';
import type { Renderer } from '../app/loadRenderer';
import { readVizFixture } from './vizFixtures';

type Handlers = { ontoolinput?: (params: unknown) => void; ontoolresult?: (response: unknown) => void };

vi.mock('../app/loadRenderer', () => ({
  loadRenderer: async () => ({
    render: (_el: HTMLElement, _spec: unknown, options?: { onState?: (s: { state: "ready"; notices: [] }) => void }) => {
      options?.onState?.({ state: 'ready', notices: [] });
      return { update: vi.fn(), setRefreshed: vi.fn(), setAnnotated: vi.fn(), toImage: vi.fn(), destroy: vi.fn() };
    },
  } as unknown as Renderer),
}));

const fixture = (file: string) => readVizFixture('prometheus-line', file);
const vizCall = { arguments: { toolName: 'query_datasource', arguments: fixture('args.json') } };
const ok = (payload: unknown) => ({ structuredContent: payload, content: [] });

describe('VizApplication restored relative view (#1877)', () => {
  const savedAt = Date.UTC(2026, 9, 14, 15, 30, 5);
  let now: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    localStorage.clear();
    now = vi.spyOn(Date, 'now').mockReturnValue(savedAt);
  });

  afterEach(() => {
    cleanup();
    localStorage.clear();
    vi.restoreAllMocks();
  });

  function seedSavedView() {
    const savedArgs = { ...fixture('args.json'), from: 'now-6h', to: 'now' };
    localStorage.setItem(
      'grafana-viz-view:view-ui',
      JSON.stringify({ savedAt, dataSavedAt: savedAt, vizArgs: savedArgs, viz: fixture('result.json') }),
    );
  }

  function mountView(serverTools: boolean, callServerTool = vi.fn(async () => ok(fixture('result.json')))) {
    const app = {
      connect: () => Promise.resolve(),
      getHostContext: () => ({ timeZone: 'UTC' }),
      getHostCapabilities: () => (serverTools ? { serverTools: {} } : {}),
      callServerTool,
    } as unknown as App & Handlers;
    const host = createAppHostState(app);
    app.ontoolinput?.(vizCall);
    app.ontoolresult?.({ ...ok(fixture('result.json')), _meta: { viewUUID: 'view-ui' } });
    return { host, callServerTool };
  }

  it('shows the Queried on timestamp in the query block below the chart when the host has no serverTools', async () => {
    seedSavedView();
    now.mockReturnValue(savedAt + 2 * 3_600_000);
    const { host, callServerTool } = mountView(false);

    render(<VizApplication host={host} />);

    await waitFor(() => {
      expect(screen.getByText('Queried on 2026-10-14 15:30:05')).toBeTruthy();
    });
    const renderer = screen.getByTestId('viz-renderer');
    const queryBlock = screen.getByRole('region', { name: 'Query' });
    expect(renderer.compareDocumentPosition(queryBlock) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Expand query' }));
    expect(screen.getAllByText(/2026-10-14 15:30:05/)).toHaveLength(1);
    expect(callServerTool).not.toHaveBeenCalled();
  });

  it('clears the Queried on timestamp once auto-refresh completes', async () => {
    seedSavedView();
    now.mockReturnValue(savedAt + 2 * 3_600_000);
    let resolveRefresh!: (value: unknown) => void;
    const callServerTool = vi.fn(() => new Promise((resolve) => { resolveRefresh = resolve; }));
    const { host } = mountView(true, callServerTool as never);

    render(<VizApplication host={host} />);

    await waitFor(() => {
      expect(screen.getByText('Queried on 2026-10-14 15:30:05')).toBeTruthy();
      expect(callServerTool).toHaveBeenCalledTimes(1);
    });

    resolveRefresh(ok(fixture('result.json')));

    await waitFor(() => {
      expect(screen.queryByText('Queried on 2026-10-14 15:30:05')).toBeNull();
    });
  });
});
