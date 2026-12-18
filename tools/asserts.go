package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

func newAssertsClient(ctx context.Context) (*Client, error) {
	cfg := mcpgrafana.GrafanaConfigFromContext(ctx)
	url := fmt.Sprintf("%s/api/plugins/grafana-asserts-app/resources/asserts/api-server", cfg.URL)

	transport, err := mcpgrafana.BuildTransport(&cfg, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create custom transport: %w", err)
	}

	client := &http.Client{
		Transport: transport,
	}

	return &Client{
		httpClient: client,
		baseURL:    url,
	}, nil
}

type GetAssertionsParams struct {
	StartTime  string `json:"startTime" jsonschema:"required,description=The start time in RFC3339 format (e.g. 2024-01-01T00:00:00Z) or relative format (e.g. now-1h)"`
	EndTime    string `json:"endTime" jsonschema:"required,description=The end time in RFC3339 format (e.g. 2024-01-01T00:00:00Z) or relative format (e.g. now)"`
	EntityType string `json:"entityType" jsonschema:"description=The type of the entity to list (e.g. Service\\, Node\\, Pod\\, etc.)"`
	EntityName string `json:"entityName" jsonschema:"description=The name of the entity to list"`
	Env        string `json:"env,omitempty" jsonschema:"description=The env of the entity to list"`
	Site       string `json:"site,omitempty" jsonschema:"description=The site of the entity to list"`
	Namespace  string `json:"namespace,omitempty" jsonschema:"description=The namespace of the entity to list"`
}

type scope struct {
	Env       string `json:"env,omitempty"`
	Site      string `json:"site,omitempty"`
	Namespace string `json:"namespace,omitempty"`
}

type entity struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Scope scope  `json:"scope"`
}

type requestBody struct {
	StartTime             int64    `json:"startTime"`
	EndTime               int64    `json:"endTime"`
	EntityKeys            []entity `json:"entityKeys"`
	SuggestionSrcEntities []entity `json:"suggestionSrcEntities"`
	AlertCategories       []string `json:"alertCategories"`
	// IncludeTimelineFields asks for each insight timeline's onset, until,
	// peakSeverity and presence, and IncludeHealthStates=false drops the raw
	// per-run healthStates those fields summarise. An api-server older than
	// asserts v2.221.0 ignores both and returns healthStates only.
	IncludeTimelineFields bool `json:"includeTimelineFields"`
	IncludeHealthStates   bool `json:"includeHealthStates"`
}

func (c *Client) fetchAssertsData(ctx context.Context, urlPath string, method string, reqBody any) (string, error) {
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("failed to marshal request body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+urlPath, bytes.NewBuffer(jsonData))
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to execute request: %w", err)
	}
	defer func() {
		_ = resp.Body.Close() //nolint:errcheck
	}()

	body, err := readResponseBody(resp.Body, defaultResponseLimitBytes)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("request failed with status %d: %s", resp.StatusCode, string(body))
	}

	return string(body), nil
}

func getAssertions(ctx context.Context, args GetAssertionsParams) (string, error) {
	// An empty time parses to the zero time, which would be sent as a
	// negative epoch (year 1) instead of failing.
	if args.StartTime == "" {
		return "", fmt.Errorf("startTime is required")
	}
	if args.EndTime == "" {
		return "", fmt.Errorf("endTime is required")
	}

	startTime, err := parseStartTime(args.StartTime)
	if err != nil {
		return "", fmt.Errorf("parsing start time: %w", err)
	}
	endTime, err := parseEndTime(args.EndTime)
	if err != nil {
		return "", fmt.Errorf("parsing end time: %w", err)
	}

	client, err := newAssertsClient(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to create Asserts client: %w", err)
	}

	// Create request body
	reqBody := requestBody{
		StartTime: startTime.UnixMilli(),
		EndTime:   endTime.UnixMilli(),
		EntityKeys: []entity{
			{
				Name:  args.EntityName,
				Type:  args.EntityType,
				Scope: scope{},
			},
		},
		SuggestionSrcEntities: []entity{},
		AlertCategories:       []string{"saturation", "amend", "anomaly", "failure", "error"},
		IncludeTimelineFields: true,
		IncludeHealthStates:   false,
	}

	if args.Env != "" {
		reqBody.EntityKeys[0].Scope.Env = args.Env
	}
	if args.Site != "" {
		reqBody.EntityKeys[0].Scope.Site = args.Site
	}
	if args.Namespace != "" {
		reqBody.EntityKeys[0].Scope.Namespace = args.Namespace
	}

	data, err := client.fetchAssertsData(ctx, "/v1/assertions/llm-summary", "POST", reqBody)
	if err != nil {
		return "", fmt.Errorf("failed to fetch data: %w", err)
	}

	return data, nil
}

var GetAssertions = mcpgrafana.MustTool(
	"get_assertions",
	"Get assertion summary for a given entity with its type, name, env, site, namespace, and a time range. Each insight timeline carries onset (epoch ms of its first firing run in the window, which can start before the window), until (\"windowEnd\" if still firing at the window's last sample, else epoch ms it was last seen), peakSeverity, and presence (share of the window it fired, 0.001 to 1). The span between onset (or the window start, if later) and until can cover several separate runs, so a presence well below that span's share of the window means it came and went. until and peakSeverity are estimates from samples. A timeline that did not fire in the window carries none of these; nested infra-event timelines carry healthStates instead.",
	getAssertions,
	mcpgrafana.WithTitleAnnotation("Get assertions summary"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions("plugins.app:access"),
)
