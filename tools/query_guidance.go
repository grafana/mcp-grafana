package tools

import (
	"context"
	"strings"
	"time"

	"github.com/grafana/grafana-openapi-client-go/models"
)

func emptyResultSuggestions(ctx context.Context, ds *models.DataSource, queries []map[string]any, results map[string]vizResult, from, to time.Time, listed saveListing) map[string][]string {
	if !isPromFlavor(strings.ToLower(ds.Type)) {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	backend, err := newPrometheusBackend(ctx, ds.UID, ds)
	if err != nil {
		return nil
	}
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
		if expanded, _, err := datasourcePrometheusTiming(ds, q, expr, to.Sub(from)); err == nil {
			expr = expanded
		}
		if cause := promEmptyCause(ctx, backend, expr, start, to, 0); cause != nil {
			action := cause.Action
			switch action {
			case findMetricNameAction:
				if !listed.metricNames {
					action = "Check the metric name."
				}
			case checkLabelValuesAction:
				if !listed.labelValues {
					action = "Check the label values, or run each part of the query alone."
				}
			}
			suggestions[ref] = []string{cause.Summary, action}
		}
		diagnosed++
		if diagnosed >= maxEmptyQueries || ctx.Err() != nil {
			break
		}
	}
	return suggestions
}
