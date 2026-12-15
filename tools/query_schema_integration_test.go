//go:build integration

package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On a self-hosted Grafana the plugin settings give a module path relative to
// Grafana, and Grafana serves the source map itself, for core plugins as well
// as installed ones.
func TestQuerySchemaIntegration(t *testing.T) {
	ctx := newTestContext()
	cases := []struct {
		uid    string
		source string
		fields []string
	}{
		// Installed: GF_INSTALL_PLUGINS in docker-compose.yaml.
		{"clickhouse", "TypeScript of the query from the plugin's source", []string{"editorType", "rawSql"}},
		// Core, compiled into Grafana.
		{"tempo", "TypeScript of the query from the plugin's source", []string{"query", "TraceqlSearchScope"}},
		{"opensearch", "TypeScript of the query from the plugin's source", []string{"bucketAggs"}},
		// Notes.
		{"prometheus", "query object fields", []string{"expr", "legendFormat"}},
		{"loki", "query object fields", []string{"expr", "queryType"}},
		{"postgres", "query object fields", []string{"rawSql"}},
	}
	for _, c := range cases {
		t.Run(c.uid, func(t *testing.T) {
			out, err := getQuerySchema(ctx, GetQuerySchemaParams{DatasourceUID: c.uid})
			require.NoError(t, err)
			head, _, _ := strings.Cut(out, "\n")
			assert.Contains(t, head, c.source, out)
			for _, f := range c.fields {
				assert.Contains(t, out, f)
			}
		})
	}
}
