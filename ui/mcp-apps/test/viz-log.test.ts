import type { App } from '@modelcontextprotocol/ext-apps';
import constants from '@grafana/viz-contract/registry/constants.json';
import { describe, expect, it, type Mock, vi } from 'vitest';

import { createAppHostState } from '../app/appHostState';
import { createVizLog, debugContextLines } from '../app/vizLog';
import { readVizFixture } from './vizFixtures';

type Handlers = { ontoolinput?: (params: unknown) => void; ontoolresult?: (response: unknown) => void };

const PREFIX = /^ts=\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z level=(debug|info|warn|error) part=(app|renderer) msg="/;
const ready = { state: 'ready' as const, notices: [] };

describe('createVizLog (state.43)', () => {
  const at = Date.UTC(2026, 11, 2, 10);

  it('writes an entry of the Renderer with the four keys, and its fields as quoted values', () => {
    const log = createVizLog(() => false, () => at);
    log.renderer({ time: at, level: 'info', message: 'drew​ the "chart"', fields: { series: 'a b\u0007', n: 3 } });
    expect(log.entries()).toEqual([
      'ts=2026-12-02T10:00:00.000Z level=info part=renderer msg="drew the \\"chart\\"" series="a b" n=3',
    ]);
  });

  it('cuts a string field of the Renderer to maxMessageValueChars (state.23 step 3)', () => {
    const log = createVizLog(() => false, () => at);
    log.renderer({ time: at, level: 'warn', message: 'm', fields: { label: 'x'.repeat(500) } });
    const label = /label="(x*…)"/.exec(log.entries()[0])![1];
    expect([...label]).toHaveLength(constants.maxMessageValueChars.value);
  });

  it('keeps entries of the App below warn only with debug true (state.44)', () => {
    let debug = false;
    const log = createVizLog(() => debug, () => at);
    log.app('info', 'quiet');
    log.app('warn', 'loud');
    debug = true;
    log.app('debug', 'now kept');
    expect(log.entries().map((e) => /msg="([^"]*)"/.exec(e)![1])).toEqual(['loud', 'now kept']);
    for (const entry of log.entries()) expect(entry).toMatch(PREFIX);
  });

  it('keeps maxLogEntries entries, the newest, each at most maxLogEntryChars', () => {
    const log = createVizLog(() => true, () => at);
    for (let i = 0; i < constants.maxLogEntries.value + 5; i++) log.app('info', `e${i}`);
    log.app('info', 'y'.repeat(constants.maxLogEntryChars.value));
    const entries = log.entries();
    expect(entries).toHaveLength(constants.maxLogEntries.value);
    expect(entries[0]).toContain('msg="e6"');
    const long = entries.at(-1)!;
    expect([...long]).toHaveLength(constants.maxLogEntryChars.value);
    expect(long.endsWith('…')).toBe(true);
  });
});

describe('debugContextLines (state.45)', () => {
  it('keeps the newest entries whose text with line breaks fits maxDebugContextChars', () => {
    const entry = 'z'.repeat(999);
    const kept = debugContextLines(['old', entry, entry, entry]);
    expect(kept).toEqual([entry, entry]);
    expect(kept.join('\n').length).toBeLessThanOrEqual(constants.maxDebugContextChars.value);
  });
});

describe('the log of the viz view', () => {
  function shown(set: string, callServerTool: Mock = vi.fn()) {
    const updateModelContext = vi.fn(async (_params: { content: Array<{ text: string }> }) => ({}));
    const app = {
      connect: () => Promise.resolve(),
      getHostContext: () => undefined,
      getHostCapabilities: () => ({ serverTools: {}, updateModelContext: {} }),
      callServerTool,
      updateModelContext,
    } as unknown as App & Handlers;
    const state = createAppHostState(app);
    app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: readVizFixture(set, 'args.json') } });
    app.ontoolresult?.({ structuredContent: readVizFixture(set, 'result.json'), content: [] });
    const sent = () => updateModelContext.mock.calls.map(([params]) => params.content[0].text);
    return { state, sent, callServerTool };
  }

  it('asks the Renderer for debug entries with debug true, and for warn entries with none (state.42)', () => {
    expect(shown('debug').state.vizLogLevel()).toBe('debug');
    expect(shown('prometheus-line').state.vizLogLevel()).toBe('warn');
  });

  it('with debug true, sends a context for a first ready draw, with the entries after the text (state.45)', () => {
    const { state, sent } = shown('debug');
    state.logViz({ time: Date.now(), level: 'debug', message: 'drew' });
    state.reportVizState(ready, state.getSnapshot().generation);
    const [text] = sent();
    const lines = text.split('\n');
    const first = lines.findIndex((line) => line.startsWith('ts='));
    expect(lines.slice(0, first).join('\n')).toContain('State: ready.');
    for (const line of lines.slice(first)) expect(line).toMatch(PREFIX);
    expect(text).toContain('msg="host capabilities"');
    expect(text).toContain('part=renderer msg="drew"');
    expect(text).toContain('msg="final state" state=ready');
  });

  it('with debug true, puts the chart report before the entries (state.53)', async () => {
    const { state, sent } = shown('debug');
    state.reportVizState(ready, state.getSnapshot().generation, async () => 'Legend: shown');
    await vi.waitFor(() => expect(sent()).toHaveLength(1));
    const lines = sent()[0].split('\n');
    const at = lines.indexOf('Legend: shown');
    expect(lines[at - 1]).toMatch(/^State: ready\.$/);
    expect(lines[at + 1]).toMatch(PREFIX);
  });

  it('with no debug, sends no context for a first ready draw, and no entry in a later one', () => {
    const { state, sent } = shown('prometheus-line');
    state.reportVizState(ready, state.getSnapshot().generation);
    expect(sent()).toEqual([]);
    state.reportVizState({ state: 'no-data', notices: [] }, state.getSnapshot().generation);
    expect(sent()[0]).not.toContain('ts=');
  });

  it('logs each call to the Host, with no arguments, and an answer that is an error (state.44)', async () => {
    const call = vi.fn(async () => ({ isError: true, content: [{ type: 'text', text: 'query-failed: down' }] }));
    const { state } = shown('debug', call);
    await state.refreshViz({ id: 'r1', cause: 'refresh' });
    const entries = state.vizLogEntries();
    expect(entries).toContainEqual(expect.stringContaining('msg="host call" method="tools/call render_grafana_app"'));
    expect(entries).toContainEqual(
      expect.stringContaining('level=warn part=app msg="host answer is an error" method="tools/call render_grafana_app"'),
    );
    expect(entries.join('\n')).not.toContain('lgtm-prometheus');
  });

  it('has no value of the data in an entry (tool.62)', () => {
    const { state } = shown('debug');
    state.reportVizState(ready, state.getSnapshot().generation);
    const spec = readVizFixture('debug', 'spec.json');
    const values: string[] = [];
    for (const frame of spec.data.results.A.frames) {
      frame.schema.fields.forEach((field: { type: string }, i: number) => {
        if (field.type === 'number') for (const v of frame.data.values[i]) values.push(JSON.stringify(v));
      });
    }
    expect(values.length).toBeGreaterThan(0);
    const text = state.vizLogEntries().join('\n');
    for (const value of values) expect(text).not.toContain(value);
  });
});
