//go:build unit

package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

func TestErrorTrackingSourcemapsRead(t *testing.T) {
	const route = "GET /apis/error-tracking.ext.grafana.app/v0alpha1/namespaces/stacks-11/projects/{project}/sourcemaps"
	mux := http.NewServeMux()
	mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := io.WriteString(w, `{"sourcemaps":[
			{"release":"1.2.0","file":"app.js.map","uploadedAt":"2026-12-03T10:00:00Z"},
			{"release":"1.2.0","file":"vendor.js.map","uploadedAt":"2026-12-03T09:00:00Z"},
			{"release":"1.1.0","file":"app.js.map","uploadedAt":"2026-12-01T10:00:00Z"}
		],"nextCursor":"page-2"}`)
		assert.NoError(t, err)
	})
	isolateFrontendSettings(t)
	ts := httptest.NewServer(withFrontendSettings("stacks-11", mux.ServeHTTP))
	t.Cleanup(ts.Close)
	ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: ts.URL})

	tests := []struct {
		name string
		args ErrorTrackingSourcemapsReadParams
		want string
	}{
		{
			name: "OK list cut at limit drops the cursor",
			args: ErrorTrackingSourcemapsReadParams{Operation: "list", Project: "7", Limit: 2},
			want: `{"sourcemaps":[
				{"release":"1.2.0","file":"app.js.map","uploadedAt":"2026-12-03T10:00:00Z"},
				{"release":"1.2.0","file":"vendor.js.map","uploadedAt":"2026-12-03T09:00:00Z"}
			],"truncated":true}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := errorTrackingSourcemapsRead(ctx, tt.args)
			require.NoError(t, err)
			data, err := json.Marshal(got)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(data))
		})
	}
}
