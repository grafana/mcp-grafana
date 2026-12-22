package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/grafana/grafana-openapi-client-go/client/provisioning"
	"github.com/grafana/grafana-openapi-client-go/models"
	"github.com/prometheus/alertmanager/config"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/internal/datasource"
)

type ListContactPointsParams struct {
	DatasourceUID *string `json:"datasourceUid,omitempty" jsonschema:"description=Optional: UID of an Alertmanager-compatible datasource to query for receivers. If omitted\\, returns Grafana-managed contact points."`
	Limit         int     `json:"limit,omitempty" jsonschema:"description=The maximum number of contact points to return\\, each with all of its integrations. Default is 100."`
	Name          *string `json:"name,omitempty" jsonschema:"description=Filter contact points by name"`
}

func (p ListContactPointsParams) validate() error {
	if p.Limit < 0 {
		return fmt.Errorf("invalid limit: %d, must be greater than 0", p.Limit)
	}
	return nil
}

type contactPointSummary struct {
	UID           string  `json:"uid"`
	Name          string  `json:"name"`
	Type          *string `json:"type,omitempty"`
	DatasourceUID string  `json:"datasource_uid,omitempty"`
}

func createContactPoint(ctx context.Context, args ManageRoutingWriteParams) (*contactPointSummary, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)
	params := provisioning.NewPostContactpointsParams().WithContext(ctx).WithBody(&models.EmbeddedContactPoint{
		Name:                  args.Name,
		Type:                  &args.Type,
		Settings:              args.Settings,
		UID:                   args.UID,
		DisableResolveMessage: args.DisableResolveMessage,
	})
	if args.DisableProvenance == nil || *args.DisableProvenance {
		header := "true"
		params.WithXDisableProvenance(&header)
	}
	response, err := c.Provisioning.PostContactpoints(params)
	if err != nil {
		return nil, fmt.Errorf("create contact point: %w", explainForbidden(err, contactPointsWritePermissions))
	}
	return &contactPointSummary{
		UID:  response.Payload.UID,
		Name: response.Payload.Name,
		Type: response.Payload.Type,
	}, nil
}

func listContactPoints(ctx context.Context, args ListContactPointsParams) ([]contactPointSummary, error) {
	if err := args.validate(); err != nil {
		return nil, fmt.Errorf("list contact points: %w", err)
	}

	if args.DatasourceUID != nil && *args.DatasourceUID != "" {
		return listAlertmanagerReceivers(ctx, args)
	}

	c := mcpgrafana.GrafanaClientFromContext(ctx)

	params := provisioning.NewGetContactpointsParams().WithContext(ctx)
	if args.Name != nil {
		params.Name = args.Name
	}

	response, err := c.Provisioning.GetContactpoints(params)
	if err != nil {
		return nil, fmt.Errorf("list contact points: %w", explainForbidden(err, contactPointsReadPermissions))
	}

	summaries := summarizeContactPoints(response.Payload)
	// The receivers API only adds to the list, so if it fails, keep what provisioning returned.
	if withReceivers, err := appendReceiversProvisioningOmits(ctx, summaries, args.Name); err == nil {
		summaries = withReceivers
	}
	return limitContactPoints(summaries, args.Limit), nil
}

// appendReceiversProvisioningOmits adds the receivers and integrations the
// provisioning API skips: receivers without integrations, and integrations
// that are not v1, such as ones imported from Mimir or Alertmanager.
func appendReceiversProvisioningOmits(ctx context.Context, summaries []contactPointSummary, name *string) ([]contactPointSummary, error) {
	seenUIDs := make(map[string]struct{}, len(summaries))
	seenNames := make(map[string]struct{}, len(summaries))
	for _, cp := range summaries {
		seenUIDs[cp.UID] = struct{}{}
		seenNames[cp.Name] = struct{}{}
	}
	err := eachReceiver(ctx, func(r *receiverObject) bool {
		title := r.Spec.Title
		if name != nil && *name != "" && title != *name {
			return true
		}
		if len(r.Spec.Integrations) == 0 {
			if _, ok := seenNames[title]; !ok {
				summaries = append(summaries, contactPointSummary{UID: r.Metadata.Name, Name: title})
			}
			return true
		}
		for _, in := range r.Spec.Integrations {
			if _, ok := seenUIDs[in.UID]; ok {
				continue
			}
			integrationType := in.Type
			summaries = append(summaries, contactPointSummary{UID: in.UID, Name: title, Type: &integrationType})
		}
		return true
	})
	return summaries, err
}

// limitContactPoints returns the first limit contact points, each with all of
// its integrations listed together. Entries are integrations, not contact points.
func limitContactPoints(summaries []contactPointSummary, limit int) []contactPointSummary {
	if limit == 0 {
		limit = DefaultListContactPointsLimit
	}
	var order []string
	groups := make(map[string][]contactPointSummary)
	for _, cp := range summaries {
		if _, ok := groups[cp.Name]; !ok {
			if len(order) == limit {
				continue
			}
			order = append(order, cp.Name)
		}
		groups[cp.Name] = append(groups[cp.Name], cp)
	}
	result := make([]contactPointSummary, 0, len(summaries))
	for _, name := range order {
		result = append(result, groups[name]...)
	}
	return result
}

func summarizeContactPoints(contactPoints []*models.EmbeddedContactPoint) []contactPointSummary {
	result := make([]contactPointSummary, 0, len(contactPoints))
	for _, cp := range contactPoints {
		result = append(result, contactPointSummary{
			UID:  cp.UID,
			Name: cp.Name,
			Type: cp.Type,
		})
	}
	return result
}

func listAlertmanagerReceivers(ctx context.Context, args ListContactPointsParams) ([]contactPointSummary, error) {
	dsUID := *args.DatasourceUID

	ds, err := datasource.ByUID(ctx, dsUID)
	if err != nil {
		return nil, fmt.Errorf("datasource %s: %w", dsUID, err)
	}

	if !isAlertmanagerDatasource(ds.Type) {
		return nil, fmt.Errorf("datasource %s (type: %s) is not an Alertmanager datasource", dsUID, ds.Type)
	}

	implementation := defaultAlertmanagerImplementation
	if ds.JSONData != nil {
		if jsonDataMap, ok := ds.JSONData.(map[string]interface{}); ok {
			if impl, ok := jsonDataMap["implementation"].(string); ok && impl != "" {
				implementation = impl
			}
		}
	}

	client, err := newAlertingClientFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("creating alerting client: %w", err)
	}

	cfg, err := client.GetAlertmanagerConfig(ctx, dsUID, implementation)
	if err != nil {
		return nil, fmt.Errorf("querying Alertmanager config: %w", err)
	}

	receivers := convertReceiversToContactPoints(cfg.Receivers)

	if args.Name != nil && *args.Name != "" {
		receivers = filterContactPointsByName(receivers, *args.Name)
	}

	if args.Limit > 0 && len(receivers) > args.Limit {
		receivers = receivers[:args.Limit]
	} else if args.Limit == 0 && len(receivers) > DefaultListContactPointsLimit {
		receivers = receivers[:DefaultListContactPointsLimit]
	}

	return receivers, nil
}

func isAlertmanagerDatasource(dsType string) bool {
	dsType = strings.ToLower(dsType)
	return strings.Contains(dsType, "alertmanager")
}

func convertReceiversToContactPoints(receivers []config.Receiver) []contactPointSummary {
	result := make([]contactPointSummary, 0, len(receivers))
	for _, r := range receivers {
		result = append(result, contactPointSummary{
			Name: r.Name,
		})
	}
	return result
}

func filterContactPointsByName(cps []contactPointSummary, name string) []contactPointSummary {
	filtered := make([]contactPointSummary, 0, len(cps))
	for _, cp := range cps {
		if cp.Name == name {
			filtered = append(filtered, cp)
		}
	}
	return filtered
}
