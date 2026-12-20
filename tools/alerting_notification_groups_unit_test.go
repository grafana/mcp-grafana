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

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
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
	filters := AlertGroupFilterParams{
		Active:      boolPtr(true),
		Silenced:    boolPtr(false),
		Inhibited:   boolPtr(false),
		Filter:      []string{"severity=critical"},
		Receiver:    "slack-ops",
		GroupLimit:  10,
		LimitAlerts: 5,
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

func TestListNotificationGroups(t *testing.T) {
	groupWithAlerts := func(alertCount int) *models.AlertGroup {
		alerts := make([]*models.GettableAlert, alertCount)
		for i := range alerts {
			alerts[i] = &models.GettableAlert{}
		}
		return &models.AlertGroup{Labels: models.LabelSet{"alertname": "HighCPU"}, Alerts: alerts}
	}
	groups := func(n int) []*models.AlertGroup {
		out := make([]*models.AlertGroup, n)
		for i := range out {
			out[i] = groupWithAlerts(1)
		}
		return out
	}

	t.Run("group_limit truncates and marks the result", func(t *testing.T) {
		result := listNotificationGroups(groups(3), 2, 0)
		require.Len(t, result.Groups, 2)
		require.True(t, result.Truncated)
		require.Nil(t, result.Groups[0].Alerts, "limit_alerts 0 omits alerts")
	})

	t.Run("limit_alerts truncates each group", func(t *testing.T) {
		result := listNotificationGroups([]*models.AlertGroup{groupWithAlerts(3)}, 10, 2)
		require.Len(t, result.Groups, 1)
		require.Len(t, result.Groups[0].Alerts, 2)
		require.True(t, result.Truncated)
	})

	t.Run("omitting alerts is not truncation", func(t *testing.T) {
		result := listNotificationGroups([]*models.AlertGroup{groupWithAlerts(3)}, 10, 0)
		require.Nil(t, result.Groups[0].Alerts)
		require.False(t, result.Truncated)
	})

	t.Run("under the limits is not truncated", func(t *testing.T) {
		result := listNotificationGroups(groups(2), 10, 5)
		require.Len(t, result.Groups, 2)
		require.Len(t, result.Groups[0].Alerts, 1)
		require.False(t, result.Truncated)
	})

	t.Run("zero group_limit falls back to the default", func(t *testing.T) {
		result := listNotificationGroups(groups(DefaultListNotificationGroupsLimit+1), 0, 0)
		require.Len(t, result.Groups, DefaultListNotificationGroupsLimit)
		require.True(t, result.Truncated)
	})
}

// TestManageSilencesRead_ListNotificationGroupsSendsFilters covers the dispatch
// path from the read handler through to the filters sent to the API and the
// limits applied to the result.
func TestManageSilencesRead_ListNotificationGroupsSendsFilters(t *testing.T) {
	var gotQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/alertmanager/grafana/api/v2/alerts/groups", r.URL.Path)
		gotQuery = r.URL.Query()

		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`[{
			"labels": {"alertname": "HighCPU"},
			"receiver": {"name": "slack-ops"},
			"alerts": [
				{"labels": {"instance": "a"}, "annotations": {}, "status": {"state": "active"}},
				{"labels": {"instance": "b"}, "annotations": {}, "status": {"state": "active"}}
			]
		}]`))
		require.NoError(t, err)
	}))
	t.Cleanup(server.Close)

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: server.URL})
	result, err := manageSilencesRead(ctx, ManageSilencesReadParams{
		Operation: "list_notification_groups",
		AlertGroupFilterParams: AlertGroupFilterParams{
			Active:      boolPtr(true),
			Silenced:    boolPtr(false),
			Inhibited:   boolPtr(false),
			Filter:      []string{"severity=critical"},
			Receiver:    "slack-ops",
			GroupLimit:  10,
			LimitAlerts: 1,
		},
	})
	require.NoError(t, err)

	require.Equal(t, "true", gotQuery.Get("active"))
	require.Equal(t, "false", gotQuery.Get("silenced"))
	require.Equal(t, "false", gotQuery.Get("inhibited"))
	require.Equal(t, []string{"severity=critical"}, gotQuery["filter"])
	require.Equal(t, "slack-ops", gotQuery.Get("receiver"))

	groups, ok := result.(*NotificationGroupsResult)
	require.True(t, ok, "unexpected result type %T", result)
	require.Len(t, groups.Groups, 1)
	require.Len(t, groups.Groups[0].Alerts, 1)
	require.True(t, groups.Truncated)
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
		"operation", "datasource_uid", "active", "silenced", "inhibited", "filter", "receiver",
		"group_limit", "limit_alerts", "silence_id", "rule_uid", "matchers",
	} {
		require.Contains(t, schema.Properties, name)
	}

	var operation struct {
		Enum []string `json:"enum"`
	}
	require.NoError(t, json.Unmarshal(schema.Properties["operation"], &operation))
	require.Contains(t, operation.Enum, "list_notification_groups")

	// group_limit applies only to list_notification_groups, so the schema must
	// not advertise a default: a client that filled it in would send a non-zero
	// value to 'list' or 'get', which reject it.
	var groupLimit map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(schema.Properties["group_limit"], &groupLimit))
	require.NotContains(t, groupLimit, "default")
}
