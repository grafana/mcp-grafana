declare const __MCP_SANDBOX_URL__: string;
import { AppBridge, PostMessageTransport } from '@modelcontextprotocol/ext-apps/app-bridge';
import { deliverScenario, refreshResult, chartNames, saveResult, staleOptions, withSave } from './scenarios';

const params = new URLSearchParams(location.search);
const scenario = params.get('scenario') ?? 'viz';
const scenarioSelect = document.querySelector<HTMLSelectElement>('#scenario')!;
for (const chart of chartNames) scenarioSelect.add(new Option(chart, `chart:${chart}`));
scenarioSelect.value = params.has('chart') ? `chart:${params.get('chart')}` : scenario;
scenarioSelect.addEventListener('change', () => { const value = scenarioSelect.value;
  location.search = new URLSearchParams(value.startsWith('chart:') ? { chart: value.slice(6) } : { scenario: value }).toString(); });
const frame = document.querySelector<HTMLIFrameElement>('#app')!;
const log = document.querySelector('#log')!;
const record = (event: string, value: unknown = '') => { log.textContent += `${event} ${JSON.stringify(value)}\n`; };
const read = async (uri: string) => {
  const response = await fetch(`/mcp/resource?uri=${encodeURIComponent(uri)}`);
  if (!response.ok) throw new Error(await response.text());
  return response.json();
};
const callGo = async (value: { name: string; arguments?: Record<string, unknown> }) => {
  record('tool-call', value);
  const response = await fetch('/mcp/call', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(value) });
  if (!response.ok) throw new Error(await response.text());
  const { result, requests } = await response.json();
  record('grafana-requests', requests);
  record('go-result', result);
  return result;
};
const catalog = await (await fetch('/mcp/tools')).json();
const policy = params.get('policy');
// The cached-tools policy enforces reads against a tool list older than the one of the server, as
// the Code tab of Claude Desktop does after a server restart with a new tool list (#1662). The Go
// server does not change its tool list during a run, so the harness builds the older list: the
// list of a server whose Renderer build differed, with another hash in the Renderer resource URI.
const olderRendererUri = 'ui://grafana/viz-renderer-0000000000000000.js';
const cachedAllowed = new Set(catalog.tools.map((tool: any) => tool._meta?.ui?.resourceUri)
  .map((uri: string | undefined) => uri?.replace(/^ui:\/\/grafana\/viz-renderer-[0-9a-f]+\.js$/, olderRendererUri)));
// The App URI that render_grafana_app declares. A host opens the view at that URI, which holds a
// hash of app.html and so changes with each build (#1705).
const appUri: string = catalog.tools.find((tool: any) => tool.name === 'render_grafana_app')
  ?._meta?.ui?.resourceUri ?? 'ui://grafana/app.html';
// A host that caches App resources by URI (#1705). app-cache=stale seeds that cache with the App of
// an older build at the fixed URI that older builds declared: the current App with another hash in
// its Renderer URI, which the server no longer serves. Reading through the cache hits that entry
// only if the tool still declares the fixed URI.
const appCache = new Map<string, any>();
if (params.get('app-cache') === 'stale') {
  const current = await read('ui://grafana/app.html');
  const text: string = current.contents[0].text;
  appCache.set('ui://grafana/app.html', { ...current, contents: [{ ...current.contents[0],
    text: text.replace(/ui:\/\/grafana\/viz-renderer-[0-9a-f]+\.js/g, olderRendererUri) }] });
}
const readApp = async (uri: string) => {
  const cached = appCache.get(uri);
  if (cached) { record('app-cache-hit', uri); return cached; }
  record('app-cache-miss', uri);
  const resource = await read(uri);
  appCache.set(uri, resource);
  return resource;
};
// Tools of the App alone: _meta.ui.visibility has "app" and not "model". A host of MCP Apps hides
// them from the model (#1662).
const appOnly = new Set(catalog.tools.filter((tool: any) => {
  const visibility = tool._meta?.ui?.visibility ?? [];
  return visibility.includes('app') && !visibility.includes('model');
}).map((tool: any) => tool.name));
// The tools this host offers the model. The ignore-visibility policy models Cursor, which offers
// every tool of the catalog, app-only ones included (#1662).
const modelTools = new Set((policy === 'ignore-visibility' ? catalog.tools
  : catalog.tools.filter((tool: any) => !appOnly.has(tool.name))).map((tool: any) => tool.name));

// Opens the sandbox/iframe view of a UI resource and returns its connected bridge.
const openView = async (resource: Awaited<ReturnType<typeof read>>) => {
  const content = resource.contents[0];
  const csp = content._meta?.ui?.csp;
  const permissions = content._meta?.ui?.permissions;
  // Upstream basic-host owns origin isolation, the inner iframe, and HTTP CSP.
  const strict = params.get('sandbox') === 'strict';
  frame.setAttribute('sandbox', strict ? 'allow-scripts' : 'allow-scripts allow-same-origin allow-forms');
  const proxyReady = strict ? Promise.resolve() : new Promise<void>(resolve => {
    const listener = (event: MessageEvent) => {
      if (event.source === frame.contentWindow && event.data?.method === 'ui/notifications/sandbox-proxy-ready') {
        window.removeEventListener('message', listener); resolve();
      }
    };
    window.addEventListener('message', listener);
  });
  const sandboxUrl = new URL(__MCP_SANDBOX_URL__);
  if (csp) sandboxUrl.searchParams.set('csp', JSON.stringify(csp));
  if (!strict) {
    frame.src = sandboxUrl.href;
    await proxyReady;
  }
  // download=available or download=refused offers ui/download-file (state.51); with neither, the host has none.
  const download = params.get('download');
  const bridge = new AppBridge(null, { name: 'browser-contract-host', version: '1.0.0' },
    { serverResources: {}, serverTools: {}, openLinks: {}, updateModelContext: { text: {} }, ...(download && { downloadFile: {} }) },
    { hostContext: { theme: params.get('mode') === 'dark' ? 'dark' : 'light', locale: 'en-US', platform: 'web' } });
  bridge.onerror = error => record('bridge-error', error.message);
  bridge.onreadresource = async ({ uri }) => {
    record('resource-request', uri);
    if (policy === 'tool-declared' || policy === 'cached-tools') {
      // Both let the App read only what a tool declares in _meta.ui.resourceUri: tool-declared
      // against the live tool list of the server, cached-tools against an older list (#1662).
      const allowed = policy === 'tool-declared'
        ? new Set((await (await fetch('/mcp/tools')).json()).tools.map((tool: any) => tool._meta?.ui?.resourceUri))
        : cachedAllowed;
      if (!allowed.has(uri)) {
        record('resource-rejected', uri);
        throw new Error('Resource unavailable: read_failed');
      }
    }
    record('resource-forwarded', uri);
    return read(uri);
  };
  bridge.onupdatemodelcontext = async value => { record('model-context', value); return {}; };
  bridge.onopenlink = async value => { record('open-link', value); return {}; };
  bridge.onmessage = async value => { record('message', value); return {}; };
  bridge.ondownloadfile = async value => { record('download-file', value); return download === 'refused' ? { isError: true } : {}; };
  bridge.onsizechange = value => record('size-change', value);
  let refreshAttempts = 0;
  bridge.oncalltool = async value => {
    if (policy === 'no-app-only-call' && appOnly.has(value.name)) {
      // The Code tab of Claude Desktop refuses an App call to an app-only tool before the request
      // reaches the server (#1662).
      record('tool-call-rejected', value);
      throw new Error('IPC not available for MCP tool call');
    }
    if (scenario === 'go') return callGo(value);
    record('tool-call', value);
    const saved = saveResult(params, value.name, value.arguments);
    if (saved) return saved;
    const stale = staleOptions(params);
    if (stale && refreshAttempts++ === 0) return stale.error;
    if (params.get('refresh') === 'fail' || (params.get('refresh') === 'fail-once' && refreshAttempts++ === 0)) return { content: [{ type: 'text', text: 'The data source did not answer.' }], isError: true };
    return withSave(params, refreshResult());
  };
  const ready = new Promise<void>(resolve => { bridge.oninitialized = () => { record('initialized'); resolve(); }; });
  // contentWindow is a WindowProxy whose identity survives navigation. Listen before
  // loading the strict app so its initial handshake cannot arrive before the host is ready.
  await bridge.connect(new PostMessageTransport(frame.contentWindow!, frame.contentWindow!));
  if (strict) {
    // basic-host's relay requires its own origin; opaque-origin Apps connect directly.
    frame.src = '/mcp/strict-app';
  } else {
    await bridge.sendSandboxResourceReady({ html: content.text, csp, permissions });
  }
  await ready;
  let dark = params.get('mode') === 'dark';
  document.querySelector('#theme')!.addEventListener('click', () => {
    dark = !dark; bridge.setHostContext({ theme: dark ? 'dark' : 'light' });
  });
  document.querySelector('#resize')!.addEventListener('click', () => { frame.style.width = '520px'; });
  return bridge;
};

const requestedTool = params.get('tool');
if (requestedTool) {
  // A model tool call, which only a visibility-ignoring host offers for an app-only tool (#1662).
  // /mcp/call accepts only grafana_app_viz_renderer here, whose UI resource is JavaScript and not
  // an App, so the harness records the resource and opens no view.
  if (!modelTools.has(requestedTool)) throw new Error(`Tool not offered to the model: ${requestedTool}`);
  await callGo({ name: requestedTool, arguments: {} });
  const definition = catalog.tools.find((tool: any) => tool.name === requestedTool);
  const resourceUri = definition?._meta?.ui?.resourceUri;
  const resource = resourceUri ? await read(resourceUri) : undefined;
  record('view-skipped', { uri: resourceUri, mimeType: resource?.contents[0]?.mimeType });
} else {
  const bridge = await openView(scenario.startsWith('panel') ? await read('ui://mcp-grafana/panel-viewer.html') : await readApp(appUri));
  await deliverScenario(bridge, params, callGo);
  record('result-delivered', scenario);
}
