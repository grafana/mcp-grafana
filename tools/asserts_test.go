//go:build unit
// +build unit

package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupMockAssertsServer(handler http.HandlerFunc) (*httptest.Server, context.Context) {
	server := httptest.NewServer(handler)
	config := mcpgrafana.GrafanaConfig{
		URL:    server.URL,
		APIKey: "test-api-key",
	}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), config)
	return server, ctx
}

func TestAssertTools(t *testing.T) {
	t.Run("get assertions", func(t *testing.T) {
		startTime := time.Date(2025, 4, 23, 10, 0, 0, 0, time.UTC)
		endTime := time.Date(2025, 4, 23, 11, 0, 0, 0, time.UTC)
		server, ctx := setupMockAssertsServer(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "/api/plugins/grafana-asserts-app/resources/asserts/api-server/v1/assertions/llm-summary", r.URL.Path)
			require.Equal(t, "Bearer test-api-key", r.Header.Get("Authorization"))

			var requestBody map[string]interface{}
			err := json.NewDecoder(r.Body).Decode(&requestBody)
			require.NoError(t, err)

			expectedBody := map[string]interface{}{
				"startTime": float64(startTime.UnixMilli()),
				"endTime":   float64(endTime.UnixMilli()),
				"entityKeys": []interface{}{
					map[string]interface{}{
						"type": "Service",
						"name": "mongodb",
						"scope": map[string]interface{}{
							"env":       "asserts-demo",
							"site":      "app",
							"namespace": "robot-shop",
						},
					},
				},
				"suggestionSrcEntities": []interface{}{},
				"alertCategories":       []interface{}{"saturation", "amend", "anomaly", "failure", "error"},
				"includeTimelineFields": true,
				"includeHealthStates":   false,
			}
			require.Equal(t, expectedBody, requestBody)

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, err = w.Write([]byte(`{"summary": "test summary"}`))
			require.NoError(t, err)
		})
		defer server.Close()

		result, err := getAssertions(ctx, GetAssertionsParams{
			StartTime:  startTime.Format(time.RFC3339),
			EndTime:    endTime.Format(time.RFC3339),
			EntityType: "Service",
			EntityName: "mongodb",
			Env:        "asserts-demo",
			Site:       "app",
			Namespace:  "robot-shop",
		})
		require.NoError(t, err)
		assert.NotNil(t, result)
		assert.Equal(t, `{"summary": "test summary"}`, result)
	})

	t.Run("get assertions with no site and namespace", func(t *testing.T) {
		startTime := time.Date(2025, 4, 23, 10, 0, 0, 0, time.UTC)
		endTime := time.Date(2025, 4, 23, 11, 0, 0, 0, time.UTC)
		server, ctx := setupMockAssertsServer(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "/api/plugins/grafana-asserts-app/resources/asserts/api-server/v1/assertions/llm-summary", r.URL.Path)
			require.Equal(t, "Bearer test-api-key", r.Header.Get("Authorization"))

			var requestBody map[string]interface{}
			err := json.NewDecoder(r.Body).Decode(&requestBody)
			require.NoError(t, err)

			expectedBody := map[string]interface{}{
				"startTime": float64(startTime.UnixMilli()),
				"endTime":   float64(endTime.UnixMilli()),
				"entityKeys": []interface{}{
					map[string]interface{}{
						"type": "Service",
						"name": "mongodb",
						"scope": map[string]interface{}{
							"env": "asserts-demo",
						},
					},
				},
				"suggestionSrcEntities": []interface{}{},
				"alertCategories":       []interface{}{"saturation", "amend", "anomaly", "failure", "error"},
				"includeTimelineFields": true,
				"includeHealthStates":   false,
			}
			require.Equal(t, expectedBody, requestBody)

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, err = w.Write([]byte(`{"summary": "test summary"}`))
			require.NoError(t, err)
		})
		defer server.Close()

		result, err := getAssertions(ctx, GetAssertionsParams{
			StartTime:  startTime.Format(time.RFC3339),
			EndTime:    endTime.Format(time.RFC3339),
			EntityType: "Service",
			EntityName: "mongodb",
			Env:        "asserts-demo",
		})
		require.NoError(t, err)
		assert.NotNil(t, result)
		assert.Equal(t, `{"summary": "test summary"}`, result)
	})

	t.Run("get assertions with invalid start time", func(t *testing.T) {
		_, ctx := setupMockAssertsServer(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("server should not be called with invalid timestamps")
		})

		_, err := getAssertions(ctx, GetAssertionsParams{
			StartTime:  "not-a-date",
			EndTime:    "2025-04-23T11:00:00Z",
			EntityType: "Service",
			EntityName: "mongodb",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parsing start time")
	})

	t.Run("get assertions with invalid end time", func(t *testing.T) {
		_, ctx := setupMockAssertsServer(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("server should not be called with invalid timestamps")
		})

		_, err := getAssertions(ctx, GetAssertionsParams{
			StartTime:  "2025-04-23T10:00:00Z",
			EndTime:    "also-not-a-date",
			EntityType: "Service",
			EntityName: "mongodb",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parsing end time")
	})

	t.Run("get assertions without a time range", func(t *testing.T) {
		_, ctx := setupMockAssertsServer(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("server should not be called without a time range")
		})

		_, err := getAssertions(ctx, GetAssertionsParams{
			EndTime:    "2025-04-23T11:00:00Z",
			EntityType: "Service",
			EntityName: "mongodb",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "startTime is required")

		_, err = getAssertions(ctx, GetAssertionsParams{
			StartTime:  "2025-04-23T10:00:00Z",
			EntityType: "Service",
			EntityName: "mongodb",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "endTime is required")
	})
}
