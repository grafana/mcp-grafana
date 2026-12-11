//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

func TestErrorTrackingErrors(t *testing.T) {
	const base = "/apis/error-tracking.ext.grafana.app/v0alpha1/namespaces/stacks-11/"
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+base+"projects/{project}/errors/{error}", func(w http.ResponseWriter, r *http.Request) {
		status := "open"
		if r.PathValue("error") == "1" {
			status = "resolved"
		}
		fmt.Fprintf(w, `{"id":%s,"status":%q,"latestEvent":{"eventId":"ab12","payload":{
			"exception":{"values":[{"stacktrace":{"frames":[{"function":"pay","vars":{"card":"x"}}]}}]},
			"threads":{"values":[{"stacktrace":{"frames":[{"function":"run","vars":{"n":1}}]}}]}}}}`, r.PathValue("error"), status)
	})
	mux.HandleFunc("PATCH "+base+"projects/{project}/errors/{error}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("error") {
		case "4":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"access denied","reason":"Forbidden","code":403}`)
		default:
			var body struct {
				Status string `json:"status"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, `{"id":%s,"status":%q}`, r.PathValue("error"), body.Status)
		}
	})
	mux.HandleFunc("GET "+base+"projects/{project}/errors/{error}/assignees", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":{"code":"forbidden","message":"current organization membership and sufficient role are required"}}`)
	})
	mux.HandleFunc("GET "+base+"inbox", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		statusOK := slices.Equal(q["status"], []string{"open", "regressed"}) || q.Get("isNew") == "true" && !q.Has("status")
		if q.Get("view") != "all" || !statusOK {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"error":{"code":"invalid_request","message":%q}}`, q.Encode())
			return
		}
		fmt.Fprint(w, `{"errors":[{"id":5,"projectName":"web","assignments":{"assignees":[{"userUid":"u1","name":"Ann"}],"canAssign":true}}],
			"projects":[{"id":7}],"total":1,"occurrences":3,"viewCounts":{"all":1},"dimensions":{},"activity":[{"name":"web","values":[1,2]}],"bucketStart":"2026-12-01T00:00:00Z","bucket":"1h","nextCursor":"c2"}`)
	})
	mux.HandleFunc("GET "+base+"projects/{project}/errors", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("status") != "open" || q.Get("reviewed") != "false" || q.Get("firstSeenFrom") != "2026-12-01T00:00:00Z" || q.Has("from") || q.Get("customField") != `environment:"prod \"eu\""` {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"error":{"code":"invalid_request","message":%q}}`, q.Encode())
			return
		}
		fmt.Fprint(w, `{"project":{"id":7,"name":"web"},"errors":[{"id":6,"status":"open"}],"total":1}`)
	})
	isolateFrontendSettings(t)
	ts := httptest.NewServer(withFrontendSettings("stacks-11", mux.ServeHTTP))
	t.Cleanup(ts.Close)
	ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: ts.URL})

	tests := []struct {
		name    string
		call    func(context.Context) (any, error)
		want    string
		wantErr string
	}{
		{
			name: "OK update reports changed skipped and failed per error",
			call: func(ctx context.Context) (any, error) {
				return errorTrackingErrorsWrite(ctx, ErrorTrackingErrorsWriteParams{Operation: "update", Project: "7", ErrorIDs: []int64{1, 2, 4}, Status: "resolved"})
			},
			want: `{"changed":1,"skipped":1,"failed":1,"results":[
				{"id":1,"result":"skipped","from":"resolved","to":"resolved"},
				{"id":2,"result":"changed","from":"open","to":"resolved"},
				{"id":4,"result":"failed","from":"open","error":"error tracking: PATCH projects/7/errors/4: HTTP 403: access denied (needs the error-tracking.ext.grafana.app/projects:patch permission)"}]}`,
		},
		{
			name: "OK get drops frame vars",
			call: func(ctx context.Context) (any, error) {
				return errorTrackingErrorsRead(ctx, ErrorTrackingErrorsReadParams{Operation: "get", Project: "7", ErrorID: 2})
			},
			want: `{"id":2,"status":"open","latestEvent":{"eventId":"ab12","payload":{
				"exception":{"values":[{"stacktrace":{"frames":[{"function":"pay"}]}}]},
				"threads":{"values":[{"stacktrace":{"frames":[{"function":"run"}]}}]}}}}`,
		},
		{
			name: "Forbidden from Error Tracking keeps its message",
			call: func(ctx context.Context) (any, error) {
				return errorTrackingErrorsRead(ctx, ErrorTrackingErrorsReadParams{Operation: "list_assignees", Project: "7", ErrorID: 9})
			},
			wantErr: "error tracking: GET projects/7/errors/9/assignees: HTTP 403: current organization membership and sufficient role are required",
		},
		{
			name: "Negative limit is rejected before any request",
			call: func(ctx context.Context) (any, error) {
				return errorTrackingErrorsRead(ctx, ErrorTrackingErrorsReadParams{Operation: "list_users", Project: "7", Limit: -1})
			},
			wantErr: "limit, page and error_id cannot be negative",
		},
		{
			name: "OK list without a project reads the inbox",
			call: func(ctx context.Context) (any, error) {
				return errorTrackingErrorsRead(ctx, ErrorTrackingErrorsReadParams{Operation: "list", Start: "2026-12-01T00:00:00Z", End: "2026-12-02T00:00:00Z"})
			},
			want: `{"errors":[{"id":5,"projectName":"web","assignments":{"assignees":[{"userUid":"u1","name":"Ann"}],"canAssign":true}}],
				"total":1,"occurrences":3,"bucket":"1h","bucketStart":"2026-12-01T00:00:00Z","activity":[{"name":"web","values":[1,2]}],"from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","next_cursor":"c2","truncated":true}`,
		},
		{
			name: "OK list without a project sends status new as isNew",
			call: func(ctx context.Context) (any, error) {
				return errorTrackingErrorsRead(ctx, ErrorTrackingErrorsReadParams{Operation: "list", Status: "new", Start: "2026-12-01T00:00:00Z", End: "2026-12-02T00:00:00Z"})
			},
			want: `{"errors":[{"id":5,"projectName":"web","assignments":{"assignees":[{"userUid":"u1","name":"Ann"}],"canAssign":true}}],
				"total":1,"occurrences":3,"bucket":"1h","bucketStart":"2026-12-01T00:00:00Z","activity":[{"name":"web","values":[1,2]}],"from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","next_cursor":"c2","truncated":true}`,
		},
		{
			name: "OK list of a project sends status new as unreviewed errors first seen since start",
			call: func(ctx context.Context) (any, error) {
				return errorTrackingErrorsRead(ctx, ErrorTrackingErrorsReadParams{Operation: "list", Project: "7", Status: "new", Environment: `prod "eu"`, Start: "2026-12-01T00:00:00Z", End: "2026-12-02T00:00:00Z"})
			},
			want: `{"project":{"id":7,"name":"web"},"errors":[{"id":6,"status":"open"}],"total":1,"truncated":false,
				"from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z"}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tc.call(ctx)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			got, err := json.Marshal(out)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}
}
