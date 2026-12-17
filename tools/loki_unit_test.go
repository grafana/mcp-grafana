package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLokiClientFetchPatternsLevels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/loki/api/v1/patterns", r.URL.Path)
		assert.Equal(t, `{job="app"}`, r.URL.Query().Get("query"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":[
			{"pattern":"request completed <_>","level":"info","samples":[[1700000000,3],[1700000060,4]]},
			{"pattern":"request failed <_>","level":"error","samples":[[1700000000,2],[1700000060,5]]},
			{"pattern":"request received <_>","samples":[[1700000000,6]]},
			{"pattern":"request pending <_>","level":"","samples":[]}
		]}`))
	}))
	defer server.Close()

	client := &Client{httpClient: server.Client(), baseURL: server.URL}
	patterns, err := client.fetchPatterns(context.Background(), `{job="app"}`, "", "", "")
	require.NoError(t, err)
	assert.Equal(t, []Pattern{
		{Pattern: "request completed <_>", TotalCount: 7, Level: "info"},
		{Pattern: "request failed <_>", TotalCount: 7, Level: "error"},
		{Pattern: "request received <_>", TotalCount: 6},
		{Pattern: "request pending <_>", TotalCount: 0},
	}, patterns)

	encoded, err := json.Marshal(patterns)
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"pattern":"request completed <_>","totalCount":7,"level":"info"},
		{"pattern":"request failed <_>","totalCount":7,"level":"error"},
		{"pattern":"request received <_>","totalCount":6},
		{"pattern":"request pending <_>","totalCount":0}
	]`, string(encoded))
}

func TestEnforceLogLimit(t *testing.T) {
	tests := []struct {
		name           string
		maxLokiLimit   int
		requestedLimit int
		expectedLimit  int
	}{
		{
			name:           "default limit when requested is 0",
			maxLokiLimit:   100,
			requestedLimit: 0,
			expectedLimit:  DefaultLokiLogLimit,
		},
		{
			name:           "default limit when requested is negative",
			maxLokiLimit:   100,
			requestedLimit: -5,
			expectedLimit:  DefaultLokiLogLimit,
		},
		{
			name:           "requested limit within bounds",
			maxLokiLimit:   100,
			requestedLimit: 50,
			expectedLimit:  50,
		},
		{
			name:           "requested limit exceeds max",
			maxLokiLimit:   100,
			requestedLimit: 150,
			expectedLimit:  100,
		},
		{
			name:           "custom max limit from config",
			maxLokiLimit:   500,
			requestedLimit: 300,
			expectedLimit:  300,
		},
		{
			name:           "requested limit exceeds custom max",
			maxLokiLimit:   500,
			requestedLimit: 600,
			expectedLimit:  500,
		},
		{
			name:           "fallback to default max when config is 0",
			maxLokiLimit:   0,
			requestedLimit: 150,
			expectedLimit:  MaxLokiLogLimit, // 100
		},
		{
			name:           "fallback to default max when config is negative",
			maxLokiLimit:   -10,
			requestedLimit: 150,
			expectedLimit:  MaxLokiLogLimit, // 100
		},
		{
			name:           "default limit capped to maxLimit when maxLimit is lower",
			maxLokiLimit:   5,
			requestedLimit: 0,
			expectedLimit:  5, // DefaultLokiLogLimit (10) > maxLimit (5), so use maxLimit
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := mcpgrafana.GrafanaConfig{
				MaxLokiLogLimit: tc.maxLokiLimit,
			}
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), cfg)

			result := enforceLogLimit(ctx, tc.requestedLimit)
			assert.Equal(t, tc.expectedLimit, result)
		})
	}
}

func TestCompactLogEntries(t *testing.T) {
	t.Run("empty input returns empty, non-nil slice", func(t *testing.T) {
		got := compactLogEntries(nil)
		assert.NotNil(t, got)
		assert.Empty(t, got)
	})

	t.Run("groups lines by stream preserving order", func(t *testing.T) {
		backend := map[string]string{"app": "backend", "pod": "backend-1"}
		worker := map[string]string{"app": "worker", "pod": "worker-1"}
		entries := []LogEntry{
			{Timestamp: "t1", Line: "b-one", Labels: backend, StructuredMetadata: map[string]string{"trace_id": "x"}},
			{Timestamp: "t2", Line: "w-one", Labels: worker},
			{Timestamp: "t3", Line: "b-two", Labels: backend, Parsed: map[string]string{"level": "error"}},
		}

		got := compactLogEntries(entries)

		// Two distinct streams, in first-seen order.
		require.Len(t, got, 2)
		assert.Equal(t, backend, got[0].Labels)
		assert.Equal(t, worker, got[1].Labels)

		require.Len(t, got[0].Lines, 2)
		assert.Equal(t, "t1", got[0].Lines[0].Timestamp)
		assert.Equal(t, "b-one", got[0].Lines[0].Line)
		assert.Equal(t, "t3", got[0].Lines[1].Timestamp)
		assert.Equal(t, "b-two", got[0].Lines[1].Line)

		require.Len(t, got[1].Lines, 1)
		assert.Equal(t, "t2", got[1].Lines[0].Timestamp)
		assert.Equal(t, "w-one", got[1].Lines[0].Line)

		// trace_id only appears on one backend entry → varying, so per-line.
		assert.Equal(t, map[string]string{"trace_id": "x"}, got[0].Lines[0].StructuredMetadata)
		assert.Nil(t, got[0].Lines[1].StructuredMetadata)
		// Parsed "level" only on one entry → per-line.
		assert.Equal(t, map[string]string{"level": "error"}, got[0].Lines[1].Parsed)
	})

	t.Run("label sets are compared by content, not map identity", func(t *testing.T) {
		entries := []LogEntry{
			{Timestamp: "t1", Line: "one", Labels: map[string]string{"a": "1", "b": "2"}},
			{Timestamp: "t2", Line: "two", Labels: map[string]string{"b": "2", "a": "1"}},
		}

		got := compactLogEntries(entries)

		require.Len(t, got, 1)
		assert.Equal(t, "t1", got[0].Lines[0].Timestamp)
		assert.Equal(t, "t2", got[0].Lines[1].Timestamp)
	})

	t.Run("constant metadata hoisted to stream header", func(t *testing.T) {
		entries := []LogEntry{
			{
				Timestamp:          "t1",
				Line:               "line1",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"deployment": "d1", "detected_level": "info"},
				Parsed:             map[string]string{"caller": "main.go"},
			},
			{
				Timestamp:          "t2",
				Line:               "line2",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"deployment": "d1", "detected_level": "info"},
				Parsed:             map[string]string{"caller": "main.go"},
			},
		}
		streams := compactLogEntries(entries)
		require.Len(t, streams, 1)
		assert.Equal(t, map[string]string{"deployment": "d1", "detected_level": "info"}, streams[0].StructuredMetadata)
		assert.Equal(t, map[string]string{"caller": "main.go"}, streams[0].Parsed)
		for _, line := range streams[0].Lines {
			assert.Nil(t, line.StructuredMetadata, "constant keys should not appear per-line")
			assert.Nil(t, line.Parsed, "constant keys should not appear per-line")
		}
	})

	t.Run("varying metadata kept per-line", func(t *testing.T) {
		entries := []LogEntry{
			{
				Timestamp:          "t1",
				Line:               "line1",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"pod": "pod-a", "node": "node-1"},
			},
			{
				Timestamp:          "t2",
				Line:               "line2",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"pod": "pod-b", "node": "node-2"},
			},
		}
		streams := compactLogEntries(entries)
		require.Len(t, streams, 1)
		assert.Nil(t, streams[0].StructuredMetadata, "no constant keys to hoist")
		assert.Equal(t, map[string]string{"pod": "pod-a", "node": "node-1"}, streams[0].Lines[0].StructuredMetadata)
		assert.Equal(t, map[string]string{"pod": "pod-b", "node": "node-2"}, streams[0].Lines[1].StructuredMetadata)
	})

	t.Run("mixed constant and varying metadata", func(t *testing.T) {
		entries := []LogEntry{
			{
				Timestamp:          "t1",
				Line:               "line1",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"deployment": "d1", "pod": "pod-a"},
				Parsed:             map[string]string{"level": "info", "caller": "a.go"},
			},
			{
				Timestamp:          "t2",
				Line:               "line2",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"deployment": "d1", "pod": "pod-b"},
				Parsed:             map[string]string{"level": "info", "caller": "b.go"},
			},
			{
				Timestamp:          "t3",
				Line:               "line3",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"deployment": "d1", "pod": "pod-c"},
				Parsed:             map[string]string{"level": "info", "caller": "c.go"},
			},
		}
		streams := compactLogEntries(entries)
		require.Len(t, streams, 1)
		s := streams[0]

		assert.Equal(t, map[string]string{"deployment": "d1"}, s.StructuredMetadata)
		assert.Equal(t, map[string]string{"level": "info"}, s.Parsed)

		assert.Equal(t, map[string]string{"pod": "pod-a"}, s.Lines[0].StructuredMetadata)
		assert.Equal(t, map[string]string{"pod": "pod-b"}, s.Lines[1].StructuredMetadata)
		assert.Equal(t, map[string]string{"pod": "pod-c"}, s.Lines[2].StructuredMetadata)

		assert.Equal(t, map[string]string{"caller": "a.go"}, s.Lines[0].Parsed)
		assert.Equal(t, map[string]string{"caller": "b.go"}, s.Lines[1].Parsed)
		assert.Equal(t, map[string]string{"caller": "c.go"}, s.Lines[2].Parsed)
	})

	t.Run("single-entry stream hoists metadata to header", func(t *testing.T) {
		entries := []LogEntry{
			{
				Timestamp:          "t1",
				Line:               "line1",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"pod": "pod-a"},
			},
			{
				Timestamp:          "t2",
				Line:               "line2",
				Labels:             map[string]string{"app": "y"},
				StructuredMetadata: map[string]string{"pod": "pod-b"},
			},
		}
		streams := compactLogEntries(entries)
		require.Len(t, streams, 2)
		assert.Equal(t, map[string]string{"pod": "pod-a"}, streams[0].StructuredMetadata)
		assert.Nil(t, streams[0].Lines[0].StructuredMetadata)
		assert.Equal(t, map[string]string{"pod": "pod-b"}, streams[1].StructuredMetadata)
		assert.Nil(t, streams[1].Lines[0].StructuredMetadata)
	})

	t.Run("metadata key present on some lines but not others", func(t *testing.T) {
		entries := []LogEntry{
			{
				Timestamp:          "t1",
				Line:               "line1",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"pod": "pod-a", "extra": "val"},
			},
			{
				Timestamp:          "t2",
				Line:               "line2",
				Labels:             map[string]string{"app": "x"},
				StructuredMetadata: map[string]string{"pod": "pod-a"},
			},
		}
		streams := compactLogEntries(entries)
		require.Len(t, streams, 1)
		// "pod" is constant, "extra" is only on line 1 (absent from line 2 → varying)
		assert.Equal(t, map[string]string{"pod": "pod-a"}, streams[0].StructuredMetadata)
		assert.Equal(t, map[string]string{"extra": "val"}, streams[0].Lines[0].StructuredMetadata)
		assert.Nil(t, streams[0].Lines[1].StructuredMetadata)
	})
}

func TestQueryLokiLogsFormatValidation(t *testing.T) {
	// Unknown format values must be rejected before any backend call, so a typo
	// can't silently fall back to full output. Datasource resolution happens
	// after validation, so an invalid format fails fast without a live backend.
	for _, bad := range []string{"flat", "summary", "comapct", "compact-ish"} {
		_, err := queryLokiLogs(context.Background(), QueryLokiLogsParams{
			DatasourceUID: "loki",
			LogQL:         `{app="x"}`,
			Format:        bad,
		})
		require.Error(t, err, "format %q should be rejected", bad)
		assert.Contains(t, err.Error(), "invalid format")
	}
}

func TestQueryLokiLogsQueryTypeValidation(t *testing.T) {
	// Unknown queryType values must be rejected before any backend call, so a
	// typo can't silently run as a range query. Datasource resolution happens
	// after validation, so an invalid queryType fails fast without a live backend.
	for _, bad := range []string{"instnat", "Instant", "ranged", "metric"} {
		_, err := queryLokiLogs(context.Background(), QueryLokiLogsParams{
			DatasourceUID: "loki",
			LogQL:         `{app="x"}`,
			QueryType:     bad,
		})
		require.Error(t, err, "queryType %q should be rejected", bad)
		assert.Contains(t, err.Error(), "invalid queryType")
	}
}

func TestQueryLokiRequiresLogQL(t *testing.T) {
	for _, logql := range []string{"", "  "} {
		_, err := queryLokiLogs(context.Background(), QueryLokiLogsParams{
			DatasourceUID: "loki",
			LogQL:         logql,
		})
		require.Error(t, err)
		assert.Equal(t, "logql is required", err.Error())

		_, err = queryLokiStats(context.Background(), QueryLokiStatsParams{
			DatasourceUID: "loki",
			LogQL:         logql,
		})
		require.Error(t, err)
		assert.Equal(t, "logql is required", err.Error())

		_, err = queryLokiPatterns(context.Background(), QueryLokiPatternsParams{
			DatasourceUID: "loki",
			LogQL:         logql,
		})
		require.Error(t, err)
		assert.Equal(t, "logql is required", err.Error())
	}
}

func TestGetDefaultTimeRangeEndOnly(t *testing.T) {
	start, end := getDefaultTimeRange("", "2024-01-01T12:00:00Z")
	assert.Equal(t, "2024-01-01T11:00:00Z", start)
	assert.Equal(t, "2024-01-01T12:00:00Z", end)
}

func TestGetDefaultTimeRangeEmpty(t *testing.T) {
	start, end := getDefaultTimeRange("", "")
	s, err := time.Parse(time.RFC3339, start)
	require.NoError(t, err)
	e, err := time.Parse(time.RFC3339, end)
	require.NoError(t, err)
	assert.InDelta(t, time.Hour.Seconds(), e.Sub(s).Seconds(), 1)
}

func TestClipLogLine(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		max     int
		want    string
		clipped bool
	}{
		{name: "short line unchanged", line: "hello", max: 10, want: "hello"},
		{name: "exact size unchanged", line: "hello", max: 5, want: "hello"},
		{name: "long line clipped", line: "hello world", max: 5, want: "hello...[clipped 6 bytes]", clipped: true},
		// "é" is 2 bytes, so a cut at byte 2 would split it.
		{name: "multibyte rune not split", line: "aéb", max: 2, want: "a...[clipped 3 bytes]", clipped: true},
		{name: "four byte rune not split", line: "x😀y", max: 3, want: "x...[clipped 5 bytes]", clipped: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, clipped := clipLogLine(tc.line, tc.max)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.clipped, clipped)
			assert.True(t, utf8.ValidString(got))
		})
	}
}

func TestApplyLogByteBudget(t *testing.T) {
	entry := func(line string) LogEntry {
		return LogEntry{Timestamp: "1", Line: line, Labels: map[string]string{"app": "a"}}
	}
	long := strings.Repeat("x", 3*maxLokiLineBytes)
	tests := []struct {
		name        string
		entries     []LogEntry
		budget      int
		wantLines   int
		wantClipped int
		wantDropped bool
	}{
		{name: "under budget unchanged", entries: []LogEntry{entry("a"), entry("b")}, budget: 1 << 10, wantLines: 2},
		{name: "long line clipped", entries: []LogEntry{entry(long)}, budget: 1 << 20, wantLines: 1, wantClipped: 1},
		{name: "budget hit mid-list", entries: []LogEntry{entry(long), entry(long), entry(long)}, budget: 5 << 10, wantLines: 2, wantClipped: 2, wantDropped: true},
		{name: "first entry kept over budget", entries: []LogEntry{entry(long), entry("b")}, budget: 10, wantLines: 1, wantClipped: 1, wantDropped: true},
		{name: "empty", entries: []LogEntry{}, budget: 10, wantLines: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, clipped, dropped := applyLogByteBudget(tc.entries, tc.budget, "full")
			assert.Len(t, got, tc.wantLines)
			assert.Equal(t, tc.wantClipped, clipped)
			assert.Equal(t, tc.wantDropped, dropped)
			for _, e := range got {
				assert.LessOrEqual(t, len(e.Line), maxLokiLineBytes+len("...[clipped 0000000 bytes]"))
			}
			b, err := json.Marshal(got)
			require.NoError(t, err)
			assert.True(t, json.Valid(b))
		})
	}
}

func TestLokiBudgetHints(t *testing.T) {
	joined := func(h *EmptyResultHints) string {
		return strings.Join(append(append([]string{h.Summary}, h.PossibleCauses...), h.SuggestedActions...), "\n")
	}
	t.Run("clip only does not blame the budget", func(t *testing.T) {
		got := joined(lokiBudgetHints(16384, 2, 1, false, false))
		assert.NotContains(t, got, "budget")
		assert.NotContains(t, got, "fits in one response")
		assert.NotContains(t, got, "next page")
	})
	t.Run("loki syntax", func(t *testing.T) {
		got := joined(lokiBudgetHints(16384, 11, 0, true, false))
		assert.Contains(t, got, "|=")
		assert.Contains(t, got, "line_format")
	})
	t.Run("victorialogs syntax", func(t *testing.T) {
		got := joined(lokiBudgetHints(16384, 11, 0, true, true))
		assert.NotContains(t, got, "|=")
		assert.NotContains(t, got, "line_format")
		assert.Contains(t, got, "| fields")
	})
	t.Run("no timestamp paging advice", func(t *testing.T) {
		got := joined(lokiBudgetHints(16384, 11, 0, true, false))
		assert.NotContains(t, got, "Rfc3339 to the last")
		assert.Contains(t, got, "Lower limit")
	})
}

// compact and loki write each stream's labels, and compact its constant metadata, once, so
// they fill the budget instead of being cut at a fraction of it.
func TestApplyLogByteBudgetSizesPerFormat(t *testing.T) {
	labels := map[string]string{}
	for _, k := range []string{"app", "cluster", "container", "instance", "job", "namespace", "node", "pod", "service", "stream", "team", "zone"} {
		labels[k] = k + "-value-0123456789"
	}
	metadata := map[string]string{"service_name": "checkout", "detected_level": "info", "trace_flags": "01"}
	budget := MaxLokiResponseBytes
	for _, lineBytes := range []int{150, 300, 600} {
		for _, format := range []string{"full", "compact", "loki"} {
			t.Run(fmt.Sprintf("%s/%dB", format, lineBytes), func(t *testing.T) {
				entries := make([]LogEntry, 100)
				for i := range entries {
					entries[i] = LogEntry{Timestamp: fmt.Sprintf("17053128000000%05d", i), Line: strings.Repeat("x", lineBytes), Labels: labels, StructuredMetadata: metadata}
				}
				kept, _, dropped := applyLogByteBudget(entries, budget, format)
				require.True(t, dropped)
				var out any = kept
				if format == "compact" {
					out = compactLogEntries(kept)
				}
				if format == "loki" {
					native, err := newLokiNativeData("streams", kept)
					require.NoError(t, err)
					out = native
				}
				b, err := json.Marshal(out)
				require.NoError(t, err)
				assert.Greater(t, len(b), budget*85/100, "output uses most of the budget")
				assert.LessOrEqual(t, len(b), budget)
			})
		}
	}
}
