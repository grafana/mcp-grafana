//go:build unit

package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

func TestErrorTrackingProjectsRead(t *testing.T) {
	const base = "/apis/error-tracking.ext.grafana.app/v0alpha1/namespaces/stacks-11/projects"
	project := func(id int64, name string) map[string]any {
		return map[string]any{
			"id": id, "name": name, "description": "", "sourceRepoUrl": "",
			"ingestKey":          "fake-ingest-key",
			"dsn":                fmt.Sprintf("https://fake-ingest-key@et.example/%d", id),
			"sourceMapUploadUrl": "https://maps.example", "createdAt": "2026-11-01T00:00:00.000Z",
			"stats": map[string]any{"openErrors": 3, "regressedErrors": 1, "eventsLast24h": 9, "dailyEvents": []any{map[string]any{"day": "2026-12-03", "eventCount": 9}}},
		}
	}
	reply := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(body))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		projects := []any{}
		for i, name := range []string{"checkout", "billing"} {
			if n := r.URL.Query().Get("name"); n == "" || strings.EqualFold(n, name) {
				projects = append(projects, project(int64(7+i), name))
			}
		}
		reply(w, map[string]any{"projects": projects})
	})
	mux.HandleFunc("GET "+base+"/{project}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("project") != "7" {
			w.WriteHeader(http.StatusNotFound)
			reply(w, map[string]any{"error": map[string]any{"code": "not_found", "message": "project not found"}})
			return
		}
		reply(w, project(7, "checkout"))
	})
	mux.HandleFunc("GET "+base+"/{project}/releases", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"releases": []any{
			map[string]any{"release": "2.0.0", "firstSeen": "2026-12-02T00:00:00.000Z", "lastSeen": "2026-12-04T00:00:00.000Z", "eventCount": 8},
			map[string]any{"release": "1.0.0", "firstSeen": "2026-11-20T00:00:00.000Z", "lastSeen": "2026-12-03T00:00:00.000Z", "eventCount": 4},
		}})
	})
	mux.HandleFunc("GET "+base+"/{project}/errors", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		available := map[string]int{"regressed": 5, "open": 2, "": 0}[q.Get("status")]
		if q.Get("release") == "1.0.0" {
			available = 1
		}
		limit, err := strconv.Atoi(q.Get("limit"))
		assert.NoError(t, err)
		rows := []any{}
		for i := range min(available, limit) {
			rows = append(rows, map[string]any{"id": i + 1, "status": q.Get("status")})
		}
		page := map[string]any{"project": map[string]any{"id": 7, "name": "checkout"}, "errors": rows, "total": available}
		if !q.Has("status") {
			page["nextCursor"] = "next"
		}
		reply(w, page)
	})
	isolateFrontendSettings(t)
	ts := httptest.NewServer(withFrontendSettings("stacks-11", mux.ServeHTTP))
	t.Cleanup(ts.Close)
	ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: ts.URL})

	stats := `{"openErrors":3,"regressedErrors":1,"eventsLast24h":9,"dailyEvents":[{"day":"2026-12-03","eventCount":9}]}`
	tests := []struct {
		name string
		args ErrorTrackingProjectsReadParams
		want string
	}{
		{
			name: "OK get by name drops the ingest key",
			args: ErrorTrackingProjectsReadParams{Operation: "get", Project: "Checkout"},
			want: `{"id":7,"name":"checkout","description":"","sourceRepoUrl":"","dsn":"https://fake-ingest-key@et.example/7","sourceMapUploadUrl":"https://maps.example","createdAt":"2026-11-01T00:00:00.000Z","stats":` + stats + `}`,
		},
		{
			name: "OK list drops the ingest key and dsn",
			args: ErrorTrackingProjectsReadParams{Operation: "list"},
			want: `{"truncated":false,"projects":[` +
				`{"id":7,"name":"checkout","description":"","sourceRepoUrl":"","sourceMapUploadUrl":"https://maps.example","createdAt":"2026-11-01T00:00:00.000Z","stats":` + stats + `},` +
				`{"id":8,"name":"billing","description":"","sourceRepoUrl":"","sourceMapUploadUrl":"https://maps.example","createdAt":"2026-11-01T00:00:00.000Z","stats":` + stats + `}]}`,
		},
		{
			name: "OK release status cuts each section at limit",
			args: ErrorTrackingProjectsReadParams{Operation: "get_release_status", Project: "7", Release: "1.0.0", Limit: 2},
			want: `{"release":{"release":"1.0.0","firstSeen":"2026-11-20T00:00:00.000Z","lastSeen":"2026-12-03T00:00:00.000Z","eventCount":4},` +
				`"project":{"id":7,"name":"checkout"},` +
				`"regressed":{"errors":[{"id":1,"status":"regressed"},{"id":2,"status":"regressed"}],"truncated":true},` +
				`"new":{"errors":[{"id":1,"status":"open"},{"id":2,"status":"open"}],"truncated":false},` +
				`"busiest":{"errors":[{"id":1,"status":""}],"truncated":true}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := errorTrackingProjectsRead(ctx, tt.args)
			require.NoError(t, err)
			got, err := json.Marshal(out)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(got))
		})
	}
}
