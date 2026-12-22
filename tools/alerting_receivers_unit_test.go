package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/grafana/grafana-openapi-client-go/client"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// receiversServer serves an empty provisioning contact point list, the
// receivers API discovery document and the given receivers.
func receiversServer(t *testing.T, receivers []map[string]any, served bool) (*httptest.Server, *[]string) {
	t.Helper()
	var paths []string
	isolateFrontendSettings(t)
	server := httptest.NewServer(withFrontendSettings("stacks-1", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/provisioning/contact-points":
			_, _ = w.Write([]byte(`[]`))
		case "/apis/" + receiversAPIGroup:
			if !served {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"versions":[{"version":"v0alpha1"},{"version":"v1beta1"}]}`))
		case "/apis/" + receiversAPIGroup + "/v1beta1/namespaces/stacks-1/receivers":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": receivers, "metadata": map[string]any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server, &paths
}

// receiversContext wires the Grafana client, and optionally the Kubernetes
// client, to server.
func receiversContext(t *testing.T, server *httptest.Server, withK8s bool) context.Context {
	t.Helper()
	u, err := url.Parse(server.URL)
	require.NoError(t, err)
	cfg := client.DefaultTransportConfig()
	cfg.Host = u.Host
	cfg.Schemes = []string{"http"}
	ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: server.URL})
	ctx = mcpgrafana.WithGrafanaClient(ctx, &mcpgrafana.GrafanaClient{GrafanaHTTPAPI: client.NewHTTPClientWithConfig(nil, cfg)})
	if withK8s {
		ctx = mcpgrafana.WithKubernetesClient(ctx, &mcpgrafana.KubernetesClient{BaseURL: server.URL, HTTPClient: server.Client()})
	}
	return ctx
}

func TestGetContactPoint_FallsBackToReceiversAPI(t *testing.T) {
	receivers := []map[string]any{
		{"metadata": map[string]any{"name": "other-uid"}, "spec": map[string]any{"title": "other", "integrations": []any{}}},
		{"metadata": map[string]any{"name": "ZW1wdHk"}, "spec": map[string]any{"title": "empty", "integrations": []any{}}},
		{"metadata": map[string]any{"name": "imported-uid"}, "spec": map[string]any{"title": "pager", "integrations": []any{
			map[string]any{"uid": "i1", "type": "webhook", "version": "v0mimir1", "settings": map[string]any{"url": "https://example.com"}, "secureFields": map[string]any{"password": true}},
		}}},
	}

	for _, tc := range []struct {
		title, uid, note string
		integrations     int
	}{
		{"empty", "ZW1wdHk", "has no integrations", 0},
		{"pager", "imported-uid", "imported from a Mimir or Alertmanager configuration", 1},
	} {
		t.Run(tc.title, func(t *testing.T) {
			server, _ := receiversServer(t, receivers, true)
			ctx := receiversContext(t, server, true)

			result, err := manageRouting(ctx, ManageRoutingParams{Operation: "get_contact_point", ContactPointTitle: strPtr(tc.title)})
			require.NoError(t, err)
			detail, ok := result.(*receiverDetail)
			require.True(t, ok, "got %T", result)
			require.Equal(t, tc.title, detail.Name)
			require.Equal(t, tc.uid, detail.UID)
			require.Len(t, detail.Integrations, tc.integrations)
			require.Contains(t, detail.Note, tc.note)
			if tc.integrations > 0 {
				require.Equal(t, "v0mimir1", detail.Integrations[0].Version)
				require.Equal(t, []string{"password"}, detail.Integrations[0].SecureFields)
			}
		})
	}
}

func TestGetContactPoint_NotFoundAnywhere(t *testing.T) {
	server, _ := receiversServer(t, nil, true)
	ctx := receiversContext(t, server, true)

	_, err := manageRouting(ctx, ManageRoutingParams{Operation: "get_contact_point", ContactPointTitle: strPtr("missing")})
	require.EqualError(t, err, `contact point "missing" not found`)
}

func TestGetContactPoint_ReceiversAPINotServed(t *testing.T) {
	server, paths := receiversServer(t, nil, false)
	ctx := receiversContext(t, server, true)

	_, err := manageRouting(ctx, ManageRoutingParams{Operation: "get_contact_point", ContactPointTitle: strPtr("empty")})
	require.EqualError(t, err, `contact point "empty" not found`)
	require.NotContains(t, *paths, "/apis/"+receiversAPIGroup+"/v1beta1/namespaces/stacks-1/receivers")
}

func TestGetContactPoint_NoKubernetesClient(t *testing.T) {
	server, _ := receiversServer(t, nil, true)
	ctx := receiversContext(t, server, false)

	_, err := manageRouting(ctx, ManageRoutingParams{Operation: "get_contact_point", ContactPointTitle: strPtr("empty")})
	require.EqualError(t, err, `contact point "empty" not found`)
}

func TestPreferredReceiversVersion(t *testing.T) {
	require.Equal(t, "v1beta1", preferredReceiversVersion([]string{"v0alpha1", "v1beta1"}))
	require.Equal(t, "v0alpha1", preferredReceiversVersion([]string{"v0alpha1"}))
	require.Equal(t, "v2", preferredReceiversVersion([]string{"v2"}))
	require.Empty(t, preferredReceiversVersion([]string{}))
}

// contactPointsServer serves the given provisioning entries and receivers.
// A non-zero receiversStatus makes the receivers list fail with that status.
func contactPointsServer(t *testing.T, provisioning []map[string]any, receivers []map[string]any, receiversStatus int) *httptest.Server {
	t.Helper()
	isolateFrontendSettings(t)
	server := httptest.NewServer(withFrontendSettings("stacks-1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/provisioning/contact-points":
			_ = json.NewEncoder(w).Encode(provisioning)
		case "/apis/" + receiversAPIGroup:
			_, _ = w.Write([]byte(`{"versions":[{"version":"v1beta1"}]}`))
		case "/apis/" + receiversAPIGroup + "/v1beta1/namespaces/stacks-1/receivers":
			if receiversStatus != 0 {
				w.WriteHeader(receiversStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": receivers, "metadata": map[string]any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func receiver(uid, title string, integrations ...map[string]any) map[string]any {
	list := make([]any, 0, len(integrations))
	for _, in := range integrations {
		list = append(list, in)
	}
	return map[string]any{"metadata": map[string]any{"name": uid}, "spec": map[string]any{"title": title, "integrations": list}}
}

func integration(uid, typ, version string) map[string]any {
	return map[string]any{"uid": uid, "type": typ, "version": version, "settings": map[string]any{}}
}

func listContactPointsFor(t *testing.T, ctx context.Context, name *string, limit int) []contactPointSummary {
	t.Helper()
	out, err := manageRouting(ctx, ManageRoutingParams{Operation: "get_contact_points", Name: name, Limit: limit})
	require.NoError(t, err)
	return out.([]contactPointSummary)
}

func entryUIDs(list []contactPointSummary) []string {
	uids := make([]string, 0, len(list))
	for _, cp := range list {
		uids = append(uids, cp.Name+"/"+cp.UID)
	}
	return uids
}

func TestListContactPoints_AddsReceiversProvisioningOmits(t *testing.T) {
	provisioning := []map[string]any{
		{"uid": "e1", "name": "email", "type": "email", "settings": map[string]any{}},
		{"uid": "m1", "name": "mixed", "type": "slack", "settings": map[string]any{}},
	}
	receivers := []map[string]any{
		receiver("email-uid", "email", integration("e1", "email", "v1")),
		receiver("empty-uid", "empty"),
		receiver("pager-uid", "pager", integration("p1", "webhook", "v0mimir1")),
		receiver("mixed-uid", "mixed", integration("m1", "slack", "v1"), integration("m2", "webhook", "v0mimir1")),
	}
	server := contactPointsServer(t, provisioning, receivers, 0)

	list := listContactPointsFor(t, receiversContext(t, server, true), nil, 0)
	require.Equal(t, []string{"email/e1", "mixed/m1", "mixed/m2", "empty/empty-uid", "pager/p1"}, entryUIDs(list))
	require.Nil(t, list[3].Type)
	require.Equal(t, "webhook", *list[4].Type)
}

func TestListContactPoints_NameFilterAppliesToReceivers(t *testing.T) {
	receivers := []map[string]any{
		receiver("empty-uid", "empty"),
		receiver("pager-uid", "pager", integration("p1", "webhook", "v0mimir1")),
	}
	server := contactPointsServer(t, []map[string]any{}, receivers, 0)

	name := "pager"
	list := listContactPointsFor(t, receiversContext(t, server, true), &name, 0)
	require.Equal(t, []string{"pager/p1"}, entryUIDs(list))
}

func TestListContactPoints_ReceiversAPIErrorKeepsProvisioningList(t *testing.T) {
	provisioning := []map[string]any{{"uid": "e1", "name": "email", "type": "email", "settings": map[string]any{}}}
	server := contactPointsServer(t, provisioning, nil, http.StatusForbidden)

	list := listContactPointsFor(t, receiversContext(t, server, true), nil, 0)
	require.Equal(t, []string{"email/e1"}, entryUIDs(list))
}

func TestListContactPoints_LimitCountsContactPoints(t *testing.T) {
	var provisioning []map[string]any
	for cp := 0; cp < 34; cp++ {
		for i := 0; i < 3; i++ {
			provisioning = append(provisioning, map[string]any{"uid": fmt.Sprintf("cp%02d-%d", cp, i), "name": fmt.Sprintf("cp%02d", cp), "type": "webhook", "settings": map[string]any{}})
		}
	}
	server := contactPointsServer(t, provisioning, nil, 0)
	ctx := receiversContext(t, server, false)

	require.Len(t, listContactPointsFor(t, ctx, nil, 0), 102, "the default limit of 100 counts contact points, so all 34 are kept whole")

	list := listContactPointsFor(t, ctx, nil, 2)
	require.Len(t, listContactPointsFor(t, ctx, nil, 1<<30), 102, "a huge limit must not pre-allocate by limit")
	require.Equal(t, []string{"cp00/cp00-0", "cp00/cp00-1", "cp00/cp00-2", "cp01/cp01-0", "cp01/cp01-1", "cp01/cp01-2"}, entryUIDs(list))
}

func TestListContactPoints_LimitTagParses(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeOf(ListContactPointsParams{}), reflect.TypeOf(ManageRoutingParams{})} {
		field, ok := typ.FieldByName("Limit")
		require.True(t, ok)
		require.Equal(t, "limit,omitempty", field.Tag.Get("json"), typ.Name())
		require.Contains(t, field.Tag.Get("jsonschema"), `contact points to return\, each`, typ.Name())
	}
}
