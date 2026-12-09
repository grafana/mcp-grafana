package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The Session Replay plugin proxies the Faro API. Its recordings are a list per session, a manifest of segments per
// recording, and the rrweb events of each segment.
const (
	sessionReplayProxyPath = "/api/plugin-proxy/grafana-sessionreplay-app/faro-api-proxy/api/v1"
	// A segment of a recording can be ten megabytes or more, so it needs a limit above the default.
	sessionReplaySegmentLimitBytes = 64 << 20
	sessionReplayManifestLimit     = 4 << 20
)

// Faro session and recording IDs are short alphanumeric strings. Nothing else goes into a URL path.
var sessionReplayIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type GetSessionReplayParams struct {
	AppID       int    `json:"app_id,omitempty" jsonschema:"description=The Faro app ID of the session. Give this or app_name. Omit both when the stack has only one app."`
	AppName     string `json:"app_name,omitempty" jsonschema:"description=The name of the Faro app\\, for example 'Oak and Hearth'. Case does not matter."`
	SessionID   string `json:"faro_session_id" jsonschema:"required,description=The Faro session ID"`
	RecordingID string `json:"recording_id,omitempty" jsonschema:"description=A recording of the session. Omit it to use the most recent recording."`
}

type GetSessionReplaySegmentParams struct {
	AppID       int    `json:"app_id" jsonschema:"required,description=The Faro app ID of the session"`
	SessionID   string `json:"faro_session_id" jsonschema:"required,description=The Faro session ID"`
	RecordingID string `json:"recording_id" jsonschema:"required,description=The recording that holds the segment"`
	SegmentID   int    `json:"segment_id" jsonschema:"required,description=The segment to read (a segment ID from the manifest)"`
}

// SessionReplayView is the structured content that the replay view of the App reads.
type SessionReplayView struct {
	Replay SessionReplayManifest `json:"replay"`
}

type SessionReplayManifest struct {
	AppID       int                    `json:"appId"`
	SessionID   string                 `json:"sessionId"`
	RecordingID string                 `json:"recordingId"`
	StartTS     string                 `json:"startTs"`
	EndTS       string                 `json:"endTs"`
	Segments    []SessionReplaySegment `json:"segments"`
}

type SessionReplaySegment struct {
	ID            int `json:"id"`
	StartOffsetMS int `json:"startOffsetMs"`
	EndOffsetMS   int `json:"endOffsetMs"`
}

type faroRecordingList struct {
	Items []struct {
		ID      string `json:"id"`
		Status  string `json:"status"`
		StartTS string `json:"start_ts"`
		EndTS   string `json:"end_ts"`
	} `json:"items"`
}

type faroManifest struct {
	ID       string `json:"id"`
	StartTS  string `json:"start_ts"`
	EndTS    string `json:"end_ts"`
	Segments []struct {
		ID            int `json:"id"`
		StartOffsetMS int `json:"start_offset_ms"`
		EndOffsetMS   int `json:"end_offset_ms"`
	} `json:"segments"`
}

// validateSessionReplayIDs checks the app ID and each named ID. The names are the argument names, so an error tells the
// caller which argument is missing or wrong.
func validateSessionReplayIDs(appID int, ids map[string]string) error {
	if appID < 1 {
		return fmt.Errorf("app_id is required and must be a positive integer")
	}
	for _, name := range []string{"faro_session_id", "recording_id"} {
		id, ok := ids[name]
		if !ok {
			continue
		}
		if id == "" {
			return fmt.Errorf("%s is required", name)
		}
		if !sessionReplayIDPattern.MatchString(id) {
			return fmt.Errorf("invalid %s %q: IDs hold letters, digits, - and _ only, up to 64 characters", name, id)
		}
	}
	return nil
}

type faroApp struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

const sessionReplayMaxAppNameChars = 100

// resolveFaroApp gives the app ID for an ID, a name, or neither when the stack has exactly one app. A name matches
// whole, ignoring case; failing that, it must be part of exactly one app name. When it does not resolve, the error
// lists the apps, so the caller can pick one.
func resolveFaroApp(ctx context.Context, appID int, appName string) (int, error) {
	appName = strings.TrimSpace(appName)
	if appID > 0 && appName == "" {
		return appID, nil
	}
	if len(appName) > sessionReplayMaxAppNameChars {
		return 0, fmt.Errorf("app_name is longer than %d characters", sessionReplayMaxAppNameChars)
	}
	body, err := faroGet(ctx, "/app", url.Values{}, sessionReplayManifestLimit)
	if err != nil {
		return 0, fmt.Errorf("list Faro apps: %w", err)
	}
	var apps []faroApp
	if err := json.Unmarshal(body, &apps); err != nil {
		return 0, fmt.Errorf("parse Faro apps: %w", err)
	}
	if len(apps) == 0 {
		return 0, fmt.Errorf("this stack has no Faro apps")
	}
	names := make([]string, len(apps))
	for i, app := range apps {
		names[i] = fmt.Sprintf("%s (app_id %d)", app.Name, app.ID)
	}
	available := strings.Join(names, ", ")

	if appName == "" {
		if appID > 0 {
			return appID, nil
		}
		if len(apps) == 1 {
			return apps[0].ID, nil
		}
		return 0, fmt.Errorf("app_id or app_name is required. Faro apps: %s", available)
	}
	var whole, partial []faroApp
	for _, app := range apps {
		switch lower, want := strings.ToLower(app.Name), strings.ToLower(appName); {
		case lower == want:
			whole = append(whole, app)
		case strings.Contains(lower, want):
			partial = append(partial, app)
		}
	}
	for _, found := range [][]faroApp{whole, partial} {
		if len(found) == 1 {
			return found[0].ID, nil
		}
		if len(found) > 1 {
			return 0, fmt.Errorf("app_name %q matches several apps: use app_id. Faro apps: %s", appName, available)
		}
	}
	return 0, fmt.Errorf("no Faro app is named %q. Faro apps: %s", appName, available)
}

// faroGet reads one JSON document of the Faro API through the plugin proxy.
func faroGet(ctx context.Context, path string, query url.Values, limit int64) ([]byte, error) {
	client, baseURL, err := newDSQueryHTTPClient(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+sessionReplayProxyPath+path+"?"+query.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readResponseBody(resp.Body, limit)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("no such recording: the Faro API returned 404")
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("the Faro API returned %d (is the Session Replay plugin installed and enabled?)", resp.StatusCode)
	}
	return body, nil
}

func getSessionReplay(ctx context.Context, args GetSessionReplayParams) (*mcp.CallToolResult, error) {
	appID, err := resolveFaroApp(ctx, args.AppID, args.AppName)
	if err != nil {
		return nil, err
	}
	args.AppID = appID
	if err := validateSessionReplayIDs(args.AppID, map[string]string{"faro_session_id": args.SessionID}); err != nil {
		return nil, err
	}
	appQuery := url.Values{"app_id": {strconv.Itoa(args.AppID)}}
	recordingID := args.RecordingID
	if recordingID != "" {
		if err := validateSessionReplayIDs(args.AppID, map[string]string{"recording_id": recordingID}); err != nil {
			return nil, err
		}
	} else {
		listQuery := url.Values{"app_id": {strconv.Itoa(args.AppID)}, "limit": {"1"}}
		body, err := faroGet(ctx, "/sessions/"+args.SessionID+"/recordings", listQuery, sessionReplayManifestLimit)
		if err != nil {
			return nil, err
		}
		var list faroRecordingList
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, fmt.Errorf("parse recordings: %w", err)
		}
		if len(list.Items) == 0 {
			return mcpgrafana.NewToolResultError(fmt.Sprintf("session %s has no finished recording", args.SessionID)), nil
		}
		recordingID = list.Items[0].ID
		if err := validateSessionReplayIDs(args.AppID, map[string]string{"recording_id": recordingID}); err != nil {
			return nil, fmt.Errorf("the Faro API returned an unusable recording ID: %w", err)
		}
	}

	body, err := faroGet(ctx, "/sessions/"+args.SessionID+"/recordings/"+recordingID+"/manifest", appQuery, sessionReplayManifestLimit)
	if err != nil {
		return nil, err
	}
	var manifest faroManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	view := SessionReplayView{Replay: SessionReplayManifest{
		AppID: args.AppID, SessionID: args.SessionID, RecordingID: recordingID,
		StartTS: manifest.StartTS, EndTS: manifest.EndTS,
	}}
	for _, s := range manifest.Segments {
		view.Replay.Segments = append(view.Replay.Segments, SessionReplaySegment{ID: s.ID, StartOffsetMS: s.StartOffsetMS, EndOffsetMS: s.EndOffsetMS})
	}
	text := fmt.Sprintf("Session %s has a recording %s from %s to %s, in %d segments.",
		args.SessionID, recordingID, manifest.StartTS, manifest.EndTS, len(view.Replay.Segments))
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, StructuredContent: view}, nil
}

func getSessionReplaySegment(ctx context.Context, args GetSessionReplaySegmentParams) (*mcp.CallToolResult, error) {
	if err := validateSessionReplayIDs(args.AppID, map[string]string{"faro_session_id": args.SessionID, "recording_id": args.RecordingID}); err != nil {
		return nil, err
	}
	if args.SegmentID < 0 {
		return nil, fmt.Errorf("segment_id must not be negative")
	}
	path := "/sessions/" + args.SessionID + "/recordings/" + args.RecordingID + "/segments/" + strconv.Itoa(args.SegmentID)
	body, err := faroGet(ctx, path, url.Values{"app_id": {strconv.Itoa(args.AppID)}}, sessionReplaySegmentLimitBytes)
	if err != nil {
		return nil, err
	}
	if !json.Valid(body) {
		return nil, fmt.Errorf("the Faro API returned a segment that is not JSON")
	}
	// The events go in the structured content for the App only. The text stays short, so the model never reads them.
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("Segment %d of the recording, for the replay view.", args.SegmentID)}},
		StructuredContent: json.RawMessage(body),
	}, nil
}

// withAppOnlyVisibility hides a tool from the model: only the App calls it (_meta.ui.visibility).
func withAppOnlyVisibility() mcpgrafana.ToolOption {
	return func(t *mcp.Tool) {
		if t.Meta == nil {
			t.Meta = mcp.Meta{}
		}
		ui, _ := t.Meta["ui"].(map[string]any)
		if ui == nil {
			ui = map[string]any{}
		}
		ui["visibility"] = []string{"app"}
		t.Meta["ui"] = ui
	}
}

var GetSessionReplay = mcpgrafana.MustTool(
	"get_session_replay",
	"Find the recording of a Frontend Observability (Faro) session from its app ID and session ID, and give the replay view of the Grafana App its segments. Needs the Session Replay plugin.",
	getSessionReplay,
	mcpgrafana.WithTitleAnnotation("Get a session replay"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(),
)

var GetSessionReplaySegment = mcpgrafana.MustTool(
	"get_session_replay_segment",
	"For the replay view of the Grafana App only: read the events of one segment of a session recording.",
	getSessionReplaySegment,
	mcpgrafana.WithTitleAnnotation("Get a session replay segment"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(),
	withAppOnlyVisibility(),
)
