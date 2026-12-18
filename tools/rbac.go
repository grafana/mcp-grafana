package tools

// Shared RBAC action groups for mcpgrafana.RequiresPermissions. Spread one
// into the option, and add a second RequiresPermissions call for any extras:
//
//	mcpgrafana.RequiresPermissions(datasourceQuery...),

var (
	// datasourceQuery covers tools that query a datasource through Grafana.
	datasourceQuery = []string{"datasources:read", "datasources:query"}

	// fetchDashboard reads through dashboard.grafana.app when Grafana serves
	// it, and the legacy API otherwise.
	dashboardRead = []string{"dashboards:read", "dashboard.grafana.app/dashboards:get"}

	// libraryPanelRead covers resolving a library panel's model through
	// /api/library-elements/{uid}.
	libraryPanelRead = []string{"library.panels:read"}

	resourcePermissionsRead = []string{
		"dashboards.permissions:read",
		"datasources.permissions:read",
		"folders.permissions:read",
		"serviceaccounts.permissions:read",
		"teams.permissions:read",
		"users.permissions:read",
	}

	// IRM has no incident RBAC actions: past plugin access, incidents are
	// authorized by basic role.
	incidentAccess = []string{"plugins.app:access"}

	agento11yRead = []string{
		"plugins.app:access",
		"grafana-agento11y-app.conversations:read",
		"grafana-agento11y-app.data:read",
	}
	agento11yWrite = append(append([]string{}, agento11yRead...), "grafana-agento11y-app.eval:write")

	dbo11yRead = append([]string{"plugins.app:access"}, datasourceQuery...)
)

// onCallActions lists the RBAC actions an OnCall tool needs, given
// "resource:verb" pairs such as "schedules:read". OnCall is the IRM plugin
// (grafana-irm-app) on Grafana Cloud and the legacy grafana-oncall-app plugin
// on self-hosted Grafana. Both name their actions the same way and a caller
// holds those of whichever is installed, so each pair is declared for both.
func onCallActions(resourceVerbs ...string) []string {
	actions := []string{"plugins.app:access"}
	for _, rv := range resourceVerbs {
		actions = append(actions, "grafana-irm-app."+rv, "grafana-oncall-app."+rv)
	}
	return actions
}
