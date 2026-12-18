//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"
	"unicode/utf8"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	vizcontract "github.com/grafana/viz-contract"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Source test of the viz contract (fixtures.8). The sets come from github.com/grafana/viz-contract, at the version
// in go.mod.

var vizFixtures = vizcontract.Fixtures()

// vizSourceFixtures gives the fixture sets for the Source: the ones with a response.json.
func vizSourceFixtures(t *testing.T) []string {
	t.Helper()
	entries, err := fs.ReadDir(vizFixtures, ".")
	require.NoError(t, err)
	var dirs []string
	for _, e := range entries {
		if _, err := fs.Stat(vizFixtures, path.Join(e.Name(), "response.json")); err == nil {
			dirs = append(dirs, e.Name())
		}
	}
	require.NotEmpty(t, dirs)
	return dirs
}

func readFixtureJSON(t *testing.T, dir, name string, into any) bool {
	t.Helper()
	data, err := fs.ReadFile(vizFixtures, path.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, into))
	return true
}

// roundExpectedIntervals rounds the expected intervalMs of each query whose arguments have none, as the Source does
// (dsIntervalMs). The fixtures follow tool.12, which asks for the unrounded range divided by maxDataPoints
// (grafana/viz-contract#104).
func roundExpectedIntervals(t *testing.T, args json.RawMessage, want map[string]any) {
	t.Helper()
	var a struct {
		Queries []map[string]any `json:"queries"`
	}
	require.NoError(t, json.Unmarshal(args, &a))
	queries, _ := want["queries"].([]any)
	for i, q := range queries {
		q := q.(map[string]any)
		if i < len(a.Queries) && a.Queries[i]["intervalMs"] != nil {
			continue
		}
		if ms, ok := q["intervalMs"].(float64); ok {
			q["intervalMs"] = grafanaRoundInterval(ms)
		}
	}
}

// adjustExpectedAlternatives changes the expected alternatives of a set:
//   - It removes the charts of vizHeldCharts, which the Source leaves out.
//   - With a unit in the arguments, it adds the unit to an alternative that has no fieldConfig. tool.23 makes each
//     alternative as in tool.22, but the fixtures of the gauge and stat alternatives leave the unit out
//     (grafana/viz-contract#103).
func adjustExpectedAlternatives(t *testing.T, args json.RawMessage, want map[string]any) {
	t.Helper()
	alternatives, ok := want["alternatives"].([]any)
	if !ok {
		return
	}
	alternatives = slices.DeleteFunc(alternatives, func(alt any) bool {
		return vizHeldCharts[alt.(map[string]any)["chart"].(string)]
	})
	var a struct{ Unit string }
	require.NoError(t, json.Unmarshal(args, &a))
	for _, alt := range alternatives {
		panel := alt.(map[string]any)["panel"].(map[string]any)
		if a.Unit != "" && panel["fieldConfig"] == nil {
			panel["fieldConfig"] = map[string]any{"defaults": map[string]any{"unit": a.Unit}}
		}
	}
	want["alternatives"] = alternatives
}

// checkDataLines checks the data lines of a set against data-lines.json. A set with no file gets none (fixtures.42).
func checkDataLines(t *testing.T, dir string, got *mcp.CallToolResult) {
	t.Helper()
	var want []string
	readFixtureJSON(t, dir, "data-lines.json", &want)
	var lines []string
	if result, ok := got.StructuredContent.(*QueryDatasourceResult); ok {
		lines = result.AppDataLines()
	}
	if len(want) == 0 {
		assert.Empty(t, lines, "a set with no data lines gets none")
		return
	}
	assert.Equal(t, want, lines)
}

// Fixture sets of contract rules that query_datasource does not follow yet, with the issue that adds them.
var vizPendingFixtures = map[string]string{
	// tool.81 to tool.84, save.83: the preset argument.
	"options":               "https://github.com/grafana/mcp-grafana/issues/1919",
	"options-invalid":       "https://github.com/grafana/mcp-grafana/issues/1919",
	"options-list":          "https://github.com/grafana/mcp-grafana/issues/1919",
	"options-list-advanced": "https://github.com/grafana/mcp-grafana/issues/1919",
	"options-stale":         "https://github.com/grafana/mcp-grafana/issues/1919",
	"save-invalid-options":  "https://github.com/grafana/mcp-grafana/issues/1919",
}

// skipPendingFixture skips a test of a set of vizPendingFixtures.
func skipPendingFixture(t *testing.T, set string) {
	t.Helper()
	if issue, ok := vizPendingFixtures[set]; ok {
		t.Skip(issue)
	}
}

// debugLinePrefix is the start of a debug line of the Source: the four keys of tool.61, in order.
var debugLinePrefix = regexp.MustCompile(`^ts=\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z level=(debug|info|warn|error) part=source msg=`)

// numberValues gives each value of a number field of the frames of a response, as JSON.stringify writes it.
func numberValues(t *testing.T, body json.RawMessage) []string {
	t.Helper()
	var response struct {
		Results map[string]vizResult `json:"results"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	var values []string
	for _, r := range response.Results {
		for _, f := range r.Frames {
			var frame struct {
				Schema struct {
					Fields []struct{ Type string } `json:"fields"`
				} `json:"schema"`
				Data struct {
					Values [][]any `json:"values"`
				} `json:"data"`
			}
			raw, err := json.Marshal(f)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &frame))
			for i, field := range frame.Schema.Fields {
				if field.Type != "number" || i >= len(frame.Data.Values) {
					continue
				}
				for _, v := range frame.Data.Values[i] {
					if n, ok := v.(float64); ok {
						values = append(values, strconv.FormatFloat(n, 'f', -1, 64))
					}
				}
			}
		}
	}
	return values
}

// checkDebugLines checks the debug lines of a set (fixtures.43).
func checkDebugLines(t *testing.T, dir string, args, responseBody json.RawMessage, lines []string) {
	t.Helper()
	if !wantsVizDebug(args) {
		assert.Empty(t, lines, "a call with no debug gets no debug lines")
		return
	}
	require.NotEmpty(t, lines)
	assert.LessOrEqual(t, len(lines), maxDebugLines)
	values := numberValues(t, responseBody)
	for _, line := range lines {
		assert.Regexp(t, debugLinePrefix, line)
		assert.LessOrEqual(t, utf8.RuneCountInString(line), maxDebugLineChars)
		assert.NotContains(t, line, "\n")
		if dir == "debug" {
			for _, v := range values {
				assert.NotContains(t, line, v, "tool.62: a debug line has no value of the data")
			}
		}
	}
	if dir == "debug" {
		require.NotEmpty(t, values, "the set has number values to look for")
	}
}

func TestQueryDatasourceConformance(t *testing.T) {
	useFixtureChartOptions(t)
	for _, dir := range vizSourceFixtures(t) {
		t.Run(dir, func(t *testing.T) {
			skipPendingFixture(t, dir)
			var args json.RawMessage
			var meta struct{ Now, CapturedAt int64 }
			var response struct {
				Status int             `json:"status"`
				Body   json.RawMessage `json:"body"`
			}
			var want struct {
				IsError bool              `json:"isError"`
				Content []mcp.TextContent `json:"content"`
			}
			var wantResult map[string]any
			require.True(t, readFixtureJSON(t, dir, "args.json", &args))
			require.True(t, readFixtureJSON(t, dir, "meta.json", &meta))
			require.True(t, readFixtureJSON(t, dir, "response.json", &response))
			require.True(t, readFixtureJSON(t, dir, "result.json", &wantResult))
			require.True(t, readFixtureJSON(t, dir, "result.json", &want))
			if chart, _ := wantResult["chart"].(string); vizHeldCharts[chart] {
				t.Skipf("the pinned Renderer does not draw %s", chart)
			}
			var wantRequest map[string]any
			hasRequest := readFixtureJSON(t, dir, "request.json", &wantRequest)

			// The clock gives now of meta.json for the range, and capturedAt of meta.json for the response.
			times := []int64{meta.Now, meta.CapturedAt}
			dsNow = func() time.Time {
				defer func() { times = times[min(1, len(times)-1):] }()
				return time.UnixMilli(times[0])
			}
			t.Cleanup(func() { dsNow = time.Now })

			var posted map[string]any
			grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				require.NoError(t, json.Unmarshal(body, &posted))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(response.Status)
				_, _ = w.Write(response.Body)
			}))
			t.Cleanup(grafana.Close)
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
			ctx, log := withVizDebugLog(ctx)
			got, err := QueryDatasource.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Name: "query_datasource", Arguments: args,
			}})

			// tool.16 allows one tool error for the whole call too, but this Source gives partial results, so a set with
			// a status other than 200 must match its result.
			require.NoError(t, err)
			if hasRequest {
				roundExpectedIntervals(t, args, wantRequest)
				assert.Equal(t, wantRequest, posted, "the request body")
			}
			checkDebugLines(t, dir, args, response.Body, log.lines())
			checkDataLines(t, dir, got)
			if want.IsError {
				require.True(t, got.IsError)
				require.Len(t, got.Content, 1)
				assert.Equal(t, want.Content[0].Text, got.Content[0].(*mcp.TextContent).Text)
				return
			}
			require.False(t, got.IsError, got.Content[0].(*mcp.TextContent).Text)
			body, err := json.Marshal(got.StructuredContent)
			require.NoError(t, err)
			var gotResult map[string]any
			require.NoError(t, json.Unmarshal(body, &gotResult))
			// fixtures.8: grafanaUrl and save are not compared.
			for _, key := range []string{"grafanaUrl", "save"} {
				delete(wantResult, key)
				delete(gotResult, key)
			}
			adjustExpectedAlternatives(t, args, wantResult)
			assert.Equal(t, wantResult, gotResult)
		})
	}
}
