//go:build unit

package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDSQueryFailure(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{
			name:   "TraceQL error: the per-query status is not printed next to the HTTP status",
			status: http.StatusBadRequest,
			body:   `{"results":{"A":{"error":"failed to execute search query Status: 400 Bad Request Body: invalid TraceQL query: parse error at line 1, col 3: unknown identifier: service_namespace","errorSource":"downstream","status":500,"frames":[]}}}`,
			want:   "query returned status 400: failed to execute search query Status: 400 Bad Request Body: invalid TraceQL query: parse error at line 1, col 3: unknown identifier: service_namespace",
		},
		{
			name:   "LogQL error",
			status: http.StatusBadRequest,
			body:   `{"results":{"A":{"error":"parse error at line 1, col 21: syntax error: unexpected NUMBER","errorSource":"downstream","status":400,"frames":[]}}}`,
			want:   "query returned status 400: parse error at line 1, col 21: syntax error: unexpected NUMBER",
		},
		{
			name:   "several failed queries, in refId order, skipping the ones without an error",
			status: http.StatusBadRequest,
			body:   `{"results":{"B":{"error":"second"},"C":{"status":200},"A":{"error":"first"}}}`,
			want:   "query returned status 400: first; second",
		},
		{
			name:   "a long message is cut as a long body is",
			status: http.StatusBadRequest,
			body:   `{"results":{"A":{"error":"` + strings.Repeat("x", 5000) + `"}}}`,
			want:   "query returned status 400: " + strings.Repeat("x", 1024),
		},
		{
			name:   "no message in the results: the body as it came",
			status: http.StatusBadRequest,
			body:   `{"results":{"A":{"status":400,"frames":[]}}}`,
			want:   `query returned status 400: {"results":{"A":{"status":400,"frames":[]}}}`,
		},
		{
			name:   "not JSON: the body as it came",
			status: http.StatusBadGateway,
			body:   "upstream unavailable",
			want:   "query returned status 502: upstream unavailable",
		},
		{
			name:   "other JSON: the body as it came",
			status: http.StatusForbidden,
			body:   `{"message":"Permission denied"}`,
			want:   `query returned status 403: {"message":"Permission denied"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.EqualError(t, dsQueryFailure(tt.status, []byte(tt.body)), tt.want)
		})
	}
}

// A failed /api/ds/query call reaches the tools as the message of the query.
func TestDoDSQueryReportsQueryError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"results":{"A":{"error":"parse error at line 1, col 21: syntax error: unexpected NUMBER","errorSource":"downstream","status":400,"frames":[]}}}`))
	}))
	t.Cleanup(srv.Close)

	_, err := doDSQuery(context.Background(), srv.Client(), srv.URL, map[string]interface{}{"queries": []map[string]interface{}{{"refId": "A"}}})
	require.Error(t, err)
	assert.EqualError(t, err, "query returned status 400: parse error at line 1, col 21: syntax error: unexpected NUMBER")
}
