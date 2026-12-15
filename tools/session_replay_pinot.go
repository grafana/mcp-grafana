package tools

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/grafana/mcp-grafana/v2/internal/datasource"
)

const (
	pinotDatasourceType = "startree-pinot-datasource"
	// The table that Frontend Observability reads its events from when it uses Pinot.
	pinotEventsTable = "faro_pinot_events_v2"
	// The most sessions that one search reads from a datasource. It matches the Loki search.
	sessionSearchMaxRows = 100
)

// sessionSearchSource is a datasource that a session search reads the Faro events from.
type sessionSearchSource struct {
	Type string // pinotDatasourceType or "loki"
	UID  string
}

var pinotColumnPattern = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)

// pinotColumnForFilterKey turns a session field name as the sessions page writes it (browser_name) into the Pinot column
// (browserName). The caller has already checked that the key is a plain name with a session-wide prefix, so the
// column holds only letters and digits and is safe to place in SQL.
func pinotColumnForFilterKey(key string) (string, bool) {
	parts := strings.Split(key, "_")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	column := strings.Join(parts, "")
	return column, pinotColumnPattern.MatchString(column)
}

func pinotStringLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// pinotSessionFilterClause turns the filters into SQL conditions, each starting with " AND ". A filter that cannot be
// applied is an error, so a search never returns sessions that ignore a condition the caller asked for.
func pinotSessionFilterClause(filters []SessionReplayFilter) (string, error) {
	if len(filters) > sessionFilterMaxCount {
		return "", fmt.Errorf("at most %d filters are allowed", sessionFilterMaxCount)
	}
	var clause strings.Builder
	for _, f := range filters {
		if !sessionFilterKeyPattern.MatchString(f.Key) {
			return "", fmt.Errorf("filter key %q is not a usable field name", f.Key)
		}
		if !slices.ContainsFunc(sessionFilterKeyPrefixes, func(prefix string) bool { return strings.HasPrefix(f.Key, prefix) }) {
			return "", fmt.Errorf("filter key %q is not a session-wide field: its name must start with one of %s", f.Key, strings.Join(sessionFilterKeyPrefixes, ", "))
		}
		column, ok := pinotColumnForFilterKey(f.Key)
		if !ok {
			return "", fmt.Errorf("filter key %q is not a field name that Pinot can filter on", f.Key)
		}
		if len(f.Value) > sessionFilterMaxValueChars {
			return "", fmt.Errorf("the value of filter %q is longer than %d characters", f.Key, sessionFilterMaxValueChars)
		}
		if strings.ContainsAny(f.Value, "\x00\n\r") {
			return "", fmt.Errorf("the value of filter %q has a control character", f.Key)
		}
		operator := f.Operator
		if operator == "" {
			operator = "="
		}
		literal := pinotStringLiteral(f.Value)
		switch operator {
		case "=":
			fmt.Fprintf(&clause, " AND %s = %s", column, literal)
		case "!=":
			fmt.Fprintf(&clause, " AND %s <> %s", column, literal)
		case "=~", "!~":
			// REGEXP_LIKE finds a match anywhere, so anchor it: the filter must match the whole value.
			pattern := pinotStringLiteral("^(?:" + f.Value + ")$")
			not := ""
			if operator == "!~" {
				not = "NOT "
			}
			fmt.Fprintf(&clause, " AND %sREGEXP_LIKE(%s, %s)", not, column, pattern)
		case ">", "<", ">=", "<=":
			return "", fmt.Errorf("filter %q: the Pinot backend does not support the %s operator", f.Key, operator)
		default:
			return "", fmt.Errorf("filter %q has an unknown operator %q: use =, !=, =~ or !~", f.Key, operator)
		}
	}
	return clause.String(), nil
}

// pinotSessionsSQL is the query for the sessions that started a recording in the range, newest first.
func pinotSessionsSQL(appID int, start, end time.Time, filterClause string) string {
	return fmt.Sprintf(`SELECT sessionId AS session_id, MIN("timestamp") AS ts FROM %s `+
		`WHERE appId = %d AND "timestamp" >= %d AND "timestamp" < %d AND eventName = %s%s `+
		`GROUP BY sessionId ORDER BY ts DESC LIMIT %d`,
		pinotEventsTable, appID, start.UnixMilli(), end.UnixMilli(), pinotStringLiteral(sessionReplayRecordingStartedEvent), filterClause, sessionSearchMaxRows)
}

// sessionsWithRecordingStartedPinot lists the IDs of sessions whose recording started in the range, newest first, from
// the Pinot datasource. A variable, so tests can run the search without a Pinot datasource.
var sessionsWithRecordingStartedPinot = func(ctx context.Context, appID int, datasourceUID string, start, end time.Time, filterClause string) ([]string, error) {
	client, baseURL, err := newDSQueryHTTPClient(ctx)
	if err != nil {
		return nil, err
	}
	payload := dsQueryPayload(start, end, map[string]interface{}{
		"refId":       "A",
		"datasource":  map[string]interface{}{"uid": datasourceUID, "type": pinotDatasourceType},
		"queryType":   "PinotQL",
		"editorMode":  "Code",
		"displayType": "TABLE",
		"tableName":   pinotEventsTable,
		"pinotQlCode": pinotSessionsSQL(appID, start, end, filterClause),
	})
	resp, err := doDSQuery(ctx, client, baseURL, payload)
	if err != nil {
		return nil, err
	}
	_, rows, err := framesToTabularRows(resp)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var ids []string
	for _, row := range rows {
		id, _ := row["session_id"].(string)
		if !sessionReplayIDPattern.MatchString(id) || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

// resolveSessionSearchSources lists the datasources that a search reads from, in the order to try them. A named
// datasource gives a list of one. Otherwise the list holds every Pinot datasource, then every Loki datasource, because
// the stack does not say which of them holds the Faro events. It is a variable, so tests can run a search without a
// Grafana API.
var resolveSessionSearchSources = func(ctx context.Context, datasourceUID string) ([]sessionSearchSource, error) {
	list, err := datasource.List(ctx)
	if err != nil {
		return nil, err
	}
	supported := []string{pinotDatasourceType, "loki"}
	var sources []sessionSearchSource
	for _, dsType := range supported {
		for _, ds := range list {
			if ds.Type == dsType && (datasourceUID == "" || ds.UID == datasourceUID) {
				sources = append(sources, sessionSearchSource{Type: dsType, UID: ds.UID})
			}
		}
	}
	switch {
	case len(sources) > 0:
		return sources, nil
	case datasourceUID != "":
		return nil, fmt.Errorf("datasource %q was not found, or it is not a Loki or Pinot datasource", datasourceUID)
	default:
		return nil, fmt.Errorf("no Loki or Pinot datasource found: give datasourceUid")
	}
}
