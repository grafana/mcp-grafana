//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeFaroAPI answers like the plugin proxy of the Faro API and records the paths it was asked for.
func fakeFaroAPI(t *testing.T, recordings string) (context.Context, *[]string) {
	t.Helper()
	var paths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/sessions/sess1/recordings"):
			_, _ = w.Write([]byte(recordings))
		case strings.HasSuffix(r.URL.Path, "/sessions/sess1/recordings/rec1/manifest"):
			_, _ = w.Write([]byte(`{"id":"rec1","session_id":"sess1","start_ts":"2026-12-09T01:00:00Z","end_ts":"2026-12-09T01:01:00Z","segments":[{"id":0,"start_offset_ms":0,"end_offset_ms":500},{"id":1,"start_offset_ms":500,"end_offset_ms":900}]}`))
		case strings.HasSuffix(r.URL.Path, "/sessions/sess1/recordings/rec1/segments/1"):
			_, _ = w.Write([]byte(`{"id":"1","recording_id":"rec1","events":[{"type":2,"timestamp":1,"data":{}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)
	return mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL}), &paths
}

func TestGetSessionReplay(t *testing.T) {
	t.Run("uses the latest recording and lists its segments for the view", func(t *testing.T) {
		ctx, paths := fakeFaroAPI(t, `{"items":[{"id":"rec1","status":"finished"}]}`)
		res, err := getSessionReplay(ctx, GetSessionReplayParams{AppID: 3, SessionID: "sess1"})
		require.NoError(t, err)
		require.False(t, res.IsError)

		view, ok := res.StructuredContent.(SessionReplayView)
		require.True(t, ok)
		assert.Equal(t, "rec1", view.Replay.RecordingID)
		assert.Equal(t, 3, view.Replay.AppID)
		require.Len(t, view.Replay.Segments, 2)
		assert.Equal(t, 500, view.Replay.Segments[1].StartOffsetMS)
		// The app_id reaches the Faro API on every call.
		for _, p := range *paths {
			assert.Contains(t, p, "app_id=3")
		}
	})

	t.Run("tells the model when a session has no finished recording", func(t *testing.T) {
		ctx, _ := fakeFaroAPI(t, `{"items":[]}`)
		res, err := getSessionReplay(ctx, GetSessionReplayParams{AppID: 3, SessionID: "sess1"})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		body, err := json.Marshal(res.Content)
		require.NoError(t, err)
		assert.Contains(t, string(body), "no finished recording")
	})

	t.Run("an unknown recording is an error", func(t *testing.T) {
		ctx, _ := fakeFaroAPI(t, `{"items":[]}`)
		_, err := getSessionReplay(ctx, GetSessionReplayParams{AppID: 3, SessionID: "sess1", RecordingID: "other"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no such recording")
	})
}

func TestSessionReplayRejectsUnsafeIDs(t *testing.T) {
	ctx, paths := fakeFaroAPI(t, `{"items":[]}`)
	for _, id := range []string{"../admin", "a/b", "a?b=c", "", strings.Repeat("a", 65), "a b", "a%2fb"} {
		_, err := getSessionReplay(ctx, GetSessionReplayParams{AppID: 3, SessionID: id})
		assert.Error(t, err, "session %q", id)
		_, err = getSessionReplaySegment(ctx, GetSessionReplaySegmentParams{AppID: 3, SessionID: "sess1", RecordingID: id, SegmentID: 0})
		assert.Error(t, err, "recording %q", id)
	}
	_, err := getSessionReplay(ctx, GetSessionReplayParams{AppID: 0, SessionID: "sess1"})
	assert.Error(t, err)
	_, err = getSessionReplaySegment(ctx, GetSessionReplaySegmentParams{AppID: 3, SessionID: "sess1", RecordingID: "rec1", SegmentID: -1})
	assert.Error(t, err)
	// No unsafe value ever reached the server.
	assert.Empty(t, *paths)
}

func TestSessionReplayNamesTheMissingArgument(t *testing.T) {
	ctx, _ := fakeFaroAPI(t, `{"items":[]}`)
	_, err := getSessionReplay(ctx, GetSessionReplayParams{AppID: 3})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "faro_session_id is required")
	_, err = getSessionReplay(ctx, GetSessionReplayParams{SessionID: "sess1"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "app_id is required")
	_, err = getSessionReplaySegment(ctx, GetSessionReplaySegmentParams{AppID: 3, SessionID: "sess1"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "recording_id is required")
}

func TestGetSessionReplaySegment(t *testing.T) {
	ctx, _ := fakeFaroAPI(t, `{"items":[]}`)

	t.Run("returns the events for the view, not for the model", func(t *testing.T) {
		res, err := getSessionReplaySegment(ctx, GetSessionReplaySegmentParams{AppID: 3, SessionID: "sess1", RecordingID: "rec1", SegmentID: 1})
		require.NoError(t, err)
		raw, ok := res.StructuredContent.(json.RawMessage)
		require.True(t, ok)
		var segment struct {
			Events []map[string]any `json:"events"`
		}
		require.NoError(t, json.Unmarshal(raw, &segment))
		assert.Len(t, segment.Events, 1)
		// The model-visible text stays short and does not carry the events.
		body, err := json.Marshal(res.Content)
		require.NoError(t, err)
		assert.NotContains(t, string(body), "timestamp")
	})

	t.Run("a missing segment is an error", func(t *testing.T) {
		_, err := getSessionReplaySegment(ctx, GetSessionReplaySegmentParams{AppID: 3, SessionID: "sess1", RecordingID: "rec1", SegmentID: 9})
		require.Error(t, err)
	})
}

func TestSessionReplaySegmentIsAppOnly(t *testing.T) {
	ui, _ := GetSessionReplaySegment.Tool.Meta["ui"].(map[string]any)
	assert.Equal(t, []string{"app"}, ui["visibility"])
}
