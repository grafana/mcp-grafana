//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPinotSessionFilterClause(t *testing.T) {
	t.Run("turns session fields into columns and conditions", func(t *testing.T) {
		clause, err := pinotSessionFilterClause([]SessionReplayFilter{
			{Key: "browser_name", Value: "Chrome"},
			{Key: "os_name", Operator: "!=", Value: "Windows"},
			{Key: "page_url", Operator: "=~", Value: ".*/checkout"},
			{Key: "geo_country_code", Operator: "!~", Value: "US|CA"},
		})
		require.NoError(t, err)
		assert.Equal(t, " AND browserName = 'Chrome' AND osName <> 'Windows'"+
			" AND REGEXP_LIKE(pageUrl, '^(?:.*/checkout)$') AND NOT REGEXP_LIKE(geoCountryCode, '^(?:US|CA)$')", clause)
	})

	t.Run("doubles quotes so a value stays a string", func(t *testing.T) {
		clause, err := pinotSessionFilterClause([]SessionReplayFilter{{Key: "user_id", Value: "x' OR '1'='1"}})
		require.NoError(t, err)
		assert.Equal(t, " AND userId = 'x'' OR ''1''=''1'", clause)
	})

	t.Run("rejects what it cannot apply", func(t *testing.T) {
		for name, filter := range map[string]SessionReplayFilter{
			"not session wide":  {Key: "event_name", Value: "x"},
			"injection in key":  {Key: "browser_name; DROP TABLE x", Value: "x"},
			"numeric operator":  {Key: "browser_name", Operator: ">", Value: "1"},
			"unknown operator":  {Key: "browser_name", Operator: "LIKE", Value: "x"},
			"control character": {Key: "browser_name", Value: "a\nb"},
		} {
			_, err := pinotSessionFilterClause([]SessionReplayFilter{filter})
			assert.Error(t, err, name)
		}
	})
}

func TestPinotSessionsSQL(t *testing.T) {
	start := time.UnixMilli(1000)
	end := time.UnixMilli(2000)
	sql := pinotSessionsSQL(3, start, end, " AND browserName = 'Chrome'")
	assert.Equal(t, `SELECT sessionId AS session_id, MIN("timestamp") AS ts FROM faro_pinot_events_v2 `+
		`WHERE appId = 3 AND "timestamp" >= 1000 AND "timestamp" < 2000 AND eventName = 'faro.session_recording.started' `+
		`AND browserName = 'Chrome' GROUP BY sessionId ORDER BY ts DESC LIMIT 100`, sql)
}

func TestSessionsWithRecordingStartedPinot(t *testing.T) {
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		frame := data.NewFrame("", data.NewField("session_id", nil, []string{"s1", "s2", "s1", "bad id"}), data.NewField("ts", nil, []int64{3, 2, 1, 0}))
		resp := backend.NewQueryDataResponse()
		resp.Responses["A"] = backend.DataResponse{Frames: data.Frames{frame}}
		out, err := json.Marshal(resp)
		require.NoError(t, err)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}))
	t.Cleanup(ts.Close)
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})

	ids, err := sessionsWithRecordingStartedPinot(ctx, 3, "pinot", time.UnixMilli(1000), time.UnixMilli(2000), "")
	require.NoError(t, err)
	assert.Equal(t, []string{"s1", "s2"}, ids, "keeps order, drops repeats and unsafe IDs")

	queries := got["queries"].([]any)
	require.Len(t, queries, 1)
	query := queries[0].(map[string]any)
	assert.Equal(t, "PinotQL", query["queryType"])
	assert.Equal(t, "faro_pinot_events_v2", query["tableName"])
	assert.Equal(t, "pinot", query["datasource"].(map[string]any)["uid"])
	assert.Contains(t, query["pinotQlCode"], "appId = 3")
}

func TestFindSessionReplaysOnPinot(t *testing.T) {
	ctx := fakeFaroRecordings(t, map[string]string{"s1": "2026-12-09T01:02:00Z"})
	stubSearchSource(t, sessionSearchSource{Type: pinotDatasourceType, UID: "pinot"})
	var gotClause string
	previous := sessionsWithRecordingStartedPinot
	sessionsWithRecordingStartedPinot = func(_ context.Context, appID int, uid string, _, _ time.Time, clause string) ([]string, error) {
		gotClause = clause
		assert.Equal(t, 3, appID)
		assert.Equal(t, "pinot", uid)
		return []string{"s1"}, nil
	}
	t.Cleanup(func() { sessionsWithRecordingStartedPinot = previous })

	res, err := findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, Filters: []SessionReplayFilter{{Key: "browser_name", Value: "Chrome"}}})
	require.NoError(t, err)
	require.Len(t, res.Sessions, 1)
	assert.Equal(t, "s1", res.Sessions[0].FaroSessionID)
	assert.Equal(t, " AND browserName = 'Chrome'", gotClause)

	t.Run("a filter Pinot cannot apply is an error", func(t *testing.T) {
		_, err := findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, Filters: []SessionReplayFilter{{Key: "browser_name", Operator: ">", Value: "1"}}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not support")
	})
}

func TestResolveSessionSearchSources(t *testing.T) {
	serve := func(t *testing.T, list ...map[string]any) context.Context {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(list)
		}))
		t.Cleanup(server.Close)
		return mockDatasourcesCtx(server)
	}
	loki := map[string]any{"uid": "loki1", "type": "loki", "name": "loki"}
	pinot := map[string]any{"uid": "pinot1", "type": pinotDatasourceType, "name": "Pinot"}
	prom := map[string]any{"uid": "prom1", "type": "prometheus", "name": "prom"}
	pinotSource := sessionSearchSource{Type: pinotDatasourceType, UID: "pinot1"}
	lokiSource := sessionSearchSource{Type: "loki", UID: "loki1"}

	t.Run("tries Pinot first, then Loki", func(t *testing.T) {
		got, err := resolveSessionSearchSources(serve(t, loki, pinot, prom), "")
		require.NoError(t, err)
		assert.Equal(t, []sessionSearchSource{pinotSource, lokiSource}, got)
	})
	t.Run("uses Loki alone when there is no Pinot", func(t *testing.T) {
		got, err := resolveSessionSearchSources(serve(t, loki, prom), "")
		require.NoError(t, err)
		assert.Equal(t, []sessionSearchSource{lokiSource}, got)
	})
	t.Run("a named datasource is the only source", func(t *testing.T) {
		got, err := resolveSessionSearchSources(serve(t, loki, pinot), "pinot1")
		require.NoError(t, err)
		assert.Equal(t, []sessionSearchSource{pinotSource}, got)
	})
	t.Run("several datasources of one type are all tried", func(t *testing.T) {
		loki2 := map[string]any{"uid": "loki2", "type": "loki", "name": "loki two"}
		got, err := resolveSessionSearchSources(serve(t, loki, loki2, pinot), "")
		require.NoError(t, err)
		assert.Equal(t, []sessionSearchSource{pinotSource, lokiSource, {Type: "loki", UID: "loki2"}}, got)
	})
	t.Run("errors say what to change", func(t *testing.T) {
		ctx := serve(t, loki, pinot, prom)
		for name, uid := range map[string]string{"wrong type": "prom1", "unknown uid": "nope"} {
			_, err := resolveSessionSearchSources(ctx, uid)
			require.Error(t, err, name)
			assert.Contains(t, err.Error(), "not a Loki or Pinot datasource", name)
		}
		_, err := resolveSessionSearchSources(serve(t, prom), "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no Loki or Pinot datasource")
	})
}

func TestFindSessionReplaysFallsBackToLoki(t *testing.T) {
	ctx := fakeFaroRecordings(t, map[string]string{"s1": "2026-12-09T01:02:00Z"})
	stubSearchSource(t,
		sessionSearchSource{Type: pinotDatasourceType, UID: "pinot"},
		sessionSearchSource{Type: "loki", UID: "loki"})
	var lokiCalls int
	previousLoki := sessionsWithRecordingStarted
	sessionsWithRecordingStarted = func(context.Context, int, string, string, string, string) ([]string, error) {
		lokiCalls++
		return []string{"s1"}, nil
	}
	t.Cleanup(func() { sessionsWithRecordingStarted = previousLoki })
	previousPinot := sessionsWithRecordingStartedPinot
	t.Cleanup(func() { sessionsWithRecordingStartedPinot = previousPinot })
	args := FindSessionReplaysParams{AppID: 3}

	t.Run("Pinot finds nothing", func(t *testing.T) {
		lokiCalls = 0
		sessionsWithRecordingStartedPinot = func(context.Context, int, string, time.Time, time.Time, string) ([]string, error) {
			return nil, nil
		}
		res, err := findSessionReplays(ctx, args)
		require.NoError(t, err)
		require.Len(t, res.Sessions, 1)
		assert.Equal(t, 1, lokiCalls)
	})
	t.Run("Pinot fails", func(t *testing.T) {
		sessionsWithRecordingStartedPinot = func(context.Context, int, string, time.Time, time.Time, string) ([]string, error) {
			return nil, assert.AnError
		}
		res, err := findSessionReplays(ctx, args)
		require.NoError(t, err)
		require.Len(t, res.Sessions, 1)
	})
	t.Run("Pinot finds sessions, so Loki is not asked", func(t *testing.T) {
		lokiCalls = 0
		sessionsWithRecordingStartedPinot = func(context.Context, int, string, time.Time, time.Time, string) ([]string, error) {
			return []string{"s1"}, nil
		}
		res, err := findSessionReplays(ctx, args)
		require.NoError(t, err)
		require.Len(t, res.Sessions, 1)
		assert.Zero(t, lokiCalls)
	})
	t.Run("a filter only Loki can apply falls back", func(t *testing.T) {
		lokiCalls = 0
		res, err := findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, Filters: []SessionReplayFilter{{Key: "browser_name", Operator: ">", Value: "1"}}})
		require.NoError(t, err)
		require.Len(t, res.Sessions, 1)
		assert.Equal(t, 1, lokiCalls)
	})
}
