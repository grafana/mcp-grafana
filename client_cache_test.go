package mcpgrafana

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-openapi-client-go/client/search"
	"github.com/grafana/incident-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestClientCache_GrafanaClient(t *testing.T) {
	cache := NewClientCache(nil)
	defer cache.Close()

	key := clientCacheKey{url: "http://localhost:3000", apiKey: "test-key", orgID: 1}
	createCount := 0

	createFn := func() *GrafanaClient {
		createCount++
		return &GrafanaClient{}
	}

	// First call should create
	client1 := cache.GetOrCreateGrafanaClient(key, createFn)
	require.NotNil(t, client1)
	assert.Equal(t, 1, createCount)

	// Second call with same key should return cached
	client2 := cache.GetOrCreateGrafanaClient(key, createFn)
	assert.Same(t, client1, client2)
	assert.Equal(t, 1, createCount, "createFn should not be called again for same key")

	// Different key should create new client
	key2 := clientCacheKey{url: "http://other:3000", apiKey: "other-key", orgID: 2}
	client3 := cache.GetOrCreateGrafanaClient(key2, createFn)
	require.NotNil(t, client3)
	assert.NotSame(t, client1, client3)
	assert.Equal(t, 2, createCount)

	g, _, _ := cache.Size()
	assert.Equal(t, 2, g)
}

func TestClientCache_IncidentClient(t *testing.T) {
	cache := NewClientCache(nil)
	defer cache.Close()

	key := clientCacheKey{url: "http://localhost:3000", apiKey: "test-key", orgID: 1}
	createCount := 0

	createFn := func() *incident.Client {
		createCount++
		return incident.NewClient("http://localhost:3000/api/plugins/grafana-irm-app/resources/api/v1/", "test-key")
	}

	client1 := cache.GetOrCreateIncidentClient(key, createFn)
	require.NotNil(t, client1)
	assert.Equal(t, 1, createCount)

	client2 := cache.GetOrCreateIncidentClient(key, createFn)
	assert.Same(t, client1, client2)
	assert.Equal(t, 1, createCount)

	_, i, _ := cache.Size()
	assert.Equal(t, 1, i)
}

func TestExtractIncidentClientCached_KeysOnBasicAuth(t *testing.T) {
	t.Setenv("GRAFANA_URL", "http://localhost:3000")
	t.Setenv("GRAFANA_API_KEY", "")
	t.Setenv("GRAFANA_SERVICE_ACCOUNT_TOKEN", "")
	t.Setenv("GRAFANA_USERNAME", "")
	t.Setenv("GRAFANA_PASSWORD", "")
	cache := NewClientCache(nil)
	defer cache.Close()
	extract := extractIncidentClientCached(cache)

	clientFor := func(user string) *incident.Client {
		req, err := http.NewRequest(http.MethodPost, "http://example.com/mcp", nil)
		require.NoError(t, err)
		if user != "" {
			req.SetBasicAuth(user, "pass")
		}
		return IncidentClientFromContext(extract(context.Background(), req))
	}

	// The client holds basic auth creds, so it must not be shared across users.
	alice := clientFor("alice")
	assert.Same(t, alice, clientFor("alice"))
	assert.NotSame(t, alice, clientFor("bob"))
	assert.NotSame(t, alice, clientFor(""))
}

func TestClientCache_DifferentCredentials(t *testing.T) {
	cache := NewClientCache(nil)
	defer cache.Close()

	keys := []clientCacheKey{
		{url: "http://host1:3000", apiKey: "key1", orgID: 1, forwardedHeaders: "X-WEBAUTH-USER=admin"},    // base key
		{url: "http://host1:3000", apiKey: "key2", orgID: 1, forwardedHeaders: "X-WEBAUTH-USER=admin"},    // different key
		{url: "http://host1:3000", apiKey: "key1", orgID: 2, forwardedHeaders: "X-WEBAUTH-USER=admin"},    // different org
		{url: "http://host2:3000", apiKey: "key1", orgID: 1, forwardedHeaders: "X-WEBAUTH-USER=admin"},    // different url
		{url: "http://host1:3000", apiKey: "key1", orgID: 1, forwardedHeaders: "X-WEBAUTH-USER=admin"},    // same as first
		{url: "http://host1:3000", apiKey: "key1", orgID: 1, forwardedHeaders: "X-WEBAUTH-USER=john.doe"}, // different user
	}

	const numUniqueKeys = 5

	clients := make([]*GrafanaClient, len(keys))
	for i, key := range keys {
		clients[i] = cache.GetOrCreateGrafanaClient(key, func() *GrafanaClient {
			return &GrafanaClient{}
		})
	}

	// First and last should be the same (same key)
	assert.Same(t, clients[0], clients[4])
	// All others should be different
	assert.NotSame(t, clients[0], clients[1])
	assert.NotSame(t, clients[0], clients[2])
	assert.NotSame(t, clients[0], clients[3])
	assert.NotSame(t, clients[0], clients[5])

	g, _, _ := cache.Size()
	assert.Equal(t, numUniqueKeys, g) // 5 unique keys
}

func TestCacheKeyFromRequest(t *testing.T) {
	key1 := cacheKeyFromRequest("http://localhost:3000", "key1", nil, 1, nil)
	key2 := cacheKeyFromRequest("http://localhost:3000", "key1", nil, 1, nil)
	assert.Equal(t, key1, key2)

	key3 := cacheKeyFromRequest("http://localhost:3000", "key1", url.UserPassword("admin", "pass"), 1, nil)
	assert.NotEqual(t, key1, key3)

	assert.Equal(t, "admin", key3.username)
	assert.Equal(t, "pass", key3.password)
}

func TestClientCache_Close(t *testing.T) {
	cache := NewClientCache(nil)

	key := clientCacheKey{url: "http://localhost:3000", apiKey: "key", orgID: 1}
	cache.GetOrCreateGrafanaClient(key, func() *GrafanaClient {
		return &GrafanaClient{}
	})
	cache.GetOrCreateIncidentClient(key, func() *incident.Client {
		return incident.NewClient("http://localhost:3000/incident", "key")
	})

	g, i, _ := cache.Size()
	assert.Equal(t, 1, g)
	assert.Equal(t, 1, i)

	cache.Close()

	g, i, _ = cache.Size()
	assert.Equal(t, 0, g)
	assert.Equal(t, 0, i)
}

// TestClientCache_MetricsUseInjectedMeterProvider verifies that
// WithClientCacheMeterProvider routes the cache's instruments to the given
// provider instead of the (possibly noop) global one, so metrics reach a
// scrapeable registry in deployments that reset otel.GetMeterProvider() for
// reasons unrelated to mcp-grafana (see issue #1072).
type closeCountingTransport struct {
	http.RoundTripper
	closed int
}

func (t *closeCountingTransport) CloseIdleConnections() { t.closed++ }

func TestClientCache_EvictsLeastRecentlyUsed(t *testing.T) {
	cache := NewClientCache(nil)
	defer cache.Close()

	keyFor := func(i int) clientCacheKey {
		return clientCacheKey{url: "http://localhost:3000", orgID: int64(i)}
	}

	first := &closeCountingTransport{}
	cache.GetOrCreateIncidentClient(keyFor(0), func() *incident.Client {
		return &incident.Client{HTTPClient: &http.Client{Transport: first}}
	})
	for i := 0; i <= clientCacheMaxSize; i++ {
		cache.GetOrCreateGrafanaClient(keyFor(i), func() *GrafanaClient { return &GrafanaClient{} })
	}
	for i := 1; i <= clientCacheMaxSize; i++ {
		cache.GetOrCreateIncidentClient(keyFor(i), func() *incident.Client { return &incident.Client{} })
	}

	grafana, incidentCount, _ := cache.Size()
	assert.Equal(t, clientCacheMaxSize, grafana)
	assert.Equal(t, clientCacheMaxSize, incidentCount)
	assert.Equal(t, 1, first.closed, "evicted incident client should have idle connections closed")

	// The oldest Grafana client was evicted and is recreated on the next lookup.
	created := false
	cache.GetOrCreateGrafanaClient(keyFor(0), func() *GrafanaClient { created = true; return &GrafanaClient{} })
	assert.True(t, created)
}

func TestClientCache_MetricsUseInjectedMeterProvider(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	cache := NewClientCache(nil, WithClientCacheMeterProvider(provider))
	defer cache.Close()

	key := clientCacheKey{url: "http://localhost:3000", apiKey: "key", orgID: 1}
	cache.GetOrCreateGrafanaClient(key, func() *GrafanaClient {
		return &GrafanaClient{}
	})
	// Second lookup for the same key should record a hit.
	cache.GetOrCreateGrafanaClient(key, func() *GrafanaClient {
		return &GrafanaClient{}
	})

	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &data))
	require.Len(t, data.ScopeMetrics, 1)

	names := make(map[string]bool)
	for _, m := range data.ScopeMetrics[0].Metrics {
		names[m.Name] = true
	}
	assert.True(t, names["mcp.client_cache.lookups"])
	assert.True(t, names["mcp.client_cache.hits"])
	assert.True(t, names["mcp.client_cache.misses"])
	assert.True(t, names["mcp.client_cache.size"])
}

// clientCacheCases drives each GetOrCreate method the same way. get calls it
// with a createFn that runs create and returns nil when create returns false.
var clientCacheCases = []struct {
	clientType string
	get        func(c *ClientCache, key clientCacheKey, create func() bool) any
}{
	{"grafana", func(c *ClientCache, key clientCacheKey, create func() bool) any {
		return c.GetOrCreateGrafanaClient(key, func() *GrafanaClient {
			if !create() {
				return nil
			}
			return &GrafanaClient{}
		})
	}},
	{"incident", func(c *ClientCache, key clientCacheKey, create func() bool) any {
		return c.GetOrCreateIncidentClient(key, func() *incident.Client {
			if !create() {
				return nil
			}
			return &incident.Client{}
		})
	}},
	{"kubernetes", func(c *ClientCache, key clientCacheKey, create func() bool) any {
		return c.GetOrCreateK8sClient(key, func() *KubernetesClient {
			if !create() {
				return nil
			}
			return &KubernetesClient{}
		})
	}},
}

func TestClientCache_ConcurrentCallersShareOneCreate(t *testing.T) {
	for _, tc := range clientCacheCases {
		t.Run(tc.clientType, func(t *testing.T) {
			cache := NewClientCache(nil)
			defer cache.Close()
			key := clientCacheKey{url: "http://localhost:3000", apiKey: "key", orgID: 1}

			// createFn stays blocked while the callers start, so they overlap
			// and, without deduplication, each would create its own client.
			release := make(chan struct{})
			var mu sync.Mutex
			creates := 0
			create := func() bool {
				mu.Lock()
				creates++
				mu.Unlock()
				<-release
				return true
			}

			const callers = 20
			clients := make([]any, callers)
			var wg sync.WaitGroup
			for i := range callers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					clients[i] = tc.get(cache, key, create)
				}()
			}
			time.Sleep(50 * time.Millisecond)
			close(release)
			wg.Wait()

			assert.Equal(t, 1, creates)
			require.NotNil(t, clients[0])
			for _, c := range clients[1:] {
				assert.Same(t, clients[0], c)
			}
		})
	}
}

func TestClientCache_NilClientIsNotCached(t *testing.T) {
	for _, tc := range clientCacheCases {
		t.Run(tc.clientType, func(t *testing.T) {
			cache := NewClientCache(nil)
			defer cache.Close()
			key := clientCacheKey{url: "http://localhost:3000", apiKey: "key", orgID: 1}

			assert.Nil(t, tc.get(cache, key, func() bool { return false }))

			created := false
			client := tc.get(cache, key, func() bool { created = true; return true })
			assert.True(t, created, "a nil result must not be served from the cache")
			assert.NotNil(t, client)
		})
	}
}

func TestClientCache_MetricsPerClientType(t *testing.T) {
	for _, tc := range clientCacheCases {
		t.Run(tc.clientType, func(t *testing.T) {
			reader := sdkmetric.NewManualReader()
			cache := NewClientCache(nil, WithClientCacheMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))))
			defer cache.Close()

			create := func() bool { return true }
			tc.get(cache, clientCacheKey{url: "a"}, create)
			tc.get(cache, clientCacheKey{url: "a"}, create)
			tc.get(cache, clientCacheKey{url: "b"}, create)
			// A nil result counts as a lookup only: it is neither a miss nor cached.
			tc.get(cache, clientCacheKey{url: "c"}, func() bool { return false })

			var data metricdata.ResourceMetrics
			require.NoError(t, reader.Collect(context.Background(), &data))
			want := attribute.NewSet(attribute.String("client.type", tc.clientType))
			got := map[string]int64{}
			for _, m := range data.ScopeMetrics[0].Metrics {
				switch d := m.Data.(type) {
				case metricdata.Sum[int64]:
					for _, dp := range d.DataPoints {
						require.True(t, dp.Attributes.Equals(&want), "%s has attributes %v", m.Name, dp.Attributes.ToSlice())
						got[m.Name] = dp.Value
					}
				case metricdata.Gauge[int64]:
					for _, dp := range d.DataPoints {
						require.True(t, dp.Attributes.Equals(&want), "%s has attributes %v", m.Name, dp.Attributes.ToSlice())
						got[m.Name] = dp.Value
					}
				}
			}
			assert.Equal(t, map[string]int64{
				"mcp.client_cache.lookups": 4,
				"mcp.client_cache.hits":    1,
				"mcp.client_cache.misses":  2,
				"mcp.client_cache.size":    2,
			}, got)
		})
	}
}

func TestCachedClientsUseRequestDelegation(t *testing.T) {
	clearSharedCredentialEnv(t)
	t.Setenv(grafanaForwardHeadersEnvVar, "")
	t.Cleanup(clearFrontendSettingsCaches)

	const incidentPath = "/api/plugins/grafana-irm-app/resources/api/v1/"
	type delegation struct{ access, identity string }

	var mu sync.Mutex
	received := map[string]delegation{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received[r.URL.Path] = delegation{r.Header.Get("X-Access-Token"), r.Header.Get("X-Grafana-Id")}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/search":
			_, _ = w.Write([]byte("[]"))
		case "/apis":
			_, _ = w.Write([]byte(`{"groups":[]}`))
		case "/api/frontend/settings":
			_, _ = w.Write([]byte(`{"buildInfo":{"version":"12.1.0"}}`))
		default:
			_, _ = w.Write([]byte("{}"))
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv(grafanaURLEnvVar, server.URL)

	cache := NewClientCache(nil)
	t.Cleanup(cache.Close)
	inbound := httptest.NewRequest(http.MethodPost, "/mcp", nil)

	// Three requests share one set of cached clients. Each must reach Grafana
	// with its own on-behalf-of tokens, and the one without tokens with none.
	var shared *GrafanaClient
	for _, want := range []delegation{
		{"access-a", "identity-a"},
		{},
		{"access-b", "identity-b"},
	} {
		clearFrontendSettingsCaches()
		mu.Lock()
		clear(received)
		mu.Unlock()

		ctx := WithGrafanaConfig(context.Background(), GrafanaConfig{URL: server.URL})
		if want.access != "" {
			ctx = MustWithOnBehalfOfAuth(ctx, want.access, want.identity)
		}
		ctx = extractGrafanaClientCached(cache)(ctx, inbound)
		ctx = extractIncidentClientCached(cache)(ctx, inbound)
		ctx = extractKubernetesClientCached(cache)(ctx, inbound)

		grafana := GrafanaClientFromContext(ctx)
		require.NotNil(t, grafana)
		if shared == nil {
			shared = grafana
		}
		require.Same(t, shared, grafana)
		_, err := grafana.Search.Search(search.NewSearchParamsWithContext(ctx), nil)
		require.NoError(t, err)
		assert.Equal(t, "12.1.0", GrafanaVersion(ctx))

		k8s := KubernetesClientFromContext(ctx)
		require.NotNil(t, k8s)
		_, err = k8s.Discover(ctx)
		require.NoError(t, err)

		incidents := IncidentClientFromContext(ctx)
		require.NotNil(t, incidents)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+incidentPath, nil)
		require.NoError(t, err)
		resp, err := incidents.HTTPClient.Do(req)
		require.NoError(t, err)
		assert.NoError(t, resp.Body.Close())

		mu.Lock()
		got := maps.Clone(received)
		mu.Unlock()
		for _, path := range []string{"/api/search", "/api/frontend/settings", "/apis", incidentPath} {
			require.Contains(t, got, path)
			assert.Equal(t, want, got[path], "tokens sent to %s", path)
		}
	}
}
