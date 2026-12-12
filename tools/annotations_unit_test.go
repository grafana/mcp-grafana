//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"

	"github.com/grafana/grafana-openapi-client-go/client"
	"github.com/grafana/grafana-openapi-client-go/models"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mockCtxWithClient(server *httptest.Server) context.Context {
	u, _ := url.Parse(server.URL)
	cfg := client.DefaultTransportConfig()
	cfg.Host = u.Host
	cfg.Schemes = []string{"http"}
	cfg.APIKey = "test"

	c := client.NewHTTPClientWithConfig(nil, cfg)
	return mcpgrafana.WithGrafanaClient(context.Background(), &mcpgrafana.GrafanaClient{GrafanaHTTPAPI: c})
}

func TestGetAnnotations_UsesCorrectQueryParams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/annotations", r.URL.Path)

		q := r.URL.Query()
		assert.Equal(t, "50", q.Get("limit"))
		assert.Equal(t, "dash-1", q.Get("dashboardUID"))
		assert.Equal(t, "true", q.Get("matchAny"))
		assert.Equal(t, "tagA", q["tags"][0])
		assert.Equal(t, "tagB", q["tags"][1])

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode([]interface{}{})
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)
	limit := int64(50)
	uid := "dash-1"
	matchAny := true

	_, err := getAnnotations(ctx, GetAnnotationsInput{
		Limit:        &limit,
		DashboardUID: &uid,
		MatchAny:     &matchAny,
		Tags:         []string{"tagA", "tagB"},
	})
	require.NoError(t, err)
}

func TestGetAnnotations_PropagatesError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`oops`))
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := getAnnotations(ctx, GetAnnotationsInput{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get annotations:")
}

func TestCreateAnnotation_GraphiteFormat_Minimal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/annotations/graphite", r.URL.Path)
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "Bearer test", r.Header.Get("Authorization"))

		var body models.PostGraphiteAnnotationsCmd
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, "deploy", body.What)
		assert.Equal(t, int64(1710000000), body.When, "graphite endpoint takes epoch seconds")
		assert.Nil(t, body.Tags)
		assert.Empty(t, body.Data)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"message":"annotation created"}`))
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := createAnnotation(ctx, CreateAnnotationInput{
		Format: "graphite",
		What:   "deploy",
		When:   1710000000000,
	})
	require.NoError(t, err)
}

func TestCreateAnnotation_GraphiteFormat_WithTagsAndData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/annotations/graphite", r.URL.Path)
		assert.Equal(t, "POST", r.Method)

		var body map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))

		assert.Equal(t, "incident", body["what"])
		assert.Equal(t, float64(1720000000), body["when"])
		assert.ElementsMatch(t, []interface{}{"sev1", "network"}, body["tags"].([]interface{}))
		assert.Equal(t, "context", body["data"])

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"message":"ok"}`))
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := createAnnotation(ctx, CreateAnnotationInput{
		Format:       "graphite",
		What:         "incident",
		When:         1720000000000,
		Tags:         []string{"sev1", "network"},
		GraphiteData: "context",
	})
	require.NoError(t, err)
}

func TestCreateAnnotation_SendsCorrectBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/annotations", r.URL.Path)
		assert.Equal(t, "POST", r.Method)

		var body models.PostAnnotationsCmd
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))

		assert.Equal(t, int64(7), body.PanelID)
		assert.Equal(t, "hello", *body.Text)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id": 1}`))
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := createAnnotation(ctx, CreateAnnotationInput{
		PanelID: 7,
		Text:    "hello",
	})
	require.NoError(t, err)
}

func TestCreateAnnotation_ErrorWrapped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := createAnnotation(ctx, CreateAnnotationInput{Text: "t"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create annotation:")
}

func TestCreateAnnotation_GraphiteFormat_HTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`internal error`))
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := createAnnotation(ctx, CreateAnnotationInput{
		Format: "graphite",
		What:   "bad",
		When:   1700000000000,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create graphite annotation")
}

func TestCreateAnnotation_MissingText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("should not make any HTTP request")
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := createAnnotation(ctx, CreateAnnotationInput{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "'text' is required")
}

func TestCreateAnnotation_GraphiteFormat_MissingWhat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("should not make any HTTP request")
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := createAnnotation(ctx, CreateAnnotationInput{
		Format: "graphite",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "'what' is required")
}

func TestUpdateAnnotation_UsesPatchMethod(t *testing.T) {
	text := "hello"
	time := int64(111)
	timeEnd := int64(222)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/annotations/"+strconv.Itoa(55), r.URL.Path)
		assert.Equal(t, "PATCH", r.Method)

		var body models.PatchAnnotationsCmd
		_ = json.NewDecoder(r.Body).Decode(&body)

		assert.Equal(t, int64(111), body.Time)
		assert.Equal(t, int64(222), body.TimeEnd)
		assert.Equal(t, "hello", body.Text)
		assert.Equal(t, []string{"a", "b"}, body.Tags)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := updateAnnotation(ctx, UpdateAnnotationInput{
		ID:      55,
		Time:    &time,
		TimeEnd: &timeEnd,
		Text:    &text,
		Tags:    []string{"a", "b"},
	})
	require.NoError(t, err)
}

func TestUpdateAnnotation_SendsOnlyProvidedFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/annotations/"+strconv.Itoa(9), r.URL.Path)
		assert.Equal(t, "PATCH", r.Method)

		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)

		assert.Equal(t, "patched", body["text"])
		assert.ElementsMatch(t, []interface{}{"x"}, body["tags"].([]interface{}))
		assert.Nil(t, body["time"])
		assert.Nil(t, body["timeEnd"])

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)
	text := "patched"

	_, err := updateAnnotation(ctx, UpdateAnnotationInput{
		ID:   9,
		Text: &text,
		Tags: []string{"x"},
	})
	require.NoError(t, err)
}

func TestGetAnnotationTags_UsesCorrectQueryParams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/annotations/tags", r.URL.Path)

		q := r.URL.Query()
		assert.Equal(t, "error", q.Get("tag"))
		assert.Equal(t, "50", q.Get("limit"))

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"result":{"tags":[]}}`))
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)
	tag := "error"
	limit := int64(50)

	_, err := getAnnotationTags(ctx, GetAnnotationTagsInput{
		Tag:   &tag,
		Limit: &limit,
	})
	require.NoError(t, err)
}

func TestDeleteAnnotation_UsesCorrectPathAndMethod(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/annotations/4242", r.URL.Path)
		assert.Equal(t, http.MethodDelete, r.Method)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(models.SuccessResponseBody{Message: "Annotation deleted"})
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	resp, err := deleteAnnotation(ctx, DeleteAnnotationInput{ID: 4242})
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "Annotation deleted", resp.Payload.Message)
}

func TestDeleteAnnotation_PropagatesError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Annotation not found"}`))
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	_, err := deleteAnnotation(ctx, DeleteAnnotationInput{ID: 1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "delete annotation:")
}

func TestDeleteAnnotation_RejectsMissingID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("no request should reach Grafana, got %s %s", r.Method, r.URL.Path)
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	for _, id := range []int64{0, -1} {
		_, err := deleteAnnotation(ctx, DeleteAnnotationInput{ID: id})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "id is required")
	}
}

func TestUpdateAnnotation_RejectsMissingID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("no request should reach Grafana, got %s %s", r.Method, r.URL.Path)
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	text := "new text"
	for _, id := range []int64{0, -1} {
		_, err := updateAnnotation(ctx, UpdateAnnotationInput{ID: id, Text: &text})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "id is required")
	}
}

func TestCreateAnnotation_ChartNoteMatchesQueryDatasourceListing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/annotations":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":42,"message":"Annotation added"}`))
		case "/api/annotations/graphite":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":43,"message":"Graphite annotation added"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	}))
	defer server.Close()

	ctx := mockCtxWithClient(server)

	callCreate := func(t *testing.T, sel Selection, rawArgs string) *mcp.CallToolResult {
		t.Helper()
		idx := slices.IndexFunc(sel.Tools, func(tool mcpgrafana.Tool) bool {
			return tool.Tool.Name == CreateAnnotationTool.Tool.Name
		})
		require.GreaterOrEqual(t, idx, 0, "create_annotation must be in resolved tools")
		assert.Equal(t, CreateAnnotationTool.Tool, sel.Tools[idx].Tool, "tool metadata and schema must not change")
		res, err := sel.Tools[idx].Handler(ctx, &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{
				Name:      CreateAnnotationTool.Tool.Name,
				Arguments: json.RawMessage(rawArgs),
			},
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		return res
	}

	formats := []struct {
		name            string
		args            string
		expectedMessage string
	}{
		{name: "standard", args: `{"text":"deploy v1.2"}`, expectedMessage: "Annotation added"},
		{name: "graphite", args: `{"format":"graphite","what":"deploy v1.2","when":1710000000000}`, expectedMessage: "Graphite annotation added"},
	}

	t.Run("query_datasource listed appends note as last text item", func(t *testing.T) {
		sel := Resolve(Policy{Categories: []string{"annotations", "rendering", "dsquery"}})
		require.True(t, sel.vizRenderer, "render_grafana_app with query_datasource must be active")
		for _, f := range formats {
			t.Run(f.name, func(t *testing.T) {
				res := callCreate(t, sel, f.args)
				require.False(t, res.IsError)
				require.Len(t, res.Content, 2)
				first, ok := res.Content[0].(*mcp.TextContent)
				require.True(t, ok, "first content item must be text")
				assert.Contains(t, first.Text, f.expectedMessage)
				last, ok := res.Content[len(res.Content)-1].(*mcp.TextContent)
				require.True(t, ok, "last content item must be text")
				assert.Equal(t, createAnnotationNoChartNote, last.Text)
			})
		}

		t.Run("error result does not append note", func(t *testing.T) {
			res := callCreate(t, sel, `{}`)
			require.True(t, res.IsError)
			require.Len(t, res.Content, 1)
			tc, ok := res.Content[0].(*mcp.TextContent)
			require.True(t, ok)
			assert.NotContains(t, tc.Text, createAnnotationNoChartNote)
		})
	})

	t.Run("query_datasource not listed keeps result unchanged", func(t *testing.T) {
		policies := []struct {
			name   string
			policy Policy
		}{
			{name: "without dsquery", policy: Policy{Categories: []string{"annotations", "rendering", "prometheus"}}},
			{name: "with render_grafana_app denied", policy: Policy{Categories: []string{"annotations", "rendering", "dsquery"}, Deny: []string{appToolName}}},
		}
		for _, p := range policies {
			t.Run(p.name, func(t *testing.T) {
				sel := Resolve(p.policy)
				for _, f := range formats {
					t.Run(f.name, func(t *testing.T) {
						res := callCreate(t, sel, f.args)
						require.False(t, res.IsError)
						require.Len(t, res.Content, 1)
						tc, ok := res.Content[0].(*mcp.TextContent)
						require.True(t, ok)
						assert.NotContains(t, tc.Text, createAnnotationNoChartNote)
					})
				}
			})
		}
	})
}
