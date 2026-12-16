//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	openapiclient "github.com/grafana/grafana-openapi-client-go/client"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// panelWithType builds a one-panel dashboard whose panel declares the given
// datasource uid/type and carries both an `expr` (as a Loki panel would) and a
// `rawSql`, so whichever executor it is routed to has a usable target.
func panelWithType(uid, dsType string) map[string]interface{} {
	return map[string]interface{}{
		"panels": []interface{}{
			map[string]interface{}{
				"id":    float64(1),
				"title": "logs",
				"type":  "logs",
				"datasource": map[string]interface{}{
					"uid":  uid,
					"type": dsType,
				},
				"targets": []interface{}{
					map[string]interface{}{
						"refId":  "A",
						"expr":   `{app="secret"}`,
						"rawSql": "SELECT 1",
					},
				},
			},
		},
	}
}

// enforceTestCtx wires a real Grafana OpenAPI client at server.URL and, when
// enforce is true, activates Loki label-matcher enforcement.
func enforceTestCtx(server *httptest.Server, enforce bool) context.Context {
	u, _ := url.Parse(server.URL)
	cfg := openapiclient.DefaultTransportConfig()
	cfg.Host = u.Host
	cfg.Schemes = []string{"http"}
	cfg.APIKey = "test"
	c := openapiclient.NewHTTPClientWithConfig(nil, cfg)

	ctx := mcpgrafana.WithGrafanaClient(context.Background(), &mcpgrafana.GrafanaClient{GrafanaHTTPAPI: c})
	gc := mcpgrafana.GrafanaConfig{URL: server.URL}
	if enforce {
		matchers, err := ParseEnforcedMatchers(`agent_safe="true"`)
		if err != nil {
			panic(err)
		}
		gc.LokiEnforcedMatchers = matchers
	}
	return mcpgrafana.WithGrafanaConfig(ctx, gc)
}

// TestRunSinglePanelQuery_OverrideTypeCannotBypassLokiEnforcement verifies the
// fix for the run_panel_query enforcement bypass: a caller-supplied
// datasourceType must not allow a query to evade Loki label-matcher enforcement.
func TestRunSinglePanelQuery_OverrideTypeCannotBypassLokiEnforcement(t *testing.T) {
	// The real datasource behind override-uid is Postgres, even though the caller
	// declares it as a BigQuery datasource to try to reach executeSQLPanelQuery.
	t.Run("resolved type wins over caller override", func(t *testing.T) {
		var dsQueryHit bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/api/datasources/uid/override-uid":
				// Real type is Postgres; the caller claimed BigQuery.
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"uid": "override-uid", "type": "grafana-postgresql-datasource", "name": "pg",
				})
			case r.URL.Path == "/api/ds/query":
				dsQueryHit = true
				var payload map[string]interface{}
				_ = json.NewDecoder(r.Body).Decode(&payload)
				q := payload["queries"].([]interface{})[0].(map[string]interface{})
				dsObj := q["datasource"].(map[string]interface{})
				// The datasource sent downstream must carry the RESOLVED type,
				// not the caller's bigquery claim.
				assert.Equal(t, "grafana-postgresql-datasource", dsObj["type"])
				resp := backend.QueryDataResponse{Responses: backend.Responses{
					"A": backend.DataResponse{Frames: data.Frames{data.NewFrame("",
						data.NewField("v", nil, []int64{1}))}},
				}}
				b, _ := json.Marshal(resp)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(b)
			default:
				t.Errorf("unexpected request path %q", r.URL.Path)
			}
		}))
		defer srv.Close()

		result, err := runSinglePanelQuery(enforceTestCtx(srv, false), singlePanelQueryParams{
			DB:      panelWithType("override-uid", "loki"),
			PanelID: 1,
			Start:   "now-1h",
			End:     "now",
			DsUID:   "override-uid",
			DsType:  "grafana-bigquery-datasource", // the spoofed type
		})
		require.NoError(t, err)
		// Routed on the resolved Postgres type, not the caller's BigQuery.
		assert.Equal(t, "grafana-postgresql-datasource", result.DatasourceType)
		assert.True(t, dsQueryHit, "SQL executor should have been used for a real Postgres datasource")
	})

	// When the datasource cannot be read and enforcement is active, an
	// unverified non-Loki override must fail closed in doDSQuery, which cannot
	// verify the type either, before /api/ds/query is reached.
	t.Run("unreadable datasource under enforcement fails closed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/datasources/uid/mystery-uid":
				w.WriteHeader(http.StatusForbidden)
			case "/api/frontend/settings":
				// Readable, but does not list the datasource, so the fallback
				// resolves to not-found and the type stays unverified.
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"datasources":{}}`))
			case "/api/ds/query":
				t.Errorf("ds/query must not be reached when failing closed")
			default:
				// Any other path (e.g. a Loki query) would also be a bypass.
				t.Errorf("unexpected request path %q", r.URL.Path)
			}
		}))
		defer srv.Close()

		_, err := runSinglePanelQuery(enforceTestCtx(srv, true), singlePanelQueryParams{
			DB:      panelWithType("mystery-uid", "loki"),
			PanelID: 1,
			Start:   "now-1h",
			End:     "now",
			DsUID:   "mystery-uid",
			DsType:  "grafana-bigquery-datasource",
		})
		require.Error(t, err)
		// A failed lookup must still be rejected by the shared /api/ds/query
		// guard, rather than by an earlier Loki-only routing check.
		assert.Contains(t, err.Error(), "refusing /api/ds/query for datasource")
	})

	t.Run("unreadable datasource under prometheus enforcement fails closed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/datasources/uid/mystery-prom-uid":
				w.WriteHeader(http.StatusForbidden)
			case "/api/frontend/settings":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"datasources":{}}`))
			case "/api/ds/query":
				t.Errorf("ds/query must not be reached when failing closed")
			default:
				t.Errorf("unexpected request path %q", r.URL.Path)
			}
		}))
		defer srv.Close()

		u, _ := url.Parse(srv.URL)
		cfg := openapiclient.DefaultTransportConfig()
		cfg.Host = u.Host
		cfg.Schemes = []string{"http"}
		cfg.APIKey = "test"
		c := openapiclient.NewHTTPClientWithConfig(nil, cfg)

		ctx := mcpgrafana.WithGrafanaClient(context.Background(), &mcpgrafana.GrafanaClient{GrafanaHTTPAPI: c})
		matchers, err := ParseEnforcedMatchers(`cluster="prod"`)
		require.NoError(t, err)
		gc := mcpgrafana.GrafanaConfig{
			URL:                        srv.URL,
			PrometheusEnforcedMatchers: matchers,
		}
		promCtx := mcpgrafana.WithGrafanaConfig(ctx, gc)

		_, err = runSinglePanelQuery(promCtx, singlePanelQueryParams{
			DB:      panelWithType("mystery-prom-uid", "prometheus"),
			PanelID: 1,
			Start:   "now-1h",
			End:     "now",
			DsUID:   "mystery-prom-uid",
			DsType:  "grafana-bigquery-datasource",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Prometheus label-matcher enforcement is enabled")
	})
}

func TestRunSinglePanelQuery_PanelTypeCannotBypassPrometheusEnforcement(t *testing.T) {
	var dsQueryHit bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/datasources/uid/mystery-prom-uid", "/api/datasources/name/mystery-prom-uid":
			w.WriteHeader(http.StatusForbidden)
		case "/api/frontend/settings":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"datasources":{}}`))
		case "/api/ds/query":
			dsQueryHit = true
			w.WriteHeader(http.StatusInternalServerError)
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
		}
	}))
	defer srv.Close()

	ctx := enforceTestCtx(srv, false)
	matchers, err := ParseEnforcedMatchers(`cluster="prod"`)
	require.NoError(t, err)
	ctx = mcpgrafana.WithGrafanaConfig(ctx, mcpgrafana.GrafanaConfig{URL: srv.URL, PrometheusEnforcedMatchers: matchers})
	_, err = runSinglePanelQuery(ctx, singlePanelQueryParams{
		DB:      panelWithType("mystery-prom-uid", "grafana-bigquery-datasource"),
		PanelID: 1, Start: "now-1h", End: "now",
	})
	require.Error(t, err)
	assert.False(t, dsQueryHit, "an unverified panel type must not bypass enforcement")
}

func TestRunSinglePanelQuery_UnreadableDatasourceWithBothEnforcements(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dsType  string
		wantErr string
	}{
		{"spoof Loki", "loki", "Prometheus label-matcher enforcement is enabled"},
		{"spoof BigQuery", "grafana-bigquery-datasource", "Prometheus label-matcher enforcement is enabled"},
		{"spoof Prometheus", "prometheus", "getting backend"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/datasources/uid/mystery-uid":
					w.WriteHeader(http.StatusForbidden)
				case "/api/frontend/settings":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"datasources":{}}`))
				case "/api/datasources":
					// Listing datasources to suggest UIDs in the not-found error
					// is metadata, not a query.
					w.WriteHeader(http.StatusForbidden)
				default:
					t.Errorf("query must not reach %q for an unreadable datasource", r.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
				}
			}))
			defer srv.Close()

			ctx := enforceTestCtx(srv, true)
			gc := mcpgrafana.GrafanaConfigFromContext(ctx)
			matchers, err := ParseEnforcedMatchers(`cluster="prod"`)
			require.NoError(t, err)
			gc.PrometheusEnforcedMatchers = matchers
			ctx = mcpgrafana.WithGrafanaConfig(ctx, gc)

			_, err = runSinglePanelQuery(ctx, singlePanelQueryParams{
				DB:      panelWithType("mystery-uid", "loki"),
				PanelID: 1,
				Start:   "now-1h",
				End:     "now",
				DsUID:   "mystery-uid",
				DsType:  tc.dsType,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}
