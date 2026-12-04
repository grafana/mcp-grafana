package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const errorTrackingGroup = "error-tracking.ext.grafana.app"

var errorTrackingRead = []string{"plugins.app:access", errorTrackingGroup + "/projects:get", errorTrackingGroup + "/projects:list"}

func errorTrackingRequest(ctx context.Context, method string, query url.Values, body, out any, path ...any) error {
	cfg := mcpgrafana.GrafanaConfigFromContext(ctx)
	ns, err := mcpgrafana.GrafanaNamespace(ctx)
	if err != nil {
		return err
	}
	segments := make([]string, len(path))
	for i, s := range path {
		segments[i] = url.PathEscape(fmt.Sprint(s))
		if segments[i] == "." || segments[i] == ".." {
			return fmt.Errorf("error tracking: %q is not a valid path segment", segments[i])
		}
	}
	route := strings.Join(segments, "/")
	endpoint := fmt.Sprintf("%s/apis/%s/v0alpha1/namespaces/%s/%s", strings.TrimRight(cfg.URL, "/"), errorTrackingGroup, url.PathEscape(ns), route)
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("error tracking: encode request: %w", err)
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, payload)
	if err != nil {
		return fmt.Errorf("error tracking: create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	transport, err := mcpgrafana.BuildTransport(&cfg, nil)
	if err != nil {
		return fmt.Errorf("error tracking: build transport: %w", err)
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = mcpgrafana.DefaultGrafanaClientTimeout
	}
	resp, err := (&http.Client{Transport: transport, Timeout: timeout}).Do(req)
	if err != nil {
		return fmt.Errorf("error tracking: %s %s: %w", method, route, err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := readResponseBody(resp.Body, defaultResponseLimitBytes)
	if err != nil {
		return fmt.Errorf("error tracking: %s %s: HTTP %d: read response: %w", method, route, resp.StatusCode, err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return errorTrackingAPIError(method, route, resp.StatusCode, data)
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("error tracking: %s %s: decode response: %w", method, route, err)
	}
	return nil
}

func errorTrackingAPIError(method, route string, status int, body []byte) error {
	var parsed struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	detail := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &parsed) == nil {
		switch {
		case parsed.Error != nil:
			detail = parsed.Error.Message
		case parsed.Message != "":
			detail = parsed.Message
		}
	}
	if r := []rune(detail); len(r) > 300 {
		detail = string(r[:300]) + "…"
	}
	if detail == "" {
		detail = http.StatusText(status)
	}
	msg := fmt.Sprintf("error tracking: %s %s: HTTP %d: %s", method, route, status, detail)
	if status == http.StatusForbidden && parsed.Error == nil {
		verb := map[string]string{http.MethodGet: "get", http.MethodPost: "create", http.MethodPatch: "patch", http.MethodPut: "update", http.MethodDelete: "delete"}[method]
		if method == http.MethodGet && route == "projects" {
			verb = "list"
		}
		msg += fmt.Sprintf(" (needs the %s/projects:%s permission)", errorTrackingGroup, verb)
	}
	return errors.New(msg)
}

func errorTrackingProjectID(ctx context.Context, project string) (int64, error) {
	project = strings.TrimSpace(project)
	if id, err := strconv.ParseInt(project, 10, 64); err == nil && id > 0 {
		return id, nil
	}
	if project == "" {
		return 0, fmt.Errorf("project is required")
	}
	var out struct {
		Projects []struct {
			ID int64 `json:"id"`
		} `json:"projects"`
	}
	if err := errorTrackingRequest(ctx, http.MethodGet, url.Values{"name": {project}}, nil, &out, "projects"); err != nil {
		return 0, err
	}
	if len(out.Projects) == 0 {
		return 0, fmt.Errorf("error tracking: no project is named %q", project)
	}
	return out.Projects[0].ID, nil
}

func errorTrackingWindow(query url.Values, start, end string, fallback time.Duration) error {
	from, err := parseStartTime(start)
	if err != nil {
		return fmt.Errorf("start: %w", err)
	}
	to, err := parseEndTime(end)
	if err != nil {
		return fmt.Errorf("end: %w", err)
	}
	if fallback > 0 {
		if to.IsZero() {
			to = time.Now()
		}
		if from.IsZero() {
			from = to.Add(-fallback)
		}
	}
	if !from.IsZero() {
		query.Set("from", from.UTC().Format(time.RFC3339))
	}
	if !to.IsZero() {
		query.Set("to", to.UTC().Format(time.RFC3339))
	}
	return nil
}
