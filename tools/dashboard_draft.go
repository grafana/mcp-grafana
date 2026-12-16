package tools

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/grafana/grafana-openapi-client-go/client/dashboards"
	"github.com/grafana/grafana-openapi-client-go/models"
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

// isDraft reports whether a Kubernetes dashboard object carries the draft label.
func isDraft(obj map[string]interface{}) bool {
	labels := safeObject(safeObject(obj, "metadata"), "labels")
	return labels[labelKeyLifecycle] == labelLifecycleDraft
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

// annoKeyGrantPermissions asks Grafana to give a new dashboard its default
// permissions. The legacy save sets it for dashboards created at the root;
// nested dashboards inherit their folder's.
const annoKeyGrantPermissions = "grafana.app/grant-permissions"

// newDashboardMetadata names a dashboard to create. With no uid, Grafana
// generates a name from a short prefix, as its frontend does.
func newDashboardMetadata(ns, uid string) map[string]interface{} {
	metadata := map[string]interface{}{"namespace": ns}
	if uid != "" {
		metadata["name"] = uid
	} else {
		metadata["generateName"] = "d"
	}
	return metadata
}

// grantDefaultPermissions asks Grafana to give a dashboard created at the root
// its default permissions. Without it, the Editor that creates the dashboard
// can't open it.
func grantDefaultPermissions(obj map[string]interface{}, folderUID string) {
	if folderUID == "" {
		setDashboardAnnotation(obj, annoKeyGrantPermissions, "default")
	}
}

// v1FieldValidation is how strictly Grafana checks a v1 body written through
// the Kubernetes API. Its default, Strict, refuses bodies the legacy save takes
// (an older schemaVersion, say), so v1 writes ask for Ignore, as the legacy save
// and Grafana's own editor do.
var v1FieldValidation = mcpgrafana.WithFieldValidation("Ignore")

// saveV1FullJSON saves a classic v1 full-JSON body. stored is the dashboard
// its uid names, from rejectV1BodyOverV2Stored, or nil. With no folderUid, a
// stored dashboard keeps its folder, as with patches. It uses the legacy save
// unless that would make a published dashboard where there should be a draft:
//   - a stored draft is replaced through the Kubernetes API, keeping its labels.
//   - a new dashboard, while draft mode is on, is created there as a draft.
//   - a body with an id and no uid, while draft mode is on, is refused: the
//     Kubernetes API can't find a dashboard by id, so its labels can't be kept.
func saveV1FullJSON(ctx context.Context, args UpdateDashboardParams, stored *dashboardResult) (*models.PostDashboardOKBody, error) {
	uid, _ := args.Dashboard["uid"].(string)
	id, _ := args.Dashboard["id"].(float64)
	if args.FolderUID == "" && uid != "" {
		folderUID, err := storedFolderUID(ctx, uid, stored)
		if err != nil {
			return nil, err
		}
		args.FolderUID = folderUID
	}
	switch {
	case stored != nil:
		if stored.Object != nil && isDraft(stored.Object) {
			return replaceV1Draft(ctx, uid, stored, args)
		}
	case uid == "" && id != 0:
		if draftModeEnabled(ctx) {
			return nil, fmt.Errorf("this org has draft mode on, and a body with an id but no uid can't be saved without publishing the dashboard if it is a draft. Set the dashboard's uid in the body, or use patches (uid + operations)")
		}
	default:
		if draftModeEnabled(ctx) {
			return createV1Draft(ctx, uid, args)
		}
	}
	return updateDashboardWithFullJSON(ctx, args)
}

// storedFolderUID returns the folder of the dashboard uid names, or "" for a
// new dashboard. Without stored, it asks the legacy API, so a Grafana without
// the Kubernetes dashboard API keeps the folder too.
func storedFolderUID(ctx context.Context, uid string, stored *dashboardResult) (string, error) {
	if stored == nil {
		var err error
		stored, err = fetchDashboardLegacy(ctx, uid)
		var notFound *dashboards.GetDashboardByUIDNotFound
		if errors.As(err, &notFound) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("check existing dashboard %s: %w", uid, err)
		}
	}
	if stored.Meta == nil {
		return "", nil
	}
	return stored.Meta.FolderUID, nil
}

// createV1Draft creates a v1 dashboard as a draft through the Kubernetes API.
// With no uid, Grafana picks the name, as the legacy save picks a uid.
func createV1Draft(ctx context.Context, uid string, args UpdateDashboardParams) (*models.PostDashboardOKBody, error) {
	k8s := mcpgrafana.KubernetesClientFromContext(ctx)
	if k8s == nil {
		return nil, fmt.Errorf("a Kubernetes-capable Grafana is required to create a draft dashboard, but no k8s client is available")
	}
	ns, err := mcpgrafana.GrafanaNamespace(ctx)
	if err != nil {
		return nil, err
	}
	spec := maps.Clone(args.Dashboard)
	delete(spec, "id") // a new dashboard must not carry another's id
	metadata := newDashboardMetadata(ns, uid)
	obj := map[string]interface{}{
		"apiVersion": dashboardAPIGroup + "/" + dashboardReadVersion,
		"kind":       "Dashboard",
		"metadata":   metadata,
		"spec":       spec,
	}
	applyV2WriteMetadata(obj, args)
	grantDefaultPermissions(obj, args.FolderUID)
	setDraftLabel(obj)
	created, err := k8s.Create(ctx, dashboardDescriptor(dashboardReadVersion), ns, obj, v1FieldValidation)
	if err != nil {
		return nil, fmt.Errorf("create draft dashboard %q via k8s api: %w", uid, err)
	}
	return postDashboardOKBodyFromK8s(created, k8sNestedString(created, "metadata", "name")), nil
}

// replaceV1Draft replaces a stored v1 draft with a full-JSON body, as the
// legacy save would: without overwrite, the body's version must be the stored
// one.
func replaceV1Draft(ctx context.Context, uid string, stored *dashboardResult, args UpdateDashboardParams) (*models.PostDashboardOKBody, error) {
	if !args.Overwrite {
		version, ok := jsonInt64(args.Dashboard["version"])
		if !ok || stored.Meta == nil || version != stored.Meta.Version {
			return nil, fmt.Errorf("%s", errMsgVersionConflict)
		}
	}
	spec := maps.Clone(args.Dashboard)
	spec["uid"] = uid
	return updateV1ViaK8s(ctx, uid, stored.Object, UpdateDashboardParams{
		Dashboard: spec,
		FolderUID: args.FolderUID,
		Message:   args.Message,
	})
}

// updateV1ViaK8s writes a v1 dashboard back through the Kubernetes API. obj is
// its stored object, so the write keeps its labels and annotations and carries
// its resourceVersion. args.Dashboard, when set, replaces the spec; folderUid
// moves the dashboard and message notes the version.
func updateV1ViaK8s(ctx context.Context, uid string, obj map[string]interface{}, args UpdateDashboardParams) (*models.PostDashboardOKBody, error) {
	// The legacy save refuses a provisioned dashboard and the Kubernetes API
	// doesn't, so refuse it here the same way.
	if dashboardMetaFromK8s(safeObject(obj, "metadata")).Provisioned {
		return nil, fmt.Errorf("unable to save dashboard %q: Cannot save provisioned dashboard", uid)
	}
	k8s := mcpgrafana.KubernetesClientFromContext(ctx)
	if k8s == nil {
		return nil, fmt.Errorf("a Kubernetes-capable Grafana is required to update a draft dashboard, but no k8s client is available")
	}
	ns, err := mcpgrafana.GrafanaNamespace(ctx)
	if err != nil {
		return nil, err
	}
	if args.Dashboard != nil {
		obj["spec"] = args.Dashboard
	}
	// A message read back with the stored object belongs to an earlier version.
	if annotations, ok := safeObject(obj, "metadata")["annotations"].(map[string]interface{}); ok {
		delete(annotations, annoKeyMessage)
	}
	applyV2WriteMetadata(obj, args)
	updated, err := k8s.Update(ctx, dashboardDescriptor(dashboardReadVersion), ns, uid, obj, v1FieldValidation)
	if err != nil {
		return nil, fmt.Errorf("update draft dashboard %q via k8s api: %w", uid, err)
	}
	return postDashboardOKBodyFromK8s(updated, uid), nil
}

// jsonInt64 reads a whole number decoded from JSON, or set by a caller in Go.
func jsonInt64(v interface{}) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), n == float64(int64(n))
	case int:
		return int64(n), true
	case int64:
		return n, true
	}
	return 0, false
}
