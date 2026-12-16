// Package datasource looks up Grafana datasources for the caller in ctx,
// falling back to /api/frontend/settings when the datasource metadata API is
// inaccessible to the token (see fallback.go).
package datasource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/grafana/grafana-openapi-client-go/client/datasources"
	"github.com/grafana/grafana-openapi-client-go/models"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// ErrNotFound reports that the requested datasource does not exist or is not
// visible to the caller. Match it with errors.Is.
var ErrNotFound = errors.New("datasource not found")

// notFoundError keeps the message tools have always returned while matching
// ErrNotFound.
type notFoundError struct{ field, value string }

func (e notFoundError) Error() string {
	return fmt.Sprintf("datasource with %s '%s' not found. Please check if the datasource exists and is accessible", e.field, e.value)
}

func (notFoundError) Is(target error) bool { return target == ErrNotFound }

// List returns every datasource visible to the caller.
func List(ctx context.Context) (models.DataSourceList, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)
	resp, err := c.Datasources.GetDataSourcesWithParams(
		datasources.NewGetDataSourcesParamsWithContext(ctx),
	)
	if err == nil {
		return resp.Payload, nil
	}
	if fb, fbErr := fallbackDatasourceList(ctx); fbErr == nil {
		// The datasources API is not accessible to this token (e.g. it
		// requires Org Admin before Grafana 9.0); fall back to frontend settings
		// (see fallback.go).
		return fb, nil
	}
	return nil, fmt.Errorf("list datasources: %w", err)
}

// Default returns the organization's default datasource.
func Default(ctx context.Context) (*models.DataSourceListItemDTO, error) {
	list, err := List(ctx)
	if err != nil {
		return nil, err
	}
	for _, ds := range list {
		if ds.IsDefault {
			return ds, nil
		}
	}
	return nil, errors.New("no default datasource is configured")
}

// ByUID returns the datasource with the given uid, or an error matching
// ErrNotFound.
func ByUID(ctx context.Context, uid string) (*models.DataSource, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)
	datasource, err := c.Datasources.GetDataSourceByUIDWithParams(
		datasources.NewGetDataSourceByUIDParamsWithContext(ctx).WithUID(uid),
	)
	if err != nil {
		var status interface{ IsCode(int) bool }
		if errors.As(err, &status) && status.IsCode(http.StatusNotFound) {
			return nil, notFoundError{"UID", uid}
		}
		// The datasource metadata API is not accessible to this token (e.g.
		// it requires Org Admin before Grafana 9.0); fall back to frontend
		// settings (see fallback.go).
		ds, fbErr := fallbackDatasourceByUID(ctx, uid)
		if fbErr == nil {
			return ds, nil
		}
		if errors.Is(fbErr, errFallbackDatasourceNotFound) {
			// The settings were readable and the datasource is genuinely
			// absent: report not-found rather than the misleading permission
			// error, so agents can tell a typo from a credentials problem.
			return nil, notFoundError{"UID", uid}
		}
		return nil, fmt.Errorf("get datasource by uid %s: %w", uid, err)
	}
	return datasource.Payload, nil
}

// ByName returns the datasource with the given name, or an error matching
// ErrNotFound.
func ByName(ctx context.Context, name string) (*models.DataSource, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)
	datasource, err := c.Datasources.GetDataSourceByNameWithParams(
		datasources.NewGetDataSourceByNameParamsWithContext(ctx).WithName(name),
	)
	if err != nil {
		// The datasource metadata API is not accessible to this token (e.g.
		// it requires Org Admin before Grafana 9.0); fall back to frontend
		// settings (see fallback.go).
		ds, fbErr := fallbackDatasourceByName(ctx, name)
		if fbErr == nil {
			return ds, nil
		}
		if errors.Is(fbErr, errFallbackDatasourceNotFound) {
			return nil, notFoundError{"name", name}
		}
		return nil, fmt.Errorf("get datasource by name %s: %w", name, err)
	}
	return datasource.Payload, nil
}

// maxCandidates caps how many datasources Resolve lists in an error.
const maxCandidates = 10

// Resolve returns the datasource a tool should query for uid. An empty uid
// picks the only visible datasource whose type satisfies matches, or the
// default datasource when it is one of several. When the choice is ambiguous,
// or uid names no datasource, the error lists the matching datasources so the
// caller can retry without listing them first. kind names the datasource type
// in those errors, e.g. "Tempo".
func Resolve(ctx context.Context, uid, kind string, matches func(dsType string) bool) (*models.DataSource, error) {
	if uid != "" {
		ds, err := ByUID(ctx, uid)
		if errors.Is(err, ErrNotFound) {
			if candidates, listErr := matching(ctx, matches); listErr == nil && len(candidates) > 0 {
				return nil, fmt.Errorf("%w. Available %s datasources: %s", err, kind, formatCandidates(candidates))
			}
		}
		return ds, err
	}
	candidates, err := matching(ctx, matches)
	if err != nil {
		return nil, fmt.Errorf("datasourceUid is required: could not list datasources to pick a default: %w", err)
	}
	if len(candidates) == 1 {
		return ByUID(ctx, candidates[0].UID)
	}
	for _, ds := range candidates {
		if ds.IsDefault {
			return ByUID(ctx, ds.UID)
		}
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("datasourceUid is required: no %s datasource is visible to this user", kind)
	}
	return nil, fmt.Errorf("datasourceUid is required: there are %d %s datasources and none is the default. Available %s datasources: %s", len(candidates), kind, kind, formatCandidates(candidates))
}

// matching returns the visible datasources whose type satisfies matches.
func matching(ctx context.Context, matches func(string) bool) (models.DataSourceList, error) {
	list, err := List(ctx)
	if err != nil {
		return nil, err
	}
	var out models.DataSourceList
	for _, ds := range list {
		if matches(ds.Type) {
			out = append(out, ds)
		}
	}
	return out, nil
}

// formatCandidates renders at most maxCandidates datasources for an error.
func formatCandidates(candidates models.DataSourceList) string {
	parts := make([]string, 0, min(len(candidates), maxCandidates)+1)
	for i, ds := range candidates {
		if i == maxCandidates {
			parts = append(parts, fmt.Sprintf("and %d more", len(candidates)-maxCandidates))
			break
		}
		parts = append(parts, fmt.Sprintf("%s (uid %s)", ds.Name, ds.UID))
	}
	return strings.Join(parts, ", ")
}
