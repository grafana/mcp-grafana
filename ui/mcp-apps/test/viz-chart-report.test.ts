import type { App } from '@modelcontextprotocol/ext-apps';
import { describe, expect, it, type Mock, vi } from 'vitest';

import { createAppHostState } from '../app/appHostState';
import type { RenderState } from '../renderer/renderer.js';
import { vizModelContext } from '../app/vizModelContext';
import { parseVizArgs, parseVizResult } from '../app/vizSpec';
import { readVizFixture, vizReportFixtureSets } from './vizFixtures';

type Handlers = { ontoolinput?: (params: unknown) => void; ontoolresult?: (response: unknown) => void };

const fixture = (file: string) => readVizFixture('prometheus-line', file);
const args = parseVizArgs(fixture('args.json'))!;
const viz = parseVizResult(fixture('result.json'))!;
const ready = { state: 'ready' as const, notices: [] };
const noData = { state: 'no-data' as const, notices: [] };
const REPORT = 'Options: {"options":{},"fieldConfig":{}}\nLegend: shown';

describe('chart report in the model context (state.53)', () => {
  function shown(debug = false) {
    const updateModelContext = vi.fn(async (_params: { content: Array<{ text: string }> }) => ({}));
    const app = {
      connect: () => Promise.resolve(),
      getHostContext: () => undefined,
      getHostCapabilities: () => ({ serverTools: {}, updateModelContext: {} }),
      callServerTool: vi.fn(async () => ({ structuredContent: fixture('result.json'), content: [] })),
      updateModelContext,
    } as unknown as App & Handlers;
    const state = createAppHostState(app);
    const callArgs = debug ? { ...fixture('args.json'), debug: true } : fixture('args.json');
    app.ontoolinput?.({ arguments: { toolName: 'query_datasource', arguments: callArgs } });
    app.ontoolresult?.({ structuredContent: fixture('result.json'), content: [] });
    const sent = () => updateModelContext.mock.calls.map(([params]) => params.content[0].text as string);
    const report = (renderState: RenderState) => state.reportVizState(renderState, state.getSnapshot().generation);
    return { state, updateModelContext, sent, report };
  }

  it('adds the chart report after the state text when the App sends a ready context', async () => {
    const { state, sent, report } = shown();
    const toReport = vi.fn(async () => REPORT);
    state.setVizChartReport(toReport);
    report(noData);
    await vi.waitFor(() => expect(sent()).toHaveLength(1));
    report(ready);
    await vi.waitFor(() => expect(sent()).toHaveLength(2));
    expect(toReport).toHaveBeenCalledTimes(1);
    expect(sent()[1]).toBe(`${vizModelContext(args, viz, ready)}\n${REPORT}`);
  });

  it('sends the ready context with no chart report when toReport rejects', async () => {
    const { state, sent, report } = shown();
    state.setVizChartReport(async () => {
      throw new Error('not ready');
    });
    report(noData);
    await vi.waitFor(() => expect(sent()).toHaveLength(1));
    report(ready);
    await vi.waitFor(() => expect(sent()).toHaveLength(2));
    expect(sent()[1]).toBe(vizModelContext(args, viz, ready));
  });

  it('does not call toReport, and sends no context, for a first ready draw with no notices (state.16)', async () => {
    const { state, updateModelContext, report } = shown();
    const toReport = vi.fn(async () => REPORT);
    state.setVizChartReport(toReport);
    report(ready);
    await Promise.resolve();
    expect(toReport).not.toHaveBeenCalled();
    expect(updateModelContext).not.toHaveBeenCalled();
  });

  it('does not call toReport when the state is not ready', async () => {
    const { state, sent, report } = shown();
    const toReport = vi.fn(async () => REPORT);
    state.setVizChartReport(toReport);
    report(noData);
    await vi.waitFor(() => expect(sent()).toHaveLength(1));
    expect(toReport).not.toHaveBeenCalled();
    expect(sent()[0]).toBe(vizModelContext(args, viz, noData));
  });

  it('with debug true, puts the chart report before the log entries of a first ready draw (state.45)', async () => {
    const { state, sent, report } = shown(true);
    state.setVizChartReport(async () => REPORT);
    state.logViz({ time: Date.now(), level: 'debug', message: 'drew' });
    report(ready);
    await vi.waitFor(() => expect(sent()).toHaveLength(1));
    const lines = sent()[0].split('\n');
    const reportAt = lines.indexOf('Legend: shown');
    const logAt = lines.findIndex((line) => line.startsWith('ts='));
    expect(sent()[0].startsWith(`${vizModelContext(parseVizArgs({ ...fixture('args.json'), debug: true })!, viz, ready)}\n`)).toBe(
      true,
    );
    expect(reportAt).toBeGreaterThan(0);
    expect(logAt).toBeGreaterThan(reportAt);
  });

  it('after a pick, waits for the draw, then adds the chart report of that draw', async () => {
    const { state, sent, report } = shown();
    state.setVizChartReport(async () => REPORT);
    report(ready);
    state.pickVizChart('barchart');
    expect(sent()).toEqual([]);
    state.noteVizDrawn();
    await vi.waitFor(() => expect(sent()).toHaveLength(1));
    expect(sent()[0]).toContain('shows a barchart chart');
    expect(sent()[0].endsWith(`\n${REPORT}`)).toBe(true);
  });
});

describe('the report fixture set (fixtures.48)', () => {
  it('has the report set, with the lines of the chart report and a ready state', () => {
    expect(vizReportFixtureSets).toEqual(['report']);
    expect(readVizFixture('report', 'state.json')).toEqual({ state: 'ready', notices: [] });
    const lines = readVizFixture('report', 'report.json') as string[];
    expect(lines[0]).toMatch(/^Axis /);
    expect(lines).toContain('Legend: shown');
    expect(lines.some((line) => line.startsWith('Series: '))).toBe(true);
  });

  it('puts the fixture report lines in the model context of a ready draw that the App tells the model', async () => {
    const updateModelContext = vi.fn(async (_params: { content: Array<{ text: string }> }) => ({}));
    const app = {
      connect: () => Promise.resolve(),
      getHostContext: () => undefined,
      getHostCapabilities: () => ({ serverTools: {}, updateModelContext: {} }),
      callServerTool: vi.fn(async () => ({})),
      updateModelContext,
    } as unknown as App & Handlers;
    const state = createAppHostState(app);
    app.ontoolinput?.({
      arguments: { toolName: 'query_datasource', arguments: { ...fixture('args.json'), debug: true } },
    });
    app.ontoolresult?.({ structuredContent: fixture('result.json'), content: [] });
    const lines = readVizFixture('report', 'report.json') as string[];
    state.setVizChartReport(async () => lines.join('\n'));
    state.reportVizState(readVizFixture('report', 'state.json'), state.getSnapshot().generation);
    await vi.waitFor(() => expect(updateModelContext).toHaveBeenCalled());
    const text = (updateModelContext as Mock).mock.calls[0][0].content[0].text as string;
    for (const line of lines) expect(text).toContain(line);
    expect(text.indexOf(lines[0])).toBeGreaterThan(text.indexOf('State: ready.'));
  });
});
