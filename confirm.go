package mcpgrafana

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ConfirmDestructiveEnabled makes every tool annotated as destructive ask the
// user for approval, through MCP elicitation, before its handler runs. It is
// set from the --confirm-destructive flag before tools are registered.
var ConfirmDestructiveEnabled bool

// maxConfirmArgsLen caps the arguments shown in the approval question.
const maxConfirmArgsLen = 1000

// confirmSchema asks for no fields: accepting or declining is the answer.
var confirmSchema = json.RawMessage(`{"type":"object","properties":{}}`)

// SkipConfirmation exempts the calls for which skip returns true from
// --confirm-destructive. Use it for a destructive tool that can tell from its
// arguments alone that a call only reads.
func (t Tool) SkipConfirmation(skip func(args json.RawMessage) bool) Tool {
	t.skipConfirmation = skip
	return t
}

// resolveHandler returns the handler to register, behind the approval question
// when ConfirmDestructiveEnabled is set and the tool may be destructive.
//
// It wraps the handler instead of being a receiving middleware because the
// go-sdk turns InputRequests into an elicitation/create request, for clients
// older than protocol 2026-07-28, only for results returned from inside it.
func (t *Tool) resolveHandler() mcp.ToolHandler {
	if !ConfirmDestructiveEnabled || !mayDestroy(t.Tool.Annotations) {
		return t.Handler
	}
	tool, next, skip := t.Tool, t.Handler, t.skipConfirmation
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if skip != nil && skip(req.Params.Arguments) {
			return next(ctx, req)
		}
		if !canElicitForm(req.ClientCapabilities()) {
			return NewToolResultError(fmt.Sprintf(
				"%s was not run: the server requires user approval for destructive tools (--confirm-destructive), and this MCP client cannot ask for it because it does not support form elicitation on this connection. Do not retry; tell the user.",
				tool.Name)), nil
		}
		key := confirmKey(tool.Name, req.Params.Arguments)
		answer, answered := req.Params.InputResponses[key]
		if !answered {
			return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{
				key: &mcp.ElicitParams{
					Mode:            "form",
					Message:         confirmMessage(ctx, tool, req.Params.Arguments),
					RequestedSchema: confirmSchema,
				},
			}}, nil
		}
		if res, ok := answer.(*mcp.ElicitResult); !ok || res == nil || res.Action != "accept" {
			return NewToolResultError(fmt.Sprintf(
				"%s was not run: the user did not approve it. Do not retry unless the user asks.", tool.Name)), nil
		}
		return next(ctx, req)
	}
}

// mayDestroy applies the MCP defaults: a tool that is not read-only counts as
// destructive unless it says otherwise.
func mayDestroy(a *mcp.ToolAnnotations) bool {
	if a == nil {
		return true
	}
	return !a.ReadOnlyHint && (a.DestructiveHint == nil || *a.DestructiveHint)
}

// canElicitForm reports whether the client can show a form. A client that
// names no mode supports forms, as in protocol 2025-06-18.
func canElicitForm(c *mcp.ClientCapabilities) bool {
	if c == nil || c.Elicitation == nil {
		return false
	}
	return c.Elicitation.Form != nil || c.Elicitation.URL == nil
}

// confirmKey ties an answer to the call it was given for, so that an answer
// resent with other arguments is asked again. Clients may re-encode the
// arguments between rounds, so they are hashed in a canonical form.
func confirmKey(tool string, args json.RawMessage) string {
	canonical := []byte(args)
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) == nil {
		if b, err := json.Marshal(v); err == nil {
			canonical = b
		}
	}
	sum := sha256.Sum256(append([]byte(tool+"\x00"), canonical...))
	return "confirm-" + hex.EncodeToString(sum[:16])
}

func confirmMessage(ctx context.Context, tool *mcp.Tool, args json.RawMessage) string {
	name := tool.Name
	if tool.Annotations != nil && tool.Annotations.Title != "" {
		name = fmt.Sprintf("%s (%s)", tool.Annotations.Title, tool.Name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Approve this destructive Grafana operation?\nTool: %s\n", name)
	cfg := GrafanaConfigFromContext(ctx)
	if u, err := url.Parse(cfg.URL); err == nil && u.Host != "" {
		u.User = nil
		fmt.Fprintf(&b, "Grafana: %s\n", u)
	}
	if cfg.OrgID != 0 {
		fmt.Fprintf(&b, "Organization: %d\n", cfg.OrgID)
	}
	shown := strings.ToValidUTF8(string(args), "")
	var compact bytes.Buffer
	if json.Compact(&compact, args) == nil {
		shown = compact.String()
	}
	if r := []rune(shown); len(r) > maxConfirmArgsLen {
		shown = fmt.Sprintf("%s… (%d more characters not shown)", string(r[:maxConfirmArgsLen]), len(r)-maxConfirmArgsLen)
	}
	fmt.Fprintf(&b, "Arguments: %s", shown)
	return b.String()
}
