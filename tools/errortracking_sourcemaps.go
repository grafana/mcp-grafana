package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const errorTrackingSourcemapsReadDescription = `List Grafana Error Tracking source maps and check their function name builds.

Operations:
- 'list': a project's source maps, newest first, as release, file and upload time. A page cut at limit has no next_cursor; narrow it with release.
- 'status': each file of a release with its names build state (waiting, ready, failed or none) and the reason of a failure.

Read-only: does not upload or delete source maps.`

type ErrorTrackingSourcemapsReadParams struct {
	Operation string `json:"operation" jsonschema:"required,enum=list,enum=status,description=The operation to perform"`
	Project   string `json:"project" jsonschema:"required,description=Project ID or name"`
	Release   string `json:"release,omitempty" jsonschema:"description=Exact release name (required for 'status')"`
	Limit     int    `json:"limit,omitempty" jsonschema:"description=Source maps per 'list' call (default 100\\, max 1000)"`
	Cursor    string `json:"cursor,omitempty" jsonschema:"description=next_cursor of the previous 'list' call"`
}

type errorTrackingSourcemapsPage struct {
	Sourcemaps []json.RawMessage `json:"sourcemaps"`
	NextCursor string            `json:"next_cursor,omitempty"`
	Truncated  bool              `json:"truncated"`
}

type errorTrackingSourcemapsStatus struct {
	Release string            `json:"release"`
	Files   []json.RawMessage `json:"files"`
}

func errorTrackingSourcemapsRead(ctx context.Context, args ErrorTrackingSourcemapsReadParams) (any, error) {
	if args.Operation != "list" && args.Operation != "status" {
		return nil, fmt.Errorf("unknown operation %q, must be one of: list, status", args.Operation)
	}
	if args.Operation == "status" && args.Release == "" {
		return nil, fmt.Errorf("release is required for 'status'")
	}
	project, err := errorTrackingProjectID(ctx, args.Project)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	if args.Release != "" {
		query.Set("release", args.Release)
	}

	if args.Operation == "status" {
		var out errorTrackingSourcemapsStatus
		if err := errorTrackingRequest(ctx, http.MethodGet, query, nil, &out, "projects", project, "sourcemaps", "status"); err != nil {
			return nil, err
		}
		out.Release = args.Release
		return out, nil
	}

	if args.Cursor != "" {
		query.Set("cursor", args.Cursor)
	}
	var page struct {
		Sourcemaps []json.RawMessage `json:"sourcemaps"`
		NextCursor string            `json:"nextCursor"`
	}
	if err := errorTrackingRequest(ctx, http.MethodGet, query, nil, &page, "projects", project, "sourcemaps"); err != nil {
		return nil, err
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 100
	}
	if len(page.Sourcemaps) > limit {
		return errorTrackingSourcemapsPage{Sourcemaps: page.Sourcemaps[:limit], Truncated: true}, nil
	}
	return errorTrackingSourcemapsPage{Sourcemaps: page.Sourcemaps, NextCursor: page.NextCursor, Truncated: page.NextCursor != ""}, nil
}

var ErrorTrackingSourcemapsRead = mcpgrafana.MustTool(
	"error_tracking_sourcemaps_read",
	errorTrackingSourcemapsReadDescription,
	errorTrackingSourcemapsRead,
	mcpgrafana.WithTitleAnnotation("Read Error Tracking source maps"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(errorTrackingRead...),
)
