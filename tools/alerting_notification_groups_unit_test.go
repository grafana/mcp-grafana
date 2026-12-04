package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/prometheus/alertmanager/api/v2/models"
	"github.com/stretchr/testify/require"
)

// newTestAlertingClient returns an alerting client pointed at serverURL.
func newTestAlertingClient(t *testing.T, serverURL string) *alertingClient {
	t.Helper()
	u, err := url.Parse(serverURL)
	require.NoError(t, err)
	return &alertingClient{baseURL: u, httpClient: &http.Client{}}
}

func TestGetAlertGroupsOpts_queryValues(t *testing.T) {
	tests := []struct {
		name     string
		opts     GetAlertGroupsOpts
		expected url.Values
	}{
		{
			name:     "empty opts produces empty values",
			opts:     GetAlertGroupsOpts{},
			expected: url.Values{},
		},
		{
			name: "active only excludes the other states",
			opts: GetAlertGroupsOpts{
				Active:    boolPtr(true),
				Silenced:  boolPtr(false),
				Inhibited: boolPtr(false),
			},
			expected: url.Values{
				"active":    {"true"},
				"silenced":  {"false"},
				"inhibited": {"false"},
			},
		},
		{
			name: "nil bools are omitted so the API defaults apply",
			opts: GetAlertGroupsOpts{
				Filter:   []string{"severity=critical"},
				Receiver: "team-slack",
			},
			expected: url.Values{
				"filter":   {"severity=critical"},
				"receiver": {"team-slack"},
			},
		},
		{
			name: "all fields populated",
			opts: GetAlertGroupsOpts{
				Active:    boolPtr(true),
				Silenced:  boolPtr(true),
				Inhibited: boolPtr(false),
				Filter:    []string{"severity=critical", "grafana_folder=Platform"},
				Receiver:  "team-slack",
			},
			expected: url.Values{
				"active":    {"true"},
				"silenced":  {"true"},
				"inhibited": {"false"},
				"filter":    {"severity=critical", "grafana_folder=Platform"},
				"receiver":  {"team-slack"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, tc.opts.queryValues())
		})
	}
}

func TestAlertGroupFilterParams_toGetAlertGroupsOpts(t *testing.T) {
	filters := alertGroupFilterParams{
		Active:    boolPtr(true),
		Silenced:  boolPtr(false),
		Inhibited: boolPtr(false),
		Filter:    []string{"severity=critical"},
		Receiver:  "slack-ops",
	}

	require.Equal(t, &GetAlertGroupsOpts{
		Active:    boolPtr(true),
		Silenced:  boolPtr(false),
		Inhibited: boolPtr(false),
		Filter:    []string{"severity=critical"},
		Receiver:  "slack-ops",
	}, filters.toGetAlertGroupsOpts())
}

func TestAlertingClient_GetAlertGroups(t *testing.T) {
	mockAlertGroup := &models.AlertGroup{
		Labels:   models.LabelSet{"alertname": "HighCPU", "grafana_folder": "Production"},
		Receiver: &models.ReceiverReference{Name: strPtr("slack-ops")},
		Alerts: []*models.GettableAlert{
			{
				Alert: models.Alert{
					Labels: models.LabelSet{"instance": "server-1"},
				},
				Annotations: models.LabelSet{
					"summary": "CPU usage high",
				},
				Status: &models.AlertStatus{State: strPtr("active")},
			},
		},
	}

	t.Run("success without opts", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "/api/alertmanager/grafana/api/v2/alerts/groups", r.URL.Path)
			require.Empty(t, r.URL.RawQuery)

			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte(`[{
				"labels": {"alertname": "HighCPU", "grafana_folder": "Production"},
				"receiver": {"name": "slack-ops"},
				"alerts": [{
					"labels": {"instance": "server-1"},
					"annotations": {"summary": "CPU usage high"},
					"status": {"state": "active"}
				}]
			}]`))
			require.NoError(t, err)
		}))
		t.Cleanup(server.Close)

		c := newTestAlertingClient(t, server.URL)
		groups, err := c.GetAlertGroups(context.Background(), nil)
		require.NoError(t, err)
		require.Len(t, groups, 1)
		require.Equal(t, mockAlertGroup.Labels, groups[0].Labels)
		require.Equal(t, "slack-ops", *groups[0].Receiver.Name)
		require.Len(t, groups[0].Alerts, 1)
		require.Equal(t, "active", *groups[0].Alerts[0].Status.State)
	})

	t.Run("sends every filter", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "true", r.URL.Query().Get("active"))
			require.Equal(t, "false", r.URL.Query().Get("silenced"))
			require.Equal(t, "false", r.URL.Query().Get("inhibited"))
			require.Equal(t, []string{"severity=critical"}, r.URL.Query()["filter"])
			require.Equal(t, "slack-ops", r.URL.Query().Get("receiver"))

			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte(`[]`))
			require.NoError(t, err)
		}))
		t.Cleanup(server.Close)

		c := newTestAlertingClient(t, server.URL)
		groups, err := c.GetAlertGroups(context.Background(), &GetAlertGroupsOpts{
			Active:    boolPtr(true),
			Silenced:  boolPtr(false),
			Inhibited: boolPtr(false),
			Filter:    []string{"severity=critical"},
			Receiver:  "slack-ops",
		})
		require.NoError(t, err)
		require.Empty(t, groups)
	})

	t.Run("non-2xx response is an error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "nope", http.StatusForbidden)
		}))
		t.Cleanup(server.Close)

		c := newTestAlertingClient(t, server.URL)
		_, err := c.GetAlertGroups(context.Background(), nil)
		require.ErrorContains(t, err, "status code 403")
	})
}

// TestAlertSilencesReadToolSchemaExposesNotificationGroupFilters guards the
// embedded filter struct: if its fields stopped being flattened into the tool
// schema, the operation would accept no filters at all.
func TestAlertSilencesReadToolSchemaExposesNotificationGroupFilters(t *testing.T) {
	raw, err := json.Marshal(AlertSilencesRead.Tool.InputSchema)
	require.NoError(t, err)

	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(raw, &schema))
	for _, name := range []string{
		"operation", "active", "silenced", "inhibited", "filter", "receiver",
		"silence_id", "rule_uid", "matchers",
	} {
		require.Contains(t, schema.Properties, name)
	}

	var operation struct {
		Enum []string `json:"enum"`
	}
	require.NoError(t, json.Unmarshal(schema.Properties["operation"], &operation))
	require.Contains(t, operation.Enum, "list_notification_groups")
}
