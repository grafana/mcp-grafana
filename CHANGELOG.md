# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [2.11.0](https://github.com/grafana/mcp-grafana/compare/v2.10.0...v2.11.0) (2026-12-18)


### Features

* **asserts:** get_assertions returns when each insight started, how long it fired and whether it is still firing, instead of every raw health state ([#1966](https://github.com/grafana/mcp-grafana/issues/1966)) ([bcf087c](https://github.com/grafana/mcp-grafana/commit/bcf087c4fed4e91889d76d81a54f5e70d4884b42))

## [2.10.0](https://github.com/grafana/mcp-grafana/compare/v2.9.0...v2.10.0) (2026-12-18)


### Features

* **apps:** add dsquery alongside rendering in explicit category lists to keep Prometheus charts, and replace QueryPrometheus with QueryDatasource when registering an App source in Go ([#1927](https://github.com/grafana/mcp-grafana/issues/1927)) ([9bfcc24](https://github.com/grafana/mcp-grafana/commit/9bfcc242f2c66c26147ff8e10d2729ec5097c4bc))
* **apps:** put Save and Debug at the right end of the chart toolbar ([#1953](https://github.com/grafana/mcp-grafana/issues/1953)) ([e63b8a0](https://github.com/grafana/mcp-grafana/commit/e63b8a0cdbe04380bee390a401da576693e11543))
* **apps:** recognize Prometheus histogram buckets so charts can default to a heatmap ([#1945](https://github.com/grafana/mcp-grafana/issues/1945)) ([c4a2d40](https://github.com/grafana/mcp-grafana/commit/c4a2d40d0929fa35979321a2abb4f27787ab4882))
* **apps:** recommend interactive charts for datasource queries ([#1929](https://github.com/grafana/mcp-grafana/issues/1929)) ([d4e9d51](https://github.com/grafana/mcp-grafana/commit/d4e9d51d51f4312c6d1c14c65d72e9ecf6686b28))
* **apps:** render Prometheus heatmaps in Grafana Beyond ([#1926](https://github.com/grafana/mcp-grafana/issues/1926)) ([078da24](https://github.com/grafana/mcp-grafana/commit/078da24e3e5b73d93e5011f76720ba2889cca3eb))
* **apps:** retire the Metrics App source; restricted charts support built-in, Amazon, and Azure Managed Prometheus. VictoriaMetrics and Cloud Monitoring plugins lose interactive Prometheus charts in restricted mode ([#1927](https://github.com/grafana/mcp-grafana/issues/1927)) ([9bfcc24](https://github.com/grafana/mcp-grafana/commit/9bfcc242f2c66c26147ff8e10d2729ec5097c4bc))
* **apps:** save a heatmap of histogram buckets with the queries it needs to render in Grafana ([#1953](https://github.com/grafana/mcp-grafana/issues/1953)) ([e63b8a0](https://github.com/grafana/mcp-grafana/commit/e63b8a0cdbe04380bee390a401da576693e11543))
* **apps:** show Save at the right of the chart toolbar, before the debug report button ([#1954](https://github.com/grafana/mcp-grafana/issues/1954)) ([fecfc56](https://github.com/grafana/mcp-grafana/commit/fecfc56a8e3528c9d31e5ea35f51f30aea96154f))
* **dashboard:** `save_chart` creates new dashboards as drafts when the org has draft mode on ([#1888](https://github.com/grafana/mcp-grafana/issues/1888)) ([8dcc02f](https://github.com/grafana/mcp-grafana/commit/8dcc02fb212164b39ca86ec5e6334a9ae539693f))
* **dashboard:** `save_chart` keeps a draft dashboard a draft when it adds a panel ([#1888](https://github.com/grafana/mcp-grafana/issues/1888)) ([8dcc02f](https://github.com/grafana/mcp-grafana/commit/8dcc02fb212164b39ca86ec5e6334a9ae539693f))
* **datasource:** let operators limit concurrent datasource queries and choose how to handle excess requests ([#1918](https://github.com/grafana/mcp-grafana/issues/1918)) ([d9facb6](https://github.com/grafana/mcp-grafana/commit/d9facb6a603dccaa98c7a412afd665da88e095a9))
* **dsquery:** chart and query Prometheus in read-only mode ([#1922](https://github.com/grafana/mcp-grafana/issues/1922)) ([db83813](https://github.com/grafana/mcp-grafana/commit/db83813563ceae0278b678a3430bf499ed3d1aaa))
* **oncall:** add tools for escalation chains, integrations and outgoing webhooks ([#1939](https://github.com/grafana/mcp-grafana/issues/1939)) ([7f492ae](https://github.com/grafana/mcp-grafana/commit/7f492aea9866f048fc186c92914e7f9ed9d6009d))
* **oncall:** support self-hosted Grafana running the legacy grafana-oncall-app plugin ([#1939](https://github.com/grafana/mcp-grafana/issues/1939)) ([7f492ae](https://github.com/grafana/mcp-grafana/commit/7f492aea9866f048fc186c92914e7f9ed9d6009d))
* **run_panel_query:** run Zabbix metrics, item ID and multi-metric table panels ([#1941](https://github.com/grafana/mcp-grafana/issues/1941)) ([5f67894](https://github.com/grafana/mcp-grafana/commit/5f67894aa274feff953639f8c9737edddc599ea5))


### Bug Fixes

* **apps:** keep the iframe stable when opening the time picker ([#1928](https://github.com/grafana/mcp-grafana/issues/1928)) ([7aeeade](https://github.com/grafana/mcp-grafana/commit/7aeeade7f6265fb6ab19f59f218d3324f0f2fff4))
* **dashboard:** keep a dashboard's folder on a full-JSON save without folderUid ([#1944](https://github.com/grafana/mcp-grafana/issues/1944)) ([955c88b](https://github.com/grafana/mcp-grafana/commit/955c88b303e1804d4f873b82f5dbb152ad5b7377))
* **dsquery:** chart Amazon and Azure Managed Prometheus in read-only mode ([#1973](https://github.com/grafana/mcp-grafana/issues/1973)) ([f0aea27](https://github.com/grafana/mcp-grafana/commit/f0aea273cbccd2c2b99094c0b13e361f3e971334))
* **elasticsearch:** accept real index names on OpenSearch datasources with a time-based index pattern ([#1963](https://github.com/grafana/mcp-grafana/issues/1963)) ([e8e8ebd](https://github.com/grafana/mcp-grafana/commit/e8e8ebd9739c6616995a8af6c932fe2e785066e7))
* **elasticsearch:** refuse OpenSearch Query DSL on a datasource with no configured index ([#1937](https://github.com/grafana/mcp-grafana/issues/1937)) ([e45fa67](https://github.com/grafana/mcp-grafana/commit/e45fa6711a3995890126d37e8c04ed5cb99e6fcf))
* **incident:** list_incidents takes a cursor and returns nextCursor, so callers can get past the first page ([#1950](https://github.com/grafana/mcp-grafana/issues/1950)) ([2374d1b](https://github.com/grafana/mcp-grafana/commit/2374d1b7623ebf707f26f2e8166e2e24d4670921))
* **install:** extract the Windows zip with the built-in tar ([#1969](https://github.com/grafana/mcp-grafana/issues/1969)) ([8f2be00](https://github.com/grafana/mcp-grafana/commit/8f2be007a9383e97a622b5036a75abd68c14de6f))
* **loki:** query_loki_logs keeps its output under a byte budget, clipping long lines and saying how to narrow the query ([#1940](https://github.com/grafana/mcp-grafana/issues/1940)) ([bc81f5c](https://github.com/grafana/mcp-grafana/commit/bc81f5c6ecb3e6daf3df267a1401eafd9a7de0fb))
* **navigation:** build generate_deeplink links with more than one value for a dashboard variable ([#1956](https://github.com/grafana/mcp-grafana/issues/1956)) ([1a2c046](https://github.com/grafana/mcp-grafana/commit/1a2c0468ba859c1eaa53a389beaca33aefa665fd))
* **run_panel_query:** SQL and Elasticsearch panels use the data source's min time interval ([#1895](https://github.com/grafana/mcp-grafana/issues/1895)) ([30a7353](https://github.com/grafana/mcp-grafana/commit/30a735375ac73eed29d0cf294bdc5e6820d5aa20))
* **runpanelquery:** fill $__interval with the Prometheus query step in run_panel_query, as Grafana does ([#1688](https://github.com/grafana/mcp-grafana/issues/1688)) ([15898ef](https://github.com/grafana/mcp-grafana/commit/15898efc8cde736ef7fba8bd558a9b459a6ddfdc))
* send the Host header from GRAFANA_EXTRA_HEADERS to Grafana ([#1968](https://github.com/grafana/mcp-grafana/issues/1968)) ([1729b9e](https://github.com/grafana/mcp-grafana/commit/1729b9e8db51673407ae495fa9add78c6f669cad))
* use the correct interval for long-range Prometheus panel queries ([#1900](https://github.com/grafana/mcp-grafana/issues/1900)) ([8d84795](https://github.com/grafana/mcp-grafana/commit/8d84795263d5f7d47d2b3367cd0ff40203f634e1))
* **tempo:** don't point to query_tempo_metrics from list_tempo_attribute_values, and document which Tempo tools --disable-query removes ([#1960](https://github.com/grafana/mcp-grafana/issues/1960)) ([4e80298](https://github.com/grafana/mcp-grafana/commit/4e8029896c9e4e98ae86b65080c20ac0171dc168))
* **tempo:** keep tempo attribute discovery and get_tempo_traceql_docs available under --disable-query ([#1955](https://github.com/grafana/mcp-grafana/issues/1955)) ([85acb60](https://github.com/grafana/mcp-grafana/commit/85acb60efd4d519146dda025846d452110535a83))
* **tempo:** keep the caller's filter in the list_tempo_attribute_values cross-check hint ([#1938](https://github.com/grafana/mcp-grafana/issues/1938)) ([df5b1ae](https://github.com/grafana/mcp-grafana/commit/df5b1ae2d7d374b6c771268863ee8074af893bb8))
* **tempo:** leave query_tempo_metrics step unset when omitted so Tempo keeps its default resolution, require a whole-millisecond step and reject it on instant queries ([#1938](https://github.com/grafana/mcp-grafana/issues/1938)) ([df5b1ae](https://github.com/grafana/mcp-grafana/commit/df5b1ae2d7d374b6c771268863ee8074af893bb8))
* **tempo:** say when a trace search on Grafana 12.3+ returned partial results ([#1961](https://github.com/grafana/mcp-grafana/issues/1961)) ([b3286a8](https://github.com/grafana/mcp-grafana/commit/b3286a8e8bc0426929e9adae154b01397ac3b90b))
* **time:** query_loki_logs accepts the timestamps it returns as start and end times ([#1951](https://github.com/grafana/mcp-grafana/issues/1951)) ([36dafa8](https://github.com/grafana/mcp-grafana/commit/36dafa8c6fb891805bf4e281a874a95d27ba14f3))

## [2.9.0](https://github.com/grafana/mcp-grafana/compare/v2.8.0...v2.9.0) (2026-12-16)


### Features

* **apps:** download a debug report of a chart to share when it looks wrong ([#1882](https://github.com/grafana/mcp-grafana/issues/1882)) ([167ed42](https://github.com/grafana/mcp-grafana/commit/167ed42bc190ce0b401774af9d630538c2b9307a))
* **apps:** download the chart as a PNG from the Save menu ([08b99c9](https://github.com/grafana/mcp-grafana/commit/08b99c95c49ac8d2d3854e0ce57af07fed03b853))
* **apps:** draw a chart that fits the data when the default pick does not ([#1879](https://github.com/grafana/mcp-grafana/issues/1879)) ([857a984](https://github.com/grafana/mcp-grafana/commit/857a984e1bffabbfe490111f8180fd70ab1321b5))
* **apps:** get debug lines from query_datasource to see why a chart was picked or a call failed ([#1880](https://github.com/grafana/mcp-grafana/issues/1880)) ([8326bae](https://github.com/grafana/mcp-grafana/commit/8326bae6aa8030697b6e6e3a7423bf4a489a41eb))
* **apps:** give the model the numbers of each series with dataLines ([#1887](https://github.com/grafana/mcp-grafana/issues/1887)) ([7e3a177](https://github.com/grafana/mcp-grafana/commit/7e3a177d704b8e5180a82ecb5ba5bc4b7b82192b))
* **apps:** keep the time range, chart and data of a chart when the host reloads it ([#1854](https://github.com/grafana/mcp-grafana/issues/1854)) ([6d20e43](https://github.com/grafana/mcp-grafana/commit/6d20e4369289fcb7008eb6cab5c6f4e0bbc74d14))
* **dashboard:** create dashboards as drafts in `update_dashboard` when the org has draft mode on ([#1871](https://github.com/grafana/mcp-grafana/issues/1871)) ([5c46509](https://github.com/grafana/mcp-grafana/commit/5c46509fd9d7973938e50ff2bbfc9839486b0c10))
* **dashboard:** create v2 dashboards without a uid in `update_dashboard` ([#1871](https://github.com/grafana/mcp-grafana/issues/1871)) ([5c46509](https://github.com/grafana/mcp-grafana/commit/5c46509fd9d7973938e50ff2bbfc9839486b0c10))
* **dashboard:** keep draft dashboards as drafts when `update_dashboard` saves them ([#1871](https://github.com/grafana/mcp-grafana/issues/1871)) ([5c46509](https://github.com/grafana/mcp-grafana/commit/5c46509fd9d7973938e50ff2bbfc9839486b0c10))
* **dashboard:** let the Editor who creates a v2 dashboard at the root with `update_dashboard` open it ([#1871](https://github.com/grafana/mcp-grafana/issues/1871)) ([5c46509](https://github.com/grafana/mcp-grafana/commit/5c46509fd9d7973938e50ff2bbfc9839486b0c10))
* **datasource:** apply Prometheus query policy to datasource batches ([ea7c8ee](https://github.com/grafana/mcp-grafana/commit/ea7c8eeb64e75fab0d621d4da4f012e4a470f3bb))
* **datasource:** get targeted suggestions for empty Prometheus queries ([#1856](https://github.com/grafana/mcp-grafana/issues/1856)) ([47f287a](https://github.com/grafana/mcp-grafana/commit/47f287a3f12403346ff0e2575b462010ed57a535))
* **datasource:** return query values without opening a chart ([#1863](https://github.com/grafana/mcp-grafana/issues/1863)) ([b5a0e52](https://github.com/grafana/mcp-grafana/commit/b5a0e52ab613e1941366b28c91f412a2aeb11d39))
* **notebooks:** edit a notebook with patch operations instead of resending its whole spec ([#1857](https://github.com/grafana/mcp-grafana/issues/1857)) ([afd81ed](https://github.com/grafana/mcp-grafana/commit/afd81edb9343565e9a0d9396f722c57ce4ecf05f))
* **notebooks:** refuse notebook updates that leave a cell without its element or that Grafana would partly drop ([#1857](https://github.com/grafana/mcp-grafana/issues/1857)) ([afd81ed](https://github.com/grafana/mcp-grafana/commit/afd81edb9343565e9a0d9396f722c57ce4ecf05f))
* **sql:** query Trino and discover its catalogs, schemas, tables, and columns ([#1889](https://github.com/grafana/mcp-grafana/issues/1889)) ([c928cef](https://github.com/grafana/mcp-grafana/commit/c928cefde41d9c5c0a5c5d7c46a7fea8e7e07751))
* **tools:** add get_query_schema, which describes the query object of a data source, in place of get_query_examples ([#1840](https://github.com/grafana/mcp-grafana/issues/1840)) ([4a68f80](https://github.com/grafana/mcp-grafana/commit/4a68f805438369461c644ac541c3a33e6ede007d))


### Bug Fixes

* **apps:** shorten the debug report dialog text so the warning is quicker to read ([#1909](https://github.com/grafana/mcp-grafana/issues/1909)) ([322c141](https://github.com/grafana/mcp-grafana/commit/322c1414a85100e74f851264d948a78dfaff6425))
* **auth:** keep OAuth clients signed in with --require-user-credentials by answering an expired forwarded token with HTTP 401 ([#1797](https://github.com/grafana/mcp-grafana/issues/1797)) ([d86e778](https://github.com/grafana/mcp-grafana/commit/d86e778b91040cd361ca3bb1ff45e1f6e4a7ee4b))
* **prometheus:** list_prometheus_metric_names accepts a match-everything regex such as ".*" on Grafana Cloud Metrics ([#1883](https://github.com/grafana/mcp-grafana/issues/1883)) ([54551ff](https://github.com/grafana/mcp-grafana/commit/54551ff9723f5aa851e632aeb8080c66f631e7e5))
* **rendering:** report an error when a panel render returns a login page ([#1859](https://github.com/grafana/mcp-grafana/issues/1859)) ([c89c14d](https://github.com/grafana/mcp-grafana/commit/c89c14d642e3a4641b88572e9605bae56c90eba8))
* **run_panel_query:** resolve interval variables that the scenes UI saved as auto ([f997a6b](https://github.com/grafana/mcp-grafana/commit/f997a6ba4d6b1494e4217d2c6b7c3bffc4bebd20))
* **tools:** a failed query now returns the query's error message instead of Grafana's raw JSON response ([#1885](https://github.com/grafana/mcp-grafana/issues/1885)) ([a7b7696](https://github.com/grafana/mcp-grafana/commit/a7b7696d353a01079a9e0736f7d9d87c7bd2ae6a))

## [2.8.0](https://github.com/grafana/mcp-grafana/compare/v2.7.0...v2.8.0) (2026-12-11)


### Features

* **alerting:** list notification groups of the built-in Alertmanager in alerting_silences_read ([#980](https://github.com/grafana/mcp-grafana/issues/980)) ([710444e](https://github.com/grafana/mcp-grafana/commit/710444e2e9a9ca458b78dbb60048e90b480ea023))


### Bug Fixes

* **render_grafana_app:** a prompt that names Grafana Beyond now opens the chart in the Grafana App ([#1855](https://github.com/grafana/mcp-grafana/issues/1855)) ([d7f1ea2](https://github.com/grafana/mcp-grafana/commit/d7f1ea22b095e3fffceba5b05344cc8f33c03170))
* **rendering:** reject dashboard variable names that do not start with var- in get_panel_image ([#1839](https://github.com/grafana/mcp-grafana/issues/1839)) ([c617858](https://github.com/grafana/mcp-grafana/commit/c617858e5bd1c46ca6cd30c99c62ce212cf3425c))
* **run_panel_query:** return data for rate() panels on Prometheus data sources with a 1m scrape interval ([#1822](https://github.com/grafana/mcp-grafana/issues/1822)) ([60615fa](https://github.com/grafana/mcp-grafana/commit/60615faca5dafe1208455393134c96428b09e07f))

## [2.7.0](https://github.com/grafana/mcp-grafana/compare/v2.6.0...v2.7.0) (2026-12-09)


### Features

* **apps:** publish the MCP Apps shell to npm ([#1650](https://github.com/grafana/mcp-grafana/issues/1650)) ([553d7b3](https://github.com/grafana/mcp-grafana/commit/553d7b3e4e24c3fc43d0042d05fb396912ff2f99))
* **tools:** accept chart options in query_datasource and add get_chart_options ([#1837](https://github.com/grafana/mcp-grafana/issues/1837)) ([a071f9f](https://github.com/grafana/mcp-grafana/commit/a071f9fd97ba2c50f4907eee9aa35455eac452ae))

## [2.6.0] - 2026-12-08

**Interactive Grafana charts across data sources, enabled by default**

Explore your data in a client that supports MCP Apps, then save useful charts to dashboards or notebooks. Try: **“Using Grafana Beyond, chart [your metric] from [your data source] for the last hour.”**

[Share feedback or report an issue](https://github.com/grafana/mcp-grafana/issues), including your client and datasource type. Operators can opt out with `--disable-dsquery`; see **Changed** below for permissions and query restrictions. Saving requires write access; notebook saves also require notebook tools.

### Added

- Tool-call logs include `identity_cached` to distinguish cached caller identities from fresh or failed lookups. ([#1819](https://github.com/grafana/mcp-grafana/pull/1819))
- Save charts to new or existing dashboards from the chart toolbar or with `save_chart`. ([#1756](https://github.com/grafana/mcp-grafana/pull/1756), [#1762](https://github.com/grafana/mcp-grafana/pull/1762))
- Save charts to notebooks when notebook tools are enabled. ([#1785](https://github.com/grafana/mcp-grafana/pull/1785))
- Retry chart saves with invalid options, stop waiting after the save timeout, and send refused saves to chat for help. ([#1757](https://github.com/grafana/mcp-grafana/pull/1757), [#1758](https://github.com/grafana/mcp-grafana/pull/1758))
- Ask chat to explain a chart query and see its data source name in the query block. ([#1775](https://github.com/grafana/mcp-grafana/pull/1775), [#1773](https://github.com/grafana/mcp-grafana/pull/1773))
- Use a compact chart time picker and status alerts for chart feedback. ([#1777](https://github.com/grafana/mcp-grafana/pull/1777), [#1783](https://github.com/grafana/mcp-grafana/pull/1783))
- Read and manage Grafana Error Tracking projects, errors and source maps through the opt-in `errortracking` category, including heatmaps and inbox activity. ([#1803](https://github.com/grafana/mcp-grafana/pull/1803), [#1808](https://github.com/grafana/mcp-grafana/pull/1808))
- Save Git Sync managed dashboards through their repository, with an optional `ref` for review-branch commits. ([#1772](https://github.com/grafana/mcp-grafana/pull/1772))
- Configure multiple server authentication tokens with repeated or comma-separated `--server-auth-token` values or `MCP_GRAFANA_SERVER_TOKEN` to rotate tokens without interruption. ([#1805](https://github.com/grafana/mcp-grafana/pull/1805))
- Optionally filter the tool list by caller permissions with `--filter-tools-by-permissions` or `GRAFANA_FILTER_TOOLS_BY_PERMISSIONS`. Failed lookups retain the full list; dynamic multi-org mode does not filter. ([#1770](https://github.com/grafana/mcp-grafana/pull/1770))

### Fixed

- Round query end times up like Grafana so Yesterday and date-only ranges cover the whole day; preserve subsecond Loki time bounds in `run_panel_query`. ([#1824](https://github.com/grafana/mcp-grafana/pull/1824))
- Expand PostgreSQL time macros as UTC instants so session time zones do not shift query filters. ([#1820](https://github.com/grafana/mcp-grafana/pull/1820))
- Look up the caller separately for each on-behalf-of tool call so logs do not reuse another caller’s identity. ([#1823](https://github.com/grafana/mcp-grafana/pull/1823))
- Reload `GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE` on each stdio request so rotated credentials take effect without restarting the server. ([#1769](https://github.com/grafana/mcp-grafana/pull/1769))
- Escape Loki label names in `list_loki_label_values` requests and reject dot path segments. ([#1816](https://github.com/grafana/mcp-grafana/pull/1816))
- Open Prometheus instant queries in Grafana at their original evaluation time. ([#1814](https://github.com/grafana/mcp-grafana/pull/1814))
- Record the Grafana user UID in tool-call logs. ([#1817](https://github.com/grafana/mcp-grafana/pull/1817))
- Use the current Error Tracking statuses and fields when listing, reopening and inspecting errors. ([#1806](https://github.com/grafana/mcp-grafana/pull/1806))
- Dismiss chart toolbar popovers without consuming the next click, and remove an obsolete time-picker width override. ([#1800](https://github.com/grafana/mcp-grafana/pull/1800), [#1793](https://github.com/grafana/mcp-grafana/pull/1793))
- Build release binaries with Go 1.27.4 to restore TLS compatibility with affected F5 BIG-IP and Palo Alto Prisma Access terminators. ([#1815](https://github.com/grafana/mcp-grafana/pull/1815))

### Changed

- Enable `dsquery` by default and expose `save_chart` to the model. `render_grafana_app` provides the `query_datasource` schema on an empty-arguments call. The default chart tool now advertises write-capable, potentially destructive behavior, which can cause additional host permission prompts. Use `--disable-dsquery` to opt out. With `--prometheus-enforced-matchers`, implicit default categories keep `dsquery` disabled; explicitly enabling it still permits unfiltered PromQL. ([#1821](https://github.com/grafana/mcp-grafana/pull/1821))
- Align chart colors, controls and overlays with Grafana visual refresh and update the Grafana Renderer to 0.22.1. ([#1779](https://github.com/grafana/mcp-grafana/pull/1779), [#1792](https://github.com/grafana/mcp-grafana/pull/1792), [#1799](https://github.com/grafana/mcp-grafana/pull/1799))
- Share client-cache creation logic across Grafana, Incident and Kubernetes clients, consistently avoiding cached nil clients. ([#1787](https://github.com/grafana/mcp-grafana/pull/1787))

### Security

- Keep on-behalf-of tokens scoped to the request that carries them, preventing cached clients and frontend-settings requests from reusing a previous caller’s tokens. ([#1830](https://github.com/grafana/mcp-grafana/pull/1830))
- Scope the namespace cache by caller credentials when no organization is specified, preventing requests from using another organization’s cached namespace. ([#1831](https://github.com/grafana/mcp-grafana/pull/1831))

## [2.5.0] - 2026-12-02

### Added

- Database Observability tools in the opt-in `dbo11y` category: `list_dbo11y_instances`, `get_dbo11y_instance`, `get_dbo11y_instance_detail`, `list_dbo11y_top_queries`, `get_dbo11y_query_detail` and `list_dbo11y_recommendations` cover database instances, sessions, wait events, top queries with samples and explain plans, and recommendations. `--disable-dbo11y` or `--disable-query` removes them ([#1707](https://github.com/grafana/mcp-grafana/pull/1707))
- `query_tempo_exceptions` groups the exception messages on Tempo error spans by service, type and normalized message, like the Traces Drilldown Exceptions tab, with Drilldown links ([#1753](https://github.com/grafana/mcp-grafana/pull/1753))
- `query_azure_monitor_metrics` in the opt-in `azuremonitor` category queries Azure Monitor metrics for a resource ([#1738](https://github.com/grafana/mcp-grafana/pull/1738))
- `get_dashboard_panel_queries` returns the `legendFormat` of each query, so a query run again names its series like the panel does ([#1703](https://github.com/grafana/mcp-grafana/pull/1703))
- `get_query_examples` accepts `datasourceType: "tempo"` and returns TraceQL search, structural, select and metrics examples ([#1716](https://github.com/grafana/mcp-grafana/pull/1716))
- `render_grafana_app` draws the stat panel, which a one-row result such as a Prometheus instant query now gets by default, and shows the chart picker at the start of the Renderer toolbar ([#1744](https://github.com/grafana/mcp-grafana/pull/1744), [#1746](https://github.com/grafana/mcp-grafana/pull/1746))

### Fixed

- `query_prometheus` defaults an omitted `endTime` to now, and `get_datasource` finds a datasource when its UID is passed as the name ([#1717](https://github.com/grafana/mcp-grafana/pull/1717))
- `get_dashboard_property` accepts single-quoted JSONPath such as `$.panels[*]['id','title']`, and when a path misses, the error names the dashboard's schema (v1 or v2) and its top-level keys ([#1715](https://github.com/grafana/mcp-grafana/pull/1715))
- Dashboard variables in panel queries prepared by `get_dashboard_panel_queries` and `run_panel_query` now match what Grafana sends: the `singlequote`, `doublequote`, `csv`, `pipe`, `join`, `raw` and `regex` formats are applied, ClickHouse multi-value variables are quoted like the plugin quotes them, and ClickHouse `$__conditionalAll` is expanded ([#1719](https://github.com/grafana/mcp-grafana/pull/1719), [#1720](https://github.com/grafana/mcp-grafana/pull/1720), [#1721](https://github.com/grafana/mcp-grafana/pull/1721))
- `get_dashboard_panel_queries` reports the datasource of panels saved with a legacy string datasource reference, such as a name or `$ds`, and lists the variable as required ([#1729](https://github.com/grafana/mcp-grafana/pull/1729))
- `get_tempo_trace` includes span links in its structured content ([#1748](https://github.com/grafana/mcp-grafana/pull/1748))
- With `--log-tool-calls`, tool results are no longer held back for up to 5 seconds while the caller's Grafana user is looked up ([#1750](https://github.com/grafana/mcp-grafana/pull/1750))
- The datasource fallback-route cache expires entries after an hour, holds at most 1024, and is keyed per Grafana instance and credential, so it no longer grows without bound ([#1743](https://github.com/grafana/mcp-grafana/pull/1743))
- `get_assertions` rejects a missing `startTime` or `endTime` instead of querying from year 1, and `create_incident` rejects a missing `title`, `severity` or `roomPrefix` before it reaches the incident API ([#1711](https://github.com/grafana/mcp-grafana/pull/1711), [#1712](https://github.com/grafana/mcp-grafana/pull/1712))

### Security

- Escape user-supplied identifiers as a single path segment, and reject `.` and `..`, so they can't redirect requests to other Grafana API paths: the rule UID in `get_alert_rule_versions`, the dashboard UID in `get_panel_image` and `generate_deeplink`, and the namespace and name in Kubernetes API paths ([#1713](https://github.com/grafana/mcp-grafana/pull/1713), [#1714](https://github.com/grafana/mcp-grafana/pull/1714), [#1735](https://github.com/grafana/mcp-grafana/pull/1735), [#1749](https://github.com/grafana/mcp-grafana/pull/1749))
- Update the Go base image digest ([#1730](https://github.com/grafana/mcp-grafana/pull/1730))

## [2.4.0] - 2026-11-24

### Added

- Notebooks tools for Grafana 13.3's notebooks preview: `list_notebooks`, `search_notebooks`, `get_notebook_by_uid`, `render_notebook_pdf`, `create_notebook`, `update_notebook` and `delete_notebook`. `update_notebook` keeps the notebook's metadata and accepts the `resourceVersion` it was read at, so a concurrent edit fails instead of being overwritten, and `render_notebook_pdf` returns the notebook as a PDF ([#1454](https://github.com/grafana/mcp-grafana/pull/1454))
- AWS X-Ray tools in the opt-in `xray` category: `search_xray_traces` lists traces matching a filter expression, newest first, and `get_xray_trace` returns a trace as a tree of segments with timings, HTTP status and errors ([#1653](https://github.com/grafana/mcp-grafana/pull/1653))
- Azure Monitor tools in the opt-in `azuremonitor` category: `query_azure_log_analytics` runs KQL against Log Analytics resources over a time range, and `query_azure_resource_graph` queries Azure Resource Graph, both with a row limit ([#1582](https://github.com/grafana/mcp-grafana/pull/1582))
- `render_grafana_app` has a `query_datasource` source, in the opt-in `dsquery` category, that runs a query on any datasource and draws it with Grafana's own visualization Renderer in MCP hosts that support MCP Apps:
  - The chart is picked from the shape of the data, with `type`, `unit` and `title` arguments to override it, and a failed query in a batch adds a note while the others still draw ([#1493](https://github.com/grafana/mcp-grafana/pull/1493), [#1497](https://github.com/grafana/mcp-grafana/pull/1497), [#1498](https://github.com/grafana/mcp-grafana/pull/1498), [#1499](https://github.com/grafana/mcp-grafana/pull/1499), [#1549](https://github.com/grafana/mcp-grafana/pull/1549))
  - The user can refresh the view, pick its time range, zoom and pan, and pick another chart, and the model is told what the view shows and when it fails to load ([#1623](https://github.com/grafana/mcp-grafana/pull/1623), [#1633](https://github.com/grafana/mcp-grafana/pull/1633), [#1638](https://github.com/grafana/mcp-grafana/pull/1638), [#1651](https://github.com/grafana/mcp-grafana/pull/1651))
  - A query block above the chart shows the queries, their range and series count, with a copy button ([#1648](https://github.com/grafana/mcp-grafana/pull/1648), [#1657](https://github.com/grafana/mcp-grafana/pull/1657))
  - **Ask in chat** on a pinned tooltip sends that point to the conversation ([#1701](https://github.com/grafana/mcp-grafana/pull/1701))
  - The Renderer is served as its own MCP resource and loaded only when a chart needs it, so the App HTML shrinks from 4.9 MB to 1.3 MB ([#1596](https://github.com/grafana/mcp-grafana/pull/1596), [#1617](https://github.com/grafana/mcp-grafana/pull/1617))
- Empty `query_prometheus` and `query_loki_logs` results name the likely cause, such as a metric that doesn't exist (with a `_total` suggestion), a native histogram, an unknown label or a line filter that removed every line, with a stable `hints.reason` ([#1691](https://github.com/grafana/mcp-grafana/pull/1691), [#1700](https://github.com/grafana/mcp-grafana/pull/1700))
- `--config` (or `GRAFANA_MCP_CONFIG`) selects tools from a YAML file with categories, mode, query, allow and deny lists. Unknown keys and names that would have no effect fail at startup, and flags set explicitly override the file ([#1689](https://github.com/grafana/mcp-grafana/pull/1689))
- `--enable-write-tools` can keep any write tool that `--disable-write` removes, such as `update_dashboard` or `create_folder`, instead of only the alerting write and query tools ([#1600](https://github.com/grafana/mcp-grafana/pull/1600))
- Per-user mode for shared streamable HTTP servers: `--require-user-credentials` refuses to start with a shared Grafana credential configured and rejects requests that carry no credential of their own with a 401. `--user-identity-headers` names extra headers, such as an auth proxy's, that count as a credential ([#1690](https://github.com/grafana/mcp-grafana/pull/1690))
- `--log-tool-calls` logs one line per tool call with the caller's Grafana user, tool, org, result and duration. Arguments are never logged ([#1690](https://github.com/grafana/mcp-grafana/pull/1690))
- `--server-auth-header` reads the server auth token from a header other than `Authorization`, leaving `Authorization` free for the user's own Grafana credential behind a proxy ([#1699](https://github.com/grafana/mcp-grafana/pull/1699))
- `--prometheus-enforced-matchers` ANDs operator-set label matchers into every Prometheus query and discovery call, like `--loki-enforced-matchers`, and fails closed on queries it can't parse ([#1475](https://github.com/grafana/mcp-grafana/pull/1475))
- An opt-in TSDB cardinality check for the Prometheus guardrail, with a counter that says why a query was let through when its cardinality couldn't be found ([#1561](https://github.com/grafana/mcp-grafana/pull/1561), [#1583](https://github.com/grafana/mcp-grafana/pull/1583))
- `--dashboard-schema=v2` makes `update_dashboard` refuse to create new dashboards in the classic v1 format when Grafana serves dashboard schema v2, and returns a minimal v2 body to retry with. Existing dashboards save as before ([#1555](https://github.com/grafana/mcp-grafana/pull/1555))
- `query_loki_logs` accepts `format: "loki"`, which returns Loki's native `query_range` response shape. The default output is unchanged ([#1572](https://github.com/grafana/mcp-grafana/pull/1572))
- Grafana requests rate-limited with a 429 (or a 503 with `Retry-After`) are retried up to twice, honouring `Retry-After` ([#1613](https://github.com/grafana/mcp-grafana/pull/1613))

### Fixed

- Time ranges with only an end time start an hour before that end, not an hour before now, in the CloudWatch, Cloud Logging, Azure Monitor, InfluxDB, SQL, Tempo, X-Ray and Cloud Monitoring tools, so a past end no longer gives an inverted range ([#1674](https://github.com/grafana/mcp-grafana/pull/1674), [#1675](https://github.com/grafana/mcp-grafana/pull/1675), [#1677](https://github.com/grafana/mcp-grafana/pull/1677), [#1685](https://github.com/grafana/mcp-grafana/pull/1685))
- Alerting:
  - `alerting_manage_routing` reads notification policy trees with string matchers such as `severity="critical"`, instead of failing to decode them ([#1627](https://github.com/grafana/mcp-grafana/pull/1627))
  - `alerting_rules_read` pages through rules until label selectors fill the limit, instead of dropping matches in later groups ([#1591](https://github.com/grafana/mcp-grafana/pull/1591))
  - `get_contact_point` finds receivers the provisioning API omits, such as those imported from Mimir or Alertmanager ([#1629](https://github.com/grafana/mcp-grafana/pull/1629))
  - Contact points of an Alertmanager datasource with no implementation set are read as Mimir/Cortex, as Grafana does, and an empty match returns `[]` instead of `null` ([#1552](https://github.com/grafana/mcp-grafana/pull/1552), [#1678](https://github.com/grafana/mcp-grafana/pull/1678))
  - Permission errors from the provisioning API name the permissions Grafana checks, instead of `(status 403): {}` ([#1630](https://github.com/grafana/mcp-grafana/pull/1630))
  - `alerting_rules_write` describes and checks the `no_data_state` and `exec_err_state` values Grafana accepts, in any letter case ([#1628](https://github.com/grafana/mcp-grafana/pull/1628))
  - A 409 on alert rule update explains that the rule is provisioned and asks the user before editing it ([#1599](https://github.com/grafana/mcp-grafana/pull/1599))
- Dashboards:
  - `get_dashboard_panel_queries` and `run_panel_query` resolve library panels, which they returned nothing for or failed on ([#1611](https://github.com/grafana/mcp-grafana/pull/1611))
  - `get_dashboard_summary` includes panels inside rows, with each panel's JSON path for `update_dashboard` patches ([#1672](https://github.com/grafana/mcp-grafana/pull/1672))
- `query_prometheus` instant queries on a range vector, such as `up[5m]`, return every sample in the window, not just the last ([#1562](https://github.com/grafana/mcp-grafana/pull/1562))
- `query_cloudwatch` keeps series separate when a query returns several, such as a `*` dimension value, instead of merging them into one ([#1540](https://github.com/grafana/mcp-grafana/pull/1540))
- Bad arguments get clear errors instead of panics or silent misbehaviour: a negative `limit` in the Prometheus label and metadata listing tools, a negative `max_node_depth` in `query_pyroscope`, an unknown `queryType` in `query_loki_logs` and a missing `id` in `update_annotation` ([#1673](https://github.com/grafana/mcp-grafana/pull/1673), [#1684](https://github.com/grafana/mcp-grafana/pull/1684), [#1697](https://github.com/grafana/mcp-grafana/pull/1697), [#1639](https://github.com/grafana/mcp-grafana/pull/1639), [#1698](https://github.com/grafana/mcp-grafana/pull/1698))
- `--grafana-timeout` applies to the datasource query, alerting, Pyroscope and org lookup clients, and defaults to 30s for every client, matching Grafana's data proxy timeout ([#1563](https://github.com/grafana/mcp-grafana/pull/1563), [#1566](https://github.com/grafana/mcp-grafana/pull/1566))
- The docs index fetch and usage stats go through `GRAFANA_SOCKS5_PROXY` when it is set ([#1567](https://github.com/grafana/mcp-grafana/pull/1567))
- Server instructions under `--disable-write` describe only the tools that are left, and no longer list the folder category ([#1600](https://github.com/grafana/mcp-grafana/pull/1600), [#1671](https://github.com/grafana/mcp-grafana/pull/1671))
- `query_datasource` rounds its default query interval as Grafana does, so `$__rate_interval` queries over long ranges no longer fail to parse ([#1686](https://github.com/grafana/mcp-grafana/pull/1686))
- `render_grafana_app` says it sent the result to the App rather than that it was displayed, so the model doesn't tell the user a chart is up before it draws ([#1702](https://github.com/grafana/mcp-grafana/pull/1702))
- Failed `search_dashboards`, `search_folders` and `list_teams` calls no longer dump the Grafana client struct into the error ([#1609](https://github.com/grafana/mcp-grafana/pull/1609))

### Changed

- **Breaking:** `alerting_rules_read` list returns `{rules, truncated, next_cursor}` instead of an array, and `query_cloudwatch` always returns results under `series`. Agents pick up the new shapes from the tool descriptions; only code that parses the output directly must change ([#1591](https://github.com/grafana/mcp-grafana/pull/1591), [#1540](https://github.com/grafana/mcp-grafana/pull/1540))
- **Breaking:** the default `--grafana-timeout` for the main Grafana client rises from 10s to 30s ([#1566](https://github.com/grafana/mcp-grafana/pull/1566))
- Every tool is registered from one catalog. Go embedders call `tools.Resolve(tools.Policy{...}).Register(s)` instead of the `Add*Tools` functions ([#1600](https://github.com/grafana/mcp-grafana/pull/1600))

### Security

- Build with Go 1.26.11, including in the Docker images, and update `golang.org/x/crypto` and the Go base image digest ([#1564](https://github.com/grafana/mcp-grafana/pull/1564), [#1571](https://github.com/grafana/mcp-grafana/pull/1571), [#1692](https://github.com/grafana/mcp-grafana/pull/1692))

## [2.3.0] - 2026-11-10

### Added

- `run_panel_query` runs Elasticsearch panels, through `/api/ds/query` with Lucene variable formatting (`${var:lucene}` works for every datasource) and the panel interval sent so auto date histograms stay under Elasticsearch's bucket limit. ES|QL panels are rejected ([#1468](https://github.com/grafana/mcp-grafana/pull/1468))
- `query_elasticsearch` accepts `format: "compact"`, which returns only the timestamp, message and level fields, and `fields` to pick source fields, so log responses are much smaller. The default output is unchanged ([#1513](https://github.com/grafana/mcp-grafana/pull/1513))
- An opt-in selector scope check for the Prometheus guardrail: `--prometheus-guardrail-require-selective-labels` requires every selector to carry a positive label matcher beyond the metric name, so unscoped queries like `up` or `up{instance=~".*"}` are flagged or rejected ([#1470](https://github.com/grafana/mcp-grafana/pull/1470))
- Active, non-drill IRM incidents from the last 30 days are exposed as MCP resources at `grafana://irm/incidents/{id}`, alongside datasources. Any incident can be read by URI, and a resource kind that fails or times out is left out of the list without hiding the others ([#1472](https://github.com/grafana/mcp-grafana/pull/1472))
- `render_grafana_app` can add up to five short notes after its text line, such as a failed query, so the model sees them in the same turn ([#1492](https://github.com/grafana/mcp-grafana/pull/1492))
- With port `0`, the SSE and streamable HTTP transports bind a free port and write the bound address to `mcp-grafana-address` in the working directory ([#1480](https://github.com/grafana/mcp-grafana/pull/1480))

### Fixed

- `run_panel_query` and dashboard inspection match Grafana more closely:
  - `$__interval` and `$__auto` are rounded like Grafana (30s for 1h, not 36s) and honour the panel's max data points and min interval and the datasource's interval, and the Loki step keeps sub-second values ([#1524](https://github.com/grafana/mcp-grafana/pull/1524), [#1527](https://github.com/grafana/mcp-grafana/pull/1527))
  - Single-value variables are escaped like Grafana, so a value with a quote no longer breaks a SQL or PromQL string ([#1478](https://github.com/grafana/mcp-grafana/pull/1478))
  - Variable values that look like macros, such as `$__interval`, stay literal, and macros only match complete names, so `$__interval_env` isn't partially replaced ([#1522](https://github.com/grafana/mcp-grafana/pull/1522), [#1451](https://github.com/grafana/mcp-grafana/pull/1451))
  - Datasource variables saved without a value resolve to the first matching datasource, as Grafana does, fixing panels on popular grafana.com dashboards such as Node Exporter Full ([#1456](https://github.com/grafana/mcp-grafana/pull/1456))
  - Other variables saved without a value return a warning instead of sending `$job` to the datasource ([#1525](https://github.com/grafana/mcp-grafana/pull/1525))
  - Panels on Amazon Managed Prometheus and Azure Monitor Prometheus datasources run ([#1537](https://github.com/grafana/mcp-grafana/pull/1537))
- Dashboard reads on Grafana 12 and later:
  - `get_dashboard_by_uid` keeps the version in the body, so `update_dashboard` with `overwrite: false` saves instead of failing with an empty 409, and a real conflict says to read the dashboard again ([#1516](https://github.com/grafana/mcp-grafana/pull/1516))
  - `get_dashboard_by_uid` and `get_dashboard_summary` fill `created`, `updated`, `version` and `provisioned` in meta ([#1504](https://github.com/grafana/mcp-grafana/pull/1504))
  - The list fields of a v2 dashboard body are filled before saving, and the minimal v2 example is complete ([#1482](https://github.com/grafana/mcp-grafana/pull/1482))
- `alerting_rules_write` keeps snake_case `notification_settings` keys as `alerting_rules_read` returns them, instead of silently dropping grouping, timings and time intervals on update, and rejects unknown keys ([#1517](https://github.com/grafana/mcp-grafana/pull/1517))
- Loki:
  - `list_loki_label_names`, `list_loki_label_values` and `analyze_loki_labels` default to the last hour, as documented, instead of sending no range ([#1554](https://github.com/grafana/mcp-grafana/pull/1554))
  - Instant queries on VictoriaLogs return logs ([#1530](https://github.com/grafana/mcp-grafana/pull/1530))
  - `query_loki_logs` works again on Grafana before 11.0 ([#1488](https://github.com/grafana/mcp-grafana/pull/1488))
  - The `/resources` fallback goes to a real Loki route, so stats, patterns and label tools no longer fail with Loki's HTML UI page until restart ([#1380](https://github.com/grafana/mcp-grafana/pull/1380))
- `list_tempo_attribute_names` and `list_tempo_attribute_values` accept `start` and `end` (default the past hour), so they find attributes from older traces ([#1536](https://github.com/grafana/mcp-grafana/pull/1536))
- `list_pyroscope_label_names` and `list_pyroscope_label_values` accept bare matchers like `service_name="x"` ([#1538](https://github.com/grafana/mcp-grafana/pull/1538))
- `query_cloudwatch_logs` no longer times out when query caching is enabled on the datasource ([#1515](https://github.com/grafana/mcp-grafana/pull/1515))
- `query_sql` caps only top-level `LIMIT`s, so a `LIMIT` in a comment, string or CTE no longer skips the cap and subquery limits are left alone ([#1503](https://github.com/grafana/mcp-grafana/pull/1503))
- Incident tools work with basic auth when no service account token is set ([#1548](https://github.com/grafana/mcp-grafana/pull/1548))
- OnCall list tools return one page when `page` is omitted in proxy mode, as they do otherwise ([#1547](https://github.com/grafana/mcp-grafana/pull/1547))
- Time handling:
  - A date-only end time resolves to the end of that day ([#1491](https://github.com/grafana/mcp-grafana/pull/1491))
  - `generate_deeplink` and `get_panel_image` convert RFC3339, date-only and naive times to epoch milliseconds, so links and renders no longer open at 1970 ([#1501](https://github.com/grafana/mcp-grafana/pull/1501), [#1546](https://github.com/grafana/mcp-grafana/pull/1546))
  - `query_elasticsearch` and the Quickwit tool say numeric timestamps are Unix milliseconds ([#1539](https://github.com/grafana/mcp-grafana/pull/1539))
- `list_prometheus_metric_metadata` applies `limitPerMetric` ([#1496](https://github.com/grafana/mcp-grafana/pull/1496))
- The Prometheus guardrail treats duration-expression ranges like `x[30d + 30d]` as unparseable instead of letting them past the range cap ([#1507](https://github.com/grafana/mcp-grafana/pull/1507))
- `list_dashboard_versions` describes `start` as an offset ([#1467](https://github.com/grafana/mcp-grafana/pull/1467))

### Changed

- Tool descriptions and annotations match what the tools do. **Breaking:** `alerting_rules_write` and `alerting_silences_write` accept only create, update and delete; list and get are on the read tools registered alongside them. `create_datasource` no longer requires `name`, and `create_datasource`, `update_datasource` and `create_snapshot` set `openWorldHint` ([#1511](https://github.com/grafana/mcp-grafana/pull/1511))
- Template variables in dashboard tools go through one interpolator ([#1465](https://github.com/grafana/mcp-grafana/pull/1465))

### Security

- `--loki-enforced-matchers` applies to every `/api/ds/query` request that reaches a Loki datasource, whichever tool builds it, and `query_prometheus` rejects Loki and VictoriaLogs datasources. In v2.2.0, a LogQL metric query through `query_prometheus` could return streams outside the enforced matchers ([#1182](https://github.com/grafana/mcp-grafana/pull/1182))
- Update the Alpine and Go base image digests in the Docker images ([#1505](https://github.com/grafana/mcp-grafana/pull/1505))

## [2.2.0] - 2026-11-02

### Added

- CloudWatch Logs Insights tools in the opt-in `cloudwatch` category: `list_cloudwatch_log_groups`, `list_cloudwatch_log_group_fields` and `query_cloudwatch_logs`. Queries run through `/api/ds/query` with a server-side row limit (default 100, max 1000), support cross-account log groups by ARN, and are stopped if the tool gives up waiting ([#1404](https://github.com/grafana/mcp-grafana/pull/1404))
- Datasources are exposed as MCP resources at `grafana://datasources/{uid}`, listed per caller with their own credentials, so clients with a resource picker (such as `@` in Claude Code) can attach a datasource to a conversation directly. They are registered with the datasource tools and turned off with them ([#1459](https://github.com/grafana/mcp-grafana/pull/1459))
- `render_grafana_app` displays the result of an enabled query tool (`query_prometheus` or `get_tempo_trace`) in the interactive Grafana App in MCP hosts that support MCP Apps. **Breaking:** `query_prometheus` and `get_tempo_trace` no longer open an App themselves, so intermediate queries don't render charts while the agent is still gathering data. Their text and structured output is unchanged ([#1401](https://github.com/grafana/mcp-grafana/pull/1401))
- `search_dashboards` hits carry a `folderPath` (for example `Ops/Production/Services`), and a new optional `folderPath` input restricts results to a folder and all of its subfolders ([#1450](https://github.com/grafana/mcp-grafana/pull/1450))
- An opt-in Prometheus query guardrail for `query_prometheus`, `query_prometheus_histogram` and Prometheus panels in `run_panel_query`. `--prometheus-guardrail-mode=shadow|enforce` checks each query's effective time range (`--prometheus-guardrail-max-range`, default `192h`) and points per series (`--prometheus-guardrail-max-points`, default `11000`) before it reaches the datasource, and in enforce mode rejects it with rewrite guidance ([#1453](https://github.com/grafana/mcp-grafana/pull/1453))
- The Loki cost guardrail is built on the new standalone `github.com/grafana/mcp-grafana/lokiguard` module, so other callers can share one implementation. It now also guards `query_loki_patterns`, adds `--loki-guardrail-on-estimate-failure=allow|block` to reject queries whose cost can't be assessed, and records an `mcp.loki_guardrail.estimated_bytes` histogram ([#1355](https://github.com/grafana/mcp-grafana/pull/1355), [#1374](https://github.com/grafana/mcp-grafana/pull/1374))
- BigQuery support in `query_sql`, `list_sql_databases`, `list_sql_tables` and `describe_sql_table`, without querying `INFORMATION_SCHEMA`, so metadata lookups don't incur billable usage ([#1417](https://github.com/grafana/mcp-grafana/pull/1417))
- `run_panel_query` runs Infinity panels that use a backend parser ([#1345](https://github.com/grafana/mcp-grafana/pull/1345)) and Neo4j panels on the `kniepdennis-neo4j-datasource` plugin ([#1391](https://github.com/grafana/mcp-grafana/pull/1391))
- `get_tempo_trace` accepts optional `start` and `end` bounds, so Tempo doesn't have to scan every block for the trace ([#1437](https://github.com/grafana/mcp-grafana/pull/1437))
- `--sse-keepalive` pings SSE clients at the given interval, so an idle reverse proxy or load balancer doesn't close the event stream and end the session. Off by default ([#1389](https://github.com/grafana/mcp-grafana/pull/1389))

### Fixed

- `run_panel_query` and dashboard inspection handle many more real-world dashboards:
  - Panels using the `default` datasource, legacy string datasource references (`"Prometheus"`, `"$ds"`) or no reference at all are resolved ([#1406](https://github.com/grafana/mcp-grafana/pull/1406), [#1442](https://github.com/grafana/mcp-grafana/pull/1442))
  - Interval variables set to `auto` are computed like Grafana, instead of sending an invalid placeholder ([#1457](https://github.com/grafana/mcp-grafana/pull/1457))
  - Multi-value variables are formatted with the datasource's default, for example `(api|web)` for Prometheus and `'east','west'` for SQL, instead of sending only the first value ([#1441](https://github.com/grafana/mcp-grafana/pull/1441))
  - `$__auto` is substituted, and Loki range queries send it as the step, so `count_over_time(...[$__auto])` windows no longer overlap ([#1406](https://github.com/grafana/mcp-grafana/pull/1406), [#1432](https://github.com/grafana/mcp-grafana/pull/1432))
  - `$__range` and `$__interval` keep their seconds (`1m30s`, not `1m`), and `$__rate_interval_ms` is substituted ([#1419](https://github.com/grafana/mcp-grafana/pull/1419), [#1433](https://github.com/grafana/mcp-grafana/pull/1433))
  - Inspection shares execution's variable and macro handling, so `processedQuery` matches the query that runs; it accepts optional `start`/`end` and warns when a referenced variable is set to All. In `query_sql`, `${x:sqlstring}` now quotes and escapes the value ([#1373](https://github.com/grafana/mcp-grafana/pull/1373), [#1375](https://github.com/grafana/mcp-grafana/pull/1375))
  - A target pointing at a different datasource UID no longer inherits the panel's datasource type ([#1440](https://github.com/grafana/mcp-grafana/pull/1440))
- `search_tempo_traces` no longer returns every span twice, accepts `limit` (default 20) and `spss`, and notes when a search returned partial results ([#1407](https://github.com/grafana/mcp-grafana/pull/1407))
- The row limit appended to SQL queries is no longer swallowed by a trailing line comment, and ClickHouse queries get it before a top-level `SETTINGS` clause ([#1424](https://github.com/grafana/mcp-grafana/pull/1424), [#1418](https://github.com/grafana/mcp-grafana/pull/1418))
- `--enable-write-tools` keeps individual alerting write tools (`alerting_rules_write`, `alerting_routing_write`, `alerting_silences_write`) registered under `--disable-write` ([#1421](https://github.com/grafana/mcp-grafana/pull/1421))
- Datasource-managed alert rules from `alerting_rules_read` include their `namespace` and `last_error`, and omit the empty `uid` ([#1425](https://github.com/grafana/mcp-grafana/pull/1425)). When Grafana reports an authentication failure against the ruler, the error suggests checking the datasource credentials and ruler configuration ([#1448](https://github.com/grafana/mcp-grafana/pull/1448))
- `query_loki_patterns` includes the detected `level` of each pattern ([#1422](https://github.com/grafana/mcp-grafana/pull/1422))
- `list_prometheus_label_names` and `list_prometheus_label_values` accept PromQL selector strings such as `{job="api"}` in `matches` ([#1340](https://github.com/grafana/mcp-grafana/pull/1340))
- `get_query_examples` accepts datasource plugin IDs such as `grafana-clickhouse-datasource` ([#1388](https://github.com/grafana/mcp-grafana/pull/1388))
- `update_incident` is annotated as destructive, so clients that ask before destructive tools ask before it changes an incident ([#1427](https://github.com/grafana/mcp-grafana/pull/1427))
- With `--tls-*` flags or a SOCKS5 proxy, connections to Grafana are reused across tool calls instead of doing a new TLS handshake every call. Rotated certificate files are still picked up without a restart ([#1455](https://github.com/grafana/mcp-grafana/pull/1455))
- OnCall requests use the configured TLS settings, extra headers, SOCKS5 proxy and redirect guard ([#1393](https://github.com/grafana/mcp-grafana/pull/1393)), and Prometheus requests use a configured `BaseTransport` ([#1370](https://github.com/grafana/mcp-grafana/pull/1370))
- Over the HTTP transports, `initialize` and `tools/list` no longer call Grafana, so they work and stay quiet when Grafana is unreachable ([#1392](https://github.com/grafana/mcp-grafana/pull/1392))

### Changed

- Datasource queries go through Grafana's `/api/ds/query` endpoint instead of the datasource proxy, so they get the same query service handling as dashboard and Explore queries. This covers Prometheus ([#1409](https://github.com/grafana/mcp-grafana/pull/1409)), Loki ([#1410](https://github.com/grafana/mcp-grafana/pull/1410)), Quickwit ([#1411](https://github.com/grafana/mcp-grafana/pull/1411)), Graphite ([#1412](https://github.com/grafana/mcp-grafana/pull/1412)), Pyroscope ([#1413](https://github.com/grafana/mcp-grafana/pull/1413)), VictoriaLogs ([#1414](https://github.com/grafana/mcp-grafana/pull/1414)), Elasticsearch ([#1415](https://github.com/grafana/mcp-grafana/pull/1415)) and Tempo ([#1416](https://github.com/grafana/mcp-grafana/pull/1416)). Label, metadata and other discovery calls are unchanged. **Breaking:**
  - Grafana before 9.0 is no longer supported for these queries, and a token without permission to query a datasource gets Grafana's error instead of being routed around the query service
  - Query errors carry Grafana's message
  - `search_tempo_traces` (on Grafana 12.3 and later) and `get_tempo_trace` return a new output shape with millisecond times; search no longer returns job counts, `serviceStats` or the partial-results note
  - `query_pyroscope` metrics for cumulative profile types are rates (for example cores instead of CPU nanoseconds per step), with a new `unit` field, and the step is at least the datasource's `minStep`
  - `query_graphite` rejects Graphite absolute time formats other than Unix seconds, `YYYYMMDD` and RFC3339, and `tags.name` is the series target
  - Native histograms from `query_prometheus_histogram` no longer include their sum
  - A few cases still use the proxy, such as Tempo search before Grafana 12.3, Pyroscope DOT output, older Elasticsearch plugins and Quickwit Query DSL ([#1444](https://github.com/grafana/mcp-grafana/issues/1444))

### Security

- Bump `github.com/andybalholm/brotli` to v1.2.7 (CVE-2026-111497) ([#1420](https://github.com/grafana/mcp-grafana/pull/1420))
- Bump the Go toolchain to 1.26.10 and the release builder images to Go 1.27.3 for `crypto/x509` fixes ([#1376](https://github.com/grafana/mcp-grafana/pull/1376))

## [2.1.1] - 2026-10-20

### Fixed

- Classic (v1) dashboards are read and patched as v1 again on Grafana versions whose v1→v2 conversion adds a default grid layout preference, such as Grafana Cloud 13.3. Since v2.1.0, `get_dashboard_by_uid` reported every such dashboard as v2, so `update_dashboard` patches with `$.panels[...]` paths failed, and retrying with v2 paths migrated the dashboard to v2 ([#1369](https://github.com/grafana/mcp-grafana/pull/1369))

## [2.1.0] - 2026-10-20

### Added

- `alerting_rules_write` and `alerting_routing_write` can create Mimir/Cortex or Loki ruler alert rules and Mimir/Cortex Alertmanager receivers with `managed_by: "datasource"`. Grafana-managed creation stays the default. The target datasource comes from `datasource_uid` or, when exactly one compatible datasource exists, is selected automatically; existing rules in the group and the rest of the Alertmanager configuration are preserved ([#1342](https://github.com/grafana/mcp-grafana/pull/1342))
- `query_prometheus` renders its results as an interactive chart (time series, heatmap, bars, stat or table, chosen from the response shape) in MCP hosts that support MCP Apps. The text output is unchanged ([#1309](https://github.com/grafana/mcp-grafana/pull/1309))
- Every tool declares the Grafana RBAC actions it needs in its `_meta` (`grafana.com/requiredPermissions`), and the README's permissions column is generated from those declarations, adding 20 missing tools and correcting stale entries ([#1306](https://github.com/grafana/mcp-grafana/pull/1306))

### Fixed

- `update_dashboard` detects v2 dashboards that Grafana still reports as stored at v1, instead of saving them as v1 and silently dropping auto grid, tabs and conditional rendering ([#1357](https://github.com/grafana/mcp-grafana/pull/1357))
- `query_sql` and `run_panel_query` replace `$__from`, `$__to` and `$__interval` only as whole tokens, so plugin macros such as ClickHouse's `$__fromTime`, `$__toTime` and `$__interval_s` (and tokens like `$__to_date` in other dialects) are no longer corrupted ([#1346](https://github.com/grafana/mcp-grafana/pull/1346))
- `query_prometheus` returns `endTime is required` or `startTime must be provided when queryType is 'range'` instead of a PromQL parser error when those times are missing ([#1347](https://github.com/grafana/mcp-grafana/pull/1347))
- `--enable-write-tools=generate_deeplink` now works with `--disable-write`, so `shorten=true` returns a short link ([#1337](https://github.com/grafana/mcp-grafana/pull/1337))
- `get_panel_image` uses separate default sizes for panels (1000x750), dashboards (1200x900) and Explore (1000x1000) at scale 1, clamps scale to 1-3, and caps each rendered dimension at 3000 pixels ([#1323](https://github.com/grafana/mcp-grafana/pull/1323))
- Listing datasource-managed (Prometheus, Mimir, Loki) alert rules pages through results and stops once enough matches are found, with a 10 MiB per-page and 30s overall bound, instead of decoding every rule at once ([#1335](https://github.com/grafana/mcp-grafana/pull/1335))
- Several tool bugs ([#1313](https://github.com/grafana/mcp-grafana/pull/1313)):
  - `create_annotation` converts Graphite `when` from milliseconds to seconds
  - `update_dashboard` returns the saved title instead of `null`
  - Pyroscope label tools return `[]` instead of `null`
  - `get_tempo_trace` returns a not-found error for unknown trace IDs instead of `{}`
  - Incident results no longer include empty placeholder assignments
  - `install_plugin` only suggests creating a datasource for datasource plugins
- Generic empty-result hints for Prometheus and Loki are shorter, using fewer tokens per empty response ([#1336](https://github.com/grafana/mcp-grafana/pull/1336))
- The MCP apps no longer ship duplicate `woff` fonts, shrinking the trace viewer by about 19% ([#1312](https://github.com/grafana/mcp-grafana/pull/1312))
- Docker images report their real version from `--version` ([#1315](https://github.com/grafana/mcp-grafana/pull/1315))

### Changed

- **Breaking:** `list_users_by_org` is paginated, with new `query`, `limit` (default 100, max 1000) and `page` inputs, and returns `{totalCount, page, perPage, orgUsers}` instead of an array of users. Agents pick up the new shape from the tool description and need no changes; only code that parses the tool output directly must read `orgUsers` ([#1313](https://github.com/grafana/mcp-grafana/pull/1313))
- `generate_deeplink` with `shorten: true` returns an error containing the full link when a short URL cannot be created, instead of silently returning the long URL ([#1313](https://github.com/grafana/mcp-grafana/pull/1313))
- `grafana_api_request` times out after the Grafana client timeout (10s by default; raise it with `--grafana-timeout`). `get_panel_image` render timeouts default to 60s and are capped at 120s. The client cache is bounded to 1000 entries per client type ([#1315](https://github.com/grafana/mcp-grafana/pull/1315))
- Prometheus query and metadata responses larger than 10 MiB fail with an error asking you to narrow the query, instead of being read without limit ([#1331](https://github.com/grafana/mcp-grafana/pull/1331))

### Security

- Bump the Go toolchain to 1.26.9, `golang.org/x/net` to v0.60.0 and the builder images to Go 1.27.2 for CVEs ([#1333](https://github.com/grafana/mcp-grafana/pull/1333))
- Bump vite in the bundled UI apps to remediate a `source-map-js` CVE ([#1332](https://github.com/grafana/mcp-grafana/pull/1332))
- Releases are signed with keyless cosign: the binaries checksums file, the `.mcpb` bundle and the Docker images, each with SPDX SBOMs ([#1314](https://github.com/grafana/mcp-grafana/pull/1314))

## [2.0.2] - 2026-10-07

### Added

- `get_panel_image` can render an ad-hoc Explore view as a PNG via a new `explore` input (datasource UID and queries), without saving a dashboard first; requires Grafana 10.2+ ([#1298](https://github.com/grafana/mcp-grafana/pull/1298))
- `update_dashboard` returns an absolute dashboard deeplink in its `url` field, using Grafana's public URL when available ([#1300](https://github.com/grafana/mcp-grafana/pull/1300))

### Fixed

- `query_cloudwatch` accepts percentile statistics such as `p95` and `p99.9`; `statistic` was previously restricted to an enum of basic statistics ([#1299](https://github.com/grafana/mcp-grafana/pull/1299))
- Tool and parameter descriptions no longer contain model directives or references to other tools, to meet connector directory requirements ([#1304](https://github.com/grafana/mcp-grafana/pull/1304))

## [2.0.1] - 2026-10-06

### Added

- `update_dashboard` now steers models towards schema v2 for new dashboards, keeps existing dashboards in their stored schema, and includes minimal v2 examples (grid and tabs layouts) in its description ([#1294](https://github.com/grafana/mcp-grafana/pull/1294))

### Fixed

- `update_dashboard` no longer silently overwrites a v2 dashboard with a v1 `panels[]` body, which dropped its v2 structure such as tabs; it now returns an error suggesting patches or a v2 body. New v2 dashboards are created at the most stable v2 API version Grafana serves instead of a hardcoded `v2beta1` ([#1275](https://github.com/grafana/mcp-grafana/pull/1275))
- `run_panel_query` works on schema v2 dashboards instead of failing with `dashboard has no panels` ([#1287](https://github.com/grafana/mcp-grafana/pull/1287))
- Datasource requests no longer treat an HTML page returned by the fallback `/resources` route (such as Loki's web UI) as success, which caused `invalid character '<'` errors that persisted until restart ([#1295](https://github.com/grafana/mcp-grafana/pull/1295))
- Tool descriptions no longer show a literal `\,` in place of every comma ([#1296](https://github.com/grafana/mcp-grafana/pull/1296))
- The trace and panel viewer MCP apps declare `data:` resources in their CSP, so hosts like MCP Inspector no longer block their embedded fonts and images ([#1284](https://github.com/grafana/mcp-grafana/pull/1284))

## [2.0.0] - 2026-09-29

2.0 moves the server from `mark3labs/mcp-go` to the official [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk). The major version bump is for the Go library: the SDK's types are part of this module's exported API.

For most people running the server there is nothing to change. You are only affected if you:

- import `mcp-grafana` as a Go library (new module path and SDK types)
- use the Sift tools, which have been removed
- call `alerting_manage_rules` or `alerting_manage_silences` directly, rather than letting your client discover tools
- use the SSE transport with per-request headers (Grafana URL, credentials, org ID or forwarded headers); switch to streamable HTTP

### Changed

- **Breaking:** The server now uses the official [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk) instead of `mark3labs/mcp-go` ([#1180](https://github.com/grafana/mcp-grafana/pull/1180)). Over SSE, per-request headers no longer reach tool calls, so per-call Grafana URL overrides, credentials, org ID and forwarded headers only work over streamable HTTP. `--session-idle-timeout-minutes` is still accepted but ignored
- **Breaking:** The Go module path is now `github.com/grafana/mcp-grafana/v2`; importers must update their import paths ([#1232](https://github.com/grafana/mcp-grafana/pull/1232))
- **Breaking:** The alerting tools are split into read and write tools, so read-only credentials and `--disable-write` keep read access: `alerting_manage_rules` becomes `alerting_rules_read` and `alerting_rules_write`, and `alerting_manage_silences` becomes `alerting_silences_read` and `alerting_silences_write` ([#1233](https://github.com/grafana/mcp-grafana/pull/1233))
- Anonymous usage statistics reporting is now enabled by default. Opt out with `--usage-stats=disabled`, `GRAFANA_USAGE_STATS=disabled` or `DO_NOT_TRACK=1` ([#1197](https://github.com/grafana/mcp-grafana/pull/1197))

### Added

- `alerting_routing_write` creates Grafana-managed contact points ([#1245](https://github.com/grafana/mcp-grafana/pull/1245))

### Removed

- **Breaking:** The deprecated Sift tools and the `sift` tool category ([#1191](https://github.com/grafana/mcp-grafana/pull/1191))

### Fixed

- Browser clients on an allowed CORS origin can send the `X-Grafana-URL`, `X-Grafana-Service-Account-Token`, `X-Grafana-API-Key` and `X-Grafana-Org-Id` headers, and CORS responses now set `Vary: Origin`
- Tool parameters that accept any value now declare an explicit type list in their JSON schema, so MCP clients no longer warn that the schema has no validation keywords ([#1231](https://github.com/grafana/mcp-grafana/pull/1231))
- Observability providers shut down in parallel, so one slow exporter no longer makes the others time out on shutdown ([#1230](https://github.com/grafana/mcp-grafana/pull/1230))

## [1.6.3] - 2026-09-30

### Fixed

- Prometheus errors other than 400/422 (for example 500s or proxy errors) now include the response body, so failures explain what went wrong instead of only showing the status code ([#1270](https://github.com/grafana/mcp-grafana/pull/1270))
- Docker images now report the correct release version instead of a build-info fallback ([#1269](https://github.com/grafana/mcp-grafana/pull/1269))

### Security

- Outbound Grafana clients now refuse redirects to a different scheme, host, or port, so Grafana credentials are never forwarded to a redirect target. Use `--allow-cross-origin-redirects` (or `GRAFANA_ALLOW_CROSS_ORIGIN_REDIRECTS=true`) to restore the previous behaviour ([#1268](https://github.com/grafana/mcp-grafana/pull/1268))

## [1.6.2] - 2026-09-29

This is the last 1.x release; the next release will be 2.0.

### Fixed

- Loki log queries now return lines in time order across streams and no longer drop a line at the limit boundary when results span multiple streams ([#1259](https://github.com/grafana/mcp-grafana/pull/1259))
- Loki and VictoriaLogs query time bounds keep sub-second (up to nanosecond) precision, so narrow windows return results and callers can page by exact log timestamps ([#1260](https://github.com/grafana/mcp-grafana/pull/1260))
- A configured Grafana URL with a trailing slash no longer produces double-slashed request paths when fetching frontend settings ([#1258](https://github.com/grafana/mcp-grafana/pull/1258))
- PyPI wheels now compress the bundled binary, shrinking each wheel from about 55MB to about 17MB ([#1257](https://github.com/grafana/mcp-grafana/pull/1257))

## [1.6.1] - 2026-09-27

### Fixed

- The stdio server no longer stops answering requests once a client opens a `subscriptions/listen` stream on protocol `2026-07-28`, which made `tools/list` time out in clients such as Claude Code and GitHub Copilot CLI ([#1236](https://github.com/grafana/mcp-grafana/pull/1236))
- Blank optional fields in the Claude Desktop extension (MCPB) no longer pass literal `${user_config.*}` placeholders as credentials, so username/password auth works when the service account token field is left empty ([#1249](https://github.com/grafana/mcp-grafana/pull/1249))

## [1.6.0] - 2026-09-25

### Added

- Opt-in per-request Grafana URL selection, with an optional allowlist of permitted URLs and a request-scoped token ([#1242](https://github.com/grafana/mcp-grafana/pull/1242))
- Opt-in `cloudlogging` tool category for the Google Cloud Logging datasource: `query_cloud_logging` runs Cloud Logging queries, and `list_cloud_logging_projects`, `list_cloud_logging_buckets` and `list_cloud_logging_views` discover what it can read ([#1228](https://github.com/grafana/mcp-grafana/pull/1228))
- Tempo TraceQL metrics tools now describe the query grammar with a worked example and return correction hints for common PromQL-style mistakes, so agents can fix rejected queries ([#1207](https://github.com/grafana/mcp-grafana/pull/1207))

### Fixed

- `list_prometheus_metric_names` now pushes regex filtering and a result limit to the datasource instead of downloading every metric name, avoiding large memory spikes on datasources with many metrics. `page * limit` must now not exceed 10000 ([#1217](https://github.com/grafana/mcp-grafana/pull/1217))
- `--base-path` now applies to the streamable HTTP endpoint and works for SSE with or without a trailing slash; `/healthz` and `/metrics` stay at the server root, and invalid or conflicting paths are rejected at startup ([#1033](https://github.com/grafana/mcp-grafana/pull/1033))
- `query_loki_logs`, `query_loki_stats` and `query_loki_patterns` return `logql is required` for an empty query instead of a Loki parse error. VictoriaLogs stats queries now need an explicit selector (`*` still works) ([#1238](https://github.com/grafana/mcp-grafana/pull/1238))
- `get_panel_image` now returns the deeplink as structured content, so the panel viewer shows "Open in Grafana" in Claude ([#1240](https://github.com/grafana/mcp-grafana/pull/1240))

## [1.5.1] - 2026-09-17

### Fixed

- `shorten_url` no longer doubles the Grafana sub-path prefix when generating short links on instances served under a sub-path ([#1205](https://github.com/grafana/mcp-grafana/pull/1205))
- `get_annotation_tags` now accepts `limit` as a number instead of a string, fixing type-mismatch errors from LLM callers ([#1204](https://github.com/grafana/mcp-grafana/pull/1204))
- Datasource TLS schema fields no longer include PEM placeholder strings that could confuse LLMs into sending literal placeholder text ([#1200](https://github.com/grafana/mcp-grafana/pull/1200))

## [1.5.0] - 2026-09-17

### Added

- Anonymous usage statistics reporting with per-process event unit, configurable via `--usage-stats` / `GRAFANA_USAGE_STATS` (modes: `enabled`, `disabled`, `log`; default disabled). Supports `DO_NOT_TRACK=1`, reports tool call counts and server configuration with no PII, and flushes on a 4-hour interval and at shutdown ([#1188](https://github.com/grafana/mcp-grafana/pull/1188))
- `UserAgent` field on `GrafanaConfig` for identifying API callers in outbound Grafana requests ([#1187](https://github.com/grafana/mcp-grafana/pull/1187))

### Fixed

- `query_loki_logs` now preserves structured metadata when using the compact output format ([#1196](https://github.com/grafana/mcp-grafana/pull/1196))

### Changed

- Tempo tools now use direct HTTP calls to the Tempo API instead of proxying through an MCP layer, improving reliability and reducing overhead ([#1194](https://github.com/grafana/mcp-grafana/pull/1194))

## [1.4.2] - 2026-09-14

### Added

- Optional `version` parameter on `get_dashboard_by_uid` to retrieve a specific saved version of a dashboard. New `list_dashboard_versions` tool returns version metadata (version number, author, timestamp, message) ([#1158](https://github.com/grafana/mcp-grafana/pull/1158))

### Fixed

- Removed unconditional `tools/list` response field injection (`resultType`, `cacheScope`, `ttlMs`) that broke legacy MCP clients which validate against the base protocol schema ([#1179](https://github.com/grafana/mcp-grafana/pull/1179))

## [1.4.1] - 2026-09-11

### Added

- `labelSelector` parameter on the Sift tools (`find_error_pattern_logs`, `find_slow_requests`), accepting PromQL/LogQL stream selector syntax so investigations can be scoped with regex and negative matchers (e.g. `{namespace=~"prod.*", cluster="us-east-1"}`) rather than exact label equality only. **Breaking:** this replaces the previous required `labels` map parameter on those tools ([#1165](https://github.com/grafana/mcp-grafana/pull/1165))

### Fixed

- `run_panel_query` now routes on the datasource's real type rather than the type recorded in the dashboard panel, so `--loki-enforced-matchers` can no longer be bypassed by a panel that mislabels a Loki datasource ([#1169](https://github.com/grafana/mcp-grafana/pull/1169))
- The default-organisation warning is no longer logged at startup when dynamic multi-org support is enabled, where a default org is expected to be absent ([#1167](https://github.com/grafana/mcp-grafana/pull/1167))

## [1.4.0] - 2026-09-10

### Added

- Unified SQL datasource tools (`query_athena`, `query_clickhouse`, `query_snowflake`, `query_mssql`, `query_postgresql`) into a shared dialect system, reducing duplication and making it easier to add new SQL datasources ([#1126](https://github.com/grafana/mcp-grafana/pull/1126))
- `--enable-write-tools` flag to selectively re-enable specific tools under `--disable-write`, so operators can allow individual write tools (e.g. Sift investigation tools) without enabling all writes. `--enable-query` is now shorthand for naming the raw-SQL query tools in this list ([#1157](https://github.com/grafana/mcp-grafana/pull/1157))
- Optional `folderUid`, `tag`, and `starred` filters on `search_dashboards`, forwarded to Grafana `/api/search`. Empty-query searches now always restrict results to dashboards (`type=dash-db`) ([#1154](https://github.com/grafana/mcp-grafana/pull/1154))
- Optional `matcher` parameter on `list_loki_label_names` and `list_loki_label_values` to narrow label discovery to a subset of streams (a LogQL stream selector on Loki, LogsQL on VictoriaLogs) ([#1135](https://github.com/grafana/mcp-grafana/pull/1135))
- `delete_annotation` tool (write-gated) to permanently delete a Grafana annotation by ID, completing the annotation CRUD surface ([#1134](https://github.com/grafana/mcp-grafana/pull/1134))
- `list_cloudwatch_dimension_values` tool to list the values available for a CloudWatch dimension key, rather than requiring an LLM to guess them ([#1141](https://github.com/grafana/mcp-grafana/pull/1141))
- `--loki-enforced-matchers`: operator-configured LogQL label matchers AND-ed into every native-Loki query (logs, stats, patterns, and label enumeration) to restrict which streams the server can read. Fails closed on unparseable queries and refuses VictoriaLogs datasources while set. Pair with `--disable-api` so the raw datasource proxy cannot bypass it. A companion `--loki-label-enumeration-fallback` controls label-enumeration behaviour under purely-negative matchers ([#978](https://github.com/grafana/mcp-grafana/pull/978))
- `--instructions-append` flag to append operator-supplied text to the server instructions returned to MCP clients on initialize, so every connecting agent sees it ([#978](https://github.com/grafana/mcp-grafana/pull/978))
- Separate `/healthz` listener with its own port, so health checks and Prometheus metrics are served independently of the MCP transport ([#1137](https://github.com/grafana/mcp-grafana/pull/1137))

### Fixed

- `alerting_manage_rules` list operation now applies `search_rule_name` filtering client-side when listing datasource-provisioned rules, which the Grafana ruler API does not filter server-side ([#1161](https://github.com/grafana/mcp-grafana/pull/1161))
- `tools/list` response now includes `resultType`, `cacheScope`, and `ttlMs` fields for all protocol versions, fixing a `ValidationError` that silently dropped all tools when mcp-grafana was used behind a Python MCP proxy (mcp >= 2.0.0, fastmcp >= 4.0.0) ([#1151](https://github.com/grafana/mcp-grafana/pull/1151))
- `get_current_oncall_users` now handles user objects (not just ID strings) in the IRM proxy API's `on_call_now` response, fixing empty results on instances using the IRM proxy ([#1150](https://github.com/grafana/mcp-grafana/pull/1150))
- `--allowed-hosts` is now honored when the request arrives via a loopback reverse proxy, so non-loopback hostnames work behind nginx/Caddy on the same machine ([#1142](https://github.com/grafana/mcp-grafana/pull/1142))
- `check_datasources_health` no longer reports a frontend-only datasource plugin (e.g. the built-in Alertmanager datasource) as unhealthy; such datasources now report `"status": "UNKNOWN"` and are counted separately in a new `unknown` field ([#1139](https://github.com/grafana/mcp-grafana/pull/1139))
- Tool calls with a type mismatch (e.g. string where number is expected) now return a structured MCP tool error instead of an opaque internal error ([#1138](https://github.com/grafana/mcp-grafana/pull/1138))
- Explore deeplinks now use the `panes` format introduced in Grafana 10.2, fixing broken Cloud Monitoring and Loki links caused by lossy migration of the legacy `left` parameter. Falls back to the legacy format for Grafana < 10.2 ([#1088](https://github.com/grafana/mcp-grafana/pull/1088))
- `query_loki_logs` no longer double-encodes timestamps in stream results ([#982](https://github.com/grafana/mcp-grafana/pull/982))

## [1.3.0] - 2026-08-28

### Added

- Optional per-call `orgId` argument, where applicable, to target a Grafana organization, opt-in via the `--dynamic-multi-org` flag; also discovers proxied datasource tools across every org the credential can access. Tools that address no organization — documentation lookups, local config generation, static query examples — do not advertise it, since selecting one could not change their answer ([#943](https://github.com/grafana/mcp-grafana/pull/943))
- `user_info` tool reporting the current identity, whether it is a Grafana admin, and the organizations the credential can access (with roles) ([#943](https://github.com/grafana/mcp-grafana/pull/943))
- Incident custom fields support for creating and updating incidents with user-defined fields ([#1131](https://github.com/grafana/mcp-grafana/pull/1131))
- Grafana documentation tools backed by `mcp-doc-server` for querying Grafana product documentation ([#1116](https://github.com/grafana/mcp-grafana/pull/1116))
- `--disable-query` flag to disable all query tools, and raw-SQL query tools (ClickHouse, Snowflake, Athena, MSSQL, PostgreSQL) are now gated behind `--disable-write` by default ([#1085](https://github.com/grafana/mcp-grafana/pull/1085))
- `grafana_api_request` now supports POST to `/api/ds/query` when query tools are enabled, allowing datasource queries through the generic API tool ([#1125](https://github.com/grafana/mcp-grafana/pull/1125))

### Fixed

- `run_panel_query` now resolves `sqlstring`-type dashboard variables correctly ([#1132](https://github.com/grafana/mcp-grafana/pull/1132))
- Dashboard tool now describes structured panel targets (e.g. CloudWatch, Elasticsearch) instead of silently dropping them ([#1130](https://github.com/grafana/mcp-grafana/pull/1130))
- Proxied tools close non-published MCP clients before signaling readiness, preventing resource leaks during tool discovery ([#1128](https://github.com/grafana/mcp-grafana/pull/1128))

### Changed

- `get_panel_image` no longer declares its own `orgId` argument, using the per-call `orgId` injected into the native tools where an organization applies instead. The argument is therefore only advertised with `--dynamic-multi-org`, and without that flag a call passing `orgId` is rejected as an unknown argument. Renders still scope the organization with `targetOrgId` rather than `orgId`, so they do not change the user's active organization, and an organization fixed by `GRAFANA_ORG_ID` or the `X-Grafana-Org-Id` header now sets `targetOrgId` too.
- `get_panel_image` returns the dashboard deeplink only when it would open in the organization the image was rendered from, which now also accounts for an organization fixed on the connection rather than passed per call. A link cannot carry an organization safely — `?orgId=N` is intercepted by Grafana's `OrgRedirect` middleware, which persists the switch onto the viewer's user record — so for any other organization the image is returned without a deeplink (and without the MCP Apps panel-viewer fallback) rather than with one that can resolve to a different dashboard of the same UID.

## [1.2.0] - 2026-08-25

### Added

- `alerting_manage_silences` tool (opt-in, read/write-gated) to list, create, and expire Grafana alert silences ([#991](https://github.com/grafana/mcp-grafana/pull/991))
- `update_incident` tool to update fields on an existing incident ([#1080](https://github.com/grafana/mcp-grafana/pull/1080))
- `update_alert_group` tool to acknowledge and resolve Grafana OnCall alert groups ([#1083](https://github.com/grafana/mcp-grafana/pull/1083))
- `get_alert_group` now returns the last alert payload for the group, so callers can inspect the triggering alert without a second lookup ([#1081](https://github.com/grafana/mcp-grafana/pull/1081))
- Agent Observability `agento11y_manage_experiments` and `agento11y_manage_test_suites` tools, in the opt-in `agento11y` category ([#1062](https://github.com/grafana/mcp-grafana/pull/1062))
- Compact output format for `query_loki_logs`, reducing token usage for large log result sets ([#990](https://github.com/grafana/mcp-grafana/pull/990))
- Opt-in Loki query cost guardrail for `query_loki_logs` (`--loki-guardrail-mode` / `GRAFANA_LOKI_GUARDRAIL_MODE`, `off` by default, with `shadow` and `enforce` modes). Because Loki query cost is bytes *scanned* — determined only by the stream selector and time range, not line filters — the guardrail requires a selective stream selector, caps the time range (`--loki-guardrail-max-range`, default 24h), and pre-checks Loki's `index/stats` byte estimate against a budget (`--loki-guardrail-max-bytes`, default 100GiB). Blocked queries return an MCP tool error with rewrite guidance; unparseable queries fail open ([#1031](https://github.com/grafana/mcp-grafana/pull/1031))
- OpenTelemetry counters recording Loki cost-guardrail decisions (allowed, blocked, failed-open), so operators can observe the guardrail's impact ([#1095](https://github.com/grafana/mcp-grafana/pull/1095))
- `run_panel_query` now supports PostgreSQL ([#1112](https://github.com/grafana/mcp-grafana/pull/1112)) and MSSQL ([#1042](https://github.com/grafana/mcp-grafana/pull/1042)) datasources
- Datasource resolution falls back to `/api/frontend/settings` when the datasource metadata API is forbidden, so tools keep working on instances that restrict it ([#1015](https://github.com/grafana/mcp-grafana/pull/1015))
- `GrafanaVersion(ctx)` exposes the targeted Grafana version to tools, so they can gate behaviour on it instead of inferring capability from API versions ([#1091](https://github.com/grafana/mcp-grafana/pull/1091))
- Optional `orgId` parameter on `get_panel_image` to render a panel for a specific organisation ([#903](https://github.com/grafana/mcp-grafana/pull/903))
- `list_datasources` now supports filtering by name ([#973](https://github.com/grafana/mcp-grafana/pull/973))
- `--server-name` flag (and `GRAFANA_MCP_SERVER_NAME` env var) to set a custom MCP server name in the handshake and OTel `service.name`, so operators can distinguish multiple instances ([#1011](https://github.com/grafana/mcp-grafana/pull/1011))
- Scoped SOCKS5 egress proxy via `GRAFANA_SOCKS5_PROXY`, routing outbound Grafana traffic through a SOCKS5 proxy ([#1119](https://github.com/grafana/mcp-grafana/pull/1119))
- An MCP Bundle (`.mcpb`) for Claude Desktop is now built and attached on release ([#1077](https://github.com/grafana/mcp-grafana/pull/1077))

### Changed

- Bumped `mcp-go` from v0.55.0 to v0.58.0, picking up fixes for tool-filter scans on the `tools/call` hot path, raw JSON preservation for tool arguments and `structuredContent`, schema tags on nested fields, multi-line SSE `data` fields, and HEAD requests returning 200. This also inherits mcp-go's new default-on DNS rebinding protection, which returns 403 when a request arrives over a loopback connection with a non-loopback `Host` header — a second check underneath `DNSRebindingProtectionMiddleware` that `--allowed-hosts` cannot loosen. Default deployments are unaffected, since `DefaultAllowedHosts` already restricts `Host` to loopback variants; operators who widen `--allowed-hosts` while a same-host reverse proxy forwards over loopback preserving a non-localhost `Host` should configure the proxy to rewrite `Host` to localhost ([#1097](https://github.com/grafana/mcp-grafana/pull/1097))
- `tools.Stats.Bytes` is now `int64` (was `int`) so index/stats byte counts cannot overflow on 32-bit platforms; Go API consumers of the exported struct may need a cast ([#1031](https://github.com/grafana/mcp-grafana/pull/1031))
- `/api/frontend/settings` is now fetched once per Grafana instance instead of up to three times. The public URL, the Grafana version and the dashboard namespace previously each fetched that endpoint behind a cache of their own, even though a single response carries all three fields. `mcpgrafana.GrafanaClient` gains a `Version` field populated by the same request that populates `PublicURL`, and `mcpgrafana.GrafanaVersion` prefers it, so a tool holding a client reads the version with no HTTP request at all — previously it cost a blocking round trip on a detached context the caller could not cancel. The namespace keeps a separate org-keyed cache, because Grafana computes it for the requesting org and a URL-keyed entry would serve one org another org's namespace. Failed fetches are still retried rather than cached, but a *successful* fetch that simply omits `buildInfo` is now cached instead of being refetched on every call ([#1115](https://github.com/grafana/mcp-grafana/pull/1115))

### Fixed

- Closed two gaps in the `GRAFANA_SOCKS5_PROXY` egress guarantee. The `install_plugin` and `search_plugin_information` tools reached the grafana.com plugin catalog via `http.DefaultClient`, bypassing the configured SOCKS5 proxy entirely; these requests now route through the proxy (carrying no Grafana credentials or forwarded headers) and fail closed when it is misconfigured. `NewGrafanaClient` now installs a fail-closed transport instead of panicking when the proxy cannot be applied, matching the OnCall and incident paths, and the per-call fail-closed logic is centralised in one helper ([#1121](https://github.com/grafana/mcp-grafana/pull/1121))
- `observability.ToolMetricDimensions` now bounds the `mcp.tool.phase` metric label against the `toolMetricDims` allowlist, like `mcp.tool.operation` and `mcp.tool.resource_type`. Phase is read from a tool result's `_meta`, and results proxied from an MCP-enabled datasource come from a remote server rather than from this repo, so the label was unbounded-cardinality in the general case. A tool that does not opt into `phases` now contributes no phase, and an opted-in tool reporting an unexpected value reports `other`. Behaviour is unchanged for every in-tree tool: `create_datasource` is the only producer, with `schema` and `created` ([#1094](https://github.com/grafana/mcp-grafana/issues/1094))
- Distributed traces are no longer broken over the HTTP transports: the server now installs a global OTel `TextMapPropagator` (via `autoprop`, honouring `OTEL_PROPAGATORS`, default `tracecontext,baggage`), so an inbound `traceparent` continues the caller's trace and outbound Grafana API requests carry one of their own. Previously every hop started a disconnected trace. Trace context forwarded via `GRAFANA_FORWARD_HEADERS` no longer overrides the propagated value, which would have cut mcp-grafana out of the middle of the trace ([#1084](https://github.com/grafana/mcp-grafana/issues/1084))
- Grafana-managed alert rule UIDs are recovered from the internal `__alert_rule_uid__` / `__alert_rule_namespace_uid__` labels when older Grafana responses omit the top-level UID fields; those internal labels are stripped from the returned summary so they don't surface as user labels ([#968](https://github.com/grafana/mcp-grafana/pull/968))
- Alert rule matchers are now encoded in the JSON shape Grafana expects, fixing rule create/update requests that Grafana previously rejected ([#1111](https://github.com/grafana/mcp-grafana/pull/1111))
- `run_panel_query` now resolves constant and textbox dashboard variables from their query field, so panels using them return correct results ([#1041](https://github.com/grafana/mcp-grafana/pull/1041))
- Datasource queries fall back to the legacy proxy on a `401`, restoring queries against datasources the metadata proxy rejects ([#1022](https://github.com/grafana/mcp-grafana/pull/1022))
- URL shortening for navigation deeplinks now sends a relative path, fixing link generation on some deployments ([#974](https://github.com/grafana/mcp-grafana/pull/974))
- `GRAFANA_URL` is normalized where it enters the process (trailing slash trimmed, missing scheme supplied), so the config, API client, and client-cache key all agree on the target. Previously a schemeless value such as `127.0.0.1:3000` could panic at startup or produce hostless requests ([#1034](https://github.com/grafana/mcp-grafana/pull/1034))
- Proxied tools auto-wire `SetToolManager` and report a clearer error when the tool manager is nil ([#1102](https://github.com/grafana/mcp-grafana/pull/1102))
- The session wait when building a proxied tool set is now bounded, so a slow or unavailable datasource can no longer hang tool discovery ([#1087](https://github.com/grafana/mcp-grafana/pull/1087))
- Transient proxied-tool discovery/connect failures are retried and connections are established in parallel, making proxied tool startup faster and more resilient ([#1071](https://github.com/grafana/mcp-grafana/pull/1071))
- The client cache and session OTel meters are now injectable, so embedders can supply their own instrumentation ([#1073](https://github.com/grafana/mcp-grafana/pull/1073))

## [1.1.0] - 2026-08-10

### Added

- Optional bearer-token caller authentication for the SSE and streamable-http transports via `--server-auth-token` / `MCP_GRAFANA_SERVER_TOKEN`. When set, callers must present `Authorization: Bearer <token>` and unauthenticated requests are rejected with `401` before any tool runs. Caller authentication is enforced only when a token is configured; when it isn't, a non-loopback bind still starts but logs a security error at startup ([#1059](https://github.com/grafana/mcp-grafana/pull/1059), [#1060](https://github.com/grafana/mcp-grafana/pull/1060))
- `ask_assistant` tool (opt-in, write-gated) for asking Grafana Assistant open-ended questions and getting a full text reply ([#1026](https://github.com/grafana/mcp-grafana/pull/1026))
- Agent Observability tool `agento11y_manage_test_suites`, in the opt-in `agento11y` category. Reads cover the test suites that offline experiments run against, one suite with its full version history, and the test cases of one version. The write operations (create and update a suite; open a draft version; publish it; upsert and delete a test case) need `grafana-agento11y-app.eval:write` and are registered only when write tools are enabled. `upsert_test_case` replaces the whole case rather than merging into it, and a published version rejects every edit, so changing a published suite means opening a new draft
- Agent Observability tool `agento11y_manage_experiments`, in the opt-in `agento11y` category. Reads cover the experiment list and filter facets, one experiment with its headline result, a per-test-case report, an experiment's trials and scores, and one trial with its scores and artifact metadata. `get_report` is trimmed to `row_limit` rows (default 50, max 500) because the route is not paginated upstream and nests every test case input, score, and artifact record. The write operations (`update` and `cancel`) need `grafana-agento11y-app.eval:write` and are registered only when write tools are enabled. Creating experiments and trials is not exposed: the plugin proxy blocks those routes
- Agent Observability tool `agento11y_manage_agents`, in the opt-in `agento11y` category. Read-only: `list` for the agent catalog, `get` for one agent version in full (system prompt, tools, models), `list_versions` for an agent's version history, and `list_version_scores` for evaluation score aggregates per version. Needs `grafana-agento11y-app.data:read` and is registered whether or not write tools are enabled ([#1036](https://github.com/grafana/mcp-grafana/pull/1036))
- Agent Observability tool `agento11y_manage_eval_collections`, in the opt-in `agento11y` category. Reads cover saved conversations, the collections that group them, and the membership in both directions. The write operations (bookmark and delete a saved conversation; create, update, and delete a collection; add and remove collection members) need `grafana-agento11y-app.eval:write` and are registered only when write tools are enabled ([#1035](https://github.com/grafana/mcp-grafana/pull/1035))
- Agent Observability eval control-plane tools `agento11y_manage_evaluators` and `agento11y_manage_eval_rules`, in the opt-in `agento11y` category. Reads cover evaluators, evaluator templates, template versions, the judge provider and model catalog, eval rules, and guards. The write operations (evaluator upsert, fork, test, and delete; rule and guard create, update, preview, and delete) need `grafana-agento11y-app.eval:write` and are registered only when write tools are enabled ([#1028](https://github.com/grafana/mcp-grafana/pull/1028))
- CLI flags to include tool arguments in OpenTelemetry spans and to configure the Grafana client request timeout ([#1023](https://github.com/grafana/mcp-grafana/pull/1023))

### Fixed

- Declare `readOnly`/`destructive`/`openWorld` hints on every tool ([#1051](https://github.com/grafana/mcp-grafana/pull/1051))
- Proxied-tools memory scaling with session count and unbounded per-session tool-store growth ([#1001](https://github.com/grafana/mcp-grafana/pull/1001))
- Restrict the Prometheus backend to known Prometheus-compatible datasource types ([#1006](https://github.com/grafana/mcp-grafana/pull/1006))
- Respect `OTEL_LOGS_EXPORTER=none` to disable OTLP log export ([#1012](https://github.com/grafana/mcp-grafana/pull/1012))
- A `GRAFANA_URL` without a scheme is normalized where it enters the process, so the API client and the client cache resolve the same instance as the rest of the server. `GRAFANA_URL=127.0.0.1:3000` used to panic at startup, and a schemeless hostname produced requests with no host while tools built from `GrafanaConfig.URL` kept working ([#1034](https://github.com/grafana/mcp-grafana/pull/1034))

### Changed

- Enrich telemetry to include more tool dimensions ([#1016](https://github.com/grafana/mcp-grafana/pull/1016))
- `query_pyroscope` now returns a per-function table (`pprof -top` style: flat/cum per fully-qualified function name) by default instead of a line-level DOT call graph. The DOT call graph remains available via `format="dot"` and no longer deletes the `other` truncation node ([#1025](https://github.com/grafana/mcp-grafana/pull/1025))

### Removed

- Support for the undocumented `X-Grafana-URL` header ([#1052](https://github.com/grafana/mcp-grafana/pull/1052))

## [1.0.0] - 2026-07-28

### Added

- Agent Observability tools: `agento11y_manage_conversations` and `agento11y_manage_generations` in a new `agento11y` category, excluded from the default tool set ([#944](https://github.com/grafana/mcp-grafana/pull/944))
- Inline panel viewer for `get_panel_image` on [MCP Apps](https://modelcontextprotocol.io/)-aware hosts, with a dashboard deeplink fallback for other hosts. The deeplink text content is tagged with `_meta.ui.kind = "deeplink"` so viewers can locate it structurally instead of by string matching ([#882](https://github.com/grafana/mcp-grafana/pull/882))

### Fixed

- Enable OTLP trace export with the signal-specific `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` environment variable, so operators can ship traces without also exporting logs; the generic `OTEL_EXPORTER_OTLP_ENDPOINT` still enables both signals ([#1004](https://github.com/grafana/mcp-grafana/pull/1004))

### Changed

- Tool calls with unknown argument keys are now rejected with an error naming the unknown keys and listing the valid ones, instead of silently ignoring them and answering from default values ([#997](https://github.com/grafana/mcp-grafana/pull/997))

## [0.17.2] - 2026-07-13

### Security

- Bind environment-configured credentials to the configured Grafana URL. A URL supplied in the `X-Grafana-URL` request header no longer causes the environment service-account token, deprecated API key, basic auth, or extra headers to be sent to a caller-specified host ([#XXX](https://github.com/grafana/mcp-grafana/pull/XXX))

## [0.17.1] - 2026-07-07

### Fixed

- Send the relative path (rather than an absolute URL) to the short-urls API when generating navigation deeplinks ([#976](https://github.com/grafana/mcp-grafana/pull/976))

### Security

- Block DNS rebinding attacks on the HTTP and SSE transports ([#957](https://github.com/grafana/mcp-grafana/pull/957))

## [0.17.0] - 2026-06-23

### Added

- Datasource management tools for creating and updating datasources via the MCP server, gated behind write tools, with schema-guided configuration that follows each datasource type's JSON schema and excludes sensitive credential fields ([#939](https://github.com/grafana/mcp-grafana/pull/939))

### Fixed

- Recognize the Athena plugin's `rawSQL` query field when extracting dashboard panel queries ([#956](https://github.com/grafana/mcp-grafana/pull/956))

## [0.16.0] - 2026-06-16

### Added

- Snapshot tools (`list_snapshots`, `get_snapshot`, `create_snapshot`, `delete_snapshot`) for managing Grafana dashboard snapshots ([#949](https://github.com/grafana/mcp-grafana/pull/949))
- Native dashboard schema v2 support in the dashboard tools ([#937](https://github.com/grafana/mcp-grafana/pull/937))
- Quickwit datasource support ([#941](https://github.com/grafana/mcp-grafana/pull/941))
- BigQuery datasource support in `run_panel_query` ([#930](https://github.com/grafana/mcp-grafana/pull/930))
- Elasticsearch and OpenSearch tools now honor the datasource-configured `timeField` ([#909](https://github.com/grafana/mcp-grafana/pull/909))
- Relative time syntax (e.g. `now-1h`) for time range parameters across tools ([#942](https://github.com/grafana/mcp-grafana/pull/942))
- `GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE` environment variable to read the service account token from a file, supporting rotated tokens ([#935](https://github.com/grafana/mcp-grafana/pull/935))
- Optional `startRfc3339`/`endRfc3339` time range parameters for `list_prometheus_metric_names` to restrict results to metrics active within a window ([#927](https://github.com/grafana/mcp-grafana/pull/927))
- `query_prometheus` now surfaces datasource `warnings` (e.g. partial responses from Thanos) in its result ([#946](https://github.com/grafana/mcp-grafana/pull/946))

### Fixed

- Elasticsearch client now refuses HTTP redirects that would drop the request body, preventing malformed queries against redirecting endpoints ([#951](https://github.com/grafana/mcp-grafana/pull/951))
- Propagate forwarded headers to downstream Loki calls by using the configured HTTP transport ([#945](https://github.com/grafana/mcp-grafana/pull/945))

## [0.15.2] - 2026-06-04

### Fixed

- Docker images are again published to `docker.io/grafana/mcp-grafana`. v0.15.0 and v0.15.1 Docker images were never published because the shared Docker Hub credential was restricted to read-only. The release workflow now publishes via Grafana's GAR-based Docker Hub mirror pipeline ([#925](https://github.com/grafana/mcp-grafana/pull/925))

## [0.15.1] - 2026-06-03

### Added

- `shorten_url` tool for creating Grafana short links from long dashboard or explore URLs ([#899](https://github.com/grafana/mcp-grafana/pull/899))
- Provisioning workflow tools: `list_provisioning_repositories` for discovering connected repositories, `validate_provisioning_file` for dry-run validation of provisioning files, and provisioning preview support in `get_panel_image` and `generate_deeplink` for rendering dashboards from PR branches before merge ([#900](https://github.com/grafana/mcp-grafana/pull/900))

### Changed

- Rendering tools now use a shared transport chain with `BaseTransport` support for consistent HTTP middleware ([#918](https://github.com/grafana/mcp-grafana/pull/918))

### Security

- Redact credentials from debug transport logs to prevent accidental exposure ([#920](https://github.com/grafana/mcp-grafana/pull/920))
- Update Go to 1.26.3 to fix CVE-2026-33810 and bump litellm dependency ([#916](https://github.com/grafana/mcp-grafana/pull/916))

## [0.15.0] - 2026-06-01

### Added

- Snowflake datasource tools for querying Snowflake through Grafana's `/api/ds/query` endpoint with macro substitution and template variables ([#845](https://github.com/grafana/mcp-grafana/pull/845))
- Amazon Athena datasource support with schema discovery tools and SQL query execution, including macro substitution and result reuse ([#799](https://github.com/grafana/mcp-grafana/pull/799))
- VictoriaLogs support through existing Loki tools, routing LogsQL queries via the VictoriaLogs HTTP API without adding new tools ([#850](https://github.com/grafana/mcp-grafana/pull/850))
- Loki label-strategy analyzer tools for evaluating label cardinality and optimization opportunities ([#885](https://github.com/grafana/mcp-grafana/pull/885))
- Plugin install and search tools for discovering, inspecting, and installing Grafana plugins ([#835](https://github.com/grafana/mcp-grafana/pull/835))

### Fixed

- Scope datasource fallback cache by request path to prevent incorrect cache hits across different API endpoints ([#897](https://github.com/grafana/mcp-grafana/pull/897))
- Release builds now report the correct version via ldflags injection ([#895](https://github.com/grafana/mcp-grafana/pull/895))
- Improved Loki and dashboard tool descriptions for better agent accuracy ([#880](https://github.com/grafana/mcp-grafana/pull/880))
- Add readResponseBody helper to limit and detect oversized responses, preventing excessive memory use ([#884](https://github.com/grafana/mcp-grafana/pull/884))
- Improved timeout error messages for proxied tools with context-aware logging ([#881](https://github.com/grafana/mcp-grafana/pull/881))
- Cap error response body reads to 1KB across all HTTP clients to prevent excessive memory allocation from misbehaving servers ([#876](https://github.com/grafana/mcp-grafana/pull/876))

### Changed

- Consolidated duplicated `/api/ds/query` implementations into a shared helper ([#877](https://github.com/grafana/mcp-grafana/pull/877))

### Security

- Update `golang.org/x/net` to v0.55.0 to address security vulnerability ([#901](https://github.com/grafana/mcp-grafana/pull/901))

## [0.14.0] - 2026-05-08

### Added

- Generic API request tool for making arbitrary HTTP requests to the Grafana API ([#841](https://github.com/grafana/mcp-grafana/pull/841))
- OpenSearch datasource support ([#669](https://github.com/grafana/mcp-grafana/pull/669))
- Tool to retrieve Grafana plugin information ([#826](https://github.com/grafana/mcp-grafana/pull/826))
- Export logs via OTLP when `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` is set, consistent with existing OTLP trace export ([#839](https://github.com/grafana/mcp-grafana/pull/839))
- Configurable slow-request-threshold logging for identifying long-running tool calls ([#756](https://github.com/grafana/mcp-grafana/pull/756))
- Server instructions now dynamically reflect only the enabled tool categories, preventing agents from attempting to use disabled tools ([#829](https://github.com/grafana/mcp-grafana/pull/829))

### Fixed

- Route OnCall tools through IRM plugin proxy for correct on-behalf-of authentication ([#842](https://github.com/grafana/mcp-grafana/pull/842))
- Propagate context to jq operations and return clear errors on non-JSON input ([#847](https://github.com/grafana/mcp-grafana/pull/847))
- Prevent panic in Sift tool when pattern type assertion fails ([#834](https://github.com/grafana/mcp-grafana/pull/834))

## [0.13.1] - 2026-04-30

### Added

- Support PromQL queries against VictoriaMetrics datasources ([#767](https://github.com/grafana/mcp-grafana/pull/767))

### Fixed

- Include recording rules in datasource ruler listings for complete alerting rule visibility ([#819](https://github.com/grafana/mcp-grafana/pull/819))
- Propagate request context through OpenAPI convenience calls to ensure proper tracing and cancellation ([#822](https://github.com/grafana/mcp-grafana/pull/822))

## [0.13.0] - 2026-04-29

### Fixed

- Handle common LLM type mismatches (e.g. string vs number) in `alerting_manage_rules` to prevent tool call failures ([#816](https://github.com/grafana/mcp-grafana/pull/816))
- Convert ISO 8601 timestamps to epoch milliseconds in deeplink time ranges for correct Grafana URL generation ([#808](https://github.com/grafana/mcp-grafana/pull/808))
- Remove broken `search_logs` tool that was returning errors ([#815](https://github.com/grafana/mcp-grafana/pull/815))
- Normalize trailing slash in Grafana URL within `WithGrafanaConfig` to prevent malformed API requests ([#809](https://github.com/grafana/mcp-grafana/pull/809))
- Include on-behalf-of tokens in `fetchPublicURL` config so delegated identity works for public URL resolution ([#810](https://github.com/grafana/mcp-grafana/pull/810))
- Walk legacy dashboard rows (schemaVersion <= 14) in panel walkers so older dashboards are fully traversed ([#817](https://github.com/grafana/mcp-grafana/pull/817))

## [0.12.1] - 2026-04-28

### Added

- Support per-request Grafana configuration via context in HTTP RoundTrippers ([#805](https://github.com/grafana/mcp-grafana/pull/805))
- Optional `Logger` field on `GrafanaConfig` for structured logging ([#787](https://github.com/grafana/mcp-grafana/pull/787))

### Fixed

- Validate assertion timestamps as strings instead of `time.Time` to prevent type errors ([#793](https://github.com/grafana/mcp-grafana/pull/793))
- Trim trailing slash from Grafana URL during proxied tool discovery to avoid malformed requests ([#788](https://github.com/grafana/mcp-grafana/pull/788))

### Changed

- Use shared `BuildTransport` constructor in `fetchPublicURL` for consistent HTTP middleware ([#789](https://github.com/grafana/mcp-grafana/pull/789))

## [0.12.0] - 2026-04-23

### Added

- InfluxDB datasource support with both Flux and InfluxQL query languages ([#775](https://github.com/grafana/mcp-grafana/pull/775))
- Graphite datasource support with metric finding, query execution, and function discovery tools ([#741](https://github.com/grafana/mcp-grafana/pull/741))
- Support legacy `d-solo` render mode for panel image rendering ([#751](https://github.com/grafana/mcp-grafana/pull/751))
- Forward `Accept` header through API proxy for rendering requests ([#747](https://github.com/grafana/mcp-grafana/pull/747))

### Fixed

- Include full query data in alert rule get response, preserving datasource-specific fields ([#777](https://github.com/grafana/mcp-grafana/pull/777))
- Propagate trace context through OnCall, ClickHouse, and CloudWatch tools for end-to-end distributed tracing ([#769](https://github.com/grafana/mcp-grafana/pull/769))
- Register ephemeral sessions to fix horizontal scaling of proxied tools ([#754](https://github.com/grafana/mcp-grafana/pull/754))
- Encode Basic Auth credentials per RFC 7617 in proxied client ([#758](https://github.com/grafana/mcp-grafana/pull/758))
- Preserve datasource-specific model fields (e.g. Graphite `target`, classic conditions) during alert rule JSON round-tripping ([#730](https://github.com/grafana/mcp-grafana/pull/730))
- Include forwarded headers in client cache key to prevent cross-user cache collisions ([#768](https://github.com/grafana/mcp-grafana/pull/768))

### Changed

- Reduce tool schema token cost and response payload sizes for lower LLM token usage ([#734](https://github.com/grafana/mcp-grafana/pull/734))
- Standardize HTTP transport middleware via shared `BuildTransport()` constructor ([#771](https://github.com/grafana/mcp-grafana/pull/771))

### Security

- Reject embedded credentials in `X-Grafana-URL` header to prevent credential leakage ([#782](https://github.com/grafana/mcp-grafana/pull/782))
- Reject malformed `X-Grafana-URL` header instead of panicking ([#762](https://github.com/grafana/mcp-grafana/pull/762))
- Update Prometheus dependency to v0.311.2 to address security vulnerability ([#742](https://github.com/grafana/mcp-grafana/pull/742))

## [0.11.6] - 2026-04-09

### Added

- Apply on-behalf-of authentication headers in the Grafana client transport chain, enabling delegated identity for API requests ([#728](https://github.com/grafana/mcp-grafana/pull/728))

### Fixed

- Preserve dashboard identity fields (`id`, `uid`, `version`) in patch mode to prevent accidental dashboard duplication ([#722](https://github.com/grafana/mcp-grafana/pull/722))

## [0.11.5] - 2026-04-09

### Added

- Forward selected request headers (e.g. `Cookie`, `Authorization`) to Grafana in SSE and streamable-http modes, enabling SSO and ALB session cookie authentication ([#659](https://github.com/grafana/mcp-grafana/pull/659))
- Support optional `projectName` parameter for Cloud Monitoring datasources to query specific GCP projects ([#710](https://github.com/grafana/mcp-grafana/pull/710))
- Add `BaseTransport` field to `GrafanaConfig` for custom HTTP transport composition ([#726](https://github.com/grafana/mcp-grafana/pull/726))

### Fixed

- Extract Elasticsearch query field in alert rule summaries for accurate rule descriptions ([#714](https://github.com/grafana/mcp-grafana/pull/714))
- Clarify dashboard authoring guidance in tool descriptions to reduce LLM confusion ([#713](https://github.com/grafana/mcp-grafana/pull/713))

## [0.11.4] - 2026-04-02

### Added

- Pyroscope series query and unified query tool for profiling data exploration ([#672](https://github.com/grafana/mcp-grafana/pull/672))
- Generic Kubernetes-style API client for interacting with Grafana app platform resources ([#690](https://github.com/grafana/mcp-grafana/pull/690))
- `--session-idle-timeout-minutes` CLI flag to automatically close idle sessions ([#691](https://github.com/grafana/mcp-grafana/pull/691))
- Accept `X-Grafana-Service-Account-Token` header as an alternative authentication method ([#280](https://github.com/grafana/mcp-grafana/pull/280))
- Server-side filtering for `alerting_manage_rules` list operation to reduce response size ([#629](https://github.com/grafana/mcp-grafana/pull/629))
- Support categorized labels from Loki >= 3.0 for better label discovery ([#671](https://github.com/grafana/mcp-grafana/pull/671))
- Gemini CLI extension configuration for Grafana URL, token, and org ID settings ([#665](https://github.com/grafana/mcp-grafana/pull/665))
- Automatically fetch public URL from Grafana frontend settings for more accurate deep links ([#664](https://github.com/grafana/mcp-grafana/pull/664))
- Support PromQL queries against Google Cloud Monitoring datasources ([#647](https://github.com/grafana/mcp-grafana/pull/647))
- Query metadata and configurable result limit for `query_loki_logs` ([#654](https://github.com/grafana/mcp-grafana/pull/654))

### Fixed

- Missing parameters in create/update alert rule tools now correctly exposed ([#663](https://github.com/grafana/mcp-grafana/pull/663))
- Handle `text/*` content-type responses from Grafana API instead of failing on non-JSON responses ([#694](https://github.com/grafana/mcp-grafana/pull/694))
- Prevent memory leaks in streamable-http mode by properly cleaning up resources ([#685](https://github.com/grafana/mcp-grafana/pull/685))
- Fallback between `/resources` and `/proxy` datasource endpoints for broader datasource compatibility ([#562](https://github.com/grafana/mcp-grafana/pull/562))
- Warn when org ID is missing instead of silently discarding the parameter ([#678](https://github.com/grafana/mcp-grafana/pull/678))
- Support multi-value dashboard variables in `get_panel_image` ([#677](https://github.com/grafana/mcp-grafana/pull/677))
- Return actionable errors for unsupported JSONPath syntax in dashboard patch operations ([#675](https://github.com/grafana/mcp-grafana/pull/675))
- Convert Prometheus POST requests to GET for compatibility with datasources that don't support POST ([#633](https://github.com/grafana/mcp-grafana/pull/633))
- Fix `generate_deeplink` for explore resource type ([#644](https://github.com/grafana/mcp-grafana/pull/644))
- Prevent bare boolean JSON Schema values that caused errors with some LLM providers ([#597](https://github.com/grafana/mcp-grafana/pull/597))
- Prevent nil pointer crash in `get_dashboard_panel_queries` ([#661](https://github.com/grafana/mcp-grafana/pull/661))

### Changed

- Enhance `ConvertTool` with flexible integer conversion for more robust type handling ([#631](https://github.com/grafana/mcp-grafana/pull/631))
- Use end time for Prometheus instant queries instead of defaulting to current time ([#683](https://github.com/grafana/mcp-grafana/pull/683))

### Security

- Validate ClickHouse identifiers to prevent SQL injection ([#693](https://github.com/grafana/mcp-grafana/pull/693))

## [0.11.3] - 2026-03-12

### Added

- Support panel filtering and template variable substitution in `get_dashboard_panel_queries` for more targeted query extraction ([#539](https://github.com/grafana/mcp-grafana/pull/539))
- New `alerting_manage_routing` tool for managing notification policies, contact points, and time intervals in a single unified tool ([#618](https://github.com/grafana/mcp-grafana/pull/618))
- Add `accountId` parameter to CloudWatch tools for cross-account monitoring support ([#616](https://github.com/grafana/mcp-grafana/pull/616))

### Fixed

- Add `OrgIDRoundTripper` to the Grafana client transport chain so organization ID is correctly sent on all requests ([#649](https://github.com/grafana/mcp-grafana/pull/649))

### Changed

- Consolidate alerting rule tools into a single `alerting_manage_rules` tool for simpler discovery ([#619](https://github.com/grafana/mcp-grafana/pull/619))
- Use typed struct for alert query parameters instead of untyped `models.AlertQuery` ([#630](https://github.com/grafana/mcp-grafana/pull/630))
- Add server-side filtering support to alerting client for more efficient rule queries (Grafana 10.0+) ([#612](https://github.com/grafana/mcp-grafana/pull/612))

## [0.11.2] - 2026-02-24

### Changed

- Optimize Docker builds with Go cross-compilation for faster multi-platform image builds ([#600](https://github.com/grafana/mcp-grafana/pull/600))
- Fix Python wheel subpackage build to use correct `--package-path` flag ([#601](https://github.com/grafana/mcp-grafana/pull/601))

## [0.11.1] - 2026-02-24

### Added

- New `run_panel_query` tool that executes dashboard panel queries directly, with support for Prometheus, Loki, ClickHouse, and CloudWatch datasources, template variable substitution, Grafana macro expansion, and batch multi-panel queries ([#542](https://github.com/grafana/mcp-grafana/pull/542))

### Changed

- Merge near-duplicate MCP tools to reduce overall tool count, making it easier for LLMs to select the right tool ([#596](https://github.com/grafana/mcp-grafana/pull/596))

## [0.11.0] - 2026-02-19

### Added

- Elasticsearch datasource support with Lucene and Query DSL syntax, time range filtering, and configurable result limits ([#424](https://github.com/grafana/mcp-grafana/pull/424))
- CloudWatch datasource support with namespace, metric, and dimension discovery tools plus a guided query workflow ([#536](https://github.com/grafana/mcp-grafana/pull/536))

### Fixed

- Support standard HTTP proxy environment variables (`HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`) for connecting through corporate proxies ([#578](https://github.com/grafana/mcp-grafana/pull/578))

## [0.10.0] - 2026-02-12

### Added

- ClickHouse datasource support ([#535](https://github.com/grafana/mcp-grafana/pull/535))
- `get_query_examples` tool for retrieving query examples from datasources ([#538](https://github.com/grafana/mcp-grafana/pull/538))
- `query_prometheus_histogram` tool for histogram percentile queries with automatic `histogram_quantile` PromQL generation ([#537](https://github.com/grafana/mcp-grafana/pull/537))
- Pagination support for `list_datasources` and `search_dashboards` tools with configurable limit/offset ([#543](https://github.com/grafana/mcp-grafana/pull/543))
- Custom HTTP headers support via `GRAFANA_EXTRA_HEADERS` environment variable for custom auth schemes and reverse proxy integration ([#522](https://github.com/grafana/mcp-grafana/pull/522))
- Prometheus metrics and OpenTelemetry instrumentation ([#506](https://github.com/grafana/mcp-grafana/pull/506))
- Alpine-based Docker image variants (`:alpine` and `:x.y.z-alpine` tags) for smaller image size (~74MB vs ~147MB) ([#568](https://github.com/grafana/mcp-grafana/pull/568))
- Support for `remove` operation on dashboard array elements by index ([#564](https://github.com/grafana/mcp-grafana/pull/564))

### Fixed

- `update_dashboard` tool descriptions and error messages improved to reduce LLM misuse ([#570](https://github.com/grafana/mcp-grafana/pull/570))
- Trim whitespace from dashboard patch operation paths ([#565](https://github.com/grafana/mcp-grafana/pull/565))
- DeepEval MCP evaluation for e2e tests ([#516](https://github.com/grafana/mcp-grafana/pull/516))

### Security

- Upgrade Docker base image packages to resolve critical OpenSSL CVE-2025-15467 (CVSS 9.8) ([#551](https://github.com/grafana/mcp-grafana/pull/551))

[2.6.0]: https://github.com/grafana/mcp-grafana/compare/v2.5.0...v2.6.0
[2.5.0]: https://github.com/grafana/mcp-grafana/compare/v2.4.0...v2.5.0
[2.4.0]: https://github.com/grafana/mcp-grafana/compare/v2.3.0...v2.4.0
[2.3.0]: https://github.com/grafana/mcp-grafana/compare/v2.2.0...v2.3.0
[2.2.0]: https://github.com/grafana/mcp-grafana/compare/v2.1.1...v2.2.0
[2.1.1]: https://github.com/grafana/mcp-grafana/compare/v2.1.0...v2.1.1
[2.1.0]: https://github.com/grafana/mcp-grafana/compare/v2.0.2...v2.1.0
[2.0.2]: https://github.com/grafana/mcp-grafana/compare/v2.0.1...v2.0.2
[2.0.1]: https://github.com/grafana/mcp-grafana/compare/v2.0.0...v2.0.1
[2.0.0]: https://github.com/grafana/mcp-grafana/compare/v1.6.3...v2.0.0
[1.6.3]: https://github.com/grafana/mcp-grafana/compare/v1.6.2...v1.6.3
[1.6.2]: https://github.com/grafana/mcp-grafana/compare/v1.6.1...v1.6.2
[1.6.1]: https://github.com/grafana/mcp-grafana/compare/v1.6.0...v1.6.1
[1.6.0]: https://github.com/grafana/mcp-grafana/compare/v1.5.1...v1.6.0
[1.5.1]: https://github.com/grafana/mcp-grafana/compare/v1.5.0...v1.5.1
[1.5.0]: https://github.com/grafana/mcp-grafana/compare/v1.4.2...v1.5.0
[1.4.2]: https://github.com/grafana/mcp-grafana/compare/v1.4.1...v1.4.2
[1.4.1]: https://github.com/grafana/mcp-grafana/compare/v1.4.0...v1.4.1
[1.4.0]: https://github.com/grafana/mcp-grafana/compare/v1.3.0...v1.4.0
[1.3.0]: https://github.com/grafana/mcp-grafana/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/grafana/mcp-grafana/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/grafana/mcp-grafana/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/grafana/mcp-grafana/compare/v0.17.2...v1.0.0
[0.17.2]: https://github.com/grafana/mcp-grafana/compare/v0.17.1...v0.17.2
[0.17.1]: https://github.com/grafana/mcp-grafana/compare/v0.17.0...v0.17.1
[0.17.0]: https://github.com/grafana/mcp-grafana/compare/v0.16.0...v0.17.0
[0.16.0]: https://github.com/grafana/mcp-grafana/compare/v0.15.2...v0.16.0
[0.15.2]: https://github.com/grafana/mcp-grafana/compare/v0.15.1...v0.15.2
[0.15.1]: https://github.com/grafana/mcp-grafana/compare/v0.15.0...v0.15.1
[0.15.0]: https://github.com/grafana/mcp-grafana/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/grafana/mcp-grafana/compare/v0.13.1...v0.14.0
[0.13.1]: https://github.com/grafana/mcp-grafana/compare/v0.13.0...v0.13.1
[0.13.0]: https://github.com/grafana/mcp-grafana/compare/v0.12.1...v0.13.0
[0.12.1]: https://github.com/grafana/mcp-grafana/compare/v0.12.0...v0.12.1
[0.12.0]: https://github.com/grafana/mcp-grafana/compare/v0.11.6...v0.12.0
[0.11.6]: https://github.com/grafana/mcp-grafana/compare/v0.11.5...v0.11.6
[0.11.5]: https://github.com/grafana/mcp-grafana/compare/v0.11.4...v0.11.5
[0.11.4]: https://github.com/grafana/mcp-grafana/compare/v0.11.3...v0.11.4
[0.11.3]: https://github.com/grafana/mcp-grafana/compare/v0.11.2...v0.11.3
[0.11.2]: https://github.com/grafana/mcp-grafana/compare/v0.11.1...v0.11.2
[0.11.1]: https://github.com/grafana/mcp-grafana/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/grafana/mcp-grafana/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/grafana/mcp-grafana/compare/v0.9.0...v0.10.0
