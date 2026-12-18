package tools

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/grafana/grafana-openapi-client-go/client/annotations"
	"github.com/grafana/grafana-openapi-client-go/models"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// GetAnnotationsInput filters annotation search.
type GetAnnotationsInput struct {
	From         *int64   `json:"from,omitempty" jsonschema:"description=Epoch ms start time"`
	To           *int64   `json:"to,omitempty" jsonschema:"description=Epoch ms end time"`
	Limit        *int64   `json:"limit,omitempty" jsonschema:"description=Max results default 100"`
	AlertUID     *string  `json:"alertUid,omitempty" jsonschema:"description=Filter by alert UID"`
	DashboardUID *string  `json:"dashboardUid,omitempty" jsonschema:"description=Filter by dashboard UID"`
	PanelID      *int64   `json:"panelId,omitempty" jsonschema:"description=Filter by panel ID"`
	UserID       *int64   `json:"userId,omitempty" jsonschema:"description=Filter by creator user ID"`
	Type         *string  `json:"type,omitempty" jsonschema:"description=annotation or alert"`
	Tags         []string `json:"tags,omitempty" jsonschema:"description=Filter by tags. Multiple tags allowed; use matchAny to control AND/OR logic"`
	MatchAny     *bool    `json:"matchAny,omitempty" jsonschema:"description=If true\\, match any tag (OR). If false\\, match all tags (AND). Default: false"`
}

// getAnnotations retrieves Grafana annotations using filters.
func getAnnotations(ctx context.Context, args GetAnnotationsInput) (*annotations.GetAnnotationsOK, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)

	req := annotations.GetAnnotationsParams{
		From:         args.From,
		To:           args.To,
		Limit:        args.Limit,
		AlertUID:     args.AlertUID,
		DashboardUID: args.DashboardUID,
		PanelID:      args.PanelID,
		UserID:       args.UserID,
		Type:         args.Type,
		Tags:         args.Tags,
		MatchAny:     args.MatchAny,
		Context:      ctx,
	}

	resp, err := c.Annotations.GetAnnotations(&req)
	if err != nil {
		return nil, fmt.Errorf("get annotations: %w", err)
	}

	return resp, nil
}

var GetAnnotationsTool = mcpgrafana.MustTool(
	"get_annotations",
	"Fetch Grafana annotations using filters such as dashboard UID, time range and tags.",
	getAnnotations,
	mcpgrafana.WithTitleAnnotation("Get Annotations"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions("annotations:read"),
)

// CreateAnnotationInput creates a new annotation, optionally in Graphite format.
type CreateAnnotationInput struct {
	DashboardUID string         `json:"dashboardUid,omitempty" jsonschema:"description=Dashboard UID"`
	PanelID      int64          `json:"panelId,omitempty"      jsonschema:"description=Panel ID"`
	Time         int64          `json:"time,omitempty"         jsonschema:"description=Start time epoch ms"`
	TimeEnd      int64          `json:"timeEnd,omitempty"      jsonschema:"description=End time epoch ms"`
	Tags         []string       `json:"tags,omitempty"         jsonschema:"description=Optional list of tags"`
	Text         string         `json:"text,omitempty"         jsonschema:"description=Annotation text (required unless format is graphite)"`
	Data         map[string]any `json:"data,omitempty"         jsonschema:"description=Optional JSON payload"`

	// Graphite-specific fields
	Format       string `json:"format,omitempty"       jsonschema:"enum=graphite,description=Set to 'graphite' to create a Graphite-format annotation"`
	What         string `json:"what,omitempty"          jsonschema:"description=Annotation text for Graphite format (required when format is graphite)"`
	When         int64  `json:"when,omitempty"          jsonschema:"description=Epoch ms timestamp for Graphite format"`
	GraphiteData string `json:"graphiteData,omitempty"  jsonschema:"description=Optional string payload for Graphite format"`
}

// createAnnotation sends a POST request to create a Grafana annotation.
// If Format is "graphite", it creates a Graphite-format annotation instead.
func createAnnotation(ctx context.Context, args CreateAnnotationInput) (any, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)

	if args.Format == "graphite" {
		if args.What == "" {
			return nil, fmt.Errorf("'what' is required when format is 'graphite'")
		}
		req := &models.PostGraphiteAnnotationsCmd{
			What: args.What,
			When: args.When / 1000, // the Graphite endpoint takes epoch seconds
			Tags: args.Tags,
			Data: args.GraphiteData,
		}
		resp, err := c.Annotations.PostGraphiteAnnotationWithParams(
			annotations.NewPostGraphiteAnnotationParamsWithContext(ctx).WithBody(req),
		)
		if err != nil {
			return nil, fmt.Errorf("create graphite annotation: %w", err)
		}
		return resp, nil
	}

	if args.Text == "" {
		return nil, fmt.Errorf("'text' is required for standard annotations")
	}

	req := models.PostAnnotationsCmd{
		DashboardUID: args.DashboardUID,
		PanelID:      args.PanelID,
		Time:         args.Time,
		TimeEnd:      args.TimeEnd,
		Tags:         args.Tags,
		Text:         &args.Text,
		Data:         args.Data,
	}

	resp, err := c.Annotations.PostAnnotationWithParams(
		annotations.NewPostAnnotationParamsWithContext(ctx).WithBody(&req),
	)
	if err != nil {
		return nil, fmt.Errorf("create annotation: %w", err)
	}

	return resp, nil
}

var CreateAnnotationTool = mcpgrafana.MustTool(
	"create_annotation",
	"Create a new annotation on a dashboard or panel. Set format to 'graphite' and provide 'what' for Graphite-format annotations.",
	createAnnotation,
	mcpgrafana.WithTitleAnnotation("Create Annotation"),
	mcpgrafana.WithIdempotentHintAnnotation(false),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions("annotations:create"),
)

// createAnnotationNoChartNote tells the model that charts rendered by render_grafana_app
// do not display newly created annotations (viz-contract rule tool.80).
const createAnnotationNoChartNote = "The charts of this conversation do not show the annotation."

// withCreateAnnotationChartNote wraps CreateAnnotationTool so successful results append
// createAnnotationNoChartNote as a trailing text item without changing the tool schema,
// description, hints, or error responses.
func withCreateAnnotationChartNote(tool mcpgrafana.Tool) mcpgrafana.Tool {
	base := tool.Handler
	tool.Handler = func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := base(ctx, req)
		if err != nil || res == nil || res.IsError {
			return res, err
		}
		out := *res
		out.Content = append(slices.Clone(res.Content), &mcp.TextContent{Text: createAnnotationNoChartNote})
		return &out, nil
	}
	return tool
}

// UpdateAnnotationInput updates only the provided fields of an annotation (PATCH semantics).
type UpdateAnnotationInput struct {
	ID      int64          `json:"id"                     jsonschema:"description=Annotation ID to update"`
	Text    *string        `json:"text,omitempty"         jsonschema:"description=New annotation text"`
	Time    *int64         `json:"time,omitempty"         jsonschema:"description=New start time epoch ms"`
	TimeEnd *int64         `json:"timeEnd,omitempty"      jsonschema:"description=New end time epoch ms"`
	Tags    []string       `json:"tags,omitempty"         jsonschema:"description=Tags to replace existing tags"`
	Data    map[string]any `json:"data,omitempty"         jsonschema:"description=Optional JSON payload"`
}

// updateAnnotation updates an annotation using PATCH semantics — only provided fields are modified.
func updateAnnotation(ctx context.Context, args UpdateAnnotationInput) (*annotations.PatchAnnotationOK, error) {
	// A call that omits id would patch /api/annotations/0, which Grafana
	// answers with an error that reads as a real access problem.
	if args.ID <= 0 {
		return nil, fmt.Errorf("update annotation: id is required and must be positive, got %d", args.ID)
	}

	c := mcpgrafana.GrafanaClientFromContext(ctx)
	id := strconv.FormatInt(args.ID, 10)

	body := &models.PatchAnnotationsCmd{}

	if args.Text != nil {
		body.Text = *args.Text
	}
	if args.Time != nil {
		body.Time = *args.Time
	}
	if args.TimeEnd != nil {
		body.TimeEnd = *args.TimeEnd
	}
	if args.Tags != nil {
		body.Tags = args.Tags
	}
	if args.Data != nil {
		body.Data = args.Data
	}

	resp, err := c.Annotations.PatchAnnotationWithParams(
		annotations.NewPatchAnnotationParamsWithContext(ctx).WithAnnotationID(id).WithBody(body),
	)
	if err != nil {
		return nil, fmt.Errorf("update annotation: %w", err)
	}
	return resp, nil
}

var UpdateAnnotationTool = mcpgrafana.MustTool(
	"update_annotation",
	"Updates the provided properties of an annotation by ID. Only fields included in the request are modified; omitted fields are left unchanged.",
	updateAnnotation,
	mcpgrafana.WithTitleAnnotation("Update Annotation"),
	mcpgrafana.WithIdempotentHintAnnotation(false),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(true),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	// Grafana finds the annotation through a search filtered by
	// annotations:read before checking annotations:write; without read it
	// answers 404.
	mcpgrafana.RequiresPermissions("annotations:read", "annotations:write"),
)

// DeleteAnnotationInput identifies the annotation to delete.
type DeleteAnnotationInput struct {
	ID int64 `json:"id" jsonschema:"required,description=Annotation ID to delete"`
}

// deleteAnnotation permanently removes an annotation by ID.
func deleteAnnotation(ctx context.Context, args DeleteAnnotationInput) (*annotations.DeleteAnnotationByIDOK, error) {
	// The jsonschema "required" is advisory — nothing rejects a call that omits
	// id, and Grafana answers the resulting /api/annotations/0 with a permission
	// error that reads as a real access problem. Say what is actually wrong.
	if args.ID <= 0 {
		return nil, fmt.Errorf("delete annotation: id is required and must be positive, got %d", args.ID)
	}

	c := mcpgrafana.GrafanaClientFromContext(ctx)
	id := strconv.FormatInt(args.ID, 10)

	resp, err := c.Annotations.DeleteAnnotationByIDWithParams(
		annotations.NewDeleteAnnotationByIDParamsWithContext(ctx).WithAnnotationID(id),
	)
	if err != nil {
		return nil, fmt.Errorf("delete annotation: %w", err)
	}
	return resp, nil
}

var DeleteAnnotationTool = mcpgrafana.MustTool(
	"delete_annotation",
	"Permanently delete an annotation by ID. The annotation cannot be recovered afterwards.",
	deleteAnnotation,
	mcpgrafana.WithTitleAnnotation("Delete Annotation"),
	mcpgrafana.WithIdempotentHintAnnotation(false),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(true),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions("annotations:delete"),
)

// GetAnnotationTagsInput defines filters for retrieving annotation tags.
type GetAnnotationTagsInput struct {
	Tag   *string `json:"tag,omitempty"   jsonschema:"description=Optional filter by tag name"`
	Limit *int64  `json:"limit,omitempty" jsonschema:"minimum=1,description=Max results\\, default 100"`
}

func getAnnotationTags(ctx context.Context, args GetAnnotationTagsInput) (*annotations.GetAnnotationTagsOK, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)

	var limitStr *string
	if args.Limit != nil {
		s := strconv.FormatInt(*args.Limit, 10)
		limitStr = &s
	}

	req := annotations.GetAnnotationTagsParams{
		Tag:     args.Tag,
		Limit:   limitStr,
		Context: ctx,
	}

	resp, err := c.Annotations.GetAnnotationTags(&req)
	if err != nil {
		return nil, fmt.Errorf("get annotation tags: %w", err)
	}

	return resp, nil
}

var GetAnnotationTagsTool = mcpgrafana.MustTool(
	"get_annotation_tags",
	"Returns annotation tags with optional filtering by tag name. Only the provided filters are applied.",
	getAnnotationTags,
	mcpgrafana.WithTitleAnnotation("Get Annotation Tags"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions("annotations:read"),
)
