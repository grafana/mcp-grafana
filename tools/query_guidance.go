package tools

import (
	"context"
	"strings"
	"time"

	"github.com/grafana/grafana-openapi-client-go/models"
)

func emptyResultSuggestions(ctx context.Context, ds *models.DataSource, queries []map[string]any, results map[string]vizResult, from, to time.Time) map[string][]string {
	if !isPromFlavor(strings.ToLower(ds.Type)) {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, emptyCauseTimeout)
	defer cancel()
	suggestions := make(map[string][]string)
	diagnosed := 0
	// Limit extra metadata traffic for large batches as well as total elapsed time.
	const maxEmptyQueries = 3
	for _, q := range queries {
		ref, _ := q["refId"].(string)
		r, ok := results[ref]
		expr, _ := q["expr"].(string)
		if !ok || r.Error != "" || expr == "" {
			continue
		}
		if hasRows(r) {
			continue
		}
		start := from
		if q["instant"] == true && q["range"] != true {
			start = time.Time{}
		}
		b, err := newPrometheusBackend(ctx, ds.UID, ds)
		if err == nil {
			hints := prometheusEmptyHints(ctx, b, expr, start, to, start, 0)
			if hints.Reason != "" {
				suggestions[ref] = hints.SuggestedActions
			}
		}
		diagnosed++
		if diagnosed >= maxEmptyQueries || ctx.Err() != nil {
			break
		}
	}
	return suggestions
}
