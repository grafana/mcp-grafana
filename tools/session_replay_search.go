package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/internal/datasource"
)

const (
	sessionReplayRecordingStartedEvent = "faro.session_recording.started"
	sessionReplayDefaultLookback       = 24 * time.Hour
	sessionReplaySearchDefaultLimit    = 10
	sessionReplaySearchMaxLimit        = 25
	// A recording of a few seconds shows nothing, so a search skips it unless the caller asks for it.
	sessionReplayDefaultMinSeconds = 5
	// The most sessions that one search checks against the Faro API, and how many checks run at once.
	sessionReplayMaxCandidates = 60
	sessionReplayCheckParallel = 6
)

var sessionIDInLogLine = regexp.MustCompile(`(?:^|\s)session_id="?([A-Za-z0-9_-]{1,64})"?(?:\s|$)`)

type FindSessionReplaysParams struct {
	AppID              int                   `json:"app_id,omitempty" jsonschema:"description=The Faro app ID. Give this or app_name. Omit both when the stack has only one app."`
	AppName            string                `json:"app_name,omitempty" jsonschema:"description=The name of the Faro app\\, for example 'Oak and Hearth'. Case does not matter."`
	DatasourceUID      string                `json:"datasourceUid,omitempty" jsonschema:"description=The UID of the Loki datasource that stores the Faro events. Omit it when the stack has exactly one Loki datasource."`
	StartRFC3339       string                `json:"startRfc3339,omitempty" jsonschema:"description=Optionally\\, the start of the search in RFC3339 format (default: 24 hours before the end)"`
	EndRFC3339         string                `json:"endRfc3339,omitempty" jsonschema:"description=Optionally\\, the end of the search in RFC3339 format (default: now)"`
	Limit              int                   `json:"limit,omitempty" jsonschema:"default=10,description=The most sessions to return (default 10\\, at most 25)"`
	MinDurationSeconds *int                  `json:"minDurationSeconds,omitempty" jsonschema:"description=Skip recordings shorter than this (default 5)"`
	Filters            []SessionReplayFilter `json:"filters,omitempty" jsonschema:"description=Optionally\\, conditions that every session must meet\\, as in the filters of the Frontend Observability sessions page. All conditions apply (AND)."`
}

// SessionReplayFilter is one condition on a field of the session's Faro events, such as browser_name = Chrome.
type SessionReplayFilter struct {
	Key      string `json:"key" jsonschema:"required,description=A session-wide field. Its name starts with one of: sdk_\\, app_\\, user_\\, session_\\, page_\\, view_\\, browser_\\, device_\\, os_\\, geo_\\, k6_. For example browser_name\\, browser_os\\, os_name\\, page_url\\, user_id\\, app_version\\, app_environment."`
	Operator string `json:"operator,omitempty" jsonschema:"description=How to compare: one of = (equals\\, the default)\\, !=\\, =~ (regular expression that must match the whole value)\\, !~\\, >\\, <\\, >= or <=. The last four need a number."`
	Value    string `json:"value" jsonschema:"required,description=The value to compare with"`
}

type SessionReplayMatch struct {
	AppID           int     `json:"app_id"`
	FaroSessionID   string  `json:"faro_session_id"`
	RecordingID     string  `json:"recording_id"`
	StartTS         string  `json:"start_ts"`
	EndTS           string  `json:"end_ts"`
	DurationSeconds float64 `json:"duration_seconds"`
	// GrafanaURL opens the session in the Frontend Observability app, where the replay also plays.
	GrafanaURL string `json:"grafana_url,omitempty"`
}

type FindSessionReplaysResult struct {
	Sessions        []SessionReplayMatch `json:"sessions"`
	SessionsChecked int                  `json:"sessionsChecked"`
	Note            string               `json:"note,omitempty"`
	// Tip tells the model how to present the sessions.
	Tip string `json:"tip,omitempty"`
}

const sessionReplayResultTip = "Show these sessions to the user as a table with the columns Session (faro_session_id), Started (start_ts) and " +
	"Duration (duration_seconds, as minutes and seconds). Then ask the user which session they would like to render. " +
	"When they choose one, call render_grafana_app with toolName get_session_replay and the app_id, faro_session_id " +
	"and recording_id of that row."

// sessionsWithRecordingStarted lists the IDs of sessions whose recording started in the range, newest first.
// A variable, so tests can run the search without a Loki datasource.
var sessionsWithRecordingStarted = func(ctx context.Context, appID int, datasourceUID, start, end, filterClause string) ([]string, error) {
	logql := fmt.Sprintf(`{app_id="%d", kind="event"} |= "%s"`, appID, sessionReplayRecordingStartedEvent)
	if filterClause != "" {
		logql += fmt.Sprintf(` | logfmt | event_name="%s"%s`, sessionReplayRecordingStartedEvent, filterClause)
	}
	res, err := queryLokiLogs(ctx, QueryLokiLogsParams{
		DatasourceUID: datasourceUID, LogQL: logql, StartRFC3339: start, EndRFC3339: end,
		Limit: 100, Direction: "backward",
	})
	if err != nil {
		return nil, err
	}
	lines := make([]string, 0, len(res.Data))
	for _, entry := range res.Data {
		lines = append(lines, entry.Line)
	}
	return sessionIDsFromLines(lines), nil
}

// sessionIDsFromLines reads the session_id of each Faro log line. It keeps the order and drops repeats.
func sessionIDsFromLines(lines []string) []string {
	seen := map[string]bool{}
	var ids []string
	for _, line := range lines {
		match := sessionIDInLogLine.FindStringSubmatch(line)
		if match == nil || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		ids = append(ids, match[1])
	}
	return ids
}

// Keys that hold the same value for a whole session, as in the sessions page of Frontend Observability.
var sessionFilterKeyPrefixes = []string{"sdk_", "app_", "user_", "session_", "page_", "view_", "browser_", "device_", "os_", "geo_", "k6_"}

var (
	sessionFilterKeyPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	sessionFilterNumber     = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$`)
	// LogQL reads these words as syntax, so a label of that name cannot be filtered.
	sessionFilterReserved = map[string]bool{"and": true, "or": true, "unless": true, "bool": true, "by": true, "without": true, "on": true,
		"ignoring": true, "group_left": true, "group_right": true, "offset": true, "json": true, "logfmt": true, "regexp": true,
		"pattern": true, "unpack": true, "unwrap": true, "line_format": true, "label_format": true, "decolorize": true, "drop": true, "keep": true}
)

const (
	sessionFilterMaxCount      = 10
	sessionFilterMaxValueChars = 500
)

// sessionFilterClause turns the filters into LogQL label-filter stages, each starting with " | ". A filter that cannot
// be applied is an error, so a search never returns sessions that ignore a condition the caller asked for.
func sessionFilterClause(filters []SessionReplayFilter) (string, error) {
	if len(filters) > sessionFilterMaxCount {
		return "", fmt.Errorf("at most %d filters are allowed", sessionFilterMaxCount)
	}
	var clause strings.Builder
	for _, f := range filters {
		if !sessionFilterKeyPattern.MatchString(f.Key) || sessionFilterReserved[strings.ToLower(f.Key)] {
			return "", fmt.Errorf("filter key %q is not a usable field name", f.Key)
		}
		if !slices.ContainsFunc(sessionFilterKeyPrefixes, func(prefix string) bool { return strings.HasPrefix(f.Key, prefix) }) {
			return "", fmt.Errorf("filter key %q is not a session-wide field: its name must start with one of %s", f.Key, strings.Join(sessionFilterKeyPrefixes, ", "))
		}
		if len(f.Value) > sessionFilterMaxValueChars {
			return "", fmt.Errorf("the value of filter %q is longer than %d characters", f.Key, sessionFilterMaxValueChars)
		}
		operator := f.Operator
		if operator == "" {
			operator = "="
		}
		switch operator {
		case "=", "!=", "=~", "!~":
			if strings.ContainsAny(f.Value, "\x00\n\r") {
				return "", fmt.Errorf("the value of filter %q has a control character", f.Key)
			}
			escaped := strings.ReplaceAll(strings.ReplaceAll(f.Value, `\`, `\\`), `"`, `\"`)
			fmt.Fprintf(&clause, ` | %s %s "%s"`, f.Key, operator, escaped)
		case ">", "<", ">=", "<=":
			value := strings.TrimSpace(f.Value)
			if !sessionFilterNumber.MatchString(value) {
				return "", fmt.Errorf("filter %q: %s needs a number, got %q", f.Key, operator, f.Value)
			}
			fmt.Fprintf(&clause, ` | %s %s %s`, f.Key, operator, value)
		default:
			return "", fmt.Errorf("filter %q has an unknown operator %q: use =, !=, =~, !~, >, <, >= or <=", f.Key, operator)
		}
	}
	return clause.String(), nil
}

// defaultLokiDatasourceUID picks the one Loki datasource of the stack, or says which UIDs to choose from.
func defaultLokiDatasourceUID(ctx context.Context) (string, error) {
	list, err := datasource.List(ctx)
	if err != nil {
		return "", err
	}
	var uids []string
	for _, ds := range list {
		if ds.Type == "loki" {
			uids = append(uids, ds.UID)
		}
	}
	switch len(uids) {
	case 0:
		return "", fmt.Errorf("no Loki datasource found: give datasourceUid")
	case 1:
		return uids[0], nil
	default:
		return "", fmt.Errorf("the stack has several Loki datasources (%s): give datasourceUid", strings.Join(uids, ", "))
	}
}

func findSessionReplays(ctx context.Context, args FindSessionReplaysParams) (*FindSessionReplaysResult, error) {
	appID, err := resolveFaroApp(ctx, args.AppID, args.AppName)
	if err != nil {
		return nil, err
	}
	args.AppID = appID
	limit := args.Limit
	if limit <= 0 {
		limit = sessionReplaySearchDefaultLimit
	}
	if limit > sessionReplaySearchMaxLimit {
		limit = sessionReplaySearchMaxLimit
	}
	minSeconds := sessionReplayDefaultMinSeconds
	if args.MinDurationSeconds != nil {
		minSeconds = max(*args.MinDurationSeconds, 0)
	}
	end := time.Now()
	if args.EndRFC3339 != "" {
		parsed, err := time.Parse(time.RFC3339, args.EndRFC3339)
		if err != nil {
			return nil, fmt.Errorf("endRfc3339 must be in RFC3339 format: %w", err)
		}
		end = parsed
	}
	start := end.Add(-sessionReplayDefaultLookback)
	if args.StartRFC3339 != "" {
		parsed, err := time.Parse(time.RFC3339, args.StartRFC3339)
		if err != nil {
			return nil, fmt.Errorf("startRfc3339 must be in RFC3339 format: %w", err)
		}
		start = parsed
	}
	if !start.Before(end) {
		return nil, fmt.Errorf("startRfc3339 must be before endRfc3339")
	}

	filterClause, err := sessionFilterClause(args.Filters)
	if err != nil {
		return nil, err
	}
	uid := args.DatasourceUID
	if uid == "" {
		var err error
		if uid, err = defaultLokiDatasourceUID(ctx); err != nil {
			return nil, err
		}
	}
	candidates, err := sessionsWithRecordingStarted(ctx, args.AppID, uid, start.Format(time.RFC3339), end.Format(time.RFC3339), filterClause)
	if err != nil {
		return nil, fmt.Errorf("search for sessions: %w", err)
	}
	if len(candidates) > sessionReplayMaxCandidates {
		candidates = candidates[:sessionReplayMaxCandidates]
	}

	result := &FindSessionReplaysResult{Sessions: []SessionReplayMatch{}}
	// Check the candidates in order, a few at a time, and stop once enough have a usable recording.
	for from := 0; from < len(candidates) && len(result.Sessions) < limit; from += sessionReplayCheckParallel {
		batch := candidates[from:min(from+sessionReplayCheckParallel, len(candidates))]
		found := make([]*SessionReplayMatch, len(batch))
		var wg sync.WaitGroup
		for i, sessionID := range batch {
			wg.Add(1)
			go func() {
				defer wg.Done()
				found[i] = latestRecording(ctx, args.AppID, sessionID, float64(minSeconds))
			}()
		}
		wg.Wait()
		result.SessionsChecked += len(batch)
		for _, match := range found {
			if match != nil && len(result.Sessions) < limit {
				result.Sessions = append(result.Sessions, *match)
			}
		}
	}
	if len(result.Sessions) > 0 {
		result.Tip = sessionReplayResultTip
		if base, err := grafanaBaseURLFromContext(ctx); err == nil {
			for i := range result.Sessions {
				m := &result.Sessions[i]
				m.GrafanaURL = fmt.Sprintf("%s/a/grafana-kowalski-app/apps/%d/sessions/%s", base, m.AppID, m.FaroSessionID)
			}
		}
	}
	switch {
	case len(candidates) == 0 && len(args.Filters) > 0:
		result.Note = "No session that started a recording in this range meets the filters. Loosen the filters or widen the time range."
	case len(candidates) == 0:
		result.Note = "No session started a recording in this range. Widen the time range."
	case len(result.Sessions) == 0:
		result.Note = fmt.Sprintf("None of the %d sessions checked has a finished recording of at least %d seconds. Lower minDurationSeconds, loosen the filters, or widen the time range.", result.SessionsChecked, minSeconds)
	}
	return result, nil
}

// latestRecording returns the newest finished recording of a session if it is long enough, and nil otherwise.
func latestRecording(ctx context.Context, appID int, sessionID string, minSeconds float64) *SessionReplayMatch {
	body, err := faroGet(ctx, "/sessions/"+sessionID+"/recordings",
		url.Values{"app_id": {strconv.Itoa(appID)}, "limit": {"1"}}, sessionReplayManifestLimit)
	if err != nil {
		return nil
	}
	var list faroRecordingList
	if json.Unmarshal(body, &list) != nil || len(list.Items) == 0 {
		return nil
	}
	item := list.Items[0]
	if !sessionReplayIDPattern.MatchString(item.ID) {
		return nil
	}
	started, errStart := time.Parse(time.RFC3339Nano, item.StartTS)
	ended, errEnd := time.Parse(time.RFC3339Nano, item.EndTS)
	if errStart != nil || errEnd != nil {
		return nil
	}
	seconds := ended.Sub(started).Seconds()
	if seconds < minSeconds {
		return nil
	}
	return &SessionReplayMatch{
		AppID: appID, FaroSessionID: sessionID, RecordingID: item.ID,
		StartTS: item.StartTS, EndTS: item.EndTS, DurationSeconds: float64(int(seconds*10)) / 10,
	}
}

var FindSessionReplays = mcpgrafana.MustTool(
	"find_session_replays",
	"Find Frontend Observability (Faro) sessions that have a finished recording, newest first, with the length of each recording. Searches the Faro events in Loki for one app and time range (default: the last 24 hours), then checks each session's recording. Skips recordings shorter than 5 seconds unless minDurationSeconds says otherwise. The optional filters narrow the sessions by session-wide fields such as browser_name, os_name, page_url or user_id, as on the sessions page. Each result carries the app_id and faro_session_id that a replay needs.",
	findSessionReplays,
	mcpgrafana.WithTitleAnnotation("Find session replays"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)
