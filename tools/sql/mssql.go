package sql

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type mssqlDialect struct{}

func init() {
	RegisterDialect(&mssqlDialect{})
}

func (d *mssqlDialect) DatasourceTypes() []string {
	return []string{MSSQLDatasourceType}
}

func (d *mssqlDialect) DefaultFormat() interface{} {
	return "table"
}

func (d *mssqlDialect) ValidateIdentifier(name, field string) error {
	return ValidateSQLIdentifier(name, field)
}

func (d *mssqlDialect) ExtraQueryPayloadFields(_ QuerySQLParams) map[string]interface{} {
	return nil
}

func (d *mssqlDialect) SubstituteMacros(query string, from, to time.Time) string {
	fromStr := from.UTC().Format("2006-01-02 15:04:05")
	toStr := to.UTC().Format("2006-01-02 15:04:05")
	fromMillis := from.UnixMilli()
	toMillis := to.UnixMilli()

	rangeSeconds := to.Unix() - from.Unix()
	intervalSeconds := rangeSeconds / 1000
	if intervalSeconds < 1 {
		intervalSeconds = 1
	}

	timeFilterRe := regexp.MustCompile(`\$__timeFilter\(([^)]+)\)`)
	query = timeFilterRe.ReplaceAllStringFunc(query, func(match string) string {
		submatch := timeFilterRe.FindStringSubmatch(match)
		if len(submatch) > 1 {
			column := strings.TrimSpace(submatch[1])
			return fmt.Sprintf("%s BETWEEN '%s' AND '%s'", column, fromStr, toStr)
		}
		return match
	})

	query = strings.ReplaceAll(query, "$__timeFrom()", fmt.Sprintf("'%s'", fromStr))
	query = strings.ReplaceAll(query, "$__timeTo()", fmt.Sprintf("'%s'", toStr))
	// Whole-token replacement: $__to must not touch $__toTime or a $__to_date variable.
	query = replaceWholeMacros(query, map[string]string{
		"from":        strconv.FormatInt(fromMillis, 10),
		"to":          strconv.FormatInt(toMillis, 10),
		"interval_ms": strconv.FormatInt(intervalSeconds*1000, 10),
		"interval":    fmt.Sprintf("%d", intervalSeconds),
	})

	return query
}

// EnforceLimit limits the first query of a batch that returns rows. T-SQL has no
// LIMIT: a SELECT is limited by TOP, and a query with an OFFSET by FETCH, because
// the two cannot be combined. Like EnforceSQLLimit, it leaves subqueries, comments
// and quoted text alone. A row count that isn't a literal is left alone as well.
func (d *mssqlDialect) EnforceLimit(query string, limit int) string {
	if limit <= 0 {
		limit = DefaultSQLLimit
	}
	limit = min(limit, MaxSQLLimit)

	tokens := mssqlTopLevelTokens(query)
	start, end := tokens.nextQuery(0)
	q := tokens.clauses(start, end)
	for q.into {
		start, end = tokens.nextQuery(end)
		q = tokens.clauses(start, end)
	}

	var edits []mssqlEdit
	capCount := func(i int) {
		t := tokens.at(i)
		if m := mssqlRowCountRe.FindStringSubmatchIndex(t.text); m != nil {
			if n, err := strconv.Atoi(t.text[m[2]:m[3]]); err != nil || n > MaxSQLLimit {
				edits = append(edits, mssqlEdit{t.start + m[2], t.start + m[3], strconv.Itoa(MaxSQLLimit)})
			}
		}
	}
	insertAfter := func(i int, text string) {
		at := tokens[i].end
		if at < len(query) && !strings.ContainsRune(" \t\r\n;)", rune(query[at])) {
			text += " "
		}
		edits = append(edits, mssqlEdit{at, at, text})
	}

	// Each operand of a UNION ALL gets its own limit, which needs no sort. Any
	// other combination has to be limited as a whole: a TOP on the operands of an
	// EXCEPT, or on those of a sorted UNION ALL, changes which rows come out.
	combined := q.distinct || q.unionAll && q.ordered
	allTop := true
	for i := range tokens {
		if !tokens.is(i, "SELECT") {
			continue
		}
		last := i
		if tokens.is(i+1, "ALL", "DISTINCT") {
			last++
		}
		inQuery := i >= start && i < end
		switch top := tokens.is(last+1, "TOP"); {
		case inQuery && combined:
			allTop = allTop && top
		case top:
			capCount(last + 2)
		case inQuery && q.offsetRows < 0:
			insertAfter(last, fmt.Sprintf(" TOP %d", limit))
		}
	}

	if combined && allTop {
		// The query already limits its rows, so only the maximum applies.
		limit = MaxSQLLimit
	}
	switch {
	case q.offsetRows >= 0 && tokens.is(q.offsetRows+1, "FETCH"):
		if tokens.is(q.offsetRows+4, "ROW", "ROWS") {
			capCount(q.offsetRows + 3)
		}
	case q.offsetRows >= 0:
		insertAfter(q.offsetRows, fmt.Sprintf(" FETCH NEXT %d ROWS ONLY", limit))
	case combined:
		text := fmt.Sprintf(" OFFSET 0 ROWS FETCH NEXT %d ROWS ONLY", limit)
		if !q.ordered {
			// OFFSET needs an ORDER BY. The first column can be sorted, since
			// UNION, EXCEPT and INTERSECT already compare it.
			text = " ORDER BY 1" + text
		}
		insertAfter(q.last, text)
	}

	query = applyMSSQLEdits(query, edits)
	if start < end && end >= len(tokens)-1 {
		query = strings.TrimSuffix(strings.TrimSpace(query), ";")
	}
	return query
}

// mssqlEdit replaces query[start:end] with text.
type mssqlEdit struct {
	start, end int
	text       string
}

func applyMSSQLEdits(query string, edits []mssqlEdit) string {
	slices.SortFunc(edits, func(a, b mssqlEdit) int { return a.start - b.start })
	var out strings.Builder
	done := 0
	for _, e := range edits {
		out.WriteString(query[done:e.start])
		out.WriteString(e.text)
		done = e.end
	}
	out.WriteString(query[done:])
	return out.String()
}

// mssqlRowCountRe matches a literal row count: 10 or (10).
var mssqlRowCountRe = regexp.MustCompile(`^\(?\s*(\d+)\s*\)?$`)

// mssqlToken is a word, a number, a quoted name or string, a parenthesized group
// or a single punctuation character.
type mssqlToken struct {
	text       string
	start, end int
}

type mssqlTokens []mssqlToken

func (t mssqlTokens) at(i int) mssqlToken {
	if i < 0 || i >= len(t) {
		return mssqlToken{}
	}
	return t[i]
}

func (t mssqlTokens) is(i int, words ...string) bool {
	return slices.ContainsFunc(words, func(word string) bool {
		return strings.EqualFold(t.at(i).text, word)
	})
}

// startsOperand reports whether a SELECT at i would be the operand of a set
// operator.
func (t mssqlTokens) startsOperand(i int) bool {
	for t.is(i-1, "(") {
		i--
	}
	return t.is(i-1, "UNION", "EXCEPT", "INTERSECT") || t.is(i-1, "ALL") && t.is(i-2, "UNION")
}

// nextQuery returns the range of the query that starts at from, beginning with its
// first SELECT after any CTEs. The range is empty if another kind of statement
// starts there.
func (t mssqlTokens) nextQuery(from int) (start, end int) {
	start = from
	for t.is(start, ";", "(") {
		start++
	}
	if t.is(start, "WITH") {
		for start < len(t) && !t.is(start, "SELECT", "INSERT", "UPDATE", "DELETE", "MERGE") {
			start++
		}
	}
	if !t.is(start, "SELECT") {
		return from, from
	}
	// T-SQL doesn't require a semicolon between statements.
	for end = start + 1; end < len(t); end++ {
		if t.is(end, "SELECT") && !t.startsOperand(end) ||
			t.is(end, "MERGE") && !t.is(end+1, "JOIN") ||
			t.is(end, ";", "ALTER", "BEGIN", "COMMIT", "CREATE", "DECLARE", "DELETE", "DROP", "EXEC", "EXECUTE",
				"IF", "INSERT", "PRINT", "RETURN", "ROLLBACK", "SET", "TRUNCATE", "UPDATE", "USE", "WAITFOR", "WHILE") {
			break
		}
	}
	return start, end
}

type mssqlClauses struct {
	unionAll   bool
	distinct   bool // has a UNION, EXCEPT or INTERSECT, which remove duplicates
	into       bool // creates a table instead of returning rows
	ordered    bool
	offsetRows int // the ROWS of the OFFSET clause, or -1
	last       int // the last token before a trailing OPTION or FOR clause
}

func (t mssqlTokens) clauses(start, end int) mssqlClauses {
	c := mssqlClauses{offsetRows: -1}
	for i := start; i < end; i++ {
		switch {
		case t.is(i, "OPTION"), t.is(i, "FOR") && t.is(i+1, "BROWSE", "JSON", "XML"):
			return c
		case t.is(i, "UNION") && t.is(i+1, "ALL"):
			c.unionAll = true
		case t.is(i, "UNION", "EXCEPT", "INTERSECT"):
			c.distinct = true
		case t.is(i, "INTO"):
			c.into = true
		case t.is(i, "ORDER"):
			c.ordered = true
		case c.ordered && t.is(i, "OFFSET") && !t.is(i-1, "BY", ",", "."):
			// OFFSET, ROW and ROWS can also be column names.
			for j := i + 1; j < end && !t.is(j, ","); j++ {
				if t.is(j, "ROW", "ROWS") {
					c.offsetRows = j
					break
				}
			}
		}
		c.last = i
	}
	return c
}

// mssqlTopLevelTokens splits a query into tokens, leaving out comments. It keeps
// a parenthesized group whole, unless the parentheses enclose the outer query or
// an operand of it.
func mssqlTopLevelTokens(query string) mssqlTokens {
	var tokens mssqlTokens
	depth, group := 0, 0
	for i := 0; i < len(query); {
		start := i
		r, size := utf8.DecodeRuneInString(query[i:])
		switch {
		case strings.HasPrefix(query[i:], "--"):
			i = indexAfterAny(query, i, "\r\n")
			continue
		case strings.HasPrefix(query[i:], "/*"):
			i = skipMSSQLBlockComment(query, i)
			continue
		case unicode.IsSpace(r):
			i += size
			continue
		case r == '\'' || r == '"' || r == '[':
			i = skipMSSQLQuoted(query, i)
		case r >= '0' && r <= '9':
			for i < len(query) && query[i] >= '0' && query[i] <= '9' {
				i++
			}
		case isMSSQLWordRune(r):
			for i < len(query) && isMSSQLWordRune(r) {
				i += size
				r, size = utf8.DecodeRuneInString(query[i:])
			}
		case r == '(' && (depth > 0 || !tokens.enclosesQuery()):
			if depth == 0 {
				group = i
			}
			depth++
			i++
			continue
		case r == ')' && depth > 0:
			depth--
			start = group
			i++
		default:
			i += size
		}
		if depth == 0 {
			tokens = append(tokens, mssqlToken{query[start:i], start, i})
		}
	}
	return tokens
}

// enclosesQuery reports whether a parenthesis after these tokens encloses the
// outer query or an operand of it, rather than a subquery or an expression.
func (t mssqlTokens) enclosesQuery() bool {
	last := len(t) - 1
	if last < 0 || t.is(last, "(", ";") || t.startsOperand(last+1) {
		return true
	}
	// WITH c AS (...) (SELECT ...)
	return t[last].text[0] == '(' && !slices.ContainsFunc(t, func(token mssqlToken) bool {
		return strings.EqualFold(token.text, "SELECT")
	})
}

// indexAfterAny returns the offset after the first of chars in s[from:], or the
// end of s.
func indexAfterAny(s string, from int, chars string) int {
	if i := strings.IndexAny(s[from:], chars); i >= 0 {
		return from + i + 1
	}
	return len(s)
}

// skipMSSQLBlockComment returns the end of the comment at i. Unlike in most
// dialects, block comments nest.
func skipMSSQLBlockComment(query string, i int) int {
	i += len("/*")
	for depth := 1; depth > 0 && i < len(query); {
		switch {
		case strings.HasPrefix(query[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(query[i:], "*/"):
			depth--
			i += 2
		default:
			i++
		}
	}
	return i
}

// skipMSSQLQuoted returns the end of the string or quoted name at i. Doubling
// the closing quote escapes it; a backslash does not.
func skipMSSQLQuoted(query string, i int) int {
	closing := string(query[i])
	if closing == "[" {
		closing = "]"
	}
	i = indexAfterAny(query, i+1, closing)
	for i < len(query) && query[i:i+1] == closing {
		i = indexAfterAny(query, i+1, closing)
	}
	return i
}

// isMSSQLWordRune reports whether r can be part of a keyword, a name, a variable
// (@v) or a temp table (#t).
func isMSSQLWordRune(r rune) bool {
	return r == '@' || r == '#' || r >= utf8.RuneSelf && !unicode.IsSpace(r) || r < utf8.RuneSelf && isSQLWordByte(byte(r))
}

func (d *mssqlDialect) ListDatabases(ctx context.Context, qr QueryRunner, dsType string, params ListSQLDatabasesParams) (*ListSQLDatabasesResult, error) {
	if err := d.ValidateIdentifier(params.Database, "database"); err != nil {
		return nil, err
	}

	from := "INFORMATION_SCHEMA.SCHEMATA"
	if params.Database != "" {
		from = fmt.Sprintf("%s.INFORMATION_SCHEMA.SCHEMATA", params.Database)
	}

	query := fmt.Sprintf(`SELECT CATALOG_NAME, SCHEMA_NAME
FROM %s
WHERE SCHEMA_NAME NOT IN ('INFORMATION_SCHEMA', 'sys', 'guest', 'db_owner', 'db_accessadmin', 'db_securityadmin', 'db_ddladmin', 'db_backupoperator', 'db_datareader', 'db_datawriter', 'db_denydatareader', 'db_denydatawriter')
ORDER BY SCHEMA_NAME`, from)

	_, rows, err := qr.RunSQL(ctx, params.DatasourceUID, dsType, query, d.DefaultFormat(), time.Now().Add(-time.Hour), time.Now(), nil)
	if err != nil {
		return nil, err
	}

	dbs := make([]SQLDatabaseInfo, 0, len(rows))
	for _, row := range rows {
		dbs = append(dbs, SQLDatabaseInfo{
			Database: ToStringFromRow(row["CATALOG_NAME"]),
			Schema:   ToStringFromRow(row["SCHEMA_NAME"]),
		})
	}
	return &ListSQLDatabasesResult{Databases: dbs}, nil
}

func (d *mssqlDialect) ListTables(ctx context.Context, qr QueryRunner, dsType string, params ListSQLTablesParams) (*ListSQLTablesResult, error) {
	if err := d.ValidateIdentifier(params.Database, "database"); err != nil {
		return nil, err
	}
	if err := d.ValidateIdentifier(params.Schema, "schema"); err != nil {
		return nil, err
	}

	from := "INFORMATION_SCHEMA.TABLES"
	if params.Database != "" {
		from = fmt.Sprintf("%s.INFORMATION_SCHEMA.TABLES", params.Database)
	}

	query := fmt.Sprintf("SELECT TOP 500 TABLE_CATALOG, TABLE_SCHEMA, TABLE_NAME, TABLE_TYPE\nFROM %s\nWHERE TABLE_SCHEMA NOT IN ('INFORMATION_SCHEMA', 'sys')", from)
	if params.Schema != "" {
		query += fmt.Sprintf(" AND TABLE_SCHEMA = '%s'", params.Schema)
	}
	query += " ORDER BY TABLE_SCHEMA, TABLE_NAME"

	_, rows, err := qr.RunSQL(ctx, params.DatasourceUID, dsType, query, d.DefaultFormat(), time.Now().Add(-time.Hour), time.Now(), nil)
	if err != nil {
		return nil, err
	}

	tables := make([]SQLTableInfo, 0, len(rows))
	for _, row := range rows {
		tables = append(tables, SQLTableInfo{
			Database: ToStringFromRow(row["TABLE_CATALOG"]),
			Schema:   ToStringFromRow(row["TABLE_SCHEMA"]),
			Name:     ToStringFromRow(row["TABLE_NAME"]),
			Type:     ToStringFromRow(row["TABLE_TYPE"]),
		})
	}
	return &ListSQLTablesResult{Tables: tables}, nil
}

func (d *mssqlDialect) DescribeTable(ctx context.Context, qr QueryRunner, dsType string, params DescribeSQLTableParams) (*DescribeSQLTableResult, error) {
	if params.Table == "" {
		return nil, fmt.Errorf("table is required")
	}
	if err := d.ValidateIdentifier(params.Database, "database"); err != nil {
		return nil, err
	}
	if err := d.ValidateIdentifier(params.Schema, "schema"); err != nil {
		return nil, err
	}
	if err := d.ValidateIdentifier(params.Table, "table"); err != nil {
		return nil, err
	}

	schema := params.Schema
	if schema == "" {
		schema = "dbo"
	}

	from := "INFORMATION_SCHEMA.COLUMNS"
	if params.Database != "" {
		from = fmt.Sprintf("%s.INFORMATION_SCHEMA.COLUMNS", params.Database)
	}

	query := fmt.Sprintf(`SELECT COLUMN_NAME, DATA_TYPE, IS_NULLABLE, COLUMN_DEFAULT
FROM %s
WHERE TABLE_SCHEMA = '%s' AND TABLE_NAME = '%s'
ORDER BY ORDINAL_POSITION`, from, schema, params.Table)

	_, rows, err := qr.RunSQL(ctx, params.DatasourceUID, dsType, query, d.DefaultFormat(), time.Now().Add(-time.Hour), time.Now(), nil)
	if err != nil {
		return nil, err
	}

	result := make([]SQLColumnInfo, 0, len(rows))
	for _, row := range rows {
		result = append(result, SQLColumnInfo{
			Name:     ToStringFromRow(row["COLUMN_NAME"]),
			Type:     ToStringFromRow(row["DATA_TYPE"]),
			Nullable: ToStringFromRow(row["IS_NULLABLE"]),
			Default:  ToStringFromRow(row["COLUMN_DEFAULT"]),
		})
	}
	return &DescribeSQLTableResult{Columns: result}, nil
}
