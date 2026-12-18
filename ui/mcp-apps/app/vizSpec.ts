import constants from '@grafana/viz-contract/registry/constants.json';

import type { McpAppColorMode } from '../src/McpAppShell';

// The viz spec that the App gives the Renderer (viz-contract 2-viz-spec.md, schemas/viz-spec.schema.json).

/**
 * The arguments of query_datasource. The viz spec reads the data source and the queries; a refresh sends them all
 * again, with a new `from` and `to` or no `type` (refresh.9, refresh.10).
 */
export type VizArgs = {
  datasourceUid: string;
  queries: Array<Record<string, unknown> & { refId: string }>;
  from?: string | number;
  to?: string | number;
  type?: string;
  [name: string]: unknown;
};

/** A notice of the App (spec.8): a code and a message of registry/notices.json. */
export type VizNotice = { code: string; message: string };

export type VizPanel = {
  type: string;
  title?: string;
  options: Record<string, unknown>;
  fieldConfig?: Record<string, unknown>;
};

/** The structured content of query_datasource (schemas/tool-result.schema.json). */
export type VizResult = {
  chart: string;
  panel: VizPanel;
  alternatives: Array<{ chart: string; panel: VizPanel; queries?: VizArgs['queries'] }>;
  /** The queries with the format that the chart needs (tool.86). */
  queries?: VizArgs['queries'];
  data: { range: { from: number; to: number }; capturedAt: number; results: Record<string, unknown> };
  grafanaUrl?: string;
  /** The display name of the data source, when the server could look it up. */
  datasourceName?: string;
  /** If the user can save the chart (tool.51). An older Source gives none. */
  save?: { available: boolean; dashboard?: boolean; notebook?: boolean };
};

export type VizSpec = {
  specVersion: number;
  panel: VizPanel & { datasource: { uid: string }; targets: VizArgs['queries'] };
  data: VizResult['data'];
  timeRange: { from: string | number; to: string | number };
  theme?: McpAppColorMode;
  timeZone?: string;
  grafanaUrl?: string;
  notices?: VizNotice[];
};

/** The specVersion constant of the contract (spec.1). */
export const SPEC_VERSION = 1;

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

/** Reads the structured content of query_datasource, or gives undefined if it does not have the shape of a result. */
export function parseVizResult(payload: unknown): VizResult | undefined {
  if (!isObject(payload) || typeof payload.chart !== 'string' || !Array.isArray(payload.alternatives)) return undefined;
  const { panel, data } = payload;
  if (!isObject(panel) || typeof panel.type !== 'string' || !isObject(data) || !isObject(data.results)) return undefined;
  return payload as VizResult;
}

/** Reads the query_datasource arguments that the viz spec needs, or gives undefined. */
export function parseVizArgs(args: unknown): VizArgs | undefined {
  if (!isObject(args) || typeof args.datasourceUid !== 'string' || !Array.isArray(args.queries)) return undefined;
  return args as VizArgs;
}

/** The name of the data source if the result has one, else its UID. */
export const vizDatasourceLabel = (args: VizArgs, result?: VizResult): string =>
  typeof result?.datasourceName === 'string' && result.datasourceName ? result.datasourceName : args.datasourceUid;

/** The charts a user can pick: the result's chart, then its alternatives (tool.23). */
export function vizCharts(result: VizResult): string[] {
  return [result.chart, ...result.alternatives.map((a) => a.chart)];
}

/** The chart on screen, as buildVizSpec draws it: the pick if the result has it, else the result's chart. */
export function shownChart(result: VizResult, picked?: string): string {
  return picked && vizCharts(result).includes(picked) ? picked : result.chart;
}

/** The queries of a chart of the result: those of its entry when it has them (tool.86), else those of the arguments. */
export function chartQueries(args: VizArgs, result: VizResult, chart: string): VizArgs['queries'] {
  const entry = chart === result.chart ? result : result.alternatives.find((a) => a.chart === chart);
  return entry?.queries ?? args.queries;
}

/**
 * Makes the viz spec of a result. `chart` picks an alternative of the result; with no `chart`, or a chart that the
 * result does not have, the spec has the chart of the result.
 */
export function buildVizSpec(
  args: VizArgs,
  result: VizResult,
  host: { theme?: McpAppColorMode; timeZone?: string } = {},
  chart?: string,
  notices: VizNotice[] = [],
): VizSpec {
  const { type, title, options, fieldConfig } =
    result.alternatives.find((a) => a.chart === chart)?.panel ?? result.panel;
  return {
    specVersion: SPEC_VERSION,
    panel: {
      // spec.2: a copy of the panel of the result, or of the alternative that the user picked.
      type,
      // spec.15: the title of the panel, if it has one.
      ...(title ? { title } : {}),
      options,
      ...(fieldConfig ? { fieldConfig } : {}),
      // spec.3: the data source, and the queries of the chart on screen (tool.86).
      datasource: { uid: args.datasourceUid },
      targets: chartQueries(args, result, shownChart(result, chart)),
    },
    // spec.4: the data of the result, with no change.
    data: result.data,
    // spec.17: the range of the arguments, relative or not, for Reset. With none, the defaults of the Source.
    timeRange: { from: args.from ?? constants.defaultFrom.value, to: args.to ?? constants.defaultTo.value },
    // spec.5, spec.6: the theme and the time zone of the host context. With none, the Renderer uses its default.
    ...(host.theme ? { theme: host.theme } : {}),
    ...(host.timeZone ? { timeZone: host.timeZone } : {}),
    // spec.7
    ...(result.grafanaUrl ? { grafanaUrl: result.grafanaUrl } : {}),
    // spec.8
    ...(notices.length ? { notices } : {}),
  };
}
