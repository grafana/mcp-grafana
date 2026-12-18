package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend/gtime"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// parseUnixNanoBound recognizes the scale used by current Loki timestamps.
// Smaller integers retain the existing gtime interpretation as milliseconds.
func parseUnixNanoBound(value string) (time.Time, bool) {
	const minUnixNanoMagnitude = 100_000_000_000_000_000
	ns, err := strconv.ParseInt(value, 10, 64)
	if err != nil || (ns > -minUnixNanoMagnitude && ns < minUnixNanoMagnitude) {
		return time.Time{}, false
	}
	return time.Unix(0, ns).UTC(), true
}

// timeParamHint returns the canonical phrase appended to time-parameter parse
// errors. It warns callers that naive timestamps (no timezone offset) are
// interpreted as UTC by the server, and suggests including an explicit offset
// like '-05:00' or using the relative 'now-Xh' syntax accepted by gtime.
func timeParamHint() string {
	return "Timestamps without a timezone offset are interpreted as UTC; include an offset like '-05:00' or use relative syntax like 'now-1h'"
}

// parseStartTime parses start time strings in various formats.
// Supports: "now", "now-Xs/m/h/d/w", RFC3339, ISO dates, and Unix timestamps.
func parseStartTime(timeStr string) (time.Time, error) {
	if timeStr == "" {
		return time.Time{}, nil
	}
	if t, ok := parseUnixNanoBound(timeStr); ok {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, timeStr); err == nil {
		return t, nil
	}

	tr := gtime.TimeRange{
		From: timeStr,
		Now:  time.Now(),
	}
	t, err := tr.ParseFrom()
	if err != nil {
		return time.Time{}, fmt.Errorf("%w. %s", err, timeParamHint())
	}
	return t, nil
}

// parseEndTime parses end time strings in various formats.
// For end times, date-only strings resolve to end of day rather than start.
func parseEndTime(timeStr string) (time.Time, error) {
	if timeStr == "" {
		return time.Time{}, nil
	}
	if t, ok := parseUnixNanoBound(timeStr); ok {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, timeStr); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.DateOnly, timeStr); err == nil {
		// Match gtime's rounding for "now/d", which ends at 23:59:59.999.
		return t.AddDate(0, 0, 1).Add(-time.Millisecond), nil
	}

	tr := gtime.TimeRange{
		To:  timeStr,
		Now: time.Now(),
	}
	t, err := tr.ParseTo()
	if err != nil {
		return time.Time{}, fmt.Errorf("%w. %s", err, timeParamHint())
	}
	return t, nil
}

// resolveTimeRange resolves optional start and end strings for datasource
// queries. A missing end defaults to now and a missing start to one hour
// before the end, so an end-only range never starts after it.
func resolveTimeRange(start, end string) (time.Time, time.Time, error) {
	to := time.Now()
	if end != "" {
		parsed, err := parseEndTime(end)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("parsing end time: %w", err)
		}
		if !parsed.IsZero() {
			to = parsed
		}
	}
	from := to.Add(-time.Hour)
	if start != "" {
		parsed, err := parseStartTime(start)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("parsing start time: %w", err)
		}
		if !parsed.IsZero() {
			from = parsed
		}
	}
	return from, to, nil
}

// defaultWindowNote tells the caller that an empty result covered only the
// default hour before end (now unless given), so it is not read as "this data does not exist". startArg
// names the tool's start-time argument.
func defaultWindowNote(startArg string) string {
	return fmt.Sprintf("No results in the default time range, the hour before end. Pass %s (e.g. 'now-24h') to search further back.", startArg)
}

// withDefaultWindowNote wraps a listing handler so that an empty result from
// the default time range carries defaultWindowNote. defaulted reports whether
// the call left the start time unset.
func withDefaultWindowNote[T any](list func(context.Context, T) ([]string, error), startArg string, defaulted func(T) bool) func(context.Context, T) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, args T) (*mcp.CallToolResult, error) {
		values, err := list(ctx, args)
		if err != nil {
			return nil, err
		}
		out, err := json.Marshal(values)
		if err != nil {
			return nil, err
		}
		result := mcpgrafana.NewToolResultText(string(out))
		if len(values) == 0 && defaulted(args) {
			result.Content = append(result.Content, &mcp.TextContent{Text: defaultWindowNote(startArg)})
		}
		return result, nil
	}
}
