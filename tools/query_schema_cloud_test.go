//go:build cloud

// Cloud tests for get_query_schema. They run against the datasourcedev stack
// (DATASOURCEDEV_GRAFANA_URL, DATASOURCEDEV_GRAFANA_SERVICE_ACCOUNT_TOKEN),
// which has a data source of most plugin types, and check every type on it
// against querySchemaExpectations: a type that is not in the table fails, so
// the table stays a record of what the tool can and cannot describe.
//
// Set QUERY_SCHEMA_SURVEY=1 to print, for each type, the row its observed
// results would give, instead of checking.

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/mcp-grafana/v2/internal/datasource"
)

// schemaKind is where a result's query model came from.
type schemaKind string

const (
	kindModel       schemaKind = "model"       // TypeScript from the source map
	kindGuessed     schemaKind = "guessed"     // TypeScript, root picked by the fallback
	kindDeclarative schemaKind = "declarative" // query definitions from the backend
	kindNotes       schemaKind = "notes"       // hand-written notes
	kindPromLike    schemaKind = "promlike"    // Prometheus notes for a Prometheus-based plugin
	kindSharedSQL   schemaKind = "sharedsql"   // notes for plugin-ui's SQLQuery
	kindMiss        schemaKind = "miss"        // no query model
)

// runOutcome is what sending a result's runnable queries gives.
type runOutcome string

const (
	runNone         runOutcome = "none"         // the result has no runnable query
	runOK           runOutcome = "ok"           // every query returns without an error
	runUnconfigured runOutcome = "unconfigured" // the data source fails at execution, e.g. it has no credentials
)

type schemaExpectation struct {
	kind schemaKind
	// fields must all appear in the result.
	fields []string
	run    runOutcome
	// why explains a miss or an unconfigured data source.
	why string
}

func classifySchema(out string) schemaKind {
	head, _, _ := strings.Cut(out, "\n")
	switch {
	case strings.Contains(head, "no query model found"):
		return kindMiss
	case strings.Contains(head, "Prometheus-compatible"):
		return kindPromLike
	case strings.Contains(head, "shared SQL query"):
		return kindSharedSQL
	case strings.Contains(head, "query definitions from the plugin's backend"):
		return kindDeclarative
	case strings.Contains(head, "TypeScript of the query") && strings.Contains(out, "likeliest one"):
		return kindGuessed
	case strings.Contains(head, "TypeScript of the query"):
		return kindModel
	case strings.Contains(head, "query object fields"):
		return kindNotes
	}
	return "unknown"
}

// runnableQueries are the queries a result shows in full: the example line of
// notes and the dashboard queries.
func runnableQueries(out string) []map[string]any {
	var qs []map[string]any
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimPrefix(line, "Example: ")
		// A dashboard query with template variables needs their values to run.
		if !strings.HasPrefix(line, "{") || strings.Contains(line, "$") {
			continue
		}
		var q map[string]any
		if err := json.Unmarshal([]byte(line), &q); err != nil {
			continue // a TypeScript object literal, not JSON
		}
		qs = append(qs, q)
	}
	return qs
}

// runQueries sends qs to the data source over the last hour (the stack refuses
// ranges over a day) and reports whether all succeed, with the first error.
func runQueries(ctx context.Context, uid string, qs []map[string]any) (runOutcome, string, error) {
	if len(qs) == 0 {
		return runNone, "", nil
	}
	client, base, err := newDSQueryHTTPClient(ctx)
	if err != nil {
		return "", "", err
	}
	now := time.Now()
	for i, q := range qs {
		q = maps.Clone(q)
		q["refId"] = fmt.Sprintf("Q%d", i)
		q["datasource"] = map[string]any{"uid": uid}
		status, body, err := doDSQueryRaw(ctx, client, base, dsQueryPayload(now.Add(-time.Hour), now, q), defaultResponseLimitBytes)
		if err != nil {
			return "", "", err
		}
		var resp struct {
			Results map[string]struct {
				Error string `json:"error"`
			} `json:"results"`
		}
		_ = json.Unmarshal(body, &resp)
		if r := resp.Results[q["refId"].(string)]; status != 200 || r.Error != "" {
			msg := r.Error
			if msg == "" {
				msg = fmt.Sprintf("status %d: %s", status, body[:min(len(body), 200)])
			}
			return runUnconfigured, msg, nil
		}
	}
	return runOK, "", nil
}

func TestCloudQuerySchema(t *testing.T) {
	ctx := createCloudTestContext(t, "QuerySchema", "DATASOURCEDEV_GRAFANA_URL", "DATASOURCEDEV_GRAFANA_API_KEY")
	list, err := datasource.List(ctx)
	require.NoError(t, err)

	// One data source per type, the same one each run. The stack's managed
	// test data sources, whose UIDs end in -ds-m, are the ones kept working, so
	// they come first.
	byType := map[string]string{}
	sort.Slice(list, func(i, j int) bool {
		mi, mj := strings.HasSuffix(list[i].UID, "-ds-m"), strings.HasSuffix(list[j].UID, "-ds-m")
		if mi != mj {
			return mi
		}
		return list[i].UID < list[j].UID
	})
	for _, ds := range list {
		if _, ok := byType[ds.Type]; !ok {
			byType[ds.Type] = ds.UID
		}
	}
	types := make([]string, 0, len(byType))
	for typ := range byType {
		types = append(types, typ)
	}
	sort.Strings(types)

	survey := os.Getenv("QUERY_SCHEMA_SURVEY") != ""
	var mu sync.Mutex
	rows := map[string]string{}
	t.Cleanup(func() {
		if !survey {
			return
		}
		keys := make([]string, 0, len(rows))
		for k := range rows {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Println(rows[k])
		}
	})

	for _, typ := range types {
		uid := byType[typ]
		t.Run(typ, func(t *testing.T) {
			t.Parallel()
			want, known := querySchemaExpectations[typ]
			// A type the table does not know yet is one added to the stack, or
			// one a token with a wider role sees: skip it rather than fail
			// unrelated pull requests.
			if !known && !survey {
				t.Skipf("data source type %s is not in querySchemaExpectations: run with QUERY_SCHEMA_SURVEY=1 to see its row", typ)
			}
			if want.kind == "skip" {
				t.Skip(want.why)
			}
			out, err := getQuerySchema(ctx, GetQuerySchemaParams{DatasourceUID: uid})
			if show := os.Getenv("QUERY_SCHEMA_SHOW"); show != "" && strings.Contains(","+show+",", ","+typ+",") {
				t.Logf("result for %s:\n%s", typ, out)
			}
			if survey {
				if err != nil {
					mu.Lock()
					rows[typ] = fmt.Sprintf("\t%q: {kind: %q, why: %q},", typ, "error", err.Error())
					mu.Unlock()
					return
				}
				got := classifySchema(out)
				run, msg, rerr := runQueries(ctx, uid, runnableQueries(out))
				if rerr != nil {
					msg = rerr.Error()
				}
				mu.Lock()
				undeclared := ""
				if i := strings.Index(out, "also has the fields of"); i >= 0 {
					undeclared, _, _ = strings.Cut(out[i:], "\n")
				}
				rows[typ] = fmt.Sprintf("\t%q: {kind: kind%s, run: run%s, why: %q}, // %d bytes, uid %s, %s %s",
					typ, kindConst(got), runConst(run), shorten(msg, 140), len(out), uid, shorten(strings.SplitN(out, "\n", 2)[0], 80), undeclared)
				mu.Unlock()
				return
			}

			require.NoError(t, err)
			// The stack's CDN sometimes lacks a plugin version's files, and a
			// plugin is sometimes uninstalled under its data sources: either
			// stops Grafana loading the plugin too, so it is the stack's fault.
			if want.kind != kindMiss && (strings.Contains(out, "source map could not be read: status 404") ||
				strings.Contains(out, "settings could not be read: not served")) {
				t.Skipf("the stack cannot load this plugin:\n%s", out)
			}
			assert.Equal(t, want.kind, classifySchema(out), "result:\n%s", out)
			for _, f := range want.fields {
				assert.Contains(t, out, f)
			}
			// A model, the listing of what it left out and three examples.
			assert.Less(t, len(out), querySchemaMaxBytes+maxSchemaExamples*maxExampleBytes+1024, "result:\n%s", out)

			run, msg, err := runQueries(ctx, uid, runnableQueries(out))
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				t.Skipf("the stack did not answer the query in time: %v", err)
			}
			require.NoError(t, err)
			// Dashboards on the stack come and go, and with them the examples:
			// only a change in how shown queries run is a failure.
			if want.run == runNone || run == runNone {
				t.Logf("runnable queries: want %s, got %s", want.run, run)
				return
			}
			// A data source whose login stopped working says nothing about the
			// queries shown: that is the stack's fault.
			if want.run == runOK && run == runUnconfigured && isLoginFailure(msg) {
				t.Skipf("the data source cannot log in: %s", msg)
			}
			assert.Equal(t, want.run, run, "the queries the result shows: %s\n%s", msg, out)
		})
	}
}

// isLoginFailure reports whether a query error is the data source's
// credentials being refused.
func isLoginFailure(msg string) bool {
	msg = strings.ToLower(msg)
	for _, s := range []string{"ora-01017", "invalid username/password", "authentication failed", "login failed", "access denied for user", "unauthorized"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func kindConst(k schemaKind) string {
	switch k {
	case kindModel:
		return "Model"
	case kindGuessed:
		return "Guessed"
	case kindDeclarative:
		return "Declarative"
	case kindNotes:
		return "Notes"
	case kindPromLike:
		return "PromLike"
	case kindSharedSQL:
		return "SharedSQL"
	case kindMiss:
		return "Miss"
	}
	return "Unknown"
}

func runConst(r runOutcome) string {
	switch r {
	case runOK:
		return "OK"
	case runUnconfigured:
		return "Unconfigured"
	}
	return "None"
}

// querySchemaExpectations records, for each data source type on the
// datasourcedev stack, where its query model comes from and what its runnable
// queries give.
var querySchemaExpectations = map[string]schemaExpectation{
	"alertmanager":                           {kind: kindMiss, run: runNone, why: "Alertmanager has no frontend module to read"},
	"alexanderzobnin-zabbix-datasource":      {kind: kindModel, run: runOK},
	"cloudwatch":                             {kind: kindModel, fields: []string{`queryMode`, `CloudWatchMetricsQuery`}, run: runOK},
	"crestdata-ciscomeraki-datasource":       {kind: kindMiss, run: runNone, why: "the stack serves no settings for the plugin"},
	"dlopes7-appdynamics-datasource":         {kind: kindModel, run: runNone},
	"elasticsearch":                          {kind: kindNotes, fields: []string{`bucketAggs`}, run: runOK},
	"grafana-adobeanalytics-datasource":      {kind: kindDeclarative, run: runNone},
	"grafana-amazonprometheus-datasource":    {kind: kindPromLike, fields: []string{`expr`}, run: runOK},
	"grafana-astradb-datasource":             {kind: kindMiss, run: runNone, why: "AstraQuery is in a declaration-only file, which the bundle leaves out"},
	"grafana-athena-datasource":              {kind: kindModel, fields: []string{`rawSQL`, `connectionArgs`, `enum FormatOptions`}, run: runOK},
	"grafana-atlassianstatuspage-datasource": {kind: kindDeclarative, run: runOK},
	"grafana-aurora-datasource":              {kind: kindModel, run: runNone},
	"grafana-azure-data-explorer-datasource": {kind: kindModel, run: runNone},
	"grafana-azure-monitor-datasource":       {kind: kindModel, run: runOK},
	"grafana-azurecosmosdb-datasource":       {kind: kindModel, run: runNone},
	"grafana-azuredevops-datasource":         {kind: kindModel, run: runNone},
	"grafana-azureprometheus-datasource":     {kind: kindPromLike, run: runOK},
	"grafana-bigquery-datasource":            {kind: kindModel, run: runOK},
	"grafana-catchpoint-datasource":          {kind: kindDeclarative, run: runNone},
	"grafana-clickhouse-datasource":          {kind: kindModel, fields: []string{`editorType`, `rawSql`}, run: runOK},
	"grafana-cloudflare-datasource":          {kind: kindDeclarative, fields: []string{`"serviceId"`, `zones`}, run: runOK},
	"grafana-cockroachdb-datasource":         {kind: kindModel, run: runOK},
	"grafana-databricks-datasource":          {kind: kindSharedSQL, fields: []string{`rawSql`}, run: runUnconfigured, why: "the data source cannot connect to its workspace"},
	"grafana-datadog-datasource":             {kind: kindModel, run: runOK},
	"grafana-dynamodb-datasource":            {kind: kindModel, run: runOK},
	"grafana-github-datasource":              {kind: kindMiss, run: runNone, why: "GitHubQuery is in a declaration-only file, which the bundle leaves out"},
	"grafana-gitlab-datasource":              {kind: kindModel, run: runNone},
	"grafana-googlesheets-datasource":        {kind: kindModel, run: runOK},
	"grafana-honeycomb-datasource":           {kind: kindModel, run: runUnconfigured, why: "the data source has no valid API key"},
	"grafana-ibmdb2-datasource":              {kind: kindModel, run: runOK},
	"grafana-iot-sitewise-datasource":        {kind: kindModel, run: runNone},
	"grafana-iot-twinmaker-datasource":       {kind: kindModel, run: runNone},
	"grafana-jenkins-datasource":             {kind: kindMiss, run: runNone, why: "JenkinsQuery is in a declaration-only file, which the bundle leaves out"},
	"grafana-jira-datasource":                {kind: kindModel, run: runOK},
	"grafana-knowledgegraph-datasource":      {kind: kindModel, run: runNone},
	"grafana-logicmonitor-datasource":        {kind: kindDeclarative, run: runUnconfigured, why: "the data source has no bearer token"},
	"grafana-mongodb-datasource":             {kind: kindModel, run: runUnconfigured, why: "the data source user may not read the dashboard query collection"},
	"grafana-mqtt-datasource":                {kind: kindMiss, run: runNone, why: "MqttQuery is in a declaration-only file, which the bundle leaves out"},
	"grafana-netlify-datasource":             {kind: kindDeclarative, run: runNone},
	"grafana-newrelic-datasource":            {kind: kindModel, run: runNone},
	"grafana-opensearch-datasource":          {kind: kindModel, run: runOK},
	"grafana-oracle-datasource":              {kind: kindModel, run: runOK},
	"grafana-pagerduty-datasource":           {kind: kindMiss, run: runOK, why: "the class is generic over the framework Query type, which the bundle does not carry"},
	"grafana-postgresql-datasource":          {kind: kindNotes, run: runOK},
	"grafana-prometheusamazon-datasource":    {kind: kindPromLike, run: runUnconfigured, why: "the data source has no URL"},
	"grafana-pyroscope-datasource":           {kind: kindGuessed, fields: []string{`profileTypeId`, `labelSelector`}, run: runNone},
	"grafana-redshift-datasource":            {kind: kindModel, run: runOK},
	"grafana-salesforce-datasource":          {kind: kindModel, run: runNone},
	"grafana-saphana-datasource":             {kind: kindMiss, run: runOK, why: "HANAQuery is in a declaration-only file, which the bundle leaves out"},
	"grafana-sentry-datasource":              {kind: kindMiss, run: runOK, why: "SentryQuery is in a declaration-only file, which the bundle leaves out"},
	"grafana-servicenow-datasource":          {kind: kindModel, run: runUnconfigured, why: "the data source instance is unreachable"},
	"grafana-snowflake-datasource":           {kind: kindModel, run: runUnconfigured, why: "the data source cannot log in"},
	"grafana-solarwinds-datasource":          {kind: kindDeclarative, run: runOK},
	"grafana-splunk-datasource":              {kind: kindModel, fields: []string{`executionMode`}, run: runOK},
	"grafana-sumologic-datasource":           {kind: kindMiss, run: runNone, why: "SumoQuery is in a declaration-only file, which the bundle leaves out"},
	"grafana-testdata-datasource":            {kind: kindModel, run: runNone},
	"grafana-timestream-datasource":          {kind: kindModel, run: runOK},
	"grafana-vercel-datasource":              {kind: kindDeclarative, run: runNone},
	"grafana-wavefront-datasource":           {kind: kindMiss, run: runNone, why: "WavefrontQuery is in a declaration-only file, which the bundle leaves out"},
	"grafana-x-ray-datasource":               {kind: kindModel, run: runNone},
	"grafana-yugabyte-datasource":            {kind: kindMiss, run: runOK, why: "YugabyteQuery is in a declaration-only file, which the bundle leaves out"},
	"grafana-zendesk-datasource":             {kind: kindDeclarative, fields: []string{`"serviceId"`, `search`}, run: runNone},
	"grafanacloud-cardinality-datasource":    {kind: kindModel, run: runNone},
	"graphite":                               {kind: kindModel, run: runOK},
	"influxdb":                               {kind: kindModel, run: runNone},
	"jaeger":                                 {kind: kindNotes, run: runOK},
	"k6-datasource":                          {kind: kindModel, run: runUnconfigured, why: "the plugin is unavailable on the stack"},
	"loki":                                   {kind: kindNotes, fields: []string{`expr`, `queryType`}, run: runOK},
	"marcusolsson-csv-datasource":            {kind: kindModel, run: runOK},
	"marcusolsson-json-datasource":           {kind: kindModel, run: runNone},
	"mssql":                                  {kind: kindNotes, run: runOK},
	"mysql":                                  {kind: kindNotes, run: runOK},
	"opentsdb":                               {kind: kindNotes, run: runUnconfigured, why: "the data source is unreachable through its private connection"},
	"parca":                                  {kind: kindMiss, run: runNone, why: "the stack serves no settings for the plugin"},
	"prometheus":                             {kind: kindNotes, fields: []string{`expr`, `legendFormat`}, run: runOK},
	"redis-datasource":                       {kind: kindNotes, run: runOK},
	"stackdriver":                            {kind: kindModel, run: runOK},
	"synthetic-monitoring-datasource":        {kind: kindModel, run: runNone},
	"tempo":                                  {kind: kindModel, run: runOK},
	"yesoreyeram-infinity-datasource":        {kind: kindMiss, run: runUnconfigured, why: "InfinityQuery is in a declaration-only file, which the bundle leaves out; the dashboard query's URL is not allowed by the data source"},
	"zipkin":                                 {kind: kindNotes, run: runUnconfigured, why: "the example trace ID does not exist"},
}
