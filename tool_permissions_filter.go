package mcpgrafana

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sync/singleflight"
)

// callerPermissionsPath reports the caller's own RBAC actions and their scopes.
const callerPermissionsPath = "/api/access-control/user/permissions"

// callerPermissionsTTL bounds how long the caller's permissions are reused.
// It is shorter than the identity cache so that a role change reaches
// tools/list soon.
const callerPermissionsTTL = time.Minute

// callerPermissionsTimeout bounds the permissions lookup made for tools/list.
const callerPermissionsTimeout = 5 * time.Second

// FilterToolsByPermissions returns the tools a caller can use, given whether
// they hold an action. A tool is dropped only when it declares required
// actions (RequiresPermissions) and the caller holds none of them: the
// declared list is every action the tool's calls may need, including actions
// a route accepts instead of each other and those of write variants, so
// holding one of them can be enough. Tools that declare no actions are kept.
// The input slice is not modified.
func FilterToolsByPermissions(tools []*mcp.Tool, has func(action string) bool) []*mcp.Tool {
	kept := make([]*mcp.Tool, 0, len(tools))
	for _, tool := range tools {
		actions, _ := ToolRequiredPermissions(tool)
		if len(actions) == 0 || holdsAny(actions, has) {
			kept = append(kept, tool)
		}
	}
	return kept
}

func holdsAny(actions []string, has func(string) bool) bool {
	for _, action := range actions {
		if has(action) {
			return true
		}
	}
	return false
}

// ToolPermissionFilterMiddleware drops the tools a caller can't use from
// tools/list, as FilterToolsByPermissions decides, using the caller's actions
// in the connection's org from /api/access-control/user/permissions. When that
// lookup fails, as on a Grafana without the endpoint, the list is returned
// unchanged. With DynamicMultiOrgEnabled it filters nothing, because a call may
// target an org where the caller holds other actions. Tool calls are not
// affected: Grafana still refuses what the caller may not do. Each page of a
// paginated list is filtered on its own and keeps its next cursor, and the
// result is marked private to the caller. Register it inside
// GrafanaContextMiddleware, which must give each caller and org its own
// GrafanaClient, as ClientCache does: the caller's actions are cached on it.
func ToolPermissionFilterMiddleware(logger *slog.Logger) mcp.Middleware {
	if logger == nil {
		logger = slog.Default()
	}
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if err != nil || method != "tools/list" || DynamicMultiOrgEnabled {
				return result, err
			}
			list, ok := result.(*mcp.ListToolsResult)
			if !ok || list == nil {
				return result, err
			}
			// The handler's result may be shared, so the filtered list is a copy.
			filtered := *list
			filtered.CacheScope = "private"
			if len(list.Tools) == 0 {
				return &filtered, nil
			}
			held, status := callerPermissionsFromContext(ctx)
			if status != http.StatusOK {
				logger.DebugContext(ctx, "Tool list not filtered: caller permissions unavailable", "status", status)
				return &filtered, nil
			}
			filtered.Tools = FilterToolsByPermissions(list.Tools, func(action string) bool {
				_, ok := held[action]
				return ok
			})
			return &filtered, nil
		}
	}
}

// actionSet is the set of RBAC actions a caller holds. Their scopes aren't
// kept: the filter matches actions only.
type actionSet map[string]struct{}

// permissionsCache lives on a GrafanaClient, which ClientCache keys by
// clientCacheKey, so like identityCache it is per credential and forwarded
// headers. Only 200s are cached.
type permissionsCache struct {
	mu      sync.Mutex
	value   actionSet
	expires time.Time
	flight  singleflight.Group
}

type permissionsResult struct {
	held   actionSet
	status int
}

func (c *permissionsCache) cached() (actionSet, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.value, time.Now().Before(c.expires)
}

// lookup returns the caller's actions and the HTTP status of the lookup.
// Status 0 means Grafana could not be reached, answered something other than
// a permissions object, or ctx ended first. A shared fetch outlives the
// request that started it, bounded by callerPermissionsTimeout, so the
// requests waiting on it still get its answer.
func (c *permissionsCache) lookup(ctx context.Context, cfg *GrafanaConfig) (actionSet, int) {
	if held, ok := c.cached(); ok {
		return held, http.StatusOK
	}
	ch := c.flight.DoChan("", func() (any, error) {
		// Re-check: a flight that just finished may have filled the cache.
		if held, ok := c.cached(); ok {
			return permissionsResult{held: held, status: http.StatusOK}, nil
		}
		held, status := fetchCallerPermissions(context.WithoutCancel(ctx), cfg)
		if status == http.StatusOK {
			c.mu.Lock()
			c.value, c.expires = held, time.Now().Add(callerPermissionsTTL)
			c.mu.Unlock()
		}
		return permissionsResult{held: held, status: status}, nil
	})
	select {
	case res := <-ch:
		r := res.Val.(permissionsResult)
		return r.held, r.status
	case <-ctx.Done():
		return nil, 0
	}
}

// fetchCallerPermissions asks Grafana for the caller's actions, within
// callerPermissionsTimeout and until ctx ends.
func fetchCallerPermissions(ctx context.Context, cfg *GrafanaConfig) (actionSet, int) {
	ctx, cancel := context.WithTimeout(ctx, callerPermissionsTimeout)
	defer cancel()
	// Each action's scopes are decoded raw and dropped: only actions are kept.
	var reported map[string]json.RawMessage
	err := grafanaGetJSON(ctx, cfg, callerPermissionsPath, &reported)
	if err == nil {
		if reported == nil {
			// A JSON null, as an intermediary might answer, isn't an empty
			// permission set: holding nothing would hide every tool.
			return nil, 0
		}
		held := make(actionSet, len(reported))
		for action := range reported {
			held[action] = struct{}{}
		}
		return held, http.StatusOK
	}
	var statusErr *grafanaStatusError
	if errors.As(err, &statusErr) {
		return nil, statusErr.status
	}
	return nil, 0
}

// callerPermissionsFromContext resolves the caller's actions via the client's
// cache when present. On-behalf-of tokens aren't part of clientCacheKey, so a
// client serving them may be shared between callers, and their actions are
// never cached.
func callerPermissionsFromContext(ctx context.Context) (actionSet, int) {
	if ctx.Err() != nil {
		return nil, 0
	}
	cfg := GrafanaConfigFromContext(ctx)
	onBehalfOf := cfg.AccessToken != "" || cfg.IDToken != ""
	if gc := GrafanaClientFromContext(ctx); gc != nil && gc.permissions != nil && !onBehalfOf {
		return gc.permissions.lookup(ctx, &cfg)
	}
	return fetchCallerPermissions(ctx, &cfg)
}
