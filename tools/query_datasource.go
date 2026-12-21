package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/grafana/grafana-openapi-client-go/models"
	"github.com/grafana/grafana-plugin-sdk-go/backend/gtime"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/internal/datasource"
	"github.com/invopop/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// query_datasource has a direct values handler and an App source that adds chart presentation.
const (
	defaultDSFrom          = "now-1h"
	defaultDSTo            = "now"
	defaultDSMaxDataPoints = 1000
	directResultBytes      = 32 << 10
	directDefaultPoints    = 20
	maxDSResultBytes       = 1 << 20
	maxDSTitleChars        = 100
)

// dsTime is a time of /api/ds/query: a string, or an integer of epoch milliseconds (tool.6).
type dsTime string

func (t *dsTime) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		*t = dsTime(s)
		return nil
	}
	var n int64
	if err := json.Unmarshal(data, &n); err != nil {
		return fmt.Errorf("must be a string or an integer, got: %s", data)
	}
	*t = dsTime(strconv.FormatInt(n, 10))
	return nil
}

func (dsTime) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{AnyOf: []*jsonschema.Schema{{Type: "string"}, {Type: "integer"}}}
}

type datasourceValuesParams struct {
	DatasourceUID string           `json:"datasourceUid" jsonschema:"required,description=UID of the data source. All queries use this data source."`
	Queries       []map[string]any `json:"queries" jsonschema:"required,description=The queries of /api/ds/query: a unique refId and the fields of the data source\\, for example expr and legendFormat for Prometheus."`
	From          dsTime           `json:"from,omitempty" jsonschema:"description=Start of the time range\\, in a format that /api/ds/query accepts\\, for example now-6h or epoch milliseconds. Defaults to now-1h."`
	To            dsTime           `json:"to,omitempty" jsonschema:"description=End of the time range\\, in a format that /api/ds/query accepts\\, for example now or epoch milliseconds. Defaults to now."`
}

type QueryDatasourceParams struct {
	datasourceValuesParams
	Type        dsChartType    `json:"type,omitempty" jsonschema:"description=Optional chart to draw. With no type\\, the chart comes from the data. get_chart_options gives the data that a chart needs."`
	Unit        string         `json:"unit,omitempty" jsonschema:"minLength=1,description=Optional Grafana unit ID for all values\\, for example bytes\\, percent or reqps."`
	Title       *dsTitle       `json:"title,omitempty" jsonschema:"description=Optional title of the chart\\, for example HTTP requests by handler. The chart shows it as a panel title."`
	Options     map[string]any `json:"options,omitempty" jsonschema:"description=Optional panel options of the chart\\, as in a Grafana panel JSON. Needs type. Do not guess: get_chart_options lists them."`
	FieldConfig map[string]any `json:"fieldConfig,omitempty" jsonschema:"description=Optional field options of the chart: defaults and overrides\\, as in a Grafana panel JSON. Needs type. get_chart_options lists them."`
	DataLines   bool           `json:"dataLines,omitempty" jsonschema:"description=With true\\, the result also has one line for each number field with its points\\, min\\, max and last value."`
	Debug       bool           `json:"debug,omitempty" jsonschema:"description=With true\\, the result also has log lines that say what the tool did with the arguments\\, to find the cause of a problem."`
}

// dsTitle is the title of the chart (tool.31). The schema is that of the contract: some text that is not white space,
// of at most maxTitleChars characters. The field tag gives the description. The field is a pointer, so an empty title
// is not taken for no title.
type dsTitle string

func (dsTitle) JSONSchema() *jsonschema.Schema {
	maxLength := uint64(maxDSTitleChars)
	return &jsonschema.Schema{Type: "string", Pattern: `\S`, MaxLength: &maxLength}
}

// validate checks the schema of the title (tool.4). The length is in code points, as in JSON Schema.
func (t *dsTitle) validate() error {
	if t == nil {
		return nil
	}
	if !strings.ContainsFunc(string(*t), func(r rune) bool { return !isECMAScriptSpace(r) }) {
		return fmt.Errorf("title must have a character that is not white space")
	}
	if utf8.RuneCountInString(string(*t)) > maxDSTitleChars {
		return fmt.Errorf("title must be at most %d characters", maxDSTitleChars)
	}
	return nil
}

// text is the title, or "" with no title.
func (t *dsTitle) text() string {
	if t == nil {
		return ""
	}
	return string(*t)
}

// isECMAScriptSpace reports whether \s of an ECMAScript regular expression, the dialect of JSON Schema, matches r.
func isECMAScriptSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// dsChartType is a chart of chart-types.json (tool.7). With no type, the Source picks the chart.
type dsChartType string

func (dsChartType) JSONSchema() *jsonschema.Schema {
	names := vizChartNames()
	enum := make([]any, len(names))
	for i, n := range names {
		enum[i] = n
	}
	return &jsonschema.Schema{Type: "string", Enum: enum}
}

// QueryDatasourceResult is the structured content of the tool result (viz-contract schemas/tool-result.schema.json).
type QueryDatasourceResult struct {
	Chart        string          `json:"chart"`
	Panel        dsPanel         `json:"panel"`
	Alternatives []dsAlternative `json:"alternatives"`
	// Queries are the queries of the arguments with the format that the chart needs (tool.86).
	Queries    []map[string]any `json:"queries,omitempty"`
	Data       dsData           `json:"data"`
	GrafanaURL string           `json:"grafanaUrl,omitempty"`
	// DatasourceName is the display name of the data source, for the App to show in place of its UID.
	DatasourceName string              `json:"datasourceName,omitempty"`
	Suggestions    map[string][]string `json:"suggestions,omitempty"`
	Save           dsSave              `json:"save"`

	// notes are for render_grafana_app, not for the App (tool.28, tool.29).
	notes []string
	// listed has the tools that the server lists, so the chart line names only those.
	listed saveListing
	// dataLines are for render_grafana_app, with dataLines true (tool.53).
	dataLines []string
}

// AppDataLines gives the data lines, after the chart line (tool.53).
func (r *QueryDatasourceResult) AppDataLines() []string { return r.dataLines }

// AppChartLine tells the model the chart of the result, and the tools that take it (tool.46, save.29). It names a
// tool only when the server lists it.
func (r *QueryDatasourceResult) AppChartLine() string {
	line := fmt.Sprintf("Chart: %s.", r.Chart)
	if !r.listed.noChartOptions {
		line += " get_chart_options lists its options."
	}
	if r.listed.dashboard || r.listed.notebook {
		line += " save_chart saves it to a dashboard."
		// The model does not read the structured content, so the line gives the format of the queries (save.29).
		if len(r.Queries) > 0 {
			line += fmt.Sprintf(" Save it with format %v on each query.", r.Queries[0]["format"])
		}
	}
	return line
}

// AppNotes gives one note for each failed query (tool.29).
func (r *QueryDatasourceResult) AppNotes() []string { return r.notes }

// failedQueryNotes makes the note of each entry with an error, in the order of the refIds. The text is the
// query-failed message of notices.json (tool.29).
func failedQueryNotes(results map[string]vizResult) []string {
	refIDs := make([]string, 0, len(results))
	for refID, e := range results {
		if e.Error != "" {
			refIDs = append(refIDs, refID)
		}
	}
	slices.Sort(refIDs)
	notes := make([]string, 0, len(refIDs))
	for _, refID := range refIDs {
		notes = append(notes, fmt.Sprintf("Query %s failed: %s", refID, results[refID].Error))
	}
	return notes
}

// emptyQueryNotes shows the first suggestion per empty target, falling back to the schema tool when listed.
func emptyQueryNotes(results map[string]vizResult, listed saveListing, suggestions map[string][]string) []string {
	var refIDs []string
	for refID, e := range results {
		if e.Error == "" && !hasRows(e) && (listed.querySchema || len(suggestions[refID]) > 0) {
			refIDs = append(refIDs, refID)
		}
	}
	slices.Sort(refIDs)
	notes := make([]string, 0, len(refIDs))
	for _, refID := range refIDs {
		if actions := suggestions[refID]; len(actions) > 0 {
			note := fmt.Sprintf("Query %s: %s", refID, actions[0])
			if utf8.RuneCountInString(note) > maxAppNoteChars {
				note = fmt.Sprintf("Query %s returned no rows. See suggestions for the full diagnostic.", refID)
				if utf8.RuneCountInString(note) > maxAppNoteChars {
					note = "An empty query has a diagnostic in suggestions, keyed by refId."
				}
			}
			notes = append(notes, note)
			continue
		}
		notes = append(notes, fmt.Sprintf("Query %s returned no rows. If data was expected, get_query_schema describes the query object of the data source.", refID))
	}
	return notes
}

// hasRows reports whether any frame of a result has a row.
func hasRows(r vizResult) bool {
	for _, f := range r.Frames {
		if len(f.Data.Values) == 0 {
			continue
		}
		var col []json.RawMessage
		if json.Unmarshal(f.Data.Values[0], &col) == nil && len(col) > 0 {
			return true
		}
	}
	return false
}

// dsSave tells the App if the user can save the chart (tool.51), and to which targets. Available is true when any
// target is, so an App that reads only it still shows Save.
type dsSave struct {
	Available bool `json:"available"`
	Dashboard bool `json:"dashboard"`
	Notebook  bool `json:"notebook"`
}

// saveListing says which tools the server lists next to query_datasource: the targets of save_chart, and
// get_chart_options. The zero value has no save_chart and has get_chart_options. noChartOptions is true when the
// policy of the server denies get_chart_options: the texts for the model then do not name that tool. querySchema is
// true when the server lists get_query_schema, which the note of a query with no rows names.
type saveListing struct{ restricted, dashboard, notebook, noChartOptions, querySchema, metricNames, labelValues bool }

type dsPanel struct {
	Type        string         `json:"type"`
	Title       string         `json:"title,omitempty"`
	Options     map[string]any `json:"options"`
	FieldConfig map[string]any `json:"fieldConfig,omitempty"`
}

// dsPanelOf makes the panel of a chart: the panel ID and the options of its row, and the unit and the title of the
// arguments (tool.22, tool.31).
func dsPanelOf(chart vizChart, unit, title string) dsPanel {
	panel := dsPanel{Type: chart.Panel, Title: title, Options: deepCopy(chart.Options)}
	if unit != "" {
		panel.FieldConfig = map[string]any{"defaults": map[string]any{"unit": unit}}
	}
	return panel
}

// withChartOptions adds the checked options and fieldConfig of the arguments to the panel of the chart of type
// (tool.41). It writes only the options that the arguments have (tool.42).
func (panel dsPanel) withChartOptions(args QueryDatasourceParams, options, defaults map[string]any) dsPanel {
	for path, value := range options {
		setPath(panel.Options, path, value)
	}
	if args.FieldConfig == nil {
		return panel
	}
	panel.FieldConfig = maps.Clone(args.FieldConfig)
	if defaults != nil || args.Unit != "" {
		defaults = nested(defaults)
		if args.Unit != "" {
			defaults["unit"] = args.Unit
		}
		panel.FieldConfig["defaults"] = defaults
	}
	return panel
}

type dsAlternative struct {
	Chart   string           `json:"chart"`
	Panel   dsPanel          `json:"panel"`
	Queries []map[string]any `json:"queries,omitempty"`
}

// dsChartQueries gives the queries of the arguments, each with the format of the queryFormat of the chart, when
// that format matches the frames. Else it gives nil (tool.86).
func dsChartQueries(chart string, summary map[string]any, queries []map[string]any) []map[string]any {
	c := vizChartByName(vizCharts, chart)
	if c == nil || c.QueryFormat == nil || !vizMatches(summary, c.QueryFormat.When) {
		return nil
	}
	out := make([]map[string]any, len(queries))
	for i, q := range queries {
		out[i] = make(map[string]any, len(q)+1)
		maps.Copy(out[i], q)
		out[i]["format"] = c.QueryFormat.Format
	}
	return out
}

type dsData struct {
	Range      dsRange         `json:"range"`
	CapturedAt int64           `json:"capturedAt"`
	Results    json.RawMessage `json:"results"`
}

type dsRange struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

// dsNow is the clock of the Source. The conformance tests set it.
var dsNow = time.Now

// queryDatasourceWith runs the query. listed has the save_chart targets the server lists (tool.51).
func queryDatasourceWith(ctx context.Context, args QueryDatasourceParams, listed saveListing) (*mcp.CallToolResult, error) {
	if args.DatasourceUID == "" {
		return nil, fmt.Errorf("datasourceUid is required")
	}
	if args.Type != "" && vizChartByName(vizCharts, string(args.Type)) == nil {
		return nil, fmt.Errorf("type must be one of: %s", strings.Join(vizChartNames(), ", "))
	}
	if err := args.Title.validate(); err != nil {
		return nil, err
	}
	// The options belong to the chart of type, so the Source never applies them to a chart that it picks (tool.36).
	if args.Type == "" && (args.Options != nil || args.FieldConfig != nil) {
		return nil, fmt.Errorf("options and fieldConfig need type")
	}
	log := vizDebugLogFrom(ctx)
	from, to, err := resolveDSRange(args.From, args.To, dsNow())
	if err != nil {
		return nil, err
	}
	log.add("debug", "time range", "from", strconv.FormatInt(from.UnixMilli(), 10), "to", strconv.FormatInt(to.UnixMilli(), 10),
		"defaultFrom", strconv.FormatBool(args.From == ""), "defaultTo", strconv.FormatBool(args.To == ""))
	queries, err := prepareDSQueries(args.DatasourceUID, args.Queries, from, to)
	if err != nil {
		return nil, err
	}
	// The check of the options runs before the query (tool.39).
	options, defaults, problems := checkChartOptions(args)
	if invalid := invalidChartOptions(string(args.Type), problems, listed); invalid != nil {
		return invalid, nil
	}
	// The check of save.available runs next to the query (tool.51).
	canSave := make(chan dsSave, 1)
	go func() {
		var save dsSave
		if listed.dashboard || listed.notebook {
			dash, nb := saveAccess(ctx)
			save.Dashboard, save.Notebook = listed.dashboard && dash, listed.notebook && nb
			save.Available = save.Dashboard || save.Notebook
		}
		canSave <- save
	}()
	batch, err := queryGrafanaBatch(ctx, args.DatasourceUID, queries, args.From, args.To, from, to, maxDSResultBytes, listed)
	if errors.Is(err, errResponseBodyTooLarge) {
		return dsTooLarge(maxDSResultBytes), nil
	}
	if err != nil {
		return nil, err
	}
	results := batch.results
	summary := vizSummary(results)
	chart, alternatives, code, mismatch := chooseDSChart(summary, args.Type, args.Unit, args.Title.text())
	if mismatch == "" {
		log.add("info", "chart", "chart", chart.Name, "cause", dsChartCause(args.Type, summary, chart), "alternatives", strconv.Itoa(len(alternatives)))
	}
	if mismatch != "" {
		return dsToolError(code, mismatch), nil
	}
	for i := range alternatives {
		alternatives[i].Queries = dsChartQueries(alternatives[i].Chart, summary, args.Queries)
	}
	result := &QueryDatasourceResult{
		Chart:        chart.Name,
		Queries:      dsChartQueries(chart.Name, summary, args.Queries),
		Panel:        dsPanelOf(*chart, args.Unit, args.Title.text()).withChartOptions(args, options, defaults),
		Alternatives: alternatives,
		Data: dsData{
			Range:      dsRange{From: from.UnixMilli(), To: to.UnixMilli()},
			CapturedAt: batch.capturedAt,
			Results:    batch.raw,
		},
		Save:   <-canSave,
		notes:  failedQueryNotes(results),
		listed: listed,
	}
	if args.DataLines {
		refIDs := make([]string, 0, len(args.Queries))
		for _, q := range args.Queries {
			if id, ok := q["refId"].(string); ok {
				refIDs = append(refIDs, id)
			}
		}
		result.dataLines = vizDataLines(refIDs, results, summary)
	}
	// The App links to Grafana when the Source knows a URL a browser can open (tool.27).
	if url, err := grafanaBaseURLFromContext(ctx); err == nil {
		result.GrafanaURL = url
	}
	if ds := batch.source; ds != nil {
		result.DatasourceName = ds.Name
		result.Suggestions = batch.suggestions
	}
	result.notes = append(result.notes, emptyQueryNotes(results, listed, result.Suggestions)...)
	// Past the budget the Source gives the too-large tool error, and no structured content (tool.24). The size is that
	// of the result with the results as they came, so they are not encoded again here; json.Marshal compacts them
	// later, so the result is never larger.
	size, err := dsResultSize(*result)
	if err != nil {
		return nil, err
	}
	if size > maxDSResultBytes {
		return dsTooLarge(maxDSResultBytes), nil
	}
	out := mcpgrafana.NewToolResultText(fmt.Sprintf("Queried data source %s.", args.DatasourceUID))
	out.StructuredContent = result
	return out, nil
}

type grafanaBatchResult struct {
	source      *models.DataSource
	capturedAt  int64
	raw         json.RawMessage
	results     map[string]vizResult
	suggestions map[string][]string
}

// Mirrors Grafana promlib CalculatePrometheusInterval and calculateRateInterval.
func datasourcePrometheusTiming(ds *models.DataSource, q map[string]any, expr string, window time.Duration) (string, time.Duration, error) {
	stepMs, _ := json.Marshal(q["intervalMs"])
	ms, err := strconv.ParseFloat(string(stepMs), 64)
	if err != nil || ms < 1 || ms > float64((1<<63-1)/int64(time.Millisecond)) {
		return "", 0, fmt.Errorf("invalid intervalMs for query %v", q["refId"])
	}
	settings, _ := ds.JSONData.(map[string]any)
	dsInterval, _ := settings["timeInterval"].(string)
	interval, _ := q["interval"].(string)
	intervalVariable := false
	rateVariable := false
	switch interval {
	case "$__rate_interval", "${__rate_interval}", "$__rate_interval_ms", "${__rate_interval_ms}":
		rateVariable = true
		interval = ""
	case "$__interval", "${__interval}", "$__interval_ms", "${__interval_ms}":
		intervalVariable = true
		interval = ""
	case "0s":
		interval = ""
	}
	step, err := gtime.GetIntervalFrom(dsInterval, interval, int64(ms), 15*time.Second)
	if err != nil || step <= 0 {
		return "", 0, fmt.Errorf("invalid interval for query %v", q["refId"])
	}
	scrape, err := gtime.GetIntervalFrom(dsInterval, interval, 0, 15*time.Second)
	if err != nil || scrape <= 0 {
		return "", 0, fmt.Errorf("invalid datasource scrape interval")
	}
	points, err := strconv.ParseFloat(fmt.Sprint(q["maxDataPoints"]), 64)
	if err != nil || points < 1 {
		return "", 0, fmt.Errorf("invalid maxDataPoints for query %v", q["refId"])
	}
	if calculated := time.Duration(float64(window) / points); calculated >= step {
		step = gtime.RoundInterval(calculated)
	}
	step = max(step, gtime.RoundInterval(window/11000))
	if intervalVariable {
		scrape = step
	}
	rate := max(step+scrape, 4*scrape)
	if rateVariable {
		step = rate
	} else if f := q["intervalFactor"]; f != nil {
		value := fmt.Sprint(f)
		if number, ok := f.(float64); ok {
			value = strconv.FormatFloat(number, 'f', -1, 64)
		}
		factor, err := strconv.ParseInt(value, 10, 64)
		if err != nil || factor < 0 || factor > int64((1<<63-1)/step) {
			return "", 0, fmt.Errorf("invalid intervalFactor for query %v", q["refId"])
		}
		step *= time.Duration(max(int64(1), factor))
		rate = max(step+scrape, 4*scrape)
	}
	return promGuardMacros(expr, window, step.Milliseconds(), rate.Milliseconds()), step, nil
}

func queryGrafanaBatch(ctx context.Context, uid string, queries []map[string]any, fromExpr, toExpr dsTime, from, to time.Time, limit int, listed saveListing) (*grafanaBatchResult, error) {
	client, baseURL, err := newDSQueryHTTPClient(ctx)
	if err != nil {
		return nil, err
	}
	var ds *models.DataSource
	mode := mcpgrafana.GrafanaConfigFromContext(ctx).PrometheusGuardrailMode
	policy := len(prometheusEnforcedMatchers(ctx)) > 0 || (mode != "" && mode != mcpgrafana.PrometheusGuardrailOff)
	var lookup chan *models.DataSource
	if policy || listed.restricted {
		ds, err = datasource.ByUID(ctx, uid)
		if err != nil || ds == nil || ds.Type == "" || uid == "default" {
			return nil, fmt.Errorf("cannot verify datasource %q for Prometheus query policy", uid)
		}
	} else if mcpgrafana.GrafanaClientFromContext(ctx) != nil {
		lookup = make(chan *models.DataSource, 1)
		go func() {
			source, _ := datasource.ByUID(ctx, uid)
			lookup <- source
		}()
	}
	if listed.restricted {
		if !isPromFlavor(ds.Type) || ds.UID != uid {
			return nil, fmt.Errorf("read-only queries require a resolved Prometheus datasource")
		}
		for _, q := range queries {
			if err := prepareReadOnlyPromTarget(q, uid, ds.Type); err != nil {
				return nil, err
			}
		}
	}
	if (policy || listed.restricted) && isPromFlavor(ds.Type) {
		for _, q := range queries {
			expr, ok := q["expr"].(string)
			if !ok {
				return nil, fmt.Errorf("query %v needs a Prometheus expression", q["refId"])
			}
			expanded, step, err := datasourcePrometheusTiming(ds, q, expr, to.Sub(from))
			if err != nil {
				return nil, err
			}
			if listed.restricted {
				if _, err := promGuardParser.ParseExpr(expanded); err != nil {
					return nil, fmt.Errorf("invalid PromQL for query %v: %w", q["refId"], err)
				}
			}
			kind := "range"
			if q["instant"] == true && q["range"] != true {
				kind = "instant"
			}
			prepared, err := preparePrometheusExpression(ctx, expanded, kind, from, to, step, func() (*prometheusBackend, error) { return newPrometheusBackend(ctx, uid, ds) })
			if err != nil {
				return nil, err
			}
			if len(prometheusEnforcedMatchers(ctx)) > 0 {
				q["expr"] = prepared
			}
		}
	}
	queryStart := time.Now()
	response, err := executeDatasourceBatch(ctx, client, baseURL,
		string(cmp.Or(fromExpr, defaultDSFrom)), string(cmp.Or(toExpr, defaultDSTo)), queries, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("querying data source %s: %w", uid, err)
	}
	batch := &grafanaBatchResult{capturedAt: dsNow().UnixMilli()}
	batch.results, batch.raw, err = decodeDSResults(response.body)
	frames := 0
	for _, r := range batch.results {
		frames += len(r.Frames)
	}
	vizDebugLogFrom(ctx).add("info", "queried", "queries", strconv.Itoa(len(queries)), "status", strconv.Itoa(response.status),
		"took", fmt.Sprintf("%dms", time.Since(queryStart).Milliseconds()), "results", strconv.Itoa(len(batch.results)), "frames", strconv.Itoa(frames))
	if response.status != http.StatusOK && (err != nil || len(batch.results) == 0) {
		return nil, fmt.Errorf("querying data source %s: %w", uid, dsQueryStatusError(response.status, response.body))
	}
	if err != nil {
		return nil, fmt.Errorf("reading the response of data source %s: %w", uid, err)
	}
	if len(batch.results) == 0 {
		return nil, fmt.Errorf("the data source %s returned no results", uid)
	}
	if lookup != nil {
		ds = <-lookup
	}
	batch.source = ds
	if ds != nil {
		batch.suggestions = emptyResultSuggestions(ctx, ds, queries, batch.results, from, to, listed)
	}
	return batch, nil
}

// prepareReadOnlyPromTarget accepts only fields used for ordinary PromQL queries. pluginType is the resolved type of
// the datasource: built-in prometheus or a Grafana flavor such as grafana-amazonprometheus-datasource.
func prepareReadOnlyPromTarget(q map[string]any, uid, pluginType string) error {
	var unsupported []string
	for k, v := range q {
		valid := false
		switch k {
		case "datasource":
			ds, ok := v.(map[string]any)
			valid = ok && ds["uid"] == uid && (ds["type"] == nil || ds["type"] == "prometheus" || ds["type"] == pluginType)
		case "expr", "refId", "interval", "legendFormat", "format":
			_, valid = v.(string)
		case "instant", "range":
			_, valid = v.(bool)
		case "intervalMs", "maxDataPoints", "intervalFactor":
			switch v.(type) {
			case int, int64, float64:
				valid = true
			}
		}
		if !valid {
			unsupported = append(unsupported, k)
		}
	}
	if len(unsupported) > 0 {
		slices.Sort(unsupported)
		return fmt.Errorf("unsupported read-only Prometheus query field(s): %s. Supported: datasource, expr, refId, interval, intervalMs, intervalFactor, maxDataPoints, legendFormat, format, instant, range", strings.Join(unsupported, ", "))
	}
	if expr, _ := q["expr"].(string); strings.TrimSpace(expr) == "" {
		return fmt.Errorf("missing Prometheus expression")
	}
	instant := q["instant"] == true
	rangeQuery, specified := q["range"].(bool)
	if !specified {
		rangeQuery = !instant
	}
	if instant == rangeQuery {
		return fmt.Errorf("query %v must select one of instant or range", q["refId"])
	}
	q["instant"], q["range"] = instant, rangeQuery
	q["datasource"] = map[string]any{"uid": uid, "type": pluginType}
	return nil
}

// chooseDSChart gives the chart of the type, or the chart of the pick, and the other charts that fit the frames
// (tool.18 to tool.23). If the frames have rows, they must fit the chart: a type that does not fit gives
// type-mismatch (tool.20), and a pick falls back to the first chart that fits, or gives pick-mismatch (tool.68).
// On a tool error, the third and fourth values are its code and message.
func chooseDSChart(summary map[string]any, chartType dsChartType, unit, title string) (*vizChart, []dsAlternative, string, string) {
	var fitting []string
	for _, c := range vizCharts {
		if vizFits(summary, c) {
			fitting = append(fitting, c.Name)
		}
	}
	hasRows := summary["rowCountTotal"].(int) > 0
	chart := vizPick(summary)
	if chartType != "" {
		chart = vizChartByName(vizCharts, string(chartType))
		if hasRows && !vizFits(summary, *chart) {
			names := "none"
			if len(fitting) > 0 {
				names = strings.Join(fitting, ", ")
			}
			return nil, nil, "type-mismatch", fmt.Sprintf("%s needs %s. Charts that fit: %s.", chart.Name, chart.DataShape, names)
		}
	} else if hasRows && !vizFits(summary, *chart) {
		if len(fitting) == 0 {
			return nil, nil, "pick-mismatch", fmt.Sprintf("No chart fits the data. With no type, the chart is %s, and it needs %s.", chart.Name, chart.DataShape)
		}
		chart = vizChartByName(vizCharts, fitting[0])
	}
	alternatives := []dsAlternative{}
	for _, c := range vizCharts {
		if c.Name != chart.Name && vizFits(summary, c) {
			alternatives = append(alternatives, dsAlternative{Chart: c.Name, Panel: dsPanelOf(c, unit, title)})
		}
	}
	return chart, alternatives, "", ""
}

// dsChartCause says who chose the chart: the type of the model, the pick rule, or the fallback of tool.68.
func dsChartCause(chartType dsChartType, summary map[string]any, chart *vizChart) string {
	if chartType != "" {
		return "type"
	}
	if picked := vizPick(summary); picked != nil && picked.Name == chart.Name {
		return "pick"
	}
	return "fits"
}

// decodeDSResults gives the entries of the results object of a response, for the summary and the notes, and the
// results object as it came, for data.results (tool.15).
func decodeDSResults(body []byte) (map[string]vizResult, json.RawMessage, error) {
	var envelope struct {
		Results json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, nil, err
	}
	if len(envelope.Results) == 0 {
		return nil, nil, nil
	}
	var results map[string]vizResult
	if err := json.Unmarshal(envelope.Results, &results); err != nil {
		return nil, nil, fmt.Errorf("reading the frames: %w", err)
	}
	return results, envelope.Results, nil
}

// dsResultSize is the size of the JSON of the result: the result with null results, plus the results.
func dsResultSize(result QueryDatasourceResult) (int, error) {
	results := result.Data.Results
	result.Data.Results = nil
	body, err := json.Marshal(result)
	if err != nil {
		return 0, fmt.Errorf("marshaling the tool result: %w", err)
	}
	return len(body) - len("null") + len(results), nil
}

func directResultTooLarge() *mcp.CallToolResult {
	return dsToolError("too-large", fmt.Sprintf("The result is larger than %d bytes. Lower maxDataPoints in each query or request fewer series.", directResultBytes))
}

func directTraceTooLarge() *mcp.CallToolResult {
	return dsToolError("too-large", fmt.Sprintf("The traces do not fit in %d bytes, even as span trees. Query fewer traces at once.", directResultBytes))
}

func dsTooLarge(limit int) *mcp.CallToolResult {
	return dsToolError("too-large", fmt.Sprintf("The result is larger than %d bytes. Use a shorter range, a larger intervalMs or fewer series.", limit))
}

// dsToolError is a tool error of states.json: one text item, the code, a colon, a space and the message (tool.25).
func dsToolError(code, message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: code + ": " + message}}}
}

// resolveDSRange gives the absolute range of from and to (tool.5, tool.6, tool.14).
func resolveDSRange(from, to dsTime, now time.Time) (time.Time, time.Time, error) {
	if from == "" {
		from = defaultDSFrom
	}
	if to == "" {
		to = defaultDSTo
	}
	tr := gtime.TimeRange{From: string(from), To: string(to), Now: now}
	start, err := tr.ParseFrom()
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("parsing from: %w", err)
	}
	end, err := tr.ParseTo()
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("parsing to: %w", err)
	}
	if !start.Before(end) {
		return time.Time{}, time.Time{}, fmt.Errorf("from must be before to")
	}
	return start, end, nil
}

// dsIntervalMs is the range divided by maxDataPoints, rounded as Grafana rounds the interval of a panel query. tool.12
// asks for whole milliseconds, but a data source can expand $__rate_interval of an unrounded interval to a duration
// that PromQL rejects, for example 10m19.8s over 7 days.
func dsIntervalMs(rangeMs int64, maxDataPoints float64) int64 {
	return int64(grafanaRoundInterval(float64(rangeMs) / maxDataPoints))
}

// prepareDSQueries checks the queries and gives each one the defaults of tool.9 to tool.12. The input is not changed.
func prepareDSQueries(uid string, queries []map[string]any, from, to time.Time) ([]map[string]any, error) {
	return prepareDSQueriesWithDefault(uid, queries, from, to, defaultDSMaxDataPoints)
}

func prepareDSQueriesWithDefault(uid string, queries []map[string]any, from, to time.Time, points int) ([]map[string]any, error) {
	if len(queries) == 0 {
		return nil, fmt.Errorf("queries needs at least one query")
	}
	rangeMs := to.UnixMilli() - from.UnixMilli()
	seen := map[string]bool{}
	out := make([]map[string]any, 0, len(queries))
	for i, in := range queries {
		refID, _ := in["refId"].(string)
		if refID == "" {
			return nil, fmt.Errorf("query %d has no refId", i+1)
		}
		if seen[refID] {
			return nil, fmt.Errorf("refId %s is used more than once", refID)
		}
		seen[refID] = true

		query := make(map[string]any, len(in)+3)
		for k, v := range in {
			query[k] = v
		}
		if ds := in["datasource"]; ds != nil {
			if m, _ := ds.(map[string]any); m == nil || m["uid"] != uid {
				return nil, fmt.Errorf("query %s uses another data source: its datasource uid must be %s", refID, uid)
			}
		} else {
			query["datasource"] = map[string]any{"uid": uid}
		}
		maxDataPoints := float64(points)
		if v, ok := in["maxDataPoints"]; ok {
			n, isNumber := v.(float64)
			if !isNumber || n < 1 {
				return nil, fmt.Errorf("query %s: maxDataPoints must be a positive number", refID)
			}
			maxDataPoints = n
		} else {
			query["maxDataPoints"] = points
		}
		if _, ok := in["intervalMs"]; !ok {
			query["intervalMs"] = dsIntervalMs(rangeMs, maxDataPoints)
		}
		out = append(out, query)
	}
	return out, nil
}

type datasourceValuesResult struct {
	Results     json.RawMessage     `json:"results"`
	Traces      []*dsTraceResult    `json:"traces,omitempty"`
	TreeFormat  string              `json:"treeFormat,omitempty"`
	Suggestions map[string][]string `json:"suggestions,omitempty"`
}

// encodeDatasourceValues encodes the result of query_datasource. Each trace gets an equal part of what is left of the
// size limit for its tree. It gives "" when the traces do not fit.
func encodeDatasourceValues(result datasourceValuesResult, traces []*dsTraceResult) (string, error) {
	encode := func(r datasourceValuesResult) (string, error) {
		var output strings.Builder
		encoder := json.NewEncoder(&output)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(r); err != nil {
			return "", err
		}
		return strings.TrimSuffix(output.String(), "\n"), nil
	}
	if len(traces) == 0 {
		return encode(result)
	}
	result.Traces, result.TreeFormat = traces, dsTraceTreeFormat
	base, err := encode(result) // the trees are empty
	if err != nil {
		return "", err
	}
	budget := (directResultBytes - len(base)) / len(traces)
	if budget < traceMinTreeBytes {
		return "", nil
	}
	for _, t := range traces {
		if !t.render(budget) {
			return "", nil
		}
	}
	return encode(result)
}

// queryDatasourceValues is the direct entry point. The App uses its own presentation
// schema under the same source name.
var queryDatasourceValues = newDatasourceValues(saveListing{})

func newDatasourceValues(listed saveListing) mcpgrafana.Tool {
	return mcpgrafana.MustTool(
		"query_datasource",
		"Return Grafana datasource query values as frames, with field names, labels and samples, without opening a chart. Set maxDataPoints (default 20) or intervalMs in each query to control sampling. A trace comes back as a compact span tree in traces.",
		func(ctx context.Context, args datasourceValuesParams) (*mcp.CallToolResult, error) {
			if args.DatasourceUID == "" {
				return nil, fmt.Errorf("datasourceUid is required")
			}
			from, to, err := resolveDSRange(args.From, args.To, dsNow())
			if err != nil {
				return nil, err
			}
			queries, err := prepareDSQueriesWithDefault(args.DatasourceUID, args.Queries, from, to, directDefaultPoints)
			if err != nil {
				return nil, err
			}
			// A trace frame is far larger than its compact tree, so the response may be larger than the result.
			batch, err := queryGrafanaBatch(ctx, args.DatasourceUID, queries, args.From, args.To, from, to, maxDSResultBytes, listed)
			if errors.Is(err, errResponseBodyTooLarge) {
				return directResultTooLarge(), nil
			}
			if err != nil {
				return nil, err
			}
			results, traces, err := splitDSTraceFrames(batch.raw)
			if err != nil {
				return nil, err
			}
			body, err := encodeDatasourceValues(datasourceValuesResult{Results: results, Suggestions: batch.suggestions}, traces)
			if err != nil {
				return nil, err
			}
			if body == "" {
				return directTraceTooLarge(), nil
			}
			if len(body) > directResultBytes {
				return directResultTooLarge(), nil
			}
			return mcpgrafana.NewToolResultText(body), nil
		},
		mcpgrafana.WithTitleAnnotation("Query datasource values"),
		mcpgrafana.WithIdempotentHintAnnotation(true),
		mcpgrafana.WithReadOnlyHintAnnotation(listed.restricted),
		mcpgrafana.WithDestructiveHintAnnotation(!listed.restricted),
		mcpgrafana.WithOpenWorldHintAnnotation(false),
		mcpgrafana.RequiresPermissions(datasourceQuery...),
	)

}

// QueryDatasource is the chart-producing source used by render_grafana_app.
var QueryDatasource = newQueryDatasource(saveListing{})

// newQueryDatasource makes query_datasource. Its results say if the user can save to the listed targets (tool.51).
func newQueryDatasource(listed saveListing) mcpgrafana.Tool {
	description := "Query any Grafana data source with /api/ds/query queries and return the frames for the Grafana App."
	if listed.restricted {
		description = "Run instant and range queries against Prometheus data sources (including Amazon and Azure Managed Prometheus) and return the frames for the Grafana App."
	}
	tool := withOptionsNeedType(mcpgrafana.MustTool(
		"query_datasource",
		description,
		func(ctx context.Context, args QueryDatasourceParams) (*mcp.CallToolResult, error) {
			return queryDatasourceWith(ctx, args, listed)
		},
		mcpgrafana.WithTitleAnnotation("Query a data source"),
		mcpgrafana.WithIdempotentHintAnnotation(true),
		// Unrestricted queries pass to the data source unfiltered, so they can mutate data (tool.2).
		mcpgrafana.WithReadOnlyHintAnnotation(listed.restricted),
		mcpgrafana.WithDestructiveHintAnnotation(!listed.restricted),
		mcpgrafana.WithOpenWorldHintAnnotation(false),
		mcpgrafana.RequiresPermissions(datasourceQuery...),
	), listed)
	tool.Handler = withVizDebug(tool.Handler)
	return tool
}

// chartOptionsHint matches a sentence of a description that names get_chart_options.
var chartOptionsHint = regexp.MustCompile(` [^."]*get_chart_options[^."]*\.`)

// withOptionsNeedType makes options and fieldConfig need type in the schema (tool.36). A struct tag cannot say it.
// For a server that does not list get_chart_options, it also removes the sentences that name that tool.
func withOptionsNeedType(tool mcpgrafana.Tool, listed saveListing) mcpgrafana.Tool {
	var schema map[string]any
	if err := json.Unmarshal(tool.Tool.InputSchema.(json.RawMessage), &schema); err != nil {
		panic(err)
	}
	schema["dependentRequired"] = map[string]any{"options": []string{"type"}, "fieldConfig": []string{"type"}}
	body, err := json.Marshal(schema)
	if err != nil {
		panic(err)
	}
	if listed.noChartOptions {
		body = chartOptionsHint.ReplaceAll(body, nil)
	}
	tool.Tool.InputSchema = json.RawMessage(body)
	return tool
}
