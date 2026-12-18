//go:build unit

package datasource

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestByUID_NotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Data source not found"}`))
	}))
	defer server.Close()

	_, err := ByUID(mockDatasourcesCtx(server), "missing")
	require.ErrorIs(t, err, ErrNotFound)
	assert.Equal(t, "datasource with UID 'missing' not found. Please check if the datasource exists and is accessible", err.Error())
}

// Only a 404 status means not found: other failures, even ones whose text
// mentions 404, go through the frontend-settings fallback.
func TestByUID_ServerErrorMentioning404IsNotNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"upstream returned 404"}`))
	}))
	defer server.Close()

	_, err := ByUID(mockDatasourcesCtx(server), "prom")
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrNotFound), "got %v", err)
}

// When the metadata API is inaccessible, the fallback's not-found also
// matches ErrNotFound.
func TestFallbackNotFoundMatchesErrNotFound(t *testing.T) {
	server := newFallbackTestServer()
	defer server.Close()
	ctx := mockDatasourcesCtx(server)

	_, err := ByUID(ctx, "nope")
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = ByName(ctx, "nope")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestResolve(t *testing.T) {
	list := `[{"uid":"prom-a","name":"A","type":"prometheus"},{"uid":"prom-b","name":"B","type":"prometheus","isDefault":true},{"uid":"loki","name":"Logs","type":"loki"}]`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources":
			_, _ = w.Write([]byte(list))
		case "/api/datasources/uid/prom-b", "/api/datasources/uid/loki":
			_, _ = w.Write([]byte(`{"uid":"` + r.URL.Path[len("/api/datasources/uid/"):] + `"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Data source not found"}`))
		}
	}))
	defer server.Close()
	ctx := mockDatasourcesCtx(server)
	isProm := func(t string) bool { return t == "prometheus" }

	ds, err := Resolve(ctx, "", "Prometheus", isProm)
	require.NoError(t, err)
	assert.Equal(t, "prom-b", ds.UID, "the default wins among several")

	ds, err = Resolve(ctx, "", "Loki", func(t string) bool { return t == "loki" })
	require.NoError(t, err)
	assert.Equal(t, "loki", ds.UID, "the only one of its type")

	_, err = Resolve(ctx, "", "Tempo", func(t string) bool { return t == "tempo" })
	assert.EqualError(t, err, "datasourceUid is required: no Tempo datasource is visible to this user")

	_, err = Resolve(ctx, "prometheus", "Prometheus", isProm)
	require.ErrorIs(t, err, ErrNotFound)
	assert.Contains(t, err.Error(), "Available Prometheus datasources: A (uid prom-a), B (uid prom-b)")

	list = `[{"uid":"prom-a","name":"A","type":"prometheus"},{"uid":"prom-c","name":"C","type":"prometheus"}]`
	_, err = Resolve(ctx, "", "Prometheus", isProm)
	assert.EqualError(t, err, "datasourceUid is required: there are 2 Prometheus datasources and none is the default. Available Prometheus datasources: A (uid prom-a), C (uid prom-c)")
}
