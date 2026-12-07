package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/scanner"

	"github.com/PaesslerAG/gval"
	"github.com/PaesslerAG/jsonpath"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/strfmt"

	"github.com/grafana/grafana-openapi-client-go/client/dashboards"
	"github.com/grafana/grafana-openapi-client-go/models"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// dashboardAPIGroup is the Kubernetes-style API group serving dashboards.
const dashboardAPIGroup = "dashboard.grafana.app"

// dashboardReadVersion is the API version used both to gate the k8s path and to
// perform the initial (classic-schema) fetch. v1beta1 is served from Grafana 12
// onward — which is exactly where dashboard schema v2 can exist — so its
// presence is the signal that the native v2 path is worthwhile. On older
// Grafana (no v1beta1) there are no v2 dashboards, so the legacy API is lossless
// and we use it instead.
const dashboardReadVersion = "v1beta1"

type GetDashboardByUIDParams struct {
	UID     string `json:"uid" jsonschema:"required,description=The UID of the dashboard"`
	Version *int64 `json:"version,omitempty" jsonschema:"minimum=1,description=Optional saved version. Omit for the current dashboard"`
}

// dashboardResult is the internal representation of a fetched dashboard. The
// Spec is the dashboard body in its native stored schema — classic v1 JSON
// (panels[]/templating.list) or the v2 spec (elements/layout/variables) —
// never a lossy down-conversion.
type dashboardResult struct {
	// Spec is the dashboard body (the k8s `spec`, or the legacy `dashboard` JSON).
	Spec map[string]interface{}
	// APIVersion is the stored schema version (e.g. "v1beta1", "v2beta1"). Empty
	// when fetched via the legacy API.
	APIVersion string
	// IsV2 is true when the dashboard is stored in the v2 schema.
	IsV2 bool
	// Meta carries dashboard metadata (folder UID, etc.).
	Meta *models.DashboardMeta
	// Object is the full Kubernetes object (metadata, resourceVersion, status)
	// when fetched via the k8s API; nil on the legacy path. Needed for writes.
	Object map[string]interface{}
}

// DashboardResponse is the get_dashboard_by_uid tool output. It preserves the
// legacy `dashboard`/`meta` fields and adds `apiVersion`/`isV2` so the agent
// knows which schema (v1 classic vs v2 elements/layout) it received.
type DashboardResponse struct {
	Dashboard  interface{}           `json:"dashboard"`
	Meta       *models.DashboardMeta `json:"meta,omitempty"`
	APIVersion string                `json:"apiVersion,omitempty"`
	IsV2       bool                  `json:"isV2"`
}

func getDashboardByUID(ctx context.Context, args GetDashboardByUIDParams) (*DashboardResponse, error) {
	if args.Version != nil {
		// Honor the advertised minimum=1 bound instead of forwarding
		// a 0/negative version that Grafana would reject with an opaque error.
		if *args.Version < 1 {
			return nil, fmt.Errorf("version must be a positive integer (dashboard versions start at 1); omit version to fetch the current dashboard")
		}
		return fetchDashboardVersion(ctx, args.UID, *args.Version)
	}
	res, err := fetchDashboard(ctx, args.UID, false)
	if err != nil {
		return nil, err
	}
	return &DashboardResponse{
		Dashboard:  res.Spec,
		Meta:       res.Meta,
		APIVersion: res.APIVersion,
		IsV2:       res.IsV2,
	}, nil
}

// fetchDashboard retrieves a dashboard in its native stored schema. It uses the
// Kubernetes-style dashboard.grafana.app API (which can return native v2) when
// that API serves v1beta1 — the marker for a Grafana new enough to store v2
// dashboards — and otherwise falls back to the legacy REST API (which is
// lossless on older Grafana, where no v2 dashboards exist). The capability is
// discovered once per client (connection) and cached.
//
// It fails closed on an inconclusive capability check: if discovery errors
// (rather than definitively reporting the group/version absent), we do NOT fall
// back to the legacy API, because doing so on a v2-capable Grafana would read —
// and, for update_dashboard, write — a lossy v1 conversion that corrupts the
// stored v2 dashboard. Only a definitive "v1beta1 not served" routes to legacy.
// forWrite is passed through to fetchDashboardViaK8s.
func fetchDashboard(ctx context.Context, uid string, forWrite bool) (*dashboardResult, error) {
	if k8s := mcpgrafana.KubernetesClientFromContext(ctx); k8s != nil {
		versions, err := k8s.GroupVersions(ctx, dashboardAPIGroup)
		if err != nil {
			return nil, fmt.Errorf("determine %s capability: %w", dashboardAPIGroup, err)
		}
		if slices.Contains(versions, dashboardReadVersion) {
			return fetchDashboardViaK8s(ctx, k8s, uid, forWrite)
		}
	}
	return fetchDashboardLegacy(ctx, uid)
}

// fetchDashboardViaK8s fetches a dashboard through the dashboard.grafana.app API.
// It requests v1beta1 first, then re-fetches at the stored version when the
// dashboard is actually stored as v2. Because storedVersion can be stale (a
// dashboard created as v1 and later saved as v2 keeps reporting "v1"), a
// non-v2 storedVersion is double-checked against the v2 representation. If that
// check fails, reads (forWrite=false) fall back to the v1 result, while writes
// get an error, since a v1 save of a dashboard that is really v2 is lossy.
// Callers only reach this after confirming v1beta1 is served, so a 404 here is a
// genuine "dashboard not found".
func fetchDashboardViaK8s(ctx context.Context, k8s *mcpgrafana.KubernetesClient, uid string, forWrite bool) (*dashboardResult, error) {
	ns, err := mcpgrafana.GrafanaNamespace(ctx)
	if err != nil {
		return nil, err
	}

	obj, err := k8s.Get(ctx, dashboardDescriptor(dashboardReadVersion), ns, uid)
	if err != nil {
		return nil, fmt.Errorf("get dashboard %q via k8s api: %w", uid, err)
	}

	// If the dashboard is stored as v2, the v1beta1 response is a lossy
	// down-conversion (status.conversion.storedVersion is set even when the
	// conversion did not error); re-fetch at the stored version to get the
	// native object.
	if storedVersion := k8sNestedString(obj, "status", "conversion", "storedVersion"); strings.HasPrefix(storedVersion, "v2") {
		nativeObj, err := k8s.Get(ctx, dashboardDescriptor(storedVersion), ns, uid)
		if err != nil {
			return nil, fmt.Errorf("get native %s dashboard via k8s api %s: %w", storedVersion, uid, err)
		}
		obj = nativeObj
	} else if v2Obj, err := fetchV2IfV1Lossy(ctx, k8s, ns, uid); err != nil {
		if forWrite {
			// %v, not %w: a wrapped 404 from the v2 read must not look like
			// "dashboard not found" to callers that would then create it.
			return nil, fmt.Errorf("cannot confirm dashboard %q is not stored as v2, refusing a possibly lossy write: %v", uid, err)
		}
	} else if v2Obj != nil {
		obj = v2Obj
	}

	return dashboardResultFromK8s(obj)
}

// fetchV2IfV1Lossy reads the dashboard at the preferred served v2 version and
// returns it when its layout holds content the v1 schema cannot represent, i.e.
// the dashboard is really v2 despite its storedVersion. It returns nil when no
// v2 version is served or the v2 view is one a v1 dashboard up-converts to:
// a v1-convertible layout and no preferences beyond the default GridLayout one
// the v1→v2 conversion sets, since the v2→v1 conversion drops preferences.
func fetchV2IfV1Lossy(ctx context.Context, k8s *mcpgrafana.KubernetesClient, ns, uid string) (map[string]interface{}, error) {
	versions, err := k8s.GroupVersions(ctx, dashboardAPIGroup)
	if err != nil {
		return nil, fmt.Errorf("determine %s capability: %w", dashboardAPIGroup, err)
	}
	version := preferredV2Version(versions)
	if version == "" {
		return nil, nil
	}
	obj, err := k8s.Get(ctx, dashboardDescriptor(version), ns, uid)
	if err != nil {
		return nil, fmt.Errorf("get %s dashboard via k8s api %s: %w", version, uid, err)
	}
	spec, _ := obj["spec"].(map[string]interface{})
	if isV1ConvertibleLayout(spec["layout"]) && isDefaultPreferences(safeObject(spec, "preferences")) {
		return nil, nil
	}
	return obj, nil
}

// isDefaultPreferences reports whether v2 preferences are empty or hold only
// the empty GridLayout the v1→v2 conversion sets as the default layout.
func isDefaultPreferences(prefs map[string]interface{}) bool {
	for k := range prefs {
		if k != "layout" {
			return false
		}
	}
	layout := safeObject(prefs, "layout")
	return layout == nil || safeString(layout, "kind") == "GridLayout" && len(safeArray(safeObject(layout, "spec"), "items")) == 0
}

// isV1ConvertibleLayout reports whether a v2 layout has a shape the v1→v2
// conversion produces: a GridLayout, or a RowsLayout of rows that
// isV1ConvertibleRow accepts, with no conditional rendering anywhere. Anything
// else (auto grid, tabs, nested rows, layout kinds added later) would be lost by
// a v1 save.
// ponytail: shape heuristic for a stale storedVersion. grafana/grafana#135108
// stops persisting it, but affected dashboards keep the stale value until
// re-saved; drop this once Grafana also ignores the persisted value on read.
func isV1ConvertibleLayout(layout interface{}) bool {
	if layout == nil {
		return true
	}
	if hasConditionalRendering(layout) {
		return false
	}
	m, _ := layout.(map[string]interface{})
	switch safeString(m, "kind") {
	case "GridLayout":
		return true
	case "RowsLayout":
		for i, row := range safeArray(safeObject(m, "spec"), "rows") {
			if !isV1ConvertibleRow(i, row) {
				return false
			}
		}
		return true
	}
	return false
}

// isV1ConvertibleRow reports whether a RowsLayoutRow is one the v1→v2
// conversion emits: a GridLayout plus only title, collapse and repeat set, or
// the untitled, unrepeated hidden-header row it creates first for panels above
// the first v1 row. Other settings (fillScreen, row variables, a hidden header
// elsewhere) have no v1 equivalent.
func isV1ConvertibleRow(i int, row interface{}) bool {
	r, _ := row.(map[string]interface{})
	spec := safeObject(r, "spec")
	if safeString(r, "kind") != "RowsLayoutRow" || safeString(safeObject(spec, "layout"), "kind") != "GridLayout" {
		return false
	}
	for k, v := range spec {
		switch k {
		case "title", "collapse", "repeat", "layout", "hideHeader":
			continue
		}
		if arr, ok := v.([]interface{}); ok && len(arr) == 0 {
			continue
		}
		if v != nil && v != false {
			return false
		}
	}
	if hidden, _ := spec["hideHeader"].(bool); hidden {
		return i == 0 && safeString(spec, "title") == "" && spec["repeat"] == nil
	}
	return true
}

// hasConditionalRendering reports whether any node in a layout tree sets
// conditionalRendering, which v1 has no equivalent for.
func hasConditionalRendering(node interface{}) bool {
	switch n := node.(type) {
	case map[string]interface{}:
		for k, v := range n {
			if (k == "conditionalRendering" && v != nil) || hasConditionalRendering(v) {
				return true
			}
		}
	case []interface{}:
		for _, v := range n {
			if hasConditionalRendering(v) {
				return true
			}
		}
	}
	return false
}

// dashboardDescriptor builds a ResourceDescriptor for the dashboards resource at
// the given API version.
func dashboardDescriptor(version string) mcpgrafana.ResourceDescriptor {
	return mcpgrafana.ResourceDescriptor{
		Group:    dashboardAPIGroup,
		Version:  version,
		Resource: "dashboards",
	}
}

// dashboardResultFromK8s converts a Kubernetes dashboard object into a
// dashboardResult, extracting the native spec, version, and folder metadata.
func dashboardResultFromK8s(obj map[string]interface{}) (*dashboardResult, error) {
	spec, ok := obj["spec"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("k8s dashboard response missing or invalid 'spec'")
	}

	// Version: "dashboard.grafana.app/v2beta1" -> "v2beta1".
	version := ""
	if apiVersion, ok := obj["apiVersion"].(string); ok {
		if i := strings.LastIndex(apiVersion, "/"); i >= 0 {
			version = apiVersion[i+1:]
		} else {
			version = apiVersion
		}
	}

	metadata, _ := obj["metadata"].(map[string]interface{})
	if name := safeString(metadata, "name"); name != "" {
		// Classic (v1) dashboards expect the uid inside the body; the v2
		// spec carries identity in metadata, so only set it for v1 shapes.
		// The version goes in too, as Grafana's frontend does, because the
		// save endpoint only accepts an existing dashboard without overwrite
		// when the body carries its current version.
		if _, hasElements := spec["elements"]; !hasElements {
			spec["uid"] = name
			if generation, ok := metadata["generation"].(float64); ok {
				spec["version"] = generation
			}
		}
	}

	return &dashboardResult{
		Spec:       spec,
		APIVersion: version,
		IsV2:       strings.HasPrefix(version, "v2"),
		Meta:       dashboardMetaFromK8s(metadata),
		Object:     obj,
	}, nil
}

// dashboardMetaFromK8s fills the legacy meta fields from a dashboard.grafana.app
// object's metadata, the way Grafana's frontend does in
// public/app/features/dashboard/api/v1.ts, so a dashboard read through the k8s
// API reports the same folder, version, timestamps and provisioning as one read
// through /api/dashboards/uid. A field the object doesn't carry stays zero.
func dashboardMetaFromK8s(metadata map[string]interface{}) *models.DashboardMeta {
	annotations := safeObject(metadata, "annotations")
	meta := &models.DashboardMeta{
		FolderUID: safeString(annotations, "grafana.app/folder"),
	}
	if generation, ok := metadata["generation"].(float64); ok {
		meta.Version = int64(generation)
	}
	if created, ok := parseK8sTimestamp(safeString(metadata, "creationTimestamp")); ok {
		meta.Created = created
		// updatedTimestamp is only set once the dashboard has been saved again;
		// until then the legacy API reports the creation time.
		meta.Updated = created
	}
	if updated, ok := parseK8sTimestamp(safeString(annotations, "grafana.app/updatedTimestamp")); ok {
		meta.Updated = updated
	}
	if manager := safeString(annotations, "grafana.app/managedBy"); manager != "" {
		meta.Provisioned = manager != "repo" && safeString(annotations, "grafana.app/managerAllowsEdits") != "true"
	}
	return meta
}

// parseK8sTimestamp parses an RFC 3339 timestamp from k8s metadata. It reports
// false for an empty value, which strfmt.ParseDateTime would turn into the Unix
// epoch rather than an error.
func parseK8sTimestamp(value string) (strfmt.DateTime, bool) {
	if value == "" {
		return strfmt.DateTime{}, false
	}
	t, err := strfmt.ParseDateTime(value)
	return t, err == nil
}

// fetchDashboardLegacy fetches a dashboard via the legacy REST API. The result
// is always classic v1 JSON (the legacy endpoint down-converts v2 dashboards).
func fetchDashboardLegacy(ctx context.Context, uid string) (*dashboardResult, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)
	dashboard, err := c.Dashboards.GetDashboardByUIDWithParams(
		dashboards.NewGetDashboardByUIDParamsWithContext(ctx).WithUID(uid),
	)
	if err != nil {
		return nil, fmt.Errorf("get dashboard by uid %s: %w", uid, err)
	}
	spec, _ := dashboard.Payload.Dashboard.(map[string]interface{})
	return &dashboardResult{
		Spec: spec,
		Meta: dashboard.Payload.Meta,
	}, nil
}

// k8sNestedString walks a nested map[string]interface{} by keys and returns the
// string at the end, or "" if any step is missing or not the expected type.
func k8sNestedString(obj map[string]interface{}, keys ...string) string {
	current := obj
	for i, key := range keys {
		if i == len(keys)-1 {
			s, _ := current[key].(string)
			return s
		}
		next, ok := current[key].(map[string]interface{})
		if !ok {
			return ""
		}
		current = next
	}
	return ""
}

// PatchOperation represents a single patch operation
type PatchOperation struct {
	Op    string      `json:"op" jsonschema:"required,description=Operation type: 'replace' (change an existing value; errors if the target key does not exist)\\, 'add' (create or set a value\\, or append with /-)\\, 'remove' (delete an existing value; errors if the target key does not exist)"`
	Path  string      `json:"path" jsonschema:"required,description=JSONPath to the property to modify. Supports: '$.title'\\, '$.panels[0].title'\\, '$.panels[0].targets[0].expr'\\, '$.panels[1].targets[0].datasource'\\, '$.templating.list/-' (append a variable)\\, '$.annotations.list/-' (append a saved dashboard annotation query/definition). For appending to arrays\\, use '/- ' syntax: '$.panels/- ' (append to panels array) or '$.panels[2]/- ' (append to nested array at index 2). Array elements may also be targeted by a single-field equality selector instead of an index\\, e.g. '$.panels[?(@.id==2)].title' or $.panels[?(@.title=='CPU (avg)')] (quote a value containing spaces\\, ')' or ']')\\, which must match exactly one element."`
	Value interface{} `json:"value,omitempty" jsonschema:"description=New value for replace/add operations. When adding a saved dashboard annotation query/definition\\, append an object to '$.annotations.list'."`
}

type UpdateDashboardParams struct {
	// For full dashboard updates (creates new dashboards or complete rewrites)
	Dashboard map[string]interface{} `json:"dashboard,omitempty" jsonschema:"description=The full dashboard JSON: classic v1 (panels[]) or v2 (elements/layout; skeleton in the tool description). Use for creating new dashboards or complete updates. Saved dashboard annotation queries/definitions live in 'annotations.list' inside this JSON; they are different from annotation events\\, which are stored separately. Large dashboards consume significant context - consider using patches for small changes."`

	// For targeted updates using patch operations (preferred for existing dashboards)
	UID        string           `json:"uid,omitempty" jsonschema:"description=UID of existing dashboard to update. Must be used together with 'operations'. Providing 'uid' without 'operations' will fail."`
	Operations []PatchOperation `json:"operations,omitempty" jsonschema:"description=Array of patch operations for targeted updates. More efficient than full dashboard JSON for small changes. Common paths: '$.templating.list/-' to add a variable\\, '$.annotations.list/-' to add a saved dashboard annotation query/definition\\, '$.panels[0].targets[0].expr' to replace a panel query. v2 paths: '$.elements.<name>.spec.title'\\, '$.variables/-'\\, '$.layout.spec.items/-'."`

	// Common parameters
	FolderUID string `json:"folderUid,omitempty" jsonschema:"description=The UID of the dashboard's folder"`
	Message   string `json:"message,omitempty" jsonschema:"description=Set a commit message for the version history"`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"description=Overwrite the dashboard if it exists. Otherwise create one"`
	UserID    int64  `json:"userId,omitempty" jsonschema:"description=ID of the user making the change"`
}

// updateDashboard intelligently handles dashboard updates using either full JSON or patch operations.
// It automatically uses the most efficient approach based on the provided parameters.
func updateDashboard(ctx context.Context, args UpdateDashboardParams) (*models.PostDashboardOKBody, error) {
	dashboard, err := updateDashboardContent(ctx, args)
	if err != nil {
		return nil, err
	}
	if dashboard != nil && dashboard.UID != nil && *dashboard.UID != "" {
		// Return a user-facing link, including when Grafana is accessed internally.
		// Keep the API's URL if no instance URL is available: the save succeeded.
		if deeplink, err := generateDeeplink(ctx, GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: dashboard.UID,
		}); err == nil {
			dashboard.URL = &deeplink
		} else {
			mcpgrafana.LoggerFromContext(ctx).DebugContext(ctx,
				"failed to generate dashboard deeplink",
				"uid", *dashboard.UID,
				"error", err,
			)
		}
	}
	return dashboard, nil
}

func updateDashboardContent(ctx context.Context, args UpdateDashboardParams) (*models.PostDashboardOKBody, error) {
	// Determine the update strategy based on provided parameters
	if len(args.Operations) > 0 && args.UID != "" {
		// Patch-based update: fetch current dashboard and apply operations
		return updateDashboardWithPatches(ctx, args)
	} else if args.Dashboard != nil {
		// Full dashboard update: use the provided JSON
		if err := rejectV1BodyOverV2Stored(ctx, args.Dashboard); err != nil {
			return nil, err
		}
		if err := rejectNewV1Dashboard(ctx, args.Dashboard); err != nil {
			return nil, err
		}
		return updateDashboardWithFullJSON(ctx, args)
	} else if args.UID != "" && len(args.Operations) == 0 {
		return nil, fmt.Errorf("'uid' was provided without 'operations'. To update an existing dashboard, provide both 'uid' and 'operations' (array of patch operations). To replace a dashboard entirely, provide 'dashboard' (full JSON) instead")
	} else if len(args.Operations) > 0 && args.UID == "" {
		return nil, fmt.Errorf("'operations' were provided without 'uid'. To apply patch operations, provide the 'uid' of the existing dashboard to update along with the 'operations' array")
	} else {
		return nil, fmt.Errorf("no dashboard content provided. You must use one of two modes: (1) Patch mode (preferred for existing dashboards): provide 'uid' + 'operations' array with targeted changes. (2) Full JSON mode: provide 'dashboard' with the complete dashboard object. Do NOT retry this same call — choose a mode and provide the required fields")
	}
}

// updateDashboardWithPatches applies patch operations to an existing dashboard
func updateDashboardWithPatches(ctx context.Context, args UpdateDashboardParams) (*models.PostDashboardOKBody, error) {
	// Get the current dashboard in its native stored schema.
	res, err := fetchDashboard(ctx, args.UID, true)
	if err != nil {
		return nil, fmt.Errorf("get dashboard by uid: %w", err)
	}

	dashboardMap := res.Spec
	if dashboardMap == nil {
		return nil, fmt.Errorf("dashboard is not a JSON object")
	}

	// Preserve the numeric ID before patching so it survives any
	// accidental mutation by patch operations (classic v1 dashboards only).
	origID := dashboardMap["id"]

	if err := applyPatchOperations(dashboardMap, args.Operations); err != nil {
		return nil, err
	}

	// v2 dashboards are written back through the Kubernetes API to preserve the
	// native schema (the legacy save endpoint would down-convert to v1).
	if res.IsV2 {
		return updateDashboardV2(ctx, args.UID, res, args)
	}

	// Restore identity fields so the Grafana API updates the existing
	// dashboard in place instead of creating a clone with a new UID.
	// The UID is always taken from the request args (the value used to
	// fetch the dashboard) to guarantee consistency even when the
	// dashboard body returned by the API did not include it.
	dashboardMap["uid"] = args.UID
	if origID != nil {
		dashboardMap["id"] = origID
	}

	// Use the folder UID from the existing dashboard if not provided
	folderUID := args.FolderUID
	if folderUID == "" && res.Meta != nil {
		folderUID = res.Meta.FolderUID
	}

	// Update with the patched dashboard
	return updateDashboardWithFullJSON(ctx, UpdateDashboardParams{
		Dashboard: dashboardMap,
		FolderUID: folderUID,
		Message:   args.Message,
		Overwrite: true,
		UserID:    args.UserID,
	})
}

// updateDashboardV2 writes a (patched) v2 dashboard back through the
// dashboard.grafana.app Kubernetes API, preserving the native v2 schema. The
// supplied dashboardResult carries the full k8s object (including
// metadata.resourceVersion) whose spec has already been mutated in place.
func updateDashboardV2(ctx context.Context, uid string, res *dashboardResult, args UpdateDashboardParams) (*models.PostDashboardOKBody, error) {
	k8s := mcpgrafana.KubernetesClientFromContext(ctx)
	if k8s == nil {
		return nil, fmt.Errorf("a Kubernetes-capable Grafana is required to update a v2 dashboard, but no k8s client is available")
	}
	if res.Object == nil {
		return nil, fmt.Errorf("missing Kubernetes object for v2 dashboard update")
	}

	// Fill the list fields on the patch path too: a patch that adds a panel
	// without transformations or links would otherwise store nulls, and a
	// dashboard already stored with nulls is repaired by the next patch.
	// fillV2ListDefaults returns a copy, so the object's spec is set from it.
	res.Spec = fillV2ListDefaults(res.Spec)
	res.Object["spec"] = res.Spec

	// Honor folderUid (move) and message (version-history note) via annotations.
	applyV2WriteMetadata(res.Object, args)

	ns, err := mcpgrafana.GrafanaNamespace(ctx)
	if err != nil {
		return nil, err
	}
	updated, err := k8s.Update(ctx, dashboardDescriptor(res.APIVersion), ns, uid, res.Object)
	if err != nil {
		return nil, fmt.Errorf("update dashboard %q via k8s api: %w", uid, err)
	}
	return postDashboardOKBodyFromK8s(updated, uid), nil
}

// postDashboardOKBodyFromK8s builds a legacy-shaped save response from a k8s
// dashboard object, so update_dashboard returns a consistent result regardless
// of which API backend performed the write.
func postDashboardOKBodyFromK8s(obj map[string]interface{}, uid string) *models.PostDashboardOKBody {
	status := "success"
	body := &models.PostDashboardOKBody{
		UID:    &uid,
		Status: &status,
	}
	if spec, ok := obj["spec"].(map[string]interface{}); ok {
		if title, ok := spec["title"].(string); ok {
			body.Title = &title
		}
	}
	if metadata, ok := obj["metadata"].(map[string]interface{}); ok {
		// The legacy dashboard "version" is the k8s metadata.generation: Grafana's
		// own unstructured->legacy conversion does exactly this mapping
		// (spec["version"] = obj.GetGeneration()), so the value here matches what a
		// legacy read elsewhere would report.
		if generation, ok := metadata["generation"].(float64); ok {
			version := int64(generation)
			body.Version = &version
		}
		if annotations, ok := metadata["annotations"].(map[string]interface{}); ok {
			if folderUID, ok := annotations[annoKeyFolder].(string); ok {
				body.FolderUID = folderUID
			}
		}
	}
	return body
}

// Grafana app-platform metadata annotations (see grafana/pkg/apimachinery/utils).
const (
	annoKeyFolder  = "grafana.app/folder"  // folder UID (v2 equivalent of folderUid)
	annoKeyMessage = "grafana.app/message" // commit/version-history message
)

// setDashboardAnnotation sets a metadata annotation on a k8s dashboard object,
// creating the metadata/annotations maps if needed.
func setDashboardAnnotation(obj map[string]interface{}, key, value string) {
	metadata, ok := obj["metadata"].(map[string]interface{})
	if !ok {
		metadata = map[string]interface{}{}
		obj["metadata"] = metadata
	}
	annotations, ok := metadata["annotations"].(map[string]interface{})
	if !ok {
		annotations = map[string]interface{}{}
		metadata["annotations"] = annotations
	}
	annotations[key] = value
}

// applyV2WriteMetadata applies the supplementary update_dashboard parameters that
// the v2 (k8s) write path supports via metadata annotations: folderUid moves the
// dashboard, and message records a version-history note (the app-platform
// equivalents of the legacy save command fields).
func applyV2WriteMetadata(obj map[string]interface{}, args UpdateDashboardParams) {
	if args.FolderUID != "" {
		setDashboardAnnotation(obj, annoKeyFolder, args.FolderUID)
	}
	if args.Message != "" {
		setDashboardAnnotation(obj, annoKeyMessage, args.Message)
	}
}

// isK8sNotFound reports whether err is (wraps) a Kubernetes API 404.
func isK8sNotFound(err error) bool {
	var apiErr *mcpgrafana.KubernetesAPIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == 404
}

// updateDashboardWithFullJSON performs a traditional full dashboard update
func updateDashboardWithFullJSON(ctx context.Context, args UpdateDashboardParams) (*models.PostDashboardOKBody, error) {
	// A full dashboard JSON in the v2 schema (elements/layout) must be written
	// through the Kubernetes API; the legacy save endpoint only accepts v1.
	if isV2DashboardJSON(args.Dashboard) {
		return createOrUpdateDashboardV2(ctx, args)
	}

	c := mcpgrafana.GrafanaClientFromContext(ctx)
	cmd := &models.SaveDashboardCommand{
		Dashboard: args.Dashboard,
		FolderUID: args.FolderUID,
		Message:   args.Message,
		Overwrite: args.Overwrite,
		UserID:    args.UserID,
	}
	dashboard, err := c.Dashboards.PostDashboardWithParams(
		dashboards.NewPostDashboardParamsWithContext(ctx).WithBody(cmd),
	)
	if err != nil {
		// The client has no type for 409, so Grafana's message is lost. On a
		// save without overwrite it means the stored version differs from the
		// one sent, usually because the dashboard changed since it was read.
		var apiErr *runtime.APIError
		if errors.As(err, &apiErr) && apiErr.IsCode(http.StatusConflict) {
			return nil, fmt.Errorf("unable to save dashboard: it already exists and the body's version is missing or not the current one, so it may have changed since it was read. Fetch it again with get_dashboard_by_uid and reapply the change to that copy. overwrite=true would discard whatever changed in between: %w", err)
		}
		return nil, fmt.Errorf("unable to save dashboard: %w", err)
	}
	// Grafana's save response has no title; report the one that was saved.
	if title, ok := args.Dashboard["title"].(string); ok && dashboard.Payload != nil && dashboard.Payload.Title == nil {
		dashboard.Payload.Title = &title
	}
	return dashboard.Payload, nil
}

// rejectV1BodyOverV2Stored refuses a classic v1 full-JSON body whose uid names a
// dashboard stored as v2. The legacy save endpoint would down-convert it to v1,
// silently dropping v2-only structure such as tabs. It is the mirror of the
// v2-over-v1 check in createOrUpdateDashboardV2.
func rejectV1BodyOverV2Stored(ctx context.Context, dashboard map[string]interface{}) error {
	uid, _ := dashboard["uid"].(string)
	if uid == "" || isV2DashboardJSON(dashboard) {
		return nil
	}
	k8s := mcpgrafana.KubernetesClientFromContext(ctx)
	if k8s == nil {
		return nil
	}
	versions, err := k8s.GroupVersions(ctx, dashboardAPIGroup)
	if err != nil {
		// Fail closed, like fetchDashboard: an inconclusive check must not let a
		// possibly lossy write through.
		return fmt.Errorf("determine %s capability: %w", dashboardAPIGroup, err)
	}
	if !slices.Contains(versions, dashboardReadVersion) {
		return nil // pre-v2 Grafana: no v2 dashboards can exist
	}
	existing, err := fetchDashboardViaK8s(ctx, k8s, uid, true)
	if isK8sNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check existing dashboard %s: %w", uid, err)
	}
	if existing.IsV2 {
		return fmt.Errorf("dashboard %q is stored as %s and cannot be replaced with a classic v1 (panels[]) body: Grafana would down-convert it, dropping v2-only content such as tabs. Use patch operations (uid + operations) against the v2 spec, or send a full v2 body (elements/layout); fetch it with get_dashboard_by_uid to see its current v2 structure", uid, existing.APIVersion)
	}
	return nil
}

// preferredV2Version picks the most stable, newest v2 version the dashboard API
// serves (v2 > v2beta2 > v2beta1 > v2alpha1), so new v2 dashboards aren't pinned
// to a version that older or newer Grafanas don't serve.
func preferredV2Version(versions []string) string {
	rank := func(v string) (int, int) {
		rest := strings.TrimPrefix(v, "v2")
		stability := 2
		for i, s := range []string{"alpha", "beta"} {
			if after, ok := strings.CutPrefix(rest, s); ok {
				stability, rest = i, after
				break
			}
		}
		n, _ := strconv.Atoi(rest)
		return stability, n
	}
	best := ""
	for _, v := range versions {
		if !strings.HasPrefix(v, "v2") {
			continue
		}
		if best == "" {
			best = v
			continue
		}
		s, n := rank(v)
		bs, bn := rank(best)
		if s > bs || (s == bs && n > bn) {
			best = v
		}
	}
	return best
}

// isV2DashboardJSON reports whether a full dashboard JSON body uses the v2
// schema, identified by the top-level `elements` or `layout` keys that replace
// the classic `panels[]`.
func isV2DashboardJSON(dashboard map[string]interface{}) bool {
	if dashboard == nil {
		return false
	}
	_, hasElements := dashboard["elements"]
	_, hasLayout := dashboard["layout"]
	return hasElements || hasLayout
}

// fillV2ListDefaults returns a copy of a v2 dashboard spec in which the list
// fields Grafana stores as null when they are absent hold an empty list
// instead. The dashboard loader does not survive two of those nulls
// (grafana/grafana#136859): a panel's `transformations` ("Cannot read properties
// of null (reading 'map')") and the dashboard's `links` ("not iterable"), so a
// body that leaves them out produces a dashboard nobody can open. The other
// lists are filled for the same reason the generated constructors initialise
// them. Maps on the path to a filled field are cloned, so the caller's input is
// left untouched; a list that is present, even empty, is kept as given.
//
// annotations is deliberately left alone. Grafana validates the spec after
// decoding it into its Go types, where an omitted cursorSync becomes "" and
// fails the enum; a null annotations list hides that error, so filling it
// turns every sparse body, and every patch of a dashboard stored that way,
// into a 422 unless cursorSync is set as well.
func fillV2ListDefaults(spec map[string]interface{}) map[string]interface{} {
	if spec == nil {
		return nil
	}
	fill := func(m map[string]interface{}, keys ...string) {
		for _, k := range keys {
			if v, ok := m[k]; !ok || v == nil {
				m[k] = []interface{}{}
			}
		}
	}
	out := maps.Clone(spec)
	fill(out, "links", "tags", "variables")
	elements, ok := out["elements"].(map[string]interface{})
	if !ok {
		return out
	}
	filled := make(map[string]interface{}, len(elements))
	for name, el := range elements {
		elMap, ok := el.(map[string]interface{})
		if !ok || elMap["kind"] != "Panel" {
			filled[name] = el
			continue
		}
		elMap = maps.Clone(elMap)
		if pspec, ok := elMap["spec"].(map[string]interface{}); ok {
			pspec = maps.Clone(pspec)
			fill(pspec, "links")
			if data, ok := pspec["data"].(map[string]interface{}); ok {
				data = maps.Clone(data)
				if dspec, ok := data["spec"].(map[string]interface{}); ok {
					dspec = maps.Clone(dspec)
					fill(dspec, "transformations")
					data["spec"] = dspec
				}
				pspec["data"] = data
			}
			elMap["spec"] = pspec
		}
		filled[name] = elMap
	}
	out["elements"] = filled
	return out
}

// createOrUpdateDashboardV2 creates or replaces a dashboard from a full v2 spec
// via the dashboard.grafana.app Kubernetes API. When the spec carries a uid that
// already exists, it performs an in-place update (preserving resourceVersion);
// otherwise it creates a new dashboard.
func createOrUpdateDashboardV2(ctx context.Context, args UpdateDashboardParams) (*models.PostDashboardOKBody, error) {
	k8s := mcpgrafana.KubernetesClientFromContext(ctx)
	if k8s == nil {
		return nil, fmt.Errorf("a Kubernetes-capable Grafana is required to save a v2 dashboard, but no k8s client is available")
	}

	// The v2 spec carries identity in metadata, not the body; lift and strip a
	// uid if one was provided in the JSON. Copy the map first so we don't mutate
	// the caller's input (which it may reuse for retries/follow-ups).
	spec := maps.Clone(args.Dashboard)
	uid := args.UID
	if uid == "" {
		if u, ok := spec["uid"].(string); ok {
			uid = u
		}
	}
	delete(spec, "uid")
	spec = fillV2ListDefaults(spec)

	ns, err := mcpgrafana.GrafanaNamespace(ctx)
	if err != nil {
		return nil, err
	}

	// If a uid is given and the dashboard already exists, update it in place
	// using its current object (for resourceVersion); if it genuinely does not
	// exist, create it. A non-404 error (transient/permission) must NOT be
	// treated as "absent" — that would turn an update into a create/conflict and
	// hide the real failure — so surface it.
	if uid != "" {
		existing, err := fetchDashboardViaK8s(ctx, k8s, uid, true)
		switch {
		case err == nil && existing.Object != nil:
			// Mirror the legacy save: refuse to replace an existing dashboard
			// unless overwrite was requested.
			if !args.Overwrite {
				return nil, fmt.Errorf("dashboard %q already exists; set overwrite=true to replace it", uid)
			}
			// Grafana pins a dashboard's stored schema version at creation: a
			// dashboard stored as classic v1 cannot be replaced in place with a v2
			// (elements/layout) body — Grafana silently down-converts it back to v1,
			// dropping any v2-only content. Reject rather than lose data; the caller
			// should create a new dashboard for v2.
			if !existing.IsV2 {
				return nil, fmt.Errorf("dashboard %q is stored as classic v1 and cannot be replaced in place with a v2 (elements/layout) body: Grafana pins the stored schema version, so the v2 content would be silently down-converted to v1. Create a new dashboard (a different uid) for the v2 version instead", uid)
			}
			obj := existing.Object
			obj["spec"] = spec
			applyV2WriteMetadata(obj, args)
			updated, err := k8s.Update(ctx, dashboardDescriptor(existing.APIVersion), ns, uid, obj)
			if err != nil {
				return nil, fmt.Errorf("update dashboard %q via k8s api: %w", uid, err)
			}
			return postDashboardOKBodyFromK8s(updated, uid), nil
		case err != nil && !isK8sNotFound(err):
			return nil, fmt.Errorf("check existing v2 dashboard %s: %w", uid, err)
		}
		// not found — fall through to create
	}

	// Create a new dashboard object at the best v2 version this Grafana serves.
	versions, err := k8s.GroupVersions(ctx, dashboardAPIGroup)
	if err != nil {
		return nil, fmt.Errorf("determine %s capability: %w", dashboardAPIGroup, err)
	}
	version := preferredV2Version(versions)
	if version == "" {
		return nil, fmt.Errorf("this Grafana does not serve a v2 version of %s (served: %v), so a v2 (elements/layout) dashboard cannot be created; send a classic v1 (panels[]) body instead", dashboardAPIGroup, versions)
	}
	metadata := map[string]interface{}{"namespace": ns}
	if uid != "" {
		metadata["name"] = uid
	}
	obj := map[string]interface{}{
		"apiVersion": dashboardAPIGroup + "/" + version,
		"kind":       "Dashboard",
		"metadata":   metadata,
		"spec":       spec,
	}
	applyV2WriteMetadata(obj, args)
	created, err := k8s.Create(ctx, dashboardDescriptor(version), ns, obj)
	if err != nil {
		return nil, fmt.Errorf("create dashboard %q via k8s api: %w", uid, err)
	}
	createdUID := uid
	if createdUID == "" {
		createdUID = k8sNestedString(created, "metadata", "name")
	}
	return postDashboardOKBodyFromK8s(created, createdUID), nil
}

// plannedOperation is a patch operation in the order it will be applied.
type plannedOperation struct {
	PatchOperation

	// resolvedPath is set for an array-element remove that is addressed
	// through a selector and was reordered with other removes on the same
	// array: the path with every selector replaced by the index it matched in
	// the dashboard as fetched. The remove was ordered by that index, so it is
	// only applied if the selector still resolves to it.
	resolvedPath string
}

// applyPatchOperations applies operations to dashboard in place. Array-element
// removes on the same array are first reordered (see sortArrayRemovesDescending).
// The JSONPath engine is schema-agnostic, so the same code patches both classic
// v1 bodies and v2 specs; only the paths differ (e.g. $.panels[0].title vs
// $.elements.<name>.spec.title).
func applyPatchOperations(dashboard map[string]interface{}, operations []PatchOperation) error {
	planned, err := sortArrayRemovesDescending(operations, dashboard)
	if err != nil {
		return err
	}

	for i, op := range planned {
		switch op.Op {
		case "replace":
			// Replace targets an existing value; error if the final
			// key is absent instead of silently creating it. Use "add" to create.
			if err := applyJSONPath(dashboard, op.Path, op.Value, false, true); err != nil {
				return fmt.Errorf("operation %d (%s at %s): %w", i, op.Op, op.Path, err)
			}
		case "add":
			if err := applyJSONPath(dashboard, op.Path, op.Value, false, false); err != nil {
				return fmt.Errorf("operation %d (%s at %s): %w", i, op.Op, op.Path, err)
			}
		case "remove":
			// A selector remove was ordered by the index its selector matched
			// in the fetched dashboard. If an earlier operation in this call
			// moved the element, that order no longer protects the removes
			// around it, so stop instead of risking the wrong element.
			if op.resolvedPath != "" {
				now, err := resolveArraySelectors(dashboard, removePathBody(op.Path))
				if err != nil {
					return fmt.Errorf("operation %d (%s at %s): %w", i, op.Op, op.Path, err)
				}
				if now != op.resolvedPath {
					return fmt.Errorf("operation %d (%s at %s): the selected element moved from %s to %s while earlier operations in this call were applied; send this remove in a separate call", i, op.Op, op.Path, op.resolvedPath, now)
				}
			}
			// Remove targets an existing value; error if the final
			// key is absent instead of silently succeeding.
			if err := applyJSONPath(dashboard, op.Path, nil, true, true); err != nil {
				return fmt.Errorf("operation %d (%s at %s): %w", i, op.Op, op.Path, err)
			}
		default:
			return fmt.Errorf("operation %d: unsupported operation '%s'", i, op.Op)
		}
	}
	return nil
}

// removePathBody normalizes a patch path the way applyJSONPath does before it
// resolves selectors: surrounding whitespace and the leading "$." are dropped.
func removePathBody(path string) string {
	path = strings.TrimSpace(path)
	if len(path) > 2 && path[:2] == "$." {
		path = path[2:]
	}
	return path
}

// sortArrayRemovesDescending reorders remove operations on the same array
// from highest index to lowest. This prevents the index-shifting footgun
// where removing a lower index first causes subsequent operations to target wrong elements.
// It also rejects duplicate indices on the same array (likely an LLM mistake).
//
// A remove may address its element, or an array on the way to it, with a
// selector instead of an index. Selectors are resolved against data, the
// dashboard as fetched, so that a selector remove is ordered together with the
// index removes on the same array and counts as a duplicate when it names an
// element that another remove already targets. Without that a selector remove
// would run in its written position, shift the array, and leave a later index
// remove pointing at the wrong element. data may be nil when no path uses a
// selector.
func sortArrayRemovesDescending(operations []PatchOperation, data map[string]interface{}) ([]plannedOperation, error) {
	type arrayRemoveInfo struct {
		arrayPath string
		index     int
		opIndex   int
		// resolvedPath is the remove path with selectors resolved, set only
		// when the path used a selector.
		resolvedPath string
	}

	result := make([]plannedOperation, len(operations))
	for i, op := range operations {
		result[i] = plannedOperation{PatchOperation: op}
	}

	// Collect array remove operations grouped by array path
	removesByArray := make(map[string][]arrayRemoveInfo)

	for i, op := range operations {
		if op.Op != "remove" {
			continue
		}

		// Parse the path to check if it's an array element removal
		path := removePathBody(op.Path)
		resolved, err := resolveArraySelectors(data, path)
		if err != nil {
			if strings.HasSuffix(path, "]") {
				// An array-element remove whose selector does not identify
				// exactly one element of the fetched dashboard cannot be
				// ordered safely against the other removes.
				return nil, fmt.Errorf("operation %d (%s at %s): %w", i, op.Op, op.Path, err)
			}
			// A field remove does not shift anything; it reports its own
			// selector error when it is applied.
			continue
		}
		selectorPath := ""
		if resolved != path {
			selectorPath = resolved
		}
		path = resolved

		segments := parseJSONPath(path)
		if len(segments) == 0 {
			continue
		}

		// Check if the final segment is an array access
		finalSeg := segments[len(segments)-1]
		if !finalSeg.IsArray || finalSeg.IsAppend {
			continue
		}
		// Build the array path (everything except the index)
		arrayPath := ""
		for j, seg := range segments {
			if j > 0 {
				arrayPath += "."
			}
			arrayPath += seg.Key
			if seg.IsArray && j < len(segments)-1 {
				arrayPath += fmt.Sprintf("[%d]", seg.Index)
			}
		}

		removesByArray[arrayPath] = append(removesByArray[arrayPath], arrayRemoveInfo{
			arrayPath:    arrayPath,
			index:        finalSeg.Index,
			opIndex:      i,
			resolvedPath: selectorPath,
		})
	}

	// Check for duplicate indices and sort each group descending
	for arrayPath, removes := range removesByArray {
		// Check for duplicate indices
		seen := make(map[int]bool)
		for _, r := range removes {
			if seen[r.index] {
				return nil, fmt.Errorf("duplicate remove at index %d on '%s'; each index should only be removed once", r.index, arrayPath)
			}
			seen[r.index] = true
		}

		// Sort descending by index
		sort.Slice(removes, func(i, j int) bool {
			return removes[i].index > removes[j].index
		})
		removesByArray[arrayPath] = removes
	}

	// Rebuild the operations slice with array removes reordered
	unordered := make([]plannedOperation, len(result))
	copy(unordered, result)

	for _, removes := range removesByArray {
		if len(removes) <= 1 {
			// A lone remove is not reordered. A selector resolves again when
			// the remove is applied, so it follows its element wherever earlier
			// operations left it.
			continue
		}
		// Collect the original positions of these remove ops
		positions := make([]int, len(removes))
		for i, r := range removes {
			positions[i] = r.opIndex
			unordered[r.opIndex].resolvedPath = r.resolvedPath
		}
		// Sort positions ascending so we can place sorted removes in order
		sort.Ints(positions)
		// Place the sorted (descending by index) removes into the original positions
		for i, pos := range positions {
			result[pos] = unordered[removes[i].opIndex]
		}
	}

	return result, nil
}

var GetDashboardByUID = mcpgrafana.MustTool(
	"get_dashboard_by_uid",
	"Retrieves the complete dashboard, including panels, variables, and settings, for a specific dashboard identified by its UID. Pass optional version to load a saved snapshot instead of the current dashboard. Saved snapshots are fetched through Grafana's legacy versions API, so 'apiVersion' is omitted and 'meta' is partial: only version, createdBy, and created are populated. For current (non-versioned) fetches, the response includes 'apiVersion' and 'isV2': when 'isV2' is true the dashboard uses the v2 schema (panels live under 'elements' keyed by name, arranged by 'layout'; variables under 'variables'), otherwise it is classic v1 ('panels[]' with 'templating.list'). The full JSON of a large dashboard can be very large.",
	getDashboardByUID,
	mcpgrafana.WithTitleAnnotation("Get dashboard details"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(dashboardRead...),
	// Fetching a saved version uses Grafana's legacy versions API, which
	// requires dashboards:write, even to read.
	mcpgrafana.RequiresPermissions("dashboards:write"),
)

var UpdateDashboard = mcpgrafana.MustTool(
	"update_dashboard",
	"Create or update a dashboard. Returns the saved dashboard UID and dashboard link in the 'url' field, using the instance public URL when available. Two modes: (1) Full JSON — provide 'dashboard' for new dashboards or complete replacements. (2) Patch — provide 'uid' + 'operations' to make targeted changes to an existing dashboard. One of these two modes is required; 'folderUid', 'message', and 'overwrite' are supplementary and do nothing on their own. Dashboard authoring guidance: if a saved query must support one, many, or All values from a multi-select variable inside a regex expression or matcher, save '${var:regex}' rather than plain '$var'. Saved dashboard annotation queries/definitions live in dashboard JSON under 'annotations.list'; annotation events are stored separately and are not part of the dashboard JSON. For stat panels over the current dashboard range, make the query return the range-level result the stat should display; panel-side reduction only reduces returned series and does not compute peak-over-range or ratio-of-peaks semantics for you. Patch operations support JSONPaths like '$.panels[0].targets[0].expr', '$.panels[1].title', '$.panels[2].targets[0].datasource', '$.templating.list/-', and '$.annotations.list/-'. Append to arrays with '/- ' syntax: '$.panels/- '. Remove by index: {\"op\": \"remove\", \"path\": \"$.panels[2]\"}. Multiple removes on the same array are automatically reordered to avoid index-shifting issues. Array elements can be targeted by numeric index ('$.panels[1]') or by a simple equality selector on a stable field ('$.panels[?(@.id==2)]' or $.panels[?(@.title=='CPU (avg)')], quoting values that contain spaces, ')' or ']'), which resolves to the matching index and is preferred over indices when panel order may change; the selector must match exactly one element. Other filter expressions and wildcards ('[*]') are not supported. Schema: prefer v2 for new dashboards; if this Grafana lacks v2 the save fails saying so, then send v1. Keep an existing dashboard in its stored schema (indicated by 'isV2'/'apiVersion' on the fetched dashboard). A body with top-level 'elements'/'layout' is saved as v2. Send list fields as [] when empty; the server fills links, tags, variables and each panel's links and transformations if omitted. Minimal v2 body: "+dashboardV2Skeleton+". For tabs, layout is {\"kind\":\"TabsLayout\",\"spec\":{\"tabs\":[{\"kind\":\"TabsLayoutTab\",\"spec\":{\"title\":\"A\",\"layout\":<GridLayout>}}]}}.",
	updateDashboard,
	mcpgrafana.WithTitleAnnotation("Create or update dashboard"),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(true),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(dashboardRead...),
	mcpgrafana.RequiresPermissions(
		"dashboards:create", "dashboards:write", "folders:read",
		"dashboard.grafana.app/dashboards:create", "dashboard.grafana.app/dashboards:update",
	),
)

type DashboardPanelQueriesParams struct {
	UID       string            `json:"uid" jsonschema:"required,description=The UID of the dashboard"`
	PanelID   *int              `json:"panelId,omitempty" jsonschema:"description=Optional panel ID to filter to a specific panel"`
	Variables map[string]string `json:"variables,omitempty" jsonschema:"description=Optional variable substitutions (e.g.\\, {\"job\": \"api-server\"})"`
	Start     string            `json:"start,omitempty" jsonschema:"description=Query start time for macros (default now-1h)."`
	End       string            `json:"end,omitempty" jsonschema:"description=Query end time for macros (default now)."`
}

type datasourceInfo struct {
	UID  string `json:"uid"`
	Type string `json:"type"`
}

type panelQuery struct {
	Title string `json:"title"`
	Query string `json:"query"`
	// LegendFormat names the series as the panel does. It is set with Query, since a Target already holds it.
	LegendFormat string `json:"legendFormat,omitempty"`
	// Target holds the panel's raw query target, minus the datasource and refId
	// returned separately. It is set for a target built in a datasource's visual
	// editor (CloudWatch metric search, InfluxDB's query builder), which has no
	// string expression to put in Query.
	Target            map[string]interface{} `json:"target,omitempty"`
	Warnings          []string               `json:"warnings,omitempty"`
	ProcessedQuery    string                 `json:"processedQuery,omitempty"`
	Datasource        datasourceInfo         `json:"datasource"`
	RefID             string                 `json:"refId,omitempty"`
	RequiredVariables []VariableInfo         `json:"requiredVariables,omitempty"`

	// Keep expression target dependencies without exposing another response field.
	rawTarget map[string]interface{}
	// interval holds the panel's max data points and min interval.
	interval intervalOptions
}

func GetDashboardPanelQueriesTool(ctx context.Context, args DashboardPanelQueriesParams) ([]panelQuery, error) {
	res, err := fetchDashboard(ctx, args.UID, false)
	if err != nil {
		return nil, fmt.Errorf("get dashboard by uid: %w", err)
	}

	db := res.Spec
	if db == nil {
		return nil, fmt.Errorf("dashboard is not a JSON object")
	}

	if res.IsV2 {
		return getPanelQueriesV2(ctx, db, args)
	}

	// Determine which panels to process
	var panels []map[string]interface{}
	if args.PanelID != nil {
		panel, err := findPanelByID(db, *args.PanelID)
		if err != nil {
			return nil, err
		}
		panels = []map[string]interface{}{panel}
	} else {
		panels = collectAllPanels(db)
	}

	result := make([]panelQuery, 0)
	cache := newLibraryPanelCache()
	for _, panel := range panels {
		resolved, err := resolveLibraryPanel(ctx, cache, panel)
		if err != nil {
			if args.PanelID != nil {
				return nil, err
			}
			result = append(result, libraryPanelFailure(panel, err))
			continue
		}
		result = append(result, extractPanelQueries(resolved)...)
	}

	return preparePanelQueries(db, args, result, extractDashboardVariables(db))
}

var GetDashboardPanelQueries = mcpgrafana.MustTool(
	"get_dashboard_panel_queries",
	"Retrieve panel queries from a Grafana dashboard. Supports all datasource types (Prometheus, Loki, CloudWatch, SQL, etc.), row-nested panels and library panels (resolved from their library element). A library panel that cannot be resolved returns an entry with a warning naming its uid. Optionally filter to a specific panel by ID with `panelId`. Provide `variables` (an empty object uses saved selections) or `start`/`end` to populate `processedQuery` and `requiredVariables`. Referenced All selections, and variables saved without a value, return `warnings` requesting explicit values. Returns an array of objects with fields: title, query (raw expression), datasource (object with uid and type), and optionally legendFormat, processedQuery, refId, requiredVariables, and target. Pass legendFormat with the query to name the series as the panel does. Targets built in a visual editor (CloudWatch metric search, InfluxDB query builder) have no string expression: those return an empty query plus `target`, the panel's raw query JSON. They can be executed as panel queries but not as standalone expressions.",
	GetDashboardPanelQueriesTool,
	mcpgrafana.WithTitleAnnotation("Get dashboard panel queries"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(dashboardRead...),
	mcpgrafana.RequiresPermissions(libraryPanelRead...),
)

// GetDashboardPropertyParams defines parameters for getting specific dashboard properties
type GetDashboardPropertyParams struct {
	UID      string `json:"uid" jsonschema:"required,description=The UID of the dashboard"`
	JSONPath string `json:"jsonPath" jsonschema:"required,description=JSONPath expression to extract specific data (e.g.\\, '$.panels[0].title' for first panel title\\, '$.panels[*].title' for all panel titles\\, '$.templating.list' for variables\\, '$.annotations.list' for saved dashboard annotation queries/definitions)"`
}

// getDashboardProperty retrieves specific parts of a dashboard using JSONPath expressions.
// This helps reduce context window usage by fetching only the needed data.
func getDashboardProperty(ctx context.Context, args GetDashboardPropertyParams) (interface{}, error) {
	res, err := fetchDashboard(ctx, args.UID, false)
	if err != nil {
		return nil, fmt.Errorf("get dashboard by uid: %w", err)
	}

	// Convert dashboard to JSON for JSONPath processing. The spec is in its
	// native schema (classic v1 or v2), so v2 paths target elements/layout.
	dashboardJSON, err := json.Marshal(res.Spec)
	if err != nil {
		return nil, fmt.Errorf("marshal dashboard to JSON: %w", err)
	}

	var dashboardData interface{}
	if err := json.Unmarshal(dashboardJSON, &dashboardData); err != nil {
		return nil, fmt.Errorf("unmarshal dashboard JSON: %w", err)
	}

	return evalDashboardProperty(ctx, dashboardData, args.JSONPath, res.IsV2)
}

// dashboardPropertyLanguage is JSONPath plus single-quoted string literals
// ('id', @.type=='row'), which gval otherwise rejects as invalid Go char
// literals.
var dashboardPropertyLanguage = gval.Full(jsonpath.Language(), gval.PrefixExtension(scanner.Char, parseSingleQuoted))

func parseSingleQuoted(_ context.Context, p *gval.Parser) (gval.Evaluable, error) {
	text := p.TokenText()
	var b strings.Builder
	b.WriteByte('"')
	for i := 1; i < len(text)-1; i++ {
		switch c := text[i]; {
		case c == '\\' && i+1 < len(text)-1 && text[i+1] == '\'':
			b.WriteByte('\'')
			i++
		case c == '\\' && i+1 < len(text)-1:
			b.WriteByte(c)
			b.WriteByte(text[i+1])
			i++
		case c == '"':
			b.WriteString(`\"`)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	s, err := strconv.Unquote(b.String())
	if err != nil {
		return nil, fmt.Errorf("could not parse string %s: %w", text, err)
	}
	return p.Const(s), nil
}

// evalDashboardProperty applies a JSONPath expression to a dashboard spec. A
// path that does not match names the dashboard's schema and top-level keys,
// since callers often use v1 paths on v2 dashboards and vice versa.
func evalDashboardProperty(ctx context.Context, dashboardData interface{}, jsonPath string, isV2 bool) (interface{}, error) {
	path, err := dashboardPropertyLanguage.NewEvaluable(jsonPath)
	if err != nil {
		return nil, fmt.Errorf("create JSONPath evaluable '%s': %w", jsonPath, err)
	}

	result, err := path(ctx, dashboardData)
	if err != nil {
		schema := "classic v1"
		if isV2 {
			schema = "v2"
		}
		var keys []string
		if m, ok := dashboardData.(map[string]interface{}); ok {
			keys = slices.Sorted(maps.Keys(m))
		}
		return nil, fmt.Errorf("apply JSONPath '%s': %w (this dashboard uses the %s schema; its top-level keys are: %s)",
			jsonPath, err, schema, strings.Join(keys, ", "))
	}

	return result, nil
}

var GetDashboardProperty = mcpgrafana.MustTool(
	"get_dashboard_property",
	"Get specific parts of a dashboard using JSONPath expressions to minimize context window usage. JSONPath targets the dashboard's native schema. Classic v1 paths: '$.title' (title), '$.panels[*].title' (all panel titles), '$.panels[0]' (first panel), '$.templating.list' (variables), '$.annotations.list' (saved dashboard annotation queries/definitions), '$.tags' (tags), '$.panels[*].targets[*].expr' (all queries). v2 dashboards (isV2 true) use different paths: '$.title', '$.elements' (panels, keyed by name), '$.variables' (variables), '$.annotations'.",
	getDashboardProperty,
	mcpgrafana.WithTitleAnnotation("Get dashboard property"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(dashboardRead...),
)

// GetDashboardSummaryParams defines parameters for getting a dashboard summary
type GetDashboardSummaryParams struct {
	UID string `json:"uid" jsonschema:"required,description=The UID of the dashboard"`
}

// DashboardSummary provides a compact overview of a dashboard without the full JSON
type DashboardSummary struct {
	UID         string                `json:"uid"`
	Title       string                `json:"title"`
	Description string                `json:"description,omitempty"`
	Tags        []string              `json:"tags,omitempty"`
	PanelCount  int                   `json:"panelCount"`
	Panels      []PanelSummary        `json:"panels"`
	Variables   []VariableSummary     `json:"variables,omitempty"`
	TimeRange   TimeRangeSummary      `json:"timeRange"`
	Refresh     string                `json:"refresh,omitempty"`
	Meta        *models.DashboardMeta `json:"meta,omitempty"`
}

type PanelSummary struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	QueryCount  int    `json:"queryCount"`
	// Path is the JSON path of the panel in the dashboard (e.g.
	// "$.panels[3].panels[1]" for a panel nested in a row), usable with
	// update_dashboard patches.
	Path string `json:"path,omitempty"`
}

type VariableSummary struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Label string `json:"label,omitempty"`
}

type TimeRangeSummary struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// getDashboardSummary provides a compact overview of a dashboard to help with context management
func getDashboardSummary(ctx context.Context, args GetDashboardSummaryParams) (*DashboardSummary, error) {
	res, err := fetchDashboard(ctx, args.UID, false)
	if err != nil {
		return nil, fmt.Errorf("get dashboard by uid: %w", err)
	}

	db := res.Spec
	if db == nil {
		return nil, fmt.Errorf("dashboard is not a JSON object")
	}

	if res.IsV2 {
		return dashboardSummaryV2(db, args.UID, res.Meta)
	}

	summary := &DashboardSummary{
		UID:  args.UID,
		Meta: res.Meta,
	}

	// Extract basic info using helper functions
	extractBasicDashboardInfo(db, summary)

	// Extract time range
	summary.TimeRange = extractTimeRange(db)

	// Extract panel summaries, including panels collapsed into a row and
	// legacy schemaVersion <= 14 "rows":[{panels:[...]}] dashboards.
	for _, lp := range collectAllPanelsWithPaths(db) {
		ps := extractPanelSummary(lp.panel)
		ps.Path = lp.path
		summary.Panels = append(summary.Panels, ps)
	}
	summary.PanelCount = len(summary.Panels)

	// Extract variable summaries
	if templating := safeObject(db, "templating"); templating != nil {
		if list := safeArray(templating, "list"); list != nil {
			for _, v := range list {
				if variable, ok := v.(map[string]interface{}); ok {
					summary.Variables = append(summary.Variables, extractVariableSummary(variable))
				}
			}
		}
	}

	return summary, nil
}

var GetDashboardSummary = mcpgrafana.MustTool(
	"get_dashboard_summary",
	"Get a compact summary of a dashboard including title, panel count, panel types, variables, and other metadata without the full JSON. Use this for dashboard overview and planning modifications without consuming large context windows.",
	getDashboardSummary,
	mcpgrafana.WithTitleAnnotation("Get dashboard summary"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(dashboardRead...),
)

// applyJSONPath applies a value to a JSONPath or removes it if remove=true
func applyJSONPath(data map[string]interface{}, path string, value interface{}, remove bool, strict bool) error {
	// Trim whitespace to handle paths like "$.panels/- " (trailing space)
	path = strings.TrimSpace(path)

	// Remove the leading "$." if present
	if len(path) > 2 && path[:2] == "$." {
		path = path[2:]
	}

	// Resolve equality selectors such as panels[?(@.id==2)] or
	// panels[?(@.title=='CPU')] to the matching numeric index against the live
	// dashboard, so a patch can target a panel by a stable id/title instead of a
	// fragile array position. Runs before the reject checks below, so resolved
	// selectors never trip them; unsupported filter shapes fall through.
	resolved, err := resolveArraySelectors(data, path)
	if err != nil {
		return err
	}
	path = resolved

	// Detect unsupported JSONPath syntax and return actionable errors
	if strings.Contains(path, "?(@") || strings.Contains(path, "?(") {
		return fmt.Errorf("unsupported JSONPath filter. Only simple equality selectors are supported (e.g., $.panels[?(@.id==2)] or $.panels[?(@.title=='CPU')]); other filters are not. Use a selector or a numeric array index (e.g., $.panels[1]); get_dashboard_summary lists panel ids and indices")
	}
	if strings.Contains(path, "[*]") {
		return fmt.Errorf("JSONPath wildcard expressions (e.g., [*]) are not supported in patch operations. Use numeric array indices instead (e.g., $.panels[0])")
	}

	// Split the path into segments
	segments := parseJSONPath(path)
	if len(segments) == 0 {
		return fmt.Errorf("empty JSONPath")
	}

	// Navigate to the parent of the target
	current := data
	for i, segment := range segments[:len(segments)-1] {
		next, err := navigateSegment(current, segment)
		if err != nil {
			return fmt.Errorf("at segment %d (%s): %w", i, segment.String(), err)
		}
		current = next
	}

	// Apply the final operation
	finalSegment := segments[len(segments)-1]
	if remove {
		return removeAtSegment(current, finalSegment, strict)
	}
	return setAtSegment(current, finalSegment, value, strict)
}

// selectorRe matches a simple equality array selector such as
// panels[?(@.id==2)], panels[?@.title=='CPU'] or panels[?id==2]: one field,
// '==', one value, with the @. and parentheses optional. The value is either
// quoted ('...' or "...") or bare. A quoted value may contain any character,
// including ')' and ']' and the other kind of quote, with a backslash escaping
// its own quote; a bare value ends at the first quote, ')' or ']'. Capture
// groups: 1=field, 2=single-quoted value, 3=double-quoted value, 4=bare value.
var selectorRe = regexp.MustCompile(`\[\?\(?\s*@?\.?\s*([A-Za-z0-9_]+)\s*==\s*(?:'((?:[^'\\]|\\.)*)'|"((?:[^"\\]|\\.)*)"|([^'"\)\]\s][^'"\)\]]*?))\s*\)?\]`)

// selectorEscapeRe matches a backslash escape inside a quoted selector value.
var selectorEscapeRe = regexp.MustCompile(`\\(.)`)

// selectorMatch returns the field and value of the selector whose submatch
// indices are loc, with quoting and escapes removed from the value.
func selectorMatch(path string, loc []int) (field, val string) {
	field = path[loc[2]:loc[3]]
	switch {
	case loc[4] >= 0:
		val = selectorEscapeRe.ReplaceAllString(path[loc[4]:loc[5]], "$1")
	case loc[6] >= 0:
		val = selectorEscapeRe.ReplaceAllString(path[loc[6]:loc[7]], "$1")
	default:
		val = path[loc[8]:loc[9]]
	}
	return field, val
}

// resolveArraySelectors rewrites each equality selector in path to the numeric
// [index] of the matching array element, evaluated left to right against data.
// It errors if a selector matches no element or more than one, so
// an ambiguous or stale target fails loudly rather than patching the wrong
// panel. Paths with no selector are returned unchanged.
func resolveArraySelectors(data map[string]interface{}, path string) (string, error) {
	for {
		loc := selectorRe.FindStringSubmatchIndex(path)
		if loc == nil {
			return path, nil
		}
		field, val := selectorMatch(path, loc)
		prefix := path[:loc[0]] // everything up to the array field key
		arr, err := arrayAtPath(data, prefix)
		if err != nil {
			return "", fmt.Errorf("selector [?%s==%s]: %w", field, val, err)
		}
		idx, err := selectorMatchIndex(arr, field, val)
		if err != nil {
			return "", fmt.Errorf("selector [?%s==%s]: %w", field, val, err)
		}
		path = fmt.Sprintf("%s[%d]%s", prefix, idx, path[loc[1]:])
	}
}

// arrayAtPath navigates an index/key-only path prefix and returns the array at
// its final segment (the array a selector is applied to).
func arrayAtPath(data map[string]interface{}, prefix string) ([]interface{}, error) {
	segs := parseJSONPath(prefix)
	if len(segs) == 0 {
		return nil, fmt.Errorf("empty selector target")
	}
	current := data
	for _, seg := range segs[:len(segs)-1] {
		next, err := navigateSegment(current, seg)
		if err != nil {
			return nil, err
		}
		current = next
	}
	last := segs[len(segs)-1]
	arr, ok := current[last.Key].([]interface{})
	if !ok {
		return nil, fmt.Errorf("field '%s' is not an array", last.Key)
	}
	return arr, nil
}

// selectorMatchIndex returns the single index whose element has field == val.
func selectorMatchIndex(arr []interface{}, field, val string) (int, error) {
	found := -1
	for i, el := range arr {
		m, ok := el.(map[string]interface{})
		if !ok {
			continue
		}
		fv, ok := m[field]
		if !ok {
			continue
		}
		if selectorValueMatches(fv, val) {
			if found >= 0 {
				return -1, fmt.Errorf("matches multiple elements (indices %d and %d); use a numeric index", found, i)
			}
			found = i
		}
	}
	if found < 0 {
		return -1, fmt.Errorf("no array element has %s == %q", field, val)
	}
	return found, nil
}

// selectorValueMatches compares a decoded JSON value against the selector's
// string literal, coercing by the value's JSON type (numbers, booleans).
func selectorValueMatches(fv interface{}, val string) bool {
	switch v := fv.(type) {
	case string:
		return v == val
	case float64:
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			return v == f
		}
		return false
	case bool:
		if b, err := strconv.ParseBool(val); err == nil {
			return v == b
		}
		return false
	default:
		return fmt.Sprintf("%v", v) == val
	}
}

// JSONPathSegment represents a segment of a JSONPath
type JSONPathSegment struct {
	Key      string
	Index    int
	IsArray  bool
	IsAppend bool // true when using /- syntax to append to array
}

func (s JSONPathSegment) String() string {
	if s.IsAppend {
		return fmt.Sprintf("%s/-", s.Key)
	}
	if s.IsArray {
		return fmt.Sprintf("%s[%d]", s.Key, s.Index)
	}
	return s.Key
}

// parseJSONPath parses a JSONPath string into segments
// Supports paths like "panels[0].targets[1].expr", "title", "templating.list[0].name"
// Also supports append syntax: "panels/-" or "panels[2]/-"
func parseJSONPath(path string) []JSONPathSegment {
	var segments []JSONPathSegment

	// Handle empty path
	if path == "" {
		return segments
	}

	// Enhanced regex to handle /- append syntax
	// Matches: key, key[index], key/-, key[index]/-
	re := regexp.MustCompile(`([^.\[\]\/]+)(?:\[(\d+)\])?(?:(\/-))?`)
	matches := re.FindAllStringSubmatch(path, -1)

	for _, match := range matches {
		if len(match) >= 2 && match[1] != "" {
			segment := JSONPathSegment{
				Key:      match[1],
				IsArray:  len(match) >= 3 && match[2] != "",
				IsAppend: len(match) >= 4 && match[3] == "/-",
			}

			if segment.IsArray && !segment.IsAppend {
				if index, err := strconv.Atoi(match[2]); err == nil {
					segment.Index = index
				}
			}

			segments = append(segments, segment)
		}
	}

	return segments
}

// validateArrayAccess validates array access for a segment
func validateArrayAccess(current map[string]interface{}, segment JSONPathSegment) ([]interface{}, error) {
	arr, ok := current[segment.Key].([]interface{})
	if !ok {
		return nil, fmt.Errorf("field '%s' is not an array", segment.Key)
	}

	// For append operations, we don't need to validate index bounds
	if segment.IsAppend {
		return arr, nil
	}

	if segment.Index < 0 || segment.Index >= len(arr) {
		return nil, fmt.Errorf("index %d out of bounds for array '%s' (length %d)", segment.Index, segment.Key, len(arr))
	}

	return arr, nil
}

// navigateSegment navigates to the next level in the JSON structure
func navigateSegment(current map[string]interface{}, segment JSONPathSegment) (map[string]interface{}, error) {
	// Append operations can only be at the final segment
	if segment.IsAppend {
		return nil, fmt.Errorf("append operation (/- ) can only be used at the final path segment")
	}

	if segment.IsArray {
		arr, err := validateArrayAccess(current, segment)
		if err != nil {
			return nil, err
		}

		// Get the object at the index
		obj, ok := arr[segment.Index].(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("element at %s[%d] is not an object", segment.Key, segment.Index)
		}

		return obj, nil
	}

	// Get the object
	obj, ok := current[segment.Key].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("field '%s' is not an object", segment.Key)
	}

	return obj, nil
}

// setAtSegment sets a value at the final segment
func setAtSegment(current map[string]interface{}, segment JSONPathSegment, value interface{}, strict bool) error {
	if segment.IsAppend {
		// Handle append operation: add to the end of the array
		arr, err := validateArrayAccess(current, segment)
		if err != nil {
			return err
		}

		// Append the value to the array
		arr = append(arr, value)
		current[segment.Key] = arr
		return nil
	}

	if segment.IsArray {
		arr, err := validateArrayAccess(current, segment)
		if err != nil {
			return err
		}

		// Set the value in the array
		arr[segment.Index] = value
		return nil
	}

	// Set the value directly. In strict mode (replace), the key must already
	// exist — otherwise the operation would silently create it.
	if strict {
		if _, ok := current[segment.Key]; !ok {
			return fmt.Errorf("field '%s' does not exist; 'replace' requires an existing value (use 'add' to create it)", segment.Key)
		}
	}
	current[segment.Key] = value
	return nil
}

// removeAtSegment removes a value at the final segment
func removeAtSegment(current map[string]interface{}, segment JSONPathSegment, strict bool) error {
	if segment.IsAppend {
		return fmt.Errorf("cannot use remove operation with append syntax (/- ) at %s", segment.Key)
	}

	if segment.IsArray {
		arr, err := validateArrayAccess(current, segment)
		if err != nil {
			return err
		}
		current[segment.Key] = slices.Delete(arr, segment.Index, segment.Index+1)
		return nil
	}

	// In strict mode (remove), the key must already exist — otherwise the
	// delete would silently succeed on a non-existent field.
	if strict {
		if _, ok := current[segment.Key]; !ok {
			return fmt.Errorf("field '%s' does not exist; cannot remove a field that is not present", segment.Key)
		}
	}
	delete(current, segment.Key)
	return nil
}

// Helper functions for safe type conversions and field extraction

// safeGet safely extracts a value from a map with type conversion
func safeGet[T any](data map[string]interface{}, key string, defaultVal T) T {
	if val, ok := data[key]; ok {
		if typedVal, ok := val.(T); ok {
			return typedVal
		}
	}
	return defaultVal
}

func safeString(data map[string]interface{}, key string) string {
	return safeGet(data, key, "")
}

func safeStringSlice(data map[string]interface{}, key string) []string {
	var result []string
	if arr := safeArray(data, key); arr != nil {
		for _, item := range arr {
			if str, ok := item.(string); ok {
				result = append(result, str)
			}
		}
	}
	return result
}

func safeFloat64(data map[string]interface{}, key string) float64 {
	return safeGet(data, key, 0.0)
}

func safeInt(data map[string]interface{}, key string) int {
	return int(safeFloat64(data, key))
}

func safeObject(data map[string]interface{}, key string) map[string]interface{} {
	return safeGet(data, key, map[string]interface{}(nil))
}

func safeArray(data map[string]interface{}, key string) []interface{} {
	return safeGet(data, key, []interface{}(nil))
}

// extractBasicDashboardInfo extracts common dashboard fields
func extractBasicDashboardInfo(db map[string]interface{}, summary *DashboardSummary) {
	summary.Title = safeString(db, "title")
	summary.Description = safeString(db, "description")
	summary.Tags = safeStringSlice(db, "tags")
	summary.Refresh = safeString(db, "refresh")
}

// extractTimeRange extracts time range information
func extractTimeRange(db map[string]interface{}) TimeRangeSummary {
	timeObj := safeObject(db, "time")
	if timeObj == nil {
		return TimeRangeSummary{}
	}

	return TimeRangeSummary{
		From: safeString(timeObj, "from"),
		To:   safeString(timeObj, "to"),
	}
}

// extractPanelSummary creates a panel summary from panel data
func extractPanelSummary(panel map[string]interface{}) PanelSummary {
	summary := PanelSummary{
		ID:          safeInt(panel, "id"),
		Title:       safeString(panel, "title"),
		Type:        safeString(panel, "type"),
		Description: safeString(panel, "description"),
	}

	// Count queries
	if targets := safeArray(panel, "targets"); targets != nil {
		summary.QueryCount = len(targets)
	}

	return summary
}

// extractVariableSummary creates a variable summary from variable data
func extractVariableSummary(variable map[string]interface{}) VariableSummary {
	return VariableSummary{
		Name:  safeString(variable, "name"),
		Type:  safeString(variable, "type"),
		Label: safeString(variable, "label"),
	}
}
