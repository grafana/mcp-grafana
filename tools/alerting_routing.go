package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/grafana/grafana-openapi-client-go/client/provisioning"
	"github.com/grafana/grafana-openapi-client-go/models"
	"github.com/prometheus/alertmanager/matcher/compat"
	amlabels "github.com/prometheus/alertmanager/pkg/labels"
	"github.com/prometheus/common/promslog"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const manageRoutingDescription = `Manage Grafana alerting routing configuration, including notification policies, contact points and time intervals.

Notification policies define how alerts are grouped, routed, and which contact points receive them.
Time intervals define active/mute periods for alert notifications.

When to use:
- Understanding how alerts are routed to contact points/receivers
- Debugging why an alert went to a specific receiver
- Checking grouping, timing, or mute interval settings

Does not show alert rule configuration or state.`

// ManageRoutingParams is the param struct for the alerting_manage_routing tool.
type ManageRoutingParams struct {
	Operation         string  `json:"operation" jsonschema:"required,enum=get_notification_policies,enum=get_contact_points,enum=get_contact_point,enum=get_time_intervals,enum=get_time_interval,description=The operation to perform: 'get_notification_policies' to retrieve the notification policy tree\\, 'get_contact_points' to list all contact points\\, 'get_contact_point' to get a specific contact point by name\\, 'get_time_intervals' to list all time intervals\\, 'get_time_interval' to get a specific time interval by name"`
	DatasourceUID     *string `json:"datasource_uid,omitempty" jsonschema:"description=Optional: UID of an Alertmanager-compatible datasource to query for receivers. If omitted\\, returns Grafana-managed contact points. Only used with get_contact_points."`
	Name              *string `json:"name,omitempty" jsonschema:"description=Filter contact points by name (exact match). Only used with get_contact_points."`
	ContactPointTitle *string `json:"contact_point_title,omitempty" jsonschema:"description=Title of the contact point to retrieve (required for get_contact_point operation)"`
	TimeIntervalName  *string `json:"time_interval_name,omitempty" jsonschema:"description=Name of the time interval to retrieve (required for get_time_interval operation)"`
	Limit             int     `json:"limit,omitempty" jsonschema:"description=The maximum number of contact points to return\\, each with all of its integrations. Default is 100. Only used with get_contact_points."`
}

func (p ManageRoutingParams) validate() error {
	switch p.Operation {
	case "get_notification_policies":
		return nil
	case "get_contact_points":
		if p.Limit < 0 {
			return fmt.Errorf("invalid limit: %d, must be >= 0", p.Limit)
		}
		return nil
	case "get_contact_point":
		if p.ContactPointTitle == nil || *p.ContactPointTitle == "" {
			return fmt.Errorf("contact_point_title is required for 'get_contact_point' operation")
		}
		return nil
	case "get_time_intervals":
		return nil
	case "get_time_interval":
		if p.TimeIntervalName == nil || *p.TimeIntervalName == "" {
			return fmt.Errorf("time_interval_name is required for 'get_time_interval' operation")
		}
		return nil
	default:
		return fmt.Errorf("unknown operation %q, must be one of: get_notification_policies, get_contact_points, get_contact_point, get_time_intervals, get_time_interval", p.Operation)
	}
}

func (p ManageRoutingParams) toListContactPointsParams() ListContactPointsParams {
	return ListContactPointsParams{
		DatasourceUID: p.DatasourceUID,
		Limit:         p.Limit,
		Name:          p.Name,
	}
}

func manageRouting(ctx context.Context, args ManageRoutingParams) (any, error) {
	if err := args.validate(); err != nil {
		return nil, fmt.Errorf("alerting_manage_routing: %w", err)
	}

	switch args.Operation {
	case "get_notification_policies":
		return getNotificationPolicies(ctx)
	case "get_contact_points":
		return listContactPoints(ctx, args.toListContactPointsParams())
	case "get_contact_point":
		return getContactPointDetail(ctx, *args.ContactPointTitle)
	case "get_time_intervals":
		return getTimeIntervals(ctx)
	case "get_time_interval":
		return getTimeInterval(ctx, *args.TimeIntervalName)
	}
	return nil, fmt.Errorf("alerting_manage_routing: unknown operation %q", args.Operation)
}

// getNotificationPolicies retrieves the full notification policy tree.
func getNotificationPolicies(ctx context.Context) (*models.Route, error) {
	client, err := newAlertingClientFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("get notification policies: %w", err)
	}
	resp, err := client.makeRequest(ctx, "/api/v1/provisioning/policies", nil)
	if err != nil {
		return nil, fmt.Errorf("get notification policies: %w", err)
	}
	defer func() {
		_ = resp.Body.Close() //nolint:errcheck
	}()
	body, err := readResponseBody(resp.Body, defaultResponseLimitBytes)
	if err != nil {
		return nil, fmt.Errorf("get notification policies: %w", err)
	}
	var tree policyRoute
	if err := json.Unmarshal(body, &tree); err != nil {
		return nil, fmt.Errorf("get notification policies: %w", err)
	}
	route, err := tree.toModel()
	if err != nil {
		return nil, fmt.Errorf("get notification policies: %w", err)
	}
	return route, nil
}

var parsePolicyMatcher = compat.FallbackMatcherParser(promslog.NewNopLogger())

// policyRoute decodes matchers as the Alertmanager strings Grafana sends, not the objects models.Route declares.
type policyRoute struct {
	models.Route
	Matchers []string       `json:"matchers,omitempty"`
	Routes   []*policyRoute `json:"routes,omitempty"`
}

func (r *policyRoute) toModel() (*models.Route, error) {
	route := r.Route
	route.Matchers = nil
	for _, s := range r.Matchers {
		m, err := parsePolicyMatcher(s, "grafana")
		if err != nil {
			return nil, fmt.Errorf("parse matcher %q: %w", s, err)
		}
		isRegex := m.Type == amlabels.MatchRegexp || m.Type == amlabels.MatchNotRegexp
		route.Matchers = append(route.Matchers, &models.Matcher{
			Name:    &m.Name,
			Value:   &m.Value,
			IsRegex: &isRegex,
			IsEqual: m.Type == amlabels.MatchEqual || m.Type == amlabels.MatchRegexp,
		})
	}
	route.Routes = nil
	for _, child := range r.Routes {
		c, err := child.toModel()
		if err != nil {
			return nil, err
		}
		route.Routes = append(route.Routes, c)
	}
	return &route, nil
}

// getContactPointDetail retrieves full details for a contact point by name,
// including integration settings (unlike the list which returns summaries).
// The provisioning API omits receivers without v1 integrations, so a name it
// does not return is looked up through the receivers API before reporting it
// missing.
func getContactPointDetail(ctx context.Context, name string) (any, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)
	params := provisioning.NewGetContactpointsParams().WithContext(ctx)
	params.Name = &name
	resp, err := c.Provisioning.GetContactpoints(params)
	if err != nil {
		return nil, fmt.Errorf("get contact point %q: %w", name, explainForbidden(err, contactPointsReadPermissions))
	}
	if len(resp.Payload) > 0 {
		// Keep the slice type callers and earlier releases returned.
		return []*models.EmbeddedContactPoint(resp.Payload), nil
	}
	receiver, err := findReceiverByTitle(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("contact point %q not found by the provisioning API, and the receivers API lookup failed: %w", name, err)
	}
	if receiver == nil {
		return nil, fmt.Errorf("contact point %q not found", name)
	}
	return receiver, nil
}

// muteTimingSummary is a compact representation of a mute timing for list output.
type muteTimingSummary struct {
	Name          string                     `json:"name"`
	TimeIntervals []*models.TimeIntervalItem `json:"time_intervals,omitempty"`
}

// getTimeIntervals retrieves all mute timings / time intervals.
func getTimeIntervals(ctx context.Context) ([]muteTimingSummary, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)
	resp, err := c.Provisioning.GetMuteTimingsWithParams(
		provisioning.NewGetMuteTimingsParamsWithContext(ctx),
	)
	if err != nil {
		return nil, fmt.Errorf("get time intervals: %w", explainForbidden(err, timeIntervalsReadPermissions))
	}
	result := make([]muteTimingSummary, 0, len(resp.Payload))
	for _, mt := range resp.Payload {
		result = append(result, muteTimingSummary{
			Name:          mt.Name,
			TimeIntervals: mt.TimeIntervals,
		})
	}
	return result, nil
}

// getTimeInterval retrieves a specific mute timing by name.
func getTimeInterval(ctx context.Context, name string) (*models.MuteTimeInterval, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)
	resp, err := c.Provisioning.GetMuteTimingWithParams(
		provisioning.NewGetMuteTimingParamsWithContext(ctx).WithName(name),
	)
	if err != nil {
		return nil, fmt.Errorf("get time interval %q: %w", name, explainForbidden(err, timeIntervalsReadPermissions))
	}
	return resp.Payload, nil
}

var ManageRouting = mcpgrafana.MustTool(
	"alerting_manage_routing",
	manageRoutingDescription,
	manageRouting,
	mcpgrafana.WithTitleAnnotation("Manage alerting routing"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	// Each Grafana read route accepts the legacy alert.notifications:read or a
	// fine-grained action: receivers:read (contact points), time-intervals:read
	// (time intervals), and routes:read or routingtrees:get (policies). Each is
	// declared so the on-behalf-of token carries whichever the user holds.
	mcpgrafana.RequiresPermissions(
		"alert.notifications:read",
		"alert.notifications.receivers:read",
		"alert.notifications.time-intervals:read",
		"alert.notifications.routes:read",
		"notifications.alerting.grafana.app/routingtrees:get",
		"alert.notifications.external:read",
	),
	// datasource_uid reads an external Alertmanager through the datasource proxy.
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)

// ManageRoutingWriteParams is the param struct for alerting_routing_write.
type ManageRoutingWriteParams struct {
	ManagedBy             string         `json:"managed_by,omitempty" jsonschema:"enum=grafana,enum=datasource,default=grafana,description=Creation target. Omission defaults to Grafana-managed. Select datasource when requested or clearly established by conversation or environment context."`
	DatasourceUID         string         `json:"datasource_uid,omitempty" jsonschema:"description=External Mimir/Cortex Alertmanager UID. Only for managed_by=datasource. Omit to select the sole compatible datasource. Ambiguity returns candidates for selection."`
	Operation             string         `json:"operation" jsonschema:"required,enum=create_contact_point,description=The operation to perform: 'create_contact_point'"`
	Name                  string         `json:"name" jsonschema:"required,description=Contact point name. Integrations with the same name are grouped together."`
	Type                  string         `json:"type" jsonschema:"required,description=Integration type (for example email\\, slack or webhook)."`
	Settings              map[string]any `json:"settings" jsonschema:"required,description=Integration-specific settings as a JSON object (for example {\"addresses\":\"team@example.com\"} for email)."`
	UID                   string         `json:"uid,omitempty" jsonschema:"description=Optional integration UID. Grafana generates one if omitted."`
	DisableResolveMessage bool           `json:"disable_resolve_message,omitempty" jsonschema:"description=Disable resolved notifications. Defaults to false."`
	DisableProvenance     *bool          `json:"disable_provenance,omitempty" jsonschema:"description=Keep the contact point editable in the Grafana UI. Defaults to true."`
}

var contactPointUIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,40}$`)

func (p ManageRoutingWriteParams) validate() error {
	if err := validateAlertingTarget(p.ManagedBy, p.DatasourceUID); err != nil {
		return err
	}
	if p.ManagedBy == "datasource" {
		if p.UID != "" || p.DisableProvenance != nil {
			return fmt.Errorf("uid and disable_provenance apply only to Grafana-managed contact points")
		}
		if _, ok := p.Settings["send_resolved"]; ok {
			return fmt.Errorf("use disable_resolve_message instead of settings.send_resolved")
		}
	}
	if p.Operation != "create_contact_point" {
		return fmt.Errorf("unknown operation %q, must be create_contact_point", p.Operation)
	}
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("name is required for 'create_contact_point'")
	}
	if strings.TrimSpace(p.Type) == "" {
		return fmt.Errorf("type is required for 'create_contact_point'")
	}
	if len(p.Settings) == 0 {
		return fmt.Errorf("settings must be a non-empty JSON object")
	}
	if p.UID != "" && !contactPointUIDPattern.MatchString(p.UID) {
		return fmt.Errorf("uid must contain 1 to 40 letters, digits, underscores or hyphens")
	}
	return nil
}

func manageRoutingWrite(ctx context.Context, args ManageRoutingWriteParams) (*contactPointSummary, error) {
	if err := args.validate(); err != nil {
		return nil, fmt.Errorf("alerting_routing_write: %w", err)
	}
	if args.ManagedBy == "datasource" {
		return createExternalContactPoint(ctx, args)
	}
	return createContactPoint(ctx, args)
}

var AlertRoutingWrite = mcpgrafana.MustTool(
	"alerting_routing_write",
	`Create Grafana-managed contact points for alert notifications using operation 'create_contact_point'.
Requires name, type and integration-specific settings. Returns uid, name and type without settings or secrets.
Grafana-managed is the default and remains editable in the UI. Use managed_by='datasource' for an external Mimir/Cortex Alertmanager receiver when requested or when established conversation or environment context clearly identifies an external Alertmanager workflow. An external query datasource or an empty Grafana contact point list alone is insufficient. Ask if context conflicts.
Use native Alertmanager settings (email: to, webhook: url). Without datasource_uid select the sole compatible datasource, or return candidates for selection if ambiguous. Does not change notification routes.`,
	manageRoutingWrite,
	mcpgrafana.WithTitleAnnotation("Write alerting routing"),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithIdempotentHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	// POST /api/v1/provisioning/contact-points: receivers:create plus
	// provenance:write.
	mcpgrafana.RequiresPermissions("alert.notifications.receivers:create", "alert.provisioning.provenance:write"),
	mcpgrafana.RequiresPermissions("datasources:read", "alert.notifications.external:read", "alert.notifications.external:write"),
)
