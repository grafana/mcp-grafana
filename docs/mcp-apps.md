# MCP Apps

MCP Apps render interactive views inside compatible MCP hosts. Metrics and traces share one explicit `render_grafana_app` tool in the `rendering` category:

```sh
mcp-grafana --enabled-tools=tempo,prometheus,rendering
```

Add other categories to the comma-separated list as needed. `--disable-query` removes source queries and the App tool. Disabling a source category removes it from the App tool; the App tool is omitted when no supported source remains. `--disable-rendering` leaves data queries available. `--disable-write` retains these read-only tools.

## Tools

- `get_tempo_trace(trace_id, datasourceUid, focus_span_id?, start?, end?)` returns trace text and structured data for analysis. The optional focus span selects an initial span without filtering the trace. The datasource must be Tempo.
- `query_prometheus(expr, datasourceUid, …)` returns data for analysis without opening a view.
- `render_grafana_app(toolName, arguments)` executes an enabled `query_prometheus` or `get_tempo_trace` call through its existing handler and displays its result. `arguments` reuses the selected tool's input schema. Set a dynamic `orgId` on the outer call. Trace results display a waterfall with span filtering, attributes and exception details. Metrics select a visualization from the response shape and unit:

  | Response | View |
  | --- | --- |
  | Range query | Time series |
  | Range query, cumulative histogram buckets (`le` labels) | Heatmap, de-cumulated per bucket |
  | Range query, 20 or more series | Heatmap |
  | Instant query, several values, bounded unit | Bullets on a shared scale |
  | Instant query, several values | Ranked bars |
  | Instant query, one value, bounded unit | Bullet |
  | Instant query, one value | Stat |

  A bounded unit is one that carries its own range, such as `percent` or `percentunit`. Nothing is scaled against an invented maximum, because Prometheus supplies no bounds. A table is always available, since it can represent any response shape. The viewer offers the alternatives that suit the same data in a picker, re-runs the query through the host on request, and can hand a selected time window back to the agent as a follow-up question. Units are inferred from the metric name (`_seconds`, `_bytes`, `_ratio`), since a PromQL response carries no field configuration. Functions such as `rate()` and `sum()` drop the name, so their results show plain numbers rather than a guessed unit, and `_count` and `_bucket` values show as counts. Views that cannot fit every series, such as the bar chart and heatmap, say how many they leave out.

Source queries preserve their JSON text output and add viewer data when the response can be converted. The trace viewer is built from the trace frame Grafana’s Tempo datasource returns. Normalized viewer data is limited to 1 MiB. Source queries retain their text output for oversized or partial responses, subject to existing response-size limits.

The App tool returns viewer data in `structuredContent` and a short display confirmation in `content`. When viewer data is unavailable, it returns a tool error directing callers to the source query. Hosts that need text output can call the source query directly. A client whose capabilities do not list the MCP Apps extension (`io.modelcontextprotocol/ui`) gets a tool error before the query runs, so viewer data never reaches the model as a tool result. A request with no client capabilities, such as a stateless HTTP request of an older protocol, keeps the view.

Tools use the configured Grafana connection and caller identity. Credentials
stay on the server. Apps are self-contained HTML with no external connection or
resource domains; trace sharing requests host-controlled clipboard permission.

## Interactive datasource charts (`query_datasource`)

The `dsquery` category is on by default. It adds `query_datasource` as a source of `render_grafana_app`, which charts queries from any data source in unrestricted mode, `save_chart`, which the Save button of the App calls, and `get_chart_options`, which lists the options that the model can set in the `options` and `fieldConfig` of a chart. `--disable-dsquery` turns them off.

Direct `query_datasource` accepts `datasourceUid`, `queries`, and optional `from` and `to`. Its single MCP text item contains JSON with Grafana’s `results` keyed by refId, including partial target errors, and optional ordered `suggestions` per refId. The direct tool requires datasource read and query permissions and shares the chart source’s read-only restriction: with plain `--disable-write`, both accept only instant and range queries against plugin type `prometheus` or Amazon or Azure Managed Prometheus (`grafana-amazonprometheus-datasource` or `grafana-azureprometheus-datasource`). It works with rendering disabled. mcp-grafana defines this interface.

Use the interactive App for datasource chart requests. Use image rendering for a requested PNG or as a static fallback in clients without interactive chart support.

The chart-specific schema is available on demand. `render_grafana_app` lists the name, with a one-line hint in the description of `toolName`. When a user asks to chart datasource data and the model needs the chart schema, the model calls `render_grafana_app` with `toolName: "query_datasource"` and empty `arguments`. The answer is a tool error that carries the schema, and the model calls again with real arguments. The server lists `save_chart` for the model and the App, as before.

`query_datasource` applies Prometheus policy to `prometheus` and `grafana-*prometheus-datasource`. In unrestricted mode, other plugins, including VictoriaMetrics, receive their queries unchanged. When `--prometheus-enforced-matchers` is set and the operator does not name the categories, the server turns unrestricted `dsquery` off. Restricted `dsquery` stays enabled and applies the matchers.

The `query_datasource` view draws with the viz Renderer, which is not in the App HTML. On its first chart the App reads the Renderer resource through the host (`resources/read`) and runs it as an inline script, so metrics and trace views never load it. This needs a host that passes resource reads to the server (the `serverResources` host capability). Claude Desktop, Cursor and VS Code do. In a host without it, the view shows an error and keeps the link to open the query in Grafana.

A host can pass such a read only for a URI that a tool declares in `_meta.ui.resourceUri`. The Code tab of Claude Desktop does. So the server registers one more tool, `grafana_app_viz_renderer`, that declares the Renderer resource. It registers the tool only when `query_datasource` is a source of `render_grafana_app`, so a server without that view does not list it. The tool has `_meta.ui.visibility: ["app"]`, so a host of MCP Apps hides it from the model. The server leaves it out of `tools/list` for a client that does not list the MCP Apps extension. The tool takes no arguments and returns no data.

The viz view shows Refresh and the time picker only when the host passes tool calls to the server (the `serverTools` host capability), because both call `render_grafana_app` again. The Code tab of Claude Desktop does not report `serverTools` for a server set up in Claude Code's MCP config, so the view there has neither control ([anthropics/claude-code#106708](https://github.com/anthropics/claude-code/issues/106708)). A server set up in `claude_desktop_config.json` shows both in the Code tab.

## Embed in another MCP server

The Go module exports the same tools and UI used by the standalone server:

```go
import (
    mcpgrafana "github.com/grafana/mcp-grafana/v2"
    "github.com/grafana/mcp-grafana/v2/tools"
)

// s is an existing *mcp.Server. Its request context must provide the
// normal mcp-grafana configuration and Grafana client.
mcpgrafana.RegisterAppResources(s)
tools.Resolve(tools.Policy{Categories: []string{"prometheus", "tempo"}}).Register(s)
tools.AddAppTool(s, tools.QueryPrometheus, tools.GetTempoTraceTool)
```

`RegisterGrafanaAppResource` registers the shared `GrafanaAppResourceURI` and the viz Renderer script that the App reads to draw `query_datasource` results. The script URI holds a hash of the script, so it changes with each build. An App from one build cannot read the Renderer of another, and asks the user to try again. The resource has the `user` audience, because it is for the App, not the model. `AddAppTool` and `Selection.Register` add the `grafana_app_viz_renderer` tool that declares the script, and the `tools/list` middleware that hides it from clients without MCP Apps, when `query_datasource` is a source. An embedder that registers `Selection.Tools` itself calls `RegisterVizRendererTool`. Pass only enabled sources to `AddAppTool`; the standalone server applies its category, query and write gates before registration. The App tool is read-only only when every source is read-only, so unrestricted `query_datasource` makes it destructive. The metrics view refreshes through `query_prometheus` in its existing App instance. The viz view refreshes when the user clicks Refresh, picks a time range, zooms, zooms out, pans or resets the time range in the chart: the App calls `render_grafana_app` again with `query_datasource` and the last arguments, and the new range replaces `from` and `to`. The viz spec gives the range of the arguments as `timeRange`: Reset goes back to it, or to the last pick of the time picker, and a relative range stays relative ([viz contract 5-refresh.md](https://github.com/grafana/viz-contract/blob/main/5-refresh.md)). A picker in the header switches to another chart that fits the data, from the `alternatives` of the result; a refresh then asks for that chart, and the Source picks again only when it no longer fits. When the chart is not `ready`, shows notices, gets a new time range, changes to another chart, or does not load, the App tells the model through MCP Apps model context, which the host uses in a later turn ([4-states-and-notices.md](https://github.com/grafana/viz-contract/blob/main/4-states-and-notices.md)).

The module embeds the built HTML and the Renderer script. Go consumers serve the bundled App without a Node toolchain and receive UI updates through the module version.

## Build and reuse the shell

`ui/mcp-apps` contains the React shell, app entry points, previews and tests. Its
package exports the shell and app components for other app authors. All build
dependencies are available from public npm.

```sh
cd ui/mcp-apps
pnpm install --frozen-lockfile
pnpm test
pnpm run build
```

Run `mise run build-ui` from the repository root to rebuild all embedded apps. Commit
the resulting HTML alongside source changes; CI checks bundle drift. The shell
supports explicit light/dark modes, composable sections, host navigation,
loading/error feedback and accessible recovery actions.

One constraint is easy to miss when adding an app:

- **Attach host handlers before React renders.** A host may finish the handshake
  and deliver `tool-input` and `tool-result` before the first commit, and it does
  not replay them. Registering `app.ontoolresult` inside an effect makes
  rendering depend on that race. The shared App keeps host state in
  `app/appHostState.ts`, created alongside the `App` and consumed with
  `useSyncExternalStore`.

`pnpm run dev` starts the shared sandboxed development/test host. It serves the
built app through the Go server and uses the same upstream basic-host sandbox
and fixture scenarios as Playwright. See the [UI guide](../ui/mcp-apps/README.md)
and [browser test guide](../ui/mcp-apps/e2e/README.md).
