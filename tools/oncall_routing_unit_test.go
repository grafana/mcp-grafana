//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serveOnCallJSON writes v as a JSON response.
func serveOnCallJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	require.NoError(t, json.NewEncoder(w).Encode(v))
}

// newOnCallPublicRoutingServer starts a server that answers the IRM plugin
// settings lookup and lets the test register public OnCall API handlers on
// the returned mux. The context selects the public API path.
func newOnCallPublicRoutingServer(t *testing.T) (context.Context, *http.ServeMux) {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	mux.HandleFunc("GET /api/plugins/grafana-irm-app/settings", func(w http.ResponseWriter, r *http.Request) {
		serveOnCallJSON(t, w, map[string]any{"jsonData": map[string]string{"onCallApiUrl": server.URL}})
	})
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
		URL:    server.URL,
		APIKey: "oncall-token",
	})
	return ctx, mux
}

// newOnCallProxyRoutingServer is the same for the IRM plugin proxy path,
// which on-behalf-of tokens select. Handlers are registered under the proxy's
// base path.
func newOnCallProxyRoutingServer(t *testing.T) (context.Context, func(pattern string, h http.HandlerFunc)) {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
		URL:         server.URL,
		AccessToken: "test-access",
		IDToken:     "test-id",
	})
	handle := func(pattern string, h http.HandlerFunc) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" "+irmProxyBasePath+"/"+path, h)
	}
	return ctx, handle
}

// assertNoSecrets fails if the JSON form of v contains any of the secrets.
func assertNoSecrets(t *testing.T, v any, secrets ...string) {
	t.Helper()
	encoded, err := json.Marshal(v)
	require.NoError(t, err)
	for _, secret := range secrets {
		assert.NotContains(t, string(encoded), secret)
	}
}

// Every OnCall tool declares each action for both OnCall plugins, so the
// tools work on self-hosted Grafana with the legacy plugin as well as on
// Grafana Cloud with IRM.
func TestOnCallToolsDeclareBothPluginsActions(t *testing.T) {
	oncallTools := map[string]mcpgrafana.Tool{
		"list_oncall_schedules":         ListOnCallSchedules,
		"get_oncall_shift":              GetOnCallShift,
		"get_current_oncall_users":      GetCurrentOnCallUsers,
		"list_oncall_teams":             ListOnCallTeams,
		"list_oncall_users":             ListOnCallUsers,
		"list_alert_groups":             ListAlertGroups,
		"get_alert_group":               GetAlertGroup,
		"update_alert_group":            UpdateAlertGroup,
		"list_oncall_escalation_chains": ListOnCallEscalationChains,
		"list_oncall_integrations":      ListOnCallIntegrations,
		"list_oncall_outgoing_webhooks": ListOnCallOutgoingWebhooks,
	}
	for name, tool := range oncallTools {
		t.Run(name, func(t *testing.T) {
			perms, ok := mcpgrafana.ToolRequiredPermissions(tool.Tool)
			require.True(t, ok)
			assert.Contains(t, perms, "plugins.app:access")

			pluginActions := 0
			for _, p := range perms {
				if rest, ok := strings.CutPrefix(p, "grafana-irm-app."); ok {
					pluginActions++
					assert.Contains(t, perms, "grafana-oncall-app."+rest)
				}
				if rest, ok := strings.CutPrefix(p, "grafana-oncall-app."); ok {
					assert.Contains(t, perms, "grafana-irm-app."+rest)
				}
			}
			assert.Positive(t, pluginActions, "declares no OnCall plugin action")
		})
	}
}

// --- Public OnCall API ---

func TestListOnCallEscalationChainsPublicAPI(t *testing.T) {
	ctx, mux := newOnCallPublicRoutingServer(t)

	mux.HandleFunc("GET /api/v1/escalation_chains/{$}", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Primary", r.URL.Query().Get("name"))
		assert.Equal(t, "2", r.URL.Query().Get("page"))
		serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{
			{"id": "CH1", "name": "Primary", "team_id": "T1"},
		}})
	})
	mux.HandleFunc("GET /api/v1/escalation_chains/CH1/", func(w http.ResponseWriter, r *http.Request) {
		serveOnCallJSON(t, w, map[string]any{"id": "CH1", "name": "Primary", "team_id": "T1"})
	})
	mux.HandleFunc("GET /api/v1/escalation_policies", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "CH1", r.URL.Query().Get("escalation_chain_id"))
		switch r.URL.Query().Get("page") {
		case "1":
			serveOnCallJSON(t, w, map[string]any{
				"next": "http://oncall.example/api/v1/escalation_policies?page=2",
				"results": []map[string]any{
					{"id": "P2", "escalation_chain_id": "CH1", "position": 4, "type": "notify_persons", "important": true, "persons_to_notify": []string{"U1", "U2"}},
					// An OnCall that ignores the chain filter returns other chains' policies.
					{"id": "PX", "escalation_chain_id": "OTHER", "position": 0, "type": "wait", "duration": 60},
				},
			})
		case "2":
			serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{
				{"id": "P1", "escalation_chain_id": "CH1", "position": 0, "type": "wait", "duration": 300},
				{"id": "P3", "escalation_chain_id": "CH1", "position": 9, "type": "trigger_webhook", "action_to_trigger": "W1"},
			}})
		default:
			t.Errorf("unexpected page %q", r.URL.Query().Get("page"))
		}
	})

	list, err := listOnCallEscalationChains(ctx, ListOnCallEscalationChainsParams{Name: "Primary", Page: 2})
	require.NoError(t, err)
	assert.Equal(t, []*OnCallEscalationChain{{ID: "CH1", Name: "Primary", TeamID: "T1"}}, list)

	detail, err := listOnCallEscalationChains(ctx, ListOnCallEscalationChainsParams{ChainID: "CH1"})
	require.NoError(t, err)
	require.Len(t, detail, 1)
	assert.Equal(t, "Primary", detail[0].Name)
	// OnCall's own positions have gaps (0, 4, 9); the output counts the steps.
	assert.Equal(t, []*OnCallEscalationPolicy{
		{ID: "P1", Position: 0, Type: "wait", DurationSeconds: 300},
		{ID: "P2", Position: 1, Type: "notify_persons", Important: true, UserIDs: []string{"U1", "U2"}},
		{ID: "P3", Position: 2, Type: "trigger_webhook", WebhookID: "W1"},
	}, detail[0].Policies)
}

func TestListOnCallIntegrationsPublicAPI(t *testing.T) {
	ctx, mux := newOnCallPublicRoutingServer(t)

	// Inbound alert URL and email are credentials for sending alerts.
	integration := map[string]any{
		"id":            "INT1",
		"name":          "Grafana Alerting",
		"type":          "grafana_alerting",
		"team_id":       "T1",
		"link":          "https://oncall.example/integrations/v1/grafana_alerting/SECRETLINKTOKEN/",
		"inbound_email": "SECRETINBOUND@oncall.example",
		"default_route": map[string]any{"id": "R_DEF", "escalation_chain_id": "CH_DEF"},
		"templates":     map[string]any{"grouping_key": "SECRETTEMPLATE"},
	}
	secrets := []string{"SECRETLINKTOKEN", "SECRETINBOUND", "SECRETTEMPLATE"}

	mux.HandleFunc("GET /api/v1/integrations/{$}", func(w http.ResponseWriter, r *http.Request) {
		serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{integration}})
	})
	mux.HandleFunc("GET /api/v1/integrations/INT1/", func(w http.ResponseWriter, r *http.Request) {
		serveOnCallJSON(t, w, integration)
	})
	mux.HandleFunc("GET /api/v1/routes", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "INT1", r.URL.Query().Get("integration_id"))
		serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{
			{"id": "R_DEF", "integration_id": "INT1", "escalation_chain_id": "CH_DEF", "position": 7, "routing_regex": "", "routing_type": "regex", "is_the_last_route": true},
			{"id": "R1", "integration_id": "INT1", "escalation_chain_id": "CH1", "position": 0, "routing_regex": "severity=critical", "routing_type": "jinja2"},
		}})
	})
	mux.HandleFunc("GET /api/v1/escalation_chains/{id}/", func(w http.ResponseWriter, r *http.Request) {
		names := map[string]string{"CH1": "Critical", "CH_DEF": "Default"}
		serveOnCallJSON(t, w, map[string]any{"id": r.PathValue("id"), "name": names[r.PathValue("id")]})
	})

	list, err := listOnCallIntegrations(ctx, ListOnCallIntegrationsParams{})
	require.NoError(t, err)
	assert.Equal(t, []*OnCallIntegration{{
		ID: "INT1", Name: "Grafana Alerting", Type: "grafana_alerting", TeamID: "T1",
		DefaultRouteEscalationChainID: "CH_DEF",
	}}, list)
	assertNoSecrets(t, list, secrets...)

	detail, err := listOnCallIntegrations(ctx, ListOnCallIntegrationsParams{IntegrationID: "INT1"})
	require.NoError(t, err)
	assert.Equal(t, []*OnCallIntegration{{
		ID: "INT1", Name: "Grafana Alerting", Type: "grafana_alerting", TeamID: "T1",
		Routes: []*OnCallRoute{
			{ID: "R1", Position: 0, FilteringTerm: "severity=critical", FilteringTermType: "jinja2", EscalationChainID: "CH1", EscalationChainName: "Critical"},
			{ID: "R_DEF", Position: 1, IsDefault: true, FilteringTermType: "regex", EscalationChainID: "CH_DEF", EscalationChainName: "Default"},
		},
	}}, detail)
	assertNoSecrets(t, detail, secrets...)
}

func TestListOnCallOutgoingWebhooksPublicAPI(t *testing.T) {
	ctx, mux := newOnCallPublicRoutingServer(t)

	mux.HandleFunc("GET /api/v1/webhooks", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "chat", r.URL.Query().Get("name"))
		serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{{
			"id":                   "W1",
			"name":                 "Notify chat",
			"team":                 "T1",
			"trigger_type":         "escalation",
			"http_method":          "POST",
			"is_webhook_enabled":   true,
			"integration_filter":   []string{"INT1", "INT2"},
			"schedule_filter":      []string{"SCHED1"},
			"url":                  "https://hooks.example/SECRETURLTOKEN",
			"headers":              `{"X-Api-Key": "SECRETHEADER"}`,
			"data":                 `{"token": "SECRETBODY"}`,
			"username":             "SECRETUSER",
			"password":             "SECRETPASSWORD",
			"authorization_header": "Bearer SECRETBEARER",
			"trigger_template":     "SECRETTRIGGER",
		}}})
	})

	result, err := listOnCallOutgoingWebhooks(ctx, ListOnCallOutgoingWebhooksParams{Name: "chat"})
	require.NoError(t, err)
	assert.Equal(t, []*OnCallOutgoingWebhook{{
		ID: "W1", Name: "Notify chat", TeamID: "T1", TriggerType: "escalation", Enabled: true,
		IntegrationIDs: []string{"INT1", "INT2"}, ScheduleIDs: []string{"SCHED1"},
	}}, result)
	assertNoSecrets(t, result, "SECRETURLTOKEN", "SECRETHEADER", "SECRETBODY", "SECRETUSER", "SECRETPASSWORD", "SECRETBEARER", "SECRETTRIGGER", "hooks.example")
}

// --- IRM plugin proxy ---

func TestProxyListOnCallEscalationChains(t *testing.T) {
	ctx, handle := newOnCallProxyRoutingServer(t)

	handle("GET escalation_chains/{$}", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Prim", r.URL.Query().Get("search"))
		serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{
			{"id": "CH1", "name": "Primary", "team": "T1", "number_of_routes": 3},
			{"id": "CH2", "name": "Secondary", "team": nil},
		}})
	})
	handle("GET escalation_chains/CH1/", func(w http.ResponseWriter, r *http.Request) {
		serveOnCallJSON(t, w, map[string]any{"id": "CH1", "name": "Primary", "team": "T1"})
	})
	handle("GET escalation_policies/{$}", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "CH1", r.URL.Query().Get("escalation_chain"))
		serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{
			{"id": "P1", "step": 0, "wait_delay": "300.0", "important": false},
			// The internal API reports an important step as the plain step plus important.
			{"id": "P2", "step": 13, "important": true, "notify_to_users_queue": []string{"U1"}},
			{"id": "P3", "step": 6, "important": false, "notify_schedule": "S1"},
			{"id": "P4", "step": 16, "custom_webhook": "W1"},
			{"id": "P5", "step": 12, "from_time": "09:00:00", "to_time": "17:00:00"},
			{"id": "P6", "step": 99},
		}})
	})

	list, err := proxyListEscalationChains(ctx, ListOnCallEscalationChainsParams{Name: "Prim"})
	require.NoError(t, err)
	assert.Equal(t, []*OnCallEscalationChain{
		{ID: "CH1", Name: "Primary", TeamID: "T1"},
		{ID: "CH2", Name: "Secondary"},
	}, list)

	detail, err := proxyListEscalationChains(ctx, ListOnCallEscalationChainsParams{ChainID: "CH1"})
	require.NoError(t, err)
	require.Len(t, detail, 1)
	assert.Equal(t, []*OnCallEscalationPolicy{
		{ID: "P1", Position: 0, Type: "wait", DurationSeconds: 300},
		{ID: "P2", Position: 1, Type: "notify_persons", Important: true, UserIDs: []string{"U1"}},
		{ID: "P3", Position: 2, Type: "notify_on_call_from_schedule", ScheduleID: "S1"},
		{ID: "P4", Position: 3, Type: "trigger_webhook", WebhookID: "W1"},
		{ID: "P5", Position: 4, Type: "notify_if_time_from_to", NotifyIfTimeFrom: "09:00:00", NotifyIfTimeTo: "17:00:00"},
		{ID: "P6", Position: 5, Type: "step_99"},
	}, detail[0].Policies)
}

func TestProxyListOnCallIntegrations(t *testing.T) {
	ctx, handle := newOnCallProxyRoutingServer(t)

	// integration_url carries the inbound alert token; inbound_email is an ingress address.
	integration := map[string]any{
		"id":                     "INT1",
		"verbal_name":            "Grafana Alerting",
		"integration":            "grafana_alerting",
		"team":                   nil,
		"default_channel_filter": "R_DEF",
		"integration_url":        "https://oncall.example/integrations/v1/grafana_alerting/SECRETLINKTOKEN/",
		"inbound_email":          "SECRETINBOUND@oncall.example",
	}
	secrets := []string{"SECRETLINKTOKEN", "SECRETINBOUND"}

	handle("GET alert_receive_channels/{$}", func(w http.ResponseWriter, r *http.Request) {
		serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{integration}})
	})
	handle("GET alert_receive_channels/INT1/", func(w http.ResponseWriter, r *http.Request) {
		serveOnCallJSON(t, w, integration)
	})
	handle("GET channel_filters/{$}", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, []string{"INT1"}, r.URL.Query()["alert_receive_channel"])
		// The default route is listed first here: it must still come last.
		serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{
			{"id": "R_DEF", "alert_receive_channel": "INT1", "escalation_chain": "CH_DEF", "filtering_term": nil, "filtering_term_type": 0, "is_default": true},
			{"id": "R1", "alert_receive_channel": "INT1", "escalation_chain": "CH1", "filtering_term": "severity=critical", "filtering_term_type": 1, "is_default": false},
			{"id": "R2", "alert_receive_channel": "INT1", "escalation_chain": "CH1", "filtering_term": nil, "filtering_term_type": 2, "is_default": false,
				"filtering_labels": []map[string]any{{"key": map[string]any{"id": "K1", "name": "env"}, "value": map[string]any{"id": "V1", "name": "prod"}}}},
		}})
	})
	handle("GET escalation_chains/{id}/", func(w http.ResponseWriter, r *http.Request) {
		names := map[string]string{"CH1": "Critical", "CH_DEF": "Default"}
		serveOnCallJSON(t, w, map[string]any{"id": r.PathValue("id"), "name": names[r.PathValue("id")]})
	})

	list, err := proxyListIntegrations(ctx, ListOnCallIntegrationsParams{})
	require.NoError(t, err)
	assert.Equal(t, []*OnCallIntegration{{
		ID: "INT1", Name: "Grafana Alerting", Type: "grafana_alerting",
		DefaultRouteEscalationChainID: "CH_DEF",
	}}, list)
	assertNoSecrets(t, list, secrets...)

	detail, err := proxyListIntegrations(ctx, ListOnCallIntegrationsParams{IntegrationID: "INT1"})
	require.NoError(t, err)
	assert.Equal(t, []*OnCallIntegration{{
		ID: "INT1", Name: "Grafana Alerting", Type: "grafana_alerting",
		Routes: []*OnCallRoute{
			{ID: "R1", Position: 0, FilteringTerm: "severity=critical", FilteringTermType: "jinja2", EscalationChainID: "CH1", EscalationChainName: "Critical"},
			{ID: "R2", Position: 1, FilteringTermType: "labels", FilteringLabels: []string{"env:prod"}, EscalationChainID: "CH1", EscalationChainName: "Critical"},
			{ID: "R_DEF", Position: 2, IsDefault: true, FilteringTermType: "regex", EscalationChainID: "CH_DEF", EscalationChainName: "Default"},
		},
	}}, detail)
	assertNoSecrets(t, detail, secrets...)
}

func TestProxyListOnCallOutgoingWebhooks(t *testing.T) {
	ctx, handle := newOnCallProxyRoutingServer(t)

	handle("GET webhooks/{$}", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "chat", r.URL.Query().Get("search"))
		serveOnCallJSON(t, w, map[string]any{"results": []map[string]any{{
			"id":                   "W1",
			"name":                 "Notify chat",
			"team":                 "T1",
			"trigger_type":         "0",
			"trigger_type_name":    "Manual or escalation step",
			"is_webhook_enabled":   true,
			"integration_filter":   []string{"INT1"},
			"http_method":          "POST",
			"url":                  "https://hooks.example/SECRETURLTOKEN",
			"headers":              `{"X-Api-Key": "SECRETHEADER"}`,
			"data":                 `{"token": "SECRETBODY"}`,
			"username":             "SECRETUSER",
			"password":             "SECRETPASSWORD",
			"authorization_header": "Bearer SECRETBEARER",
			"trigger_template":     "SECRETTRIGGER",
			"last_response_log":    map[string]any{"content": "SECRETRESPONSE"},
		}}})
	})

	result, err := proxyListOutgoingWebhooks(ctx, ListOnCallOutgoingWebhooksParams{Name: "chat"})
	require.NoError(t, err)
	assert.Equal(t, []*OnCallOutgoingWebhook{{
		ID: "W1", Name: "Notify chat", TeamID: "T1", TriggerType: "escalation", Enabled: true,
		IntegrationIDs: []string{"INT1"},
	}}, result)
	assertNoSecrets(t, result, "SECRETURLTOKEN", "SECRETHEADER", "SECRETBODY", "SECRETUSER", "SECRETPASSWORD", "SECRETBEARER", "SECRETTRIGGER", "SECRETRESPONSE", "hooks.example")
}
