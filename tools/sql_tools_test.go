//go:build unit

package tools

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/mcp-grafana/v2/tools/sql"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuerySQLVariableFormatting(t *testing.T) {
	for _, tc := range []struct {
		name, reference, want string
	}{
		{name: "bare", reference: "$x", want: "O'Reilly"},
		{name: "braced", reference: "${x}", want: "O'Reilly"},
		{name: "sqlstring", reference: "${x:sqlstring}", want: "'O''Reilly'"},
		{name: "bracketed sqlstring", reference: "[[x:sqlstring]]", want: "'O''Reilly'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var submitted string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/datasources/uid/postgres-uid":
					_ = json.NewEncoder(w).Encode(map[string]string{"uid": "postgres-uid", "type": "postgres"})
				case "/api/ds/query":
					var payload map[string]interface{}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
					submitted = safeString(safeArray(payload, "queries")[0].(map[string]interface{}), "rawSql")
					frames := data.Frames{data.NewFrame("", data.NewField("value", nil, []int64{1}))}
					_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {Frames: frames}}})
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(ts.Close)
			result, err := querySQLHandler(enforceTestCtx(ts, false), sql.QuerySQLParams{
				DatasourceUID: "postgres-uid",
				Query:         "SELECT " + tc.reference + " LIMIT 1",
				Variables:     map[string]string{"x": "O'Reilly"},
			})
			require.NoError(t, err)
			assert.Equal(t, "SELECT "+tc.want+" LIMIT 1", result.ProcessedQuery)
			assert.Equal(t, result.ProcessedQuery, submitted)
		})
	}
}

func TestQuerySQLTrinoResultLimit(t *testing.T) {
	// Use two frames to verify the cap applies across the whole response.
	values := make([]int64, sql.MaxSQLLimit+1)
	for i := range values {
		values[i] = int64(i)
	}
	frames := data.Frames{
		data.NewFrame("", data.NewField("value", nil, values[:1])),
		data.NewFrame("", data.NewField("value", nil, values[1:])),
	}
	for _, tc := range []struct {
		name, datasourceType, query string
		limit, want                 int
	}{
		{"show requested", sql.TrinoDatasourceType, "show catalogs", 1, 1},
		{"show default", sql.TrinoDatasourceType, "show functions", 0, sql.DefaultSQLLimit},
		{"ties requested", sql.TrinoDatasourceType, "select value from t order by value fetch first row with ties", 2, 2},
		{"ties maximum", sql.TrinoDatasourceType, "select value from t order by value fetch first row with ties", 0, sql.MaxSQLLimit},
		{"other datasource", "postgres", "select value from t limit 1000", 1, len(values)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/datasources/uid/test-ds":
					_ = json.NewEncoder(w).Encode(map[string]string{"uid": "test-ds", "type": tc.datasourceType})
				case "/api/ds/query":
					var payload struct {
						Queries []struct {
							RawSQL string `json:"rawSql"`
						} `json:"queries"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Queries) != 1 {
						t.Errorf("invalid query payload: %v", err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					assert.Equal(t, tc.query, payload.Queries[0].RawSQL)
					_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {Frames: frames}}})
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(ts.Close)
			result, err := querySQLHandler(enforceTestCtx(ts, false), sql.QuerySQLParams{
				DatasourceUID: "test-ds", Query: tc.query, Limit: tc.limit,
			})
			require.NoError(t, err)
			require.Len(t, result.Rows, tc.want)
			assert.Equal(t, tc.want, result.RowCount)
			assert.Equal(t, int64(tc.want-1), result.Rows[tc.want-1]["value"])
			assert.Equal(t, []string{"value"}, result.Columns)
			assert.Equal(t, tc.query, result.ProcessedQuery)
		})
	}
}

// ClickHouse answers avg() over no rows with NaN and x/0 with Inf.
func TestQuerySQLNonFiniteValues(t *testing.T) {
	nan := math.NaN()
	frame := data.NewFrame("",
		data.NewField("avg", nil, []*float64{&nan}),
		data.NewField("ratio", nil, []float64{math.Inf(1)}),
		data.NewField("neg", nil, []float32{float32(math.Inf(-1))}),
		data.NewField("finite", nil, []float64{1.5}),
		data.NewField("missing", nil, []*float64{nil}),
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources/uid/ch":
			_ = json.NewEncoder(w).Encode(map[string]string{"uid": "ch", "type": "grafana-clickhouse-datasource"})
		case "/api/ds/query":
			_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {Frames: data.Frames{frame}}}})
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	result, err := QuerySQL.Handler(enforceTestCtx(ts, false), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "query_sql", Arguments: json.RawMessage(`{"datasourceUid":"ch","query":"SELECT 1"}`)},
	})
	require.NoError(t, err)
	require.Len(t, result.Content, 1)
	text := result.Content[0].(*mcp.TextContent).Text
	require.False(t, result.IsError, text)

	var got struct {
		Rows []map[string]any `json:"rows"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &got))
	assert.Equal(t, []map[string]any{{"avg": "NaN", "ratio": "+Inf", "neg": "-Inf", "finite": 1.5, "missing": nil}}, got.Rows)
}

// An empty datasourceUid gets an error saying it is required, not a failed lookup.
func TestSQLToolsRequireDatasourceUID(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s", r.URL.Path)
	}))
	defer ts.Close()
	ctx := mockDatasourcesCtx(ts)

	for name, call := range map[string]func() error{
		"query_sql": func() error {
			_, err := querySQLHandler(ctx, sql.QuerySQLParams{Query: "SELECT 1"})
			return err
		},
		"list_sql_databases": func() error {
			_, err := listSQLDatabasesHandler(ctx, sql.ListSQLDatabasesParams{DatasourceUID: " "})
			return err
		},
		"list_sql_tables": func() error {
			_, err := listSQLTablesHandler(ctx, sql.ListSQLTablesParams{})
			return err
		},
		"describe_sql_table": func() error {
			_, err := describeSQLTableHandler(ctx, sql.DescribeSQLTableParams{})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.EqualError(t, call(), "datasourceUid is required; use list_datasources to find SQL datasources")
		})
	}
}
