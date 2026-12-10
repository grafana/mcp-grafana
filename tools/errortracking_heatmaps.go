package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const errorTrackingHeatmapsReadDescription = `Read Grafana Error Tracking heatmaps: event counts of a set of projects, per value of one custom field and per UTC day or hour. Every operation but 'list' takes heatmap (ID or name).

Operations:
- 'list': list heatmaps.
- 'get': one heatmap's custom field, window and projects.
- 'data': the heatmap's cells (bucket, value, eventCount) per day of its window, which ends yesterday, or per hour of one day. Keeps the 50 values with the most events; value "" counts events without custom fields.
- 'breakdown': how one cell's count for value between start and end splits across the heatmap's projects.`

const errorTrackingHeatmapsWriteDescription = `Create, update and delete Grafana Error Tracking heatmaps.

Operations:
- 'create': create a heatmap. Requires name, custom_field_key, window_days and projects.
- 'update': change a heatmap's name, custom_field_key, window_days or projects; projects replaces the whole set.
- 'delete': delete a heatmap.`

type ErrorTrackingHeatmapsReadParams struct {
	Operation string `json:"operation" jsonschema:"required,enum=list,enum=get,enum=data,enum=breakdown,description=The operation to perform"`
	Heatmap   string `json:"heatmap,omitempty" jsonschema:"description=Heatmap ID or name (every operation but 'list')"`
	Day       string `json:"day,omitempty" jsonschema:"description=One UTC day for hourly cells in 'data'\\, like 2026-11-16; the window's days when empty"`
	Start     string `json:"start,omitempty" jsonschema:"description=Cell start for 'breakdown': RFC3339 or relative like 'now-24h'"`
	End       string `json:"end,omitempty" jsonschema:"description=Cell end for 'breakdown': RFC3339 or relative like 'now'"`
	Value     string `json:"value,omitempty" jsonschema:"description=Custom field value of the cell for 'breakdown'; empty for events without custom fields"`
}

type ErrorTrackingHeatmapsWriteParams struct {
	Operation      string   `json:"operation" jsonschema:"required,enum=create,enum=update,enum=delete,description=The operation to perform"`
	Heatmap        string   `json:"heatmap,omitempty" jsonschema:"description=Heatmap ID or name (required for 'update' and 'delete')"`
	Name           *string  `json:"name,omitempty" jsonschema:"description=Heatmap name\\, unique ignoring case"`
	CustomFieldKey *string  `json:"custom_field_key,omitempty" jsonschema:"description=The custom field key whose values are the rows"`
	WindowDays     *int     `json:"window_days,omitempty" jsonschema:"description=Days in the window\\, 1 to 90"`
	Projects       []string `json:"projects,omitempty" jsonschema:"description=Project IDs or names"`
}

func errorTrackingHeatmapID(ctx context.Context, heatmap string) (int64, error) {
	heatmap = strings.TrimSpace(heatmap)
	if id, err := strconv.ParseInt(heatmap, 10, 64); err == nil && id > 0 {
		return id, nil
	}
	if heatmap == "" {
		return 0, errors.New("heatmap is required")
	}
	var out struct {
		Heatmaps []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"heatmaps"`
	}
	if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &out, "heatmaps"); err != nil {
		return 0, err
	}
	for _, h := range out.Heatmaps {
		if strings.EqualFold(h.Name, heatmap) {
			return h.ID, nil
		}
	}
	return 0, fmt.Errorf("error tracking: no heatmap is named %q", heatmap)
}

func errorTrackingHeatmapsRead(ctx context.Context, args ErrorTrackingHeatmapsReadParams) (any, error) {
	var out json.RawMessage
	if args.Operation == "list" {
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &out, "heatmaps"); err != nil {
			return nil, err
		}
		return out, nil
	}

	query := url.Values{}
	var route []any
	switch args.Operation {
	case "get":
	case "data":
		day, err := parseStartTime(args.Day)
		if err != nil {
			return nil, fmt.Errorf("day: %w", err)
		}
		if !day.IsZero() {
			query.Set("day", day.UTC().Format(time.RFC3339))
		}
		route = []any{"data"}
	case "breakdown":
		if err := errorTrackingWindow(query, args.Start, args.End, 0); err != nil {
			return nil, err
		}
		if !query.Has("from") || !query.Has("to") {
			return nil, errors.New("start and end are required for 'breakdown'")
		}
		query.Set("value", args.Value)
		route = []any{"data", "breakdown"}
	default:
		return nil, fmt.Errorf("unknown operation %q", args.Operation)
	}
	id, err := errorTrackingHeatmapID(ctx, args.Heatmap)
	if err != nil {
		return nil, err
	}
	if err := errorTrackingRequest(ctx, http.MethodGet, query, nil, &out, append([]any{"heatmaps", id}, route...)...); err != nil {
		return nil, err
	}
	return out, nil
}

func errorTrackingHeatmapsWrite(ctx context.Context, args ErrorTrackingHeatmapsWriteParams) (any, error) {
	body := struct {
		Name           *string `json:"name,omitempty"`
		CustomFieldKey *string `json:"customFieldKey,omitempty"`
		WindowDays     *int    `json:"windowDays,omitempty"`
		ProjectIDs     []int64 `json:"projectIds,omitempty"`
	}{Name: args.Name, CustomFieldKey: args.CustomFieldKey, WindowDays: args.WindowDays}
	for _, p := range args.Projects {
		id, err := errorTrackingProjectID(ctx, p)
		if err != nil {
			return nil, err
		}
		body.ProjectIDs = append(body.ProjectIDs, id)
	}

	var out json.RawMessage
	if args.Operation == "create" {
		if err := errorTrackingRequest(ctx, http.MethodPost, nil, body, &out, "heatmaps"); err != nil {
			return nil, err
		}
		return out, nil
	}
	method := map[string]string{"update": http.MethodPatch, "delete": http.MethodDelete}[args.Operation]
	if method == "" {
		return nil, fmt.Errorf("unknown operation %q", args.Operation)
	}
	id, err := errorTrackingHeatmapID(ctx, args.Heatmap)
	if err != nil {
		return nil, err
	}
	var payload any
	if method == http.MethodPatch {
		payload = body
	}
	if err := errorTrackingRequest(ctx, method, nil, payload, &out, "heatmaps", id); err != nil {
		return nil, err
	}
	return out, nil
}

var ErrorTrackingHeatmapsRead = mcpgrafana.MustTool(
	"error_tracking_heatmaps_read",
	errorTrackingHeatmapsReadDescription,
	errorTrackingHeatmapsRead,
	mcpgrafana.WithTitleAnnotation("Read Error Tracking heatmaps"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(
		"plugins.app:access",
		"error-tracking.ext.grafana.app/heatmaps:get",
		"error-tracking.ext.grafana.app/heatmaps:list",
	),
)

var ErrorTrackingHeatmapsWrite = mcpgrafana.MustTool(
	"error_tracking_heatmaps_write",
	errorTrackingHeatmapsWriteDescription,
	errorTrackingHeatmapsWrite,
	mcpgrafana.WithTitleAnnotation("Write Error Tracking heatmaps"),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(true),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(
		"plugins.app:access",
		"error-tracking.ext.grafana.app/projects:list",
		"error-tracking.ext.grafana.app/heatmaps:list",
		"error-tracking.ext.grafana.app/heatmaps:create",
		"error-tracking.ext.grafana.app/heatmaps:patch",
		"error-tracking.ext.grafana.app/heatmaps:delete",
	),
)
