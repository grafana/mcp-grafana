package tools

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/prometheus/alertmanager/api/v2/models"
)

const (
	// DefaultListNotificationGroupsLimit caps how many notification groups one
	// call returns when the caller does not set group_limit.
	DefaultListNotificationGroupsLimit = 200
	// maxNotificationGroupsLimit is the hard limit on the number of groups.
	maxNotificationGroupsLimit = 200
)

// AlertGroupFilterParams contains the notification group filters accepted by
// the built-in Grafana Alertmanager alerts/groups endpoint, plus the output
// limits applied to its response.
type AlertGroupFilterParams struct {
	Active    *bool    `json:"active,omitempty" jsonschema:"description=Include active alerts. The API defaults to true when omitted; set false to exclude them."`
	Silenced  *bool    `json:"silenced,omitempty" jsonschema:"description=Include silenced alerts. The API defaults to true when omitted; set false to exclude them."`
	Inhibited *bool    `json:"inhibited,omitempty" jsonschema:"description=Include inhibited alerts. The API defaults to true when omitted; set false to exclude them."`
	Filter    []string `json:"filter,omitempty" jsonschema:"description=Label matchers to filter groups by (e.g. 'severity=critical')."`
	Receiver  string   `json:"receiver,omitempty" jsonschema:"description=Receiver name regular expression to filter groups by."`
	// GroupLimit caps the number of groups in the response. Zero means the
	// default; the result is capped at maxNotificationGroupsLimit.
	GroupLimit int `json:"group_limit,omitempty" jsonschema:"description=Maximum number of notification groups to return (default 200\\, max 200)."`
	// LimitAlerts caps the alert instances kept per group. Zero omits alerts.
	LimitAlerts int `json:"limit_alerts,omitempty" jsonschema:"description=Maximum alert instances to keep per group (max 200). Zero omits alerts."`
}

// isSet reports whether any group-specific field was supplied.
func (f AlertGroupFilterParams) isSet() bool {
	return f.Active != nil || f.Silenced != nil || f.Inhibited != nil ||
		len(f.Filter) > 0 || f.Receiver != "" || f.GroupLimit != 0 || f.LimitAlerts != 0
}

// validateGroupLimit checks the group_limit range and returns the effective
// limit.
func (f AlertGroupFilterParams) validateGroupLimit() (int, error) {
	if f.GroupLimit < 0 {
		return 0, fmt.Errorf("invalid group_limit: %d, must be >= 0", f.GroupLimit)
	}
	return min(f.GroupLimit, maxNotificationGroupsLimit), nil
}

// validateLimitAlerts checks the limit_alerts range and returns the effective
// per-group limit.
func (f AlertGroupFilterParams) validateLimitAlerts() (int, error) {
	if f.LimitAlerts < 0 {
		return 0, fmt.Errorf("invalid limit_alerts: %d, must be >= 0", f.LimitAlerts)
	}
	return min(f.LimitAlerts, maxAlertsLimit), nil
}

func (f AlertGroupFilterParams) toGetAlertGroupsOpts() *GetAlertGroupsOpts {
	return &GetAlertGroupsOpts{
		Active:    f.Active,
		Silenced:  f.Silenced,
		Inhibited: f.Inhibited,
		Filter:    f.Filter,
		Receiver:  f.Receiver,
	}
}

// GetAlertGroupsOpts contains optional filtering parameters for the
// Grafana built-in Alertmanager alerts/groups endpoint.
type GetAlertGroupsOpts struct {
	Active    *bool    // Return active alerts (nil means the API default of true)
	Silenced  *bool    // Return silenced alerts (nil means the API default of true)
	Inhibited *bool    // Return inhibited alerts (nil means the API default of true)
	Filter    []string // Label matchers (e.g. "severity=critical")
	Receiver  string   // Filter by receiver name (regular expression)
}

func (o *GetAlertGroupsOpts) queryValues() url.Values {
	params := url.Values{}
	if o.Active != nil {
		params.Set("active", strconv.FormatBool(*o.Active))
	}
	if o.Silenced != nil {
		params.Set("silenced", strconv.FormatBool(*o.Silenced))
	}
	if o.Inhibited != nil {
		params.Set("inhibited", strconv.FormatBool(*o.Inhibited))
	}
	for _, f := range o.Filter {
		params.Add("filter", f)
	}
	if o.Receiver != "" {
		params.Set("receiver", o.Receiver)
	}
	return params
}

// GetAlertGroups fetches notification groups from the Grafana built-in
// Alertmanager, the same data the /alerting/groups page shows.
func (c *alertingClient) GetAlertGroups(ctx context.Context, opts *GetAlertGroupsOpts) ([]*models.AlertGroup, error) {
	return c.getAlertGroups(ctx, alertmanagerBasePath, opts)
}

// getAlertGroups fetches notification groups from the Alertmanager at basePath,
// which may be Grafana's built-in Alertmanager or an external datasource proxy.
func (c *alertingClient) getAlertGroups(ctx context.Context, basePath string, opts *GetAlertGroupsOpts) ([]*models.AlertGroup, error) {
	var params url.Values
	if opts != nil {
		params = opts.queryValues()
	}
	var out []*models.AlertGroup
	if err := c.alertmanagerRequest(ctx, http.MethodGet, basePath+"/alerts/groups", params, nil, &out); err != nil {
		return nil, fmt.Errorf("failed to get alert groups: %w", err)
	}
	return out, nil
}

// NotificationGroupsResult is the 'list_notification_groups' result.
// Truncated reports that groups or per-group alerts were cut to the requested
// limits.
type NotificationGroupsResult struct {
	Groups    []*models.AlertGroup `json:"groups"`
	Truncated bool                 `json:"truncated"`
}

// listNotificationGroups applies the output limits to the API response. Both
// limits are already validated and capped by the caller.
func listNotificationGroups(groups []*models.AlertGroup, groupLimit, limitAlerts int) *NotificationGroupsResult {
	if groupLimit <= 0 {
		groupLimit = DefaultListNotificationGroupsLimit
	}
	result := &NotificationGroupsResult{Groups: groups}
	if len(result.Groups) > groupLimit {
		result.Groups = result.Groups[:groupLimit]
		result.Truncated = true
	}
	for _, group := range result.Groups {
		if group == nil {
			continue
		}
		switch {
		case limitAlerts == 0:
			group.Alerts = nil
		case len(group.Alerts) > limitAlerts:
			// Copy before reslicing so the client's slice is not mutated.
			group.Alerts = slices.Clone(group.Alerts[:limitAlerts])
			result.Truncated = true
		}
	}
	return result
}
