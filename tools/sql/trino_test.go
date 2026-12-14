//go:build unit

package sql

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrinoQueryLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
		limit int
		want  string
	}{
		{"default", "select 1;", 0, "select 1 LIMIT 100"},
		{"requested", "select 1", 3, "select 1 LIMIT 3"},
		{"capped request", "select 1", 2000, "select 1 LIMIT 1000"},
		{"limit all", "select 1 limit all", 3, "select 1 limit 3"},
		{"limit after alias all", "select 7 as all limit all", 3, "select 7 as all limit 3"},
		{"limit after alias lateral", "select 7 as lateral limit all /*tail*/", 3, "select 7 as lateral limit 3 /*tail*/"},
		{"fetch after alias lateral", "select 7 as lateral fetch first 2000 rows only", 0, "select 7 as lateral fetch first 1000 rows only"},
		{"limit after decimal point", "select 1. limit 5", 0, "select 1. limit 5"},
		{"limit with trailing comments", "select 1 limit 2000 /* first */; -- last", 0, "select 1 limit 1000 /* first */; -- last"},
		{"limit as column name", "select t.limit all from (values 7) as t(limit)", 0, "select t.limit all from (values 7) as t(limit) LIMIT 100"},
		{"limit as relation name", "with limit as (select 7 as v) select * from /* source */ limit all", 0,
			"with limit as (select 7 as v) select * from /* source */ limit all LIMIT 100"},
		{"limit as qualified relation name", "select * from s . limit all", 0, "select * from s . limit all LIMIT 100"},
		{"offset with fetch", "select 1 offset 0 rows fetch next 2000 rows only", 0, "select 1 offset 0 rows fetch next 1000 rows only"},
		{"fetch implied count", "select 1 fetch first row only", 0, "select 1 fetch first row only"},
		{"fetch exact count", "select 1 fetch first 4 rows only", 0, "select 1 fetch first 4 rows only"},
		{"fetch hex count", "select 1 fetch first 0x_400 rows only", 0, "select 1 fetch first 1000 rows only"},
		{"limit with separators", "select 1 limit 2_000", 0, "select 1 limit 1000"},
		{"fetch with comments", "select 1 fetch /* comment */ first 2000 rows only", 0, "select 1 fetch /* comment */ first 1000 rows only"},
		{"fetch with ties and trailing comment", "select 1 order by 1 fetch first 2000 rows with ties -- note", 0,
			"select 1 order by 1 fetch first 1000 rows with ties -- note"},
		{"subquery limit", "select * from (select 1 limit 2000)", 0, "select * from (select 1 limit 2000) LIMIT 100"},
		{"trailing comment", "select 1 -- fetch first row only", 0, "select 1 -- fetch first row only\nLIMIT 100"},
		{"carriage return ends comment", "select 1 -- note\rlimit 5", 0, "select 1 -- note\rlimit 5"},
		{"carriage return before capped limit", "select 1 -- note\rlimit 2000", 0, "select 1 -- note\rlimit 1000"},
		{"dollar-quoted function body", "with function half(x bigint) returns bigint language python with (handler = 'half') as $$\ndef half(x):\n    return (x // 2)\n$$ select half(8) limit 2000", 0,
			"with function half(x bigint) returns bigint language python with (handler = 'half') as $$\ndef half(x):\n    return (x // 2)\n$$ select half(8) limit 1000"},
		{"adjacent dollar-quoted function body", "with function half(x bigint) returns bigint language python with (handler = 'half') as$$\ndef half(x):\n    return (x // 2)\n$$ select half(8) limit 2000", 0,
			"with function half(x bigint) returns bigint language python with (handler = 'half') as$$\ndef half(x):\n    return (x // 2)\n$$ select half(8) limit 1000"},
		{"quoted keyword", "select 'fetch first row only'", 0, "select 'fetch first row only' LIMIT 100"},
		{"backslash literal", `select '\' limit 2000`, 0, `select '\' limit 1000`},
		{"show", "-- catalog discovery\nshow catalogs", 0, "-- catalog discovery\nshow catalogs"},
		{"describe", "describe demo.schema_name.table_name", 0, "describe demo.schema_name.table_name"},
		{"explain", "explain select 1", 0, "explain select 1"},
		{"commented insert", "/* batch */ insert into dst /* source */ select * from src", 0,
			"/* batch */ insert into dst /* source */ select * from src"},
		{"query after block comment", "/* batch **/ select 1", 0, "/* batch **/ select 1 LIMIT 100"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, (&trinoDialect{}).EnforceLimit(tc.query, tc.limit))
		})
	}
}

func TestTrinoMacros(t *testing.T) {
	from := time.Unix(0, 0)
	to := from.Add(time.Hour)
	assert.Equal(t, "$__timeFilter(ts, 'yyyy-MM-dd') $__timeGroup(ts, '3s') 0 3600000 3000",
		(&trinoDialect{}).SubstituteMacros("$__timeFilter(ts, 'yyyy-MM-dd') $__timeGroup(ts, '$__interval') $__from $__to $__interval_ms", from, to))
}

type trinoMetadataTestRunner struct {
	QueryRunner
	query string
	rows  []map[string]interface{}
}

func (r *trinoMetadataTestRunner) RunSQL(_ context.Context, _, _ string, query string, _ interface{}, _, _ time.Time, _ map[string]interface{}) ([]string, []map[string]interface{}, error) {
	r.query = query
	return nil, r.rows, nil
}

func TestTrinoDescribeTable(t *testing.T) {
	d := &trinoDialect{}
	ctx := context.Background()
	runner := &trinoMetadataTestRunner{
		rows: []map[string]interface{}{
			{"column_name": "event", "data_type": "varchar", "is_nullable": "NO", "column_default": "'open'", "comment": "Event name"},
		},
	}
	args := DescribeSQLTableParams{DatasourceUID: "trino", Catalog: `my"catalog`, Schema: "A'B", Table: "İTEM.With.Dot"}
	result, err := d.DescribeTable(ctx, runner, TrinoDatasourceType, args)
	require.NoError(t, err)
	assert.Contains(t, runner.query, `from "my""catalog".information_schema.columns`)
	assert.Contains(t, runner.query, "where table_schema = 'a''b' and table_name = 'i\u0307tem.with.dot'")
	assert.Equal(t, []SQLColumnInfo{{Name: "event", Type: "varchar", Nullable: "NO", Default: "'open'", Comment: "Event name"}}, result.Columns)

	args.Schema = ""
	runner.query = ""
	_, err = d.DescribeTable(ctx, runner, TrinoDatasourceType, args)
	require.ErrorContains(t, err, "schema is required")
	assert.Empty(t, runner.query)
}

func TestTrinoListTablesNormalizesSchema(t *testing.T) {
	runner := &trinoMetadataTestRunner{}
	_, err := (&trinoDialect{}).ListTables(context.Background(), runner, TrinoDatasourceType, ListSQLTablesParams{
		DatasourceUID: "trino", Catalog: "demo", Schema: "LEAD_ROUTING",
	})
	require.NoError(t, err)
	assert.Contains(t, runner.query, "where table_schema = 'lead_routing'")
}
