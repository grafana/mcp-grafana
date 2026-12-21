//go:build unit

package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeVLServer routes /select/logsql/* requests to canned responses and
// records the most recent request so tests can assert URL/body shape.
type fakeVLServer struct {
	server      *httptest.Server
	lastPath    string
	lastMethod  string
	lastQuery   url.Values
	lastJSON    map[string]string
	respHandler http.HandlerFunc
}

func newFakeVLServer(t *testing.T, handler http.HandlerFunc) *fakeVLServer {
	t.Helper()
	f := &fakeVLServer{respHandler: handler}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.lastPath = r.URL.Path
		f.lastMethod = r.Method
		f.lastQuery = r.URL.Query()
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if r.Method == http.MethodPost && len(body) > 0 {
			var payload map[string]string
			if json.Unmarshal(body, &payload) == nil {
				f.lastJSON = payload
			}
		}
		f.respHandler(w, r)
	}))
	t.Cleanup(f.server.Close)
	return f
}

func newTestVLBackend(t *testing.T, server *httptest.Server) *victoriaLogsBackend {
	t.Helper()
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: server.URL})
	b, err := newVictoriaLogsBackend(ctx, "vl-uid", nil)
	require.NoError(t, err)
	// The backend's baseURL targets /api/datasources/proxy/uid/{uid} on the
	// real Grafana; for tests we point it at the fake server root.
	b.baseURL = server.URL
	b.resourcesURL = server.URL
	b.dsQueryURL = server.URL
	return b
}

func TestVictoriaLogsBackend_ListLabelNames(t *testing.T) {
	fake := newFakeVLServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"values":[{"value":"app","hits":12},{"value":"pod","hits":7}]}`)
	})
	b := newTestVLBackend(t, fake.server)

	names, err := b.ListLabelNames(context.Background(), "", time.Time{}, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []string{"app", "pod"}, names)
	assert.Equal(t, "/select/logsql/field_names", fake.lastPath)
	assert.Equal(t, http.MethodPost, fake.lastMethod)
	assert.Equal(t, victoriaLogsAllQuery, fake.lastJSON["query"])
}

func TestVictoriaLogsBackend_ListLabelNames_PassesMatcher(t *testing.T) {
	fake := newFakeVLServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"values":[{"value":"service","hits":3}]}`)
	})
	b := newTestVLBackend(t, fake.server)

	names, err := b.ListLabelNames(context.Background(), `{namespace="prod"}`, time.Time{}, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []string{"service"}, names)
	assert.Equal(t, `{namespace="prod"}`, fake.lastJSON["query"])
}

func TestVictoriaLogsBackend_ListLabelValues_PassesField(t *testing.T) {
	fake := newFakeVLServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"values":[{"value":"acme-app","hits":5}]}`)
	})
	b := newTestVLBackend(t, fake.server)

	start := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	values, err := b.ListLabelValues(context.Background(), "app", "", start, end)
	require.NoError(t, err)
	assert.Equal(t, []string{"acme-app"}, values)
	assert.Equal(t, http.MethodPost, fake.lastMethod)
	assert.Equal(t, "app", fake.lastJSON["field"])
	assert.Equal(t, victoriaLogsAllQuery, fake.lastJSON["query"])
	assert.Equal(t, start.Format(time.RFC3339Nano), fake.lastJSON["start"])
	assert.Equal(t, end.Format(time.RFC3339Nano), fake.lastJSON["end"])
}

func TestVictoriaLogsBackend_ListLabelValues_PassesMatcher(t *testing.T) {
	fake := newFakeVLServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"values":[{"value":"acme-app","hits":5}]}`)
	})
	b := newTestVLBackend(t, fake.server)

	values, err := b.ListLabelValues(context.Background(), "app", `{namespace="prod"}`, time.Time{}, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []string{"acme-app"}, values)
	assert.Equal(t, "app", fake.lastJSON["field"])
	assert.Equal(t, `{namespace="prod"}`, fake.lastJSON["query"])
}

func TestVictoriaLogsBackend_ListLabelNames_FallsBackToProxyGET(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPost {
			http.Error(w, `{"message":"plugin resource unavailable"}`, http.StatusInternalServerError)
			return
		}
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, victoriaLogsAllQuery, r.URL.Query().Get("query"))
		_, _ = io.WriteString(w, `{"values":[{"value":"app","hits":1}]}`)
	}))
	t.Cleanup(server.Close)

	names, err := newTestVLBackend(t, server).ListLabelNames(context.Background(), "", time.Time{}, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []string{"app"}, names)
	require.GreaterOrEqual(t, len(methods), 2)
	assert.Equal(t, "POST /select/logsql/field_names", methods[0])
	assert.Equal(t, "GET /select/logsql/field_names", methods[len(methods)-1])
}

func TestVictoriaLogsBackend_ListLabelNames_ProxyGETWhenNoResourcesURL(t *testing.T) {
	fake := newFakeVLServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"values":[{"value":"app","hits":1}]}`)
	})
	b := newTestVLBackend(t, fake.server)
	b.resourcesURL = ""

	names, err := b.ListLabelNames(context.Background(), "", time.Time{}, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []string{"app"}, names)
	assert.Equal(t, http.MethodGet, fake.lastMethod)
	assert.Equal(t, victoriaLogsAllQuery, fake.lastQuery.Get("query"))
}

func TestVictoriaLogsBackend_ListLabelNames_EmptyBody(t *testing.T) {
	fake := newFakeVLServer(t, func(w http.ResponseWriter, r *http.Request) {})
	names, err := newTestVLBackend(t, fake.server).ListLabelNames(context.Background(), "", time.Time{}, time.Time{})
	require.NoError(t, err)
	assert.Empty(t, names)
}

func TestVictoriaLogsBackend_ListLabelValues_ResourceAndProxyFail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	t.Cleanup(server.Close)

	_, err := newTestVLBackend(t, server).ListLabelValues(context.Background(), "app", "", time.Time{}, time.Time{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "proxy fallback")
	assert.Contains(t, err.Error(), "403")
}

// vlRow is one log record as the VictoriaLogs plugin reads it from
// /select/logsql/query: _time and _msg plus the remaining fields.
type vlRow struct {
	time   time.Time
	msg    string
	fields string // JSON object of the remaining fields, as the plugin keeps them
	stream map[string]string
}

// vlLogFrame builds a frame shaped like the one victorialogs-datasource
// v0.33 returns for log queries (pkg/plugin/response_logs.go newLogFrame).
func vlLogFrame(rows ...vlRow) *data.Frame {
	var (
		times                []time.Time
		lines, ids, streamID []string
		labels               []json.RawMessage
		streams              []*json.RawMessage
	)
	for i, r := range rows {
		times = append(times, r.time)
		lines = append(lines, r.msg)
		ids = append(ids, strconv.Itoa(i))
		labels = append(labels, json.RawMessage(r.fields))
		var s *json.RawMessage
		if r.stream != nil {
			b, _ := json.Marshal(r.stream)
			raw := json.RawMessage(b)
			s = &raw
		}
		streams = append(streams, s)
		streamID = append(streamID, "")
	}
	frame := data.NewFrame("",
		data.NewField("Time", nil, times),
		data.NewField("Line", nil, lines),
		data.NewField("id", nil, ids),
		data.NewField("labels", nil, labels),
		data.NewField("streams", nil, streams),
		data.NewField("streamId", nil, streamID),
	)
	frame.Meta = &data.FrameMeta{PreferredVisualization: "logs"}
	return frame
}

// newDSQueryVLServer answers /api/ds/query with the given response and
// records the payload it received.
func newDSQueryVLServer(t *testing.T, resp backend.DataResponse) (*httptest.Server, *map[string]interface{}) {
	t.Helper()
	payload := &map[string]interface{}{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ds/query" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(payload)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": resp}})
	}))
	t.Cleanup(server.Close)
	return server, payload
}

func TestVictoriaLogsBackend_QueryLogs_DSQuery(t *testing.T) {
	stream := map[string]string{"app": "acme-app", "pod": "p1"}
	server, payload := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{vlLogFrame(
		vlRow{
			time:   time.Date(2026, 5, 10, 12, 0, 1, 123456789, time.UTC),
			msg:    "world",
			fields: `{"_stream":"{app=\"acme-app\",pod=\"p1\"}","_stream_id":"abc","level":"warn"}`,
			stream: stream,
		},
		vlRow{
			time:   time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC),
			msg:    "hello",
			fields: `{"_stream":"{app=\"acme-app\",pod=\"p1\"}","_stream_id":"abc","level":"info"}`,
			stream: stream,
		},
	)}})
	b := newTestVLBackend(t, server)

	res, err := b.QueryLogs(context.Background(), lokiQueryParams{
		Query:     `{app="acme-app"} error`,
		QueryType: "range",
		Start:     time.Date(2026, 5, 10, 11, 0, 0, 0, time.UTC),
		End:       time.Date(2026, 5, 10, 13, 0, 0, 0, time.UTC),
		Limit:     50,
		Direction: "backward",
	})
	require.NoError(t, err)

	assert.Equal(t, "1778410800000", (*payload)["from"])
	assert.Equal(t, "1778418000000", (*payload)["to"])
	queries := (*payload)["queries"].([]interface{})
	require.Len(t, queries, 1)
	assert.Equal(t, map[string]interface{}{
		"refId":      "A",
		"datasource": map[string]interface{}{"uid": "vl-uid", "type": victoriaLogsDatasourceType},
		"expr":       `{app="acme-app"} error`,
		"queryType":  "instant",
		"maxLines":   float64(50),
	}, queries[0])

	require.Equal(t, "streams", res.ResultType)
	assert.Equal(t, []LogEntry{
		{
			Timestamp: "1778414401123456789",
			Line:      "world",
			Labels:    stream,
			Parsed:    map[string]string{"_stream_id": "abc", "level": "warn"},
		},
		{
			Timestamp: "1778414400000000000",
			Line:      "hello",
			Labels:    stream,
			Parsed:    map[string]string{"_stream_id": "abc", "level": "info"},
		},
	}, res.Entries)
}

func TestVictoriaLogsBackend_QueryLogs_OlderPluginFrames(t *testing.T) {
	ts := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	t.Run("v0.29 drops _stream from labels and adds streams", func(t *testing.T) {
		server, _ := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{vlLogFrame(vlRow{
			time: ts, msg: "hello", fields: `{"level":"info"}`, stream: map[string]string{"app": "a"},
		})}})
		res, err := newTestVLBackend(t, server).QueryLogs(context.Background(), lokiQueryParams{Query: "*", Start: ts, End: ts.Add(time.Second)})
		require.NoError(t, err)
		require.Len(t, res.Entries, 1)
		assert.Equal(t, map[string]string{"app": "a"}, res.Entries[0].Labels)
		assert.Equal(t, map[string]string{"level": "info"}, res.Entries[0].Parsed)
	})
	t.Run("before v0.29 flattens everything into labels", func(t *testing.T) {
		// Time, Line and labels only (pkg/plugin/response.go in v0.28.0).
		frame := data.NewFrame("",
			data.NewField("Time", nil, []time.Time{ts}),
			data.NewField("Line", nil, []string{"hello"}),
			data.NewField("labels", nil, []json.RawMessage{json.RawMessage(`{"app":"a","level":"info"}`)}),
		)
		server, _ := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{frame}})
		res, err := newTestVLBackend(t, server).QueryLogs(context.Background(), lokiQueryParams{Query: "*", Start: ts, End: ts.Add(time.Second)})
		require.NoError(t, err)
		require.Len(t, res.Entries, 1)
		assert.Equal(t, map[string]string{"app": "a", "level": "info"}, res.Entries[0].Labels)
		assert.Nil(t, res.Entries[0].Parsed)
	})
}

func TestVictoriaLogsBackend_QueryLogs_TrimsToNanosecondBounds(t *testing.T) {
	start := time.Date(2026, 5, 10, 12, 0, 0, 500, time.UTC)
	end := time.Date(2026, 5, 10, 12, 0, 1, 999999000, time.UTC)
	server, payload := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{vlLogFrame(
		vlRow{time: end, msg: "at end", fields: `{}`},
		vlRow{time: end.Add(-time.Nanosecond), msg: "last", fields: `{}`},
		vlRow{time: start, msg: "first", fields: `{}`},
		vlRow{time: start.Add(-time.Nanosecond), msg: "before start", fields: `{}`},
	)}})
	b := newTestVLBackend(t, server)

	res, err := b.QueryLogs(context.Background(), lokiQueryParams{Query: "*", Start: start, End: end})
	require.NoError(t, err)
	// The range is widened to whole milliseconds...
	assert.Equal(t, strconv.FormatInt(start.Truncate(time.Millisecond).UnixMilli(), 10), (*payload)["from"])
	assert.Equal(t, strconv.FormatInt(end.Truncate(time.Millisecond).Add(time.Millisecond).UnixMilli(), 10), (*payload)["to"])
	// ...and trimmed back to [start, end).
	require.Len(t, res.Entries, 2)
	assert.Equal(t, "last", res.Entries[0].Line)
	assert.Equal(t, "first", res.Entries[1].Line)
}

func TestVictoriaLogsBackend_QueryLogs_ForwardReversesOrder(t *testing.T) {
	// VL returns newest-first for limited queries; "forward" should reverse
	// so the caller sees oldest-first.
	ts := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	server, _ := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{vlLogFrame(
		vlRow{time: ts.Add(2 * time.Second), msg: "newest", fields: `{}`},
		vlRow{time: ts.Add(time.Second), msg: "middle", fields: `{}`},
		vlRow{time: ts, msg: "oldest", fields: `{}`},
	)}})
	b := newTestVLBackend(t, server)

	res, err := b.QueryLogs(context.Background(), lokiQueryParams{
		Query:     "*",
		QueryType: "range",
		Direction: "forward",
		Limit:     10,
	})
	require.NoError(t, err)
	require.Len(t, res.Entries, 3)
	assert.Equal(t, "oldest", res.Entries[0].Line)
	assert.Equal(t, "newest", res.Entries[2].Line)
}

func TestVictoriaLogsBackend_QueryLogs_InstantReadsLookbackWindow(t *testing.T) {
	anchor := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	from := anchor.Add(-lokiDefaultLookback)
	server, payload := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{vlLogFrame(
		vlRow{time: anchor.Add(time.Nanosecond), msg: "after anchor", fields: `{}`},
		vlRow{time: anchor, msg: "at anchor", fields: `{}`},
		vlRow{time: from, msg: "window start", fields: `{}`},
		vlRow{time: from.Add(-time.Nanosecond), msg: "before window", fields: `{}`},
	)}})
	b := newTestVLBackend(t, server)

	res, err := b.QueryLogs(context.Background(), lokiQueryParams{
		Query:     "*",
		QueryType: "instant",
		End:       anchor,
		Limit:     10,
	})
	require.NoError(t, err)
	assert.Equal(t, strconv.FormatInt(from.UnixMilli(), 10), (*payload)["from"])
	assert.Equal(t, strconv.FormatInt(anchor.Add(time.Millisecond).UnixMilli(), 10), (*payload)["to"])
	require.Len(t, res.Entries, 2)
	assert.Equal(t, "at anchor", res.Entries[0].Line)
	assert.Equal(t, "window start", res.Entries[1].Line)
}

func TestQueryLokiLogs_VictoriaLogsInstantGuardsLookbackWindow(t *testing.T) {
	var sent map[string]interface{}
	srv := dsQueryGuardServer(t, map[string]string{"vl-uid": victoriaLogsDatasourceType}, nil, &sent)
	ctx := dsQueryGuardCtx(srv, false)
	config := mcpgrafana.GrafanaConfigFromContext(ctx)
	config.LokiGuardrailMode = mcpgrafana.LokiGuardrailEnforce
	config.LokiGuardrailMaxRange = 30 * time.Minute
	ctx = mcpgrafana.WithGrafanaConfig(ctx, config)

	// The instant window is lokiDefaultLookback long, so a 30m cap rejects it.
	_, err := queryLokiLogs(ctx, QueryLokiLogsParams{
		DatasourceUID: "vl-uid", LogQL: `{app="a"}`, QueryType: "instant", Limit: 10,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "time range")
	assert.Nil(t, sent)
}

func TestVictoriaLogsBackend_QueryLogs_DSQueryError(t *testing.T) {
	// The plugin wraps VictoriaLogs' 400 body (pkg/plugin/response.go parseStringResponseError).
	server, _ := newDSQueryVLServer(t, backend.DataResponse{
		Error:  errors.New("error from datasource: cannot parse query"),
		Status: backend.StatusInternal,
	})
	b := newTestVLBackend(t, server)

	_, err := b.QueryLogs(context.Background(), lokiQueryParams{Query: "|", Start: time.Now().Add(-time.Hour), End: time.Now()})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot parse query")
}

func TestVictoriaLogsBackend_QueryLogs_RefillsTrimmedLeadingEdge(t *testing.T) {
	// end is mid-millisecond, so the widened range admits lines past end.
	// VictoriaLogs keeps the newest maxLines lines, so those lines use up
	// the first page and the backend asks again with limit plus the number
	// of trimmed lines, until the page is full.
	start := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	end := time.Date(2026, 5, 10, 12, 0, 1, 500, time.UTC)
	rows := []vlRow{
		{time: end.Add(300), msg: "past end 1", fields: `{}`},
		{time: end.Add(200), msg: "past end 2", fields: `{}`},
		{time: end, msg: "past end 3", fields: `{}`},
		{time: end.Add(-time.Second / 2), msg: "in range 1", fields: `{}`},
		{time: end.Add(-time.Second), msg: "in range 2", fields: `{}`},
		{time: end.Add(-2 * time.Second), msg: "in range 3", fields: `{}`},
		{time: start.Add(-time.Nanosecond), msg: "never sent", fields: `{}`},
	}
	var maxLines []float64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Queries []map[string]interface{} `json:"queries"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		n := payload.Queries[0]["maxLines"].(float64)
		maxLines = append(maxLines, n)
		frame := vlLogFrame(rows[:min(int(n), len(rows)-1)]...)
		_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {Frames: data.Frames{frame}}}})
	}))
	t.Cleanup(server.Close)

	res, err := newTestVLBackend(t, server).QueryLogs(context.Background(), lokiQueryParams{Query: "*", Start: start, End: end, Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, []float64{2, 4, 5}, maxLines)
	require.Len(t, res.Entries, 2)
	assert.Equal(t, "in range 1", res.Entries[0].Line)
	assert.Equal(t, "in range 2", res.Entries[1].Line)
}

func vlStatsFrame(values ...float64) *data.Frame {
	times := make([]time.Time, len(values))
	ptrs := make([]*float64, len(values))
	for i, v := range values {
		times[i] = time.Unix(1_700_000_000, 0).UTC()
		val := v
		ptrs[i] = &val
	}
	return data.NewFrame("",
		data.NewField("Time", nil, times),
		data.NewField("Value", data.Labels{"__name__": "entries"}, ptrs),
	)
}

func TestVictoriaLogsBackend_QueryStats_AppendsCountPipe(t *testing.T) {
	start := time.Date(2026, 5, 10, 11, 0, 0, 0, time.UTC)
	end := time.Date(2026, 5, 10, 13, 0, 0, 0, time.UTC)
	server, payload := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{vlStatsFrame(42)}})
	b := newTestVLBackend(t, server)

	stats, err := b.QueryStats(context.Background(), `{app="acme-app"}`, start, end)
	require.NoError(t, err)
	assert.Equal(t, 42, stats.Entries)
	// Other fields should remain zero — VL does not expose them.
	assert.Equal(t, 0, stats.Streams)
	assert.Equal(t, 0, stats.Chunks)
	assert.Equal(t, int64(0), stats.Bytes)

	assert.Equal(t, "1778410800000", (*payload)["from"])
	assert.Equal(t, "1778418000000", (*payload)["to"])
	queries := (*payload)["queries"].([]interface{})
	require.Len(t, queries, 1)
	q := queries[0].(map[string]interface{})
	assert.Equal(t, "A", q["refId"])
	assert.Equal(t, "stats", q["queryType"])
	assert.Equal(t, map[string]interface{}{"uid": "vl-uid", "type": victoriaLogsDatasourceType}, q["datasource"])
	assert.Contains(t, q["expr"], "| stats count(*) as entries")
}

func TestVictoriaLogsBackend_QueryStats_PreservesUserStatsPipe(t *testing.T) {
	server, payload := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{}})
	b := newTestVLBackend(t, server)

	custom := `{app="x"} | stats count() as my_count`
	stats, err := b.QueryStats(context.Background(), custom, time.Time{}, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Entries)
	queries := (*payload)["queries"].([]interface{})
	require.Len(t, queries, 1)
	assert.Equal(t, custom, queries[0].(map[string]interface{})["expr"])
}

func TestVictoriaLogsBackend_QueryStats_EmptyQueryUsesMatchAll(t *testing.T) {
	server, payload := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{vlStatsFrame(0)}})
	stats, err := newTestVLBackend(t, server).QueryStats(context.Background(), "  ", time.Time{}, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Entries)
	queries := (*payload)["queries"].([]interface{})
	assert.Equal(t, victoriaLogsAllQuery+" | stats count(*) as entries", queries[0].(map[string]interface{})["expr"])
}

func TestVictoriaLogsBackend_QueryStats_SumsFramesAndRows(t *testing.T) {
	server, _ := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{
		vlStatsFrame(10, 2),
		data.NewFrame("", data.NewField("Value", nil, []float64{30})),
	}})
	stats, err := newTestVLBackend(t, server).QueryStats(context.Background(), "*", time.Now().Add(-time.Hour), time.Now())
	require.NoError(t, err)
	assert.Equal(t, 42, stats.Entries)
}

func TestVictoriaLogsBackend_QueryStats_NumericFieldWithoutValueName(t *testing.T) {
	frame := data.NewFrame("",
		data.NewField("Time", nil, []time.Time{time.Unix(1, 0)}),
		data.NewField("entries", nil, []int64{7}),
	)
	server, _ := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{frame}})
	stats, err := newTestVLBackend(t, server).QueryStats(context.Background(), "*", time.Now().Add(-time.Hour), time.Now())
	require.NoError(t, err)
	assert.Equal(t, 7, stats.Entries)
}

func TestVictoriaLogsBackend_QueryStats_SkipsNullSamples(t *testing.T) {
	var missing *float64
	kept := 5.0
	frame := data.NewFrame("", data.NewField("Value", nil, []*float64{missing, &kept}))
	server, _ := newDSQueryVLServer(t, backend.DataResponse{Frames: data.Frames{frame}})
	stats, err := newTestVLBackend(t, server).QueryStats(context.Background(), "*", time.Now().Add(-time.Hour), time.Now())
	require.NoError(t, err)
	assert.Equal(t, 5, stats.Entries)
}

func TestVictoriaLogsBackend_QueryStats_DSQueryError(t *testing.T) {
	server, _ := newDSQueryVLServer(t, backend.DataResponse{
		Error:  errors.New("error from datasource: cannot parse query"),
		Status: backend.StatusInternal,
	})
	_, err := newTestVLBackend(t, server).QueryStats(context.Background(), "|", time.Now().Add(-time.Hour), time.Now())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot parse query")
}

func TestVictoriaLogsBackend_QueryStats_NonOKStatus(t *testing.T) {
	server, _ := newDSQueryVLServer(t, backend.DataResponse{Status: backend.StatusBadRequest})
	_, err := newTestVLBackend(t, server).QueryStats(context.Background(), "*", time.Now().Add(-time.Hour), time.Now())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 400")
}

func TestVictoriaLogsBackend_QueryStats_HTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"unauthorized"}`, http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	_, err := newTestVLBackend(t, server).QueryStats(context.Background(), "*", time.Now().Add(-time.Hour), time.Now())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "querying VictoriaLogs stats")
}

func TestVictoriaLogsBackend_QueryStats_MissingRefID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{}})
	}))
	t.Cleanup(server.Close)
	stats, err := newTestVLBackend(t, server).QueryStats(context.Background(), "*", time.Now().Add(-time.Hour), time.Now())
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Entries)
}

func TestVictoriaLogsBackend_QueryPatterns_NotSupported(t *testing.T) {
	// The backend should refuse without making a request.
	called := false
	fake := newFakeVLServer(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
	})
	b := newTestVLBackend(t, fake.server)

	_, err := b.QueryPatterns(context.Background(), `{job="x"}`, "", time.Time{}, time.Time{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "VictoriaLogs")
	assert.False(t, called)
}

func TestParseVLStream_QuotedCommas(t *testing.T) {
	got := parseVLStream(`{app="acme-app",path="/foo,bar",pod="p1"}`)
	assert.Equal(t, map[string]string{
		"app":  "acme-app",
		"path": "/foo,bar",
		"pod":  "p1",
	}, got)
}

func TestVLTimeToNanos_Fallback(t *testing.T) {
	// Valid RFC3339 → epoch nanos.
	assert.Equal(t, "1778414400000000000", vlTimeToNanos("2026-05-10T12:00:00Z"))
	// Unparseable → returned verbatim.
	assert.Equal(t, "garbage", vlTimeToNanos("garbage"))
	assert.Equal(t, "", vlTimeToNanos(""))
}

func TestLokiLabelTools_VictoriaLogsDefaultToLastHour(t *testing.T) {
	var sent map[string]url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/datasources/uid/vl-uid" {
			_ = json.NewEncoder(w).Encode(map[string]string{"uid": "vl-uid", "type": victoriaLogsDatasourceType})
			return
		}
		if r.URL.Path == "/api/ds/query" {
			var payload struct {
				From    string                   `json:"from"`
				To      string                   `json:"to"`
				Queries []map[string]interface{} `json:"queries"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			fromMs, err := strconv.ParseInt(payload.From, 10, 64)
			require.NoError(t, err)
			toMs, err := strconv.ParseInt(payload.To, 10, 64)
			require.NoError(t, err)
			sent["stats"] = url.Values{
				"start": []string{time.UnixMilli(fromMs).UTC().Format(time.RFC3339Nano)},
				"end":   []string{time.UnixMilli(toMs).UTC().Format(time.RFC3339Nano)},
			}
			_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{
				"A": {Frames: data.Frames{vlStatsFrame(0)}},
			}})
			return
		}
		form := url.Values{}
		if r.Method == http.MethodPost && strings.Contains(r.Header.Get("Content-Type"), "application/json") {
			var payload map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			for k, v := range payload {
				form.Set(k, v)
			}
		} else {
			require.NoError(t, r.ParseForm())
			form = r.Form
		}
		sent[path.Base(r.URL.Path)] = form
		_, _ = io.WriteString(w, `{"status":"success","values":[],"data":{"result":[]}}`)
	}))
	t.Cleanup(srv.Close)
	ctx := dsQueryGuardCtx(srv, false)

	for _, tc := range []struct {
		name      string
		call      func() error
		endpoints []string
	}{
		{"list_loki_label_names", func() error {
			_, err := listLokiLabelNames(ctx, ListLokiLabelNamesParams{DatasourceUID: "vl-uid"})
			return err
		}, []string{"field_names"}},
		{"list_loki_label_values", func() error {
			_, err := listLokiLabelValues(ctx, ListLokiLabelValuesParams{DatasourceUID: "vl-uid", LabelName: "app"})
			return err
		}, []string{"field_values"}},
		{"analyze_loki_labels", func() error {
			_, err := analyzeLokiLabels(ctx, AnalyzeLokiLabelsParams{DatasourceUID: "vl-uid", Selector: "*"})
			return err
		}, []string{"field_names", "stats"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent = map[string]url.Values{}
			require.NoError(t, tc.call())
			for _, endpoint := range tc.endpoints {
				q, ok := sent[endpoint]
				require.True(t, ok, "no request reached %s", endpoint)
				start, err := time.Parse(time.RFC3339Nano, q.Get("start"))
				require.NoError(t, err, "%s sent no start", endpoint)
				end, err := time.Parse(time.RFC3339Nano, q.Get("end"))
				require.NoError(t, err, "%s sent no end", endpoint)
				// Defaults have second precision, so allow a tick between the two time.Now calls.
				assert.InDelta(t, lokiDefaultLookback.Seconds(), end.Sub(start).Seconds(), 1, endpoint)
			}
		})
	}
}
