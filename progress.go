package mcpgrafana

import (
	"context"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// progressMinInterval caps how often one tool call sends progress, so a
// chatty loop cannot flood the client.
const progressMinInterval = time.Second

type progressKey struct{}

// ProgressReporter sends MCP progress notifications for one tool call. A nil
// reporter, or one for a request without a progress token, does nothing.
type ProgressReporter struct {
	token  any
	notify func(context.Context, *mcp.ProgressNotificationParams) error
	now    func() time.Time

	mu       sync.Mutex
	progress float64
	lastSent time.Time
}

// WithProgress returns a context carrying a progress reporter for the
// request. Without a progress token or a session the context is unchanged.
func WithProgress(ctx context.Context, request *mcp.CallToolRequest) context.Context {
	if request == nil || request.Session == nil || request.Params == nil {
		return ctx
	}
	return WithProgressNotifier(ctx, request.Params.GetProgressToken(), request.Session.NotifyProgress)
}

// WithProgressNotifier returns a context carrying a reporter that sends
// progress for token through notify. A nil token leaves ctx unchanged.
func WithProgressNotifier(ctx context.Context, token any, notify func(context.Context, *mcp.ProgressNotificationParams) error) context.Context {
	if token == nil || notify == nil {
		return ctx
	}
	return context.WithValue(ctx, progressKey{}, &ProgressReporter{token: token, notify: notify, now: time.Now})
}

// ProgressFromContext returns the reporter for the current tool call, or nil.
func ProgressFromContext(ctx context.Context) *ProgressReporter {
	p, _ := ctx.Value(progressKey{}).(*ProgressReporter)
	return p
}

// Report sends a progress notification with the given message. Progress goes
// up by one on every call, with no total. Calls inside progressMinInterval of
// the last sent notification are dropped. Send errors are logged, never
// returned, so progress can't fail a tool.
func (p *ProgressReporter) Report(ctx context.Context, message string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.progress++
	now := p.now()
	if !p.lastSent.IsZero() && now.Sub(p.lastSent) < progressMinInterval {
		p.mu.Unlock()
		return
	}
	p.lastSent = now
	params := &mcp.ProgressNotificationParams{
		ProgressToken: p.token,
		Progress:      p.progress,
		Message:       message,
	}
	p.mu.Unlock()

	if err := p.notify(ctx, params); err != nil {
		LoggerFromContext(ctx).Debug("sending progress notification failed", "error", err)
	}
}
