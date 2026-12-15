//go:build unit

package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fakeFaroApps = `[{"id":1,"name":"Oak and Hearth"},{"id":3,"name":"Daily Focus Studio"},{"id":4,"name":"Oak and Hearth Staging"}]`

// recordingsByDuration maps a session ID to the recording that the fake Faro API reports: "" is no recording.
func fakeFaroRecordings(t *testing.T, recordings map[string]string) context.Context {
	t.Helper()
	pattern := regexp.MustCompile(`/sessions/([^/]+)/recordings$`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/faro-api-proxy/api/v1/app") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(fakeFaroApps))
			return
		}
		m := pattern.FindStringSubmatch(r.URL.Path)
		if m == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		end, ok := recordings[m[1]]
		if !ok || end == "" {
			_, _ = w.Write([]byte(`{"items":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"id":"rec-` + m[1] + `","status":"finished","start_ts":"2026-12-09T01:00:00Z","end_ts":"` + end + `"}]}`))
	}))
	t.Cleanup(ts.Close)
	return mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})
}

func stubSessions(t *testing.T, ids ...string) *string {
	t.Helper()
	clause := new(string)
	previous := sessionsWithRecordingStarted
	sessionsWithRecordingStarted = func(_ context.Context, _ int, _, _, _, filterClause string) ([]string, error) {
		*clause = filterClause
		return ids, nil
	}
	t.Cleanup(func() { sessionsWithRecordingStarted = previous })
	stubSearchSource(t, sessionSearchSource{Type: "loki", UID: "loki"})
	return clause
}

// stubSearchSource makes every search read from the given datasource, without a Grafana API.
func stubSearchSource(t *testing.T, sources ...sessionSearchSource) {
	t.Helper()
	previous := resolveSessionSearchSources
	resolveSessionSearchSources = func(context.Context, string) ([]sessionSearchSource, error) { return sources, nil }
	t.Cleanup(func() { resolveSessionSearchSources = previous })
}

func TestFindSessionReplays(t *testing.T) {
	ctx := fakeFaroRecordings(t, map[string]string{
		"newest": "2026-12-09T01:02:00Z", // 120 s
		"tiny":   "2026-12-09T01:00:00.030Z",
		"none":   "",
		"older":  "2026-12-09T01:01:00Z", // 60 s
	})
	stubSessions(t, "newest", "tiny", "none", "older")

	t.Run("returns only sessions with a long enough recording, in search order", func(t *testing.T) {
		res, err := findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, DatasourceUID: "loki"})
		require.NoError(t, err)
		require.Len(t, res.Sessions, 2)
		assert.Equal(t, "newest", res.Sessions[0].FaroSessionID)
		assert.Equal(t, 120.0, res.Sessions[0].DurationSeconds)
		assert.Equal(t, "rec-newest", res.Sessions[0].RecordingID)
		assert.Equal(t, 3, res.Sessions[0].AppID)
		assert.Equal(t, "older", res.Sessions[1].FaroSessionID)
		assert.Equal(t, 4, res.SessionsChecked)
	})

	t.Run("tells the model to show a table and ask which session to render", func(t *testing.T) {
		res, err := findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, DatasourceUID: "loki"})
		require.NoError(t, err)
		assert.Contains(t, res.Tip, "table")
		assert.Contains(t, res.Tip, "ask the user which session")
		assert.Contains(t, res.Tip, "render_grafana_app")
		assert.NotContains(t, res.Tip, "Link", "the table has no link column")
	})

	t.Run("honours the limit", func(t *testing.T) {
		res, err := findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, DatasourceUID: "loki", Limit: 1})
		require.NoError(t, err)
		require.Len(t, res.Sessions, 1)
		assert.Equal(t, "newest", res.Sessions[0].FaroSessionID)
	})

	t.Run("a minimum of zero keeps the short recording", func(t *testing.T) {
		zero := 0
		res, err := findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, DatasourceUID: "loki", MinDurationSeconds: &zero})
		require.NoError(t, err)
		ids := []string{}
		for _, s := range res.Sessions {
			ids = append(ids, s.FaroSessionID)
		}
		assert.Equal(t, []string{"newest", "tiny", "older"}, ids)
	})

	t.Run("explains an empty result", func(t *testing.T) {
		stubSessions(t, "none", "tiny")
		res, err := findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, DatasourceUID: "loki"})
		require.NoError(t, err)
		assert.Empty(t, res.Sessions)
		assert.Empty(t, res.Tip, "no table to show when nothing was found")
		assert.Contains(t, res.Note, "None of the 2 sessions checked")

		stubSessions(t)
		res, err = findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, DatasourceUID: "loki"})
		require.NoError(t, err)
		assert.Contains(t, res.Note, "No session started a recording")
	})
}

func TestFindSessionReplaysRejectsBadInput(t *testing.T) {
	ctx := fakeFaroRecordings(t, nil)
	stubSessions(t, "a")
	for name, args := range map[string]FindSessionReplaysParams{
		"no app":          {DatasourceUID: "loki"},
		"bad start":       {AppID: 3, DatasourceUID: "loki", StartRFC3339: "yesterday"},
		"start not first": {AppID: 3, DatasourceUID: "loki", StartRFC3339: "2026-12-09T02:00:00Z", EndRFC3339: "2026-12-09T01:00:00Z"},
	} {
		_, err := findSessionReplays(ctx, args)
		assert.Error(t, err, name)
	}
}

func TestSessionIDsFromLines(t *testing.T) {
	ids := sessionIDsFromLines([]string{
		`timestamp=x kind=event event_name=faro.session_recording.started session_id=abc123 page_url=https://e.test/`,
		`kind=event session_id="def-456" level=info`,
		`session_id=abc123 duplicate=true`,
		`other_session_id=nope kind=event`,
		`session_id=../evil kind=event`,
		`kind=event no_session=true`,
	})
	assert.Equal(t, []string{"abc123", "def-456"}, ids)
	assert.False(t, strings.Contains(strings.Join(ids, ","), "nope"))
}

func TestFindSessionReplaysPassesFiltersToTheSearch(t *testing.T) {
	ctx := fakeFaroRecordings(t, map[string]string{"a": "2026-12-09T01:02:00Z"})
	clause := stubSessions(t, "a")
	_, err := findSessionReplays(ctx, FindSessionReplaysParams{AppID: 3, DatasourceUID: "loki", Filters: []SessionReplayFilter{
		{Key: "browser_name", Value: "Chrome"},
		{Key: "page_url", Operator: "=~", Value: ".*/checkout.*"},
		{Key: "browser_viewportWidth", Operator: ">=", Value: "1024"},
	}})
	require.NoError(t, err)
	assert.Equal(t, ` | browser_name = "Chrome" | page_url =~ ".*/checkout.*" | browser_viewportWidth >= 1024`, *clause)
}

func TestSessionFilterClause(t *testing.T) {
	t.Run("no filters add nothing", func(t *testing.T) {
		clause, err := sessionFilterClause(nil)
		require.NoError(t, err)
		assert.Empty(t, clause)
	})

	t.Run("quotes and backslashes in a value cannot end the string", func(t *testing.T) {
		clause, err := sessionFilterClause([]SessionReplayFilter{{Key: "user_id", Value: `a" | drop x | b="\`}})
		require.NoError(t, err)
		assert.Equal(t, ` | user_id = "a\" | drop x | b=\"\\"`, clause)
	})

	for name, filter := range map[string]SessionReplayFilter{
		"a field of another signal":   {Key: "event_name", Value: "x"},
		"a key with a space":          {Key: "browser_name x", Value: "x"},
		"a key that closes the stage": {Key: `browser_name="x" | drop a`, Value: "x"},
		"an empty key":                {Key: "", Value: "x"},
		"a number operator and text":  {Key: "browser_viewportWidth", Operator: ">", Value: "wide"},
		"an unknown operator":         {Key: "browser_name", Operator: "like", Value: "x"},
		"a newline in a value":        {Key: "browser_name", Value: "a\nb"},
		"a value that is too long":    {Key: "browser_name", Value: strings.Repeat("a", 501)},
		"a reserved word as the key":  {Key: "or", Value: "x"},
	} {
		_, err := sessionFilterClause([]SessionReplayFilter{filter})
		assert.Error(t, err, name)
	}

	t.Run("too many filters", func(t *testing.T) {
		many := make([]SessionReplayFilter, 11)
		for i := range many {
			many[i] = SessionReplayFilter{Key: "browser_name", Value: "x"}
		}
		_, err := sessionFilterClause(many)
		assert.Error(t, err)
	})
}

func fakeFaroAppList(t *testing.T, appsJSON string) (context.Context, *int) {
	t.Helper()
	hits := new(int)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		_, _ = w.Write([]byte(appsJSON))
	}))
	t.Cleanup(ts.Close)
	return mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL}), hits
}

func TestResolveFaroApp(t *testing.T) {
	ctx, hits := fakeFaroAppList(t, fakeFaroApps)

	t.Run("an app ID needs no lookup", func(t *testing.T) {
		*hits = 0
		id, err := resolveFaroApp(ctx, 3, "")
		require.NoError(t, err)
		assert.Equal(t, 3, id)
		assert.Zero(t, *hits)
	})

	t.Run("a whole name matches ignoring case, even when it is part of another name", func(t *testing.T) {
		id, err := resolveFaroApp(ctx, 0, "oak and hearth")
		require.NoError(t, err)
		assert.Equal(t, 1, id)
	})

	t.Run("part of one name is enough", func(t *testing.T) {
		id, err := resolveFaroApp(ctx, 0, "  focus ")
		require.NoError(t, err)
		assert.Equal(t, 3, id)
	})

	t.Run("part of several names asks for an ID and lists the apps", func(t *testing.T) {
		_, err := resolveFaroApp(ctx, 0, "oak")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "matches several apps")
		assert.Contains(t, err.Error(), "Daily Focus Studio (app_id 3)")
	})

	t.Run("an unknown name lists the apps", func(t *testing.T) {
		_, err := resolveFaroApp(ctx, 0, "nope")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `no Faro app is named "nope"`)
		assert.Contains(t, err.Error(), "Oak and Hearth (app_id 1)")
	})

	t.Run("no ID and no name needs a choice when there are several apps", func(t *testing.T) {
		_, err := resolveFaroApp(ctx, 0, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "app_id or app_name is required")
	})

	t.Run("no ID and no name picks the only app", func(t *testing.T) {
		one, _ := fakeFaroAppList(t, `[{"id":7,"name":"Only"}]`)
		id, err := resolveFaroApp(one, 0, "")
		require.NoError(t, err)
		assert.Equal(t, 7, id)
	})

	t.Run("a stack with no apps says so", func(t *testing.T) {
		none, _ := fakeFaroAppList(t, `[]`)
		_, err := resolveFaroApp(none, 0, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no Faro apps")
	})

	t.Run("an overlong name is refused before any lookup", func(t *testing.T) {
		*hits = 0
		_, err := resolveFaroApp(ctx, 0, strings.Repeat("a", 101))
		require.Error(t, err)
		assert.Zero(t, *hits)
	})
}

func TestFindSessionReplaysByAppName(t *testing.T) {
	ctx := fakeFaroRecordings(t, map[string]string{"a": "2026-12-09T01:02:00Z"})
	stubSessions(t, "a")
	res, err := findSessionReplays(ctx, FindSessionReplaysParams{AppName: "daily focus studio", DatasourceUID: "loki"})
	require.NoError(t, err)
	require.Len(t, res.Sessions, 1)
	assert.Equal(t, 3, res.Sessions[0].AppID)
}
