// Requires a Grafana instance that serves the notebooks API (Grafana 13.3 or
// later with the dashboard.notebooks feature toggle enabled) and an image
// renderer, as the docker-compose stack provides. Run with
// `go test -tags integration`.
//go:build integration

package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotebookTools(t *testing.T) {
	ctx := newTestContext()

	title := fmt.Sprintf("Integration Test Notebook %d", time.Now().UnixNano())

	created, err := createNotebook(ctx, CreateNotebookParams{
		Title: title,
		Tags:  []string{"mcp-integration-test"},
		Cells: []notebookCell{
			{Kind: "markdown", Text: "Created by the notebooks integration test."},
			{Kind: "code", Code: "1+1"},
		},
	})
	require.NoError(t, err)

	var createdResource notebookResource
	require.NoError(t, json.Unmarshal(created, &createdResource))
	uid := createdResource.Metadata.Name
	require.NotEmpty(t, uid)

	t.Cleanup(func() {
		if uid == "" {
			return
		}
		_, err := deleteNotebook(ctx, DeleteNotebookParams{UID: uid})
		assert.NoError(t, err, "clean up notebook %s", uid)
	})

	t.Run("create returns the notebook spec", func(t *testing.T) {
		var spec notebookSpecFields
		require.NoError(t, json.Unmarshal(createdResource.Spec, &spec))
		assert.Equal(t, title, spec.Title)
		assert.Equal(t, []string{"mcp-integration-test"}, spec.Tags)
		assert.Len(t, spec.Layout.Spec.Cells, 2)
	})

	t.Run("get returns the notebook", func(t *testing.T) {
		body, err := getNotebookByUID(ctx, GetNotebookByUIDParams{UID: uid})
		require.NoError(t, err)

		var nb notebookResource
		require.NoError(t, json.Unmarshal(body, &nb))
		assert.Equal(t, uid, nb.Metadata.Name)
	})

	t.Run("list includes the notebook", func(t *testing.T) {
		result, err := listNotebooks(ctx, ListNotebooksParams{})
		require.NoError(t, err)

		found := false
		for _, summary := range result.Notebooks {
			if summary.UID == uid {
				found = true
				assert.Equal(t, title, summary.Title)
				require.NotNil(t, summary.CellCount)
				assert.Equal(t, 2, *summary.CellCount)
			}
		}
		assert.True(t, found, "expected notebook %s in the list", uid)
	})

	t.Run("search finds the notebook", func(t *testing.T) {
		summaries, err := searchNotebooks(ctx, SearchNotebooksParams{Query: title})
		require.NoError(t, err)

		found := false
		for _, summary := range summaries {
			if summary.UID == uid {
				found = true
			}
		}
		assert.True(t, found, "expected notebook %s in the search results", uid)
	})

	t.Run("update replaces the spec and keeps metadata", func(t *testing.T) {
		body, err := getNotebookByUID(ctx, GetNotebookByUIDParams{UID: uid})
		require.NoError(t, err)

		var nb notebookResource
		require.NoError(t, json.Unmarshal(body, &nb))

		var spec map[string]any
		require.NoError(t, json.Unmarshal(nb.Spec, &spec))
		updatedTitle := title + " (updated)"
		spec["title"] = updatedTitle

		updated, err := updateNotebook(ctx, UpdateNotebookParams{
			UID:                     uid,
			Spec:                    spec,
			ExpectedResourceVersion: nb.Metadata.ResourceVersion,
		})
		require.NoError(t, err)

		var updatedResource notebookResource
		require.NoError(t, json.Unmarshal(updated, &updatedResource))

		var updatedSpec notebookSpecFields
		require.NoError(t, json.Unmarshal(updatedResource.Spec, &updatedSpec))
		assert.Equal(t, updatedTitle, updatedSpec.Title)

		// Grafana stamps grafana.app/updatedTimestamp on every write, so compare
		// the annotation a lost metadata block would drop: the creator.
		require.NotEmpty(t, nb.Metadata.Annotations["grafana.app/createdBy"])
		assert.Equal(t, nb.Metadata.Labels, updatedResource.Metadata.Labels)
		assert.Equal(t, nb.Metadata.Annotations["grafana.app/createdBy"], updatedResource.Metadata.Annotations["grafana.app/createdBy"])
	})

	t.Run("update applies patch operations and keeps metadata", func(t *testing.T) {
		body, err := getNotebookByUID(ctx, GetNotebookByUIDParams{UID: uid})
		require.NoError(t, err)

		var nb notebookResource
		require.NoError(t, json.Unmarshal(body, &nb))
		var before map[string]any
		require.NoError(t, json.Unmarshal(nb.Spec, &before))
		cellsBefore := before["layout"].(map[string]any)["spec"].(map[string]any)["cells"].([]any)

		patchedTitle := title + " (patched)"
		updated, err := updateNotebook(ctx, UpdateNotebookParams{
			UID: uid,
			Operations: []NotebookPatchOperation{
				{Op: "replace", Path: "$.title", Value: patchedTitle},
				{Op: "add", Path: "$.elements.markdown-patched", Value: map[string]any{
					"kind": "Cell",
					"spec": map[string]any{
						"content": map[string]any{"kind": "Markdown", "spec": map[string]any{"text": "Added by a patch."}},
					},
				}},
				{Op: "add", Path: "$.layout.spec.cells/-", Value: map[string]any{
					"kind": "NotebookLayoutItem",
					"spec": map[string]any{
						"element": map[string]any{"kind": "ElementReference", "name": "markdown-patched"},
						"source":  "user",
					},
				}},
			},
			ExpectedResourceVersion: nb.Metadata.ResourceVersion,
		})
		require.NoError(t, err)

		var updatedResource notebookResource
		require.NoError(t, json.Unmarshal(updated, &updatedResource))
		var after map[string]any
		require.NoError(t, json.Unmarshal(updatedResource.Spec, &after))

		assert.Equal(t, patchedTitle, after["title"])
		assert.Contains(t, after["elements"], "markdown-patched")
		cellsAfter := after["layout"].(map[string]any)["spec"].(map[string]any)["cells"].([]any)
		require.Len(t, cellsAfter, len(cellsBefore)+1)
		last := cellsAfter[len(cellsAfter)-1].(map[string]any)["spec"].(map[string]any)["element"].(map[string]any)
		assert.Equal(t, "markdown-patched", last["name"])

		// Grafana stamps grafana.app/updatedTimestamp on every write, so compare
		// the annotation a lost metadata block would drop: the creator.
		require.NotEmpty(t, nb.Metadata.Annotations["grafana.app/createdBy"])
		assert.Equal(t, nb.Metadata.Labels, updatedResource.Metadata.Labels)
		assert.Equal(t, nb.Metadata.Annotations["grafana.app/createdBy"], updatedResource.Metadata.Annotations["grafana.app/createdBy"])
	})

	// markdownElement returns the notebook's current resourceVersion and the name
	// of a markdown element that a layout cell shows.
	markdownElement := func(t *testing.T) (resourceVersion, name string) {
		t.Helper()
		body, err := getNotebookByUID(ctx, GetNotebookByUIDParams{UID: uid})
		require.NoError(t, err)
		var nb notebookResource
		require.NoError(t, json.Unmarshal(body, &nb))
		var spec map[string]any
		require.NoError(t, json.Unmarshal(nb.Spec, &spec))
		referenced, _ := notebookReferences(spec)
		for elementName, element := range safeObject(spec, "elements") {
			content := safeObject(safeObject(asObject(element), "spec"), "content")
			if content["kind"] == "Markdown" && referenced[elementName] {
				return nb.Metadata.ResourceVersion, elementName
			}
		}
		t.Fatalf("notebook %s has no markdown cell", uid)
		return "", ""
	}
	requireUnchanged := func(t *testing.T, resourceVersion string) {
		t.Helper()
		after, _ := markdownElement(t)
		assert.Equal(t, resourceVersion, after, "a rejected update must not write the notebook")
	}

	t.Run("update rejects a patch that leaves a cell without its element", func(t *testing.T) {
		resourceVersion, name := markdownElement(t)
		_, err := updateNotebook(ctx, UpdateNotebookParams{
			UID:        uid,
			Operations: []NotebookPatchOperation{{Op: "remove", Path: "$.elements." + name}},
		})
		require.ErrorContains(t, err, "cells reference elements that do not exist ("+name+")")
		requireUnchanged(t, resourceVersion)
	})

	t.Run("update rejects a field Grafana would drop", func(t *testing.T) {
		resourceVersion, name := markdownElement(t)
		path := "$.elements." + name + ".spec.content.spec.txt"
		_, err := updateNotebook(ctx, UpdateNotebookParams{
			UID:        uid,
			Operations: []NotebookPatchOperation{{Op: "replace", Path: path, Value: "a typo for text"}},
		})
		require.ErrorContains(t, err, "Grafana does not know these fields and would drop them: "+path)
		requireUnchanged(t, resourceVersion)
	})

	t.Run("render exports a PDF", func(t *testing.T) {
		result, err := renderNotebookPDF(ctx, RenderNotebookPDFParams{UID: uid, Theme: "light"})
		require.NoError(t, err)

		require.Len(t, result.Content, 2)
		resource, ok := result.Content[1].(*mcp.EmbeddedResource)
		require.True(t, ok)
		assert.Equal(t, "application/pdf", resource.Resource.MIMEType)
		assert.True(t, bytes.HasPrefix(resource.Resource.Blob, []byte("%PDF-")), "expected a real PDF, got %q", string(resource.Resource.Blob[:min(16, len(resource.Resource.Blob))]))
	})

	t.Run("delete removes the notebook", func(t *testing.T) {
		msg, err := deleteNotebook(ctx, DeleteNotebookParams{UID: uid})
		require.NoError(t, err)
		assert.Equal(t, fmt.Sprintf("Notebook %s deleted successfully", uid), msg)

		_, err = getNotebookByUID(ctx, GetNotebookByUIDParams{UID: uid})
		require.Error(t, err)
		require.ErrorContains(t, err, "HTTP 404")

		// The notebook is gone, so cleanup has nothing left to delete.
		uid = ""
	})
}
