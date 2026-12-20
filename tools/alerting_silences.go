package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/go-openapi/strfmt"
	"github.com/prometheus/alertmanager/api/v2/models"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const alertSilencesWriteDescription = `Create, update, and delete Grafana alerting silences. A silence temporarily suppresses notifications for alerts whose labels match a set of matchers, without changing the alert rules themselves.

By default targets Grafana's built-in Alertmanager. Set datasource_uid to target an external Alertmanager-compatible datasource.

Operations:
- 'create': create a new silence. Requires matchers, starts_at, ends_at (RFC3339) and comment.
- 'update': modify an existing silence by silence_id. Requires matchers, starts_at, ends_at and comment. The id is only kept when the posted matchers and starts_at match the stored ones, so pass back the stored starts_at of the silence; otherwise Alertmanager expires the old silence and returns a new id.
- 'delete': expire/remove a silence by silence_id.

When to use:
- Muting noisy or expected alerts during maintenance windows

Does not list or inspect silences, change alert rules, or manage notification routing.`

const alertSilencesReadDescription = `List and inspect Grafana alerting silences and notification groups. A silence temporarily suppresses notifications for alerts whose labels match a set of matchers. By default targets Grafana's built-in Alertmanager; set datasource_uid to target an external Alertmanager-compatible datasource.

Operations:
- 'list_notification_groups': list notification groups (the /alerting/groups view). Supports filtering by alert state, label matchers, and receiver name; the state, filter, receiver, group_limit and limit_alerts parameters apply only to this operation.
- 'list': list existing silences. Optionally filter by rule_uid (matches the __alert_rule_uid__ label) or by matchers.
- 'get': retrieve a single silence by silence_id.

When to use:
- Inspecting which alerts are currently silenced and why
- Seeing which notification groups are firing and how they reach their receivers

Read-only: does not create, update, or delete silences, and does not change alert rule configuration or notification routing.`

const (
	// alertmanagerBasePath is the Grafana-managed Alertmanager v2 base path,
	// shared by the silence and notification group endpoints.
	alertmanagerBasePath = "/api/alertmanager/grafana/api/v2"
	// builtInAlertmanagerUID is the datasource UID Grafana uses for its
	// built-in Alertmanager.
	builtInAlertmanagerUID = "grafana"
	// defaultSilenceCreatedBy is used when the caller does not supply created_by.
	defaultSilenceCreatedBy = "grafana-assistant"
	// ruleUIDLabel is the reserved label used to scope a silence to a rule.
	ruleUIDLabel = "__alert_rule_uid__"
)

// alertmanagerBasePathForDatasource returns the Alertmanager v2 API base path
// for the requested datasource. An omitted UID or "grafana" selects Grafana's
// built-in Alertmanager; any other UID is proxied by Grafana to that external
// Alertmanager datasource.
func alertmanagerBasePathForDatasource(datasourceUID *string) string {
	if datasourceUID == nil || *datasourceUID == "" || *datasourceUID == builtInAlertmanagerUID {
		return alertmanagerBasePath
	}
	return "/api/alertmanager/" + url.PathEscape(*datasourceUID) + "/api/v2"
}

func validateSilenceDatasourceUID(datasourceUID *string) error {
	if datasourceUID == nil || *datasourceUID == "" || *datasourceUID == builtInAlertmanagerUID {
		return nil
	}
	if !contactPointUIDPattern.MatchString(*datasourceUID) {
		return fmt.Errorf("datasource_uid must contain 1 to 40 letters, digits, underscores or hyphens")
	}
	return nil
}

// SilenceMatcherParam describes a single label matcher for a silence.
type SilenceMatcherParam struct {
	Name    string `json:"name" jsonschema:"required,description=The label name to match"`
	Value   string `json:"value" jsonschema:"required,description=The label value to match against"`
	IsRegex bool   `json:"isRegex,omitempty" jsonschema:"description=Whether value is a regular expression. Defaults to false."`
	IsEqual *bool  `json:"isEqual,omitempty" jsonschema:"description=Whether the matcher asserts equality (true) or inequality (false). Defaults to true."`
}

// ManageSilencesParams is the param struct for the alerting_silences_write tool.
type ManageSilencesParams struct {
	Operation     string                `json:"operation" jsonschema:"required,enum=create,enum=update,enum=delete,description=The operation to perform: 'create' to create a new silence\\, 'update' to modify an existing silence by id\\, 'delete' to expire a silence by id"`
	DatasourceUID *string               `json:"datasource_uid,omitempty" jsonschema:"description=Optional: UID of an external Alertmanager-compatible datasource. If omitted or 'grafana'\\, targets Grafana's built-in Alertmanager."`
	SilenceID     *string               `json:"silence_id,omitempty" jsonschema:"description=The silence id (required for 'update' and 'delete')"`
	Matchers      []SilenceMatcherParam `json:"matchers,omitempty" jsonschema:"description=Label matchers. Required (at least one) for 'create' and 'update'."`
	StartsAt      *string               `json:"starts_at,omitempty" jsonschema:"description=Silence start time in RFC3339 format\\, e.g. '2026-07-11T10:00:00Z' (required for 'create' and 'update'). Grafana clamps a start time in the past to the moment of creation\\, so for 'update' pass back the silence's stored starts_at to keep the silence id stable."`
	EndsAt        *string               `json:"ends_at,omitempty" jsonschema:"description=Silence end time in RFC3339 format\\, e.g. '2026-07-11T12:00:00Z' (required for 'create' and 'update')"`
	Comment       *string               `json:"comment,omitempty" jsonschema:"description=A human-readable comment explaining the silence (required for 'create' and 'update')"`
	CreatedBy     *string               `json:"created_by,omitempty" jsonschema:"description=Author of the silence. Defaults to 'grafana-assistant'."`
}

func (p ManageSilencesParams) validate() error {
	if err := validateSilenceDatasourceUID(p.DatasourceUID); err != nil {
		return err
	}
	switch p.Operation {
	case "create":
		// A POST that carries an id is treated as an update by the
		// Alertmanager API, so an accidental silence_id here could
		// silently overwrite an existing silence.
		if hasSilenceID(p.SilenceID) {
			return fmt.Errorf("silence_id must not be set for 'create' (use 'update' to modify an existing silence)")
		}
		return p.validateWritePayload()
	case "update":
		if err := requireSilenceID(p.SilenceID, "update"); err != nil {
			return err
		}
		return p.validateWritePayload()
	case "delete":
		return requireSilenceID(p.SilenceID, "delete")
	default:
		return fmt.Errorf("unknown operation %q, must be one of: create, update, delete", p.Operation)
	}
}

// ManageSilencesReadParams is the param struct for alerting_silences_read
// (list_notification_groups/list/get only).
type ManageSilencesReadParams struct {
	Operation string `json:"operation" jsonschema:"required,enum=list_notification_groups,enum=list,enum=get,description=The operation to perform: 'list_notification_groups' to list notification groups\\, 'list' to list silences\\, 'get' to retrieve a silence by id"`

	DatasourceUID *string `json:"datasource_uid,omitempty" jsonschema:"description=Optional: UID of an external Alertmanager-compatible datasource. If omitted or 'grafana'\\, targets Grafana's built-in Alertmanager."`

	AlertGroupFilterParams

	SilenceID *string               `json:"silence_id,omitempty" jsonschema:"description=The silence id (required for 'get')"`
	RuleUID   *string               `json:"rule_uid,omitempty" jsonschema:"description=Optional: filter listed silences to those scoped to this alert rule UID (matches the __alert_rule_uid__ label). For 'list' only."`
	Matchers  []SilenceMatcherParam `json:"matchers,omitempty" jsonschema:"description=Optional label matchers used to filter listed silences. For 'list' only."`
}

func (p ManageSilencesReadParams) validate() error {
	if err := validateSilenceDatasourceUID(p.DatasourceUID); err != nil {
		return err
	}
	switch p.Operation {
	case "list_notification_groups":
		// Silently ignoring these would return an unfiltered, wider result
		// than the caller asked for.
		if hasSilenceID(p.SilenceID) || (p.RuleUID != nil && *p.RuleUID != "") || len(p.Matchers) > 0 {
			return fmt.Errorf("silence_id, rule_uid and matchers only apply to the silence operations")
		}
		if _, err := p.validateGroupLimit(); err != nil {
			return err
		}
		_, err := p.validateLimitAlerts()
		return err
	case "list":
		if hasSilenceID(p.SilenceID) {
			return fmt.Errorf("silence_id only applies to the 'get' operation")
		}
		return p.validateUnusedGroupFilters()
	case "get":
		if p.RuleUID != nil && *p.RuleUID != "" || len(p.Matchers) > 0 {
			return fmt.Errorf("rule_uid and matchers only apply to the 'list' operation")
		}
		if err := p.validateUnusedGroupFilters(); err != nil {
			return err
		}
		return requireSilenceID(p.SilenceID, "get")
	default:
		return fmt.Errorf("unknown operation %q, must be one of: list_notification_groups, list, get", p.Operation)
	}
}

// validateUnusedGroupFilters rejects group-specific fields for the silence
// operations.
func (p ManageSilencesReadParams) validateUnusedGroupFilters() error {
	if p.isSet() {
		return fmt.Errorf("active, silenced, inhibited, filter, receiver, group_limit and limit_alerts only apply to 'list_notification_groups'")
	}
	return nil
}

// hasSilenceID reports whether a non-empty silence id was supplied. An empty
// string is treated as unset, matching how 'create' reads silence_id.
func hasSilenceID(id *string) bool {
	return id != nil && *id != ""
}

func requireSilenceID(id *string, operation string) error {
	if id == nil || *id == "" {
		return fmt.Errorf("silence_id is required for '%s' operation", operation)
	}
	return nil
}

// validateWritePayload checks the fields shared by 'create' and 'update'.
func (p ManageSilencesParams) validateWritePayload() error {
	if len(p.Matchers) == 0 {
		return fmt.Errorf("matchers is required and must contain at least one matcher")
	}
	for i, m := range p.Matchers {
		if m.Name == "" {
			return fmt.Errorf("matcher at index %d: name is required", i)
		}
	}
	startsAt, err := parseRFC3339("starts_at", p.StartsAt)
	if err != nil {
		return err
	}
	endsAt, err := parseRFC3339("ends_at", p.EndsAt)
	if err != nil {
		return err
	}
	// Grafana rejects this server-side with a generic 400, so catching it here
	// costs a round-trip less and names the offending fields.
	if !endsAt.After(startsAt) {
		return fmt.Errorf("ends_at (%s) must be after starts_at (%s)", *p.EndsAt, *p.StartsAt)
	}
	// A window that has already closed silences nothing. Expiring a silence
	// early is what 'delete' is for, so it is not a reason to allow it here.
	if !endsAt.After(time.Now()) {
		if p.Operation == "update" {
			return fmt.Errorf("ends_at (%s) is in the past; use the 'delete' operation to expire a silence early", *p.EndsAt)
		}
		return fmt.Errorf("ends_at (%s) is in the past, so the silence would be expired on creation", *p.EndsAt)
	}
	if p.Comment == nil || *p.Comment == "" {
		return fmt.Errorf("comment is required for create/update")
	}
	return nil
}

func parseRFC3339(field string, v *string) (time.Time, error) {
	if v == nil || *v == "" {
		return time.Time{}, fmt.Errorf("%s is required for create/update", field)
	}
	t, err := time.Parse(time.RFC3339, *v)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s must be a valid RFC3339 timestamp: %w", field, err)
	}
	return t, nil
}

// buildSilenceFilters converts an optional rule UID and matcher list into the
// repeated `filter` query values accepted by the Alertmanager silences API.
func buildSilenceFilters(ruleUID *string, matchers []SilenceMatcherParam) []string {
	var filters []string
	if ruleUID != nil && *ruleUID != "" {
		filters = append(filters, matcherToFilterString(SilenceMatcherParam{
			Name:  ruleUIDLabel,
			Value: *ruleUID,
		}))
	}
	for _, m := range matchers {
		filters = append(filters, matcherToFilterString(m))
	}
	return filters
}

// matcherToFilterString renders a matcher as an Alertmanager filter expression,
// e.g. `severity="critical"`, `pod=~"api-.*"`, `env!="prod"`.
func matcherToFilterString(m SilenceMatcherParam) string {
	isEqual := m.IsEqual == nil || *m.IsEqual
	var op string
	switch {
	case m.IsRegex && isEqual:
		op = "=~"
	case m.IsRegex && !isEqual:
		op = "!~"
	case !m.IsRegex && !isEqual:
		op = "!="
	default:
		op = "="
	}
	return fmt.Sprintf("%s%s%q", m.Name, op, m.Value)
}

// toPostableSilence builds the Alertmanager v2 request body for create/update,
// applying the created_by default and carrying the silence id through for
// updates. SilenceMatcherParam stays the tool-facing input shape (plain fields
// so the generated JSON schema is readable); models.Matcher is what goes on the
// wire.
func (p ManageSilencesParams) toPostableSilence() (models.PostableSilence, error) {
	startsAt, err := parseRFC3339("starts_at", p.StartsAt)
	if err != nil {
		return models.PostableSilence{}, err
	}
	endsAt, err := parseRFC3339("ends_at", p.EndsAt)
	if err != nil {
		return models.PostableSilence{}, err
	}

	createdBy := defaultSilenceCreatedBy
	if p.CreatedBy != nil && *p.CreatedBy != "" {
		createdBy = *p.CreatedBy
	}
	comment := derefSilenceStr(p.Comment)

	matchers := make(models.Matchers, 0, len(p.Matchers))
	for _, m := range p.Matchers {
		name, value, isRegex := m.Name, m.Value, m.IsRegex
		matchers = append(matchers, &models.Matcher{
			Name:    &name,
			Value:   &value,
			IsRegex: &isRegex,
			IsEqual: m.IsEqual,
		})
	}

	start, end := strfmt.DateTime(startsAt), strfmt.DateTime(endsAt)
	s := models.PostableSilence{
		Silence: models.Silence{
			Matchers:  matchers,
			StartsAt:  &start,
			EndsAt:    &end,
			Comment:   &comment,
			CreatedBy: &createdBy,
		},
	}
	if p.SilenceID != nil {
		s.ID = *p.SilenceID
	}
	return s, nil
}

func derefSilenceStr(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// manageSilencesRead backs the read-only tool variant
// (list_notification_groups/list/get only).
func manageSilencesRead(ctx context.Context, args ManageSilencesReadParams) (any, error) {
	if err := args.validate(); err != nil {
		return nil, fmt.Errorf("alerting_silences_read: %w", err)
	}

	c, err := newAlertingClientFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("alerting_silences_read: %w", err)
	}
	basePath := alertmanagerBasePathForDatasource(args.DatasourceUID)

	switch args.Operation {
	case "list_notification_groups":
		groupLimit, err := args.validateGroupLimit()
		if err != nil {
			return nil, fmt.Errorf("alerting_silences_read: %w", err)
		}
		limitAlerts, err := args.validateLimitAlerts()
		if err != nil {
			return nil, fmt.Errorf("alerting_silences_read: %w", err)
		}
		groups, err := c.getAlertGroups(ctx, basePath, args.toGetAlertGroupsOpts())
		if err != nil {
			return nil, err
		}
		return listNotificationGroups(groups, groupLimit, limitAlerts), nil
	case "list":
		return c.listSilences(ctx, basePath, buildSilenceFilters(args.RuleUID, args.Matchers))
	case "get":
		return c.getSilence(ctx, basePath, *args.SilenceID)
	}
	return nil, fmt.Errorf("alerting_silences_read: unknown operation %q", args.Operation)
}

func manageSilencesWrite(ctx context.Context, args ManageSilencesParams) (any, error) {
	if err := args.validate(); err != nil {
		return nil, fmt.Errorf("alerting_silences_write: %w", err)
	}

	c, err := newAlertingClientFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("alerting_silences_write: %w", err)
	}
	basePath := alertmanagerBasePathForDatasource(args.DatasourceUID)

	switch args.Operation {
	case "create", "update":
		s, err := args.toPostableSilence()
		if err != nil {
			return nil, fmt.Errorf("alerting_silences_write: %w", err)
		}
		return c.createOrUpdateSilence(ctx, basePath, s)
	case "delete":
		return c.deleteSilence(ctx, basePath, *args.SilenceID)
	}
	return nil, fmt.Errorf("alerting_silences_write: unknown operation %q", args.Operation)
}

// alertmanagerRequest performs a JSON HTTP request against the built-in
// Grafana Alertmanager v2 API, serving both the silence and notification group
// endpoints. Unlike makeRequest it accepts any method + body and treats any 2xx
// as success, decoding the response only when a body is present (DELETE returns
// 200 with an empty body).
func (c *alertingClient) alertmanagerRequest(ctx context.Context, method, path string, params url.Values, body, out any) error {
	u := c.baseURL.JoinPath(path)
	if len(params) > 0 {
		u.RawQuery = params.Encode()
	}
	p := u.String()

	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("failed to marshal request body: %w", err)
		}
		reqBody = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, p, reqBody)
	if err != nil {
		return fmt.Errorf("failed to create request to %s: %w", p, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to execute request to %s: %w", p, err)
	}
	defer func() {
		_ = resp.Body.Close() //nolint:errcheck
	}()

	bodyBytes, err := readResponseBody(resp.Body, defaultResponseLimitBytes)
	if err != nil {
		// Keep the status code even when the body is unreadable or oversized:
		// it is usually the only actionable part of a failed request.
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("grafana API returned status code %d and the response body could not be read: %w", resp.StatusCode, err)
		}
		return fmt.Errorf("failed to read response body from %s: %w", p, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("grafana API returned status code %d: %s", resp.StatusCode, string(bodyBytes))
	}

	if out == nil || len(bytes.TrimSpace(bodyBytes)) == 0 {
		return nil
	}
	if err := json.Unmarshal(bodyBytes, out); err != nil {
		return fmt.Errorf("failed to decode response from %s: %w", p, err)
	}
	return nil
}

func (c *alertingClient) listSilences(ctx context.Context, basePath string, filters []string) (models.GettableSilences, error) {
	params := url.Values{}
	for _, f := range filters {
		params.Add("filter", f)
	}
	var out models.GettableSilences
	if err := c.alertmanagerRequest(ctx, http.MethodGet, basePath+"/silences", params, nil, &out); err != nil {
		return nil, fmt.Errorf("failed to list silences: %w", err)
	}
	return out, nil
}

func (c *alertingClient) getSilence(ctx context.Context, basePath, id string) (*models.GettableSilence, error) {
	var out models.GettableSilence
	path := basePath + "/silence/" + url.PathEscape(id)
	if err := c.alertmanagerRequest(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return nil, fmt.Errorf("failed to get silence %q: %w", id, err)
	}
	return &out, nil
}

// createSilenceResponse is the body returned by POST /silences. The generated
// equivalent (models.PostSilencesOKBody) lives in the alertmanager restapi
// operations package, which would drag in the go-openapi runtime for a
// single-field envelope, so it stays hand-rolled here.
type createSilenceResponse struct {
	SilenceID string `json:"silenceID"`
}

func (c *alertingClient) createOrUpdateSilence(ctx context.Context, basePath string, s models.PostableSilence) (*createSilenceResponse, error) {
	var out createSilenceResponse
	if err := c.alertmanagerRequest(ctx, http.MethodPost, basePath+"/silences", nil, s, &out); err != nil {
		return nil, fmt.Errorf("failed to create/update silence: %w", err)
	}
	return &out, nil
}

func (c *alertingClient) deleteSilence(ctx context.Context, basePath, id string) (any, error) {
	path := basePath + "/silence/" + url.PathEscape(id)
	if err := c.alertmanagerRequest(ctx, http.MethodDelete, path, nil, nil, nil); err != nil {
		return nil, fmt.Errorf("failed to delete silence %q: %w", id, err)
	}
	return map[string]string{"status": "deleted", "silence_id": id}, nil
}

var AlertSilencesRead = mcpgrafana.MustTool(
	"alerting_silences_read",
	alertSilencesReadDescription,
	manageSilencesRead,
	mcpgrafana.WithTitleAnnotation("Read alerting silences and notification groups"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions("alert.silences:read", "alert.instances:read"),
	// datasource_uid reads an external Alertmanager through the datasource proxy,
	// which is authorized by alert.instances.external:read.
	mcpgrafana.RequiresPermissions("alert.instances.external:read"),
)

var AlertSilencesWrite = mcpgrafana.MustTool(
	"alerting_silences_write",
	alertSilencesWriteDescription,
	manageSilencesWrite,
	mcpgrafana.WithTitleAnnotation("Write alerting silences"),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(true),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	// General (not rule-scoped) silences are gated on alert.instances:*, not
	// alert.silences:*.
	mcpgrafana.RequiresPermissions(
		"alert.silences:read", "alert.silences:create", "alert.silences:write",
		"alert.instances:read", "alert.instances:create", "alert.instances:write",
	),
	// datasource_uid writes to an external Alertmanager through the datasource
	// proxy, which is authorized by alert.instances.external:read and
	// alert.instances.external:write.
	mcpgrafana.RequiresPermissions("alert.instances.external:read", "alert.instances.external:write"),
)
