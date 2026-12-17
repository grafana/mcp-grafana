package tools

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"

	aapi "github.com/grafana/amixr-api-go-client"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// This file holds the OnCall tools that describe how an alert reaches a
// person: escalation chains, integrations with their routes, and outgoing
// webhooks. Like the other OnCall tools, each runs against the public OnCall
// API, or through the IRM plugin proxy when on-behalf-of tokens are present.
//
// Output types are allowlists, never the client structs. Integrations carry
// the inbound alert URL (a credential) and webhooks carry their target URL,
// headers and credentials, none of which may reach the model.

// Internal API paths, relative to irmProxyBasePath.
const (
	proxyEscalationChainsPath   = "escalation_chains/"
	proxyEscalationPoliciesPath = "escalation_policies/"
	proxyIntegrationsPath       = "alert_receive_channels/"
	proxyRoutesPath             = "channel_filters/"
	proxyWebhooksPath           = "webhooks/"
)

// teamID returns the team ID from the internal API's team field, which is
// null for resources without a team.
func teamID(team any) string {
	id, _ := team.(string)
	return id
}

func proxyListPath(base string, page int, search string) string {
	params := url.Values{}
	if page > 0 {
		params.Set("page", strconv.Itoa(page))
	}
	if search != "" {
		params.Set("search", search)
	}
	if len(params) == 0 {
		return base
	}
	return base + "?" + params.Encode()
}

// --- Escalation chains ---

type ListOnCallEscalationChainsParams struct {
	ChainID string `json:"chainId,omitempty" jsonschema:"description=The ID of the escalation chain to get details for. If provided\\, returns only that chain with its ordered escalation policies"`
	Name    string `json:"name,omitempty" jsonschema:"description=Filter escalation chains by name"`
	Page    int    `json:"page,omitempty" jsonschema:"description=The page number to return (1-based)"`
}

// OnCallEscalationChain is an escalation chain. Policies is only set when a
// single chain is requested.
type OnCallEscalationChain struct {
	ID       string                    `json:"id"`
	Name     string                    `json:"name"`
	TeamID   string                    `json:"team_id,omitempty"`
	Policies []*OnCallEscalationPolicy `json:"policies,omitempty"`
}

// OnCallEscalationPolicy is one step of an escalation chain, with Position
// its index in escalation order from 0. Which of the optional fields is set
// depends on Type.
type OnCallEscalationPolicy struct {
	ID                 string   `json:"id"`
	Position           int      `json:"position"`
	Type               string   `json:"type"`
	Important          bool     `json:"important,omitempty"`
	DurationSeconds    int      `json:"duration_seconds,omitempty"`
	UserIDs            []string `json:"user_ids,omitempty"`
	ScheduleID         string   `json:"schedule_id,omitempty"`
	TeamID             string   `json:"team_id,omitempty"`
	UserGroupID        string   `json:"user_group_id,omitempty"`
	WebhookID          string   `json:"webhook_id,omitempty"`
	NotifyIfTimeFrom   string   `json:"notify_if_time_from,omitempty"`
	NotifyIfTimeTo     string   `json:"notify_if_time_to,omitempty"`
	NumAlertsInWindow  int      `json:"num_alerts_in_window,omitempty"`
	NumMinutesInWindow int      `json:"num_minutes_in_window,omitempty"`
	Severity           string   `json:"severity,omitempty"`
}

func listOnCallEscalationChains(ctx context.Context, args ListOnCallEscalationChainsParams) ([]*OnCallEscalationChain, error) {
	if useOncallProxy(ctx) {
		return proxyListEscalationChains(ctx, args)
	}
	return amixrListEscalationChains(ctx, args)
}

// escalationPolicyListOptions adds the chain filter that aapi's
// ListEscalationOptions lacks.
type escalationPolicyListOptions struct {
	aapi.ListOptions
	EscalationChainID string `url:"escalation_chain_id,omitempty"`
}

func amixrListEscalationChains(ctx context.Context, args ListOnCallEscalationChainsParams) ([]*OnCallEscalationChain, error) {
	client, err := oncallClientFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting OnCall client: %w", err)
	}

	chainService := aapi.NewEscalationChainService(client)

	if args.ChainID != "" {
		chain, _, err := chainService.GetEscalationChain(args.ChainID, &aapi.GetEscalationChainOptions{})
		if err != nil {
			return nil, fmt.Errorf("getting OnCall escalation chain %s: %w", args.ChainID, err)
		}
		policies, err := amixrListChainPolicies(client, chain.ID)
		if err != nil {
			return nil, err
		}
		return []*OnCallEscalationChain{{ID: chain.ID, Name: chain.Name, TeamID: chain.TeamId, Policies: policies}}, nil
	}

	listOptions := &aapi.ListEscalationChainOptions{Name: args.Name}
	if args.Page > 0 {
		listOptions.Page = args.Page
	}
	response, _, err := chainService.ListEscalationChains(listOptions)
	if err != nil {
		return nil, fmt.Errorf("listing OnCall escalation chains: %w", err)
	}

	result := make([]*OnCallEscalationChain, 0, len(response.EscalationChains))
	for _, chain := range response.EscalationChains {
		result = append(result, &OnCallEscalationChain{ID: chain.ID, Name: chain.Name, TeamID: chain.TeamId})
	}
	return result, nil
}

// amixrListChainPolicies returns every policy of a chain, in escalation order.
func amixrListChainPolicies(client *aapi.Client, chainID string) ([]*OnCallEscalationPolicy, error) {
	var policies []*OnCallEscalationPolicy
	for page := 1; ; page++ {
		req, err := client.NewRequest("GET", "escalation_policies", &escalationPolicyListOptions{
			ListOptions:       aapi.ListOptions{Page: page},
			EscalationChainID: chainID,
		})
		if err != nil {
			return nil, fmt.Errorf("listing policies of OnCall escalation chain %s: %w", chainID, err)
		}
		var response aapi.PaginatedEscalationsResponse
		if _, err := client.Do(req, &response); err != nil {
			return nil, fmt.Errorf("listing policies of OnCall escalation chain %s: %w", chainID, err)
		}
		for _, e := range response.Escalations {
			// An OnCall that predates the escalation_chain_id filter ignores it.
			if e.EscalationChainId != chainID {
				continue
			}
			policies = append(policies, &OnCallEscalationPolicy{
				ID:                 e.ID,
				Position:           e.Position,
				Type:               derefStrOr(e.Type, ""),
				Important:          e.Important != nil && *e.Important,
				DurationSeconds:    derefIntOr(e.Duration, 0),
				UserIDs:            slices.Concat(derefStrSlice(e.PersonsToNotify), derefStrSlice(e.PersonsToNotifyEachTime)),
				ScheduleID:         derefStrOr(e.NotifyOnCallFromSchedule, ""),
				TeamID:             derefStrOr(e.TeamToNotify, ""),
				UserGroupID:        derefStrOr(e.GroupToNotify, ""),
				WebhookID:          derefStrOr(e.ActionToTrigger, ""),
				NotifyIfTimeFrom:   derefStrOr(e.NotifyIfTimeFrom, ""),
				NotifyIfTimeTo:     derefStrOr(e.NotifyIfTimeTo, ""),
				NumAlertsInWindow:  derefIntOr(e.NumAlertsInWindow, 0),
				NumMinutesInWindow: derefIntOr(e.NumMinutesInWindow, 0),
				Severity:           derefStrOr(e.Severity, ""),
			})
		}
		if response.Next == nil || *response.Next == "" {
			break
		}
	}
	sort.SliceStable(policies, func(i, j int) bool { return policies[i].Position < policies[j].Position })
	// OnCall keeps the old numbers when a step is deleted, which leaves gaps
	// that look like missing steps. Report the index, as the proxy path does.
	for i, p := range policies {
		p.Position = i
	}
	return policies, nil
}

// onCallEscalationChainInternal is the internal API response for a chain.
type onCallEscalationChainInternal struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Team any    `json:"team"`
}

// onCallEscalationPolicyInternal is the internal API response for a policy.
// Unlike the public API it has no position or type name, and the wait is a
// string of seconds.
type onCallEscalationPolicyInternal struct {
	ID                 string   `json:"id"`
	Step               int      `json:"step"`
	Important          bool     `json:"important"`
	WaitDelay          string   `json:"wait_delay"`
	NotifyToUsersQueue []string `json:"notify_to_users_queue"`
	NotifySchedule     string   `json:"notify_schedule"`
	NotifyToTeam       string   `json:"notify_to_team_members"`
	NotifyToGroup      string   `json:"notify_to_group"`
	CustomWebhook      string   `json:"custom_webhook"`
	FromTime           string   `json:"from_time"`
	ToTime             string   `json:"to_time"`
	NumAlertsInWindow  int      `json:"num_alerts_in_window"`
	NumMinutesInWindow int      `json:"num_minutes_in_window"`
	Severity           string   `json:"severity"`
}

// internalEscalationStepTypes maps the internal API's step numbers to the
// public API's type names. Important variants of a step are reported by the
// internal API as the plain step with important set, so they are not listed.
var internalEscalationStepTypes = map[int]string{
	0:  "wait",
	2:  "notify_whole_channel",
	3:  "repeat_escalation",
	4:  "resolve",
	5:  "notify_user_group",
	6:  "notify_on_call_from_schedule",
	11: "notify_person_next_each_time",
	12: "notify_if_time_from_to",
	13: "notify_persons",
	15: "notify_if_num_alerts_in_window",
	16: "trigger_webhook",
	17: "notify_team_members",
	19: "declare_incident",
}

func (p *onCallEscalationPolicyInternal) toOnCallEscalationPolicy(position int) *OnCallEscalationPolicy {
	stepType, ok := internalEscalationStepTypes[p.Step]
	if !ok {
		stepType = "step_" + strconv.Itoa(p.Step)
	}
	seconds, _ := strconv.ParseFloat(p.WaitDelay, 64)
	return &OnCallEscalationPolicy{
		ID:                 p.ID,
		Position:           position,
		Type:               stepType,
		Important:          p.Important,
		DurationSeconds:    int(seconds),
		UserIDs:            p.NotifyToUsersQueue,
		ScheduleID:         p.NotifySchedule,
		TeamID:             p.NotifyToTeam,
		UserGroupID:        p.NotifyToGroup,
		WebhookID:          p.CustomWebhook,
		NotifyIfTimeFrom:   p.FromTime,
		NotifyIfTimeTo:     p.ToTime,
		NumAlertsInWindow:  p.NumAlertsInWindow,
		NumMinutesInWindow: p.NumMinutesInWindow,
		Severity:           p.Severity,
	}
}

func proxyListEscalationChains(ctx context.Context, args ListOnCallEscalationChainsParams) ([]*OnCallEscalationChain, error) {
	client, err := newOncallProxyClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("creating proxy client: %w", err)
	}

	if args.ChainID != "" {
		chain, err := fetchOne[onCallEscalationChainInternal](ctx, client, proxyEscalationChainsPath, args.ChainID)
		if err != nil {
			return nil, fmt.Errorf("getting escalation chain %s: %w", args.ChainID, err)
		}
		internal, err := fetchPaginated[onCallEscalationPolicyInternal](ctx, client,
			proxyEscalationPoliciesPath+"?"+url.Values{"escalation_chain": {chain.ID}}.Encode())
		if err != nil {
			return nil, fmt.Errorf("listing policies of escalation chain %s: %w", args.ChainID, err)
		}
		// The API lists a chain's policies in escalation order but does not
		// number them, so the position is the index in that list, counted
		// from 0 like the public API does.
		policies := make([]*OnCallEscalationPolicy, 0, len(internal))
		for i := range internal {
			policies = append(policies, internal[i].toOnCallEscalationPolicy(i))
		}
		return []*OnCallEscalationChain{{ID: chain.ID, Name: chain.Name, TeamID: teamID(chain.Team), Policies: policies}}, nil
	}

	internal, err := fetchSinglePage[onCallEscalationChainInternal](ctx, client, proxyListPath(proxyEscalationChainsPath, args.Page, args.Name))
	if err != nil {
		return nil, fmt.Errorf("listing escalation chains: %w", err)
	}
	result := make([]*OnCallEscalationChain, 0, len(internal))
	for _, chain := range internal {
		result = append(result, &OnCallEscalationChain{ID: chain.ID, Name: chain.Name, TeamID: teamID(chain.Team)})
	}
	return result, nil
}

var ListOnCallEscalationChains = mcpgrafana.MustTool(
	"list_oncall_escalation_chains",
	"List Grafana OnCall escalation chains, optionally filtered by name. Returns each chain's ID, name and team ID. If a chain ID is provided, returns only that chain with its ordered escalation policies (wait, notify users, notify schedule, notify team, trigger webhook, repeat and so on). Supports pagination.",
	listOnCallEscalationChains,
	mcpgrafana.WithTitleAnnotation("List OnCall escalation chains"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(onCallActions("escalation-chains:read")...),
)

// --- Integrations ---

type ListOnCallIntegrationsParams struct {
	IntegrationID string `json:"integrationId,omitempty" jsonschema:"description=The ID of the integration to get details for. If provided\\, returns only that integration with all its routes"`
	Name          string `json:"name,omitempty" jsonschema:"description=Filter integrations by name"`
	Page          int    `json:"page,omitempty" jsonschema:"description=The page number to return (1-based)"`
}

// OnCallIntegration is an integration. DefaultRouteEscalationChainID is set
// when listing; Routes when a single integration is requested.
type OnCallIntegration struct {
	ID                            string         `json:"id"`
	Name                          string         `json:"name"`
	Type                          string         `json:"type"`
	TeamID                        string         `json:"team_id,omitempty"`
	DefaultRouteEscalationChainID string         `json:"default_route_escalation_chain_id,omitempty"`
	Routes                        []*OnCallRoute `json:"routes,omitempty"`
}

// OnCallRoute decides which escalation chain handles an integration's alerts.
// Routes are tried in the order of Position, an index from 0, and the default
// route, which has no filtering term, comes last.
type OnCallRoute struct {
	ID                string `json:"id"`
	Position          int    `json:"position"`
	IsDefault         bool   `json:"is_default,omitempty"`
	FilteringTerm     string `json:"filtering_term,omitempty"`
	FilteringTermType string `json:"filtering_term_type,omitempty"`
	// FilteringLabels are the "key:value" labels a route of type labels
	// matches on. Only the IRM plugin proxy reports them.
	FilteringLabels     []string `json:"filtering_labels,omitempty"`
	EscalationChainID   string   `json:"escalation_chain_id,omitempty"`
	EscalationChainName string   `json:"escalation_chain_name,omitempty"`
}

func listOnCallIntegrations(ctx context.Context, args ListOnCallIntegrationsParams) ([]*OnCallIntegration, error) {
	if useOncallProxy(ctx) {
		return proxyListIntegrations(ctx, args)
	}
	return amixrListIntegrations(ctx, args)
}

// setRouteChainNames fills in the chain name of each route from names.
func setRouteChainNames(routes []*OnCallRoute, names map[string]string) {
	for _, r := range routes {
		r.EscalationChainName = names[r.EscalationChainID]
	}
}

// routeChainIDs returns the distinct escalation chain IDs the routes use.
func routeChainIDs(routes []*OnCallRoute) []string {
	var ids []string
	for _, r := range routes {
		if r.EscalationChainID != "" && !slices.Contains(ids, r.EscalationChainID) {
			ids = append(ids, r.EscalationChainID)
		}
	}
	return ids
}

func amixrListIntegrations(ctx context.Context, args ListOnCallIntegrationsParams) ([]*OnCallIntegration, error) {
	client, err := oncallClientFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting OnCall client: %w", err)
	}

	integrationService := aapi.NewIntegrationService(client)

	if args.IntegrationID != "" {
		integration, _, err := integrationService.GetIntegration(args.IntegrationID, &aapi.GetIntegrationOptions{})
		if err != nil {
			return nil, fmt.Errorf("getting OnCall integration %s: %w", args.IntegrationID, err)
		}
		routes, err := amixrListIntegrationRoutes(client, integration.ID)
		if err != nil {
			return nil, err
		}
		// Chain names are a convenience: the IDs are enough if a name lookup fails.
		chainService := aapi.NewEscalationChainService(client)
		names := map[string]string{}
		for _, id := range routeChainIDs(routes) {
			if chain, _, err := chainService.GetEscalationChain(id, &aapi.GetEscalationChainOptions{}); err == nil {
				names[id] = chain.Name
			}
		}
		setRouteChainNames(routes, names)
		return []*OnCallIntegration{{
			ID:     integration.ID,
			Name:   integration.Name,
			Type:   integration.Type,
			TeamID: integration.TeamId,
			Routes: routes,
		}}, nil
	}

	listOptions := &aapi.ListIntegrationOptions{Name: args.Name}
	if args.Page > 0 {
		listOptions.Page = args.Page
	}
	response, _, err := integrationService.ListIntegrations(listOptions)
	if err != nil {
		return nil, fmt.Errorf("listing OnCall integrations: %w", err)
	}

	result := make([]*OnCallIntegration, 0, len(response.Integrations))
	for _, integration := range response.Integrations {
		summary := &OnCallIntegration{
			ID:     integration.ID,
			Name:   integration.Name,
			Type:   integration.Type,
			TeamID: integration.TeamId,
		}
		if integration.DefaultRoute != nil {
			summary.DefaultRouteEscalationChainID = derefStrOr(integration.DefaultRoute.EscalationChainId, "")
		}
		result = append(result, summary)
	}
	return result, nil
}

// amixrListIntegrationRoutes returns every route of an integration, in order.
func amixrListIntegrationRoutes(client *aapi.Client, integrationID string) ([]*OnCallRoute, error) {
	routeService := aapi.NewRouteService(client)
	var routes []*OnCallRoute
	for page := 1; ; page++ {
		response, _, err := routeService.ListRoutes(&aapi.ListRouteOptions{
			ListOptions:   aapi.ListOptions{Page: page},
			IntegrationId: integrationID,
		})
		if err != nil {
			return nil, fmt.Errorf("listing routes of OnCall integration %s: %w", integrationID, err)
		}
		for _, r := range response.Routes {
			routes = append(routes, &OnCallRoute{
				ID:                r.ID,
				Position:          r.Position,
				IsDefault:         r.IsTheLastRoute,
				FilteringTerm:     r.RoutingRegex,
				FilteringTermType: r.RoutingType,
				EscalationChainID: r.EscalationChainId,
			})
		}
		if response.Next == nil || *response.Next == "" {
			break
		}
	}
	sort.SliceStable(routes, func(i, j int) bool { return routes[i].Position < routes[j].Position })
	for i, r := range routes {
		r.Position = i
	}
	return routes, nil
}

// onCallIntegrationInternal is the internal API response for an integration,
// reduced to the fields we return. The rest, including integration_url and
// inbound_email, is deliberately not decoded.
type onCallIntegrationInternal struct {
	ID          string `json:"id"`
	VerbalName  string `json:"verbal_name"`
	Integration string `json:"integration"`
	Team        any    `json:"team"`
}

// onCallRouteInternal is the internal API response for a route.
type onCallRouteInternal struct {
	ID                  string `json:"id"`
	AlertReceiveChannel string `json:"alert_receive_channel"`
	EscalationChain     string `json:"escalation_chain"`
	FilteringTerm       string `json:"filtering_term"`
	FilteringTermType   int    `json:"filtering_term_type"`
	FilteringLabels     []struct {
		Key   struct{ Name string } `json:"key"`
		Value struct{ Name string } `json:"value"`
	} `json:"filtering_labels"`
	IsDefault bool `json:"is_default"`
}

var internalFilteringTermTypes = map[int]string{0: "regex", 1: "jinja2", 2: "labels"}

func (r *onCallRouteInternal) toOnCallRoute(position int) *OnCallRoute {
	route := &OnCallRoute{
		ID:                r.ID,
		Position:          position,
		IsDefault:         r.IsDefault,
		FilteringTerm:     r.FilteringTerm,
		FilteringTermType: internalFilteringTermTypes[r.FilteringTermType],
		EscalationChainID: r.EscalationChain,
	}
	for _, l := range r.FilteringLabels {
		route.FilteringLabels = append(route.FilteringLabels, l.Key.Name+":"+l.Value.Name)
	}
	return route
}

// proxyListRoutes returns the routes of the given integrations. The API does
// not number them, so positions follow the list order (counted from 0, like
// the public API), with the default route last because it is only used when
// no other route matches.
func proxyListRoutes(ctx context.Context, client *oncallProxyClient, integrationIDs ...string) ([]onCallRouteInternal, error) {
	params := url.Values{}
	for _, id := range integrationIDs {
		params.Add("alert_receive_channel", id)
	}
	routes, err := fetchPaginated[onCallRouteInternal](ctx, client, proxyRoutesPath+"?"+params.Encode())
	if err != nil {
		return nil, fmt.Errorf("listing routes: %w", err)
	}
	sort.SliceStable(routes, func(i, j int) bool { return !routes[i].IsDefault && routes[j].IsDefault })
	return routes, nil
}

func proxyListIntegrations(ctx context.Context, args ListOnCallIntegrationsParams) ([]*OnCallIntegration, error) {
	client, err := newOncallProxyClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("creating proxy client: %w", err)
	}

	if args.IntegrationID != "" {
		integration, err := fetchOne[onCallIntegrationInternal](ctx, client, proxyIntegrationsPath, args.IntegrationID)
		if err != nil {
			return nil, fmt.Errorf("getting integration %s: %w", args.IntegrationID, err)
		}
		internal, err := proxyListRoutes(ctx, client, integration.ID)
		if err != nil {
			return nil, fmt.Errorf("integration %s: %w", args.IntegrationID, err)
		}
		routes := make([]*OnCallRoute, 0, len(internal))
		for i := range internal {
			routes = append(routes, internal[i].toOnCallRoute(i))
		}
		// Chain names are a convenience: the IDs are enough if a name lookup fails.
		names := map[string]string{}
		for _, id := range routeChainIDs(routes) {
			if chain, err := fetchOne[onCallEscalationChainInternal](ctx, client, proxyEscalationChainsPath, id); err == nil {
				names[id] = chain.Name
			}
		}
		setRouteChainNames(routes, names)
		return []*OnCallIntegration{{
			ID:     integration.ID,
			Name:   integration.VerbalName,
			Type:   integration.Integration,
			TeamID: teamID(integration.Team),
			Routes: routes,
		}}, nil
	}

	internal, err := fetchSinglePage[onCallIntegrationInternal](ctx, client, proxyListPath(proxyIntegrationsPath, args.Page, args.Name))
	if err != nil {
		return nil, fmt.Errorf("listing integrations: %w", err)
	}
	result := make([]*OnCallIntegration, 0, len(internal))
	if len(internal) == 0 {
		return result, nil
	}

	// The list only names the default route, so one more request finds its chain.
	ids := make([]string, 0, len(internal))
	for _, integration := range internal {
		ids = append(ids, integration.ID)
	}
	routes, err := proxyListRoutes(ctx, client, ids...)
	if err != nil {
		return nil, err
	}
	defaultChains := map[string]string{}
	for _, r := range routes {
		if r.IsDefault {
			defaultChains[r.AlertReceiveChannel] = r.EscalationChain
		}
	}
	for _, integration := range internal {
		result = append(result, &OnCallIntegration{
			ID:                            integration.ID,
			Name:                          integration.VerbalName,
			Type:                          integration.Integration,
			TeamID:                        teamID(integration.Team),
			DefaultRouteEscalationChainID: defaultChains[integration.ID],
		})
	}
	return result, nil
}

var ListOnCallIntegrations = mcpgrafana.MustTool(
	"list_oncall_integrations",
	"List Grafana OnCall integrations, optionally filtered by name. Returns each integration's ID, name, type, team ID and the escalation chain ID of its default route. If an integration ID is provided, returns only that integration with all its routes in the order they are tried: the filtering term and its type, and the ID and name of the escalation chain each route sends alerts to. Supports pagination.",
	listOnCallIntegrations,
	mcpgrafana.WithTitleAnnotation("List OnCall integrations"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(onCallActions("integrations:read", "escalation-chains:read")...),
)

// --- Outgoing webhooks ---

type ListOnCallOutgoingWebhooksParams struct {
	Name string `json:"name,omitempty" jsonschema:"description=Filter outgoing webhooks by name"`
	Page int    `json:"page,omitempty" jsonschema:"description=The page number to return (1-based)"`
}

// OnCallOutgoingWebhook is an outgoing webhook, without its target URL,
// headers, body or credentials. IntegrationIDs and ScheduleIDs list what the
// webhook is limited to, if anything. Only the public OnCall API reports
// schedules.
type OnCallOutgoingWebhook struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	TeamID         string   `json:"team_id,omitempty"`
	TriggerType    string   `json:"trigger_type"`
	Enabled        bool     `json:"enabled"`
	IntegrationIDs []string `json:"integration_ids,omitempty"`
	ScheduleIDs    []string `json:"schedule_ids,omitempty"`
}

func listOnCallOutgoingWebhooks(ctx context.Context, args ListOnCallOutgoingWebhooksParams) ([]*OnCallOutgoingWebhook, error) {
	if useOncallProxy(ctx) {
		return proxyListOutgoingWebhooks(ctx, args)
	}
	return amixrListOutgoingWebhooks(ctx, args)
}

func amixrListOutgoingWebhooks(ctx context.Context, args ListOnCallOutgoingWebhooksParams) ([]*OnCallOutgoingWebhook, error) {
	client, err := oncallClientFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting OnCall client: %w", err)
	}

	listOptions := &aapi.ListWebhookOptions{Name: args.Name}
	if args.Page > 0 {
		listOptions.Page = args.Page
	}
	response, _, err := aapi.NewWebhookService(client).ListWebhooks(listOptions)
	if err != nil {
		return nil, fmt.Errorf("listing OnCall outgoing webhooks: %w", err)
	}

	result := make([]*OnCallOutgoingWebhook, 0, len(response.Webhooks))
	for _, w := range response.Webhooks {
		result = append(result, &OnCallOutgoingWebhook{
			ID:             w.ID,
			Name:           w.Name,
			TeamID:         w.Team,
			TriggerType:    w.TriggerType,
			Enabled:        w.IsWebhookEnabled,
			IntegrationIDs: derefStrSlice(w.IntegrationFilter),
			ScheduleIDs:    derefStrSlice(w.ScheduleFilter),
		})
	}
	return result, nil
}

// onCallWebhookInternal is the internal API response for a webhook, reduced
// to the fields we return. The rest, including url, headers, data and the
// credentials, is deliberately not decoded.
type onCallWebhookInternal struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Team             any      `json:"team"`
	TriggerType      string   `json:"trigger_type"`
	TriggerTypeName  string   `json:"trigger_type_name"`
	IsWebhookEnabled bool     `json:"is_webhook_enabled"`
	IntegrationIDs   []string `json:"integration_filter"`
}

// internalWebhookTriggerTypes maps the internal API's trigger type numbers to
// the names the public API uses.
var internalWebhookTriggerTypes = []string{
	"escalation", "alert group created", "acknowledge", "resolve", "silence",
	"unsilence", "unresolve", "unacknowledge", "status change", "personal notification",
}

func proxyListOutgoingWebhooks(ctx context.Context, args ListOnCallOutgoingWebhooksParams) ([]*OnCallOutgoingWebhook, error) {
	client, err := newOncallProxyClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("creating proxy client: %w", err)
	}

	internal, err := fetchSinglePage[onCallWebhookInternal](ctx, client, proxyListPath(proxyWebhooksPath, args.Page, args.Name))
	if err != nil {
		return nil, fmt.Errorf("listing outgoing webhooks: %w", err)
	}

	result := make([]*OnCallOutgoingWebhook, 0, len(internal))
	for _, w := range internal {
		triggerType := w.TriggerTypeName
		if n, err := strconv.Atoi(w.TriggerType); err == nil && n >= 0 && n < len(internalWebhookTriggerTypes) {
			triggerType = internalWebhookTriggerTypes[n]
		}
		if triggerType == "" {
			triggerType = w.TriggerType
		}
		result = append(result, &OnCallOutgoingWebhook{
			ID:             w.ID,
			Name:           w.Name,
			TeamID:         teamID(w.Team),
			TriggerType:    triggerType,
			Enabled:        w.IsWebhookEnabled,
			IntegrationIDs: w.IntegrationIDs,
		})
	}
	return result, nil
}

var ListOnCallOutgoingWebhooks = mcpgrafana.MustTool(
	"list_oncall_outgoing_webhooks",
	"List Grafana OnCall outgoing webhooks, optionally filtered by name. Returns each webhook's ID, name, team ID, trigger type, whether it is enabled, and the IDs of the integrations and schedules it is limited to, if any. Target URLs, headers and credentials are never returned. Supports pagination.",
	listOnCallOutgoingWebhooks,
	mcpgrafana.WithTitleAnnotation("List OnCall outgoing webhooks"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(onCallActions("outgoing-webhooks:read")...),
)
