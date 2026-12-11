package sql

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

type trinoDialect struct{}

func init() {
	RegisterDialect(&trinoDialect{})
}

func (d *trinoDialect) DatasourceTypes() []string {
	return []string{TrinoDatasourceType}
}

func (d *trinoDialect) DefaultFormat() interface{} {
	return 1
}

func (d *trinoDialect) ExtraQueryPayloadFields(_ QuerySQLParams) map[string]interface{} {
	return nil
}

func (d *trinoDialect) SubstituteMacros(query string, from, to time.Time) string {
	interval := max(1, int64(to.Sub(from)/time.Second)/1000)
	// Trino's backend expands query macros such as $__timeFilter and $__timeGroup.
	return replaceWholeMacros(query, map[string]string{
		"from":        strconv.FormatInt(from.UnixMilli(), 10),
		"to":          strconv.FormatInt(to.UnixMilli(), 10),
		"interval_ms": strconv.FormatInt(interval*1000, 10),
		"interval":    fmt.Sprintf("%ds", interval),
	})
}

const (
	// A block comment ends at its first */ even when a later comment exists.
	trinoSQLSpace      = `(?:\s|--[^\r\n]*(?:\r?\n|\r|$)|/\*(?:[^*]|\*+[^*/])*\*+/)`
	trinoDecimalDigits = `[0-9](?:_?[0-9])*`
	trinoRowCount      = `(?:0x(?:_?[0-9a-f])+|0o(?:_?[0-7])+|0b(?:_?[01])+|` + trinoDecimalDigits + `)\b`
)

var (
	trinoDecimalInteger = regexp.MustCompile(`^` + trinoDecimalDigits + `$`)
	trinoQueryStart     = regexp.MustCompile(`(?i)^(?:` + trinoSQLSpace + `|\()*(?:select|with|table|values)\b`)
	trinoRowLimit       = regexp.MustCompile(`(?i)^(?:limit` + trinoSQLSpace + `+(all\b|` + trinoRowCount + `)|fetch` +
		trinoSQLSpace + `+(?:first|next)` + trinoSQLSpace + `+(?:(` + trinoRowCount + `)` + trinoSQLSpace + `+)?rows?` +
		trinoSQLSpace + `+(?:only\b|with` + trinoSQLSpace + `+ties\b))` + trinoSQLSpace + `*;?` + trinoSQLSpace + `*$`)
)

func trinoLimitMayFollow(token string) bool {
	// LIMIT and ALL can be identifiers, including in a trailing FROM limit all.
	switch strings.ToLower(token) {
	case "select", "distinct", "from", "join", "table", "as", ".", ",":
		return false
	default:
		return true
	}
}

func (d *trinoDialect) EnforceLimit(query string, limit int) string {
	if !trinoQueryStart.MatchString(query) {
		return query
	}
	if limit <= 0 {
		limit = DefaultSQLLimit
	}
	limit = min(limit, MaxSQLLimit)
	clauses := topLevelLimits(query, trinoRowLimit, true)
	if len(clauses) == 0 {
		return appendSQLLimit(query, limit)
	}
	for i := len(clauses) - 1; i >= 0; i-- {
		clause := clauses[i]
		if clause.start == clause.end {
			// FETCH FIRST ROW ONLY defaults to one row.
			continue
		}
		count := query[clause.start:clause.end]
		replacement := MaxSQLLimit
		if strings.EqualFold(count, "all") {
			replacement = limit
		} else {
			digits := strings.ToLower(strings.ReplaceAll(count, "_", ""))
			base := 10
			if strings.HasPrefix(digits, "0x") || strings.HasPrefix(digits, "0o") || strings.HasPrefix(digits, "0b") {
				base = 0
			}
			if n, err := strconv.ParseUint(digits, base, 64); err == nil && n <= MaxSQLLimit {
				continue
			}
		}
		query = query[:clause.start] + strconv.Itoa(replacement) + query[clause.end:]
	}
	return query
}

// TrinoResultLimit bounds the returned rows even for statements that cannot
// take a LIMIT clause and for FETCH WITH TIES.
func TrinoResultLimit(query string, limit int) int {
	if limit > 0 {
		return min(limit, MaxSQLLimit)
	}
	if !trinoQueryStart.MatchString(query) {
		return DefaultSQLLimit
	}
	return MaxSQLLimit
}

func (d *trinoDialect) ValidateIdentifier(name, field string) error {
	if strings.ContainsRune(name, 0) {
		return fmt.Errorf("invalid %s: must not contain a NUL character", field)
	}
	return nil
}

func quoteTrinoIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func quoteTrinoMetadataName(name string) string {
	// Match Trino's English-locale lowercase normalization before comparing
	// metadata names as strings.
	name = cases.Lower(language.English).String(name)
	return "'" + strings.ReplaceAll(name, "'", "''") + "'"
}

func (d *trinoDialect) runMetadataQuery(ctx context.Context, qr QueryRunner, uid, dsType, query string) ([]map[string]interface{}, error) {
	now := time.Now()
	_, rows, err := qr.RunSQL(ctx, uid, dsType, query, d.DefaultFormat(), now.Add(-time.Hour), now, nil)
	return rows, err
}

func (d *trinoDialect) ListDatabases(ctx context.Context, qr QueryRunner, dsType string, params ListSQLDatabasesParams) (*ListSQLDatabasesResult, error) {
	if err := d.ValidateIdentifier(params.Catalog, "catalog"); err != nil {
		return nil, err
	}

	query := "show catalogs"
	if params.Catalog != "" {
		query = "show schemas from " + quoteTrinoIdentifier(params.Catalog)
	}
	rows, err := d.runMetadataQuery(ctx, qr, params.DatasourceUID, dsType, query)
	if err != nil {
		return nil, err
	}

	databases := make([]SQLDatabaseInfo, 0, len(rows))
	for _, row := range rows {
		if params.Catalog == "" {
			databases = append(databases, SQLDatabaseInfo{Catalog: ToStringFromRow(row["Catalog"])})
		} else {
			databases = append(databases, SQLDatabaseInfo{Catalog: params.Catalog, Schema: ToStringFromRow(row["Schema"])})
		}
	}
	return &ListSQLDatabasesResult{Databases: databases}, nil
}

func (d *trinoDialect) ListTables(ctx context.Context, qr QueryRunner, dsType string, params ListSQLTablesParams) (*ListSQLTablesResult, error) {
	if params.Catalog == "" {
		return nil, fmt.Errorf("catalog is required for Trino; use list_sql_databases to find catalogs")
	}
	if err := d.ValidateIdentifier(params.Catalog, "catalog"); err != nil {
		return nil, err
	}
	if err := d.ValidateIdentifier(params.Schema, "schema"); err != nil {
		return nil, err
	}

	query := "select table_schema, table_name, table_type from " + quoteTrinoIdentifier(params.Catalog) + ".information_schema.tables"
	if params.Schema != "" {
		query += " where table_schema = " + quoteTrinoMetadataName(params.Schema)
	} else {
		query += " where table_schema <> 'information_schema'"
	}
	query += " order by table_schema, table_name limit 500"

	rows, err := d.runMetadataQuery(ctx, qr, params.DatasourceUID, dsType, query)
	if err != nil {
		return nil, err
	}
	tables := make([]SQLTableInfo, 0, len(rows))
	for _, row := range rows {
		tables = append(tables, SQLTableInfo{
			Database: params.Catalog,
			Schema:   ToStringFromRow(row["table_schema"]),
			Name:     ToStringFromRow(row["table_name"]),
			Type:     ToStringFromRow(row["table_type"]),
		})
	}
	return &ListSQLTablesResult{Tables: tables}, nil
}

func (d *trinoDialect) DescribeTable(ctx context.Context, qr QueryRunner, dsType string, params DescribeSQLTableParams) (*DescribeSQLTableResult, error) {
	for _, field := range []struct{ name, value string }{
		{"catalog", params.Catalog}, {"schema", params.Schema}, {"table", params.Table},
	} {
		if field.value == "" {
			return nil, fmt.Errorf("%s is required for Trino", field.name)
		}
		if err := d.ValidateIdentifier(field.value, field.name); err != nil {
			return nil, err
		}
	}

	query := fmt.Sprintf(`select column_name, data_type, is_nullable, column_default, comment
from %s.information_schema.columns
where table_schema = %s and table_name = %s
order by ordinal_position`, quoteTrinoIdentifier(params.Catalog), quoteTrinoMetadataName(params.Schema), quoteTrinoMetadataName(params.Table))
	rows, err := d.runMetadataQuery(ctx, qr, params.DatasourceUID, dsType, query)
	if err != nil {
		return nil, err
	}
	columns := make([]SQLColumnInfo, 0, len(rows))
	for _, row := range rows {
		columns = append(columns, SQLColumnInfo{
			Name:     ToStringFromRow(row["column_name"]),
			Type:     ToStringFromRow(row["data_type"]),
			Nullable: ToStringFromRow(row["is_nullable"]),
			Default:  ToStringFromRow(row["column_default"]),
			Comment:  ToStringFromRow(row["comment"]),
		})
	}
	return &DescribeSQLTableResult{Columns: columns}, nil
}
