package tools

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/prometheus/alertmanager/api/v2/models"
)

// alertGroupFilterParams contains the notification group filters accepted by
// the built-in Grafana Alertmanager alerts/groups endpoint. The read-only
// params embed it directly so the generated JSON schema exposes them as plain
// top-level fields.
type alertGroupFilterParams struct {
	Active    *bool    `json:"active,omitempty" jsonschema:"description=Return active alerts. When omitted the API defaults to true. To see only active alerts set active=true and silenced=false and inhibited=false. Only used when listing notification groups."`
	Silenced  *bool    `json:"silenced,omitempty" jsonschema:"description=Return silenced alerts. When omitted the API defaults to true. Set to false to exclude silenced alerts. Only used when listing notification groups."`
	Inhibited *bool    `json:"inhibited,omitempty" jsonschema:"description=Return inhibited alerts. When omitted the API defaults to true. Set to false to exclude inhibited alerts. Only used when listing notification groups."`
	Filter    []string `json:"filter,omitempty" jsonschema:"description=Label matchers to filter notification groups by (e.g. 'severity=critical'). Only used when listing notification groups."`
	Receiver  string   `json:"receiver,omitempty" jsonschema:"description=Filter notification groups by receiver name (regular expression). Only used when listing notification groups."`
}

func (f alertGroupFilterParams) toGetAlertGroupsOpts() *GetAlertGroupsOpts {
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
	var params url.Values
	if opts != nil {
		params = opts.queryValues()
	}
	var out []*models.AlertGroup
	if err := c.alertmanagerRequest(ctx, http.MethodGet, alertmanagerBasePath+"/alerts/groups", params, nil, &out); err != nil {
		return nil, fmt.Errorf("failed to get alert groups: %w", err)
	}
	return out, nil
}
