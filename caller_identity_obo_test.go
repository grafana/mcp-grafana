package mcpgrafana

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type callerIdentityOBOFixture struct {
	mu     sync.Mutex
	tokens []string
}

func (f *callerIdentityOBOFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/user" {
		http.NotFound(w, r)
		return
	}

	idToken := r.Header.Get("X-Grafana-Id")
	f.mu.Lock()
	f.tokens = append(f.tokens, idToken)
	f.mu.Unlock()

	profiles := map[string]map[string]any{
		"id-A": {"id": 10, "uid": "user-a", "login": "userA", "orgId": 1},
		"id-B": {"id": 20, "uid": "user-b", "login": "userB", "orgId": 1},
	}
	profile, ok := profiles[idToken]
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(profile); err != nil {
		http.Error(w, "failed to encode profile", http.StatusInternalServerError)
	}
}

func (f *callerIdentityOBOFixture) seenTokens() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.tokens...)
}

func callerIdentityOBOContext(t *testing.T, cache *ClientCache, grafanaURL, idToken string) context.Context {
	t.Helper()
	ctx := WithGrafanaConfig(context.Background(), GrafanaConfig{URL: grafanaURL})
	ctx = MustWithOnBehalfOfAuth(ctx, "access-"+idToken, idToken)
	request := httptest.NewRequest(http.MethodPost, "http://mcp.test/mcp", nil)
	return extractGrafanaClientCached(cache)(ctx, request)
}

func TestToolCallLog_OBOIdentityFollowsEachCaller(t *testing.T) {
	for _, order := range [][]string{{"id-A", "id-B"}, {"id-B", "id-A"}} {
		t.Run(strings.Join(order, "_then_"), func(t *testing.T) {
			fixture := &callerIdentityOBOFixture{}
			server := httptest.NewServer(fixture)
			t.Cleanup(server.Close)

			cache := NewClientCache(nil)
			t.Cleanup(cache.Close)
			logs := &logBuffer{}
			next := func(context.Context, string, mcp.Request) (mcp.Result, error) {
				return &mcp.CallToolResult{}, nil
			}
			handler := ToolCallLogMiddleware(slog.New(slog.NewJSONHandler(logs, nil)))(next)
			expectedLogin := map[string]string{"id-A": "userA", "id-B": "userB"}
			var shared *GrafanaClient

			for index, idToken := range order {
				ctx := callerIdentityOBOContext(t, cache, server.URL, idToken)
				client := GrafanaClientFromContext(ctx)
				require.NotNil(t, client)
				if shared == nil {
					shared = client
				} else {
					assert.Same(t, shared, client, "OBO tokens are not part of clientCacheKey")
				}

				before := strings.Count(logs.String(), "\n")
				request := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "query_prometheus"}}
				_, err := handler(ctx, "tools/call", request)
				require.NoError(t, err)
				require.Eventually(t, func() bool {
					return strings.Count(logs.String(), "\n") > before
				}, 5*time.Second, 10*time.Millisecond)

				var rows []map[string]any
				for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
					if line == "" {
						continue
					}
					var row map[string]any
					require.NoError(t, json.Unmarshal([]byte(line), &row))
					rows = append(rows, row)
				}
				require.Len(t, rows, index+1)
				assert.Equal(t, expectedLogin[idToken], rows[index]["grafana_user"])
				assert.Equal(t, false, rows[index]["identity_cached"])
			}

			assert.Equal(t, order, fixture.seenTokens(),
				"each on-behalf-of caller must trigger its own /api/user lookup")
		})
	}
}
