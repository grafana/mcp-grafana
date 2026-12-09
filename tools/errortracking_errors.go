package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-openapi-client-go/client/signed_in_user"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const errorTrackingErrorsReadDescription = `Read Grafana Error Tracking errors with their events, activity and assignees.

Operations:
- 'list': errors of a project, or of all projects without project, then also with each project's event counts per bucket from bucketStart (activity). Its cursor works only with the returned from and to as start and end.
- 'summary': new errors and event counts against the period before, with the filters of 'list'.
- 'get': one error with its history and latest event.
- 'inspect': one error's status, counts, releases and latest event with its trace ID and top frames.
- 'timeline': an error's event counts per bucket.
- 'list_fields': an error's custom field values.
- 'list_activity': an error's status changes and comments.
- 'list_assignees': users assigned to an error.
- 'list_users': users who can be assigned.
- 'list_events': an error's events, or without error_id the latest items the project received with their ingest outcome.
- 'get_event': one event of an error with its payload.

Frame local variables are left out.`

const errorTrackingErrorsWriteDescription = `Change Grafana Error Tracking errors: status, review, assignees and comments.

Operations:
- 'update': set status on up to 100 error_ids, or mark them reviewed; reports changed, skipped or failed per ID. A review cannot be undone.
- 'add_assignee': assign user_uid to an error.
- 'delete_assignee': unassign user_uid from an error.
- 'create_comment': add a comment to an error.
- 'update_comment': edit one of the caller's own comments.
- 'delete_comment': delete one of the caller's own comments.`

type ErrorTrackingErrorsReadParams struct {
	Operation    string   `json:"operation" jsonschema:"required,enum=list,enum=summary,enum=get,enum=inspect,enum=timeline,enum=list_fields,enum=list_activity,enum=list_assignees,enum=list_users,enum=list_events,enum=get_event,description=The operation to perform"`
	Project      string   `json:"project,omitempty" jsonschema:"description=Project ID or name; optional for list and summary"`
	ErrorID      int64    `json:"error_id,omitempty" jsonschema:"description=Error ID"`
	EventID      string   `json:"event_id,omitempty" jsonschema:"description=The SDK's 32-hex eventId (get_event)"`
	Status       string   `json:"status,omitempty" jsonschema:"enum=new,enum=open,enum=regressed,enum=resolved,enum=ignored,enum=all,description=Status filter; open and regressed when empty; new is open and not reviewed and first seen recently"`
	Reviewed     *bool    `json:"reviewed,omitempty" jsonschema:"description=Review state filter (list with a project)"`
	Assignee     string   `json:"assignee,omitempty" jsonschema:"description='me'\\, 'none' or a user UID"`
	Release      string   `json:"release,omitempty" jsonschema:"description=Exact release name; with a project\\, matched against each error's latest event"`
	Environment  string   `json:"environment,omitempty" jsonschema:"description=Exact environment name"`
	CustomFields []string `json:"custom_fields,omitempty" jsonschema:"description=Custom field filters like region:eu-west-1; at most 8 together with environment"`
	Search       string   `json:"search,omitempty" jsonschema:"description=Text search; a name or login in list_users"`
	Sort         string   `json:"sort,omitempty" jsonschema:"enum=last_seen,enum=events,description=List order (default last_seen)"`
	Start        string   `json:"start,omitempty" jsonschema:"description=Start time: RFC 3339 or relative like now-24h"`
	End          string   `json:"end,omitempty" jsonschema:"description=End time: RFC 3339 or relative like now"`
	Bucket       string   `json:"bucket,omitempty" jsonschema:"enum=5m,enum=15m,enum=1h,enum=1d,description=Timeline bucket width"`
	Page         int      `json:"page,omitempty" jsonschema:"description=Page of list_users (default 1)"`
	Limit        int      `json:"limit,omitempty" jsonschema:"description=Rows per call: default 25 in list and 20 elsewhere; at most 100 (50 in list_activity)"`
	Cursor       string   `json:"cursor,omitempty" jsonschema:"description=next_cursor of the previous call"`
}

func (p ErrorTrackingErrorsReadParams) validate() error {
	if p.Limit < 0 || p.Page < 0 || p.ErrorID < 0 {
		return errors.New("limit, page and error_id cannot be negative")
	}
	switch p.Operation {
	case "list", "summary":
		status := p.Status
		if p.Reviewed != nil && (p.Project == "" || p.Operation == "summary") {
			return errors.New("reviewed filtering needs list with a project")
		}
		if p.Reviewed != nil && *p.Reviewed && status == "new" {
			return errors.New("status new means not reviewed, so reviewed=true does not combine with it")
		}
		if p.Assignee == "me" && slices.Contains([]string{"resolved", "ignored", "all"}, status) {
			return errors.New("assignee me works only with status new, open or regressed")
		}
		return nil
	case "list_users", "list_events":
	case "get_event":
		if p.EventID == "" {
			return errors.New("event_id is required for get_event")
		}
		fallthrough
	case "get", "inspect", "timeline", "list_fields", "list_activity", "list_assignees":
		if p.ErrorID <= 0 {
			return fmt.Errorf("error_id is required for %s", p.Operation)
		}
	default:
		return fmt.Errorf("unknown operation %q", p.Operation)
	}
	if p.Project == "" {
		return fmt.Errorf("project is required for %s", p.Operation)
	}
	return nil
}

type errorTrackingErrorsRelease struct {
	Value      string `json:"release"`
	EventCount int64  `json:"eventCount"`
	FirstSeen  string `json:"firstSeen"`
	LastSeen   string `json:"lastSeen"`
}

type errorTrackingErrorsFrame struct {
	Filename    string `json:"filename,omitempty"`
	AbsPath     string `json:"absPath,omitempty"`
	Function    string `json:"function,omitempty"`
	Module      string `json:"module,omitempty"`
	Lineno      int    `json:"lineno,omitempty"`
	Colno       int    `json:"colno,omitempty"`
	InApp       *bool  `json:"inApp,omitempty"`
	ContextLine string `json:"contextLine,omitempty"`
}

func errorTrackingErrorsDrop(raw json.RawMessage, list, field string) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("error tracking: decode response: %w", err)
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, child := range v {
				if items, ok := child.([]any); ok && k == list {
					for _, item := range items {
						if m, ok := item.(map[string]any); ok {
							delete(m, field)
						}
					}
				}
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(v)
	return v, nil
}

func errorTrackingErrorsPaged(out map[string]json.RawMessage, keys ...string) map[string]any {
	res := map[string]any{"truncated": false}
	for _, k := range keys {
		res[k] = out[k]
	}
	var cursor string
	if json.Unmarshal(out["nextCursor"], &cursor) == nil && cursor != "" {
		res["next_cursor"], res["truncated"] = cursor, true
	}
	return res
}

func errorTrackingErrorsRead(ctx context.Context, args ErrorTrackingErrorsReadParams) (any, error) {
	if err := args.validate(); err != nil {
		return nil, err
	}
	var project int64
	var err error
	if args.Project != "" {
		if project, err = errorTrackingProjectID(ctx, args.Project); err != nil {
			return nil, err
		}
	}
	path := []any{"projects", project, "errors", args.ErrorID}
	var raw json.RawMessage

	switch args.Operation {
	case "list", "summary":
		status := args.Status
		q := url.Values{"search": {args.Search}, "release": {args.Release}, "customField": slices.DeleteFunc(slices.Clone(args.CustomFields), func(f string) bool { return f == "" })}
		switch status {
		case "":
			q["status"] = []string{"open", "regressed"}
		case "new", "all":
		default:
			q.Set("status", status)
		}
		if args.Assignee == "none" {
			q.Set("assigned", "false")
		} else if args.Assignee != "me" {
			q.Set("assigneeUser", args.Assignee)
		}
		if args.Operation == "list" {
			q.Set("limit", strconv.Itoa(min(cmp.Or(args.Limit, 25), 100)))
			q.Set("cursor", args.Cursor)
		}
		if args.Operation == "list" && args.Project != "" {
			if err := errorTrackingWindow(q, args.Start, args.End, 0); err != nil {
				return nil, err
			}
			if args.Environment != "" {
				q.Add("customField", `environment:"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(args.Environment)+`"`)
			}
			if args.Assignee == "me" {
				q.Set("assignedToMe", "true")
			}
			if args.Reviewed != nil {
				q.Set("reviewed", strconv.FormatBool(*args.Reviewed))
			}
			if status == "new" {
				q.Set("status", "open")
				q.Set("reviewed", "false")
				q.Set("firstSeenFrom", cmp.Or(q.Get("from"), time.Now().Add(-7*24*time.Hour).UTC().Format(time.RFC3339)))
				q.Del("from")
			}
			if status == "regressed" && q.Has("from") {
				q.Set("regressedFrom", q.Get("from"))
				q.Del("from")
			}
			q.Set("sort", "lastSeen")
			if args.Sort == "events" {
				q.Set("sort", "eventCount")
				if q.Has("from") || q.Has("to") {
					q.Set("sort", "eventsInRange")
				}
			}
		} else {
			if err := errorTrackingWindow(q, args.Start, args.End, 24*time.Hour); err != nil {
				return nil, err
			}
			q.Set("view", "all")
			if args.Assignee == "me" {
				q.Set("view", "mine")
			}
			q.Set("environment", args.Environment)
			if status == "new" {
				q.Set("isNew", "true")
			}
			if args.Project != "" {
				q.Set("project", strconv.FormatInt(project, 10))
			}
			if args.Operation == "list" && args.Sort == "events" {
				q.Set("sort", "occurrences")
			}
		}
		maps.DeleteFunc(q, func(_ string, v []string) bool { return len(v) == 0 || v[0] == "" })

		if args.Operation == "summary" {
			var out map[string]any
			if err := errorTrackingRequest(ctx, http.MethodGet, q, nil, &out, "inbox", "summary"); err != nil {
				return nil, err
			}
			res := map[string]any{"from": q.Get("from"), "to": q.Get("to")}
			maps.Copy(res, out)
			return res, nil
		}
		path, keys := []any{"inbox"}, []string{"errors", "total", "occurrences", "bucket", "bucketStart", "activity"}
		if args.Project != "" {
			path, keys = []any{"projects", project, "errors"}, []string{"project", "errors", "total"}
		}
		var out map[string]json.RawMessage
		if err := errorTrackingRequest(ctx, http.MethodGet, q, nil, &out, path...); err != nil {
			return nil, err
		}
		res := errorTrackingErrorsPaged(out, keys...)
		res["from"], res["to"] = cmp.Or(q.Get("from"), q.Get("firstSeenFrom"), q.Get("regressedFrom")), q.Get("to")
		return res, nil

	case "get":
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &raw, path...); err != nil {
			return nil, err
		}
		return errorTrackingErrorsDrop(raw, "frames", "vars")

	case "get_event":
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &raw, append(path, "events", args.EventID)...); err != nil {
			return nil, err
		}
		return errorTrackingErrorsDrop(raw, "frames", "vars")

	case "inspect":
		var detail struct {
			ID                int64                        `json:"id"`
			ProjectID         int64                        `json:"projectId"`
			ProjectName       string                       `json:"projectName"`
			Status            string                       `json:"status"`
			IsNew             bool                         `json:"isNew"`
			Reviewed          bool                         `json:"reviewed"`
			ExceptionType     string                       `json:"exceptionType"`
			Message           string                       `json:"message"`
			Culprit           string                       `json:"culprit"`
			Transaction       string                       `json:"transaction"`
			EventCount        int64                        `json:"eventCount"`
			FirstSeen         string                       `json:"firstSeen"`
			LastSeen          string                       `json:"lastSeen"`
			LastRelease       string                       `json:"lastRelease"`
			CommentCount      int64                        `json:"commentCount"`
			Releases          []errorTrackingErrorsRelease `json:"releases,omitempty"`
			ReleasesTruncated bool                         `json:"releases_truncated"`
			LatestEvent       *struct {
				EventID     string                     `json:"eventId"`
				OccurredAt  string                     `json:"occurredAt"`
				Environment string                     `json:"environment"`
				Release     string                     `json:"release"`
				Level       string                     `json:"level,omitempty"`
				Transaction string                     `json:"transaction,omitempty"`
				ServerName  string                     `json:"serverName,omitempty"`
				StatusCode  *int64                     `json:"statusCode,omitempty"`
				TraceID     string                     `json:"traceId,omitempty"`
				Tags        map[string]string          `json:"tags,omitempty"`
				Payload     json.RawMessage            `json:"payload,omitempty"`
				Frames      []errorTrackingErrorsFrame `json:"frames"`
			} `json:"latestEvent,omitempty"`
		}
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &detail, path...); err != nil {
			return nil, err
		}
		var fields struct {
			CustomFields []struct {
				Key       string `json:"key"`
				Saturated bool   `json:"saturated"`
				Values    []struct {
					Value      string `json:"value"`
					EventCount int64  `json:"eventCount"`
					FirstSeen  string `json:"firstSeen"`
					LastSeen   string `json:"lastSeen"`
				} `json:"values"`
			} `json:"customFields"`
		}
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &fields, append(path, "customFields")...); err != nil {
			return nil, err
		}
		for _, f := range fields.CustomFields {
			if f.Key != "release" {
				continue
			}
			detail.ReleasesTruncated = f.Saturated
			for _, v := range f.Values {
				detail.Releases = append(detail.Releases, errorTrackingErrorsRelease(v))
			}
		}
		if e := detail.LatestEvent; e != nil {
			var payload struct {
				Exception struct {
					Values []struct {
						Stacktrace struct {
							Frames []struct {
								Filename    string `json:"filename"`
								AbsPath     string `json:"abs_path"`
								Function    string `json:"function"`
								Module      string `json:"module"`
								Lineno      int    `json:"lineno"`
								Colno       int    `json:"colno"`
								InApp       *bool  `json:"in_app"`
								ContextLine string `json:"context_line"`
							} `json:"frames"`
						} `json:"stacktrace"`
					} `json:"values"`
				} `json:"exception"`
			}
			_ = json.Unmarshal(e.Payload, &payload)
			e.Payload, e.Frames = nil, []errorTrackingErrorsFrame{}
			for _, v := range slices.Backward(payload.Exception.Values) {
				frames := v.Stacktrace.Frames
				if len(frames) == 0 {
					continue
				}
				for _, f := range slices.Backward(frames[max(0, len(frames)-20):]) {
					e.Frames = append(e.Frames, errorTrackingErrorsFrame(f))
				}
				break
			}
		}
		return detail, nil

	case "timeline":
		q := url.Values{"bucket": {args.Bucket}}
		if err := errorTrackingWindow(q, args.Start, args.End, 24*time.Hour); err != nil {
			return nil, err
		}
		if err := errorTrackingRequest(ctx, http.MethodGet, q, nil, &raw, append(path, "timeline")...); err != nil {
			return nil, err
		}
		return raw, nil

	case "list_fields":
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &raw, append(path, "customFields")...); err != nil {
			return nil, err
		}
		return raw, nil

	case "list_activity":
		q := url.Values{"limit": {strconv.Itoa(min(cmp.Or(args.Limit, 20), 50))}, "cursor": {args.Cursor}}
		var out map[string]json.RawMessage
		if err := errorTrackingRequest(ctx, http.MethodGet, q, nil, &out, append(path, "activity")...); err != nil {
			return nil, err
		}
		return errorTrackingErrorsPaged(out, "activity"), nil

	case "list_assignees":
		if err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &raw, append(path, "assignees")...); err != nil {
			return nil, err
		}
		return raw, nil

	case "list_users":
		limit := min(cmp.Or(args.Limit, 20), 100)
		q := url.Values{"query": {args.Search}, "page": {strconv.Itoa(cmp.Or(args.Page, 1))}, "limit": {strconv.Itoa(limit)}}
		var out struct {
			Users []struct {
				UID   string `json:"uid"`
				Name  string `json:"name"`
				Login string `json:"login"`
			} `json:"users"`
			Page       int  `json:"page"`
			TotalCount int  `json:"totalCount"`
			Truncated  bool `json:"truncated"`
		}
		if err := errorTrackingRequest(ctx, http.MethodGet, q, nil, &out, "projects", project, "users"); err != nil {
			return nil, err
		}
		out.Truncated = out.Page*limit < out.TotalCount
		return out, nil

	case "list_events":
		q := url.Values{"limit": {strconv.Itoa(min(cmp.Or(args.Limit, 20), 100))}, "cursor": {args.Cursor}}
		path = []any{"projects", project, "rawEvents"}
		if args.ErrorID > 0 {
			path = []any{"projects", project, "errors", args.ErrorID, "events"}
			if err := errorTrackingWindow(q, args.Start, args.End, 0); err != nil {
				return nil, err
			}
		}
		var out map[string]json.RawMessage
		if err := errorTrackingRequest(ctx, http.MethodGet, q, nil, &out, path...); err != nil {
			return nil, err
		}
		res := errorTrackingErrorsPaged(out, "events")
		if args.ErrorID == 0 {
			res["events"] = out["rawEvents"]
		}
		return res, nil
	}
	return nil, fmt.Errorf("unknown operation %q", args.Operation)
}

type ErrorTrackingErrorsWriteParams struct {
	Operation    string  `json:"operation" jsonschema:"required,enum=update,enum=add_assignee,enum=delete_assignee,enum=create_comment,enum=update_comment,enum=delete_comment,description=The operation to perform"`
	Project      string  `json:"project" jsonschema:"required,description=Project ID or name"`
	ErrorID      int64   `json:"error_id,omitempty" jsonschema:"description=Error ID (all but update)"`
	ErrorIDs     []int64 `json:"error_ids,omitempty" jsonschema:"description=1 to 100 error IDs (update)"`
	Status       string  `json:"status,omitempty" jsonschema:"enum=open,enum=resolved,enum=ignored,description=New status (update); open reopens an error"`
	IgnoredUntil string  `json:"ignored_until,omitempty" jsonschema:"description=When an ignore ends: RFC 3339 or relative like now+7d (status ignored)"`
	Reviewed     *bool   `json:"reviewed,omitempty" jsonschema:"description=true marks the errors reviewed (update without status)"`
	UserUID      string  `json:"user_uid,omitempty" jsonschema:"description='me' or a user UID from list_users"`
	CommentID    int64   `json:"comment_id,omitempty" jsonschema:"description=Comment ID"`
	Body         string  `json:"body,omitempty" jsonschema:"description=Comment text\\, at most 10000 characters"`
}

func (p ErrorTrackingErrorsWriteParams) validate() error {
	switch p.Operation {
	case "update":
		if len(p.ErrorIDs) == 0 || len(p.ErrorIDs) > 100 {
			return errors.New("update needs 1 to 100 error_ids")
		}
		if (p.Status == "") == (p.Reviewed == nil) {
			return errors.New("update needs either status or reviewed")
		}
		if p.Reviewed != nil && !*p.Reviewed {
			return errors.New("a review cannot be undone, so reviewed must be true")
		}
		if p.IgnoredUntil != "" && p.Status != "ignored" {
			return errors.New("ignored_until needs status ignored")
		}
		return nil
	case "add_assignee", "delete_assignee":
		if p.UserUID == "" {
			return fmt.Errorf("user_uid is required for %s", p.Operation)
		}
	case "create_comment", "update_comment", "delete_comment":
		if p.Body == "" && p.Operation != "delete_comment" {
			return fmt.Errorf("body is required for %s", p.Operation)
		}
		if p.CommentID <= 0 && p.Operation != "create_comment" {
			return fmt.Errorf("comment_id is required for %s", p.Operation)
		}
	default:
		return fmt.Errorf("unknown operation %q", p.Operation)
	}
	if p.ErrorID <= 0 {
		return fmt.Errorf("error_id is required for %s", p.Operation)
	}
	return nil
}

func errorTrackingErrorsWrite(ctx context.Context, args ErrorTrackingErrorsWriteParams) (any, error) {
	if err := args.validate(); err != nil {
		return nil, err
	}
	var until string
	if args.IgnoredUntil != "" {
		t, err := parseEndTime(args.IgnoredUntil)
		if err != nil {
			return nil, fmt.Errorf("ignored_until: %w", err)
		}
		if !t.After(time.Now()) {
			return nil, errors.New("ignored_until must be in the future")
		}
		until = t.UTC().Format(time.RFC3339)
	}
	project, err := errorTrackingProjectID(ctx, args.Project)
	if err != nil {
		return nil, err
	}
	uid := args.UserUID
	if uid == "me" {
		me, err := mcpgrafana.GrafanaClientFromContext(ctx).SignedInUser.GetSignedInUserWithParams(signed_in_user.NewGetSignedInUserParamsWithContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("resolve user_uid me: %w", err)
		}
		uid = me.Payload.UID
	}
	path := []any{"projects", project, "errors", args.ErrorID}
	var raw json.RawMessage

	switch args.Operation {
	case "update":
		type result struct {
			ID     int64  `json:"id"`
			Result string `json:"result"`
			From   string `json:"from,omitempty"`
			To     string `json:"to,omitempty"`
			Error  string `json:"error,omitempty"`
		}
		body := map[string]string{"status": args.Status}
		if until != "" {
			body["ignoredUntilAt"] = until
		}
		counts := map[string]int{}
		results := make([]result, 0, len(args.ErrorIDs))
		for _, id := range args.ErrorIDs {
			r := result{ID: id, Result: "skipped"}
			var before, after struct {
				Status   string `json:"status"`
				Reviewed bool   `json:"reviewed"`
			}
			err := errorTrackingRequest(ctx, http.MethodGet, nil, nil, &before, "projects", project, "errors", id)
			r.From, after = before.Status, before
			if err == nil && args.Reviewed != nil && !before.Reviewed {
				r.Result, err = "changed", errorTrackingRequest(ctx, http.MethodPost, nil, nil, &after, "projects", project, "errors", id, "review")
			}
			if err == nil && args.Status != "" && (args.Status != before.Status || until != "") {
				r.Result, err = "changed", errorTrackingRequest(ctx, http.MethodPatch, nil, body, &after, "projects", project, "errors", id)
			}
			r.To = after.Status
			if err != nil {
				r.Result, r.To, r.Error = "failed", "", err.Error()
			}
			counts[r.Result]++
			results = append(results, r)
		}
		return map[string]any{"changed": counts["changed"], "skipped": counts["skipped"], "failed": counts["failed"], "results": results}, nil

	case "add_assignee":
		err = errorTrackingRequest(ctx, http.MethodPut, nil, nil, &raw, append(path, "assignees", uid)...)
	case "delete_assignee":
		if err := errorTrackingRequest(ctx, http.MethodDelete, nil, nil, nil, append(path, "assignees", uid)...); err != nil {
			return nil, err
		}
		return map[string]any{"status": "unassigned", "error_id": args.ErrorID, "user_uid": uid}, nil

	case "create_comment":
		err = errorTrackingRequest(ctx, http.MethodPost, nil, map[string]string{"body": args.Body}, &raw, append(path, "comments")...)
	case "update_comment":
		err = errorTrackingRequest(ctx, http.MethodPatch, nil, map[string]string{"body": args.Body}, &raw, append(path, "comments", args.CommentID)...)
	case "delete_comment":
		err = errorTrackingRequest(ctx, http.MethodDelete, nil, nil, &raw, append(path, "comments", args.CommentID)...)
	}
	if err != nil {
		return nil, err
	}
	return raw, nil
}

var ErrorTrackingErrorsRead = mcpgrafana.MustTool(
	"error_tracking_errors_read",
	errorTrackingErrorsReadDescription,
	errorTrackingErrorsReadResult,
	mcpgrafana.WithTitleAnnotation("Read Error Tracking errors"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(errorTrackingRead...),
)

var ErrorTrackingErrorsWrite = mcpgrafana.MustTool(
	"error_tracking_errors_write",
	errorTrackingErrorsWriteDescription,
	errorTrackingErrorsWrite,
	mcpgrafana.WithTitleAnnotation("Write Error Tracking errors"),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(true),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(
		"plugins.app:access",
		"error-tracking.ext.grafana.app/projects:get",
		"error-tracking.ext.grafana.app/projects:list",
		"error-tracking.ext.grafana.app/projects:create",
		"error-tracking.ext.grafana.app/projects:patch",
		"error-tracking.ext.grafana.app/projects:update",
		"error-tracking.ext.grafana.app/projects:delete",
	),
)
