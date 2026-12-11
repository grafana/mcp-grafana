//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const testNotebooksCollectionPath = "/apis/dashboard.grafana.app/v2beta1/namespaces/default/notebooks"

// notebooksTestServer serves /api/frontend/settings (so the namespace resolves),
// answers update_notebook's dry-run PUT by echoing the notebook back, as
// Grafana does when it would store every field, and delegates every other
// request to h.
func notebooksTestServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Query().Get("dryRun") == "All" {
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			w.Header().Set("Content-Type", "application/json")
			_, err = w.Write(body)
			assert.NoError(t, err)
			return
		}
		h(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func notebooksTestContext(ts *httptest.Server) context.Context {
	return mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})
}

func notebooksTestResource(uid, title string, tags []string, cells int) map[string]any {
	cellItems := make([]any, 0, cells)
	elements := map[string]any{}
	for i := 0; i < cells; i++ {
		name := "markdown"
		if i > 0 {
			name = "markdown-" + string(rune('a'+i))
		}
		elements[name] = map[string]any{
			"kind": "Cell",
			"spec": map[string]any{
				"content": map[string]any{"kind": "Markdown", "spec": map[string]any{"text": "cell"}},
			},
		}
		cellItems = append(cellItems, map[string]any{
			"kind": "NotebookLayoutItem",
			"spec": map[string]any{
				"element": map[string]any{"kind": "ElementReference", "name": name},
				"source":  "user",
			},
		})
	}

	return map[string]any{
		"apiVersion": notebooksAPIVersion,
		"kind":       notebooksKind,
		"metadata": map[string]any{
			"name":              uid,
			"resourceVersion":   "42",
			"creationTimestamp": "2026-01-02T03:04:05Z",
			"labels":            map[string]any{"team": "sre"},
			"annotations":       map[string]any{"grafana.app/createdBy": "user:1"},
		},
		"spec": map[string]any{
			"title": title,
			"tags":  tags,
			"layout": map[string]any{
				"kind": notebookLayoutKind,
				"spec": map[string]any{"cells": cellItems},
			},
			"elements": elements,
		},
	}
}

// validNotebookSpec is the smallest spec validateNotebookSpec accepts: a title
// and a NotebookLayout layout, which is what every update_notebook test below
// sends now that the tool rejects a spec without one.
func validNotebookSpec(title string) map[string]any {
	return map[string]any{
		"title":  title,
		"layout": map[string]any{"kind": notebookLayoutKind},
	}
}

func TestListNotebooks(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, testNotebooksCollectionPath, r.URL.Path)
		assert.Equal(t, "50", r.URL.Query().Get("limit"))

		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"kind": "NotebookList",
			"items": []any{
				notebooksTestResource("nb-1", "CPU saturation", []string{"sre"}, 2),
				notebooksTestResource("nb-2", "Memory saturation", nil, 0),
			},
		}))
	})

	result, err := listNotebooks(notebooksTestContext(ts), ListNotebooksParams{Limit: 50})
	require.NoError(t, err)
	summaries := result.Notebooks
	require.Len(t, summaries, 2)
	assert.False(t, result.Truncated, "the response carried no continue token")

	assert.Equal(t, "nb-1", summaries[0].UID)
	assert.Equal(t, "CPU saturation", summaries[0].Title)
	assert.Equal(t, []string{"sre"}, summaries[0].Tags)
	require.NotNil(t, summaries[0].CellCount)
	assert.Equal(t, 2, *summaries[0].CellCount)
	assert.Equal(t, "2026-01-02T03:04:05Z", summaries[0].CreatedAt)
	assert.Equal(t, ts.URL+"/notebooks/nb-1", summaries[0].URL)
	require.NotNil(t, summaries[1].CellCount)
	assert.Equal(t, 0, *summaries[1].CellCount)
}

// TestListNotebooks_Truncated covers the pagination half of the bug: Grafana's
// list response carries a metadata.continue token when more notebooks exist
// than one page returned, and list_notebooks has no cursor argument to fetch
// the rest - so a caller needs at least a signal that the list is incomplete,
// rather than silently believing it is everything.
func TestListNotebooks_Truncated(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"kind":     "NotebookList",
			"items":    []any{notebooksTestResource("nb-1", "CPU saturation", nil, 0)},
			"metadata": map[string]any{"continue": "eyJvZmZzZXQiOjEwfQ"},
		}))
	})

	result, err := listNotebooks(notebooksTestContext(ts), ListNotebooksParams{})
	require.NoError(t, err)
	assert.True(t, result.Truncated, "a continue token means more notebooks exist than this page returned")
}

func TestListNotebooks_Empty(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"kind": "NotebookList", "items": []any{}}))
	})

	result, err := listNotebooks(notebooksTestContext(ts), ListNotebooksParams{})
	require.NoError(t, err)
	summaries := result.Notebooks
	require.NotNil(t, summaries)
	assert.Empty(t, summaries)
}

// The notebooks API is namespaced, and the namespace comes from the target
// Grafana rather than an argument, so a Cloud stack routes to its own namespace.
func TestListNotebooks_NamespaceFromSettings(t *testing.T) {
	var capturedPath string
	isolateFrontendSettings(t)
	ts := httptest.NewServer(withFrontendSettings("stacks-12345", func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"items": []any{}}))
	}))
	defer ts.Close()

	_, err := listNotebooks(notebooksTestContext(ts), ListNotebooksParams{})
	require.NoError(t, err)
	assert.Equal(t, "/apis/dashboard.grafana.app/v2beta1/namespaces/stacks-12345/notebooks", capturedPath)
}

// TestNotebookLinksUsePublicURL covers the host half of the link problem: an
// MCP server usually reaches Grafana on an internal address (an in-cluster
// Service, a private DNS name), but the URLs these tools return are meant to be
// clicked by a person. Grafana publishes the browser-facing address as appUrl in
// /api/frontend/settings, and every other tool that emits user-facing links
// prefers it over the configured URL - notebooks did not, so every link pointed
// somewhere a browser cannot resolve.
func TestNotebookLinksUsePublicURL(t *testing.T) {
	const publicURL = "https://grafana.example.com/grafana"
	isolateFrontendSettings(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/frontend/settings":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"namespace": "default", "appUrl": publicURL})
		case strings.HasSuffix(r.URL.Path, "/search"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{
				"resource": map[string]any{"name": "nb-1"},
				"fields":   map[string]any{"title": "CPU saturation", "tags": []string{"sre"}},
			}}})
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{notebooksTestResource("nb-1", "CPU saturation", []string{"sre"}, 1)}})
		}
	}))
	defer ts.Close()

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})
	ctx = mcpgrafana.WithGrafanaClient(ctx, mcpgrafana.NewGrafanaClient(ctx, ts.URL, "grafana-token", nil))

	listed, err := listNotebooks(ctx, ListNotebooksParams{})
	require.NoError(t, err)
	require.Len(t, listed.Notebooks, 1)
	assert.Equal(t, publicURL+"/notebooks/nb-1", listed.Notebooks[0].URL,
		"list links must use appUrl, not the internal URL the MCP server talks to")

	found, err := searchNotebooks(ctx, SearchNotebooksParams{Query: "saturation"})
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, publicURL+"/notebooks/nb-1", found[0].URL)
}

// TestNotebookLinksOmittedForDifferentViewerOrg covers the org half of the link
// problem: a notebook URL carries no org, so a browser opening it lands in the
// viewer's own persisted org, not whatever org the call was scoped to. Since
// notebook UIDs are unique only within an org, a mismatch would 404 or open a
// different notebook - so the link is omitted instead, the way get_panel_image
// omits its deeplink in the same situation.
func TestNotebookLinksOmittedForDifferentViewerOrg(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/frontend/settings":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"namespace": "default"})
		case r.URL.Path == "/api/user":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"orgId": 3})
		case strings.HasSuffix(r.URL.Path, "/search"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{
				"resource": map[string]any{"name": "nb-1"},
				"fields":   map[string]any{"title": "CPU saturation", "tags": []string{"sre"}},
			}}})
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{notebooksTestResource("nb-1", "CPU saturation", []string{"sre"}, 1)}})
		}
	}))
	defer ts.Close()

	// The call is scoped to org 7, but the viewer's own identity persists at
	// org 3 - a plain link would open there, not org 7.
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL, OrgID: 7})
	ctx = mcpgrafana.WithGrafanaClient(ctx, mcpgrafana.NewGrafanaClient(ctx, ts.URL, "grafana-token", nil))

	listed, err := listNotebooks(ctx, ListNotebooksParams{})
	require.NoError(t, err)
	require.Len(t, listed.Notebooks, 1)
	assert.Empty(t, listed.Notebooks[0].URL, "a link that would open in the wrong org must be omitted, not point at it")

	found, err := searchNotebooks(ctx, SearchNotebooksParams{Query: "saturation"})
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Empty(t, found[0].URL)
}

func TestGetNotebookByUID(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, testNotebooksCollectionPath+"/nb-1", r.URL.Path)

		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "CPU saturation", nil, 1)))
	})

	body, err := getNotebookByUID(notebooksTestContext(ts), GetNotebookByUIDParams{UID: "nb-1"})
	require.NoError(t, err)

	var nb map[string]any
	require.NoError(t, json.Unmarshal(body, &nb))
	assert.Equal(t, "Notebook", nb["kind"])
	assert.Equal(t, "nb-1", nb["metadata"].(map[string]any)["name"])
}

func TestGetNotebookByUID_RequiresUID(t *testing.T) {
	_, err := getNotebookByUID(context.Background(), GetNotebookByUIDParams{})
	require.ErrorContains(t, err, "uid is required")
}

func TestSearchNotebooks(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, testNotebooksCollectionPath+"/search", r.URL.Path)

		var query map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&query))
		assert.Equal(t, "search.grafana.app/v0alpha1", query["apiVersion"])
		assert.Equal(t, "SearchQuery", query["kind"])
		assert.Equal(t, float64(5), query["limit"])
		where := query["where"].(map[string]any)
		assert.Equal(t, "saturation", where["text"].(map[string]any)["value"])
		// Grafana's search returns only a default projection (title, folder)
		// unless the extra fields are requested, so a search that reads tags
		// without naming them here silently returns none. Verified live: the same
		// query with and without this key returns the notebook with and without
		// its tags.
		assert.Equal(t, []any{"title", "tags"}, query["fields"],
			"tags must be requested explicitly or every match reports none")

		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"kind": "SearchResults",
			"items": []any{
				map[string]any{
					"resource": map[string]any{
						"group":    "dashboard.grafana.app",
						"resource": "notebooks",
						"kind":     "Notebook",
						"name":     "nb-1",
					},
					"fields": map[string]any{"title": "CPU saturation", "tags": []string{"sre"}},
				},
			},
		}))
	})

	summaries, err := searchNotebooks(notebooksTestContext(ts), SearchNotebooksParams{Query: "saturation", Limit: 5})
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, "nb-1", summaries[0].UID)
	assert.Equal(t, "CPU saturation", summaries[0].Title)
	assert.Equal(t, []string{"sre"}, summaries[0].Tags)
	assert.Equal(t, ts.URL+"/notebooks/nb-1", summaries[0].URL)
	assert.Nil(t, summaries[0].CellCount, "search results do not carry the cell count")
}

func TestSearchNotebooks_RequiresQuery(t *testing.T) {
	_, err := searchNotebooks(context.Background(), SearchNotebooksParams{})
	require.ErrorContains(t, err, "query is required")
}

func TestCreateNotebook(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, testNotebooksCollectionPath, r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, notebooksAPIVersion, body["apiVersion"])
		assert.Equal(t, notebooksKind, body["kind"])
		assert.Equal(t, "notebook-", body["metadata"].(map[string]any)["generateName"])

		spec := body["spec"].(map[string]any)
		assert.Equal(t, "CPU saturation", spec["title"])
		assert.Equal(t, []any{"sre"}, spec["tags"])
		assert.Equal(t, "now-6h", spec["timeSettings"].(map[string]any)["from"])

		layout := spec["layout"].(map[string]any)
		assert.Equal(t, notebookLayoutKind, layout["kind"])
		cells := layout["spec"].(map[string]any)["cells"].([]any)
		require.Len(t, cells, 2)

		elements := spec["elements"].(map[string]any)
		require.NotContains(t, elements, "markdown")
		require.Contains(t, elements, "markdown-1")
		require.Contains(t, elements, "code-1")

		markdown := elements["markdown-1"].(map[string]any)["spec"].(map[string]any)["content"].(map[string]any)
		assert.Equal(t, "Markdown", markdown["kind"])
		assert.Equal(t, "# Findings", markdown["spec"].(map[string]any)["text"])

		code := elements["code-1"].(map[string]any)["spec"].(map[string]any)["content"].(map[string]any)
		assert.Equal(t, "Code", code["kind"])
		assert.Equal(t, "rate(errors_total[5m])", code["spec"].(map[string]any)["code"])
		assert.Equal(t, "promql", code["spec"].(map[string]any)["language"])

		// Cells keep their document order and are authored by the caller.
		for i, name := range []string{"markdown-1", "code-1"} {
			item := cells[i].(map[string]any)["spec"].(map[string]any)
			assert.Equal(t, "NotebookLayoutItem", cells[i].(map[string]any)["kind"])
			assert.Equal(t, "user", item["source"])
			assert.Equal(t, map[string]any{"kind": "ElementReference", "name": name}, item["element"])
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-new", "CPU saturation", []string{"sre"}, 1)))
	})

	body, err := createNotebook(notebooksTestContext(ts), CreateNotebookParams{
		Title: "CPU saturation",
		Tags:  []string{"sre"},
		Cells: []notebookCell{
			{Kind: "markdown", Text: "# Findings"},
			{Kind: "code", Code: "rate(errors_total[5m])"},
		},
	})
	require.NoError(t, err)

	var nb map[string]any
	require.NoError(t, json.Unmarshal(body, &nb))
	assert.Equal(t, "nb-new", nb["metadata"].(map[string]any)["name"])
}

func TestCreateNotebook_WithoutCells(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))

		spec := body["spec"].(map[string]any)
		assert.Empty(t, spec["elements"].(map[string]any))
		assert.Empty(t, spec["layout"].(map[string]any)["spec"].(map[string]any)["cells"].([]any))

		w.WriteHeader(http.StatusCreated)
		require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-new", "Empty", nil, 0)))
	})

	_, err := createNotebook(notebooksTestContext(ts), CreateNotebookParams{Title: "Empty"})
	require.NoError(t, err)
}

// Cell kinds are validated before the request is made, so a bad cell fails with
// a message naming the cell instead of an API error.
func TestCreateNotebook_RejectsInvalidCells(t *testing.T) {
	tests := []struct {
		name string
		cell notebookCell
		want string
	}{
		{name: "unknown kind", cell: notebookCell{Kind: "panel"}, want: "unsupported cell kind"},
		{name: "markdown without text", cell: notebookCell{Kind: "markdown"}, want: "has no text"},
		{name: "code without code", cell: notebookCell{Kind: "code"}, want: "has no code"},
		{name: "missing kind", cell: notebookCell{Text: "hi"}, want: "unsupported cell kind"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := createNotebook(context.Background(), CreateNotebookParams{Title: "x", Cells: []notebookCell{tt.cell}})
			require.ErrorContains(t, err, tt.want)
			require.ErrorContains(t, err, "cell 1")
		})
	}
}

// A code cell defaults to promql, which is what the UI gives a new code cell.
func TestCreateNotebook_CodeCellDefaultsLanguage(t *testing.T) {
	var spec map[string]any
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		spec = body["spec"].(map[string]any)

		w.WriteHeader(http.StatusCreated)
		require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-new", "Code", nil, 1)))
	})

	_, err := createNotebook(notebooksTestContext(ts), CreateNotebookParams{
		Title: "Code",
		Cells: []notebookCell{{Kind: "code", Code: "1+1"}},
	})
	require.NoError(t, err)

	code := spec["elements"].(map[string]any)["code-1"].(map[string]any)["spec"].(map[string]any)["content"].(map[string]any)
	assert.Equal(t, "promql", code["spec"].(map[string]any)["language"])
}

func TestCreateNotebook_RequiresTitle(t *testing.T) {
	_, err := createNotebook(context.Background(), CreateNotebookParams{})
	require.ErrorContains(t, err, "title is required")
}

// The notebooks API replaces the whole resource, so an update must carry the
// existing metadata back: its labels and annotations are not part of the spec
// the caller edits, and dropping them would strip a notebook's creator record.
func TestUpdateNotebook_PreservesMetadata(t *testing.T) {
	var requests int
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		assert.Equal(t, testNotebooksCollectionPath+"/nb-1", r.URL.Path)

		w.Header().Set("Content-Type", "application/json")
		switch requests {
		case 1:
			assert.Equal(t, http.MethodGet, r.Method)
			require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "Old title", nil, 1)))
		case 2:
			assert.Equal(t, http.MethodPut, r.Method)

			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, notebooksAPIVersion, body["apiVersion"])
			assert.Equal(t, notebooksKind, body["kind"])

			metadata := body["metadata"].(map[string]any)
			assert.Equal(t, "nb-1", metadata["name"])
			assert.Equal(t, "42", metadata["resourceVersion"])
			assert.Equal(t, map[string]any{"team": "sre"}, metadata["labels"])
			assert.Equal(t, map[string]any{"grafana.app/createdBy": "user:1"}, metadata["annotations"])

			assert.Equal(t, "New title", body["spec"].(map[string]any)["title"])

			require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "New title", nil, 1)))
		default:
			t.Fatalf("unexpected request %d", requests)
		}
	})

	body, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID:  "nb-1",
		Spec: validNotebookSpec("New title"),
	})
	require.NoError(t, err)

	var nb map[string]any
	require.NoError(t, json.Unmarshal(body, &nb))
	assert.Equal(t, "New title", nb["spec"].(map[string]any)["title"])
	assert.Equal(t, 2, requests)
}

// A caller that read the notebook at one resourceVersion must not silently
// overwrite a newer one; the update fails before writing anything.
func TestUpdateNotebook_RejectsStaleResourceVersion(t *testing.T) {
	var wrote bool
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			wrote = true
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "Current title", nil, 1)))
	})

	_, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID:                     "nb-1",
		Spec:                    validNotebookSpec("New title"),
		ExpectedResourceVersion: "7",
	})
	require.ErrorContains(t, err, "changed since it was read")
	require.ErrorContains(t, err, "at resourceVersion 42, expected 7")
	assert.False(t, wrote, "a stale update must not reach the API")
}

func TestUpdateNotebook_AcceptsMatchingResourceVersion(t *testing.T) {
	var requests int
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", body["spec"].(map[string]any)["title"].(string), nil, 1)))
			return
		}
		require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "Current title", nil, 1)))
	})

	body, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID:                     "nb-1",
		Spec:                    validNotebookSpec("New title"),
		ExpectedResourceVersion: "42",
	})
	require.NoError(t, err)
	assert.Equal(t, 2, requests)

	var nb map[string]any
	require.NoError(t, json.Unmarshal(body, &nb))
	assert.Equal(t, "New title", nb["spec"].(map[string]any)["title"])
}

func TestUpdateNotebook_RequiresSpecOrOperations(t *testing.T) {
	_, err := updateNotebook(context.Background(), UpdateNotebookParams{UID: "nb-1"})
	require.ErrorContains(t, err, "spec or operations is required")
}

func TestUpdateNotebook_RejectsSpecAndOperations(t *testing.T) {
	_, err := updateNotebook(context.Background(), UpdateNotebookParams{
		UID:        "nb-1",
		Spec:       validNotebookSpec("New title"),
		Operations: []NotebookPatchOperation{{Op: "replace", Path: "$.title", Value: "Other"}},
	})
	require.ErrorContains(t, err, "either spec or operations, not both")
}

// Patch mode applies the operations to the notebook's current spec and writes
// the result back with the metadata it read, so a small edit does not need
// the caller to send the whole spec.
func TestUpdateNotebook_PatchOperations(t *testing.T) {
	panel := map[string]any{
		"kind": "Panel",
		"spec": map[string]any{"id": float64(1), "title": "CPU"},
	}

	var requests int
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		assert.Equal(t, testNotebooksCollectionPath+"/nb-1", r.URL.Path)

		w.Header().Set("Content-Type", "application/json")
		switch requests {
		case 1:
			assert.Equal(t, http.MethodGet, r.Method)
			// Elements "markdown" and "markdown-b", referenced by two cells.
			require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "Old title", []string{"sre"}, 2)))
		case 2:
			assert.Equal(t, http.MethodPut, r.Method)

			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			metadata := body["metadata"].(map[string]any)
			assert.Equal(t, "42", metadata["resourceVersion"])
			assert.Equal(t, map[string]any{"grafana.app/createdBy": "user:1"}, metadata["annotations"])

			spec := body["spec"].(map[string]any)
			assert.Equal(t, "New title", spec["title"])
			assert.Equal(t, []any{"sre"}, spec["tags"], "fields no operation touched are kept")

			elements := spec["elements"].(map[string]any)
			assert.Len(t, elements, 2)
			assert.Equal(t, "Edited text", elements["markdown"].(map[string]any)["spec"].(map[string]any)["content"].(map[string]any)["spec"].(map[string]any)["text"])
			assert.NotContains(t, elements, "markdown-b")
			assert.Equal(t, panel, elements["visualization-1"])

			layout := spec["layout"].(map[string]any)
			assert.Equal(t, notebookLayoutKind, layout["kind"])
			cells := layout["spec"].(map[string]any)["cells"].([]any)
			require.Len(t, cells, 2)
			var names []string
			for _, c := range cells {
				names = append(names, c.(map[string]any)["spec"].(map[string]any)["element"].(map[string]any)["name"].(string))
			}
			assert.Equal(t, []string{"markdown", "visualization-1"}, names)

			require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "New title", nil, 1)))
		default:
			t.Fatalf("unexpected request %d", requests)
		}
	})

	_, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID: "nb-1",
		Operations: []NotebookPatchOperation{
			{Op: "replace", Path: "$.title", Value: "New title"},
			{Op: "replace", Path: "$.elements.markdown.spec.content.spec.text", Value: "Edited text"},
			{Op: "remove", Path: "$.elements.markdown-b"},
			{Op: "remove", Path: "$.layout.spec.cells[1]"},
			{Op: "add", Path: "$.elements.visualization-1", Value: panel},
			{Op: "add", Path: "$.layout.spec.cells/-", Value: map[string]any{
				"kind": "NotebookLayoutItem",
				"spec": map[string]any{
					"element": map[string]any{"kind": "ElementReference", "name": "visualization-1"},
					"source":  "user",
				},
			}},
		},
		ExpectedResourceVersion: "42",
	})
	require.NoError(t, err)
	assert.Equal(t, 2, requests)
}

// A patch replaces the whole resource just like a full spec does, so a patch
// that leaves the spec without a NotebookLayout is rejected before the PUT.
func TestUpdateNotebook_PatchedSpecIsValidated(t *testing.T) {
	var wrote bool
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			wrote = true
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "Current title", nil, 1)))
	})

	_, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID:        "nb-1",
		Operations: []NotebookPatchOperation{{Op: "replace", Path: "$.layout", Value: map[string]any{"kind": "GridLayout"}}},
	})
	require.ErrorContains(t, err, `patched spec: spec.layout.kind must be "NotebookLayout", got "GridLayout"`)
	assert.False(t, wrote, "an invalid patched spec must not reach the PUT")
}

func TestUpdateNotebook_PatchFailsOnBadPath(t *testing.T) {
	var wrote bool
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			wrote = true
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "Current title", nil, 1)))
	})

	_, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID:        "nb-1",
		Operations: []NotebookPatchOperation{{Op: "remove", Path: "$.layout.spec.cells[5]"}},
	})
	require.ErrorContains(t, err, "operation 0 (remove at $.layout.spec.cells[5])")
	require.ErrorContains(t, err, "out of bounds")
	assert.False(t, wrote, "a failed patch must not reach the PUT")
}

// Removing the same index twice is almost certainly a mistake; it is rejected
// before the notebook is even read.
func TestUpdateNotebook_PatchRejectsDuplicateRemoves(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
	})

	_, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID: "nb-1",
		Operations: []NotebookPatchOperation{
			{Op: "remove", Path: "$.layout.spec.cells[0]"},
			{Op: "remove", Path: "$.layout.spec.cells[0]"},
		},
	})
	require.ErrorContains(t, err, "duplicate remove at index 0")
}

// Only replace, add and remove are supported. Any other op is rejected before
// the notebook is read.
func TestUpdateNotebook_PatchRejectsUnsupportedOperation(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
	})

	_, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID: "nb-1",
		Operations: []NotebookPatchOperation{
			{Op: "replace", Path: "$.title", Value: "New title"},
			{Op: "move", Path: "$.layout.spec.cells[0]"},
		},
	})
	require.ErrorContains(t, err, "operation 1: unsupported operation 'move'")
}

// Grafana returns elements and cells as null for a notebook created without
// any. The documented two-step add of a first cell still works on it.
func TestUpdateNotebook_PatchFillsNullContainers(t *testing.T) {
	stored := notebooksTestResource("nb-1", "Empty", nil, 1)
	spec := stored["spec"].(map[string]any)
	spec["elements"] = nil
	spec["layout"].(map[string]any)["spec"].(map[string]any)["cells"] = nil

	var written map[string]any
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			require.NoError(t, json.NewDecoder(r.Body).Decode(&written))
		}
		require.NoError(t, json.NewEncoder(w).Encode(stored))
	})

	_, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID: "nb-1",
		Operations: []NotebookPatchOperation{
			{Op: "add", Path: "$.elements.markdown-1", Value: notebookMarkdownElement("first")},
			{Op: "add", Path: "$.layout.spec.cells/-", Value: notebookCellItem("markdown-1")},
		},
	})
	require.NoError(t, err)
	writtenSpec := written["spec"].(map[string]any)
	assert.Contains(t, writtenSpec["elements"], "markdown-1")
	cells := writtenSpec["layout"].(map[string]any)["spec"].(map[string]any)["cells"].([]any)
	require.Len(t, cells, 1)
	assert.Equal(t, "markdown-1", cells[0].(map[string]any)["spec"].(map[string]any)["element"].(map[string]any)["name"])
}

func copyTestSpec(t *testing.T, spec map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(spec)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

// A patch writes back every field it does not touch exactly as stored, so a
// large integer in a panel is not rounded through float64.
func TestUpdateNotebook_PatchKeepsLargeIntegers(t *testing.T) {
	const big = "9007199254740993" // 2^53 + 1: float64 would store 9007199254740992
	stored := notebooksTestResource("nb-1", "Title", nil, 1)
	raw, err := json.Marshal(stored)
	require.NoError(t, err)
	raw = []byte(strings.Replace(string(raw), `"text":`, `"limit":`+big+`,"text":`, 1))
	require.Contains(t, string(raw), big)

	var written string
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			written = string(body)
		}
		_, err := w.Write(raw)
		require.NoError(t, err)
	})

	_, err = updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID:        "nb-1",
		Operations: []NotebookPatchOperation{{Op: "replace", Path: "$.title", Value: "New title"}},
	})
	require.NoError(t, err)
	assert.Contains(t, written, `"limit":`+big)
	assert.Contains(t, written, `"title":"New title"`)
}

func notebookCellItem(name string) map[string]any {
	return map[string]any{
		"kind": "NotebookLayoutItem",
		"spec": map[string]any{
			"element": map[string]any{"kind": "ElementReference", "name": name},
			"source":  "user",
		},
	}
}

func notebookMarkdownElement(text string) map[string]any {
	return map[string]any{
		"kind": "Cell",
		"spec": map[string]any{"content": map[string]any{"kind": "Markdown", "spec": map[string]any{"text": text}}},
	}
}

// Grafana stores a layout cell whose element does not exist, and an element no
// cell shows, without complaint. A cell add or remove takes two operations in
// patch mode, so a caller doing only one would leave the notebook like that;
// either mode rejects it before writing.
func TestUpdateNotebook_RejectsDanglingReferences(t *testing.T) {
	stored := notebooksTestResource("nb-1", "Title", nil, 2) // elements "markdown" and "markdown-b"
	fullSpec := func(mutate func(spec map[string]any)) map[string]any {
		spec := copyTestSpec(t, stored["spec"].(map[string]any))
		mutate(spec)
		return spec
	}
	cases := []struct {
		name string
		args UpdateNotebookParams
		want string
	}{
		{
			name: "patch removes an element but not its cell",
			args: UpdateNotebookParams{Operations: []NotebookPatchOperation{{Op: "remove", Path: "$.elements.markdown-b"}}},
			want: "cells reference elements that do not exist (markdown-b)",
		},
		{
			name: "patch appends a cell for a missing element",
			args: UpdateNotebookParams{Operations: []NotebookPatchOperation{{Op: "add", Path: "$.layout.spec.cells/-", Value: notebookCellItem("does-not-exist")}}},
			want: "cells reference elements that do not exist (does-not-exist)",
		},
		{
			name: "patch adds an element without a cell",
			args: UpdateNotebookParams{Operations: []NotebookPatchOperation{{Op: "add", Path: "$.elements.markdown-c", Value: notebookMarkdownElement("x")}}},
			want: "no cell shows these elements (markdown-c)",
		},
		{
			name: "full spec drops an element but keeps its cell",
			args: UpdateNotebookParams{Spec: fullSpec(func(spec map[string]any) {
				delete(spec["elements"].(map[string]any), "markdown-b")
			})},
			want: "cells reference elements that do not exist (markdown-b)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wrote bool
			ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					wrote = true
				}
				w.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.NewEncoder(w).Encode(stored))
			})

			args := tc.args
			args.UID = "nb-1"
			_, err := updateNotebook(notebooksTestContext(ts), args)
			require.ErrorContains(t, err, "the notebook was not saved")
			require.ErrorContains(t, err, tc.want)
			assert.False(t, wrote, "an inconsistent notebook must not reach the PUT")
		})
	}
}

// The UI never saves a dangling reference, so a notebook that has one was left
// like that by an API client. An edit to it has to fix it in the same write.
func TestUpdateNotebook_RequiresFixingExistingDanglingReferences(t *testing.T) {
	stored := notebooksTestResource("nb-1", "Title", nil, 2)
	spec := stored["spec"].(map[string]any)
	delete(spec["elements"].(map[string]any), "markdown-b")                         // cell 1 without its element
	spec["elements"].(map[string]any)["orphan"] = notebookMarkdownElement("orphan") // an element without a cell

	var wrote bool
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			wrote = true
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(stored))
	})
	ctx := notebooksTestContext(ts)

	_, err := updateNotebook(ctx, UpdateNotebookParams{
		UID:        "nb-1",
		Operations: []NotebookPatchOperation{{Op: "replace", Path: "$.title", Value: "New title"}},
	})
	require.ErrorContains(t, err, "cells reference elements that do not exist (markdown-b)")
	require.ErrorContains(t, err, "no cell shows these elements (orphan)")
	assert.False(t, wrote, "an edit that leaves the notebook inconsistent must not reach the PUT")

	_, err = updateNotebook(ctx, UpdateNotebookParams{
		UID: "nb-1",
		Operations: []NotebookPatchOperation{
			{Op: "replace", Path: "$.title", Value: "New title"},
			{Op: "remove", Path: "$.layout.spec.cells[1]"},
			{Op: "remove", Path: "$.elements.orphan"},
		},
	})
	require.NoError(t, err)
	assert.True(t, wrote)
}

// Grafana silently drops fields it does not know, at any depth. The tool dry
// runs the write first and refuses it when Grafana would drop anything, so a
// mistyped path or field name does not look like a successful edit.
func TestUpdateNotebook_RejectsFieldsGrafanaWouldDrop(t *testing.T) {
	cases := []struct {
		name string
		args func(stored map[string]any) UpdateNotebookParams
		want []string
	}{
		{
			name: "patch",
			args: func(map[string]any) UpdateNotebookParams {
				return UpdateNotebookParams{Operations: []NotebookPatchOperation{
					{Op: "replace", Path: "$.bogus", Value: "x"},
					{Op: "replace", Path: "$.elements.markdown.spec.content.spec.txt", Value: "typo"},
				}}
			},
			want: []string{"$.bogus", "$.elements.markdown.spec.content.spec.txt"},
		},
		{
			name: "full spec",
			args: func(stored map[string]any) UpdateNotebookParams {
				spec := copyTestSpec(t, stored["spec"].(map[string]any))
				spec["bogus"] = "x"
				return UpdateNotebookParams{Spec: spec}
			},
			want: []string{"$.bogus"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stored := notebooksTestResource("nb-1", "Title", nil, 1)
			var dryRuns, writes int
			ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet:
					require.NoError(t, json.NewEncoder(w).Encode(stored))
				case r.Method == http.MethodPut && r.URL.Query().Get("dryRun") == "All":
					dryRuns++
					// Answer like Grafana: the stored notebook keeps only the
					// fields it knows, which here are the ones it already had.
					require.NoError(t, json.NewEncoder(w).Encode(stored))
				default:
					writes++
				}
			}))
			t.Cleanup(ts.Close)

			args := tc.args(stored)
			args.UID = "nb-1"
			_, err := updateNotebook(notebooksTestContext(ts), args)
			require.ErrorContains(t, err, "Grafana does not know these fields and would drop them")
			for _, path := range tc.want {
				assert.ErrorContains(t, err, path)
			}
			assert.Equal(t, 1, dryRuns)
			assert.Zero(t, writes, "nothing is written when Grafana would drop a field")
		})
	}
}

// The tool reads the notebook, dry runs the write, then writes; the dry run
// and the write send the same notebook.
func TestUpdateNotebook_DryRunsBeforeWriting(t *testing.T) {
	var requests []string
	var bodies [][]byte
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "Title", nil, 1)))
			return
		}
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		bodies = append(bodies, body)
		_, err = w.Write(body)
		require.NoError(t, err)
	}))
	t.Cleanup(ts.Close)

	_, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{
		UID:        "nb-1",
		Operations: []NotebookPatchOperation{{Op: "replace", Path: "$.title", Value: "New title"}},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"GET ", "PUT dryRun=All", "PUT "}, requests)
	require.Len(t, bodies, 2)
	assert.JSONEq(t, string(bodies[0]), string(bodies[1]))
}

// Grafana omits empty values when it stores a notebook, which loses nothing,
// so they are not reported as dropped.
func TestCollectDroppedFields_IgnoresEmptyValues(t *testing.T) {
	sent := map[string]any{
		"title":       "T",
		"description": "",
		"tags":        []any{},
		"links":       map[string]any{},
		"hidden":      false,
		"interval":    json.Number("0"),
		"cells":       []any{map[string]any{"name": "a", "extra": "x"}},
	}
	got := map[string]any{
		"title": "T",
		"cells": []any{map[string]any{"name": "a"}},
	}
	var dropped []string
	collectDroppedFields(sent, got, "$", &dropped)
	assert.Equal(t, []string{"$.cells[0].extra"}, dropped)
}

// A spec is only ever meant to replace an existing notebook's spec, so an
// empty one or one with a layout kind other than NotebookLayout is never
// something the UI or these tools would have produced - and reaches the PUT,
// which replaces the whole resource, before this check existed.
func TestUpdateNotebook_RejectsInvalidSpec(t *testing.T) {
	cases := []struct {
		name string
		spec map[string]any
		want string
	}{
		{name: "empty spec", spec: map[string]any{}, want: "spec must not be empty"},
		{name: "no layout", spec: map[string]any{"title": "x"}, want: "spec.layout is required"},
		{
			name: "wrong layout kind",
			spec: map[string]any{"title": "x", "layout": map[string]any{"kind": "SomeOtherLayout"}},
			want: `spec.layout.kind must be "NotebookLayout", got "SomeOtherLayout"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wrote bool
			ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					wrote = true
				}
				w.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "Current title", nil, 1)))
			})

			_, err := updateNotebook(notebooksTestContext(ts), UpdateNotebookParams{UID: "nb-1", Spec: tc.spec})
			require.ErrorContains(t, err, tc.want)
			assert.False(t, wrote, "an invalid spec must be rejected before it reaches the PUT")
		})
	}
}

// update_notebook reads the notebook before writing it, so a token holding only
// the write actions gets a 403 on the GET and the update never happens.
func TestUpdateNotebook_DeclaresReadPermissions(t *testing.T) {
	perms, ok := mcpgrafana.ToolRequiredPermissions(UpdateNotebook.Tool)
	require.True(t, ok, "update_notebook declares no RBAC permissions")
	assert.Subset(t, perms, []string{"notebooks:read", "dashboard.grafana.app/notebooks:get"})
}

func TestDeleteNotebook(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodDelete, r.Method)
		assert.Equal(t, testNotebooksCollectionPath+"/nb-1", r.URL.Path)
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte(`{"kind":"Status","status":"Success"}`))
		require.NoError(t, err)
	})

	msg, err := deleteNotebook(notebooksTestContext(ts), DeleteNotebookParams{UID: "nb-1"})
	require.NoError(t, err)
	assert.Equal(t, "Notebook nb-1 deleted successfully", msg)
}

// A Grafana that has not enabled notebooks denies the call, so the error has to
// name the toggle rather than look like a permissions problem.
func TestNotebooks_FeatureDisabled(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, err := w.Write([]byte(`{"kind":"Status","message":"notebooks feature is not enabled"}`))
		require.NoError(t, err)
	})

	_, err := listNotebooks(notebooksTestContext(ts), ListNotebooksParams{})
	require.ErrorContains(t, err, "notebooks feature is not enabled")
	require.ErrorContains(t, err, "dashboard.notebooks feature toggle")
}

// A 403 used to list all four notebooks:* actions regardless of which one the
// call actually needed, so a read-only caller hitting get_notebook_by_uid was
// told it needed create and delete too. Each call now names only the action it
// needs.
func TestNotebooks_ForbiddenNamesOnlyTheActionTheCallNeeded(t *testing.T) {
	forbidden := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, err := w.Write([]byte(`{"kind":"Status","message":"forbidden"}`))
		require.NoError(t, err)
	}

	t.Run("read", func(t *testing.T) {
		ts := notebooksTestServer(t, forbidden)
		_, err := getNotebookByUID(notebooksTestContext(ts), GetNotebookByUIDParams{UID: "nb-1"})
		require.ErrorContains(t, err, "the caller needs the notebooks:read action")
		require.NotContains(t, err.Error(), "notebooks:delete")
	})

	t.Run("delete", func(t *testing.T) {
		ts := notebooksTestServer(t, forbidden)
		_, err := deleteNotebook(notebooksTestContext(ts), DeleteNotebookParams{UID: "nb-1"})
		require.ErrorContains(t, err, "the caller needs the notebooks:delete action")
		require.NotContains(t, err.Error(), "notebooks:create")
	})
}

func TestNotebooks_NotFound(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte("not found"))
		require.NoError(t, err)
	})

	_, err := getNotebookByUID(notebooksTestContext(ts), GetNotebookByUIDParams{UID: "missing"})
	require.ErrorContains(t, err, "HTTP 404")
}

// A stalled notebooks call must give up on the configured timeout rather than
// hang the tool.
func TestNotebooks_HonoursConfiguredTimeout(t *testing.T) {
	ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(time.Second):
		case <-r.Context().Done():
		}
	})

	cfg := mcpgrafana.GrafanaConfig{URL: ts.URL, Timeout: 50 * time.Millisecond}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), cfg)

	start := time.Now()
	_, err := listNotebooks(ctx, ListNotebooksParams{})
	require.Error(t, err)
	assert.Less(t, time.Since(start), 500*time.Millisecond, "the request should not wait for the server")
}

func TestNotebooks_NoURLConfigured(t *testing.T) {
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{})
	_, err := listNotebooks(ctx, ListNotebooksParams{})
	require.ErrorContains(t, err, "grafana URL is not configured")
}

// Tools that call /apis must send the credentials from the context, in every
// auth mode the server supports.
func TestNotebooks_Auth(t *testing.T) {
	tests := []struct {
		name  string
		cfg   mcpgrafana.GrafanaConfig
		check func(t *testing.T, r *http.Request)
	}{
		{
			name: "service account token",
			cfg:  mcpgrafana.GrafanaConfig{APIKey: "test-api-key"},
			check: func(t *testing.T, r *http.Request) {
				assert.Equal(t, "Bearer test-api-key", r.Header.Get("Authorization"))
			},
		},
		{
			name: "basic auth",
			cfg:  mcpgrafana.GrafanaConfig{BasicAuth: url.UserPassword("admin", "admin")},
			check: func(t *testing.T, r *http.Request) {
				username, password, ok := r.BasicAuth()
				require.True(t, ok)
				assert.Equal(t, "admin", username)
				assert.Equal(t, "admin", password)
			},
		},
		{
			name: "on-behalf-of",
			cfg:  mcpgrafana.GrafanaConfig{AccessToken: "access-token", IDToken: "id-token"},
			check: func(t *testing.T, r *http.Request) {
				assert.Equal(t, "access-token", r.Header.Get("X-Access-Token"))
				assert.Equal(t, "id-token", r.Header.Get("X-Grafana-Id"))
			},
		},
		{
			name: "org id",
			cfg:  mcpgrafana.GrafanaConfig{APIKey: "test-api-key", OrgID: 7},
			check: func(t *testing.T, r *http.Request) {
				assert.Equal(t, "7", r.Header.Get("X-Grafana-Org-Id"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := notebooksTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				tt.check(t, r)
				w.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"items": []any{}}))
			})

			cfg := tt.cfg
			cfg.URL = ts.URL
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), cfg)

			_, err := listNotebooks(ctx, ListNotebooksParams{})
			require.NoError(t, err)
		})
	}
}

// A base path in GRAFANA_URL (a Grafana served under a subpath) has to be kept.
func TestNotebooks_BasePath(t *testing.T) {
	var capturedPath string
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"items": []any{}}))
	}))
	defer ts.Close()

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL + "/grafana"})
	_, err := listNotebooks(ctx, ListNotebooksParams{})
	require.NoError(t, err)
	assert.Equal(t, "/grafana/apis/dashboard.grafana.app/v2beta1/namespaces/default/notebooks", capturedPath)
}

// renderNotebookTestServer serves the notebooks API for nb-1 and hands the
// /render/notebooks/<uid>/render export to render, which is where the image
// renderer would answer.
func renderNotebookTestServer(t *testing.T, render http.HandlerFunc) (*httptest.Server, *[]string) {
	t.Helper()
	var paths []string
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if strings.HasPrefix(r.URL.Path, "/render/") {
			render(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(notebooksTestResource("nb-1", "Dex build info", []string{"sre"}, 2)))
	}))
	t.Cleanup(ts.Close)
	return ts, &paths
}

func TestRenderNotebookPDF(t *testing.T) {
	pdf := []byte("%PDF-1.4 fake notebook pdf")
	ts, paths := renderNotebookTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/render/notebooks/nb-1/render", r.URL.Path)

		query := r.URL.Query()
		assert.Equal(t, "pdf", query.Get("encoding"))
		assert.Equal(t, "now-6h", query.Get("from"))
		assert.Equal(t, "now", query.Get("to"))
		assert.Equal(t, "Europe/Amsterdam", query.Get("timezone"))
		assert.Equal(t, "Europe/Amsterdam", query.Get("tz"))
		assert.Equal(t, "light", query.Get("theme"))
		// No per-call org on this config, so nothing is scoped: the renderer must
		// not be told an org it was never given. orgId is never the answer either -
		// it makes Grafana persist an org switch via /api/user/using (see
		// TestRenderNotebookPDF_TargetOrgID).
		assert.Empty(t, query.Get("targetOrgId"))
		assert.Empty(t, query.Get("orgId"), "orgId switches the caller's org; the render backend reads targetOrgId")

		w.Header().Set("Content-Type", "application/pdf")
		_, err := w.Write(pdf)
		require.NoError(t, err)
	})

	result, err := renderNotebookPDF(notebooksTestContext(ts), RenderNotebookPDFParams{
		UID:      "nb-1",
		From:     "now-6h",
		To:       "now",
		TimeZone: "Europe/Amsterdam",
		Theme:    "light",
	})
	require.NoError(t, err)

	// The notebook is resolved through the API before the page is exported, so a
	// bad UID cannot come back as a PDF of Grafana's error page.
	notebookAt := slices.Index(*paths, testNotebooksCollectionPath+"/nb-1")
	require.NotEqual(t, -1, notebookAt, "the notebook should be fetched: %v", *paths)
	assert.Greater(t, slices.Index(*paths, "/render/notebooks/nb-1/render"), notebookAt)

	require.Len(t, result.Content, 2)
	summary, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok, "the summary comes first so clients that drop resource blobs still say what happened")
	assert.Contains(t, summary.Text, `"Dex build info"`)
	assert.Contains(t, summary.Text, "nb-1")
	assert.Contains(t, summary.Text, "Europe/Amsterdam")
	assert.Contains(t, summary.Text, ts.URL+"/notebooks/nb-1")

	resource, ok := result.Content[1].(*mcp.EmbeddedResource)
	require.True(t, ok)
	require.NotNil(t, resource.Resource)
	assert.Equal(t, "grafana://notebooks/nb-1.pdf", resource.Resource.URI)
	assert.Equal(t, "application/pdf", resource.Resource.MIMEType)
	assert.Equal(t, pdf, resource.Resource.Blob)
}

// TestRenderNotebookPDF_DefaultTimeRangeReportsNotebookTimeSettings covers a
// summary that lied about what was rendered: when from/to aren't passed,
// notebookRenderURL leaves them unset so the page opens with its own saved
// timeSettings, not the now-6h/now a brand new notebook defaults to. The
// summary must say what the notebook actually used.
func TestRenderNotebookPDF_DefaultTimeRangeReportsNotebookTimeSettings(t *testing.T) {
	pdf := []byte("%PDF-1.4 fake notebook pdf")
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/render/") {
			query := r.URL.Query()
			assert.Empty(t, query.Get("from"), "no range was passed, so none should be sent to the renderer")
			assert.Empty(t, query.Get("to"))
			w.Header().Set("Content-Type", "application/pdf")
			_, err := w.Write(pdf)
			require.NoError(t, err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		nb := notebooksTestResource("nb-1", "Dex build info", []string{"sre"}, 1)
		nb["spec"].(map[string]any)["timeSettings"] = map[string]any{"from": "now-24h", "to": "now-1h"}
		require.NoError(t, json.NewEncoder(w).Encode(nb))
	}))
	defer ts.Close()

	result, err := renderNotebookPDF(notebooksTestContext(ts), RenderNotebookPDFParams{UID: "nb-1"})
	require.NoError(t, err)

	summary, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	assert.Contains(t, summary.Text, "now-24h to now-1h",
		"the summary should report the notebook's own saved range, not the new-notebook default")
	assert.NotContains(t, summary.Text, "now-6h to now")
}

func TestRenderNotebookPDF_RequiresUID(t *testing.T) {
	_, err := renderNotebookPDF(context.Background(), RenderNotebookPDFParams{})
	require.ErrorContains(t, err, "uid is required")
}

func TestRenderNotebookPDF_RejectsUnknownTheme(t *testing.T) {
	_, err := renderNotebookPDF(context.Background(), RenderNotebookPDFParams{UID: "nb-1", Theme: "solarized"})
	require.ErrorContains(t, err, "theme must be light or dark")
}

func TestNotebookRenderURL(t *testing.T) {
	url := notebookRenderURL(mcpgrafana.GrafanaConfig{URL: "https://gf.example.com/"}, RenderNotebookPDFParams{UID: "nb-1"})
	assert.Equal(t, "https://gf.example.com/render/notebooks/nb-1/render?encoding=pdf", url,
		"from/to/tz/theme stay unset when the caller does not pass them, so Grafana's defaults apply")
}

// The notebook page is a Scenes app, whose URL parser recognizes ISO 8601 only
// at exactly 24 characters (with milliseconds) and otherwise falls back to
// parseInt - so an absolute timestamp of the shape the jsonschema description
// invites, e.g. "2026-04-28T12:45:00Z" (20 chars), would be silently read as
// epoch 2026ms and render January 1970 instead of the requested time.
func TestNotebookRenderURL_NormalizesAbsoluteTimestamps(t *testing.T) {
	gotURL := notebookRenderURL(mcpgrafana.GrafanaConfig{URL: "https://gf.example.com"}, RenderNotebookPDFParams{
		UID:  "nb-1",
		From: "2026-04-28T12:45:00Z",
		To:   "2026-04-28T13:45:00Z",
	})
	parsed, err := url.Parse(gotURL)
	require.NoError(t, err)
	query := parsed.Query()

	from, err := strconv.ParseInt(query.Get("from"), 10, 64)
	require.NoError(t, err, "from must become epoch millis, not the raw ISO string Scenes' parser mis-reads")
	to, err := strconv.ParseInt(query.Get("to"), 10, 64)
	require.NoError(t, err)

	assert.Equal(t, time.Date(2026, 4, 28, 12, 45, 0, 0, time.UTC).UnixMilli(), from)
	assert.Equal(t, time.Date(2026, 4, 28, 13, 45, 0, 0, time.UTC).UnixMilli(), to)
}

// TestRenderNotebookPDF_TargetOrgID pins the org routing end to end, because the
// two halves of it look interchangeable and are not. The notebook itself is
// fetched with X-Grafana-Org-Id (that is how the transport scopes every API
// call), but the /render export is driven by the image renderer, which ignores
// that header and reads the org from targetOrgId on the query string. Scoping
// only the header therefore lets this tool GET the right notebook and still
// return a 200 PDF of a different org's page (or of Grafana's not-found view),
// since UIDs are unique only within an org. get_panel_image sets targetOrgId for
// the same reason, and deliberately not orgId - the frontend persists orgId as
// an org switch via /api/user/using.
func TestRenderNotebookPDF_TargetOrgID(t *testing.T) {
	pdf := []byte("%PDF-1.4 fake notebook pdf")
	ts, _ := renderNotebookTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "2", r.URL.Query().Get("targetOrgId"),
			"the renderer reads the org from targetOrgId; the header the API call uses is ignored on this path")
		assert.Empty(t, r.URL.Query().Get("orgId"),
			"orgId would persist an org switch on the caller's identity")
		w.Header().Set("Content-Type", "application/pdf")
		_, err := w.Write(pdf)
		require.NoError(t, err)
	})

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL, OrgID: 2})
	result, err := renderNotebookPDF(ctx, RenderNotebookPDFParams{UID: "nb-1"})
	require.NoError(t, err)
	require.Len(t, result.Content, 2)
	resource, ok := result.Content[1].(*mcp.EmbeddedResource)
	require.True(t, ok)
	require.NotNil(t, resource.Resource)
	assert.Equal(t, pdf, resource.Resource.Blob)
}

// The export renders the whole page, including whatever Grafana put in it, so a
// missing notebook has to be caught before rendering: the route answers 200 with
// a PDF of the error page.
func TestRenderNotebookPDF_NotFoundBeforeRendering(t *testing.T) {
	var rendered bool
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/render/") {
			rendered = true
			w.Header().Set("Content-Type", "application/pdf")
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"kind":"Status","reason":"NotFound"}`))
		require.NoError(t, err)
	}))
	defer ts.Close()

	_, err := renderNotebookPDF(notebooksTestContext(ts), RenderNotebookPDFParams{UID: "missing"})
	require.ErrorContains(t, err, "HTTP 404")
	assert.False(t, rendered, "nothing should be rendered when the notebook does not exist")
}

// Grafana answers an unauthorized export by redirecting to /login, so the body
// is an HTML page with a 200 status by the time the client sees it.
func TestRenderNotebookPDF_RejectsNonPDF(t *testing.T) {
	ts, _ := renderNotebookTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, err := w.Write([]byte("<html>Login</html>"))
		require.NoError(t, err)
	})

	_, err := renderNotebookPDF(notebooksTestContext(ts), RenderNotebookPDFParams{UID: "nb-1"})
	require.ErrorContains(t, err, "expected a PDF")
	require.ErrorContains(t, err, "text/html")
}

func TestRenderNotebookPDF_RendererMissing(t *testing.T) {
	ts, _ := renderNotebookTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte(`{"message":"Render request failed"}`))
		require.NoError(t, err)
	})

	_, err := renderNotebookPDF(notebooksTestContext(ts), RenderNotebookPDFParams{UID: "nb-1"})
	require.ErrorContains(t, err, "image renderer not available")
	// The notebook GET above already resolved the UID, so a 404 on /render
	// itself means either no renderer, or (on an older Grafana) no render route
	// at all - the message has to cover both rather than just the renderer.
	require.ErrorContains(t, err, "render route")
}

// readResponseBody's generic "try narrowing your query" advice does not apply
// to a render: there is no query to narrow. The message must say what would
// actually shrink a notebook PDF.
func TestRenderNotebookPDF_TooLarge(t *testing.T) {
	ts, _ := renderNotebookTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, err := w.Write(make([]byte, defaultResponseLimitBytes+1))
		require.NoError(t, err)
	})

	_, err := renderNotebookPDF(notebooksTestContext(ts), RenderNotebookPDFParams{UID: "nb-1"})
	require.ErrorIs(t, err, errResponseBodyTooLarge)
	require.ErrorContains(t, err, "shorter time range or fewer cells")
	require.NotContains(t, err.Error(), "narrowing your query")
}

// The export runs in a headless browser, so it needs its own budget instead of
// the Grafana client timeout used by the API calls.
func TestRenderNotebookPDF_HonoursTimeout(t *testing.T) {
	ts, _ := renderNotebookTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	})

	timeout := 1
	start := time.Now()
	_, err := renderNotebookPDF(notebooksTestContext(ts), RenderNotebookPDFParams{UID: "nb-1", Timeout: &timeout})
	require.Error(t, err)
	assert.Less(t, time.Since(start), 2*time.Second, "the render should give up on the requested timeout")
}
