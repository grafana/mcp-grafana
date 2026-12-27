package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/internal/datasource"
)

// dsQueryPayload builds the standard /api/ds/query request envelope.
// Each query map should contain datasource-specific fields (refId, datasource, etc.).
func dsQueryPayload(from, to time.Time, queries ...map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"queries": queries,
		"from":    strconv.FormatInt(from.UnixMilli(), 10),
		"to":      strconv.FormatInt(to.UnixMilli(), 10),
	}
}

// lokiLikeDatasourceType reports whether a resolved datasource type is a log
// datasource whose reads must go through the enforced Loki path.
func lokiLikeDatasourceType(t string) bool {
	return t == "loki" || t == victoriaLogsDatasourceType
}

// dsQueryQueries pulls the query list out of an /api/ds/query payload,
// accepting both the []map[string]interface{} that the in-process builders use
// and the []interface{} shape a JSON round-trip produces. ok is false only when
// the payload has no inspectable query list, so the guard can fail closed rather
// than wave through traffic it cannot read.
func dsQueryQueries(payload map[string]interface{}) (queries []map[string]interface{}, ok bool) {
	switch qs := payload["queries"].(type) {
	case []map[string]interface{}:
		return qs, true
	case []interface{}:
		out := make([]map[string]interface{}, 0, len(qs))
		for _, e := range qs {
			m, isMap := e.(map[string]interface{})
			if !isMap {
				return nil, false
			}
			out = append(out, m)
		}
		return out, true
	default:
		return nil, false
	}
}

// dsQueryDatasourceUID reports the datasource UID a single /api/ds/query query
// targets, mirroring the order Grafana's query service resolves it:
//
//  1. "datasource.uid" (or "datasource" as a bare string, the pre-8.3 form) when
//     it names a non-empty UID;
//  2. otherwise the legacy numeric "datasourceId", which cannot be mapped to a
//     type here, so its presence returns ok=false and the caller fails closed;
//  3. otherwise ("", true), meaning "resolve the default".
//
// A "datasource" object that is present but carries no usable UID (missing or
// non-string uid, or an unrecognised shape) returns ok=false so the caller fails
// closed rather than treating it as "no datasource" and waving it through. The
// numeric id is only consulted when the datasource field yields no UID, matching
// Grafana — so a query that carries both a real datasource.uid and a leftover
// datasourceId (as run_panel_query's copied panel targets do) resolves on the
// uid.
func dsQueryDatasourceUID(q map[string]interface{}) (uid string, ok bool) {
	if ds, present := q["datasource"]; present {
		switch v := ds.(type) {
		case string:
			if v != "" {
				return v, true
			}
			// Empty string: fall through to datasourceId / default.
		case map[string]string:
			u, hasUID := v["uid"]
			if !hasUID {
				return "", false // object present but carries no uid
			}
			if u != "" {
				return u, true
			}
			// Empty uid: fall through.
		case map[string]interface{}:
			u, hasUID := v["uid"]
			if !hasUID {
				return "", false // object present but carries no uid
			}
			us, isStr := u.(string)
			if !isStr {
				return "", false // uid present but not a string
			}
			if us != "" {
				return us, true
			}
			// Empty uid: fall through.
		default:
			return "", false // unrecognised datasource shape
		}
	}
	// No usable UID from the datasource field. A legacy numeric datasourceId
	// cannot be resolved to a type here, so refuse under enforcement.
	if _, hasLegacyID := q["datasourceId"]; hasLegacyID {
		return "", false
	}
	// Nothing named the datasource: it resolves to the org default.
	return "", true
}

// enforceLokiDSQuery applies --loki-enforced-matchers at the /api/ds/query
// chokepoint, so every route to a Loki datasource is enforced, not only the
// Loki tools. When enforcement is active it returns a copy of the payload in
// which each query that reaches a Loki datasource has its LogQL "expr"
// rewritten by enforceLogQL; the caller's maps are left untouched, so a caller
// that reuses its query map (the Loki paging loop) is not enforced twice.
//
// The target type is resolved from the UID and never read from the payload,
// whose declared type is caller-influenced (the run_panel_query bypass).
// Queries that cannot be enforced are refused rather than sent:
//
//   - a VictoriaLogs datasource, whose LogsQL the matchers cannot be injected
//     into (mirroring lokiBackendForDatasource);
//   - a Loki query without a string "expr", or one enforceLogQL cannot rewrite;
//   - a query that names no UID, or the magic "default" UID, when any
//     datasource Grafana might resolve it to (a literal "default" datasource
//     or the org default) is a log datasource. The Loki tools always name the
//     UID, and rewriting a query whose target is ambiguous could inject
//     matchers into a non-Loki (e.g. PromQL) expression;
//   - anything that cannot be resolved to a type: an unreadable UID, an
//     unrecognised datasource reference, a legacy numeric datasourceId, or a
//     payload whose query list cannot be inspected.
func enforceLokiDSQuery(ctx context.Context, payload map[string]interface{}) (map[string]interface{}, error) {
	if len(enforcedMatchers(ctx)) == 0 {
		return payload, nil
	}
	queries, ok := dsQueryQueries(payload)
	if !ok {
		return nil, fmt.Errorf("loki label-matcher enforcement is active but the /api/ds/query payload could not be inspected for its target datasources")
	}
	// "" and "default" resolve to different candidate sets, so each is checked
	// on its own.
	defaultChecked := make(map[string]bool, 2)
	typeByUID := make(map[string]string, len(queries))
	enforced := make([]map[string]interface{}, 0, len(queries))
	for _, q := range queries {
		uid, ok := dsQueryDatasourceUID(q)
		if !ok {
			return nil, fmt.Errorf("loki label-matcher enforcement is active: refusing /api/ds/query with a datasource reference that could not be resolved to a type (unrecognised shape or legacy datasourceId)")
		}
		if uid == "" || uid == "default" {
			// No explicit datasource, or the magic "default" UID: refuse if any
			// datasource Grafana might resolve it to is a log datasource. Checked
			// once per payload for each of the two forms.
			if !defaultChecked[uid] {
				defaultChecked[uid] = true
				isLog, resolvable, err := defaultTargetIsLogDatasource(ctx, uid)
				if err != nil {
					return nil, fmt.Errorf("loki label-matcher enforcement is active: refusing /api/ds/query whose default datasource could not be verified: %w", err)
				}
				if !resolvable {
					return nil, fmt.Errorf("loki label-matcher enforcement is active: refusing /api/ds/query because no default datasource could be resolved to verify its type")
				}
				if isLog {
					return nil, fmt.Errorf("loki label-matcher enforcement is active: refusing /api/ds/query that resolves to the default datasource, which may be a log datasource; name the Loki datasource by UID")
				}
			}
			enforced = append(enforced, q)
			continue
		}
		dsType, seen := typeByUID[uid]
		if !seen {
			ds, err := datasource.ByUID(ctx, uid)
			if err != nil {
				return nil, fmt.Errorf("loki label-matcher enforcement is active: refusing /api/ds/query for datasource %q whose type could not be verified: %w", uid, err)
			}
			dsType = ds.Type
			typeByUID[uid] = dsType
		}
		switch dsType {
		case "loki":
			expr, isStr := q["expr"].(string)
			if !isStr {
				return nil, fmt.Errorf("loki label-matcher enforcement is active: refusing /api/ds/query for Loki datasource %q without a LogQL expr", uid)
			}
			enforcedExpr, err := enforceLogQL(ctx, expr)
			if err != nil {
				return nil, err
			}
			eq := maps.Clone(q)
			eq["expr"] = enforcedExpr
			enforced = append(enforced, eq)
		case victoriaLogsDatasourceType:
			return nil, fmt.Errorf("loki label-matcher enforcement is active: refusing to query VictoriaLogs datasource %q because the enforced matchers cannot be applied to LogsQL", uid)
		default:
			enforced = append(enforced, q)
		}
	}
	out := maps.Clone(payload)
	out["queries"] = enforced
	return out, nil
}

// defaultTargetIsLogDatasource reports whether an /api/ds/query query that
// resolves against the default (uid == "" or the magic "default" UID) could
// reach a log datasource. Grafana may resolve such a query to more than one
// datasource depending on version — a datasource whose literal UID is "default"
// (Grafana >= 13 treats "default" as a real UID) and the org default (older
// Grafana, or an absent datasource) — so every candidate is checked and the
// result is true if ANY is a log datasource. resolvable is false when no
// candidate datasource exists, so the caller can fail closed rather than assume
// the query is harmless.
func defaultTargetIsLogDatasource(ctx context.Context, uid string) (isLog bool, resolvable bool, err error) {
	list, err := datasource.List(ctx)
	if err != nil {
		return false, false, err
	}
	for _, ds := range list {
		candidate := ds.IsDefault || (uid == "default" && ds.UID == "default")
		if !candidate {
			continue
		}
		resolvable = true
		if lokiLikeDatasourceType(ds.Type) {
			return true, true, nil
		}
	}
	return false, resolvable, nil
}

// datasourceBatchResponse holds the HTTP status and raw body from /api/ds/query.
// sdkResponse rejects any non-200 status. queryGrafanaBatch decodes the body
// directly to preserve partial results.
type datasourceBatchResponse struct {
	status int
	body   []byte
}

// executeDatasourceBatch posts the batch through doDSQueryRaw, which applies the Loki matcher guard.
func executeDatasourceBatch(ctx context.Context, client *http.Client, baseURL, from, to string, queries []map[string]any, limit int64) (datasourceBatchResponse, error) {
	status, body, err := doDSQueryRaw(ctx, client, baseURL, map[string]any{
		"queries": queries,
		"from":    from,
		"to":      to,
	}, limit)
	return datasourceBatchResponse{status: status, body: body}, err
}

// doDSQuery posts a payload to Grafana's /api/ds/query endpoint and decodes
// the response into the SDK's QueryDataResponse type.
func doDSQuery(ctx context.Context, client *http.Client, baseURL string, payload map[string]interface{}) (*backend.QueryDataResponse, error) {
	return doDSQueryWithLimit(ctx, client, baseURL, payload, defaultResponseLimitBytes)
}

// doDSQueryWithLimit is like doDSQuery but allows overriding the response size limit.
func doDSQueryWithLimit(ctx context.Context, client *http.Client, baseURL string, payload map[string]interface{}, responseLimit int64) (*backend.QueryDataResponse, error) {
	status, body, err := doDSQueryRaw(ctx, client, baseURL, payload, responseLimit)
	if err != nil {
		return nil, err
	}
	return (datasourceBatchResponse{status: status, body: body}).sdkResponse()
}

func (r datasourceBatchResponse) sdkResponse() (*backend.QueryDataResponse, error) {
	if r.status != http.StatusOK {
		return nil, dsQueryFailure(r.status, r.body)
	}

	var queryResp backend.QueryDataResponse
	if err := json.Unmarshal(r.body, &queryResp); err != nil {
		return nil, fmt.Errorf("unmarshaling response: %w", err)
	}

	return &queryResp, nil
}

// doDSQueryRaw posts a payload to /api/ds/query and returns the status and the body of the response as it came, for a
// caller that must not change it. Grafana answers a failed query with a status other than 200 and the results of each
// query, so the body is read for each status. The request and the size limit are those of doDSQuery.
func doDSQueryRaw(ctx context.Context, client *http.Client, baseURL string, payload map[string]interface{}, responseLimit int64) (int, []byte, error) {
	payload, err := enforceLokiDSQuery(ctx, payload)
	if err != nil {
		return 0, nil, err
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, fmt.Errorf("marshaling query payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/ds/query", bytes.NewReader(payloadBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	cfg := mcpgrafana.GrafanaConfigFromContext(ctx)
	if cfg.DatasourceLimiter != nil {
		weights, err := datasourceWeights(ctx, payload)
		if err != nil {
			return 0, nil, err
		}
		release, err := cfg.DatasourceLimiter.Acquire(ctx, baseURL, cfg.OrgID, weights)
		if err != nil {
			return 0, nil, err
		}
		defer release()
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("executing request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := readResponseBody(resp.Body, responseLimit)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("reading response body: %w", err)
	}
	return resp.StatusCode, body, nil
}

// dsQueryFailure is the error of a failed /api/ds/query call. Grafana answers with a status other than 200 and a body of
// {"results":{"<refId>":{"error":"...","status":N}}}; when the body has that shape the error is the message of each
// failed query, without the envelope and its per-query status, which can differ from the HTTP status. Any other body
// is passed on as dsQueryStatusError does.
func dsQueryFailure(status int, body []byte) error {
	var env struct {
		Results map[string]struct {
			Error string `json:"error"`
		} `json:"results"`
	}
	if json.Unmarshal(body, &env) == nil {
		var msgs []string
		for _, refID := range slices.Sorted(maps.Keys(env.Results)) {
			if msg := strings.TrimSpace(env.Results[refID].Error); msg != "" {
				msgs = append(msgs, msg)
			}
		}
		if len(msgs) > 0 {
			return fmt.Errorf("query returned status %d: %s", status, truncateDSQueryError(strings.Join(msgs, "; ")))
		}
	}
	return dsQueryStatusError(status, body)
}

// dsQueryStatusError is the error of a response with a status other than 200, with the start of its body.
func dsQueryStatusError(status int, body []byte) error {
	return fmt.Errorf("query returned status %d: %s", status, body[:min(len(body), dsQueryErrorMaxBytes)])
}

// dsQueryErrorMaxBytes is how much of a failed call's body or message an error carries.
const dsQueryErrorMaxBytes = 1024

// truncateDSQueryError cuts a message to dsQueryErrorMaxBytes, as dsQueryStatusError cuts a body.
func truncateDSQueryError(msg string) string {
	if len(msg) <= dsQueryErrorMaxBytes {
		return msg
	}
	return strings.ToValidUTF8(msg[:dsQueryErrorMaxBytes], "")
}

func trimTrailingSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

// newDSQueryHTTPClient builds an *http.Client suitable for calling Grafana's
// /api/ds/query endpoint, using the Grafana config from the context.
func newDSQueryHTTPClient(ctx context.Context) (*http.Client, string, error) {
	cfg := mcpgrafana.GrafanaConfigFromContext(ctx)
	baseURL := trimTrailingSlash(cfg.URL)

	transport, err := mcpgrafana.BuildTransport(&cfg, nil)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create transport: %w", err)
	}

	return &http.Client{Transport: transport, Timeout: cfg.TimeoutOr(mcpgrafana.DefaultGrafanaClientTimeout), CheckRedirect: refuseRedirect}, baseURL, nil
}

// jsonFloat is a sample value that may be NaN or infinite. JSON numbers can't
// express those, and encoding one fails the whole tool result, so they are
// written as strings, as in Prometheus results.
type jsonFloat float64

func (f jsonFloat) MarshalJSON() ([]byte, error) {
	v := float64(f)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return json.Marshal(strconv.FormatFloat(v, 'f', -1, 64))
	}
	return json.Marshal(v)
}

// tabularCell returns row i of field, with a non-finite float as a jsonFloat.
func tabularCell(field *data.Field, i int) any {
	v, _ := field.ConcreteAt(i)
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case float32:
		f = float64(x)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return jsonFloat(f)
	}
	return field.At(i)
}

// framesToTabularRows converts SDK data frames into row-oriented maps — the
// common format returned by ClickHouse, Snowflake, and Athena tools.
func framesToTabularRows(resp *backend.QueryDataResponse) ([]string, []map[string]interface{}, error) {
	return framesToTabularRowsWithLimit(resp, 0)
}

func framesToTabularRowsWithLimit(resp *backend.QueryDataResponse, maxRows int) ([]string, []map[string]interface{}, error) {
	columns := []string{}
	rows := []map[string]interface{}{}

	for refID, r := range resp.Responses {
		if r.Error != nil {
			return nil, nil, fmt.Errorf("query error (refId=%s): %s", refID, r.Error)
		}

		for _, frame := range r.Frames {
			if maxRows > 0 && len(rows) >= maxRows {
				break
			}
			cols := make([]string, len(frame.Fields))
			for i, field := range frame.Fields {
				cols[i] = field.Name
			}
			columns = cols

			rowCount := frame.Rows()
			if maxRows > 0 {
				rowCount = min(rowCount, maxRows-len(rows))
			}
			for i := 0; i < rowCount; i++ {
				row := make(map[string]interface{})
				for colIdx, colName := range cols {
					row[colName] = tabularCell(frame.Fields[colIdx], i)
				}
				rows = append(rows, row)
			}
		}
	}

	return columns, rows, nil
}
