import { describe, expect, it, vi } from 'vitest';

import { chartChanged, forChart, optionsDropped, runVizRefresh, toolError, withType } from '../app/vizRefresh';
import { saveChartArgs } from '../app/vizSave';
import type { VizArgs, VizResult } from '../app/vizSpec';
import { readVizFixture } from './vizFixtures';

const args: VizArgs = { ...readVizFixture('prometheus-line', 'args.json'), type: 'timeseries' };
const result = readVizFixture('prometheus-line', 'result.json');
const ok = (payload: unknown = result) => ({ structuredContent: payload, content: [] });
const failed = (text: string) => ({ isError: true, content: [{ type: 'text' as const, text }] });
const refresh = { id: 'r1', cause: 'refresh' } as const;
const never = () => false;

describe('runVizRefresh', () => {
  it('sends the last arguments again for Refresh (refresh.9)', async () => {
    const call = vi.fn(async () => ok());
    const outcome = await runVizRefresh(call, args, 'timeseries', refresh, never);

    expect(call).toHaveBeenCalledWith(args);
    expect(outcome).toMatchObject({ args, notices: [] });
    expect('viz' in outcome && outcome.viz.chart).toBe('timeseries');
  });

  it('sends the picked range and keeps it as the last arguments (refresh.9)', async () => {
    const call = vi.fn(async () => ok());
    const outcome = await runVizRefresh(
      call,
      args,
      'timeseries',
      { id: 'r2', cause: 'timeRange', from: 'now-6h', to: 'now' },
      never,
    );

    expect(call).toHaveBeenCalledWith({ ...args, from: 'now-6h', to: 'now' });
    expect(outcome).toMatchObject({ args: { from: 'now-6h', to: 'now' } });
  });

  it('calls again with no type after type-mismatch, and says the chart changed (refresh.10)', async () => {
    const call = vi
      .fn()
      .mockResolvedValueOnce(failed('type-mismatch: timeseries needs a time field. Charts that fit: barchart.'))
      .mockResolvedValueOnce(ok({ ...result, chart: 'barchart' }));
    const outcome = await runVizRefresh(call, args, 'timeseries', refresh, never);

    const { type: _type, ...untyped } = args;
    expect(call).toHaveBeenLastCalledWith(untyped);
    expect(outcome).toMatchObject({ args: untyped, notices: [chartChanged('timeseries', 'barchart')], mismatch: true });
  });

  // fixtures.19: the set options-stale.
  it('calls again with no options after invalid-options, and says they are dropped (refresh.19)', async () => {
    const stale = readVizFixture('options-stale', 'args.json');
    const retry = readVizFixture('options-stale', 'retry-args.json');
    const call = vi
      .fn()
      .mockResolvedValueOnce(readVizFixture('options-stale', 'result.json'))
      .mockResolvedValueOnce(ok());
    const outcome = await runVizRefresh(call, stale, 'timeseries', refresh, never);

    expect(call).toHaveBeenCalledTimes(2);
    expect(call).toHaveBeenLastCalledWith(retry);
    expect(outcome).toMatchObject({ args: retry, notices: [optionsDropped()], mismatch: false });
    expect(optionsDropped().message).toBe(
      'The options of this chart are not valid now. The chart shows with its default options.',
    );
  });

  it('sends no options when the Source picks the chart after type-mismatch (refresh.20)', async () => {
    const call = vi.fn().mockResolvedValueOnce(failed('type-mismatch: …')).mockResolvedValueOnce(ok());
    await runVizRefresh(call, { ...args, options: { lineWidth: 2 }, fieldConfig: {} }, 'timeseries', refresh, never);

    const { type: _type, ...untyped } = args;
    expect(call).toHaveBeenLastCalledWith(untyped);
  });

  it('gives the pick-mismatch of the second call to the Renderer as a failed refresh (refresh.11)', async () => {
    const text = 'pick-mismatch: No chart fits the data. With no type, the chart is barchart, and it needs number fields.';
    const call = vi.fn().mockResolvedValueOnce(failed('type-mismatch: …')).mockResolvedValueOnce(failed(text));
    const outcome = await runVizRefresh(call, args, 'timeseries', refresh, never);

    expect(call).toHaveBeenCalledTimes(2);
    expect(outcome).toEqual({ error: text.replace(/^pick-mismatch: /, '') });
  });

  it('keeps the options for the chart of type only (tool.36)', () => {
    const withOptions = { ...args, options: { lineWidth: 2 }, fieldConfig: {} };
    expect(forChart(withOptions, 'timeseries')).toEqual(withOptions);
    expect(forChart(withOptions, 'barchart')).toEqual({ ...args, type: 'barchart' });
    expect(saveChartArgs(withOptions, result, 'timeseries', { title: 'T' })).toEqual({ title: 'T', chart: withOptions });
    expect(saveChartArgs(withOptions, result, 'barchart', { title: 'T' })).toEqual({
      title: 'T',
      chart: { ...args, type: 'barchart' },
    });
  });

  // fixtures.56: the heatmap saves the queries of the result, and an alternative the queries of the arguments.
  it('saves the queries of the chart on screen (save.48, tool.86)', () => {
    const set = 'pick-histogram-buckets-time-series';
    const histArgs: VizArgs = readVizFixture(set, 'args.json');
    const histResult: VizResult = readVizFixture(set, 'result.json');
    expect(saveChartArgs(histArgs, histResult, 'heatmap', { title: 'T' })).toEqual({
      title: 'T',
      chart: { ...histArgs, type: 'heatmap', queries: histResult.queries },
    });
    expect(saveChartArgs(histArgs, histResult, 'timeseries', { title: 'T' })).toEqual({
      title: 'T',
      chart: { ...histArgs, type: 'timeseries' },
    });
  });

  it('adds no notice when the picked chart is the old one', async () => {
    const call = vi.fn().mockResolvedValueOnce(failed('type-mismatch: …')).mockResolvedValueOnce(ok());
    expect(await runVizRefresh(call, args, 'timeseries', refresh, never)).toMatchObject({ notices: [] });
  });

  it('adds no notice when the Source picks another chart with no type', async () => {
    const { type: _type, ...untyped } = args;
    const call = vi.fn(async () => ok({ ...result, chart: 'barchart' }));
    expect(await runVizRefresh(call, untyped as VizArgs, 'timeseries', refresh, never)).toMatchObject({ notices: [] });
  });

  it('does not call again when a newer request came', async () => {
    const call = vi.fn(async () => failed('type-mismatch: …'));
    await runVizRefresh(call, args, 'timeseries', refresh, () => true);
    expect(call).toHaveBeenCalledTimes(1);
  });

  it('gives the message of another tool error (refresh.11)', async () => {
    const call = vi.fn(async () => failed('too-large: The result is larger than 1 MiB.'));
    expect(await runVizRefresh(call, args, 'timeseries', refresh, never)).toEqual({
      error: 'The result is larger than 1 MiB.',
    });
  });

  it('gives an error for a result that is not a viz result', async () => {
    const call = vi.fn(async () => ok({ data: [] }));
    expect(await runVizRefresh(call, args, 'timeseries', refresh, never)).toEqual({
      error: 'The App cannot read the new result.',
    });
  });
});

describe('withType', () => {
  it('sets or removes the type, and keeps the other arguments', () => {
    expect(withType(args, 'barchart')).toEqual({ ...args, type: 'barchart' });
    expect('type' in withType(args, undefined)).toBe(false);
    expect(withType(args, undefined).queries).toBe(args.queries);
  });
});

describe('toolError', () => {
  it('splits the code from the message (tool.25)', () => {
    expect(toolError(failed('no-data: Nothing.'))).toEqual({ code: 'no-data', message: 'Nothing.' });
    expect(toolError(failed('the data source is down'))).toEqual({ message: 'the data source is down' });
  });
});

describe('chartChanged', () => {
  it('fills the message of registry/notices.json', () => {
    expect(chartChanged('timeseries', 'barchart')).toEqual({
      code: 'chart-changed',
      message: 'The timeseries chart does not fit the new data. The chart is now a barchart.',
    });
  });
});
