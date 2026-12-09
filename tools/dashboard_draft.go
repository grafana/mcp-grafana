package tools

import (
	"context"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// Draft dashboards are a Grafana Enterprise feature, behind the
// grafana.draftDashboards feature toggle. A draft is a dashboard with the
// label grafana.app/lifecycle=draft; a dashboard without it is published.
// The client that creates a dashboard adds the label, and Grafana never does.
// An update keeps the label only if the client sends it back, and the legacy
// save endpoint (POST /api/dashboards/db) never does, so it publishes a draft.
const (
	labelKeyLifecycle   = "grafana.app/lifecycle"
	labelLifecycleDraft = "draft"
)

// lifecycleSettingsDescriptor names the org's draft mode setting, served by
// Grafana Enterprise as the "default" object of this resource.
var lifecycleSettingsDescriptor = mcpgrafana.ResourceDescriptor{
	Group:    "dashboardlifecycle.grafana.app",
	Version:  "v0alpha1",
	Resource: "lifecyclesettings",
}

// draftModeEnabled reports whether the org has draft mode on, so new
// dashboards must start as drafts. It reads the setting on every call: an org
// admin can switch it at any time, and the Kubernetes client can live for
// hours. A 404 (OSS, or a Grafana without the feature) or any other error
// means off, as it does for Grafana's own dashboard editor.
func draftModeEnabled(ctx context.Context) bool {
	k8s := mcpgrafana.KubernetesClientFromContext(ctx)
	if k8s == nil {
		return false
	}
	ns, err := mcpgrafana.GrafanaNamespace(ctx)
	if err != nil {
		return false
	}
	obj, err := k8s.Get(ctx, lifecycleSettingsDescriptor, ns, "default")
	if err != nil {
		if !isK8sNotFound(err) {
			mcpgrafana.LoggerFromContext(ctx).WarnContext(ctx,
				"cannot read the draft mode setting, so new dashboards are published", "error", err)
		}
		return false
	}
	on, _ := safeObject(obj, "spec")["draftMode"].(bool)
	return on
}

// setDraftLabel adds the draft label to a Kubernetes dashboard object's
// metadata, creating the metadata and labels maps if needed.
func setDraftLabel(obj map[string]interface{}) {
	metadata, ok := obj["metadata"].(map[string]interface{})
	if !ok {
		metadata = map[string]interface{}{}
		obj["metadata"] = metadata
	}
	labels, ok := metadata["labels"].(map[string]interface{})
	if !ok {
		labels = map[string]interface{}{}
		metadata["labels"] = labels
	}
	labels[labelKeyLifecycle] = labelLifecycleDraft
}
