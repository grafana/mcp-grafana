package querymodel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sourceMap builds a source map with the given sources, in order, plus the
// fields a real map carries that ReadSources must skip.
func sourceMap(t *testing.T, sources [][2]string) string {
	t.Helper()
	paths := make([]string, len(sources))
	contents := make([]*string, len(sources))
	for i, s := range sources {
		paths[i] = s[0]
		contents[i] = &s[1]
	}
	b, err := json.Marshal(map[string]any{
		"version":        3,
		"file":           "module.js",
		"mappings":       "AAAA,SAASA",
		"sources":        paths,
		"sourcesContent": contents,
		"names":          []string{"a"},
	})
	require.NoError(t, err)
	return string(b)
}

// The shape of a typical SQL plugin: a query interface, a numeric enum, a
// default query, and settings types the query does not reference.
const athenaLikeTypes = `import { SQLQuery } from '@grafana/plugin-ui';

export interface AthenaQuery extends SQLQuery {
  format: FormatOptions;
  /** Where the query runs. */
  connectionArgs: {
    region?: string;
    catalog?: string;
  };
  table?: string;
}

export enum FormatOptions {
  TimeSeries,
  Table,
  Logs,
}

export const defaultQuery: Partial<AthenaQuery> = {
  format: FormatOptions.Table,
  rawSQL: '',
};

export interface AthenaDataSourceOptions {
  defaultRegion?: string;
}

export type Region = 'us-east-1' | 'eu-west-1';
`

const athenaLikeDatasource = `import { DataSourceWithBackend } from '@grafana/runtime';
import { AthenaQuery, AthenaDataSourceOptions } from './types';

export class DataSource extends DataSourceWithBackend<AthenaQuery, AthenaDataSourceOptions> {
  query = 1;
}
`

func TestReadSources(t *testing.T) {
	m := sourceMap(t, [][2]string{
		{"webpack://p/./types.ts", athenaLikeTypes},
		{"webpack://p/../node_modules/@grafana/data/types.ts", "export interface DataQuery { refId: string }"},
		{"webpack://p/webpack/runtime/define.ts", "export const x = 1;"},
		{"webpack://p/../packages/grafana-prometheus/src/types.ts", "export interface PromQuery {}"},
		{"webpack://p/../node_modules/@grafana/prometheus/dist/esm/index.js", "export {}"},
		{"webpack://p/./styles.css", "a {}"},
	})
	src, err := ReadSources(strings.NewReader(m))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"webpack://p/./types.ts", "webpack://p/../packages/grafana-prometheus/src/types.ts"}, keys(src.Files))
	assert.True(t, src.PrometheusLike)
	assert.False(t, src.Declarative)

	src, err = ReadSources(strings.NewReader(sourceMap(t, [][2]string{
		{"webpack://p/../../../packages/declarative-plugin/src/datasource.ts", "export class DataSource {}"},
	})))
	require.NoError(t, err)
	assert.True(t, src.Declarative)
	assert.False(t, src.PrometheusLike)
}

func TestReadSourcesErrors(t *testing.T) {
	_, err := ReadSources(strings.NewReader(`{"sourcesContent":["x"],"sources":["a.ts"]}`))
	assert.ErrorContains(t, err, "before sources")

	_, err = ReadSources(strings.NewReader(`[]`))
	assert.Error(t, err)

	// A null entry in sourcesContent is a source the map does not embed.
	src, err := ReadSources(strings.NewReader(`{"sources":["a.ts"],"sourcesContent":[null]}`))
	require.NoError(t, err)
	assert.Empty(t, src.Files)
}

func TestExtractFromDatasourceClass(t *testing.T) {
	files := map[string]string{"types.ts": athenaLikeTypes, "datasource.ts": athenaLikeDatasource}
	m := NewIndex(files).Extract("", 4096)

	assert.Equal(t, "AthenaQuery", m.Root)
	assert.False(t, m.Guessed)
	assert.Empty(t, m.Missing)
	assert.Empty(t, m.Omitted)
	// The query, the enum it references and its default, nearest first.
	assert.Less(t, strings.Index(m.Text, "interface AthenaQuery"), strings.Index(m.Text, "enum FormatOptions"))
	assert.Less(t, strings.Index(m.Text, "enum FormatOptions"), strings.Index(m.Text, "defaultQuery"))
	assert.Contains(t, m.Text, "/** Where the query runs. */")
	assert.Contains(t, m.Text, "rawSQL: ''")
	// Settings types are not part of the query.
	assert.NotContains(t, m.Text, "AthenaDataSourceOptions")
	assert.NotContains(t, m.Text, "Region")
	assert.NotContains(t, m.Text, "import ")
}

func TestExtractCapNamesOmitted(t *testing.T) {
	var b strings.Builder
	b.WriteString("export interface BigQuery extends DataQuery {\n")
	for i := range 20 {
		b.WriteString("  f" + string(rune('a'+i)) + ": Part" + string(rune('A'+i)) + ";\n")
	}
	b.WriteString("}\n\n")
	for i := range 20 {
		b.WriteString("export interface Part" + string(rune('A'+i)) + " {\n  " + strings.Repeat("x", 80) + ": string;\n}\n\n")
	}
	files := map[string]string{
		"types.ts": b.String(),
		"ds.ts":    "export class DS extends DataSourceWithBackend<BigQuery> {}",
	}
	m := NewIndex(files).Extract("", 1024)

	assert.Equal(t, "BigQuery", m.Root)
	assert.LessOrEqual(t, len(m.Text), 1024)
	assert.True(t, strings.HasPrefix(m.Text, "export interface BigQuery"), "the root is always shown")
	require.NotEmpty(t, m.Omitted)
	assert.Equal(t, "PartT", m.Omitted[len(m.Omitted)-1], "the farthest declarations are the ones left out")
	for _, name := range m.Omitted {
		assert.NotContains(t, m.Text, "interface "+name+" ")
	}

	// A left-out declaration can be asked for by name.
	part := NewIndex(files).Extract("PartT", 1024)
	assert.Equal(t, "PartT", part.Root)
	assert.Contains(t, part.Text, "export interface PartT {")
}

func TestExtractMissingRoot(t *testing.T) {
	// The class names a type that no source declares, as when TypeScript erases
	// a file of types: report it instead of guessing.
	files := map[string]string{
		"ds.ts":    "export class GitHubDataSource extends DataSourceWithBackend<GitHubQuery, Options> {}",
		"enums.ts": "export enum QueryType {\n  Commits = 'Commits',\n}\n",
	}
	m := NewIndex(files).Extract("", 4096)
	assert.Empty(t, m.Root)
	assert.Empty(t, m.Text)
	assert.Equal(t, "GitHubQuery", m.Missing)

	m = NewIndex(files).Extract("NoSuchType", 4096)
	assert.Equal(t, "NoSuchType", m.Missing)
}

func TestExtractFallbackGuessesQueryType(t *testing.T) {
	files := map[string]string{
		"types.ts": `export interface MyQuery extends DataQuery {
  text: string;
}

export interface MyVariableQuery extends DataQuery {
  rawQuery: string;
}
`,
	}
	m := NewIndex(files).Extract("", 4096)
	assert.Equal(t, "MyQuery", m.Root)
	assert.True(t, m.Guessed)
	assert.NotContains(t, m.Text, "MyVariableQuery")
}

func TestExtractTypeAliasAndGenericClass(t *testing.T) {
	files := map[string]string{
		"ds.ts": "export class DataSource<T extends Base = Base> extends DataSourceWithBackend<LokiQuery, Options> {}",
		"types.ts": `export type LokiQuery = DataQuery & {
  expr: string;
  queryType?: LokiQueryType;
};

export type LokiQueryType = 'range' | 'instant'
  | 'stream';

export const unrelated = 1;
`,
	}
	m := NewIndex(files).Extract("", 4096)
	assert.Equal(t, "LokiQuery", m.Root)
	assert.Contains(t, m.Text, "| 'stream';")
	assert.NotContains(t, m.Text, "unrelated")
}

func TestExtractWithoutQueryType(t *testing.T) {
	m := NewIndex(map[string]string{"a.ts": "export const x = 1;"}).Extract("", 4096)
	assert.Equal(t, Model{}, m)
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestExtractNamesUndeclaredParents(t *testing.T) {
	files := map[string]string{
		"ds.ts": "export class DS extends DataSourceWithBackend<LokiQuery, Options> {}",
		"types.ts": `export interface LokiQuery extends LokiQueryFromSchema, DataQuery {
  direction?: string;
}

const queryEditorModeDefaultLocalStorageKey = 'LokiQueryEditorModeDefault';

export const defaultLokiQuery: Partial<LokiQuery> = { direction: 'backward' };
`,
	}
	m := NewIndex(files).Extract("", 4096)
	assert.Equal(t, []string{"LokiQueryFromSchema"}, m.Undeclared)
	assert.Contains(t, m.Text, "defaultLokiQuery")
	assert.NotContains(t, m.Text, "LocalStorageKey", "a const that only mentions the name is not a default query")

	d := NewIndex(files).Extract("defaultLokiQuery", 4096)
	assert.Equal(t, "defaultLokiQuery", d.Root, "a default query named in Omitted can be asked for")
}

func TestExtractGuessKeepsTheNamedType(t *testing.T) {
	// The class names SQLQuery, from Grafana's SQL package: the guess must say
	// so, for the caller has notes for it.
	files := map[string]string{
		"ds.ts":    "export class DS extends DataSourceWithBackend<SQLQuery, Options> {}",
		"types.ts": "export interface MyQuery extends DataQuery {\n  text: string;\n}\n",
	}
	m := NewIndex(files).Extract("", 4096)
	assert.Equal(t, "MyQuery", m.Root)
	assert.True(t, m.Guessed)
	assert.Equal(t, "SQLQuery", m.Missing)
}

func TestExtractIgnoresBracketsInCommentsAndStrings(t *testing.T) {
	files := map[string]string{
		"ds.ts": "export class DS extends DataSourceWithBackend<MyQuery, Options> {}",
		"types.ts": `/* license header */
export interface MyQuery extends DataQuery {
  /** Use a closing } to end the expression. */
  expr: string;
  // a stray ( in a line comment
  sep?: '{';
  last: number;
}

export const after = 1;
`,
	}
	m := NewIndex(files).Extract("", 4096)
	assert.Contains(t, m.Text, "last: number;")
	assert.NotContains(t, m.Text, "license header", "a plain comment is not the declaration's doc")
	assert.NotContains(t, m.Text, "after")
}

func TestExtractWrappedHeading(t *testing.T) {
	files := map[string]string{
		"types.ts": "export interface MyQuery\n  extends MyQueryFromSchema, DataQuery {\n  text: string;\n}\n",
	}
	m := NewIndex(files).Extract("", 4096)
	assert.Equal(t, "MyQuery", m.Root, "a wrapped extends clause still makes a candidate")
	assert.Equal(t, []string{"MyQueryFromSchema"}, m.Undeclared)
}
