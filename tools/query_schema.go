package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/internal/datasource"
	"github.com/grafana/mcp-grafana/v2/internal/querymodel"
)

// GetQuerySchemaParams are the arguments of get_query_schema.
type GetQuerySchemaParams struct {
	DatasourceUID string `json:"datasourceUid" jsonschema:"required,description=UID of the data source to query."`
	Type          string `json:"type,omitempty" jsonschema:"description=Optional name that an earlier result listed but did not show: a type or a query ID. Returns it in full."`
}

const (
	// querySchemaMaxBytes caps the query model in a result. It is a soft
	// limit: the first declaration is always shown in full, so a large one
	// asked for by name can go a little past it.
	querySchemaMaxBytes = 4096
	// sourceMapMaxBytes caps a plugin's source map. The largest seen is about 9 MB.
	sourceMapMaxBytes = 16 << 20
	// maxSchemaExamples is the number of dashboard queries a result shows.
	maxSchemaExamples = 3
	// maxExampleBytes leaves out a dashboard query whose JSON is longer, so
	// that every example shown is whole and can be sent as it is.
	maxExampleBytes = 1200
	// maxExampleDashboards is the number of dashboards read for examples.
	maxExampleDashboards = 5
	// maxSpecDescription shortens a declarative query's description.
	maxSpecDescription = 100
)

func getQuerySchema(ctx context.Context, args GetQuerySchemaParams) (string, error) {
	ds, err := datasource.ByUID(ctx, args.DatasourceUID)
	if err != nil {
		return "", err
	}
	client, base, err := newDSQueryHTTPClient(ctx)
	if err != nil {
		return "", err
	}
	g := grafanaGetter{client: client, base: base}

	var b strings.Builder
	sch, err := querySchemaFor(ctx, g, ds.UID, ds.Type, args.Type)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "%s (%s%s): %s\n", ds.Name, ds.Type, versionSuffix(sch.version), sch.source)
	b.WriteString(sch.text)
	b.WriteString("\n")

	if sch.examplesFor != noExamples {
		b.WriteString(renderExamples(dashboardExamples(ctx, g, ds.UID, ds.Type, sch.examplesFor)))
	}
	return b.String(), nil
}

func versionSuffix(v string) string {
	if v == "" {
		return ""
	}
	return " " + v
}

// noExamples is the examplesFor of a result that shows none: one for a type
// the caller asked for by name.
const noExamples = "\x00"

type querySchema struct {
	// source says where the model comes from.
	source string
	text   string
	// version is the plugin version, when it is known.
	version string
	// examplesFor is the declarative query ID that examples must have, or ""
	// for any, or noExamples.
	examplesFor string
}

// querySchemaFor finds the query model of a datasource. Types whose model the
// plugin's bundle does not carry, or carries in part, have notes written here;
// the others are read from the plugin itself.
func querySchemaFor(ctx context.Context, g grafanaGetter, uid, dsType, name string) (querySchema, error) {
	if notes, ok := queryNotes[dsType]; ok {
		if name != "" {
			return querySchema{}, fmt.Errorf("%s has no named types to show; its query is the one described without a type", dsType)
		}
		return querySchema{source: "query object fields", text: notes}, nil
	}

	plugin, err := g.pluginSettings(ctx, dsType)
	if err != nil {
		return querySchema{source: "no query model found", text: "The plugin's settings could not be read: " + err.Error()}, nil
	}
	idx, err := pluginIndex(ctx, g, plugin)
	if err != nil {
		return querySchema{source: "no query model found", version: plugin.version, text: "The plugin's source map could not be read: " + err.Error()}, nil
	}

	if idx.declarative {
		sch, err := declarativeSchema(ctx, g, uid, name)
		sch.version = plugin.version
		return sch, err
	}

	m := idx.index.Extract(name, querySchemaMaxBytes)
	if name != "" && m.Root == "" {
		return querySchema{}, fmt.Errorf("the plugin declares no type named %q", name)
	}
	// What is known of a shared query beats a guess at the plugin's own.
	if m.Root == "" || m.Guessed {
		switch {
		// Plugins built on Grafana's Prometheus package take its query, whose
		// type is generated and so not in their bundle. Other plugins, such as
		// CloudWatch, use the package too but declare their own query, so this
		// comes after the extraction.
		case idx.prometheusLike:
			return querySchema{source: "Prometheus-compatible: query object fields", version: plugin.version, text: prometheusNotes}, nil
		case m.Missing == "SQLQuery":
			return querySchema{source: "shared SQL query: query object fields", version: plugin.version, text: sharedSQLNotes}, nil
		}
	}
	if m.Root == "" {
		text := "The plugin's bundle does not carry its query type"
		if m.Missing != "" {
			text += ", " + m.Missing
		}
		text += ". Use the dashboard queries below as the model, if there are any."
		return querySchema{source: "no query model found", version: plugin.version, text: text}, nil
	}

	var b strings.Builder
	switch {
	case m.Guessed && m.Missing != "":
		fmt.Fprintf(&b, "The plugin's bundle does not carry %s, the query type its datasource class names; this is the likeliest one it does carry.\n", m.Missing)
	case m.Guessed:
		b.WriteString("The datasource class names no query type; this is the likeliest one.\n")
	}
	b.WriteString(m.Text)
	if len(m.Undeclared) > 0 {
		fmt.Fprintf(&b, "\n%s also has the fields of %s, which the plugin's bundle does not carry.", m.Root, strings.Join(m.Undeclared, " and "))
	}
	if len(m.Omitted) > 0 {
		fmt.Fprintf(&b, "\nNot shown, pass one as type to see it: %s", strings.Join(m.Omitted, ", "))
	}
	sch := querySchema{
		source:  "TypeScript of the query from the plugin's source; " + m.Root + " is one query object, plus refId",
		version: plugin.version,
		text:    b.String(),
	}
	if name != "" {
		sch.examplesFor = noExamples
	}
	return sch, nil
}

// grafanaGetter reads JSON from the Grafana API with the caller's credentials.
type grafanaGetter struct {
	client *http.Client
	base   string
}

// errNotServed is the error of a GET that Grafana answers with 404.
var errNotServed = errors.New("not served by this Grafana")

func (g grafanaGetter) getJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.base+path, nil)
	if err != nil {
		return err
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readResponseBody(resp.Body, defaultResponseLimitBytes)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound {
		return errNotServed
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d: %s", resp.StatusCode, body[:min(len(body), 200)])
	}
	return json.Unmarshal(body, out)
}

type pluginInfo struct {
	id      string
	version string
	// mapURL is the plugin's module.js.map, on Grafana itself when relative.
	mapURL string
}

func (g grafanaGetter) pluginSettings(ctx context.Context, id string) (pluginInfo, error) {
	var s struct {
		Module string `json:"module"`
		Info   struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if err := g.getJSON(ctx, "/api/plugins/"+url.PathEscape(id)+"/settings", &s); err != nil {
		return pluginInfo{}, err
	}
	if !strings.HasSuffix(s.Module, ".js") {
		return pluginInfo{}, fmt.Errorf("the plugin has no frontend module")
	}
	return pluginInfo{id: id, version: s.Info.Version, mapURL: s.Module + ".map"}, nil
}

// pluginModel is what is kept of a plugin's source map.
type pluginModel struct {
	index          *querymodel.Index
	prometheusLike bool
	declarative    bool
}

// pluginModels caches the index of each plugin version's source map, keyed by
// the map's URL and the version: a version's bundle does not change, and the
// map is a few megabytes to fetch and decode.
var pluginModels = struct {
	sync.Mutex
	m map[string]*pluginModel
}{m: map[string]*pluginModel{}}

// ponytail: the cache is emptied when full rather than evicting; move to an
// LRU if a server ever sees more plugin versions than this.
const maxPluginModels = 512

func pluginIndex(ctx context.Context, g grafanaGetter, p pluginInfo) (*pluginModel, error) {
	key := p.mapURL + "@" + p.version
	if !isAbsoluteURL(p.mapURL) {
		key = g.base + "/" + key
	}
	pluginModels.Lock()
	cached, ok := pluginModels.m[key]
	pluginModels.Unlock()
	if ok {
		return cached, nil
	}

	src, err := g.sourceMap(ctx, p.mapURL)
	if err != nil {
		return nil, err
	}
	pm := &pluginModel{
		index:          querymodel.NewIndex(src.Files),
		prometheusLike: src.PrometheusLike,
		declarative:    src.Declarative,
	}
	pluginModels.Lock()
	if len(pluginModels.m) >= maxPluginModels {
		clear(pluginModels.m)
	}
	pluginModels.m[key] = pm
	pluginModels.Unlock()
	return pm, nil
}

func isAbsoluteURL(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// cdnTransport carries source map fetches from a CDN; nil means Go's default.
// Tests set it to trust their TLS server.
var cdnTransport http.RoundTripper

// sourceMap fetches and decodes a source map. A relative URL is on Grafana and
// is fetched with the caller's transport. An absolute one is on a CDN, which
// serves plugin assets publicly, so it is fetched without credentials.
func (g grafanaGetter) sourceMap(ctx context.Context, mapURL string) (*querymodel.Sources, error) {
	client := g.client
	target := g.base + "/" + strings.TrimPrefix(mapURL, "/")
	if isAbsoluteURL(mapURL) {
		// A plugin CDN serves https; anything else is not fetched.
		if !strings.HasPrefix(mapURL, "https://") {
			return nil, fmt.Errorf("the plugin's module is not served over https")
		}
		// No redirect is followed, so that a CDN answer cannot send this
		// request on to another host.
		client = &http.Client{Timeout: g.client.Timeout, Transport: cdnTransport, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
		target = mapURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	lr := &io.LimitedReader{R: resp.Body, N: sourceMapMaxBytes + 1}
	src, err := querymodel.ReadSources(lr)
	if lr.N <= 0 {
		return nil, fmt.Errorf("the source map is larger than %d bytes", sourceMapMaxBytes)
	}
	return src, err
}

// declarativeSpec is what get_query_schema reads of the query spec that a
// declarative-plugin backend serves.
type declarativeSpec struct {
	Services []string `json:"services"`
	Defs     struct {
		Services map[string]struct {
			Type    string   `json:"type"`
			Name    string   `json:"name"`
			Queries []string `json:"queries"`
		} `json:"services"`
		Queries map[string]declarativeQuery `json:"queries"`
	} `json:"$defs"`
}

type declarativeQuery struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Params      []struct {
		Key         string `json:"key"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Placeholder string `json:"placeholder"`
		Type        string `json:"type"`
		ItemType    string `json:"itemType"`
		Default     any    `json:"default"`
		Required    bool   `json:"required"`
		Options     []any  `json:"options"`
	} `json:"params"`
}

const declarativeShape = `Query object: {"serviceId":"<service>","queryType":"<query>","params":{"<key>":<value>}}, plus refId.`

// declarativeSchema lists the queries a declarative plugin offers, or, with a
// query ID, that query's parameters.
func declarativeSchema(ctx context.Context, g grafanaGetter, uid, queryID string) (querySchema, error) {
	base := "/api/datasources/uid/" + url.PathEscape(uid) + "/resources/spec/query"
	var spec declarativeSpec
	if err := g.getJSON(ctx, base, &spec); err != nil {
		return querySchema{source: "no query model found", text: "The plugin's query definitions could not be read: " + err.Error()}, nil
	}
	sch := querySchema{source: "query definitions from the plugin's backend"}
	var b strings.Builder

	if queryID == "" {
		b.WriteString(declarativeShape)
		b.WriteString("\nServices and their queries; pass a query as type to see its params:")
		for _, id := range spec.Services {
			svc := spec.Defs.Services[id]
			fmt.Fprintf(&b, "\n%s", id)
			if svc.Name != "" && svc.Name != id {
				fmt.Fprintf(&b, " (%s)", svc.Name)
			}
			if len(svc.Queries) == 0 {
				fmt.Fprintf(&b, ": a %s service with no query list", svc.Type)
				continue
			}
			b.WriteString(":")
			for _, q := range svc.Queries {
				fmt.Fprintf(&b, "\n  %s", q)
				if d := shorten(spec.Defs.Queries[q].Description, maxSpecDescription); d != "" {
					b.WriteString(": " + d)
				}
			}
		}
		sch.text = b.String()
		return sch, nil
	}

	var q declarativeQuery
	if err := g.getJSON(ctx, base+"/"+url.PathEscape(queryID), &q); err != nil {
		return querySchema{}, fmt.Errorf("query %q: %w", queryID, err)
	}
	service := ""
	for _, id := range spec.Services {
		for _, qid := range spec.Defs.Services[id].Queries {
			if qid == queryID {
				service = id
			}
		}
	}
	if service == "" {
		return querySchema{}, fmt.Errorf("no service of this data source offers query %q", queryID)
	}
	fmt.Fprintf(&b, `Query object: {"serviceId":%q,"queryType":%q,"params":{...}}, plus refId.`, service, queryID)
	if q.Description != "" {
		b.WriteString("\n" + q.Description)
	}
	if len(q.Params) == 0 {
		b.WriteString("\nNo params.")
	} else {
		b.WriteString("\nparams:")
	}
	for _, p := range q.Params {
		var attrs []string
		if t := p.Type; t != "" {
			if p.ItemType != "" {
				t += " of " + p.ItemType
			}
			attrs = append(attrs, t)
		}
		if p.Required {
			attrs = append(attrs, "required")
		}
		if p.Default != nil && p.Default != "" {
			d, _ := json.Marshal(p.Default)
			attrs = append(attrs, "default "+string(d))
		}
		if vals := optionValues(p.Options); vals != "" {
			attrs = append(attrs, "one of "+vals)
		}
		fmt.Fprintf(&b, "\n  %s", p.Key)
		if len(attrs) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(attrs, ", "))
		}
		text := p.Description
		if text == "" {
			text = p.Name
		}
		if d := shorten(text, maxSpecDescription); d != "" {
			b.WriteString(": " + d)
		}
		if p.Placeholder != "" {
			fmt.Fprintf(&b, " e.g. %s", shorten(p.Placeholder, maxSpecDescription))
		}
	}
	sch.text = b.String()
	sch.examplesFor = queryID
	return sch, nil
}

// optionValues lists the values of a param's options, which are strings or
// objects with a value.
func optionValues(options []any) string {
	var vals []string
	for _, o := range options {
		v := o
		if m, ok := o.(map[string]any); ok {
			v = m["value"]
		}
		if v == nil {
			continue
		}
		b, _ := json.Marshal(v)
		vals = append(vals, string(b))
		if len(vals) == 10 {
			vals = append(vals, "…")
			break
		}
	}
	return strings.Join(vals, ", ")
}

// shorten cuts s to max runes at a word boundary, on one line.
func shorten(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	cut := string(r[:max])
	if i := strings.LastIndex(cut, " "); i > max/2 {
		cut = cut[:i]
	}
	return cut + "…"
}

// dashboardExamples returns up to maxSchemaExamples queries for the
// datasource from dashboards on this Grafana, the datasource's own first. With
// queryType set, only queries of that type are kept. It fails soft: dashboard
// search by datasource type is recent, and examples are a bonus.
func dashboardExamples(ctx context.Context, g grafanaGetter, uid, dsType, queryType string) []map[string]any {
	ns, err := mcpgrafana.GrafanaNamespace(ctx)
	if err != nil {
		return nil
	}
	var res struct {
		Hits []struct {
			Name string `json:"name"`
		} `json:"hits"`
	}
	path := fmt.Sprintf("/apis/dashboard.grafana.app/v0alpha1/namespaces/%s/search?limit=%d&dataSourceType=%s",
		url.PathEscape(ns), maxExampleDashboards, url.QueryEscape(dsType))
	if err := g.getJSON(ctx, path, &res); err != nil {
		return nil
	}

	type candidate struct {
		target map[string]any
		ownUID bool
	}
	var found []candidate
	for _, hit := range res.Hits {
		queries, err := GetDashboardPanelQueriesTool(ctx, DashboardPanelQueriesParams{UID: hit.Name})
		if err != nil {
			continue
		}
		for _, q := range queries {
			own := q.Datasource.UID == uid
			if q.rawTarget == nil || (!own && q.Datasource.Type != dsType) {
				continue
			}
			target := exampleTarget(q.rawTarget)
			// An "upload" query shows a file the user loaded in the browser, which
			// no backend can run.
			if target["queryType"] == "upload" || (queryType != "" && target["queryType"] != queryType) {
				continue
			}
			if len(target) == 0 || len(exampleJSON(target)) > maxExampleBytes {
				continue
			}
			found = append(found, candidate{target, own})
		}
	}
	// The datasource's own queries first, so that they are the ones kept of
	// each shape: they name its real tables, metrics and labels.
	sort.SliceStable(found, func(i, j int) bool { return found[i].ownUID && !found[j].ownUID })
	out := make([]map[string]any, 0, maxSchemaExamples)
	shapes := map[string]bool{}
	for _, c := range found {
		if shape := targetShape(c.target); !shapes[shape] && len(out) < maxSchemaExamples {
			shapes[shape] = true
			// Panels mostly all use A: number the examples afresh, so that
			// they can be sent together as they are.
			c.target["refId"] = string(rune('A' + len(out)))
			out = append(out, c.target)
		}
	}
	return out
}

// exampleTarget is a dashboard target without the fields that only the
// dashboard uses.
func exampleTarget(target map[string]any) map[string]any {
	out := make(map[string]any, len(target))
	for k, v := range target {
		switch k {
		case "hide", "key", "datasourceId", "refId":
			continue
		}
		out[k] = v
	}
	return out
}

// targetShape identifies a target's kind of query: its field names and its
// queryType, if it has one. Two targets of one shape show the same thing.
func targetShape(target map[string]any) string {
	keys := make([]string, 0, len(target))
	for k := range target {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	qt, _ := target["queryType"].(string)
	return qt + "|" + strings.Join(keys, ",")
}

func renderExamples(examples []map[string]any) string {
	if len(examples) == 0 {
		return "No dashboard queries for this data source type were found.\n"
	}
	var b strings.Builder
	b.WriteString("Queries from dashboards on this Grafana")
	lines := make([]string, len(examples))
	for i, e := range examples {
		lines[i] = exampleJSON(e)
	}
	for _, l := range lines {
		if strings.Contains(l, "$") {
			b.WriteString(" (replace $variables with values)")
			break
		}
	}
	b.WriteString(":\n")
	for _, l := range lines {
		b.WriteString(l)
		b.WriteString("\n")
	}
	return b.String()
}

// exampleJSON is v as one line of JSON, without the escaping of <, > and &
// that encoding/json applies for HTML, which PromQL and SQL are full of.
func exampleJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// GetQuerySchema is the tool that describes the query object of a datasource.
var GetQuerySchema = mcpgrafana.MustTool(
	"get_query_schema",
	"Describe the query object that a data source takes in /api/ds/query, for a data source whose query fields you do not know. Returns the fields, read from the plugin's own source or its backend where possible, and up to three queries for it from dashboards on this Grafana. A field the data source does not know usually gives empty results rather than an error.",
	getQuerySchema,
	mcpgrafana.WithTitleAnnotation("Get query schema"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions("datasources:read"),
)
