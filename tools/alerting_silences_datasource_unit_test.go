package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

func TestSilenceDatasourceUIDValidation(t *testing.T) {
	t.Run("read rejects an invalid datasource_uid", func(t *testing.T) {
		err := (ManageSilencesReadParams{
			Operation:     "list",
			DatasourceUID: strPtr("bad/uid"),
		}).validate()
		require.ErrorContains(t, err, "datasource_uid")
	})

	t.Run("write rejects an invalid datasource_uid", func(t *testing.T) {
		err := (ManageSilencesParams{
			Operation:     "delete",
			SilenceID:     strPtr("sil-1"),
			DatasourceUID: strPtr("bad uid"),
		}).validate()
		require.ErrorContains(t, err, "datasource_uid")
	})

	for _, uid := range []*string{nil, strPtr(""), strPtr("grafana"), strPtr("external-am"), strPtr("am_01")} {
		t.Run("valid datasource_uid", func(t *testing.T) {
			require.NoError(t, (ManageSilencesReadParams{Operation: "list", DatasourceUID: uid}).validate())
			require.NoError(t, (ManageSilencesParams{Operation: "delete", SilenceID: strPtr("sil-1"), DatasourceUID: uid}).validate())
		})
	}
}

func TestManageSilencesDatasourceRouting(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/alertmanager/external-am/api/v2/silences" ||
			r.URL.Path == "/api/alertmanager/grafana/api/v2/silences"):
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/alertmanager/external-am/api/v2/alerts/groups":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/alertmanager/external-am/api/v2/silence/sil-1":
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/alertmanager/external-am/api/v2/silences":
			_, _ = w.Write([]byte(`{"silenceID":"new-id"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/alertmanager/external-am/api/v2/silence/sil-1":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: server.URL})
	externalUID := "external-am"

	_, err := manageSilencesRead(ctx, ManageSilencesReadParams{
		Operation:     "list_notification_groups",
		DatasourceUID: &externalUID,
	})
	require.NoError(t, err)

	_, err = manageSilencesRead(ctx, ManageSilencesReadParams{
		Operation:     "list",
		DatasourceUID: &externalUID,
	})
	require.NoError(t, err)

	_, err = manageSilencesRead(ctx, ManageSilencesReadParams{
		Operation:     "get",
		SilenceID:     strPtr("sil-1"),
		DatasourceUID: &externalUID,
	})
	require.NoError(t, err)

	startsAt := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	endsAt := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	comment := "maintenance"
	_, err = manageSilencesWrite(ctx, ManageSilencesParams{
		Operation:     "create",
		DatasourceUID: &externalUID,
		Matchers:      []SilenceMatcherParam{{Name: "severity", Value: "critical"}},
		StartsAt:      &startsAt,
		EndsAt:        &endsAt,
		Comment:       &comment,
	})
	require.NoError(t, err)

	_, err = manageSilencesWrite(ctx, ManageSilencesParams{
		Operation:     "delete",
		SilenceID:     strPtr("sil-1"),
		DatasourceUID: &externalUID,
	})
	require.NoError(t, err)

	// Omitting the UID or passing "grafana" keeps using the built-in Alertmanager.
	_, err = manageSilencesRead(ctx, ManageSilencesReadParams{Operation: "list"})
	require.NoError(t, err)
	grafanaUID := "grafana"
	_, err = manageSilencesRead(ctx, ManageSilencesReadParams{Operation: "list", DatasourceUID: &grafanaUID})
	require.NoError(t, err)

	require.Equal(t, []string{
		"GET /api/alertmanager/external-am/api/v2/alerts/groups",
		"GET /api/alertmanager/external-am/api/v2/silences",
		"GET /api/alertmanager/external-am/api/v2/silence/sil-1",
		"POST /api/alertmanager/external-am/api/v2/silences",
		"DELETE /api/alertmanager/external-am/api/v2/silence/sil-1",
		"GET /api/alertmanager/grafana/api/v2/silences",
		"GET /api/alertmanager/grafana/api/v2/silences",
	}, requests)
}
