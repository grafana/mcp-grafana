# Grafana MCP server

[![Unit Tests](https://github.com/grafana/mcp-grafana/actions/workflows/unit.yml/badge.svg)](https://github.com/grafana/mcp-grafana/actions/workflows/unit.yml)
[![Integration Tests](https://github.com/grafana/mcp-grafana/actions/workflows/integration.yml/badge.svg)](https://github.com/grafana/mcp-grafana/actions/workflows/integration.yml)
[![E2E Tests](https://github.com/grafana/mcp-grafana/actions/workflows/e2e.yml/badge.svg)](https://github.com/grafana/mcp-grafana/actions/workflows/e2e.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/grafana/mcp-grafana.svg)](https://pkg.go.dev/github.com/grafana/mcp-grafana)
[![MCP Catalog](https://archestra.ai/mcp-catalog/api/badge/quality/grafana/mcp-grafana)](https://archestra.ai/mcp-catalog/grafana__mcp-grafana)

A [Model Context Protocol][mcp] (MCP) server for Grafana.

This provides access to your Grafana instance and the surrounding ecosystem.

## Quick Start

Requires [uv](https://docs.astral.sh/uv/getting-started/installation/). Add the following to your MCP client configuration (e.g. Claude Desktop, Cursor):

```json
{
  "mcpServers": {
    "grafana": {
      "command": "uvx",
      "args": ["mcp-grafana"],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your service account token>"
      }
    }
  }
}
```

For Grafana Cloud, replace `GRAFANA_URL` with your instance URL (e.g. `https://myinstance.grafana.net`). See [Usage](#usage) for more installation options including Docker, binary, and Helm.

## Requirements

- **Grafana version 9.0 or later** is required for full functionality. Some features, particularly datasource-related operations, may not work correctly with earlier versions due to missing API endpoints.

## Features

_The following features are currently available in MCP server. This list is for informational purposes only and does not represent a roadmap or commitment to future features._

### Dashboards

- **Search for dashboards:** Find dashboards by title, folder UID, tag, or starred status
- **Get dashboard by UID:** Retrieve full dashboard details using its unique identifier. Pass optional `version` to load a saved snapshot instead of the current dashboard. _Warning: Large dashboards can consume significant context window space._
- **List dashboard versions:** List saved versions of a dashboard as compact metadata (version number, author, timestamp, save message)
- **Get dashboard summary:** Get a compact overview of a dashboard including title, panel count, panel types, variables, and metadata without the full JSON to minimize context window usage
- **Get dashboard property:** Extract specific parts of a dashboard using JSONPath expressions (e.g., `$.title`, `$.panels[*].title`) to fetch only needed data and reduce context window consumption
- **Update or create a dashboard:** Modify existing dashboards or create new ones. _Warning: Requires full dashboard JSON which can consume large amounts of context window space._
- **Patch dashboard:** Apply specific changes to a dashboard without requiring the full JSON, significantly reducing context window usage for targeted modifications
- **Get panel queries and datasource info:** Get the title, query string, and datasource information (including UID and type, if available) from every panel in a dashboard

### Notebooks

Grafana notebooks combine notes, queries, and visualizations in one investigation document. The notebook tools call the notebooks API in the dashboard API group, so they need the `notebooks:*` scope and the `dashboard.notebooks` feature toggle to be enabled in Grafana. Notebooks are a public preview in Grafana 13.3 and later.

> **Note:** Notebook tools are **disabled by default** because they need a feature toggle most instances don't have on. To enable them, add `notebooks` to your `--enabled-tools` flag.

- **List notebooks:** List notebooks with their UID, title, tags, cell count, and URL
- **Search notebooks:** Find notebooks by title text
- **Get notebook by UID:** Retrieve a full notebook resource, including its spec
- **Export notebook as PDF:** Render a notebook the way the UI's export does, through Grafana's image renderer, and return the PDF (needs the image renderer service)
- **Create notebook:** Create a notebook with a title, optional tags, and optional Markdown and code cells in document order
- **Update notebook:** Replace a notebook's spec, keeping its labels and annotations, and optionally fail instead of overwriting a notebook that changed since it was read
- **Delete notebook:** Delete a notebook by its UID

### Run Panel Query

> **Note:** Run panel query tools are **disabled by default**. To enable them, add `runpanelquery` to your `--enabled-tools` flag.

- **Run panel query:** Execute a dashboard panel's query with custom time ranges and variable overrides. Infinity panels run when the query uses the `backend` or `jq-backend` parser (Google Sheets queries always do); the default `simple` parser and the UQL and GROQ parsers work only in the browser. Neo4j panels on the `kniepdennis-neo4j-datasource` plugin run their Cypher query through the plugin, which opens read-only sessions. Elasticsearch panels interpolate variables in the Lucene query with the `lucene` format, as Grafana does, and auto date histograms use the same interval as `$__interval`. Zabbix panels on the `alexanderzobnin-zabbix-datasource` plugin run metrics, item ID and multi-metric table queries, the types the plugin backend runs; problems, triggers, text and services queries run only in the browser. Alias functions are applied in the browser too, so series keep their Zabbix item names.

#### Context Window Management

The dashboard tools now include several strategies to manage context window usage effectively ([issue #101](https://github.com/grafana/mcp-grafana/issues/101)):

- **Use `get_dashboard_summary`** for dashboard overview and planning modifications
- **Use `get_dashboard_property`** with JSONPath when you only need specific dashboard parts
- **Avoid `get_dashboard_by_uid`** unless you specifically need the complete dashboard JSON

### Datasources

- **List and fetch datasource information:** View all configured datasources and retrieve detailed information about each.
  - _Supported datasource types: Prometheus, Loki, ClickHouse, CloudWatch, Elasticsearch, OpenSearch, Snowflake, Athena._
- **Datasource resources:** Each datasource you can access is also exposed as an MCP resource at `grafana://datasources/{uid}`, so you can attach one to a conversation directly (for example with `@` in Claude Code) instead of the model looking it up. Disabled along with the datasource tools.

### Query Schema

- **Get query schema:** Describe the query object a datasource takes in `/api/ds/query`, for any datasource type. The fields come from the plugin itself where possible: the TypeScript of its query type, read from the source map of its frontend bundle, or the query definitions that plugins built on Grafana's declarative plugin framework serve. A few types whose bundle does not carry the query (Prometheus, Loki, the SQL datasources and others) have notes written for them. The result also shows up to three queries for the datasource from dashboards on the instance. With this tool listed, a `query_datasource` query that returns no rows gets a note pointing at it, since an unknown field usually gives no rows rather than an error.

### Prometheus Querying

- **Query Prometheus:** Execute PromQL queries (supports both instant and range metric queries) against Prometheus datasources.
- **Query Prometheus metadata:** Retrieve metric metadata, metric names, label names, and label values from Prometheus datasources.
- **Query histogram percentiles:** Calculate histogram percentile values (p50, p90, p95, p99) using histogram_quantile.

### Loki Querying

- **Query Loki logs and metrics:** Run both log queries and metric queries using LogQL against Loki datasources.
- **Query Loki metadata:** Retrieve label names, label values, and stream statistics from Loki datasources.
- **Query Loki patterns:** Retrieve log patterns detected by Loki to identify common log structures and anomalies.

### InfluxDB Querying

> **Note:** InfluxDB tools are **disabled by default**. To enable them, add `influxdb` to your `--enabled-tools` flag.

- **Query InfluxDB:** Execute queries against InfluxDB datasources using either InfluxQL (v1.x) or Flux (v2.x). The dialect is inferred from the datasource configuration, or can be set explicitly via the `dialect` parameter.

### SQL Datasource Querying

> **Note:** SQL tools are **disabled by default**. To enable them, add `sql` to your `--enabled-tools` flag. Back-compat aliases `clickhouse`, `snowflake`, and `athena` also work.

Unified SQL tools support **ClickHouse, Snowflake, Athena, MySQL, PostgreSQL, MSSQL, BigQuery, and Trino** through a single set of tools. Queries go through Grafana's datasource plugins, so authentication is handled by datasource configuration — credentials are never seen by the MCP server.

- **List databases/schemas/catalogs:** Discover organizational units for a SQL datasource. For Athena, omit catalog to list catalogs, or pass a catalog to list databases.
- **List tables:** List tables in a database or schema with metadata (row counts, sizes where available).
- **Describe table schema:** Get column names, types, nullability, defaults, and comments.
- **Query SQL:** Execute SQL queries with datasource-specific macro substitution (`$__timeFilter(col)`, `$__from/$__to`, `$__interval`, `${varname}`), automatic limit enforcement, and template variable support.

For **BigQuery**, configure the `grafana-bigquery-datasource` plugin in Grafana. Discovery uses `database` for the project and `schema` for the dataset. If `database` is omitted, the project defaults to datasource `defaultProject`, then the plugin's `/defaultProjects` endpoint (including GCE project discovery). Metadata is fetched through APIs only, without query jobs or table scans. Column descriptions and nested types are included; the plugin omits table descriptions/types, column nullability, and defaults.

BigQuery queries require qualified table references such as `` `my-project.my_dataset.fct_events` `` and use the datasource's billing project. Optional `location` defaults to datasource `processingLocation`. Use `${name:sqlstring}` for escaped string variables. Row limits do not limit bytes scanned or query costs.

For **Trino**, configure the `trino-datasource` plugin in Grafana and use qualified names such as `tpch.tiny.orders` in queries. Omit `catalog` from `list_sql_databases` to discover catalogs, or pass it to list schemas. Pass `catalog` to `list_sql_tables` and `describe_sql_table`. Describing a table also requires `schema`.

Trino's `query_sql` caps returned rows at 1,000 even with `FETCH … WITH TIES`. An explicit `limit` can lower the cap, including for `SHOW` statements.

### CloudWatch Querying

> **Note:** CloudWatch tools are **disabled by default**. To enable them, add `cloudwatch` to your `--enabled-tools` flag.

- **List CloudWatch namespaces:** Discover available AWS CloudWatch namespaces.
- **List CloudWatch metrics:** List metrics available in a specific namespace.
- **List CloudWatch dimensions:** Get dimensions for filtering metric queries.
- **Query CloudWatch:** Execute CloudWatch metric queries with time range support.
- **List CloudWatch log groups:** Discover log groups, optionally filtered by name prefix.
- **List CloudWatch log group fields:** Discover the fields available in a log group.
- **Query CloudWatch Logs:** Run CloudWatch Logs Insights queries across one or more log groups.

### X-Ray Querying

> **Note:** X-Ray tools are **disabled by default**. To enable them, add `xray` to your `--enabled-tools` flag. Requires the [AWS X-Ray datasource plugin](https://grafana.com/grafana/plugins/grafana-x-ray-datasource/) (`grafana-x-ray-datasource`); AWS authentication is handled by the datasource configuration.

- **Search X-Ray traces:** Find traces with an X-Ray filter expression (e.g. `service("checkout") AND fault = true`) and a time range; returns the newest matches with duration and HTTP method, URL and status.
- **Get X-Ray trace:** Fetch one trace by X-Ray or W3C ID as a tree of segments and subsegments, with timings, HTTP status, error/fault/throttle flags and exception messages.

### Google Cloud Logging Querying

> **Note:** Google Cloud Logging tools are **disabled by default**. To enable them, add `cloudlogging` to your `--enabled-tools` flag. Requires the [Google Cloud Logging datasource plugin](https://grafana.com/grafana/plugins/googlecloud-logging-datasource/) (`googlecloud-logging-datasource`) version 1.8.0 or later, which needs Grafana 11.2+. Older plugin versions return a different response layout and `query_cloud_logging` reports an error asking for an upgrade.

- **List Cloud Logging projects:** Discover the GCP project IDs the datasource can read logs from.
- **List Cloud Logging buckets and views:** Discover log buckets and log views to scope a query.
- **Query Cloud Logging:** Run Cloud Logging query language filters (e.g. `resource.type="k8s_container" AND severity>=ERROR`) with time range and limit; returns entries newest-first with severity, body, labels, and trace ID. GCP authentication is handled by the datasource configuration.

### Azure Monitor Querying

> **Note:** Azure Monitor tools are **disabled by default**. To enable them, add `azuremonitor` to your `--enabled-tools` flag. They query through an Azure Monitor datasource (`grafana-azure-monitor-datasource`); Azure authentication is handled by the datasource configuration.

- **Query Azure Log Analytics:** Run KQL against one or more Log Analytics workspaces or resources with time range and limit; returns columns and rows.
- **Query Azure Resource Graph:** Run Resource Graph KQL to inventory Azure resources and their current state across subscriptions.
- **Query Azure Monitor Metrics:** Query one metric for one Azure resource through the ARM Metrics endpoint (with Metrics Batch disabled) to retrieve up to 1,000 samples.

### Graphite Querying

> **Note:** Graphite tools are **disabled by default**. To enable them, add `graphite` to your `--enabled-tools` flag.

- **Query Graphite:** Execute Graphite render API queries against a Graphite datasource.
- **List Graphite metrics:** Browse and discover Graphite metric paths.
- **List Graphite tags:** List available Graphite tags and tag values.
- **Query Graphite density:** Query Graphite metric density for a given pattern.

### Elasticsearch/OpenSearch Querying

> **Note:** Elasticsearch/OpenSearch tools are **disabled by default**. To enable them, add `elasticsearch` to your `--enabled-tools` flag.

- **Query Elasticsearch/OpenSearch:** Execute search queries against Elasticsearch or OpenSearch datasources using either Lucene query syntax or Elasticsearch Query DSL. Supports filtering by time range and retrieving logs, metrics, or any indexed data. Returns documents with their index, ID, source fields, and optional relevance score.

### Quickwit Querying

> **Note:** Quickwit tools are **disabled by default**. To enable them, add `quickwit` to your `--enabled-tools` flag.

- **Query Quickwit:** Execute search queries against Quickwit datasources using Lucene query syntax or partial Elasticsearch-compatible Query DSL. Supports filtering by time range and retrieving logs or other indexed documents. Returns documents with their index, ID, source fields, and optional relevance score.

### Agent Observability

> **Note:** Agent Observability tools are **disabled by default** and work only in Grafana Cloud. To enable them, add `agento11y` to your `--enabled-tools` flag.

- **List and search conversations:** List recent LLM conversations or search them with a filter expression (model, provider, agent, status, error type, eval results, and more) over a time range. Search results include error counts, rating summaries, evaluation summaries, and trace IDs.
- **Get conversation detail:** Fetch a single conversation with all its generations, including prompts and outputs.
- **Get generation detail and scores:** Fetch a single generation by ID, and its evaluation scores (evaluator, score key, value, passed, explanation).
- **Read the agent catalog:** List the agents that send telemetry, fetch one agent version in full (complete system prompt, every tool with its JSON schema, and the models it ran on), walk an agent's version history, and compare evaluation score aggregates per version. Effective versions are `sha256:` hashes that a tool change never affects; for an agent that reports no version of its own they hash the system prompt, so a prompt edit mints a new version. Catalog and version rows carry a `token_estimate`, which is worth checking before fetching a full prompt.
- **Inspect evaluators and templates:** Read the evaluators a score came from, the templates they were derived from, and the judge providers and models available to LLM-judge evaluators. With write tools enabled, also create, fork, test, and delete evaluators.
- **Inspect eval rules and guards:** Read the asynchronous eval rules that bind evaluators to production traffic, and the guards (hook rules) that run inline and can warn or deny. With write tools enabled, also create, update, preview, and delete them. Writes and the non-persisting `preview_rule` and `test_evaluator` operations need the `grafana-agento11y-app.eval:write` permission, granted by the Agento11y Admin role.
- **Curate saved conversations and collections:** Read the saved conversations (bookmarks that give a conversation a stable ID, name, and tags) and the collections that group them, including each collection's member count and the collections embedded in every saved-conversation row. With write tools enabled, also bookmark a conversation, create and edit collections, and add or remove members. These writes need the same `grafana-agento11y-app.eval:write` permission.
- **Read and edit test suites:** List the versioned test suites that offline experiments run against, read one with its full version history, and page through the test cases of a version. With write tools enabled, also create a suite, rename or retag it, open a draft version, publish it, and write or delete its test cases. A published version is frozen, so an edit means opening a new draft. These writes need `grafana-agento11y-app.eval:write`.
- **Read offline experiments:** List the evaluation runs over a test suite and read one with its headline pass rate, cost, and token totals. Drill down through a per-test-case report to trials, their scores with each judge's explanation, and their artifact metadata. With write tools enabled, also rename or retag an experiment and cancel a running one, which need `grafana-agento11y-app.eval:write`. Experiments are created by SDK runners, not by this tool.

### Grafana Assistant

> **Note:** Assistant tools are **disabled by default** and require the [Grafana Assistant](https://grafana.com/docs/grafana-cloud/machine-learning/assistant/) plugin (`grafana-assistant-app`) to be installed on the target Grafana instance. They are also **write tools** (the assistant may mutate stack state), so they are skipped when `--disable-write` is set. To enable them, add `assistant` to your `--enabled-tools` flag.

- **Ask the assistant:** Send a natural-language prompt to Grafana Assistant and wait for the full text reply. The assistant may use tools, metrics, logs, and other stack context—broader than firing one isolated data-source query. Pass the returned `contextId` back in a follow-up call to continue the same conversation. Complex tasks can take several minutes; the call blocks until the reply is done or the request times out (5 minutes).

### Database Observability

> **Note:** [Database Observability](https://grafana.com/docs/grafana-cloud/observe-and-act/monitor-infrastructure/database-observability/) tools are **disabled by default**. To enable them, add `dbo11y` to your `--enabled-tools` flag.

- **List instances:** List the MySQL and PostgreSQL instances monitored by Database Observability — metadata only (server_id, engine, cloud provider identity, and the collector's own labels such as cluster, environment, service, or team), filterable by instance, engine, engine version, cloud provider, account, region, and any label. A large fleet is cut to a limit (50 by default, up to 200) and the result says how many matched and whether it was cut.
- **Get an instance:** Fetch one instance's current RED rollup (request rate, error ratio, mean latency) plus CPU utilization for AWS instances.
- **Get instance detail:** Fetch one of two kinds of detail for an instance, selected via an `operation` parameter — `sessions` (connection count, the engine's connection limit, and for Postgres a breakdown by session state and the age of the oldest open transaction) or `wait_events` (where the instance spent time waiting across all its queries, one row per category and event, dominant cause first).
- **List top queries:** List an instance's statements ranked by database load, with normalized SQL text and per-query RED figures and rows examined. The time range sets how much the figures cover.
- **Get query detail:** Fetch one of five kinds of detail for a query, selected via an `operation` parameter — `samples` (most recent captured executions, with engine-specific detail like rows examined and lock time; SQL text is redacted by the collector unless redaction was disabled on it), `explain_plan` (most recently captured execution plan; "not found" is an ordinary outcome for a healthy query, since plans are sampled, and a wider time range looks further back), `wait_events` (wait-time breakdown by category, dominant cause first), `schema` (columns, indexes, foreign keys, and CREATE DDL where captured, for every table the query touches), or `timeline` (calls, mean latency, and error rate across the time range, each point stamped with the end of its window, to show when a query changed).
- **List recommendations:** List the recommendations raised about monitored instances and queries — what fired, where, how severe it is, whether it is still firing, and when — filterable by status, severity, category, type, scope, and by instance (service, server_id, account, region) or query. A recommendation has no id: it is found by its type and service. Optionally add authored guidance (`content`), the PromQL behind each one (`queries`), and tool calls that follow one up (`next_steps`).

These tools read Prometheus and, for the log-backed ones (a statement's SQL text, query samples, explain plans, schema and wait events), Loki, through the default Grafana Cloud data sources (`grafanacloud-prom` and `grafanacloud-logs`); pass `datasource` or `loki` to read from different ones. Time ranges take RFC3339, Unix milliseconds, or a relative expression like `now-1h`.

### Error Tracking

> **Note:** Error Tracking tools are **disabled by default**. To enable them, add `errortracking` to your `--enabled-tools` flag. They need a stack with Grafana Error Tracking.

- **Read projects:** List projects, fetch one, and read its event timeline, releases, environments, transactions, and custom fields. A release's status shows its new, regressed, and busiest errors. Project lists leave out the DSN.
- **Read errors:** List errors with filters for status, review state, assignee, release, environment, custom field, text, and time range, in one project or across all projects, and across all projects also each project's events over time. Summarize the period against the one before it, and inspect one error with its releases and latest event. Also read an error's timeline, fields, activity, assignees, and events.
- **Read source maps:** List a project's source maps and check, for a release, whether the method names of each map are ready.
- **Read heatmaps:** List heatmaps and read a heatmap's event counts per custom field value and per day, or per hour of one day. Split one cell's count across the heatmap's projects.
- **Write:** With write tools enabled, also create and update projects, change the status of several errors at once, mark them reviewed, assign them, comment on them, delete a release's source maps, and create, update, and delete heatmaps. Upload source maps with gcx instead.

### Incidents

- **Search, create, and update incidents:** Manage incidents in Grafana Incident, including searching, creating, adding activities, and reading or setting custom fields.
- **Incident resources:** Active incidents that started in the last 30 days are also exposed as MCP resources at `grafana://irm/incidents/{id}`, so you can attach one to a conversation directly (for example with `@` in Claude Code). Disabled along with the incident tools.

### Alerting

- **List and fetch alert rule information:** View alert rules and their statuses (firing/normal/error/etc.) in Grafana. Supports both Grafana-managed rules and datasource-managed rules from Prometheus or Loki datasources.
- **Create and update alert rules:** Create new alert rules or modify existing ones.
- **Delete alert rules:** Remove alert rules by UID.
- **Manage alerting routing:** View notification policies, contact points, and time intervals. Supports both Grafana-managed contact points and receivers from external Alertmanager datasources (Prometheus Alertmanager, Mimir, Cortex).

### Grafana OnCall

- **List and manage schedules:** View and manage on-call schedules in Grafana OnCall.
- **Get shift details:** Retrieve detailed information about specific on-call shifts.
- **Get current on-call users:** See which users are currently on call for a schedule.
- **List teams and users:** View all OnCall teams and users.
- **List alert groups:** View and filter alert groups from Grafana OnCall by various criteria including state, integration, labels, and time range.
- **Get alert group details:** Retrieve detailed information about a specific alert group by its ID.

### Admin

> **Note:** Admin tools are **disabled by default**. To enable them, include `admin` in your `--enabled-tools` flag.
- **List teams:** View all configured teams in Grafana.
- **List Users:** View all users in an organization in Grafana.
- **List all roles:** List all Grafana roles, with an optional filter for delegatable roles.
- **Get role details:** Get details for a specific Grafana role by UID.
- **List assignments for a role:** List all users, teams, and service accounts assigned to a role.
- **List roles for users:** List all roles assigned to one or more users.
- **List roles for teams:** List all roles assigned to one or more teams.
- **List permissions for a resource:** List all permissions defined for a specific resource (dashboard, datasource, folder, etc.).
- **Describe a Grafana resource:** List available permissions and assignment capabilities for a resource type.

### User

- **User info:** Get the current Grafana identity — login, email, name, whether it is a Grafana (server) admin, the current organization, and the organizations the credential can access (with roles). Use it to discover valid `orgId` values for [multi-organization](#multi-organization-support) requests.

### Navigation

- **Generate deeplinks:** Create accurate deeplink URLs for Grafana resources instead of relying on LLM URL guessing.
  - **Dashboard links:** Generate direct links to dashboards using their UID (e.g., `http://localhost:3000/d/dashboard-uid`)
  - **Panel links:** Create links to specific panels within dashboards with viewPanel parameter (e.g., `http://localhost:3000/d/dashboard-uid?viewPanel=5`)
  - **Explore links:** Generate links to Grafana Explore with pre-configured datasources (e.g., `http://localhost:3000/explore?schemaVersion=1&panes={"a":{"datasource":"prometheus-uid"}}`). Grafana below 10.2 does not understand `panes`, so the legacy `?left={...}` format is emitted for those versions instead.
  - **Time range support:** Add time range parameters to links (`from=now-1h&to=now`)
  - **Custom parameters:** Include additional query parameters like dashboard variables or refresh intervals

### Annotations

- **Get Annotations:** Query annotations with filters. Supports time range, dashboard UID, tags, and match mode.
- **Create Annotation:** Create a new annotation on a dashboard or panel.
- **Create Graphite Annotation:** Create annotations using Graphite format (`what`, `when`, `tags`, `data`).
- **Update Annotation:** Replace all fields of an existing annotation (full update).
- **Patch Annotation:** Update only specific fields of an annotation (partial update).
- **Delete Annotation:** Permanently delete an annotation by ID.
- **Get Annotation Tags:** List available annotation tags with optional filtering.

### Snapshots

- **List snapshots:** List dashboard snapshots with optional query and limit filters.
- **Get snapshot:** Retrieve snapshot metadata and dashboard payload by snapshot key.
- **Create snapshot:** Create a dashboard snapshot from a full dashboard payload, with optional expiration and external snapshot options.
- **Delete snapshot:** Delete a snapshot by snapshot key.

### Rendering

- **Get panel or dashboard image:** Render a Grafana dashboard panel or full dashboard as a PNG image. Returns the image as base64 encoded data for use in reports, alerts, or presentations. Defaults to 1000×750 CSS pixels for a panel or 1200×900 for a full dashboard, both at scale 1. Explore defaults to 1000×1000 at scale 1. Dimensions are subject to the image renderer's viewport limits. Supports customizing dimensions, time range, theme, scale, and dashboard variables. Also supports rendering not-yet-applied dashboards from a provisioning repository branch (e.g. a git-sync PR preview) via the optional `provisioningPreview` parameter.
  - _Note: Requires the [Grafana Image Renderer](https://grafana.com/docs/grafana/latest/setup-grafana/image-rendering/) service to be installed and configured._

### Provisioning

- **List provisioning repositories:** List provisioning repositories configured for this Grafana instance (e.g. git-sync sources), returning each repository's slug along with its source URL, branch, path, sync state, and health.
- **Validate provisioning file:** Dry-run-apply a file from a provisioning repository at a given branch or commit. Returns whether it would be accepted, the resource action (create/update), the target resource type, and any structured validation errors — the same admission surface Grafana's PR commenter uses.

The list of tools is configurable, so you can choose which tools you want to make available to the MCP client.
This is useful if you don't use certain functionality or if you don't want to take up too much of the context window.
To disable a category of tools, use the `--disable-<category>` flag when starting the server. For example, to disable
the OnCall tools, use `--disable-oncall`, or to disable navigation deeplink generation, use `--disable-navigation`.


#### RBAC Permissions

Each tool requires specific RBAC permissions to function properly. When creating a service account for the MCP server, ensure it has the necessary permissions based on which tools you plan to use. The permissions listed are the minimum required actions - you may also need appropriate scopes (e.g., `datasources:*`, `dashboards:*`, `folders:*`) depending on your use case.

Tip: If you're not familiar with Grafana RBAC or you want a quicker, simpler setup instead of configuring many granular scopes, you can assign a built-in role such as `Editor` to the service account. The `Editor` role grants broad read/write access that will allow most MCP server operations; it is less granular (and therefore less restrictive) than manually-applied scopes, so use it only when convenience is more important than strict least-privilege access.

**Note:** OnCall and other plugin-backed tools are authorized by plugin actions such as `grafana-irm-app.schedules:read`. The basic Viewer role includes the read actions and Editor the write actions. Incident tools need only `plugins.app:access`; IRM authorizes incident actions by basic role.

Actions in `group/resource:verb` form, such as `dashboard.grafana.app/dashboards:get`, apply only to on-behalf-of access tokens. A service account needs only the other actions listed.

For more information about Grafana RBAC, see the [official documentation](https://grafana.com/docs/grafana/latest/administration/roles-and-permissions/access-control/).

#### RBAC Scopes

Scopes define the specific resources that permissions apply to. Each action requires both the appropriate permission and scope combination.

**Common Scope Patterns:**

- **Broad access:** Use `*` wildcards for organization-wide access

  - `datasources:*` - Access to all datasources
  - `dashboards:*` - Access to all dashboards
  - `folders:*` - Access to all folders
  - `teams:*` - Access to all teams

- **Limited access:** Use specific UIDs or IDs to restrict access to individual resources
  - `datasources:uid:prometheus-uid` - Access only to a specific Prometheus datasource
  - `dashboards:uid:abc123` - Access only to dashboard with UID `abc123`
  - `folders:uid:xyz789` - Access only to folder with UID `xyz789`
  - `teams:id:5` - Access only to team with ID `5`
  - `global.users:id:123` - Access only to user with ID `123`

**Examples:**

- **Full MCP server access:** Grant broad permissions for all tools

  ```
  datasources:* (datasources:read, datasources:query)
  dashboards:* (dashboards:read, dashboards:create, dashboards:write)
  folders:* (for dashboard creation and alert rules)
  teams:* (teams:read)
  global.users:* (users:read)
  ```

- **Limited datasource access:** Only query specific Prometheus and Loki instances

  ```
  datasources:uid:prometheus-prod (datasources:query)
  datasources:uid:loki-prod (datasources:query)
  ```

- **Dashboard-specific access:** Read only specific dashboards
  ```
  dashboards:uid:monitoring-dashboard (dashboards:read)
  dashboards:uid:alerts-dashboard (dashboards:read)
  ```

### Tools

| Tool                                | Category                  | Description                                                                                                                                                   | Required RBAC Permissions                                                                                                                                                                                                                                                                                                                                                                        | Required Scopes                                               |
| ----------------------------------- | ------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------- |
| `list_teams`                        | Admin*                    | List all teams                                                                                                                                                | `teams:read`                                                                                                                                                                                                                                                                                                                                                                                     | `teams:*` or `teams:id:1`                                     |
| `list_users_by_org`                 | Admin*                    | List users in an organization, with search and pagination                                                                                                     | `org.users:read`                                                                                                                                                                                                                                                                                                                                                                                 | `global.users:*` or `global.users:id:123`                     |
| `list_all_roles`                    | Admin*                    | List all Grafana roles                                                                                                                                        | `roles:read`                                                                                                                                                                                                                                                                                                                                                                                     | `roles:*`                                                     |
| `get_role_details`                  | Admin*                    | Get details for a Grafana role                                                                                                                                | `roles:read`                                                                                                                                                                                                                                                                                                                                                                                     | `roles:uid:editor`                                            |
| `get_role_assignments`              | Admin*                    | List assignments for a role                                                                                                                                   | `roles:read`, `teams.roles:read`, `users.roles:read`                                                                                                                                                                                                                                                                                                                                             | `roles:uid:editor`                                            |
| `list_user_roles`                   | Admin*                    | List roles for users                                                                                                                                          | `users.roles:read`                                                                                                                                                                                                                                                                                                                                                                               | `global.users:id:123`                                         |
| `list_team_roles`                   | Admin*                    | List roles for teams                                                                                                                                          | `teams.roles:read`                                                                                                                                                                                                                                                                                                                                                                               | `teams:id:7`                                                  |
| `get_resource_permissions`          | Admin*                    | List permissions for a resource                                                                                                                               | `dashboards.permissions:read`, `datasources.permissions:read`, `folders.permissions:read`, `serviceaccounts.permissions:read`, `teams.permissions:read`, `users.permissions:read`                                                                                                                                                                                                                | `dashboards:uid:abcd1234`                                     |
| `get_resource_description`          | Admin*                    | Describe a Grafana resource type                                                                                                                              | `dashboards.permissions:read`, `datasources.permissions:read`, `folders.permissions:read`, `serviceaccounts.permissions:read`, `teams.permissions:read`, `users.permissions:read`                                                                                                                                                                                                                | `dashboards:*`                                                |
| `user_info`                         | User                      | Current identity, capabilities, and accessible organizations                                                                                                  | None                                                                                                                                                                                                                                                                                                                                                                                             | —                                                             |
| `search_dashboards`                 | Search                    | Search for dashboards by query, folder UID, folder path, tag, or starred                                                                                      | `dashboards:read`, `folders:read`                                                                                                                                                                                                                                                                                                                                                                | `dashboards:*` or `dashboards:uid:abc123`                     |
| `search_folders`                    | Search                    | Search for folders by title                                                                                                                                   | `folders:read`                                                                                                                                                                                                                                                                                                                                                                                   | `folders:*` or `folders:uid:xyz789`                           |
| `get_dashboard_by_uid`              | Dashboard                 | Get a dashboard by uid, optionally a saved version                                                                                                            | `dashboard.grafana.app/dashboards:get`, `dashboards:read`, `dashboards:write`                                                                                                                                                                                                                                                                                                                    | `dashboards:uid:abc123`                                       |
| `list_dashboard_versions`           | Dashboard                 | List saved versions of a dashboard (version, author, time, message)                                                                                           | `dashboards:read`, `dashboards:write`                                                                                                                                                                                                                                                                                                                                                            | `dashboards:uid:abc123`                                       |
| `update_dashboard`                  | Dashboard                 | Update or create a new dashboard                                                                                                                              | `dashboard.grafana.app/dashboards:create`, `dashboard.grafana.app/dashboards:get`, `dashboard.grafana.app/dashboards:update`, `dashboards:create`, `dashboards:read`, `dashboards:write`, `folders:read`                                                                                                                                                                                         | `dashboards:*`, `folders:*` or `folders:uid:xyz789`           |
| `get_dashboard_panel_queries`       | Dashboard                 | Get panel title, queries, datasource UID and type from a dashboard                                                                                            | `dashboard.grafana.app/dashboards:get`, `dashboards:read`, `library.panels:read`                                                                                                                                                                                                                                                                                                                 | `dashboards:uid:abc123`                                       |
| `run_panel_query`                   | RunPanelQuery*            | Execute one or more dashboard panel queries                                                                                                                   | `dashboard.grafana.app/dashboards:get`, `dashboards:read`, `datasources:query`, `datasources:read`, `library.panels:read`                                                                                                                                                                                                                                                                        | `dashboards:uid:*`, `datasources:uid:*`                       |
| `get_dashboard_property`            | Dashboard                 | Extract specific parts of a dashboard using JSONPath expressions                                                                                              | `dashboard.grafana.app/dashboards:get`, `dashboards:read`                                                                                                                                                                                                                                                                                                                                        | `dashboards:uid:abc123`                                       |
| `get_dashboard_summary`             | Dashboard                 | Get a compact summary of a dashboard without full JSON                                                                                                        | `dashboard.grafana.app/dashboards:get`, `dashboards:read`                                                                                                                                                                                                                                                                                                                                        | `dashboards:uid:abc123`                                       |
| `create_folder`                     | Dashboard                 | Create a folder                                                                                                                                               | `folders:create`, `folders:read`, `folders:write`                                                                                                                                                                                                                                                                                                                                                | `folders:*`                                                   |
| `list_notebooks`                    | Notebook*                 | List notebooks with title, tags, cell count and URL                                                                                                           | `dashboard.grafana.app/notebooks:list`, `notebooks:read`                                                                                                                                                                                                                                                                                                                                         | `notebooks:*`                                                 |
| `search_notebooks`                  | Notebook*                 | Search notebooks by title text                                                                                                                                | `dashboard.grafana.app/notebooks:list`, `notebooks:read`                                                                                                                                                                                                                                                                                                                                         | `notebooks:*`                                                 |
| `get_notebook_by_uid`               | Notebook*                 | Get a notebook resource including its spec                                                                                                                    | `dashboard.grafana.app/notebooks:get`, `notebooks:read`                                                                                                                                                                                                                                                                                                                                          | `notebooks:*`                                                 |
| `render_notebook_pdf`               | Notebook*                 | Export a notebook as a PDF via Grafana's image renderer                                                                                                       | `dashboard.grafana.app/notebooks:get`, `notebooks:read`                                                                                                                                                                                                                                                                                                                                          | `notebooks:*`                                                 |
| `create_notebook`                   | Notebook*                 | Create a notebook with Markdown and code cells                                                                                                                | `dashboard.grafana.app/notebooks:create`, `notebooks:create`                                                                                                                                                                                                                                                                                                                                     | `notebooks:*`                                                 |
| `update_notebook`                   | Notebook*                 | Update a notebook, by replacing its spec or with patch operations, preserving labels and annotations, with optional conflict detection                        | `dashboard.grafana.app/notebooks:get`, `dashboard.grafana.app/notebooks:update`, `notebooks:read`, `notebooks:write`                                                                                                                                                                                                                                                                             | `notebooks:*`                                                 |
| `delete_notebook`                   | Notebook*                 | Delete a notebook by UID                                                                                                                                      | `dashboard.grafana.app/notebooks:delete`, `notebooks:delete`                                                                                                                                                                                                                                                                                                                                     | `notebooks:*`                                                 |
| `list_datasources`                  | Datasources               | List datasources                                                                                                                                              | `datasources:read`                                                                                                                                                                                                                                                                                                                                                                               | `datasources:*`                                               |
| `get_datasource`                    | Datasources               | Get a datasource by UID or name                                                                                                                               | `datasources:read`                                                                                                                                                                                                                                                                                                                                                                               | `datasources:uid:prometheus-uid`                              |
| `check_datasources_health`          | Datasources               | Check the health of one or more datasources                                                                                                                   | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `create_datasource`                 | Datasources               | Create a datasource                                                                                                                                           | `datasources:create`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                         | `datasources:*`                                               |
| `update_datasource`                 | Datasources               | Update a datasource                                                                                                                                           | `datasources:read`, `datasources:write`                                                                                                                                                                                                                                                                                                                                                          | `datasources:*` or `datasources:uid:abc123`                   |
| `get_query_schema`                  | Examples                  | Describe the query object of a datasource                                                                                                                     | `datasources:read`                                                                                                                                                                                                                                                                                                                                                                               | `datasources:*`                                               |
| `query_datasource`                  | Data source queries       | Return datasource values without opening a chart                                                                                                              | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:prometheus-uid`                              |
| `query_prometheus`                  | Prometheus                | Query metrics using PromQL without opening a chart                                                                                                            | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:prometheus-uid`                              |
| `render_grafana_app`                | Rendering                 | Run an enabled query tool and display its result in the interactive Grafana App                                                                               | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:*` or `datasources:uid:<uid>`                    |
| `save_chart`                        | Rendering                 | Save a chart of the Grafana App to a dashboard as a new panel                                                                                                 | `dashboard.grafana.app/dashboards:create`, `dashboard.grafana.app/dashboards:get`, `dashboard.grafana.app/dashboards:update`, `dashboard.grafana.app/notebooks:create`, `dashboard.grafana.app/notebooks:get`, `dashboard.grafana.app/notebooks:update`, `dashboards:create`, `dashboards:read`, `dashboards:write`, `datasources:read`, `notebooks:create`, `notebooks:read`, `notebooks:write` | `dashboards:*`, `folders:*` or `folders:uid:xyz789`           |
| `get_chart_options`                 | Rendering                 | List the options of one chart of the Grafana App                                                                                                              | None                                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `list_prometheus_metric_metadata`   | Prometheus                | List metric metadata                                                                                                                                          | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:prometheus-uid`                              |
| `list_prometheus_metric_names`      | Prometheus                | List available metric names                                                                                                                                   | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:prometheus-uid`                              |
| `list_prometheus_label_names`       | Prometheus                | List label names matching a selector                                                                                                                          | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:prometheus-uid`                              |
| `list_prometheus_label_values`      | Prometheus                | List values for a specific label                                                                                                                              | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:prometheus-uid`                              |
| `query_prometheus_histogram`        | Prometheus                | Calculate histogram percentile values                                                                                                                         | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:prometheus-uid`                              |
| `list_incidents`                    | Incident                  | List incidents in Grafana Incident, optionally with their custom field values                                                                                 | `plugins.app:access`                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `create_incident`                   | Incident                  | Create an incident in Grafana Incident, optionally setting custom fields                                                                                      | `plugins.app:access`                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `add_activity_to_incident`          | Incident                  | Add an activity item to an incident in Grafana Incident                                                                                                       | `plugins.app:access`                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `update_incident`                   | Incident                  | Update an incident in Grafana Incident (status, severity, title, or custom fields)                                                                            | `plugins.app:access`                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `get_incident`                      | Incident                  | Get a single incident by ID, including its custom fields                                                                                                      | `plugins.app:access`                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `list_incident_custom_fields`       | Incident                  | List the custom fields configured for incidents, with their types and select options                                                                          | `plugins.app:access`                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `query_loki_logs`                   | Loki                      | Query and retrieve logs using LogQL (either log or metric queries)                                                                                            | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:loki-uid`                                    |
| `list_loki_label_names`             | Loki                      | List all available label names in logs                                                                                                                        | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:loki-uid`                                    |
| `list_loki_label_values`            | Loki                      | List values for a specific log label                                                                                                                          | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:loki-uid`                                    |
| `query_loki_stats`                  | Loki                      | Get statistics about log streams                                                                                                                              | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:loki-uid`                                    |
| `query_loki_patterns`               | Loki                      | Query detected log patterns to identify common structures                                                                                                     | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:loki-uid`                                    |
| `analyze_loki_labels`               | Loki                      | Audit a Loki label strategy (live or static) and optionally diagnose query performance                                                                        | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:loki-uid`                                    |
| `suggest_loki_alloy_label_config`   | Config                    | Generate an Alloy `loki.process` snippet enforcing approved labels                                                                                            | None                                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `query_influxdb`                    | InfluxDB*                 | Query InfluxDB using InfluxQL (v1) or Flux (v2)                                                                                                               | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:influxdb-uid`                                |
| `list_sql_databases`                | SQL*                      | List databases, schemas, or catalogs from a SQL datasource                                                                                                    | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_sql_tables`                   | SQL*                      | List tables in a SQL datasource                                                                                                                               | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `describe_sql_table`                | SQL*                      | Get column schema for a table                                                                                                                                 | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `query_sql`                         | SQL*                      | Execute SQL queries with macro substitution                                                                                                                   | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_cloudwatch_namespaces`        | CloudWatch*               | List available AWS CloudWatch namespaces                                                                                                                      | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_cloudwatch_metrics`           | CloudWatch*               | List metrics in a namespace                                                                                                                                   | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_cloudwatch_dimensions`        | CloudWatch*               | List dimensions for a metric                                                                                                                                  | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_cloudwatch_dimension_values`  | CloudWatch*               | List values for a dimension key                                                                                                                               | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `query_cloudwatch`                  | CloudWatch*               | Execute CloudWatch metric queries                                                                                                                             | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_cloudwatch_log_groups`        | CloudWatch*               | List CloudWatch log groups                                                                                                                                    | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_cloudwatch_log_group_fields`  | CloudWatch*               | List fields discovered in a log group                                                                                                                         | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `query_cloudwatch_logs`             | CloudWatch*               | Execute CloudWatch Logs Insights queries                                                                                                                      | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `search_xray_traces`                | X-Ray*                    | Search X-Ray traces with a filter expression                                                                                                                  | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `get_xray_trace`                    | X-Ray*                    | Get an X-Ray trace as a tree of segments                                                                                                                      | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_cloud_logging_projects`       | Cloud Logging*            | List GCP projects readable by a Google Cloud Logging datasource                                                                                               | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_cloud_logging_buckets`        | Cloud Logging*            | List log buckets in a GCP project                                                                                                                             | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `list_cloud_logging_views`          | Cloud Logging*            | List log views in a log bucket                                                                                                                                | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `query_cloud_logging`               | Cloud Logging*            | Query logs with the Cloud Logging query language                                                                                                              | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `query_azure_log_analytics`         | Azure Monitor*            | Query Azure Log Analytics workspaces with KQL                                                                                                                 | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `query_azure_resource_graph`        | Azure Monitor*            | Query Azure Resource Graph with KQL                                                                                                                           | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `query_azure_monitor_metrics`       | Azure Monitor*            | Query one metric for one Azure resource through the ARM Metrics endpoint                                                                                      | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:*`                                           |
| `query_elasticsearch`               | Elasticsearch/OpenSearch* | Query Elasticsearch or OpenSearch using Lucene syntax or Query DSL                                                                                            | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:datasource-uid`                              |
| `query_quickwit`                    | Quickwit*                 | Query Quickwit using Lucene syntax or Query DSL                                                                                                               | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:quickwit-uid`                                |
| `alerting_rules_read`               | Alerting                  | List and inspect alert rules (list, get, versions)                                                                                                            | `alert.rules.external:read`, `alert.rules:read`, `datasources:read`, `folders:read`                                                                                                                                                                                                                                                                                                              | `folders:*` or `folders:uid:alerts-folder`                    |
| `alerting_rules_write`              | Alerting                  | Create, update and delete Grafana-managed rules, or explicitly create datasource-managed rules                                                                | `alert.provisioning.provenance:write`, `alert.rules.external:read`, `alert.rules.external:write`, `alert.rules:create`, `alert.rules:delete`, `alert.rules:read`, `alert.rules:write`, `datasources:read`, `folders:read`                                                                                                                                                                        | `folders:*`, or `datasources:uid:<uid>` for external creation |
| `alerting_manage_routing`           | Alerting                  | Manage notification policies, contact points, and time intervals                                                                                              | `alert.notifications.external:read`, `alert.notifications.receivers:read`, `alert.notifications.routes:read`, `alert.notifications.time-intervals:read`, `alert.notifications:read`, `datasources:query`, `datasources:read`, `notifications.alerting.grafana.app/routingtrees:get`                                                                                                              | Global scope                                                  |
| `alerting_routing_write`            | Alerting                  | Create Grafana-managed contact points by default, or explicitly create external Alertmanager receivers                                                        | `alert.notifications.external:read`, `alert.notifications.external:write`, `alert.notifications.receivers:create`, `alert.provisioning.provenance:write`, `datasources:read`                                                                                                                                                                                                                     | Global, or `datasources:uid:<uid>` for external creation      |
| `alerting_silences_read`            | Alerting                  | List and inspect alerting silences and notification groups (list_notification_groups, list, get)                                                              | `alert.instances:read`, `alert.silences:read`                                                                                                                                                                                                                                                                                                                                                    | Global scope                                                  |
| `alerting_silences_write`           | Alerting                  | Create, update, and expire alerting silences                                                                                                                  | `alert.instances:create`, `alert.instances:read`, `alert.instances:write`, `alert.silences:create`, `alert.silences:read`, `alert.silences:write`                                                                                                                                                                                                                                                | Global scope                                                  |
| `list_oncall_schedules`             | OnCall                    | List schedules from Grafana OnCall                                                                                                                            | `grafana-irm-app.schedules:read`, `grafana-oncall-app.schedules:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                      | Plugin-specific scopes                                        |
| `get_oncall_shift`                  | OnCall                    | Get details for a specific OnCall shift                                                                                                                       | `grafana-irm-app.schedules:read`, `grafana-oncall-app.schedules:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                      | Plugin-specific scopes                                        |
| `get_current_oncall_users`          | OnCall                    | Get users currently on-call for a specific schedule                                                                                                           | `grafana-irm-app.schedules:read`, `grafana-irm-app.user-settings:read`, `grafana-oncall-app.schedules:read`, `grafana-oncall-app.user-settings:read`, `plugins.app:access`                                                                                                                                                                                                                       | Plugin-specific scopes                                        |
| `list_oncall_teams`                 | OnCall                    | List teams from Grafana OnCall                                                                                                                                | `grafana-irm-app.user-settings:read`, `grafana-oncall-app.user-settings:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                              | Plugin-specific scopes                                        |
| `list_oncall_users`                 | OnCall                    | List users from Grafana OnCall                                                                                                                                | `grafana-irm-app.user-settings:read`, `grafana-oncall-app.user-settings:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                              | Plugin-specific scopes                                        |
| `list_alert_groups`                 | OnCall                    | List alert groups from Grafana OnCall with filtering options                                                                                                  | `grafana-irm-app.alert-groups:read`, `grafana-oncall-app.alert-groups:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                | Plugin-specific scopes                                        |
| `get_alert_group`                   | OnCall                    | Get a specific alert group from Grafana OnCall by its ID                                                                                                      | `grafana-irm-app.alert-groups:read`, `grafana-oncall-app.alert-groups:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                | Plugin-specific scopes                                        |
| `list_oncall_escalation_chains`     | OnCall                    | List escalation chains from Grafana OnCall, or one chain with its ordered escalation policies                                                                 | `grafana-irm-app.escalation-chains:read`, `grafana-oncall-app.escalation-chains:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                      | Plugin-specific scopes                                        |
| `list_oncall_integrations`          | OnCall                    | List integrations from Grafana OnCall, or one integration with its routes                                                                                     | `grafana-irm-app.escalation-chains:read`, `grafana-irm-app.integrations:read`, `grafana-oncall-app.escalation-chains:read`, `grafana-oncall-app.integrations:read`, `plugins.app:access`                                                                                                                                                                                                         | Plugin-specific scopes                                        |
| `list_oncall_outgoing_webhooks`     | OnCall                    | List outgoing webhooks from Grafana OnCall (never returns URLs, headers or credentials)                                                                       | `grafana-irm-app.outgoing-webhooks:read`, `grafana-oncall-app.outgoing-webhooks:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                      | Plugin-specific scopes                                        |
| `update_alert_group`                | OnCall                    | Acknowledge, unacknowledge, resolve, or unresolve an alert group                                                                                              | `grafana-irm-app.alert-groups:read`, `grafana-irm-app.alert-groups:write`, `grafana-oncall-app.alert-groups:read`, `grafana-oncall-app.alert-groups:write`, `plugins.app:access`                                                                                                                                                                                                                 | Plugin-specific scopes                                        |
| `list_pyroscope_label_names`        | Pyroscope                 | List label names matching a selector                                                                                                                          | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:pyroscope-uid`                               |
| `list_pyroscope_label_values`       | Pyroscope                 | List label values matching a selector for a label name                                                                                                        | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:pyroscope-uid`                               |
| `list_pyroscope_profile_types`      | Pyroscope                 | List available profile types                                                                                                                                  | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:pyroscope-uid`                               |
| `query_pyroscope`                   | Pyroscope                 | Query profiles, metrics, or both from Pyroscope                                                                                                               | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:pyroscope-uid`                               |
| `get_assertions`                    | Asserts                   | Get assertion summary for a given entity                                                                                                                      | `plugins.app:access`                                                                                                                                                                                                                                                                                                                                                                             | Plugin-specific scopes                                        |
| `agento11y_manage_conversations`    | Agent Observability*      | List, search, and fetch LLM conversations from Grafana Agent Observability                                                                                    | `grafana-agento11y-app.conversations:read`, `grafana-agento11y-app.data:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                              | N/A                                                           |
| `agento11y_manage_generations`      | Agent Observability*      | Fetch LLM generation details and evaluation scores from Grafana Agent Observability                                                                           | `grafana-agento11y-app.conversations:read`, `grafana-agento11y-app.data:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                              | N/A                                                           |
| `agento11y_manage_agents`           | Agent Observability*      | Read the agent catalog: list agents, get one agent version in full, list version history, and per-version score aggregates                                    | `grafana-agento11y-app.conversations:read`, `grafana-agento11y-app.data:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                              | N/A                                                           |
| `agento11y_manage_evaluators`       | Agent Observability*      | Manage evaluators, evaluator templates, and the judge catalog (list, get, upsert, fork, test, delete)                                                         | `grafana-agento11y-app.conversations:read`, `grafana-agento11y-app.data:read`, `plugins.app:access`; with writes enabled also `grafana-agento11y-app.eval:write`                                                                                                                                                                                                                                 | N/A                                                           |
| `agento11y_manage_eval_rules`       | Agent Observability*      | Manage eval rules and guards (list, get, create, update, preview, delete)                                                                                     | `grafana-agento11y-app.conversations:read`, `grafana-agento11y-app.data:read`, `plugins.app:access`; with writes enabled also `grafana-agento11y-app.eval:write`                                                                                                                                                                                                                                 | N/A                                                           |
| `agento11y_manage_eval_collections` | Agent Observability*      | Manage saved conversations and the collections that group them (list, get, save, create, update, delete, add and remove members)                              | `grafana-agento11y-app.conversations:read`, `grafana-agento11y-app.data:read`, `plugins.app:access`; with writes enabled also `grafana-agento11y-app.eval:write`                                                                                                                                                                                                                                 | N/A                                                           |
| `agento11y_manage_experiments`      | Agent Observability*      | Read offline experiments, their trials, scores, artifact metadata, and filter facets; update and cancel an experiment                                         | `grafana-agento11y-app.conversations:read`, `grafana-agento11y-app.data:read`, `plugins.app:access`; with writes enabled also `grafana-agento11y-app.eval:write`                                                                                                                                                                                                                                 | N/A                                                           |
| `agento11y_manage_test_suites`      | Agent Observability*      | Manage the test suites that offline experiments run against, their versions, and their test cases (list, get, create, update, draft, publish, upsert, delete) | `grafana-agento11y-app.conversations:read`, `grafana-agento11y-app.data:read`, `plugins.app:access`; with writes enabled also `grafana-agento11y-app.eval:write`                                                                                                                                                                                                                                 | N/A                                                           |
| `ask_assistant`                     | Assistant*                | Send a prompt to Grafana Assistant and return the full text reply (multi-turn via `contextId`)                                                                | `grafana-assistant-app.chats:access`, `plugins.app:access`                                                                                                                                                                                                                                                                                                                                       | Plugin-specific scopes                                        |
| `list_dbo11y_instances`             | Database Observability*   | List monitored MySQL/PostgreSQL instances with their collector labels (metadata only), filterable by label                                                    | `datasources:query`, `datasources:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                                                    | `plugins:id:grafana-dbo11y-app`, `datasources:uid:*`          |
| `get_dbo11y_instance`               | Database Observability*   | Get one instance's current RED rollup and AWS CPU utilization                                                                                                 | `datasources:query`, `datasources:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                                                    | `plugins:id:grafana-dbo11y-app`, `datasources:uid:*`          |
| `get_dbo11y_instance_detail`        | Database Observability*   | Get an instance's session state or its wait events (via `operation` param)                                                                                    | `datasources:query`, `datasources:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                                                    | `plugins:id:grafana-dbo11y-app`, `datasources:uid:*`          |
| `list_dbo11y_top_queries`           | Database Observability*   | List an instance's statements ranked by database load                                                                                                         | `datasources:query`, `datasources:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                                                    | `plugins:id:grafana-dbo11y-app`, `datasources:uid:*`          |
| `get_dbo11y_query_detail`           | Database Observability*   | Get samples, explain_plan, wait_events, schema, or timeline for one query (via `operation` param)                                                             | `datasources:query`, `datasources:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                                                    | `plugins:id:grafana-dbo11y-app`, `datasources:uid:*`          |
| `list_dbo11y_recommendations`       | Database Observability*   | List the recommendations raised about monitored instances and queries, filterable by status, severity, type and instance                                      | `datasources:query`, `datasources:read`, `plugins.app:access`                                                                                                                                                                                                                                                                                                                                    | `plugins:id:grafana-dbo11y-app`, `datasources:uid:*`          |
| `error_tracking_projects_read`      | Error Tracking*           | List, get, and read the timeline, releases, environments, transactions, and fields of Error Tracking projects                                                 | `error-tracking.ext.grafana.app/projects:get`, `error-tracking.ext.grafana.app/projects:list`, `plugins.app:access`                                                                                                                                                                                                                                                                              | N/A                                                           |
| `error_tracking_projects_write`     | Error Tracking*           | Create and update Error Tracking projects                                                                                                                     | `error-tracking.ext.grafana.app/projects:create`, `error-tracking.ext.grafana.app/projects:list`, `error-tracking.ext.grafana.app/projects:patch`, `plugins.app:access`                                                                                                                                                                                                                          | N/A                                                           |
| `error_tracking_errors_read`        | Error Tracking*           | List, summarize, and inspect errors, and read their timeline, fields, activity, assignees, users, and events                                                  | `error-tracking.ext.grafana.app/projects:get`, `error-tracking.ext.grafana.app/projects:list`, `plugins.app:access`                                                                                                                                                                                                                                                                              | N/A                                                           |
| `error_tracking_errors_write`       | Error Tracking*           | Change the status of errors, mark them reviewed, assign them, and add, edit, and delete comments                                                              | `error-tracking.ext.grafana.app/projects:create`, `error-tracking.ext.grafana.app/projects:delete`, `error-tracking.ext.grafana.app/projects:get`, `error-tracking.ext.grafana.app/projects:list`, `error-tracking.ext.grafana.app/projects:patch`, `error-tracking.ext.grafana.app/projects:update`, `plugins.app:access`                                                                       | N/A                                                           |
| `error_tracking_sourcemaps_read`    | Error Tracking*           | List a project's source maps and check the method name status of a release                                                                                    | `error-tracking.ext.grafana.app/projects:get`, `error-tracking.ext.grafana.app/projects:list`, `plugins.app:access`                                                                                                                                                                                                                                                                              | N/A                                                           |
| `error_tracking_sourcemaps_write`   | Error Tracking*           | Delete a release's source maps, or one file of them                                                                                                           | `error-tracking.ext.grafana.app/projects:delete`, `error-tracking.ext.grafana.app/projects:list`, `plugins.app:access`                                                                                                                                                                                                                                                                           | N/A                                                           |
| `error_tracking_heatmaps_read`      | Error Tracking*           | List and get heatmaps, read their event counts per custom field value and day or hour, and split a cell by project                                            | `error-tracking.ext.grafana.app/heatmaps:get`, `error-tracking.ext.grafana.app/heatmaps:list`, `plugins.app:access`                                                                                                                                                                                                                                                                              | N/A                                                           |
| `error_tracking_heatmaps_write`     | Error Tracking*           | Create, update, and delete heatmaps                                                                                                                           | `error-tracking.ext.grafana.app/heatmaps:create`, `error-tracking.ext.grafana.app/heatmaps:delete`, `error-tracking.ext.grafana.app/heatmaps:list`, `error-tracking.ext.grafana.app/heatmaps:patch`, `error-tracking.ext.grafana.app/projects:list`, `plugins.app:access`                                                                                                                        | N/A                                                           |
| `generate_deeplink`                 | Navigation                | Generate accurate deeplink URLs for Grafana resources                                                                                                         | None                                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `get_annotations`                   | Annotations               | Fetch annotations with filters                                                                                                                                | `annotations:read`                                                                                                                                                                                                                                                                                                                                                                               | `annotations:*` or `annotations:id:123`                       |
| `create_annotation`                 | Annotations               | Create a new annotation (standard or Graphite format)                                                                                                         | `annotations:create`                                                                                                                                                                                                                                                                                                                                                                             | `annotations:*`                                               |
| `update_annotation`                 | Annotations               | Update specific fields of an annotation (partial update)                                                                                                      | `annotations:read`, `annotations:write`                                                                                                                                                                                                                                                                                                                                                          | `annotations:*`                                               |
| `delete_annotation`                 | Annotations               | Delete an annotation by ID                                                                                                                                    | `annotations:delete`                                                                                                                                                                                                                                                                                                                                                                             | `annotations:*`                                               |
| `get_annotation_tags`               | Annotations               | List annotation tags with optional filtering                                                                                                                  | `annotations:read`                                                                                                                                                                                                                                                                                                                                                                               | `annotations:*`                                               |
| `list_snapshots`                    | Snapshot                  | List dashboard snapshots with optional query and limit filters                                                                                                | `snapshots:read`                                                                                                                                                                                                                                                                                                                                                                                 | N/A                                                           |
| `get_snapshot`                      | Snapshot                  | Get snapshot metadata and dashboard payload by snapshot key                                                                                                   | None                                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `create_snapshot`                   | Snapshot                  | Create a dashboard snapshot from a full dashboard payload                                                                                                     | `dashboards:read`, `snapshots:create`                                                                                                                                                                                                                                                                                                                                                            | `dashboards:uid:abc123`                                       |
| `delete_snapshot`                   | Snapshot                  | Delete a dashboard snapshot by snapshot key                                                                                                                   | `dashboards:write`, `snapshots:delete`                                                                                                                                                                                                                                                                                                                                                           | `dashboards:uid:abc123`                                       |
| `get_panel_image`                   | Rendering                 | Render a stored dashboard or panel, a provisioning preview, or an ad-hoc Explore view as a PNG image                                                          | `dashboards:read`, `datasources:explore`, `datasources:query`, `datasources:read`, `provisioning.repositories:read`                                                                                                                                                                                                                                                                              | `dashboards:uid:abc123`                                       |
| `list_provisioning_repositories`    | Provisioning              | List provisioning repositories (e.g. git-sync sources) with their source URL, branch, sync state, and health                                                  | `provisioning.grafana.app/repositories:list`, `provisioning.repositories:read`                                                                                                                                                                                                                                                                                                                   | N/A                                                           |
| `validate_provisioning_file`        | Provisioning              | Dry-run-apply a file from a provisioning repository and report admission validation errors                                                                    | `dashboard.grafana.app/dashboards:get`, `dashboards:read`, `folder.grafana.app/folders:get`, `folders:read`, `provisioning.grafana.app/repositories:get`, `provisioning.repositories:read`                                                                                                                                                                                                       | N/A                                                           |
| `search_docs`                       | Docs                      | Search Grafana documentation or list product groups (omit query to list products)                                                                             | None                                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `get_doc`                           | Docs                      | Fetch a documentation page; set outline_only for headings, or section for bounded retrieval                                                                   | None                                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `search_tempo_traces`               | Tempo                     | Search traces with TraceQL                                                                                                                                    | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:tempo-uid`                                   |
| `query_tempo_metrics`               | Tempo                     | Compute metrics from traces with TraceQL                                                                                                                      | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:tempo-uid`                                   |
| `get_tempo_trace`                   | Tempo                     | Fetch a trace by ID                                                                                                                                           | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:tempo-uid`                                   |
| `diff_tempo_traces`                 | Tempo                     | Compare two traces                                                                                                                                            | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:tempo-uid`                                   |
| `query_tempo_exceptions`            | Tempo                     | Group exception messages from error spans                                                                                                                     | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:tempo-uid`                                   |
| `list_tempo_attribute_names`        | Tempo                     | List span and resource attribute names                                                                                                                        | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:tempo-uid`                                   |
| `list_tempo_attribute_values`       | Tempo                     | List values for a trace attribute                                                                                                                             | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:tempo-uid`                                   |
| `get_tempo_traceql_docs`            | Tempo                     | Get TraceQL documentation                                                                                                                                     | None                                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `query_graphite`                    | Graphite*                 | Query Graphite metrics                                                                                                                                        | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:graphite-uid`                                |
| `query_graphite_density`            | Graphite*                 | Query Graphite metric density                                                                                                                                 | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:graphite-uid`                                |
| `list_graphite_metrics`             | Graphite*                 | List Graphite metrics                                                                                                                                         | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:graphite-uid`                                |
| `list_graphite_tags`                | Graphite*                 | List Graphite tags                                                                                                                                            | `datasources:query`, `datasources:read`                                                                                                                                                                                                                                                                                                                                                          | `datasources:uid:graphite-uid`                                |
| `get_plugin`                        | Plugins                   | Get an installed plugin                                                                                                                                       | `plugins.app:access`                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `search_plugin_information`         | Plugins                   | Search the grafana.com plugin catalog                                                                                                                         | None                                                                                                                                                                                                                                                                                                                                                                                             | N/A                                                           |
| `install_plugin`                    | Plugins                   | Install a plugin                                                                                                                                              | `plugins:install`                                                                                                                                                                                                                                                                                                                                                                                | N/A                                                           |
| `grafana_api_request`               | API                       | Call a Grafana HTTP API endpoint                                                                                                                              | None                                                                                                                                                                                                                                                                                                                                                                                             | Depends on the endpoint                                       |

_* Disabled by default. Add category to `--enabled-tools` to enable._

The `render_grafana_app` tool displays metrics and traces in compatible MCP hosts when the rendering and corresponding query categories are enabled. Source query tools return text and structured data for analysis. See [MCP Apps](docs/mcp-apps.md) for setup and library embedding.

## CLI Flags Reference

The `mcp-grafana` binary supports various command-line flags for configuration:

**Transport Options:**
- `-t, --transport`: Transport type (`stdio`, `sse`, or `streamable-http`) - default: `stdio`
- `--address`: The host and port for SSE/streamable-http server - default: `localhost:8000`
- `--base-path`: Base path for the SSE/streamable-http server. `/healthz` and `/metrics` are always served at the server root, not under this prefix — they're internal-only endpoints for probes and scrapers, and keeping them off the application prefix makes it easier to expose the API through a reverse proxy without also exposing them
- `--endpoint-path`: Endpoint path for the streamable-http server, appended to `--base-path` - default: `/mcp`
- `--sse-keepalive`: Interval between ping requests sent to each SSE client, so reverse proxies and load balancers do not close an idle event stream (which ends the session). Set it below the proxy's idle timeout, e.g. `30s` behind ingress-nginx's default 60s `proxy-read-timeout`. A client is disconnected after 3 pings in a row go unanswered for half the interval each. Accepts Go duration strings, minimum `1s` - default: `0` (disabled). Only applies to `--transport sse`
- `--server-name`: Server name used in the MCP handshake and OTel `service.name` - default: `mcp-grafana`. Overrides `GRAFANA_MCP_SERVER_NAME` env var
- `--instructions-append`: Text appended to the server instructions returned to MCP clients on initialize, so every connecting agent sees it

When `--address` uses port `0`, the operating system allocates a free port and the server atomically writes the bound address to `mcp-grafana-address` in its working directory. The file is created with mode `0600`.

> [!NOTE]
> Over SSE, per-request headers do not reach tool calls: `X-Grafana-Service-Account-Token` / `X-Grafana-API-Key`, `X-Grafana-Org-Id`, and headers listed in `GRAFANA_FORWARD_HEADERS` have no effect, tool calls use the server's environment credentials, and `X-Grafana-URL` overrides do not work. Use streamable-http when each caller needs its own Grafana URL, credentials, or organization.

> Progress notifications from long-running tools such as `ask_assistant` are sent over stdio and SSE. Over streamable-http they are not delivered yet: the server answers each request with a single JSON response, so there is no stream to carry them.

**HTTP Transport Security (SSE / streamable-http only):**

`Host`/`Origin` validation is enforced on *every* route on the MCP listener — `/sse`, `/mcp`, and `/healthz` / `/metrics` when they share that listener — so a DNS-rebinding browser cannot reach any of them. Stdio transport is unaffected. `--healthz-address` and `--metrics-address` start a separate listener that is not wrapped.

- `--allowed-hosts`: Comma-separated allowlist of `Host` header values. Defaults to loopback variants of `--address` (e.g. `localhost:8000,127.0.0.1:8000,[::1]:8000`). A value that parses to empty (unset, `,`, ` , `, etc.) also falls back to the defaults so a typo cannot silently disable the check. Requests with a `Host` header outside the allowlist are rejected with `403`. Pass `*` to disable `Host` validation — only safe when a trusted reverse proxy validates `Host`. K8s `httpGet` probes and external `/metrics` scrapes will need either an explicit hostname in this list, `*`, a `tcpSocket` probe, or a separate port (`--healthz-address` / `--metrics-address`).
- `--allowed-origins`: Comma-separated allowlist of `Origin` header values. Empty by default — any request that carries an `Origin` header is rejected (browsers always send one for cross-origin requests, and no browser should be calling this server directly). Set to an explicit list to permit browser-based clients, or `*` to disable the check.
- `--allow-grafana-url-override`: Enable `X-Grafana-URL` selection. Falls back to `GRAFANA_ALLOW_URL_OVERRIDE`; disabled by default. Without an allowlist, callers can select any HTTP(S) URL the server can reach.
- `--allowed-grafana-urls`: Optional comma-separated exact Grafana base URL allowlist for URL overrides. Falls back to `GRAFANA_ALLOWED_URLS`. Requires `--allow-grafana-url-override`; an explicit empty flag disables an inherited list.

**Caller Authentication (SSE / streamable-http only):**

Optionally require MCP clients to authenticate *to the server*. This is separate from the credentials the server uses to reach Grafana. Stdio is unaffected.

- `--server-auth-token`: Bearer token callers must send as `Authorization: Bearer <token>` (or in the header set with `--server-auth-header`). Falls back to the `MCP_GRAFANA_SERVER_TOKEN` environment variable. When set, requests without a valid token are rejected with `401` before any tool runs. Prefer the env var so the secret isn't visible in the process arguments. To accept more than one token, repeat the flag or give a comma-separated list, for example `MCP_GRAFANA_SERVER_TOKEN=<old>,<new>`. A request passes if it carries any of them, so you can rotate the token without an outage: add the new token, move callers to it, then remove the old one.
- `--server-auth-header`: Header the caller token is read from. Falls back to the `MCP_GRAFANA_SERVER_AUTH_HEADER` environment variable, then to `Authorization`. `Authorization` takes `Bearer <token>` only. Any other header takes the raw token or `Bearer <token>`, which leaves `Authorization` free for a user's own credential. The header must not be in `GRAFANA_FORWARD_HEADERS`, and it must be sent once (a repeated custom header gets `401`).

Caller authentication is enforced only when `--server-auth-token` is set. When it isn't and the server binds a non-loopback address, the server **starts but logs a security error** — emitted at the `error` log level so it isn't hidden by `--log-level` (loopback and stdio are unaffected); a future major release will make that a startup error. Use TLS (or TLS termination) whenever caller auth is enabled on a non-loopback address. When caller auth is enabled, the validated `Authorization` header is stripped before requests reach Grafana; combining `--server-auth-token` with `GRAFANA_FORWARD_HEADERS=Authorization` is rejected at startup. With `--server-auth-header`, the same rule applies to that header instead.

**Per-user mode and tool call log:**

- `--require-user-credentials`: Every call must run as its own Grafana user. Falls back to `GRAFANA_REQUIRE_USER_CREDENTIALS`. Streamable-http only.
  - The server refuses to start if `GRAFANA_SERVICE_ACCOUNT_TOKEN`, `GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE`, `GRAFANA_API_KEY`, `GRAFANA_USERNAME` or `GRAFANA_PASSWORD` is set, or if `GRAFANA_EXTRA_HEADERS` sets `Authorization`, `Cookie`, a Grafana token header, one of `--user-identity-headers` or any header listed in `GRAFANA_FORWARD_HEADERS`. It also refuses `GRAFANA_URL` with `user:password@` (the HTTP client sends it as basic auth) and `--tls-cert-file` or `--tls-key-file` (a client certificate is one shared identity). The error names the variable or header, never the value.
  - A request is rejected with `401` unless it carries its own credential: `X-Grafana-Service-Account-Token`, basic auth, or a forwarded (listed in `GRAFANA_FORWARD_HEADERS`) `Authorization`, `Cookie` or `--user-identity-headers` header. Other forwarded headers, such as `traceparent`, do not count. The missing-credential `401` carries no `WWW-Authenticate` challenge.
  - When a forwarded `Authorization` bearer JWT is the only credential and it has reached its `exp`, the request is rejected with `401` and `WWW-Authenticate: Bearer error="invalid_token"`, so an OAuth client refreshes it. The signature is not checked here: Grafana still verifies the token.
- `--user-identity-headers`: Comma-separated forwarded headers that identify the user in per-user mode, for example your Grafana auth proxy header `X-WEBAUTH-USER`. Each must also be in `GRAFANA_FORWARD_HEADERS`. Falls back to `GRAFANA_USER_IDENTITY_HEADERS`. The MCP port must be reachable only through the proxy that sets and overwrites these headers. If Grafana's `auth_proxy.whitelist` includes the MCP server, anyone who can reach the port directly can send `X-WEBAUTH-USER: admin` and act as admin. `--server-auth-token` helps.
- `--log-tool-calls`: Log one line at `info` per tool call, including failed ones, with the caller's Grafana identity from `/api/user`. Falls back to `GRAFANA_LOG_TOOL_CALLS`. For ordinary calls, the identity is cached for 5 minutes on the cached client, so it is per credential and forwarded headers. On-behalf-of calls fetch the identity for each call. `identity_cached` is `true` when the identity came from the cache and `false` for a fresh or unsuccessful lookup. When the profile includes a `uid`, the log records it as `grafana_uid`. This distinguishes service accounts even when `user_id` is `0`. Tool arguments and credentials are never logged; `datasource_uid` is added when the tool takes a `datasourceUid`, and `override=true` when the caller chose the target with `X-Grafana-URL` (then `grafana_user` is whatever that target answered).

```text
level=INFO msg="Tool call" tool=query_prometheus grafana_user=jane user_id=42 org_id=1 result=ok identity_status=200 identity_cached=false duration=84ms datasource_uid=prom-main
```

`status` is the HTTP status of the `/api/user` lookup (`401` with an empty `grafana_user` when Grafana rejects the caller, `0` when Grafana could not be reached). `result` is `ok` or `error` for the tool call itself.

- `--filter-tools-by-permissions`: Leave a tool out of `tools/list` when it declares required Grafana actions (the tool table lists them) and the caller holds none of them in the connection's org, as `/api/access-control/user/permissions` reports. Falls back to `GRAFANA_FILTER_TOOLS_BY_PERMISSIONS`.
  - One held action is enough to keep a tool, because a tool declares every action its calls may need, including alternatives a route accepts. So a write tool that also declares a read action, such as `create_folder` with `folders:read`, stays visible to a Viewer. Use `--disable-write` to remove every write tool.
  - The caller's actions are cached for 1 minute on the cached client, so per credential and forwarded headers. Over SSE, which doesn't pass per-request credentials, they're the server's configured credentials.
  - When the lookup fails, for example on a Grafana without the endpoint, the full list is returned. With `--dynamic-multi-org` nothing is filtered, because a call may target another org.
  - Tool calls are unaffected: Grafana still refuses what the caller may not do.

**Grafana URL overrides (streamable-http only):**

> [!WARNING]
> URL overrides let MCP callers select outbound HTTP(S) destinations. An allowlist limits URLs but does not authenticate callers or bind tokens to targets.
>
> Deploy behind an authenticating proxy that authorizes each target, replaces client-supplied URL and token headers, and supplies the matching token. Restrict the server's outbound network access to approved destinations.
>
> Without an allowlist, a fake request token can cause requests to any reachable HTTP(S) service, including internal and metadata services.

Set `GRAFANA_ALLOW_URL_OVERRIDE=true` (or `--allow-grafana-url-override`) to enable selection for a large fleet. To restrict destinations, also set `GRAFANA_ALLOWED_URLS=https://one.example.com,https://two.example.com/grafana` (or `--allowed-grafana-urls`).

Send these headers on each MCP request that selects a target:

```http
X-Grafana-URL: https://one.example.com
X-Grafana-Service-Account-Token: <token for one.example.com>
```

If `--server-auth-token` is configured, also send `Authorization: Bearer <MCP caller token>`, or the token in the header set with `--server-auth-header`. This authenticates to the MCP server and is separate from `X-Grafana-Service-Account-Token`, which is for the selected Grafana instance. Your proxy can send a different Grafana token for each instance; the server never shares one configured token across them. The deprecated `X-Grafana-API-Key` header also works. A URL header without a request Grafana token is rejected. Use TLS for incoming requests because they carry tokens.

The allowlist matches exact base URLs, including scheme, port, and path; wildcards are not supported. Grafana authentication is not an SSRF defense.

For a selected URL, the server does not use `GRAFANA_SERVICE_ACCOUNT_TOKEN`, `GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE`, `GRAFANA_API_KEY`, environment basic authentication, `GRAFANA_EXTRA_HEADERS`, or client certificates. TLS verification remains enabled even if `--tls-skip-verify` is set; a configured CA file still applies. Headers explicitly forwarded from that request still apply. Redirects and other Grafana API requests outside the selected base URL are blocked. Requests without `X-Grafana-URL` retain the usual `GRAFANA_URL` and environment credential behavior. This option applies to streamable HTTP only. It does not work over SSE, which does not pass per-request headers to tool calls; a selected URL there is used without the caller's token, so the calls fail.

**Debug and Logging:**
- `--debug`: Enable debug mode for detailed HTTP request/response logging
- `--log-level`: Log level (`debug`, `info`, `warn`, `error`) - default: `info`

**Grafana Client Options:**
- `--grafana-timeout`: Time limit for requests made by the Grafana client. Accepts Go duration strings (e.g., `10s`, `500ms`) - default: `30s`
- `--allow-cross-origin-redirects`: Allow outbound Grafana clients to follow redirects to a different scheme, host, or port. Defaults to false; `GRAFANA_ALLOW_CROSS_ORIGIN_REDIRECTS` is the environment fallback. Enabling this can send Grafana credentials to the redirect target. Request-selected Grafana URLs remain pinned to their selected target.
- `--include-args-in-spans`: Include tool call arguments in OpenTelemetry spans. Only enable in non-production environments or when arguments are known not to contain PII - default: `false`

**Observability:**
- `--metrics`: Enable Prometheus metrics endpoint at `/metrics`
- `--metrics-address`: Separate address for metrics server (e.g., `:9090`). If empty, metrics are served on the main server
- `--healthz-address`: Separate address for `/healthz` (e.g., `:8080`). If empty, `/healthz` is served on the main server. Shares a listener with `--metrics-address` when the two addresses match. Side listeners skip Host/Origin validation.
- `--slow-request-threshold`: Log an event when any MCP request (tool invocation, list, resource read, etc.) takes longer than this duration. Accepts Go duration strings (e.g., `500ms`, `5s`). Default `0` disables slow-request logging. See the [Slow-request logging](#slow-request-logging) section.
- `--slow-request-log-level`: Log level for slow-request events (`info` or `warn`) - default: `warn`.

**Anonymous Usage Statistics:**
- `--usage-stats`: Anonymous usage statistics reporting: `enabled`, `disabled`, or `log` (print the report that would be sent to stderr and send nothing). Overrides the `GRAFANA_USAGE_STATS` env var, which in turn overrides `DO_NOT_TRACK`; any unrecognised value disables reporting. See the [Anonymous usage statistics](#anonymous-usage-statistics) section.

**Tool Configuration:**
- `--config`: Path to a YAML file that selects tools, as an alternative to the tool flags below. Tool flags that you set explicitly override the file. `--enable-write-tools` and `--enable-query` are the exception: they add to the file's `allow` list instead of replacing it. Env fallback: `GRAFANA_MCP_CONFIG`. See [Select tools with a configuration file](docs/sources/configure/enable-and-disable-tools.md#select-tools-with-a-configuration-file).
- `--enabled-tools`: Comma-separated list of enabled categories - default: all categories except `admin`, `agento11y`, `assistant`, `athena`, `azuremonitor`, `clickhouse`, `cloudlogging`, `cloudwatch`, `dbo11y`, `elasticsearch`, `errortracking`, `graphite`, `quickwit`, `runpanelquery`, `snowflake`, and `xray`. To enable disabled categories, add them to the list (e.g., `"search,datasource,...,snowflake"`)
- `--datasource-max-concurrent-queries` sets a per-process query slot limit for each Grafana URL, org and datasource UID. Default `0` disables the limit. Overrides `GRAFANA_DATASOURCE_MAX_CONCURRENT_QUERIES`.
- `--datasource-queue-timeout` sets the maximum wait for a slot (default `30s`). Set it to `0` to reject immediately. On `datasource_busy`, back off or run queries sequentially. See [datasource query limits](docs/sources/configure/command-line-flags.md#limit-concurrent-datasource-queries) for batch accounting and coverage.
- `--max-loki-log-limit`: Maximum number of log lines returned per `query_loki_logs` call - default: `100`. Note: Set this at least 1 below Loki's server-side `max_entries_limit_per_query` to allow truncation detection (the tool requests `limit+1` internally to detect if more data exists).
- `--max-loki-response-bytes`: Byte budget for the log entries in one `query_loki_logs` result - default: `16384` (16 KiB). Lines longer than 2 KiB are clipped, entries past the budget are dropped, `resultsTruncated` is set, and the result's hints say how to narrow the query.
- `--loki-guardrail-mode`: Loki query cost guardrail for `query_loki_logs` - default: `off`. Loki does not enforce `max_query_bytes_read` on log queries without a line filter, so a broad selector over a wide range can scan terabytes; the guardrail requires a selective stream selector, caps the effective time range (including range-vector durations like `[30d]`), and pre-checks Loki's index/stats byte estimate before running the query. `shadow` logs queries that would be blocked but lets them run (it still pays the index/stats round trip); `enforce` rejects them with rewrite guidance the LLM can act on. On VictoriaLogs the guardrail applies only to selector-shaped (`{...}`) queries — when no selector parses (the normal brace-less LogsQL shape), the query passes through entirely, and the byte-budget check never applies (no cheap index estimate). Env fallback: `GRAFANA_LOKI_GUARDRAIL_MODE`.
- `--loki-guardrail-max-bytes`: Maximum bytes a single `query_loki_logs` call may scan, estimated via Loki's index/stats API - default: `107374182400` (100 GiB). `0` disables the byte-budget check. Env fallback: `GRAFANA_LOKI_GUARDRAIL_MAX_BYTES`.
- `--loki-guardrail-on-estimate-failure`: What the Loki guardrail does when it cannot assess a query (no stream selector it understands, or the index/stats estimate failed) - default: `allow`. `allow` runs the query; `block` rejects it in `enforce` mode. `block` has no effect on VictoriaLogs, where such queries always run. Only applies when the guardrail is not `off`. Env fallback: `GRAFANA_LOKI_GUARDRAIL_ON_ESTIMATE_FAILURE`.
- `--loki-guardrail-max-range`: Maximum effective time range for a single `query_loki_logs` call, including range-vector durations - default: `24h`. Accepts Go duration strings. `0` disables the range check. Env fallback: `GRAFANA_LOKI_GUARDRAIL_MAX_RANGE`.
- `--prometheus-guardrail-mode`: Prometheus query guardrail for `query_prometheus`, `query_prometheus_histogram`, the Prometheus queries of `run_panel_query`, and `query_datasource` for `prometheus` and `grafana-*prometheus-datasource` - default: `off`. The guardrail caps the effective time range of a query and the number of points per series it requests, before the query reaches the datasource. An independent opt-in selector policy can require a non-empty positive label constraint beyond the metric name in every vector selector; see [selector policy](docs/sources/configure/command-line-flags.md#prometheus-selector-policy) for examples and limits. `shadow` logs queries that would be blocked but lets them run; `enforce` rejects them with rewrite guidance the LLM can act on (`run_panel_query` reports it in the result's `errors` entry for that panel). Env fallback: `GRAFANA_PROMETHEUS_GUARDRAIL_MODE`.
- `--prometheus-guardrail-require-selective-labels`: Require each vector selector to include a non-empty positive label constraint beyond the metric name. Default: `false`; independent of the range and points budgets, including when both are `0`. Only applies when the guardrail mode is not `off`. Env fallback: `GRAFANA_PROMETHEUS_GUARDRAIL_REQUIRE_SELECTIVE_LABELS`. Explicit CLI values, including `false`, override the environment.
- `--prometheus-guardrail-max-range`: Maximum effective time range for a single PromQL query - default: `192h`. The effective range is the query's own time range (zero for instant queries) plus the longest range-vector or subquery window in the expression, where nested subquery ranges add up, so `max_over_time(rate(x[5m])[30d:1m])` reads 30d5m. Accepts Go duration strings, so write `192h`, not `8d`. `0` disables the range check. Env fallback: `GRAFANA_PROMETHEUS_GUARDRAIL_MAX_RANGE`.
- `--prometheus-guardrail-max-points`: Maximum points per series a range query may request, `floor(range / step) + 1` - default: `11000`, Prometheus' own per-series limit. The guidance names the smallest `stepSeconds` that fits. `0` disables the points check. Env fallback: `GRAFANA_PROMETHEUS_GUARDRAIL_MAX_POINTS`.
- `--prometheus-guardrail-max-metric-cardinality`: Opt-in TSDB scope policy. Default: `0` (disabled). An exact metric name reported above this series-count threshold requires a non-empty exact matcher on a configured scope label. Only active when the mode is not `off`. Env fallback: `GRAFANA_PROMETHEUS_GUARDRAIL_MAX_METRIC_CARDINALITY`.
- `--prometheus-guardrail-cardinality-cache-ttl`: Lifetime of cached TSDB snapshots. Default: `10m`; `0` also uses `10m`. Env fallback: `GRAFANA_PROMETHEUS_GUARDRAIL_CARDINALITY_CACHE_TTL`.
- `--prometheus-guardrail-cardinality-scope-labels`: Comma-separated labels whose non-empty exact matchers satisfy the cardinality policy. Default: `job,instance,namespace,pod,service,cluster`; empty uses these defaults. `__name__` is not allowed. Env fallback: `GRAFANA_PROMETHEUS_GUARDRAIL_CARDINALITY_SCOPE_LABELS`. Explicit CLI settings override the corresponding environment variables.

  Limits of the Prometheus guardrail: the points check budgets the requested resolution, not the number of series, samples, or subquery evaluations, and Grafana may align the range or widen the step. `offset` and `@` modifiers are ignored. Grafana macros such as `$__rate_interval` and `$__range` are filled in before the expression is measured, with the values Grafana uses (`$__rate_interval` is four times the step). Expressions the guardrail still cannot parse (for example ones with dashboard variables such as `$window`, or syntax only another dialect accepts) are checked against the query's own time range and step only, and run otherwise. `run_panel_query` has no step parameter, so it widens its 1-minute step for long ranges to stay within 11000 points, as Grafana does, or within a lower `--prometheus-guardrail-max-points` in `enforce` mode.
- `--prometheus-enforced-matchers`: PromQL label matchers AND-ed into every native-Prometheus query to restrict which series can be read (e.g. `environment=~"prod|staging"`). Requires `--disable-api`. See [Prometheus query enforcement](#prometheus-query-enforcement).
- `--loki-enforced-matchers`: LogQL label matchers AND-ed into every native-Loki query to restrict which log streams can be read (e.g. `environment=~"prod|staging"`). Requires `--disable-api`. See [Loki query enforcement](#loki-query-enforcement).
- `--loki-label-enumeration-fallback`: What the label-enumeration tools do when negative enforced matchers can't scope them: `reject` (default) or `unfiltered`. See [Loki query enforcement](#loki-query-enforcement).
- `--dashboard-schema`: Set to `v2` to make `update_dashboard` reject a classic v1 (`panels[]`) body that would create a new dashboard when Grafana serves dashboard schema v2; the error carries a minimal v2 body to retry with. `save_chart` creates its new dashboards as v2. Existing v1 dashboards stay editable, and a Grafana without v2 is unaffected. Default: empty (no change). Env fallback: `GRAFANA_DASHBOARD_SCHEMA`.
- `--dynamic-multi-org`: Allow tool calls to select a Grafana organization per call via an optional `orgId` argument. Off by default. See [Dynamic (per-call) organization selection](#dynamic-per-call-organization-selection).
- `--confirm-destructive`: Ask the user for approval, through MCP elicitation, before running a tool annotated as destructive. Calls from clients that cannot ask are refused. Off by default. See [Confirm destructive tools](docs/sources/configure/command-line-flags.md#confirm-destructive-tools).
- `--disable-search`: Disable search tools
- `--disable-datasource`: Disable datasource tools
- `--disable-incident`: Disable incident tools
- `--disable-prometheus`: Disable prometheus tools
- `--disable-write`: Disable write tools (create/update operations). Direct and charted `query_datasource` calls support only instant and range queries against Prometheus datasources: plugin type `prometheus`, or Amazon or Azure Managed Prometheus (`grafana-amazonprometheus-datasource` or `grafana-azureprometheus-datasource`).
- `--disable-query`: Disable query tools (tools that execute a query against a datasource); metadata and discovery tools stay available
- `--enable-query`: Under `--disable-write`, restore unrestricted `query_datasource` execution and the raw-SQL tools (`query_sql`, `query_influxdb`). `--disable-query` takes precedence.
- `--enable-write-tools`: Comma separated list of individual tool names to keep registered even under `--disable-write`, for tools whose write behavior is scoped enough to opt back in independently. It works for every tool `--disable-write` removes, and for a tool with a read-only variant it keeps the full one. Has no effect on a tool whose whole category is disabled, and `--disable-query` still removes query tools. For example, `--enable-write-tools=generate_deeplink` keeps URL shortening (`shorten=true`) working under `--disable-write`, and `--enable-write-tools=alerting_rules_write` allows alert rule changes without enabling other write tools.
- `--disable-loki`: Disable loki tools
- `--disable-elasticsearch`: Disable elasticsearch and opensearch tools
- `--disable-quickwit`: Disable quickwit tools
- `--disable-influxdb`: Disable InfluxDB tools
- `--disable-alerting`: Disable alerting tools
- `--disable-dashboard`: Disable dashboard tools
- `--disable-folder`: Disable folder tools
- `--disable-notebooks`: Disable notebook tools
- `--disable-oncall`: Disable oncall tools
- `--disable-asserts`: Disable asserts tools
- `--disable-admin`: Disable admin tools
- `--disable-pyroscope`: Disable pyroscope tools
- `--disable-navigation`: Disable navigation tools
- `--disable-tempo`: Disable Tempo tracing tools. The deprecated alias `--disable-proxied` also works.
- `--disable-annotations`: Disable annotation tools
- `--disable-rendering`: Disable rendering tools (panel/dashboard image export)
- `--disable-snapshot`: Disable snapshot tools
- `--disable-cloudwatch`: Disable CloudWatch tools
- `--disable-xray`: Disable AWS X-Ray tools
- `--disable-cloudlogging`: Disable Google Cloud Logging tools
- `--disable-azuremonitor`: Disable Azure Monitor tools
- `--disable-examples`: Disable the query schema tool
- `--disable-sql`: Disable SQL datasource tools (ClickHouse, Snowflake, Athena, MySQL, PostgreSQL, MSSQL, BigQuery, Trino). Aliases `--disable-clickhouse`, `--disable-snowflake`, `--disable-athena` also work.
- `--disable-runpanelquery`: Disable run panel query tools
- `--disable-graphite`: Disable Graphite tools
- `--disable-dsquery`: Disable both direct datasource values and the `query_datasource` chart source.
- `--disable-plugin`: Disable plugin tools
- `--disable-api`: Disable API tools
- `--disable-config`: Disable config-generation tools
- `--disable-provisioning`: Disable provisioning tools
- `--disable-agento11y`: Disable Agent Observability tools
- `--disable-assistant`: Disable Grafana Assistant tools
- `--disable-dbo11y`: Disable Database Observability tools
- `--disable-errortracking`: Disable Error Tracking tools
- `--disable-docs`: Disable documentation tools
- `--disable-user`: Disable user info tools

### Read-Only Mode

The `--disable-write` flag provides a way to run the MCP server in read-only mode, preventing any write operations to your Grafana instance. This is useful for scenarios where you want to provide safe, read-only access such as:

- Using service accounts with limited read-only permissions
- Providing AI assistants with observability data without modification capabilities
- Running in production environments where write access should be restricted
- Testing and development scenarios where you want to prevent accidental modifications

When `--disable-write` is enabled, the following write operations are disabled. Each one can be kept individually with `--enable-write-tools=<name>`:

**Datasource Tools:**
- `create_datasource`
- `update_datasource`

**Dashboard Tools:**
- `update_dashboard`

**Folder Tools:**
- `create_folder`

**Incident Tools:**
- `create_incident`
- `add_activity_to_incident`
- `update_incident`

**Alerting Tools:**
- `alerting_rules_write` (create, update, delete operations)
- `alerting_silences_write` (create, update, delete operations)
- `alerting_routing_write` (create_contact_point operation)

**OnCall Tools:**
- `update_alert_group`

**Annotation Tools:**
- `create_annotation`
- `update_annotation`
- `delete_annotation`

**Snapshot Tools:**
- `create_snapshot`
- `delete_snapshot`

**Plugin Tools:**
- `install_plugin`

**Notebook Tools:**
- `create_notebook`
- `update_notebook`
- `delete_notebook`

**Navigation Tools:**
- `generate_deeplink` (`shorten=true` is ignored and the full URL is returned; pass `--enable-write-tools=generate_deeplink` to keep URL shortening)

**Raw-SQL Query Tools:**

These execute whatever query you give them without inspecting it, so they can write when the datasource credentials permit it — `query_sql` will run a `DROP TABLE`, `query_influxdb` will run a `DELETE`. Read-only mode therefore removes them. Pass `--enable-query` to keep them when the datasource credentials are known to be read-only.

- `query_sql`
- `query_influxdb`

**Error Tracking Tools:**
- `error_tracking_projects_write` (create and update projects)
- `error_tracking_errors_write` (update errors, add and delete assignees, create, update, and delete comments)
- `error_tracking_sourcemaps_write` (delete source maps)
- `error_tracking_heatmaps_write` (create, update, and delete heatmaps)

**Agent Observability Tools:**
- `agento11y_manage_evaluators` (upsert, delete, fork, test evaluator operations)
- `agento11y_manage_eval_rules` (create, update, delete, preview rule and guard operations)
- `agento11y_manage_eval_collections` (save and delete saved conversations; create, update, delete collections; add and remove collection members)
- `agento11y_manage_experiments` (update and cancel experiment operations)
- `agento11y_manage_test_suites` (create and update test suites; create and publish versions; upsert and delete test cases)

All read operations remain available, allowing you to query dashboards, run PromQL/LogQL queries, list resources, and retrieve data. The query languages that cannot express a write — PromQL, LogQL, TraceQL, the Elasticsearch DSL, Graphite, CloudWatch — keep their query tools in read-only mode; only the raw-SQL ones listed above are removed.

### Query-Free Mode

The `--disable-query` flag removes every tool that executes a query against a datasource, while leaving the metadata and discovery tools in place. This is useful when you want an assistant that can explore what exists — datasources, dashboards, metric names, labels, table schemas — without running potentially expensive or data-revealing queries, for example when the service account has `datasources:read` but not `datasources:query`.

It is the strongest of the three query settings, and it wins over `--enable-query`:

| Flags | Safe query tools (`query_prometheus`, `query_loki_logs`, `run_panel_query`, …) | Raw-SQL query tools (`query_sql`, `query_influxdb`) |
| --- | --- | --- |
| _(none)_ | registered | registered |
| `--disable-write` | registered | **not registered** |
| `--disable-write --enable-query` | registered | registered |
| `--disable-query` | not registered | not registered |
| `--disable-query --enable-query` | not registered | not registered |

When `--disable-query` is enabled, the following tools are not registered:

**Prometheus Tools:**
- `query_prometheus`
- `query_prometheus_histogram`

**Rendering Tools:**
- `render_grafana_app`

**Loki Tools:**
- `query_loki_logs`
- `query_loki_patterns`

`query_loki_stats` and `analyze_loki_labels` stay registered: both send a selector to the datasource, but they read the index and return stream, chunk, and byte counts rather than log content.

**Tempo Tools:**
- `search_tempo_traces`
- `query_tempo_metrics`
- `get_tempo_trace`
- `diff_tempo_traces`
- `query_tempo_exceptions`

`list_tempo_attribute_names`, `list_tempo_attribute_values` and `get_tempo_traceql_docs` stay registered: the first two read Tempo's tag endpoints, and the docs tool returns text built into the binary.

**Elasticsearch/OpenSearch and Quickwit Tools:**
- `query_elasticsearch`
- `query_quickwit`

**InfluxDB Tools** (also removed by `--disable-write`, see above)**:**
- `query_influxdb`

**SQL Datasource Tools** (also removed by `--disable-write`, see above)**:**
- `query_sql`

**Graphite Tools:**
- `query_graphite`
- `query_graphite_density`

**CloudWatch Tools:**
- `query_cloudwatch`
- `query_cloudwatch_logs`

**X-Ray Tools:**
- `search_xray_traces`
- `get_xray_trace`

**Google Cloud Logging Tools:**
- `query_cloud_logging`

**Azure Monitor Tools:**
- `query_azure_log_analytics`
- `query_azure_resource_graph`
- `query_azure_monitor_metrics`

**Pyroscope Tools:**
- `query_pyroscope`

**Database Observability Tools:**
- `list_dbo11y_instances`
- `get_dbo11y_instance`
- `get_dbo11y_instance_detail`
- `list_dbo11y_top_queries`
- `get_dbo11y_query_detail`
- `list_dbo11y_recommendations`

**Run Panel Query Tools:**
- `run_panel_query`

The `elasticsearch`, `quickwit`, `influxdb`, `runpanelquery`, `azuremonitor`, `xray`, and `dbo11y` categories contain nothing else, so they register no tools at all when queries are disabled. The sibling tools in every other category — `list_prometheus_metric_names`, `list_loki_label_values`, `describe_sql_table`, `list_cloudwatch_metrics`, `list_cloud_logging_projects`, and so on — remain available.

Note that `--disable-query` gates the query tools and the `grafana_api_request` POST-to-`/api/ds/query` path, but does not police every route to a datasource. In read-only mode, `grafana_api_request` allows POST to `/api/ds/query` only when query tools are enabled (same gate as the raw-SQL tools — blocked by `--disable-write` unless `--enable-query` overrides). `get_panel_image`, which renders a panel server-side, is unaffected.

**Client TLS Configuration (for Grafana connections):**
- `--tls-cert-file`: Path to TLS certificate file for client authentication
- `--tls-key-file`: Path to TLS private key file for client authentication
- `--tls-ca-file`: Path to TLS CA certificate file for server verification
- `--tls-skip-verify`: Skip TLS certificate verification (insecure)

**Server TLS Configuration (streamable-http transport only):**
- `--server.tls-cert-file`: Path to TLS certificate file for server HTTPS
- `--server.tls-key-file`: Path to TLS private key file for server HTTPS

**Version Information:**
- `--version`: Print the version and exit

## Usage

This MCP server works with both local Grafana instances and Grafana Cloud. For Grafana Cloud, use your instance URL (e.g., `https://myinstance.grafana.net`) instead of `http://localhost:3000` in the configuration examples below.

1. If using service account token authentication, create a service account in Grafana with enough permissions to use the tools you want to use,
   generate a service account token, and copy it to the clipboard for use in the configuration file.
   Follow the [Grafana service account documentation][service-account] for details on creating service account tokens.
   Tip: If you're not comfortable configuring fine-grained RBAC scopes, a simpler (but less restrictive) option is to assign the built-in `Editor` role to the service account. This grants broad read/write access that covers most MCP server operations — use it when convenience outweighs strict least-privilege requirements.

   > **Note:** The environment variable `GRAFANA_API_KEY` is deprecated and will be removed in a future version. Please migrate to using `GRAFANA_SERVICE_ACCOUNT_TOKEN` instead. The old variable name will continue to work for backward compatibility but will show deprecation warnings.

#### Reading the service account token from a file

Instead of passing the token inline via `GRAFANA_SERVICE_ACCOUNT_TOKEN`, you can point `GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE` at a file path that contains the token. The file is read fresh on every request, so rotated tokens are picked up automatically without restarting the server.

This is particularly useful in Kubernetes, where a Secret mounted as a volume is updated in place when the underlying Secret changes (typically within ~1 minute). Combined with the per-request client cache — which is keyed on the token value — a rotated token transparently produces a new client with no pod restart and no downtime:

```yaml
env:
  - name: GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE
    value: /var/run/secrets/grafana/token
volumeMounts:
  - name: grafana-token
    mountPath: /var/run/secrets/grafana
    readOnly: true
volumes:
  - name: grafana-token
    secret:
      secretName: grafana-mcp-token
```

Surrounding whitespace (including a trailing newline) is trimmed from the file contents. If both `GRAFANA_SERVICE_ACCOUNT_TOKEN` and `GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE` are set, the inline token takes precedence.

### Multi-Organization Support

You can specify which organization to interact with using either:

- **Environment variable:** Set `GRAFANA_ORG_ID` to the numeric organization ID
- **HTTP header:** Set `X-Grafana-Org-Id` when using the streamable HTTP transport (header takes precedence over environment variable - meaning you can set a default org as well).

When an organization ID is provided, the MCP server will set the `X-Grafana-Org-Id` header on all requests to Grafana, ensuring that operations are performed within the specified organization context.

#### Dynamic (per-call) organization selection

The options above fix the organization for the whole connection. To let a single connection target different organizations per tool call, start the server with the `--dynamic-multi-org` flag. This is off by default.

When enabled, every tool accepts an optional `orgId` argument that overrides the connection's organization for that call (driving both the `X-Grafana-Org-Id` header and, for app-platform APIs, the resolved Kubernetes namespace). Proxied datasource tools are additionally discovered across every organization the credential can access. Calls that omit `orgId` use the connection's default organization.

This only works for credentials that belong to more than one organization (e.g. a user or on-behalf-of identity); a service-account token remains bound to its single organization. Use the [`user_info`](#user) tool to discover which `orgId` values are valid.

**Example with organization ID:**

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": [],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_USERNAME": "<your username>",
        "GRAFANA_PASSWORD": "<your password>",
        "GRAFANA_ORG_ID": "2"
      }
    }
  }
}
```

### Custom HTTP Headers

You can add arbitrary HTTP headers to all Grafana API requests using the `GRAFANA_EXTRA_HEADERS` environment variable. The value should be a JSON object mapping header names to values.

**Example with custom headers:**

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": [],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your token>",
        "GRAFANA_EXTRA_HEADERS": "{\"X-Custom-Header\": \"custom-value\", \"X-Tenant-ID\": \"tenant-123\"}"
      }
    }
  }
}
```

A `Host` entry sets the Host header of the request to Grafana. Use it when the server reaches Grafana through an internal address but Grafana's `enforce_domain` setting expects the public domain, for example `{"Host": "grafana.example.com"}`. `Host` is only read from `GRAFANA_EXTRA_HEADERS`, never from `GRAFANA_FORWARD_HEADERS`. TLS certificate verification still uses the host from `GRAFANA_URL`, so a certificate issued only for the public domain fails verification when you connect through an internal name.

### SOCKS5 Proxy

You can route all requests this server makes to Grafana through a SOCKS5 proxy using the `GRAFANA_SOCKS5_PROXY` environment variable. The proxy is scoped to this server's Grafana traffic: it does not modify the global `HTTP_PROXY`/`HTTPS_PROXY` variables, and when set it overrides their proxy selection for Grafana transports only, without affecting other MCP servers or your shell session. When unset, behavior is unchanged.

The URL must use the `socks5://` or `socks5h://` scheme (Go treats them identically: hostname resolution is delegated to the proxy) and may include credentials, e.g. `socks5://user:pass@127.0.0.1:1080`.

**Example:**

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": [],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your token>",
        "GRAFANA_SOCKS5_PROXY": "socks5://127.0.0.1:1080"
      }
    }
  }
}
```

An invalid proxy URL is a startup error, and if building a proxied connection fails at runtime the server fails closed rather than silently sending Grafana traffic directly.

### Forwarding Headers from the Client (Streamable-HTTP Only)

When the MCP server runs behind a gateway or reverse proxy that handles SSO (e.g. an AWS ALB with OIDC), each user's session cookie must reach Grafana so it can associate the request with the authenticated user. The `GRAFANA_FORWARD_HEADERS` environment variable enables this by specifying a comma-separated allowlist of header names to copy from the **incoming** HTTP request to every outbound Grafana API request.

This only applies when using the streamable-http (`-t streamable-http`) transport. It has no effect in stdio or SSE mode.

**Example: forward the session cookie**

```json
{
  "env": {
    "GRAFANA_URL": "https://grafana.internal",
    "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your token>",
    "GRAFANA_FORWARD_HEADERS": "Cookie"
  }
}
```

You can forward multiple headers by separating them with commas:

```
GRAFANA_FORWARD_HEADERS=Cookie,X-Session-Id
```

Forwarded headers are merged with any headers defined in `GRAFANA_EXTRA_HEADERS`. If a header name appears in both, the value from the incoming request takes precedence for that request.

Trace context headers (`traceparent`, `tracestate`, `baggage`) are the exception: the server propagates trace context itself, so a forwarded value never overrides the one it injects. See [observability](docs/sources/developer/observability-metrics-and-tracing.md#trace-context-propagation).

**Example: run each call as the signed-in user.** If the proxy puts a signed user JWT in a header, forward that header and run in [per-user mode](#cli-flags-reference) so no call falls back to a shared service account. Grafana's JWT authentication then verifies the JWT and applies the user's own role. See [Run as the signed-in user behind an OAuth proxy](docs/sources/configure/command-line-flags.md#run-as-the-signed-in-user-behind-an-oauth-proxy) for the full setup:

```sh
GRAFANA_FORWARD_HEADERS=X-JWT-Assertion
mcp-grafana -t streamable-http --require-user-credentials --user-identity-headers X-JWT-Assertion
```

2. You have several options to install `mcp-grafana`:

   - **uvx (recommended)**: If you have [uv](https://docs.astral.sh/uv/getting-started/installation/) installed, no extra setup is needed — `uvx` will automatically download and run the server:

     ```bash
     uvx mcp-grafana
     ```

   - **Docker image**: Use the pre-built Docker image from Docker Hub.

     **Important**: The Docker image's entrypoint is configured to run the MCP server in SSE mode by default, but most users will want to use STDIO mode for direct integration with AI assistants like Claude Desktop:

     1. **STDIO Mode**: For stdio mode you must explicitly override the default with `-t stdio` and include the `-i` flag to keep stdin open:

     ```bash
     docker pull grafana/mcp-grafana
     # For local Grafana:
     docker run --rm -i -e GRAFANA_URL=http://localhost:3000 -e GRAFANA_SERVICE_ACCOUNT_TOKEN=<your service account token> grafana/mcp-grafana -t stdio
     # For Grafana Cloud:
     docker run --rm -i -e GRAFANA_URL=https://myinstance.grafana.net -e GRAFANA_SERVICE_ACCOUNT_TOKEN=<your service account token> grafana/mcp-grafana -t stdio
     ```

     > **Note — secure the networked modes:** In SSE and streamable-http modes the container binds a non-loopback address (`0.0.0.0:8000`). Without a caller token the server **starts but logs a security error** (at the `error` log level, so it isn't hidden by `--log-level`; and it will refuse to start in a future major release). Set `MCP_GRAFANA_SERVER_TOKEN` to require an `Authorization: Bearer <token>` from clients (recommended). Use `MCP_GRAFANA_SERVER_AUTH_HEADER` to read the token from another header. STDIO mode is unaffected. See [Caller Authentication](#cli-flags-reference).

     2. **SSE Mode**: In this mode, the server runs as an HTTP server that clients connect to. You must expose port 8000 using the `-p` flag:

     ```bash
     docker pull grafana/mcp-grafana
     docker run --rm -p 8000:8000 -e GRAFANA_URL=http://localhost:3000 -e GRAFANA_SERVICE_ACCOUNT_TOKEN=<your service account token> -e MCP_GRAFANA_SERVER_TOKEN=<caller auth token> grafana/mcp-grafana
     ```

     3. **Streamable HTTP Mode**: In this mode, the server operates as an independent process that can handle multiple client connections. You must expose port 8000 using the `-p` flag: For this mode you must explicitly override the default with `-t streamable-http`

     ```bash
     docker pull grafana/mcp-grafana
     docker run --rm -p 8000:8000 -e GRAFANA_URL=http://localhost:3000 -e GRAFANA_SERVICE_ACCOUNT_TOKEN=<your service account token> -e MCP_GRAFANA_SERVER_TOKEN=<caller auth token> grafana/mcp-grafana -t streamable-http
     ```

     For HTTPS streamable HTTP mode with server TLS certificates:

     ```bash
     docker pull grafana/mcp-grafana
     docker run --rm -p 8443:8443 \
       -v /path/to/certs:/certs:ro \
       -e GRAFANA_URL=http://localhost:3000 \
       -e GRAFANA_SERVICE_ACCOUNT_TOKEN=<your service account token> \
       -e MCP_GRAFANA_SERVER_TOKEN=<caller auth token> \
       grafana/mcp-grafana \
       -t streamable-http \
       -addr :8443 \
       --server.tls-cert-file /certs/server.crt \
       --server.tls-key-file /certs/server.key
     ```

   - **Download binary**: Download the latest release of `mcp-grafana` from the [releases page](https://github.com/grafana/mcp-grafana/releases) and place it in your `$PATH`.

   - **Build from source**: If you have a Go toolchain installed you can also build and install it from source, using the `GOBIN` environment variable
     to specify the directory where the binary should be installed. This should also be in your `$PATH`.

     ```bash
     GOBIN="$HOME/go/bin" go install github.com/grafana/mcp-grafana/v2/cmd/mcp-grafana@latest
     ```

   - **Deploy to Kubernetes using Helm**: use the [Helm chart from the grafana-community helm-charts repository](https://github.com/grafana-community/helm-charts/tree/main/charts/grafana-mcp)

     ```bash
     helm repo add grafana-community https://grafana-community.github.io/helm-charts
     helm install --set grafana.apiKey=<Grafana_ApiKey> --set grafana.url=<GrafanaUrl> my-release grafana-community/grafana-mcp
     ```


3. Add the server configuration to your client configuration file. For example, for Claude Desktop:

   **If using uvx:**

   ```json
   {
     "mcpServers": {
       "grafana": {
         "command": "uvx",
         "args": ["mcp-grafana"],
         "env": {
           "GRAFANA_URL": "http://localhost:3000",
           "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your service account token>"
         }
       }
     }
   }
   ```

   **If using the binary:**

   ```json
   {
     "mcpServers": {
       "grafana": {
         "command": "mcp-grafana",
         "args": [],
         "env": {
           "GRAFANA_URL": "http://localhost:3000",  // Or "https://myinstance.grafana.net" for Grafana Cloud
           "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your service account token>",
           // If using username/password authentication
           "GRAFANA_USERNAME": "<your username>",
           "GRAFANA_PASSWORD": "<your password>",
           // Optional: specify organization ID for multi-org support
           "GRAFANA_ORG_ID": "1"
         }
       }
     }
   }
   ```

> Note: if you see `Error: spawn mcp-grafana ENOENT` in Claude Desktop, you need to specify the full path to `mcp-grafana`.

**If using Docker:**

```json
{
  "mcpServers": {
    "grafana": {
      "command": "docker",
      "args": [
        "run",
        "--rm",
        "-i",
        "-e",
        "GRAFANA_URL",
        "-e",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN",
        "grafana/mcp-grafana",
        "-t",
        "stdio"
      ],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",  // Or "https://myinstance.grafana.net" for Grafana Cloud
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your service account token>",
        // If using username/password authentication
        "GRAFANA_USERNAME": "<your username>",
        "GRAFANA_PASSWORD": "<your password>",
        // Optional: specify organization ID for multi-org support
        "GRAFANA_ORG_ID": "1"
      }
    }
  }
}
```

> Note: The `-t stdio` argument is essential here because it overrides the default SSE mode in the Docker image.

**Using VSCode with remote MCP server**

VS Code does not read MCP servers from `settings.json`. If you're running the MCP server over HTTP, add it to `~/.copilot/mcp-config.json` (or `.mcp.json` in the workspace root). For streamable HTTP (`--transport streamable-http`):

```json
{
  "mcpServers": {
    "grafana": {
      "type": "http",
      "url": "http://localhost:8000/mcp"
    }
  }
}
```

For SSE mode (the default when using the Docker image without overriding the transport), use `"type": "sse"` and `"url": "http://localhost:8000/sse"`. For HTTPS with server TLS certificates, use an `https://` URL, for example `https://localhost:8443/mcp`.

See the [VS Code and GitHub Copilot guide](docs/sources/clients/vscode-copilot.md) for stdio setup and the older `.vscode/mcp.json` format.

### Debug Mode

You can enable debug mode for the Grafana transport by adding the `-debug` flag to the command. This will provide detailed logging of HTTP requests and responses between the MCP server and the Grafana API, which can be helpful for troubleshooting.

To use debug mode with the Claude Desktop configuration, update your config as follows:

**If using the binary:**

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": ["-debug"],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",  // Or "https://myinstance.grafana.net" for Grafana Cloud
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your service account token>"
      }
    }
  }
}
```

**If using Docker:**

```json
{
  "mcpServers": {
    "grafana": {
      "command": "docker",
      "args": [
        "run",
        "--rm",
        "-i",
        "-e",
        "GRAFANA_URL",
        "-e",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN",
        "grafana/mcp-grafana",
        "-t",
        "stdio",
        "-debug"
      ],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",  // Or "https://myinstance.grafana.net" for Grafana Cloud
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your service account token>"
      }
    }
  }
}
```

> Note: As with the standard configuration, the `-t stdio` argument is required to override the default SSE mode in the Docker image.

### TLS Configuration

If your Grafana instance is behind mTLS or requires custom TLS certificates, you can configure the MCP server to use custom certificates. The server supports the following TLS configuration options:

- `--tls-cert-file`: Path to TLS certificate file for client authentication
- `--tls-key-file`: Path to TLS private key file for client authentication
- `--tls-ca-file`: Path to TLS CA certificate file for server verification
- `--tls-skip-verify`: Skip TLS certificate verification (insecure, use only for testing)

**Example with client certificate authentication:**

```json
{
  "mcpServers": {
    "grafana": {
      "command": "mcp-grafana",
      "args": [
        "--tls-cert-file",
        "/path/to/client.crt",
        "--tls-key-file",
        "/path/to/client.key",
        "--tls-ca-file",
        "/path/to/ca.crt"
      ],
      "env": {
        "GRAFANA_URL": "https://secure-grafana.example.com",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your service account token>"
      }
    }
  }
}
```

**Example with Docker:**

```json
{
  "mcpServers": {
    "grafana": {
      "command": "docker",
      "args": [
        "run",
        "--rm",
        "-i",
        "-v",
        "/path/to/certs:/certs:ro",
        "-e",
        "GRAFANA_URL",
        "-e",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN",
        "grafana/mcp-grafana",
        "-t",
        "stdio",
        "--tls-cert-file",
        "/certs/client.crt",
        "--tls-key-file",
        "/certs/client.key",
        "--tls-ca-file",
        "/certs/ca.crt"
      ],
      "env": {
        "GRAFANA_URL": "https://secure-grafana.example.com",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<your service account token>"
      }
    }
  }
}
```

The TLS configuration is applied to all HTTP clients used by the MCP server, including:

- The main Grafana OpenAPI client
- Prometheus datasource clients
- Loki datasource clients
- Incident management clients
- Alerting clients
- Asserts clients

**Direct CLI Usage Examples:**

For testing with self-signed certificates:

```bash
./mcp-grafana --tls-skip-verify -debug
```

With client certificate authentication:

```bash
./mcp-grafana \
  --tls-cert-file /path/to/client.crt \
  --tls-key-file /path/to/client.key \
  --tls-ca-file /path/to/ca.crt \
  -debug
```

With custom CA certificate only:

```bash
./mcp-grafana --tls-ca-file /path/to/ca.crt
```

**Programmatic Usage:**

If you're using this library programmatically, you can also create TLS-enabled context functions:

```go
// Using struct literals
tlsConfig := &mcpgrafana.TLSConfig{
    CertFile: "/path/to/client.crt",
    KeyFile:  "/path/to/client.key",
    CAFile:   "/path/to/ca.crt",
}
grafanaConfig := mcpgrafana.GrafanaConfig{
    Debug:     true,
    TLSConfig: tlsConfig,
}
contextFunc := mcpgrafana.ComposedStdioContextFunc(grafanaConfig)

// Or inline
grafanaConfig := mcpgrafana.GrafanaConfig{
    Debug: true,
    TLSConfig: &mcpgrafana.TLSConfig{
        CertFile: "/path/to/client.crt",
        KeyFile:  "/path/to/client.key",
        CAFile:   "/path/to/ca.crt",
    },
}
contextFunc := mcpgrafana.ComposedStdioContextFunc(grafanaConfig)
```

**URL validation:**

When calling `NewGrafanaClient` directly (stdio or programmatic construction), pre-validate URLs to avoid a reachable panic:

```go
if err := mcpgrafana.ValidateGrafanaURL(urlFromHeader); err != nil {
    http.Error(w, err.Error(), http.StatusBadRequest)
    return
}
client := mcpgrafana.NewGrafanaClient(ctx, urlFromHeader, apiKey, nil)
```

### Server TLS Configuration (Streamable HTTP Transport Only)

When using the streamable HTTP transport (`-t streamable-http`), you can configure the MCP server to serve HTTPS instead of HTTP. This is useful when you need to secure the connection between your MCP client and the server itself.

The server supports the following TLS configuration options for the streamable HTTP transport:

- `--server.tls-cert-file`: Path to TLS certificate file for server HTTPS (required for TLS)
- `--server.tls-key-file`: Path to TLS private key file for server HTTPS (required for TLS)

**Note**: These flags are completely separate from the client TLS flags documented above. The client TLS flags configure how the MCP server connects to Grafana, while these server TLS flags configure how clients connect to the MCP server when using streamable HTTP transport.

**Example with HTTPS streamable HTTP server:**

```bash
./mcp-grafana \
  -t streamable-http \
  --server.tls-cert-file /path/to/server.crt \
  --server.tls-key-file /path/to/server.key \
  -addr :8443
```

This would start the MCP server on HTTPS port 8443. Clients would then connect to `https://localhost:8443/` instead of `http://localhost:8000/`.

**Docker example with server TLS:**

```bash
docker run --rm -p 8443:8443 \
  -v /path/to/certs:/certs:ro \
  -e GRAFANA_URL=http://localhost:3000 \
  -e GRAFANA_SERVICE_ACCOUNT_TOKEN=<your service account token> \
  grafana/mcp-grafana \
  -t streamable-http \
  -addr :8443 \
  --server.tls-cert-file /certs/server.crt \
  --server.tls-key-file /certs/server.key
```

### Health Check Endpoint

When using the SSE (`-t sse`) or streamable HTTP (`-t streamable-http`) transports, the MCP server exposes a health check endpoint at `/healthz`. This endpoint can be used by load balancers, monitoring systems, or orchestration platforms to verify that the server is running and accepting connections.

**Endpoint:** `GET /healthz`

**Response:**
- Status Code: `200 OK`
- Body: `ok`

**Example usage:**

```bash
# For streamable HTTP or SSE transport on default port
curl http://localhost:8000/healthz

# Probe a side listener while MCP stays on loopback (Kubernetes + sidecar)
./mcp-grafana -t streamable-http --address 127.0.0.1:8000 --healthz-address :8080
curl http://127.0.0.1:8080/healthz

# With --base-path /my-base the MCP routes move under the prefix
# (/my-base/sse, /my-base/mcp), but healthz does not:
curl http://localhost:8000/healthz          # 200 ok
curl http://localhost:8000/my-base/healthz  # 404
```

**Note:** The health check endpoint is only available when using SSE or streamable HTTP transports. It is not available when using the stdio transport (`-t stdio`), as stdio does not expose an HTTP server.

### Anonymous Usage Statistics

The server can report anonymous usage statistics about itself to Grafana Labs: which tools were called, how many of those calls failed, and how the server is configured. One report covers one server **process** — not one user and not one conversation — and is sent every 4h plus once on shutdown. **Reporting is enabled by default**. To opt out, set `--usage-stats=disabled`, `GRAFANA_USAGE_STATS=disabled`, or `DO_NOT_TRACK=1`.

Tool arguments, resource names, queries, log lines, error messages and credentials are never sent. Flags are recorded by name only, never by value, and the Grafana instance is described only as `cloud` or `self_hosted` — never by URL, hostname, stack slug or org. Nothing is per user, per session or per client: there is no session identifier on the wire and no way to attribute a tool call to a particular client.

```bash
# Turn reporting on
mcp-grafana --usage-stats=enabled

# Turn it off (or GRAFANA_USAGE_STATS=disabled)
mcp-grafana --usage-stats=disabled

# Print what would be sent, to stderr, and send nothing
GRAFANA_USAGE_STATS=log mcp-grafana
```

`DO_NOT_TRACK=1` also disables reporting, following the cross-tool [DO_NOT_TRACK](https://donottrack.sh/) convention. Only `1` has any effect, it can only disable, and both `--usage-stats` and `GRAFANA_USAGE_STATS` override it, so a host that sets it globally can still opt one server back in.

`GRAFANA_USAGE_STATS_ENDPOINT` changes the destination. It is not an opt-out.

For the full field list, what is never sent, how to read the data and its limitations, see [Anonymous usage statistics](https://grafana.com/docs/grafana/latest/developer-resources/mcp/anonymous-usage-statistics/).

### Observability

The MCP server supports Prometheus metrics, OpenTelemetry distributed tracing, and OpenTelemetry log export, following the [OTel MCP semantic conventions](https://opentelemetry.io/docs/specs/semconv/gen-ai/mcp/). Tracing and log export are configured via standard `OTEL_*` environment variables and work with any transport.

**Note:** mcp-grafana currently only supports the OTLP/gRPC transport for both traces and logs. `OTEL_EXPORTER_OTLP_PROTOCOL` (and its `_TRACES_PROTOCOL` / `_LOGS_PROTOCOL` variants) are not honored — gRPC is used regardless.

#### Metrics

When using the SSE or streamable HTTP transports, enable Prometheus metrics with the `--metrics` flag:

```bash
# Metrics served on the main server at /metrics
./mcp-grafana -t streamable-http --metrics

# Metrics served on a separate address
./mcp-grafana -t streamable-http --metrics --metrics-address :9090
```

**Available Metrics:**

| Metric | Type | Description |
|--------|------|-------------|
| `mcp_server_operation_duration_seconds` | Histogram | Duration of MCP operations (labels: `mcp_method_name`, `gen_ai_tool_name`, `error_type`, `network_transport`, `mcp_protocol_version`) |
| `http_server_request_duration_seconds` | Histogram | Duration of HTTP server requests (from otelhttp) |

**Note:** Metrics are only available when using SSE or streamable HTTP transports. They are not available with the stdio transport.

When the [Loki cost guardrail](#cli-flags-reference) (`--loki-guardrail-mode`) is enabled, four more counters record its decisions:

| Metric | Type | Description |
|--------|------|-------------|
| `mcp_loki_guardrail_admitted_total` | Counter | Queries that passed every enabled check (labels: `backend`) |
| `mcp_loki_guardrail_would_block_total` | Counter | Queries that failed a check in `shadow` mode and ran anyway (labels: `backend`, `reason`) |
| `mcp_loki_guardrail_blocked_total` | Counter | Queries rejected in `enforce` mode (labels: `backend`, `reason`) |
| `mcp_loki_guardrail_fail_open_total` | Counter | Queries the guardrail could not evaluate and admitted (labels: `backend`, `cause`) |

`reason` is one of `selector`, `range`, `bytes`; `cause` is one of `unparseable`, `estimate_failed`; `backend` is one of `loki`, `victorialogs`, `unknown`. A query that trips several checks is counted once, labelled with the check that ran first (`selector`, then `range`, then `bytes`), so the four counters partition the guarded population. See [Observability](docs/sources/developer/observability-metrics-and-tracing.md#loki-cost-guardrail-metrics) for how to read them during a `shadow` → `enforce` rollout.

When the Prometheus guardrail (`--prometheus-guardrail-mode`) is enabled, four counters record its decisions in the same way:

| Metric | Type | Description |
|--------|------|-------------|
| `mcp_prometheus_guardrail_admitted_total` | Counter | Queries that passed every enabled check |
| `mcp_prometheus_guardrail_would_block_total` | Counter | Queries that failed a check in `shadow` mode and ran anyway (labels: `reason`) |
| `mcp_prometheus_guardrail_blocked_total` | Counter | Queries rejected in `enforce` mode (labels: `reason`) |
| `mcp_prometheus_guardrail_fail_open_total` | Counter | Queries admitted with an unavailable enabled assessment (labels: `reason`) |

`reason` is `selector`, `range`, `points`, or `cardinality` on `would_block` and `blocked`, counted once under the first check that failed in that order. `fail_open` uses `unparseable` or `cardinality_unknown`. The optional [cardinality policy](docs/sources/configure/command-line-flags.md#prometheus-cardinality-policy) uses cached top-N TSDB statistics to require explicit scope on known high-cardinality metrics; it does not estimate the selected series or prove that missing metrics are safe. Unsupported TSDB endpoints fail open for this policy. There is no `backend` label.

The [cardinality diagnostics](docs/sources/developer/observability-metrics-and-tracing.md#prometheus-guardrail-metrics) count queries that need TSDB metadata (`mcp_prometheus_guardrail_cardinality_metadata_required_total`) and incomplete assessments by cause (`mcp_prometheus_guardrail_cardinality_fail_open_total`). A cache hit still counts as a query that needed metadata. Keep both diagnostics out of the decision total.

Library embedders should set `GrafanaConfig.MeterProvider` (the metrics counterpart of `GrafanaConfig.Logger`): the guardrail runs inside a tool handler, so it has no constructor option, and a process that installs a noop global `MeterProvider` would otherwise drop every recording.

#### Slow-request logging

The `--slow-request-threshold` flag emits a structured log event whenever an MCP request (tool invocation, list, resource read, etc.) exceeds the given duration. It is useful for diagnosing slow queries and tool calls without drowning in the full debug log.

```bash
# Warn on any request slower than 500ms (works on all transports)
./mcp-grafana -t streamable-http --slow-request-threshold 500ms

# Same thing on stdio (the feature is transport-agnostic, unlike --metrics)
./mcp-grafana -t stdio --slow-request-threshold 500ms

# Log at INFO level instead of WARN (useful during investigation)
./mcp-grafana -t streamable-http --slow-request-threshold 500ms --slow-request-log-level info
```

The log event carries these structured attributes:

| Attribute | Description |
|-----------|-------------|
| `mcp.method` | The MCP method (e.g., `tools/call`, `tools/list`, `resources/read`) |
| `duration` | Observed request duration |
| `threshold` | Configured threshold |
| `tool` | Tool name (only present for `tools/call` methods) |
| `error` | Error value, when the request failed (best-effort context; content is controlled by upstream error wrapping) |
| `error.type` | Bounded-cardinality error classification (`_OTHER` for untyped errors) |

Slow-request logging works on all transports (including stdio) and does not require `--metrics`. The default threshold of `0` disables it entirely. Proxied tools flow through `tools/call` and are covered automatically.

#### Tracing

Distributed tracing is configured via standard `OTEL_*` environment variables and works independently of the `--metrics` flag. When `OTEL_EXPORTER_OTLP_ENDPOINT` (or the signal-specific `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`) is set, the server exports traces via OTLP/gRPC:

```bash
# Send traces to a local Tempo instance
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4317 \
OTEL_EXPORTER_OTLP_INSECURE=true \
./mcp-grafana -t streamable-http

# Send traces to Grafana Cloud with authentication
OTEL_EXPORTER_OTLP_ENDPOINT=https://tempo-us-central1.grafana.net:443 \
OTEL_EXPORTER_OTLP_HEADERS="Authorization=Basic ..." \
./mcp-grafana -t streamable-http
```

Tool call spans follow semconv naming (`tools/call <tool_name>`) and include attributes like `gen_ai.tool.name`, `mcp.method.name`, and `mcp.session.id`. The server also supports W3C trace context propagation from the `_meta` field of tool call requests.

#### Logs

When `OTEL_EXPORTER_OTLP_ENDPOINT` (or the signal-specific `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`) is set, the server also exports structured logs via OTLP/gRPC in addition to the existing plain-text stderr output. The `otelslog` bridge automatically attaches `trace_id` and `span_id` from the active span, so log records correlate with the traces the server already emits.

Traces and logs resolve their endpoints independently, so the two signals can be enabled separately: setting only `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` enables tracing **without** log export, setting only `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` enables log export without tracing, and the generic `OTEL_EXPORTER_OTLP_ENDPOINT` enables both.

If you use the generic `OTEL_EXPORTER_OTLP_ENDPOINT` but want to disable log export (e.g. your backend does not support the `LogsService`), set:

```bash
OTEL_LOGS_EXPORTER=none
```

This prevents the server from creating an OTLP logs exporter regardless of the endpoint configuration, avoiding errors like `unknown service opentelemetry.proto.collector.logs.v1.LogsService`.

Stderr logging is unchanged when OTLP logging is enabled; you can continue to rely on container logs or pipe stderr to `/dev/null` if you prefer.

```bash
# Send both logs and traces to a local OTel collector
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4317 \
OTEL_EXPORTER_OTLP_INSECURE=true \
./mcp-grafana -t streamable-http
```

The transport is OTLP/gRPC (default port `4317`). Logs can be sent directly to any managed backend that accepts OTLP/gRPC — for example, Grafana Cloud — by pointing `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` (or the generic `OTEL_EXPORTER_OTLP_ENDPOINT`) at the remote gRPC endpoint and supplying auth via `OTEL_EXPORTER_OTLP_LOGS_HEADERS` (or `OTEL_EXPORTER_OTLP_HEADERS`), mirroring the tracing example above. A local OTel collector is **optional** — useful for fan-out, batching, or multi-backend routing, but not required.

The signal-specific variants `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`, `OTEL_EXPORTER_OTLP_LOGS_HEADERS`, `OTEL_EXPORTER_OTLP_LOGS_INSECURE`, `OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE`, `OTEL_EXPORTER_OTLP_LOGS_TIMEOUT`, and `OTEL_EXPORTER_OTLP_LOGS_COMPRESSION` are honored and override their generic `OTEL_EXPORTER_OTLP_*` counterparts — see the [OTel exporter spec](https://opentelemetry.io/docs/specs/otel/protocol/exporter/) for the full list and precedence rules.

If the configured collector is unreachable, log records are buffered in memory (default queue: 2048) and the oldest records are dropped once the queue fills. The process continues without blocking the service. Configure a local OTel collector if you need lossless buffering during outages.

Logs are also exported under the stdio transport, which makes it easy to centralize logs from local `mcp-grafana` instances invoked by IDE clients.

**Docker example with metrics, tracing, and logs:**

```bash
docker run --rm -p 8000:8000 \
  -e GRAFANA_URL=http://localhost:3000 \
  -e GRAFANA_SERVICE_ACCOUNT_TOKEN=<your token> \
  -e OTEL_EXPORTER_OTLP_ENDPOINT=http://tempo:4317 \
  -e OTEL_EXPORTER_OTLP_INSECURE=true \
  grafana/mcp-grafana \
  -t streamable-http --metrics
```

## Prometheus query enforcement

`--prometheus-enforced-matchers` lets an operator restrict which Prometheus series
native Prometheus tools can read, by AND-ing a fixed set of PromQL label matchers into
every vector selector in each native-Prometheus query the server issues. This is useful when a
datasource contains series that must not be exposed (e.g. metrics with sensitive tenant
or customer labels) but you cannot restrict access at the Prometheus layer.

```bash
# Only ever read prod/staging environments (allowlist)
./mcp-grafana --prometheus-enforced-matchers 'environment=~"prod|staging"' --disable-api --disable-rendering --disable-assistant

# Never read the vault or payments namespaces (exclusion)
./mcp-grafana --prometheus-enforced-matchers 'namespace!~"vault|payments"' --disable-api --disable-rendering --disable-assistant
```

How it works:

- The matchers are parsed once at startup (invalid input aborts the server) and
  appended to every vector selector in each query. A user query can only ever
  **narrow** results within the enforced bounds — it can never widen them.
- It covers `query_prometheus`, `query_prometheus_histogram`, and Prometheus panels in `run_panel_query`.
- Native-Prometheus discovery through `list_prometheus_label_names`,
  `list_prometheus_label_values`, and `list_prometheus_metric_names` also applies
  the matchers to every series selector, including when no selector is supplied.
- `list_prometheus_metric_metadata` is refused while enforcement is enabled:
  Prometheus's metadata endpoint cannot filter by series labels and merges metadata
  across targets. Cloud Monitoring discovery is also refused because its discovery
  APIs cannot apply the full Prometheus matcher policy.
- It **fails closed**: any query that cannot be parsed is rejected rather than
  sent unfiltered.

> [!IMPORTANT]
> Other enabled tools can bypass these matchers. Disable `grafana_api_request`
> with `--disable-api`, rendering tools with `--disable-rendering`, and Grafana
> Assistant with `--disable-assistant` (or `--disable-write`, unless
> `--enable-write-tools` names `ask_assistant`), and Database Observability
> tools with `--disable-dbo11y`. In particular,
> `render_grafana_app` can send unfiltered Prometheus queries through its
> unrestricted `query_datasource` source. With enforced matchers and default categories, the server selects the restricted source for direct queries and charts. `--disable-dsquery` closes that source, but does not
> disable server-side panel rendering. Existing dashboard snapshots can also
> contain unrestricted data; use `--disable-snapshot` when that matters.

## Loki query enforcement

`--loki-enforced-matchers` lets an operator restrict which Loki log streams the
server can ever read, by AND-ing a fixed set of LogQL label matchers into every
native-Loki query the server issues. This is useful when a datasource contains
streams that must not be exposed (e.g. logs that may carry sensitive
information) but you cannot restrict access at the Grafana or Loki layer (OSS has
no per-datasource or per-user label access control).

```bash
# Only ever read prod/staging environments (allowlist)
./mcp-grafana --loki-enforced-matchers 'environment=~"prod|staging"' --disable-api

# Never read the vault or payments namespaces (exclusion)
./mcp-grafana --loki-enforced-matchers 'namespace!~"vault|payments"' --disable-api
```

How it works:

- The matchers are parsed once at startup (invalid input aborts the server) and
  appended to every stream selector in each query. Because Loki AND-s matchers
  within a selector, a user query can only ever **narrow** results within the
  enforced bounds — it can never widen them. A user selector that conflicts with
  the policy (e.g. asking for `{namespace="vault"}` under an exclusion) simply
  returns nothing.
- It covers `query_loki_logs`, `query_loki_stats`, `query_loki_patterns`,
  `list_loki_label_names`, and `list_loki_label_values`.
- It **fails closed**: any query that cannot be parsed is rejected rather than
  sent unfiltered.
- **VictoriaLogs** datasources use LogsQL, which cannot be safely rewritten, so
  they are refused entirely while enforcement is enabled.
- Purely-negative matchers cannot scope the label-enumeration endpoints (Loki
  rejects a standalone selector with no positive matcher). Control that edge case
  with `--loki-label-enumeration-fallback` (`reject` by default, or `unfiltered`
  to allow unscoped enumeration of label *metadata* — log lines are never
  exposed). Positive/allowlist matchers are not affected.

> [!IMPORTANT]
> Enforcement only applies to the Loki query tools. Other tools can reach Loki log
> data through paths that never touch the enforced backend, so for the restriction
> to actually hold you must also disable them:
>
> - `--disable-api` — `grafana_api_request` can query the Loki datasource proxy directly (full bypass).
> - `--disable-rendering` — `get_panel_image` renders Loki panels server-side, producing images with unrestricted log lines.
> - `--disable-assistant` — `ask_assistant` delegates to Grafana Assistant, which reads Loki server-side across all streams. Only registered when write tools are enabled, so `--disable-write` closes it too, unless `--enable-write-tools=ask_assistant` keeps it.
> - `--disable-dbo11y` — the Database Observability tools read Loki through the Database Observability API (query text, samples, explain plans, schema and wait events), which runs its own queries server-side without these matchers. The tools are opt-in, so this only applies if you enabled them. `--disable-query` closes them too.
>
> The server logs a warning at startup naming each of these that is still enabled.
> `run_panel_query` is safe (it reuses the enforced query path). Tempo tools
> query traces, not Loki logs, so they are not a bypass. Dashboard
> snapshots (`--disable-snapshot`) can also embed log-panel data captured outside
> enforcement.

## Troubleshooting

### Grafana Version Compatibility

If you encounter the following error when using datasource-related tools:

```
get datasource by uid : [GET /datasources/uid/{uid}][400] getDataSourceByUidBadRequest {"message":"id is invalid"}
```

This typically indicates that you are using a Grafana version earlier than 9.0. The `/datasources/uid/{uid}` API endpoint was introduced in Grafana 9.0, and datasource operations will fail on earlier versions.

**Solution:** Upgrade your Grafana instance to version 9.0 or later to resolve this issue.

## Development

Contributions are welcome! Please read [CONTRIBUTING.md](CONTRIBUTING.md) first — it covers what belongs in this server and how to propose it.

If you're **adding a new tool**, please [open a tool proposal](https://github.com/grafana/mcp-grafana/issues/new?template=new-tool-proposal.yml) before writing the code. Every default-on tool is sent to the model on every request by every user, so we'd rather discuss the idea than decline a finished pull request. Bug fixes, docs, tests and new parameters on existing tools need no proposal — just send a PR.

This project is written in Go. Tool versions and dev tasks live in `mise.toml`: install [mise](https://mise.jdx.dev/getting-started.html), run `mise install` to get the pinned tools, and `mise tasks` to list the tasks.

To run the server locally in STDIO mode (which is the default for local development), use:

```bash
mise run run
```

To run the server locally in SSE mode, use:

```bash
go run ./cmd/mcp-grafana --transport sse
```

You can also run the server using the SSE transport inside a custom built Docker image. Just like the published Docker image, this custom image's entrypoint defaults to SSE mode. To build the image, use:

```
mise run build-image
```

And to run the image in SSE mode (the default), use:

```
docker run -it --rm -p 8000:8000 mcp-grafana:latest
```

If you need to run it in STDIO mode instead, override the transport setting:

```
docker run -it --rm mcp-grafana:latest -t stdio
```

### Testing

There are three types of tests available:

1. Unit Tests (no external dependencies required):

```bash
mise run test-unit
```

You can also run unit tests with:

```bash
mise run test
```

2. Integration Tests (requires docker containers to be up and running):

```bash
mise run test-integration
```

3. Cloud Tests (requires cloud Grafana instance and credentials):

```bash
mise run test-cloud
```

> Note: Cloud tests are automatically configured in CI. For local development, you'll need to set up your own Grafana Cloud instance and credentials.

More comprehensive integration tests will require a Grafana instance to be running locally on port 3000; you can start one with Docker Compose:

```bash
docker-compose up -d
```

If you're adding more tools, please add integration tests for them. The existing tests should be a good starting point.

### Linting

To lint the code, run:

```bash
mise run lint
```

This includes a custom linter that checks for unescaped commas in `jsonschema` struct tags. The commas in `description` fields must be escaped with `\\,` to prevent silent truncation. You can run just this linter with:

```bash
mise run lint-jsonschema
```

See the [JSONSchema Linter documentation](internal/linter/jsonschema/README.md) for more details.

## License

This project is licensed under the [Apache License, Version 2.0](LICENSE).

[mcp]: https://modelcontextprotocol.io/
[service-account]: https://grafana.com/docs/grafana/latest/administration/service-accounts/#add-a-token-to-a-service-account-in-grafana
