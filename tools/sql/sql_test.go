//go:build unit

package sql

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateSQLIdentifier(t *testing.T) {
	tests := []struct {
		name    string
		field   string
		wantErr bool
	}{
		{name: "", field: "database", wantErr: false},
		{name: "default", field: "database", wantErr: false},
		{name: "table_1", field: "table", wantErr: false},
		{name: "MyDB123", field: "database", wantErr: false},
		{name: "default' OR 1=1 --", field: "database", wantErr: true},
		{name: "table-name", field: "table", wantErr: true},
		{name: "table name", field: "table", wantErr: true},
		{name: "system.tables", field: "table", wantErr: true},
	}

	for _, tt := range tests {
		err := ValidateSQLIdentifier(tt.name, tt.field)
		if (err != nil) != tt.wantErr {
			t.Errorf("ValidateSQLIdentifier(%q) error = %v, wantErr %v", tt.name, err, tt.wantErr)
		}
	}
}

func TestEnforceSQLLimit(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{"no limit - append default", "SELECT * FROM t", 0, "SELECT * FROM t LIMIT 100"},
		{"custom limit", "SELECT * FROM t", 50, "SELECT * FROM t LIMIT 50"},
		{"exceeds max - capped", "SELECT * FROM t", 5000, "SELECT * FROM t LIMIT 1000"},
		{"existing limit below max", "SELECT * FROM t LIMIT 50", 100, "SELECT * FROM t LIMIT 50"},
		{"existing limit exceeds max", "SELECT * FROM t LIMIT 5000", 100, "SELECT * FROM t LIMIT 1000"},
		{"trailing semicolon", "SELECT * FROM t;", 100, "SELECT * FROM t LIMIT 100"},
		{"case insensitive", "SELECT * FROM t limit 50", 100, "SELECT * FROM t limit 50"},
		{"negative uses default", "SELECT * FROM t", -1, "SELECT * FROM t LIMIT 100"},
		{"trailing line comment", "SELECT * FROM t -- c", 100, "SELECT * FROM t -- c\nLIMIT 100"},
		{"trailing hash comment", "SELECT * FROM t # c", 100, "SELECT * FROM t # c\nLIMIT 100"},
		{"trailing slash comment", "SELECT * FROM t // c", 100, "SELECT * FROM t // c\nLIMIT 100"},
		{"comment on earlier line", "SELECT * -- c\nFROM t", 100, "SELECT * -- c\nFROM t LIMIT 100"},
		{"limit in line comment", "-- LIMIT 10\nSELECT * FROM t", 100, "-- LIMIT 10\nSELECT * FROM t LIMIT 100"},
		{"limit in block comment", "SELECT * /* LIMIT 10 */ FROM t", 100, "SELECT * /* LIMIT 10 */ FROM t LIMIT 100"},
		{"limit in string literal", "SELECT * FROM t WHERE msg = 'LIMIT 5'", 100, "SELECT * FROM t WHERE msg = 'LIMIT 5' LIMIT 100"},
		{"limit only in CTE", "WITH x AS (SELECT id FROM t LIMIT 3) SELECT * FROM t", 100, "WITH x AS (SELECT id FROM t LIMIT 3) SELECT * FROM t LIMIT 100"},
		{"subquery limit above max kept", "SELECT count(*) FROM (SELECT id FROM t LIMIT 5000) s", 100, "SELECT count(*) FROM (SELECT id FROM t LIMIT 5000) s LIMIT 100"},
		{"outer limit capped, inner kept", "SELECT * FROM (SELECT id FROM t LIMIT 5000) s LIMIT 5000", 100, "SELECT * FROM (SELECT id FROM t LIMIT 5000) s LIMIT 1000"},
		{"limit with offset", "SELECT * FROM t LIMIT 5000 OFFSET 10", 100, "SELECT * FROM t LIMIT 1000 OFFSET 10"},
		{"escaped quote in string", "SELECT * FROM t WHERE a = 'it''s' LIMIT 50", 100, "SELECT * FROM t WHERE a = 'it''s' LIMIT 50"},
		{"limit in slash comment", "SELECT * FROM t // LIMIT 10", 100, "SELECT * FROM t // LIMIT 10\nLIMIT 100"},
		{"limit capped before slash comment", "SELECT * FROM t LIMIT 5000 // LIMIT 1", 100, "SELECT * FROM t LIMIT 1000 // LIMIT 1"},
		{"every top-level limit capped", "SELECT * FROM t LIMIT 5000 UNION ALL SELECT * FROM u LIMIT 1", 100, "SELECT * FROM t LIMIT 1000 UNION ALL SELECT * FROM u LIMIT 1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := EnforceSQLLimit(tt.query, tt.limit, DefaultSQLLimit, MaxSQLLimit)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestReplaceWholeMacros(t *testing.T) {
	values := map[string]string{"from": "1", "to": "2", "interval": "3", "interval_ms": "3000"}

	tests := []struct {
		name     string
		query    string
		expected string
	}{
		{"whole tokens are replaced", "$__from $__to $__interval $__interval_ms", "1 2 3 3000"},
		{"plugin macros sharing a prefix are untouched", "$__fromTime $__toTime $__toTime_ms $__interval_s $__timeInterval(ts)", "$__fromTime $__toTime $__toTime_ms $__interval_s $__timeInterval(ts)"},
		{"variable sharing a prefix is untouched", "SELECT $__to_date, $__to", "SELECT $__to_date, 2"},
		{"punctuation and end of query", "t > $__from/1000 AND t < ($__to) AND t <= $__to", "t > 1/1000 AND t < (2) AND t <= 2"},
		{"braced template form is not a macro", "${__from} ${__to:date}", "${__from} ${__to:date}"},
		{"unknown macro is untouched", "$__timeFilter(ts) $__unknown", "$__timeFilter(ts) $__unknown"},
		{"no macros", "SELECT 1", "SELECT 1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, replaceWholeMacros(tt.query, values))
		})
	}
}

func TestMSSQLEnforceLimit(t *testing.T) {
	d := &mssqlDialect{}
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{"injects TOP with default", "SELECT * FROM t", 0, "SELECT TOP 100 * FROM t"},
		{"injects TOP with custom limit", "SELECT * FROM t", 50, "SELECT TOP 50 * FROM t"},
		{"caps at max", "SELECT * FROM t", 5000, "SELECT TOP 1000 * FROM t"},
		{"preserves DISTINCT", "SELECT DISTINCT col FROM t", 100, "SELECT DISTINCT TOP 100 col FROM t"},
		{"existing TOP below max", "SELECT TOP 50 * FROM t", 100, "SELECT TOP 50 * FROM t"},
		{"existing TOP exceeds max", "SELECT TOP 5000 * FROM t", 100, "SELECT TOP 1000 * FROM t"},
		{"existing DISTINCT TOP exceeds max", "SELECT DISTINCT TOP 5000 col FROM t", 100, "SELECT DISTINCT TOP 1000 col FROM t"},
		{"trailing semicolon", "SELECT * FROM t;", 100, "SELECT TOP 100 * FROM t"},
		{"negative uses default", "SELECT * FROM t", -1, "SELECT TOP 100 * FROM t"},
		{"CTE limits the outer SELECT", "WITH cte AS (SELECT * FROM t) SELECT * FROM cte", 100, "WITH cte AS (SELECT * FROM t) SELECT TOP 100 * FROM cte"},
		{"OFFSET FETCH passes through", "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 20 ROWS ONLY", 100, "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 20 ROWS ONLY"},
		{"parenthesized TOP preserved", "SELECT TOP (50) * FROM t", 100, "SELECT TOP (50) * FROM t"},
		{"parenthesized TOP exceeds max", "SELECT TOP (5000) * FROM t", 100, "SELECT TOP (1000) * FROM t"},
		{"TOP without a space", "SELECT TOP(50) * FROM t", 100, "SELECT TOP(50) * FROM t"},
		{"TOP without a space exceeds max", "SELECT TOP(5000) * FROM t", 100, "SELECT TOP(1000) * FROM t"},
		{"TOP after ALL", "SELECT ALL TOP 5000 id FROM t", 100, "SELECT ALL TOP 1000 id FROM t"},
		{"TOP PERCENT is not a row count", "SELECT TOP (50) PERCENT * FROM t", 100, "SELECT TOP (50) PERCENT * FROM t"},
		{"TOP expression is left alone", "SELECT TOP (5 * 5000) * FROM t", 100, "SELECT TOP (5 * 5000) * FROM t"},
		{"no space after SELECT", "SELECT(id) FROM t", 100, "SELECT TOP 100 (id) FROM t"},
		{"newline after SELECT", "SELECT\n\tid FROM t", 100, "SELECT TOP 100\n\tid FROM t"},
		{"ALL stays before TOP", "SELECT ALL id FROM t", 100, "SELECT ALL TOP 100 id FROM t"},

		// A TOP that is not the outer query's own neither limits it nor may be rewritten.
		{"TOP in subquery is not rewritten", "SELECT COUNT(*) FROM (SELECT TOP 5000 id FROM t) s", 100, "SELECT TOP 100 COUNT(*) FROM (SELECT TOP 5000 id FROM t) s"},
		{"TOP in joined subquery does not limit the outer query", "SELECT t.id FROM t JOIN (SELECT TOP 3 id FROM h) h ON h.id = t.id", 100, "SELECT TOP 100 t.id FROM t JOIN (SELECT TOP 3 id FROM h) h ON h.id = t.id"},
		{"TOP in CTE does not limit the outer query", "WITH c AS (SELECT TOP 5000 id FROM t) SELECT id FROM c", 100, "WITH c AS (SELECT TOP 5000 id FROM t) SELECT TOP 100 id FROM c"},
		{"outer TOP in CTE query is capped", "WITH c AS (SELECT TOP 5000 id FROM t) SELECT TOP 3000 id FROM c", 100, "WITH c AS (SELECT TOP 5000 id FROM t) SELECT TOP 1000 id FROM c"},
		{"several CTEs after a semicolon", ";WITH a (x) AS (SELECT 1), b AS (SELECT 2 AS y) SELECT x FROM a, b", 100, ";WITH a (x) AS (SELECT 1), b AS (SELECT 2 AS y) SELECT TOP 100 x FROM a, b"},
		{"TOP in string", "SELECT * FROM t WHERE m = 'it''s SELECT TOP 5 x'", 100, "SELECT TOP 100 * FROM t WHERE m = 'it''s SELECT TOP 5 x'"},
		{"backslash does not escape a quote", `SELECT * FROM t WHERE p = 'C:\' OR p IN (SELECT TOP 5 p FROM h)`, 100, `SELECT TOP 100 * FROM t WHERE p = 'C:\' OR p IN (SELECT TOP 5 p FROM h)`},
		{"TOP in line comment", "-- was SELECT TOP 10 x\nSELECT * FROM t", 100, "-- was SELECT TOP 10 x\nSELECT TOP 100 * FROM t"},
		{"carriage return ends a comment", "SELECT 1 AS a -- c\rUNION ALL SELECT 2", 100, "SELECT TOP 100 1 AS a -- c\rUNION ALL SELECT TOP 100 2"},
		{"TOP in nested block comment", "/* a /* b */ SELECT TOP 5 x */ SELECT * FROM t", 100, "/* a /* b */ SELECT TOP 5 x */ SELECT TOP 100 * FROM t"},
		{"keywords in quoted identifiers", `SELECT [a]] UNION (], "UNION" FROM t`, 100, `SELECT TOP 100 [a]] UNION (], "UNION" FROM t`},
		{"temp table is not a comment", "SELECT * FROM #t JOIN (SELECT TOP 5 id FROM h) h ON 1 = 1", 100, "SELECT TOP 100 * FROM #t JOIN (SELECT TOP 5 id FROM h) h ON 1 = 1"},

		// TOP and OFFSET cannot be combined, so an OFFSET query is limited by FETCH.
		{"FETCH exceeds max", "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 5000 ROWS ONLY", 100, "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 1000 ROWS ONLY"},
		{"FETCH FIRST ROW exceeds max", "SELECT * FROM t ORDER BY id offset 0 row fetch first (5000) row only", 100, "SELECT * FROM t ORDER BY id offset 0 row fetch first (1000) row only"},
		{"OFFSET without FETCH", "SELECT * FROM t ORDER BY id OFFSET 10 ROWS;", 100, "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 100 ROWS ONLY"},
		{"OFFSET without FETCH before OPTION", "SELECT * FROM t ORDER BY id OFFSET (2 - 1) * 10 ROWS OPTION (RECOMPILE)", 100, "SELECT * FROM t ORDER BY id OFFSET (2 - 1) * 10 ROWS FETCH NEXT 100 ROWS ONLY OPTION (RECOMPILE)"},
		{"FETCH in subquery does not limit the outer query", "SELECT * FROM (SELECT id FROM t ORDER BY id OFFSET 0 ROWS FETCH NEXT 5000 ROWS ONLY) s", 100, "SELECT TOP 100 * FROM (SELECT id FROM t ORDER BY id OFFSET 0 ROWS FETCH NEXT 5000 ROWS ONLY) s"},
		{"offset and fetch in column names", "SELECT kafka_offset, fetch_time FROM t", 100, "SELECT TOP 100 kafka_offset, fetch_time FROM t"},
		{"sum of columns named offset and rows", "SELECT id + offset + rows FROM t", 100, "SELECT TOP 100 id + offset + rows FROM t"},
		{"function named offset", "SELECT dbo.offset(id) rows FROM t", 100, "SELECT TOP 100 dbo.offset(id) rows FROM t"},
		{"names ending in a keyword", "SELECT réunion, @union, #union FROM t", 100, "SELECT TOP 100 réunion, @union, #union FROM t"},
		{"columns named offset and rows", "SELECT offset, rows FROM t ORDER BY offset", 100, "SELECT TOP 100 offset, rows FROM t ORDER BY offset"},

		{"OFFSET expression", "SELECT id FROM t ORDER BY id OFFSET CAST(5 AS int) ROWS FETCH NEXT 5000 ROWS ONLY", 100, "SELECT id FROM t ORDER BY id OFFSET CAST(5 AS int) ROWS FETCH NEXT 1000 ROWS ONLY"},
		{"FETCH expression is left alone", "SELECT id FROM t ORDER BY id OFFSET 0 ROWS FETCH NEXT 5000 / 100 ROWS ONLY", 100, "SELECT id FROM t ORDER BY id OFFSET 0 ROWS FETCH NEXT 5000 / 100 ROWS ONLY"},
		{"ORDER BY columns named offset and rows", "SELECT id FROM t ORDER BY offset + rows, offset + rows, t.offset - t.rows DESC", 100, "SELECT TOP 100 id FROM t ORDER BY offset + rows, offset + rows, t.offset - t.rows DESC"},
		{"non-breaking spaces", "SELECT id FROM t ORDER BY id\u00a0OFFSET 5 ROWS\u00a0FETCH NEXT 5 ROWS ONLY", 100, "SELECT id FROM t ORDER BY id\u00a0OFFSET 5 ROWS\u00a0FETCH NEXT 5 ROWS ONLY"},

		// UNION ALL is limited through its operands.
		{"UNION ALL", "SELECT id FROM a UNION ALL SELECT DISTINCT id FROM b", 100, "SELECT TOP 100 id FROM a UNION ALL SELECT DISTINCT TOP 100 id FROM b"},
		{"UNION ALL with TOP", "SELECT TOP 50000 id FROM a UNION ALL SELECT id FROM b UNION ALL SELECT TOP 20000 id FROM c", 100, "SELECT TOP 1000 id FROM a UNION ALL SELECT TOP 100 id FROM b UNION ALL SELECT TOP 1000 id FROM c"},
		{"UNION ALL with parentheses", "(SELECT TOP 5000 id FROM a) UNION ALL ((SELECT id FROM b))", 100, "(SELECT TOP 1000 id FROM a) UNION ALL ((SELECT TOP 100 id FROM b))"},
		{"parenthesized query", ";((SELECT id FROM t))", 100, ";((SELECT TOP 100 id FROM t))"},
		{"parenthesized query after CTE", "WITH c AS (SELECT TOP 5000 id FROM t) (SELECT TOP 3000 id FROM c)", 100, "WITH c AS (SELECT TOP 5000 id FROM t) (SELECT TOP 1000 id FROM c)"},

		// Other set operations are limited as a whole, and their operands left alone.
		{"UNION", "SELECT id FROM a UNION SELECT id FROM b", 100, "SELECT id FROM a UNION SELECT id FROM b ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY"},
		{"UNION ALL with ORDER BY", "SELECT id FROM a UNION ALL SELECT id FROM b ORDER BY id DESC;", 100, "SELECT id FROM a UNION ALL SELECT id FROM b ORDER BY id DESC OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY"},
		{"EXCEPT with TOP", "SELECT TOP 500 id FROM a EXCEPT SELECT TOP 5000 id FROM b", 100, "SELECT TOP 500 id FROM a EXCEPT SELECT TOP 5000 id FROM b ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 1000 ROWS ONLY"},
		{"UNION with one TOP", "SELECT TOP 500 id FROM a UNION SELECT id FROM b", 100, "SELECT TOP 500 id FROM a UNION SELECT id FROM b ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY"},
		{"no space before FOR", "SELECT id FROM a UNION SELECT id FROM [b]FOR JSON PATH", 100, "SELECT id FROM a UNION SELECT id FROM [b] ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY FOR JSON PATH"},
		{"EXCEPT in parentheses", "(SELECT id FROM a EXCEPT SELECT id FROM b) UNION ALL SELECT id FROM c", 100, "(SELECT id FROM a EXCEPT SELECT id FROM b) UNION ALL SELECT id FROM c ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY"},
		{"EXCEPT in CTE query with trailing clauses", "WITH c AS (SELECT 1 AS id) SELECT id FROM c EXCEPT (SELECT id FROM b) FOR JSON PATH -- end", 100, "WITH c AS (SELECT 1 AS id) SELECT id FROM c EXCEPT (SELECT id FROM b) ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY FOR JSON PATH -- end"},
		{"INTERSECT before OPTION", "SELECT id FROM a INTERSECT SELECT id FROM b ORDER BY id -- x\nOPTION (RECOMPILE)", 100, "SELECT id FROM a INTERSECT SELECT id FROM b ORDER BY id OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY -- x\nOPTION (RECOMPILE)"},
		{"UNION with OFFSET", "SELECT id FROM a UNION SELECT id FROM b ORDER BY id OFFSET 5 ROWS", 100, "SELECT id FROM a UNION SELECT id FROM b ORDER BY id OFFSET 5 ROWS FETCH NEXT 100 ROWS ONLY"},
		{"no space before ORDER", "SELECT 1 UNION SELECT 2ORDER BY 1", 100, "SELECT 1 UNION SELECT 2ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY"},
		{"UNION in subquery", "SELECT id FROM (SELECT id FROM a UNION SELECT id FROM b) s", 100, "SELECT TOP 100 id FROM (SELECT id FROM a UNION SELECT id FROM b) s"},

		// The limit belongs to the query that the batch starts with.
		{"statement after a query", "SELECT id FROM a UNION SELECT id FROM b DECLARE @x int = 1", 100, "SELECT id FROM a UNION SELECT id FROM b ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY DECLARE @x int = 1"},
		{"MERGE after a query", "SELECT id FROM a MERGE INTO t USING s ON t.id = s.id WHEN MATCHED THEN DELETE;", 100, "SELECT TOP 100 id FROM a MERGE INTO t USING s ON t.id = s.id WHEN MATCHED THEN DELETE;"},
		{"MERGE after a UNION", "SELECT id FROM a UNION SELECT id FROM b MERGE INTO t USING s ON t.id = s.id WHEN MATCHED THEN DELETE;", 100, "SELECT id FROM a UNION SELECT id FROM b ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY MERGE INTO t USING s ON t.id = s.id WHEN MATCHED THEN DELETE;"},
		{"MERGE join hint", "SELECT a.id FROM a INNER MERGE JOIN b ON a.id = b.id UNION SELECT id FROM c", 100, "SELECT a.id FROM a INNER MERGE JOIN b ON a.id = b.id UNION SELECT id FROM c ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY"},
		{"MERGE keeps its semicolon", "SELECT 1 AS x; MERGE t USING s ON t.id = s.id WHEN MATCHED THEN DELETE;", 100, "SELECT TOP 100 1 AS x; MERGE t USING s ON t.id = s.id WHEN MATCHED THEN DELETE;"},
		{"query after a query", "SELECT id FROM a SELECT id FROM b UNION SELECT id FROM c", 100, "SELECT TOP 100 id FROM a SELECT id FROM b UNION SELECT id FROM c"},
		{"INSERT after a query", "SELECT 1 AS x; INSERT INTO t SELECT id FROM a ORDER BY id OFFSET 5 ROWS", 100, "SELECT TOP 100 1 AS x; INSERT INTO t SELECT id FROM a ORDER BY id OFFSET 5 ROWS"},
		{"SELECT INTO returns no rows", "SELECT * INTO #t FROM a; WITH c AS (SELECT * FROM #t) SELECT * FROM c", 100, "SELECT * INTO #t FROM a; WITH c AS (SELECT * FROM #t) SELECT TOP 100 * FROM c"},
		{"SELECT INTO from a UNION", "SELECT id INTO #t FROM a UNION SELECT id FROM b", 100, "SELECT id INTO #t FROM a UNION SELECT id FROM b"},
		{"UNION before COMMIT", "SELECT id FROM a UNION SELECT id FROM b COMMIT", 100, "SELECT id FROM a UNION SELECT id FROM b ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 100 ROWS ONLY COMMIT"},
		{"TOP in a batch", "DECLARE @n int = 5; SELECT TOP 5000 id FROM t WHERE n = @n", 100, "DECLARE @n int = 5; SELECT TOP 1000 id FROM t WHERE n = @n"},

		// Only a SELECT is given a limit.
		{"procedure call", "EXEC sp_who", 100, "EXEC sp_who"},
		{"CTE before INSERT", "WITH c AS (SELECT 1 AS x) INSERT INTO t SELECT x FROM c", 100, "WITH c AS (SELECT 1 AS x) INSERT INTO t SELECT x FROM c"},
		{"TOP of another statement", "DELETE TOP (5000) FROM t", 100, "DELETE TOP (5000) FROM t"},
		{"INSERT from a paged SELECT", "INSERT INTO t SELECT id FROM a ORDER BY id OFFSET 0 ROWS FETCH NEXT 5000 ROWS ONLY", 100, "INSERT INTO t SELECT id FROM a ORDER BY id OFFSET 0 ROWS FETCH NEXT 5000 ROWS ONLY"},
		{"batch starting with DECLARE", "DECLARE @n int = 5; SELECT @n", 100, "DECLARE @n int = 5; SELECT @n"},
		{"empty", "", 100, ""},
		{"unterminated string", "SELECT 'a FROM t", 100, "SELECT TOP 100 'a FROM t"},
		{"unterminated comment", "SELECT id /* FROM t", 100, "SELECT TOP 100 id /* FROM t"},
		{"unbalanced parentheses", "SELECT id) FROM (t", 100, "SELECT TOP 100 id) FROM (t"},
		{"SELECT alone", "SELECT", 100, "SELECT TOP 100"},
		{"TOP alone", "SELECT TOP", 100, "SELECT TOP"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := d.EnforceLimit(tt.query, tt.limit)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestMySQLEnforceLimit(t *testing.T) {
	d := &mysqlDialect{}
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{"normal SELECT gets limit", "SELECT * FROM t", 0, "SELECT * FROM t LIMIT 100"},
		{"SHOW TABLES skipped", "SHOW TABLES", 100, "SHOW TABLES"},
		{"DESCRIBE skipped", "DESCRIBE my_table", 100, "DESCRIBE my_table"},
		{"SET skipped", "SET @var = 1", 100, "SET @var = 1"},
		{"show lowercase skipped", "show tables", 100, "show tables"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := d.EnforceLimit(tt.query, tt.limit)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestDialectRegistry(t *testing.T) {
	// ClickHouse
	d, err := DialectFor(ClickHouseDatasourceType)
	require.NoError(t, err)
	assert.Equal(t, 1, d.DefaultFormat())

	// Snowflake
	d, err = DialectFor(SnowflakeDatasourceType)
	require.NoError(t, err)
	assert.Equal(t, 1, d.DefaultFormat())

	// Athena
	d, err = DialectFor(AthenaDatasourceType)
	require.NoError(t, err)
	assert.Equal(t, 1, d.DefaultFormat())

	// MySQL
	d, err = DialectFor(MySQLDatasourceType)
	require.NoError(t, err)
	assert.Equal(t, "table", d.DefaultFormat())

	// PostgreSQL (both types)
	d, err = DialectFor(PostgresDatasourceType)
	require.NoError(t, err)
	assert.Equal(t, "table", d.DefaultFormat())

	d, err = DialectFor(PostgresLegacyDatasourceType)
	require.NoError(t, err)
	assert.Equal(t, "table", d.DefaultFormat())

	// MSSQL
	d, err = DialectFor(MSSQLDatasourceType)
	require.NoError(t, err)
	assert.Equal(t, "table", d.DefaultFormat())

	// Unknown
	_, err = DialectFor("unknown-datasource")
	assert.Error(t, err)
}

func TestMySQLSubstituteMacros(t *testing.T) {
	d := &mysqlDialect{}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)

	t.Run("timeFilter", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT * FROM t WHERE $__timeFilter(ts)", from, to)
		assert.Contains(t, result, "ts BETWEEN '2026-01-01 00:00:00' AND '2026-01-01 01:00:00'")
		assert.NotContains(t, result, "$__timeFilter")
	})

	t.Run("timeFrom and timeTo", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT * FROM t WHERE ts > $__timeFrom() AND ts < $__timeTo()", from, to)
		assert.Contains(t, result, "'2026-01-01 00:00:00'")
		assert.Contains(t, result, "'2026-01-01 01:00:00'")
	})

	t.Run("interval", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT $__interval AS i", from, to)
		assert.NotContains(t, result, "$__interval")
		assert.NotContains(t, result, "s")
	})
	t.Run("macro prefixes stay intact", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT $__to_date, $__to", from, to)
		assert.Equal(t, "SELECT $__to_date, 1767229200000", result)
	})
}

func TestPostgresSubstituteMacros(t *testing.T) {
	d := &postgresDialect{}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)

	t.Run("timeFilter", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT * FROM t WHERE $__timeFilter(ts)", from, to)
		assert.Contains(t, result, "ts BETWEEN '2026-01-01T00:00:00Z' AND '2026-01-01T01:00:00Z'")
		assert.NotContains(t, result, "$__timeFilter")
	})

	// Like Grafana, the bounds are UTC instants: a literal without a zone
	// would be read in the server's TimeZone for timestamptz columns.
	t.Run("timeFilter keeps the zone and milliseconds", func(t *testing.T) {
		ny := time.FixedZone("EST", -5*3600)
		result := d.SubstituteMacros("SELECT * FROM t WHERE $__timeFilter(ts)",
			time.Date(2025, 12, 31, 19, 0, 0, 465e6, ny), time.Date(2025, 12, 31, 20, 0, 0, 465e6, ny))
		assert.Equal(t, "SELECT * FROM t WHERE ts BETWEEN '2026-01-01T00:00:00.465Z' AND '2026-01-01T01:00:00.465Z'", result)
	})

	t.Run("timeFrom and timeTo are untyped UTC literals", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT * FROM t WHERE ts > $__timeFrom() AND ts < $__timeTo()", from, to)
		assert.Equal(t, "SELECT * FROM t WHERE ts > '2026-01-01T00:00:00Z' AND ts < '2026-01-01T01:00:00Z'", result)
	})

	t.Run("interval is bare integer", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT $__interval AS i", from, to)
		assert.NotContains(t, result, "$__interval")
	})
	t.Run("macro prefixes stay intact", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT $__to_date, $__to", from, to)
		assert.Equal(t, "SELECT $__to_date, 1767229200000", result)
	})
}

func TestMSSQLSubstituteMacros(t *testing.T) {
	d := &mssqlDialect{}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)

	t.Run("timeFilter", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT * FROM t WHERE $__timeFilter(ts)", from, to)
		assert.Contains(t, result, "ts BETWEEN '2026-01-01 00:00:00' AND '2026-01-01 01:00:00'")
		assert.NotContains(t, result, "$__timeFilter")
	})

	t.Run("timeFrom and timeTo", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT * FROM t WHERE ts > $__timeFrom() AND ts < $__timeTo()", from, to)
		assert.Contains(t, result, "'2026-01-01 00:00:00'")
		assert.Contains(t, result, "'2026-01-01 01:00:00'")
	})

	t.Run("from and to as epoch ms", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT $__from, $__to", from, to)
		assert.NotContains(t, result, "$__from")
		assert.NotContains(t, result, "$__to")
	})
	t.Run("macro prefixes stay intact", func(t *testing.T) {
		result := d.SubstituteMacros("SELECT $__to_date, $__to", from, to)
		assert.Equal(t, "SELECT $__to_date, 1767229200000", result)
	})
}

func TestSQLQueryResultStructure(t *testing.T) {
	result := SQLQueryResult{
		Columns: []string{"id", "name"},
		Rows: []map[string]interface{}{
			{"id": 1, "name": "test"},
		},
		RowCount:       1,
		ProcessedQuery: "SELECT id, name FROM t LIMIT 100",
	}
	assert.Len(t, result.Columns, 2)
	assert.Equal(t, 1, result.RowCount)
}
