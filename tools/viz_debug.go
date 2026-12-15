package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var maxDebugLines, maxDebugLineChars = mustLoadDebugLimits()

func mustLoadDebugLimits() (int, int) {
	var constants map[string]struct {
		Value any `json:"value"`
	}
	mustReadVizRegistry("constants.json", &constants)
	lines, _ := constants["maxDebugLines"].Value.(float64)
	chars, _ := constants["maxDebugLineChars"].Value.(float64)
	if lines < 1 || chars < 2 {
		panic(fmt.Sprintf("constants.json: maxDebugLines %v or maxDebugLineChars %v is too small", lines, chars))
	}
	return int(lines), int(chars)
}

// vizDebugLog holds the log entries of the Source for one call of render_grafana_app (tool.60, tool.63).
type vizDebugLog struct {
	mu      sync.Mutex
	entries []string
}

type vizDebugKey struct{}

// withVizDebugLog gives the Source a log for its entries. The Source writes to it only with debug true (tool.59).
func withVizDebugLog(ctx context.Context) (context.Context, *vizDebugLog) {
	log := &vizDebugLog{}
	return context.WithValue(ctx, vizDebugKey{}, log), log
}

func vizDebugLogFrom(ctx context.Context) *vizDebugLog {
	log, _ := ctx.Value(vizDebugKey{}).(*vizDebugLog)
	return log
}

// add writes one entry in logfmt, with the four keys of tool.61 first. Callers pass no value of the data and no name
// of the data source (tool.62): counts, durations, chart names and codes only.
func (l *vizDebugLog) add(level, msg string, pairs ...string) {
	if l == nil {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ts=%s level=%s part=source msg=%s", time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), level, logfmtQuote(msg))
	for i := 0; i+1 < len(pairs); i += 2 {
		fmt.Fprintf(&b, " %s=%s", pairs[i], logfmtValue(pairs[i+1]))
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, b.String())
}

// lines gives the newest maxDebugLines entries, each cut to maxDebugLineChars code points (tool.63).
func (l *vizDebugLog) lines() []string {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entries := l.entries[max(0, len(l.entries)-maxDebugLines):]
	out := make([]string, len(entries))
	for i, e := range entries {
		if runes := []rune(e); len(runes) > maxDebugLineChars {
			e = string(runes[:maxDebugLineChars-1]) + "…"
		}
		out[i] = e
	}
	return out
}

func logfmtQuote(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// logfmtValue quotes a value that has a space, a quote or a = (tool.61).
func logfmtValue(s string) string {
	if s == "" || strings.ContainsAny(s, " \"=\t\n\r") {
		return logfmtQuote(s)
	}
	return s
}

// wantsVizDebug reports whether the raw arguments have debug as the boolean true (tool.59, tool.64).
func wantsVizDebug(raw json.RawMessage) bool {
	var a struct {
		Debug json.RawMessage `json:"debug"`
	}
	return json.Unmarshal(raw, &a) == nil && string(a.Debug) == "true"
}

// withVizDebug makes a handler of a Source write its entries to the log of the context when the arguments have debug
// true. It logs the start and the end of the call, so a tool error, also of the schema check, has a debug line.
func withVizDebug(next mcp.ToolHandler) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		log := vizDebugLogFrom(ctx)
		if req == nil || req.Params == nil || !wantsVizDebug(req.Params.Arguments) {
			return next(context.WithValue(ctx, vizDebugKey{}, (*vizDebugLog)(nil)), req)
		}
		start := time.Now()
		log.add("debug", "call", "tool", req.Params.Name)
		result, err := next(ctx, req)
		took := fmt.Sprintf("%dms", time.Since(start).Milliseconds())
		switch {
		case err != nil:
			log.add("error", "call failed", "took", took)
		case result.IsError:
			log.add("warn", "tool error", "code", toolErrorCode(result), "took", took)
		default:
			log.add("info", "tool result", "took", took)
		}
		return result, err
	}
}

// toolErrorCode is the code at the start of the text of a tool error (tool.25), or none.
func toolErrorCode(result *mcp.CallToolResult) string {
	if len(result.Content) == 0 {
		return "none"
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		return "none"
	}
	code, _, found := strings.Cut(text.Text, ": ")
	if !found || strings.ContainsAny(code, " \n") {
		return "none"
	}
	return code
}
