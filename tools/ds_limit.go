package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/grafana/mcp-grafana/v2/internal/datasource"
)

// Count all subqueries, including implicit defaults. On older Grafana versions
// "default" can also mean the org default; account for both candidates.
func datasourceWeights(ctx context.Context, payload map[string]any) (map[string]int, error) {
	qs, ok := dsQueryQueries(payload)
	if !ok || len(qs) == 0 {
		return nil, errors.New("datasource concurrency limit: cannot identify query targets")
	}
	weights := make(map[string]int)
	var listed bool
	var primary, literal string
	for _, q := range qs {
		uid, ok := dsQueryDatasourceUID(q)
		if !ok {
			return nil, errors.New("datasource concurrency limit requires a datasource UID")
		}
		if uid == "" || uid == "default" {
			if !listed {
				list, err := datasource.List(ctx)
				if err != nil {
					return nil, fmt.Errorf("resolving default datasource for concurrency limit: %w", err)
				}
				for _, ds := range list {
					if ds.IsDefault {
						primary = ds.UID
					}
					if ds.UID == "default" {
						literal = ds.UID
					}
				}
				listed = true
			}
			if uid == "default" && literal != "" {
				if primary != "" && primary != literal {
					weights[primary]++
				}
			} else {
				uid = primary
			}
			if uid == "" {
				return nil, errors.New("datasource concurrency limit: unresolved default datasource")
			}
		}
		weights[uid]++
	}
	return weights, nil
}
