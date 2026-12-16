package tools

import (
	"context"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const promGuardrailMeterName = "mcp-grafana"

// promGuardrailMetrics holds the OTel instruments for Prometheus guardrail
// decisions. The four decision counters partition every guarded query exactly
// once. The cardinality diagnostics overlap these decisions.
type promGuardrailMetrics struct {
	admitted                    metric.Int64Counter // Passed every enabled check
	wouldBlock                  metric.Int64Counter // Failed a check in shadow mode; ran anyway
	blocked                     metric.Int64Counter // Failed a check in enforce mode; rejected
	failOpen                    metric.Int64Counter // Assessment incomplete; admitted
	cardinalityFailOpen         metric.Int64Counter // Diagnostic subset of failOpen
	cardinalityMetadataRequired metric.Int64Counter // Queries needing a TSDB snapshot
}

var (
	// promGuardrailMetricsOnce builds the instruments from the first request
	// that reaches the guardrail, for the same reason as
	// lokiGuardrailMetricsOnce. Vars so tests can reset them.
	promGuardrailMetricsOnce sync.Once
	promGuardrailInstruments promGuardrailMetrics
)

func promGuardrailInstrumentsFor(mp metric.MeterProvider) promGuardrailMetrics {
	promGuardrailMetricsOnce.Do(func() {
		promGuardrailInstruments = newPromGuardrailMetrics(mp)
	})
	return promGuardrailInstruments
}

func newPromGuardrailMetrics(mp metric.MeterProvider) promGuardrailMetrics {
	meter := mp.Meter(promGuardrailMeterName)

	admitted, _ := meter.Int64Counter("mcp.prometheus_guardrail.admitted",
		metric.WithDescription("Number of Prometheus queries that passed every enabled guardrail check"),
		metric.WithUnit("{query}"),
	)
	wouldBlock, _ := meter.Int64Counter("mcp.prometheus_guardrail.would_block",
		metric.WithDescription("Number of Prometheus queries that failed a guardrail check in shadow mode and ran anyway"),
		metric.WithUnit("{query}"),
	)
	blocked, _ := meter.Int64Counter("mcp.prometheus_guardrail.blocked",
		metric.WithDescription("Number of Prometheus queries rejected by the guardrail in enforce mode"),
		metric.WithUnit("{query}"),
	)
	failOpen, _ := meter.Int64Counter("mcp.prometheus_guardrail.fail_open",
		metric.WithDescription("Number of Prometheus queries admitted with an incomplete guardrail assessment"),
		metric.WithUnit("{query}"),
	)
	cardinalityFailOpen, _ := meter.Int64Counter("mcp.prometheus_guardrail.cardinality_fail_open",
		metric.WithDescription("Number of Prometheus queries admitted with an incomplete cardinality assessment, by cause"),
		metric.WithUnit("{query}"),
	)
	cardinalityMetadataRequired, _ := meter.Int64Counter("mcp.prometheus_guardrail.cardinality_metadata_required",
		metric.WithDescription("Number of Prometheus queries requiring TSDB metadata for cardinality assessment"),
		metric.WithUnit("{query}"),
	)

	return promGuardrailMetrics{
		admitted:                    admitted,
		wouldBlock:                  wouldBlock,
		blocked:                     blocked,
		failOpen:                    failOpen,
		cardinalityFailOpen:         cardinalityFailOpen,
		cardinalityMetadataRequired: cardinalityMetadataRequired,
	}
}

func (m promGuardrailMetrics) recordAdmitted(ctx context.Context) {
	m.admitted.Add(ctx, 1)
}

// recordBlocked counts a query once, under the first check it failed.
func (m promGuardrailMetrics) recordBlocked(ctx context.Context, enforced bool, reason promGuardReason) {
	counter := m.wouldBlock
	if enforced {
		counter = m.blocked
	}
	counter.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", string(reason))))
}

func (m promGuardrailMetrics) recordFailOpen(ctx context.Context, reason promGuardReason) {
	m.failOpen.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", string(reason))))
}

func (m promGuardrailMetrics) recordCardinalityMetadataRequired(ctx context.Context) {
	m.cardinalityMetadataRequired.Add(ctx, 1)
}

func (m promGuardrailMetrics) recordCardinalityFailOpen(ctx context.Context, cause promCardinalityFailOpenCause) {
	// Keep the diagnostic dimension bounded even if a caller supplies a new value.
	switch cause {
	case promCardinalityNotInTopN, promCardinalityUnresolvedMetricName, promCardinalityMetadataUnavailable, promCardinalityFetchSlotsSaturated:
		m.cardinalityFailOpen.Add(ctx, 1, metric.WithAttributes(attribute.String("cause", string(cause))))
	}
}
