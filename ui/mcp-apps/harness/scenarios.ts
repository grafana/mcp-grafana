import { instantResult, bucketResult, toolResult } from './metricsFixtures';
import type { AppBridge } from '@modelcontextprotocol/ext-apps/app-bridge';
import args from '@grafana/viz-contract/fixtures/prometheus-line/args.json';
import result from '@grafana/viz-contract/fixtures/prometheus-line/result.json';
import savedExisting from '@grafana/viz-contract/fixtures/save-result/save-result.json';
import savedNew from '@grafana/viz-contract/fixtures/save-result-new/save-result.json';
import invalidOptions from '@grafana/viz-contract/fixtures/save-invalid-options/save-result.json';
import staleArgs from '@grafana/viz-contract/fixtures/options-stale/args.json';
import staleResult from '@grafana/viz-contract/fixtures/options-stale/result.json';
import type { VizSpec } from '../app/vizSpec';
import { trace } from '../preview/traceFixture';

const smokeSpecs = import.meta.glob('../node_modules/@grafana/viz-contract/fixtures/smoke-*/spec.json', {
  eager: true, import: 'default',
}) as Record<string, VizSpec>;

// With `set`, the default scenario has the args.json and the result.json of that fixture set.
const setFiles = import.meta.glob('../node_modules/@grafana/viz-contract/fixtures/*/{args,result}.json', { import: 'default' });
const setFile = (set: string, file: string) => {
  const load = setFiles[`../node_modules/@grafana/viz-contract/fixtures/${set}/${file}.json`];
  if (!load) throw new Error(`Missing fixture: ${set}/${file}.json`);
  return load() as Promise<typeof result>;
};

export const chartNames = Object.keys(smokeSpecs).map(path => path.split('/smoke-')[1].split('/')[0]).sort();

let refreshes = 0;
export function refreshResult(name: string) {
  if (name === 'query_prometheus') return toolResult(++refreshes);
  return { content: [], structuredContent: { ...result, panel: { ...result.panel, title: 'Refreshed request rate' } } };
}

/**
 * With `refresh=invalid-options`, the chart has options that the Source does not have now: the first refresh gets
 * the invalid-options tool error (refresh.19).
 */
export const staleOptions = (params: URLSearchParams) =>
  params.get('refresh') === 'invalid-options' ? { args: staleArgs, error: staleResult } : undefined;

let invalidAnswered = false;

/**
 * With `save=available`, each result lets the user save (tool.51), and the save tools answer with fixtures. With
 * `save-answer=invalid-options`, the first save gets the invalid-options tool error (save.51). With
 * `save-answer=refuse`, the Host refuses each save with a JSON-RPC error (save.53). With `save-answer=unreadable`,
 * each save gets a result with no saved panel. With `save-notebook`, the user can
 * also save to a notebook.
 */
export function saveResult(params: URLSearchParams, name: string, args: Record<string, unknown> = {}) {
  if (params.get('save') !== 'available') return undefined;
  if (name === 'search_dashboards') {
    return { content: [], structuredContent: { dashboards: [{ uid: 'save-target', title: 'HTTP overview', type: 'dash-db', folderTitle: 'Ops' }] } };
  }
  if (name === 'search_folders') {
    return { content: [], structuredContent: { dashboards: [{ uid: 'save-folder', title: 'Ops', type: 'dash-folder' }] } };
  }
  if (name === 'list_notebooks' || name === 'search_notebooks') {
    const notebooks = [{ uid: 'nb-1', title: 'Latency investigation' }, { uid: 'nb-2', title: 'Error budget' }];
    const query = typeof args.query === 'string' ? args.query.toLowerCase() : '';
    const found = notebooks.filter((n) => n.title.toLowerCase().includes(query));
    return name === 'list_notebooks'
      ? { content: [], structuredContent: { notebooks: found } }
      : { content: [{ type: 'text', text: JSON.stringify(found) }] };
  }
  if (name === 'save_chart' && params.get('save-answer') === 'refuse') throw new Error('The Host refused the call.');
  if (name === 'save_chart' && params.get('save-answer') === 'unreadable') return { content: [] };
  if (name === 'save_chart' && params.get('save-answer') === 'invalid-options' && !invalidAnswered) {
    invalidAnswered = true;
    return invalidOptions;
  }
  if (name === 'save_chart' && (args.notebookUid || args.notebookTitle)) {
    const uid = typeof args.notebookUid === 'string' ? args.notebookUid : 'nb-new';
    const knownTitles: Record<string, string> = { 'nb-1': 'Latency investigation', 'nb-2': 'Error budget' };
    const title = knownTitles[uid] ?? String(args.notebookTitle);
    return { content: [{ type: 'text', text: `Saved to the notebook ${uid}.` }], structuredContent: {
      notebook: { uid, title, url: `http://localhost:3000/notebooks/${uid}?from=now-15m&to=now` },
      panel: { id: 1, type: 'timeseries' }, dropped: [],
    } };
  }
  if (name === 'save_chart') return args.dashboardUid ? savedExisting : savedNew;
  return undefined;
}

export const withSave = <T extends { structuredContent?: unknown }>(params: URLSearchParams, response: T): T =>
  params.get('save') === 'available' && response.structuredContent
    ? { ...response, structuredContent: { ...(response.structuredContent as object), save: params.has('save-notebook')
      ? { available: true, dashboard: true, notebook: true } : { available: true } } }
    : response;

export async function deliverScenario(bridge: AppBridge, params: URLSearchParams, callGo: (call: { name: string; arguments: Record<string, unknown> }) => Promise<Parameters<AppBridge['sendToolResult']>[0]>) {
  const scenario = params.get('scenario') ?? 'viz';
if (scenario === 'go') {
  const arguments_ = { toolName: 'query_datasource', arguments: {
    ...args, datasourceUid: params.get('datasource')!, title: 'Go integration chart',
    from: String(result.data.range.from), to: String(result.data.range.to),
  } };
  await bridge.sendToolInput({ arguments: arguments_ });
  await bridge.sendToolResult(await callGo({ name: 'render_grafana_app', arguments: arguments_ }));
} else if (scenario === 'metrics') {
  const fixture = params.get('fixture');
  const expressions: Record<string, string> = {
    bounded1: 'node_memory_utilisation_ratio', boundedN: 'node_filesystem_used_ratio',
    instantN: 'topk(3, http_requests_total)', single: 'go_goroutines',
    buckets: 'rate(http_request_duration_seconds_bucket[5m])',
  };
  await bridge.sendToolInput({ arguments: { toolName: 'query_prometheus', arguments: {
    expr: fixture ? (expressions[fixture] ?? fixture) : 'node_load1',
    datasourceUid: 'grafanacloud-prom', queryType: fixture && fixture !== 'buckets' ? 'instant' : 'range',
  } } });
  let metricsResult: Parameters<AppBridge["sendToolResult"]>[0] = toolResult();
  if (fixture === 'buckets') {
    metricsResult = bucketResult();
  } else if (fixture) {
    metricsResult = instantResult(fixture);
  }
  await bridge.sendToolResult(metricsResult);
} else if (scenario.startsWith('panel')) {
  await bridge.sendToolResult(scenario === 'panel-error' ? {
    content: [{ type: 'text', text: 'Panel rendering failed: fixture error' }], isError: true,
  } : {
    content: [{ type: 'image', mimeType: 'image/png', data: 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=' }],
    structuredContent: { deeplink: 'https://example.grafana.net/d/example?viewPanel=1' },
  });
} else if (params.has('chart')) {
  const chart = params.get('chart')!;
  const fixture = smokeSpecs[`../node_modules/@grafana/viz-contract/fixtures/smoke-${chart}/spec.json`];
  if (!fixture) throw new Error(`Missing smoke fixture: ${chart}`);
  const spec = structuredClone(fixture);
  spec.panel.options.animation = { enabled: false };
  await bridge.sendToolInput({ arguments: { toolName: 'query_datasource', arguments: {
    datasourceUid: spec.panel.datasource.uid, queries: spec.panel.targets,
    from: spec.data.range.from, to: spec.data.range.to, type: chart,
  } } });
  await bridge.sendToolResult({ content: [], structuredContent: { chart, panel: spec.panel, data: spec.data, alternatives: [] } });
} else if (scenario === 'trace') {
  await bridge.sendToolInput({ arguments: { toolName: 'get_tempo_trace', arguments: { trace_id: trace.traceId, datasourceUid: trace.datasourceUid } } });
  await bridge.sendToolResult({ content: [], structuredContent: { ...trace, spans: trace.spans.slice(0, 4) } });
} else {
  // schema: a call with no arguments, which the server answers with the schema of the tool as a tool error.
  const set = params.get('set');
  const setArgs = set ? await setFile(set, 'args') : undefined;
  await bridge.sendToolInput({ arguments: { toolName: 'query_datasource', arguments: scenario === 'schema' ? {} : setArgs ?? staleOptions(params)?.args ?? args } });
  const payload = structuredClone(set ? await setFile(set, 'result') : result);
  if (scenario === 'empty') payload.data.results.A.frames = [];
  await bridge.sendToolResult(scenario === 'error' || scenario === 'schema'
    ? { content: [{ type: 'text', text: scenario === 'schema' ? 'Schema of arguments: {}' : 'Data source unavailable' }], isError: true }
    // With `view`, the result has the view id of the server, so a page reload is a remount of a saved view (#1845).
    : withSave(params, { content: [], structuredContent: payload, ...(params.has('view') && { _meta: { viewUUID: params.get('view') } }) }));
}
}
