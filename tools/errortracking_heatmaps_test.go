//go:build unit

package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

func TestErrorTrackingHeatmaps(t *testing.T) {
	const base = "/apis/error-tracking.ext.grafana.app/v0alpha1/namespaces/stacks-11/"
	reply := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "application/json")
		_, err := io.WriteString(w, body)
		assert.NoError(t, err)
	}
	// echo answers with the request the API got, so each case shows what the tool sent.
	echo := func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		got, err := json.Marshal(map[string]string{"request": r.Method + " " + r.URL.Path[len(base):] + "?" + r.URL.RawQuery, "body": string(body)})
		assert.NoError(t, err)
		reply(w, string(got))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+base+"heatmaps", func(w http.ResponseWriter, r *http.Request) {
		reply(w, `{"heatmaps":[{"id":3,"name":"Checkout by region"}]}`)
	})
	mux.HandleFunc("GET "+base+"projects", func(w http.ResponseWriter, r *http.Request) {
		reply(w, `{"projects":[{"id":7,"name":"checkout"}]}`)
	})
	for _, route := range []string{"GET heatmaps/{heatmap}", "GET heatmaps/{heatmap}/data", "GET heatmaps/{heatmap}/data/breakdown", "POST heatmaps", "PATCH heatmaps/{heatmap}", "DELETE heatmaps/{heatmap}"} {
		method, path, _ := strings.Cut(route, " ")
		mux.HandleFunc(method+" "+base+path, echo)
	}
	isolateFrontendSettings(t)
	ts := httptest.NewServer(withFrontendSettings("stacks-11", mux.ServeHTTP))
	t.Cleanup(ts.Close)
	ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: ts.URL})

	name, days := "EU", 14
	tests := []struct {
		name    string
		call    func() (any, error)
		want    string
		wantErr string
	}{
		{
			name: "OK get finds a heatmap by name ignoring case",
			call: func() (any, error) {
				return errorTrackingHeatmapsRead(ctx, ErrorTrackingHeatmapsReadParams{Operation: "get", Heatmap: "checkout BY region"})
			},
			want: `{"request":"GET heatmaps/3?","body":""}`,
		},
		{
			name: "OK data of one day asks for its UTC midnight",
			call: func() (any, error) {
				return errorTrackingHeatmapsRead(ctx, ErrorTrackingHeatmapsReadParams{Operation: "data", Heatmap: "3", Day: "2026-11-16"})
			},
			want: `{"request":"GET heatmaps/3/data?day=2026-11-16T00%3A00%3A00Z","body":""}`,
		},
		{
			name: "OK breakdown sends the cell",
			call: func() (any, error) {
				return errorTrackingHeatmapsRead(ctx, ErrorTrackingHeatmapsReadParams{Operation: "breakdown", Heatmap: "3", Start: "2026-11-16T00:00:00Z", End: "2026-11-17T00:00:00Z", Value: "eu-west-1"})
			},
			want: `{"request":"GET heatmaps/3/data/breakdown?from=2026-11-16T00%3A00%3A00Z&to=2026-11-17T00%3A00%3A00Z&value=eu-west-1","body":""}`,
		},
		{
			name: "Bad Request breakdown needs start and end",
			call: func() (any, error) {
				return errorTrackingHeatmapsRead(ctx, ErrorTrackingHeatmapsReadParams{Operation: "breakdown", Heatmap: "3", Start: "now-1d"})
			},
			wantErr: "start and end are required for 'breakdown'",
		},
		{
			name: "Not Found no heatmap has the name",
			call: func() (any, error) {
				return errorTrackingHeatmapsRead(ctx, ErrorTrackingHeatmapsReadParams{Operation: "data", Heatmap: "billing"})
			},
			wantErr: `no heatmap is named "billing"`,
		},
		{
			name: "OK create sends project names as IDs",
			call: func() (any, error) {
				return errorTrackingHeatmapsWrite(ctx, ErrorTrackingHeatmapsWriteParams{Operation: "create", Name: &name, CustomFieldKey: &name, WindowDays: &days, Projects: []string{"checkout", "8"}})
			},
			want: `{"request":"POST heatmaps?","body":"{\"name\":\"EU\",\"customFieldKey\":\"EU\",\"windowDays\":14,\"projectIds\":[7,8]}"}`,
		},
		{
			name: "OK update sends only the given fields",
			call: func() (any, error) {
				return errorTrackingHeatmapsWrite(ctx, ErrorTrackingHeatmapsWriteParams{Operation: "update", Heatmap: "Checkout by region", WindowDays: &days})
			},
			want: `{"request":"PATCH heatmaps/3?","body":"{\"windowDays\":14}"}`,
		},
		{
			name: "OK delete",
			call: func() (any, error) {
				return errorTrackingHeatmapsWrite(ctx, ErrorTrackingHeatmapsWriteParams{Operation: "delete", Heatmap: "3"})
			},
			want: `{"request":"DELETE heatmaps/3?","body":""}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tt.call()
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			got, err := json.Marshal(out)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(got))
		})
	}
}
