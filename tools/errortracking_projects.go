package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const errorTrackingProjectsReadDescription = `Read Grafana Error Tracking projects and what their events carry. Every operation but 'list' takes project (ID or name).

Operations:
- 'list': list projects.
- 'get': one project with its DSN and stats.
- 'timeline': the project's event counts over time; start and end default to the last 24h.
- 'list_releases': releases with first and last seen and event counts, newest first.
- 'get_release_status': a release (release, or the newest) with its regressed, new and busiest errors.
- 'list_environments': environments with first and last seen and event counts.
- 'list_transactions': transactions with error and event counts.
- 'list_fields': custom field keys with value, error and event counts.
- 'list_field_values': the values of one custom field key.

Lists return at most 100 rows; truncated is true when more exist.`

const errorTrackingProjectsWriteDescription = `Create and update Grafana Error Tracking projects.

Operations:
- 'create': create a project. Requires name.
- 'update': change a project's name, description or source_repo_url. Requires project (ID or name) and at least one of them; an empty string clears description or source_repo_url.

Returns the project with its DSN.`

type ErrorTrackingProjectsReadParams struct {
	Operation string `json:"operation" jsonschema:"required,enum=list,enum=get,enum=timeline,enum=list_releases,enum=get_release_status,enum=list_environments,enum=list_transactions,enum=list_fields,enum=list_field_values,description=The operation to perform"`
	Project   string `json:"project,omitempty" jsonschema:"description=Project ID or name (every operation but 'list')"`
	Start     string `json:"start,omitempty" jsonschema:"description=Window start: RFC3339 or relative like 'now-24h'"`
	End       string `json:"end,omitempty" jsonschema:"description=Window end: RFC3339 or relative like 'now'"`
	Bucket    string `json:"bucket,omitempty" jsonschema:"enum=5m,enum=15m,enum=1h,enum=1d,description=Timeline bucket width; picked from the window when empty"`
	Release   string `json:"release,omitempty" jsonschema:"description=Exact release name for 'get_release_status'; the newest release when empty"`
	Limit     int    `json:"limit,omitempty" jsonschema:"description=Errors per section for 'get_release_status' (default 10\\, max 50)"`
	Key       string `json:"key,omitempty" jsonschema:"description=Custom field key (required for 'list_field_values')"`
	Prefix    string `json:"prefix,omitempty" jsonschema:"description=Keep only values starting with this for 'list_field_values'"`
}

type ErrorTrackingProjectsWriteParams struct {
	Operation     string  `json:"operation" jsonschema:"required,enum=create,enum=update,description=The operation to perform"`
	Project       string  `json:"project,omitempty" jsonschema:"description=Project ID or name (required for 'update')"`
	Name          *string `json:"name,omitempty" jsonschema:"description=Project name (required for 'create')"`
	Description   *string `json:"description,omitempty" jsonschema:"description=Project description"`
	SourceRepoURL *string `json:"source_repo_url,omitempty" jsonschema:"description=HTTP(S) URL of the project's source repository"`
}

type errorTrackingProjectsProject struct {
	ID                     int64   `json:"id"`
	Name                   string  `json:"name"`
	Description            string  `json:"description"`
	SourceRepoURL          string  `json:"sourceRepoUrl"`
	DSN                    string  `json:"dsn,omitempty"`
	SourceMapUploadURL     string  `json:"sourceMapUploadUrl"`
	CreatedAt              string  `json:"createdAt"`
	IngestKeyRotatedAt     *string `json:"ingestKeyRotatedAt,omitempty"`
	PreviousIngestKeyUntil *string `json:"previousIngestKeyUntil,omitempty"`
	Stats                  struct {
		OpenErrors      int64   `json:"openErrors"`
		RegressedErrors int64   `json:"regressedErrors"`
		EventsLast24h   int64   `json:"eventsLast24h"`
		LastEventAt     *string `json:"lastEventAt,omitempty"`
		DailyEvents     []struct {
			Day        string `json:"day"`
			EventCount int64  `json:"eventCount"`
		} `json:"dailyEvents"`
	} `json:"stats"`
}

type errorTrackingProjectsRelease struct {
	Release    string `json:"release"`
	FirstSeen  string `json:"firstSeen"`
	LastSeen   string `json:"lastSeen"`
	EventCount int64  `json:"eventCount"`
}

func errorTrackingProjectsRead(ctx context.Context, args ErrorTrackingProjectsReadParams) (any, error) {
	switch args.Operation {
	case "list":
		var out struct {
			Projects []errorTrackingProjectsProject `json:"projects"`
		}
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &out, "projects"); err != nil {
			return nil, err
		}
		truncated := len(out.Projects) > 100
		out.Projects = out.Projects[:min(len(out.Projects), 100)]
		for i := range out.Projects {
			out.Projects[i].DSN = ""
		}
		return map[string]any{"projects": out.Projects, "truncated": truncated}, nil
	case "list_field_values":
		if args.Key == "" {
			return nil, errors.New("key is required for 'list_field_values'")
		}
	case "get", "get_release_status", "list_transactions":
		args.Start, args.End = "", ""
	case "timeline", "list_releases", "list_environments", "list_fields":
	default:
		return nil, fmt.Errorf("unknown operation %q", args.Operation)
	}

	query := url.Values{}
	fallback := time.Duration(0)
	if args.Operation == "timeline" {
		fallback = 24 * time.Hour
	}
	if err := errorTrackingWindow(query, args.Start, args.End, fallback); err != nil {
		return nil, err
	}
	id, err := errorTrackingProjectID(ctx, args.Project)
	if err != nil {
		return nil, err
	}

	switch args.Operation {
	case "get":
		var out errorTrackingProjectsProject
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &out, "projects", id); err != nil {
			return nil, err
		}
		return out, nil
	case "timeline":
		if args.Bucket != "" {
			query.Set("bucket", args.Bucket)
		}
		var out json.RawMessage
		if err := errorTrackingRequest(ctx, http.MethodGet, query, nil, &out, "projects", id, "timeline"); err != nil {
			return nil, err
		}
		return out, nil
	case "get_release_status":
		limit := min(args.Limit, 50)
		if limit <= 0 {
			limit = 10
		}
		var list struct {
			Releases []errorTrackingProjectsRelease `json:"releases"`
		}
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &list, "projects", id, "releases"); err != nil {
			return nil, err
		}
		if len(list.Releases) == 0 {
			return nil, errors.New("the project has no releases yet")
		}
		release := list.Releases[0]
		if args.Release != "" {
			i := slices.IndexFunc(list.Releases, func(r errorTrackingProjectsRelease) bool { return r.Release == args.Release })
			if i < 0 {
				return nil, fmt.Errorf("release %q is not among the project's latest 100 releases", args.Release)
			}
			release = list.Releases[i]
		}

		sections := map[string]url.Values{
			"regressed": {"status": {"regressed"}, "regressedFrom": {release.FirstSeen}, "sort": {"lastSeen"}},
			"new":       {"status": {"open"}, "reviewed": {"false"}, "firstSeenFrom": {release.FirstSeen}, "sort": {"lastSeen"}},
			"busiest":   {"release": {release.Release}, "from": {release.FirstSeen}, "sort": {"eventsInRange"}},
		}
		out := map[string]any{"release": release}
		for section, q := range sections {
			q.Set("limit", strconv.Itoa(limit+1))
			var page struct {
				Project    json.RawMessage   `json:"project"`
				Errors     []json.RawMessage `json:"errors"`
				NextCursor string            `json:"nextCursor"`
			}
			if err := errorTrackingRequest(ctx, http.MethodGet, q, nil, &page, "projects", id, "errors"); err != nil {
				return nil, err
			}
			out["project"] = page.Project
			out[section] = map[string]any{
				"errors":    page.Errors[:min(len(page.Errors), limit)],
				"truncated": len(page.Errors) > limit || page.NextCursor != "",
			}
		}
		return out, nil
	case "list_releases":
		return errorTrackingProjectsLookup(ctx, query, "releases", id, "releases")
	case "list_environments":
		return errorTrackingProjectsLookup(ctx, query, "environments", id, "environments")
	case "list_transactions":
		return errorTrackingProjectsLookup(ctx, nil, "transactions", id, "transactions")
	case "list_fields":
		return errorTrackingProjectsLookup(ctx, query, "keys", id, "customFields")
	}
	query.Set("key", args.Key)
	if args.Prefix != "" {
		query.Set("prefix", args.Prefix)
	}
	return errorTrackingProjectsLookup(ctx, query, "values", id, "customFields", "values")
}

func errorTrackingProjectsLookup(ctx context.Context, query url.Values, key string, id int64, path ...any) (map[string]any, error) {
	var out map[string]json.RawMessage
	if err := errorTrackingRequest(ctx, http.MethodGet, query, nil, &out, append([]any{"projects", id}, path...)...); err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(out[key], &rows); err != nil {
		return nil, fmt.Errorf("error tracking: decode %s: %w", key, err)
	}
	result := map[string]any{"truncated": len(rows) >= 100}
	for k, v := range out {
		result[k] = v
	}
	return result, nil
}

func errorTrackingProjectsWrite(ctx context.Context, args ErrorTrackingProjectsWriteParams) (any, error) {
	body := struct {
		Name          *string `json:"name,omitempty"`
		Description   *string `json:"description,omitempty"`
		SourceRepoURL *string `json:"sourceRepoUrl,omitempty"`
	}{args.Name, args.Description, args.SourceRepoURL}
	var out errorTrackingProjectsProject
	switch args.Operation {
	case "create":
		if args.Name == nil || *args.Name == "" {
			return nil, errors.New("name is required for 'create'")
		}
		if err := errorTrackingRequest(ctx, http.MethodPost, nil, body, &out, "projects"); err != nil {
			return nil, err
		}
		return out, nil
	case "update":
		if args.Name == nil && args.Description == nil && args.SourceRepoURL == nil {
			return nil, errors.New("update needs name, description or source_repo_url")
		}
		id, err := errorTrackingProjectID(ctx, args.Project)
		if err != nil {
			return nil, err
		}
		if err := errorTrackingRequest(ctx, http.MethodPatch, nil, body, &out, "projects", id); err != nil {
			return nil, err
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown operation %q", args.Operation)
}

var ErrorTrackingProjectsRead = mcpgrafana.MustTool(
	"error_tracking_projects_read",
	errorTrackingProjectsReadDescription,
	errorTrackingProjectsRead,
	mcpgrafana.WithTitleAnnotation("Read Error Tracking projects"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(errorTrackingRead...),
)

var ErrorTrackingProjectsWrite = mcpgrafana.MustTool(
	"error_tracking_projects_write",
	errorTrackingProjectsWriteDescription,
	errorTrackingProjectsWrite,
	mcpgrafana.WithTitleAnnotation("Write Error Tracking projects"),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(true),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(
		"plugins.app:access",
		"error-tracking.ext.grafana.app/projects:list",
		"error-tracking.ext.grafana.app/projects:create",
		"error-tracking.ext.grafana.app/projects:patch",
	),
)
