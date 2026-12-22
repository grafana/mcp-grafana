package tools

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRelativeTime(t *testing.T) {
	const day = 24 * time.Hour
	const week = 7 * day

	testCases := []struct {
		name          string
		input         string
		expectedError bool
		expectedDelta time.Duration // Expected time difference from now
		isMonthCase   bool          // Special handling for month arithmetic
		isYearCase    bool          // Special handling for year arithmetic
	}{
		{
			name:          "now",
			input:         "now",
			expectedError: false,
			expectedDelta: 0,
		},
		{
			name:          "now-1h",
			input:         "now-1h",
			expectedError: false,
			expectedDelta: -1 * time.Hour,
		},
		{
			name:          "now-30m",
			input:         "now-30m",
			expectedError: false,
			expectedDelta: -30 * time.Minute,
		},
		{
			name:          "now-1d",
			input:         "now-1d",
			expectedError: false,
			expectedDelta: -24 * time.Hour,
		},
		{
			name:          "now-1w",
			input:         "now-1w",
			expectedError: false,
			expectedDelta: -week,
		},
		{
			name:          "now-1M",
			input:         "now-1M",
			expectedError: false,
			isMonthCase:   true,
		},
		{
			name:          "now-1y",
			input:         "now-1y",
			expectedError: false,
			isYearCase:    true,
		},
		{
			name:          "now-1.5h",
			input:         "now-1.5h",
			expectedError: true,
		},
		{
			name:          "invalid format",
			input:         "yesterday",
			expectedError: true,
		},
		{
			name:          "empty string",
			input:         "",
			expectedError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			result, err := parseTime(tc.input)

			if tc.expectedError {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)

			if tc.input == "now" {
				// For "now", the result should be very close to the current time
				// Allow a small tolerance for execution time
				diff := result.Sub(now)
				assert.Less(t, diff.Abs(), 2*time.Second, "Time difference should be less than 2 seconds")
			} else if tc.isMonthCase {
				// The datemath library (used by parseTime) defaults to UTC for
				// calendar arithmetic, so use UTC to avoid DST differences.
				expected := now.UTC().AddDate(0, -1, 0)
				diff := result.Sub(expected)
				assert.Less(t, diff.Abs(), 2*time.Second, "Time difference should be less than 2 seconds")
			} else if tc.isYearCase {
				expected := now.UTC().AddDate(-1, 0, 0)
				diff := result.Sub(expected)
				assert.Less(t, diff.Abs(), 2*time.Second, "Time difference should be less than 2 seconds")
			} else {
				// For other relative times, compare with the expected delta from now
				expected := now.Add(tc.expectedDelta)
				diff := result.Sub(expected)
				assert.Less(t, diff.Abs(), 2*time.Second, "Time difference should be less than 2 seconds")
			}
		})
	}
}

func TestIsPrometheusResultEmptyOrNaN(t *testing.T) {
	testCases := []struct {
		name     string
		value    model.Value
		expected bool
	}{
		{
			name:     "empty matrix",
			value:    model.Matrix{},
			expected: true,
		},
		{
			name: "matrix with valid values",
			value: model.Matrix{
				&model.SampleStream{
					Metric: model.Metric{"__name__": "test"},
					Values: []model.SamplePair{
						{Timestamp: 1000, Value: 1.5},
						{Timestamp: 2000, Value: 2.5},
					},
				},
			},
			expected: false,
		},
		{
			name: "matrix with all NaN values",
			value: model.Matrix{
				&model.SampleStream{
					Metric: model.Metric{"__name__": "test"},
					Values: []model.SamplePair{
						{Timestamp: 1000, Value: model.SampleValue(math.NaN())},
						{Timestamp: 2000, Value: model.SampleValue(math.NaN())},
					},
				},
			},
			expected: true,
		},
		{
			name: "matrix with mixed NaN and valid values",
			value: model.Matrix{
				&model.SampleStream{
					Metric: model.Metric{"__name__": "test"},
					Values: []model.SamplePair{
						{Timestamp: 1000, Value: model.SampleValue(math.NaN())},
						{Timestamp: 2000, Value: 1.5},
					},
				},
			},
			expected: false,
		},
		{
			name:     "empty vector",
			value:    model.Vector{},
			expected: true,
		},
		{
			name: "vector with valid values",
			value: model.Vector{
				&model.Sample{
					Metric:    model.Metric{"__name__": "test"},
					Timestamp: 1000,
					Value:     1.5,
				},
			},
			expected: false,
		},
		{
			name: "vector with all NaN values",
			value: model.Vector{
				&model.Sample{
					Metric:    model.Metric{"__name__": "test"},
					Timestamp: 1000,
					Value:     model.SampleValue(math.NaN()),
				},
			},
			expected: true,
		},
		{
			name:     "nil value",
			value:    nil,
			expected: false,
		},
		{
			name:     "scalar value",
			value:    &model.Scalar{Value: 1.5, Timestamp: 1000},
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := isPrometheusResultEmptyOrNaN(tc.value)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestQueryPrometheusHistogramParams(t *testing.T) {
	t.Run("histogram query generation with labels", func(t *testing.T) {
		params := QueryPrometheusHistogramParams{
			DatasourceUID: "prometheus",
			Metric:        "http_request_duration_seconds",
			Percentile:    95,
			Labels:        `job="api"`,
			RateInterval:  "5m",
		}

		// Test that the parameters are valid
		assert.Equal(t, "prometheus", params.DatasourceUID)
		assert.Equal(t, "http_request_duration_seconds", params.Metric)
		assert.Equal(t, float64(95), params.Percentile)
		assert.Equal(t, `job="api"`, params.Labels)
		assert.Equal(t, "5m", params.RateInterval)
	})

	t.Run("histogram query generation without labels", func(t *testing.T) {
		params := QueryPrometheusHistogramParams{
			DatasourceUID: "prometheus",
			Metric:        "http_request_duration_seconds",
			Percentile:    99,
		}

		// Test that the parameters are valid with defaults
		assert.Equal(t, "prometheus", params.DatasourceUID)
		assert.Equal(t, "http_request_duration_seconds", params.Metric)
		assert.Equal(t, float64(99), params.Percentile)
		assert.Equal(t, "", params.Labels)
		assert.Equal(t, "", params.RateInterval)
	})

	t.Run("percentile to quantile conversion", func(t *testing.T) {
		testCases := []struct {
			percentile float64
			quantile   float64
		}{
			{50, 0.5},
			{90, 0.9},
			{95, 0.95},
			{99, 0.99},
			{99.9, 0.999},
		}

		for _, tc := range testCases {
			quantile := tc.percentile / 100.0
			assert.InDelta(t, tc.quantile, quantile, 0.0001)
		}
	})
}

func TestPrometheusHistogramResult(t *testing.T) {
	t.Run("result with hints", func(t *testing.T) {
		result := &PrometheusHistogramResult{
			Result: model.Matrix{},
			Query:  "histogram_quantile(0.95, sum(rate(http_bucket[5m])) by (le))",
			Hints: []string{
				"No data found or result is NaN. Possible reasons:",
				"- Histogram metric may not exist",
			},
		}

		assert.NotNil(t, result.Hints)
		assert.Len(t, result.Hints, 2)
		assert.Contains(t, result.Query, "histogram_quantile")
		assert.Contains(t, result.Query, "0.95")
	})

	t.Run("result without hints", func(t *testing.T) {
		result := &PrometheusHistogramResult{
			Result: model.Matrix{
				&model.SampleStream{
					Metric: model.Metric{},
					Values: []model.SamplePair{
						{Timestamp: 1000, Value: 0.5},
					},
				},
			},
			Query: "histogram_quantile(0.95, sum(rate(http_bucket[5m])) by (le))",
			Hints: nil,
		}

		assert.Nil(t, result.Hints)
		assert.NotNil(t, result.Result)
	})
}

func TestPostToGetRoundTripper(t *testing.T) {
	t.Run("converts POST with form body to GET with query string", func(t *testing.T) {
		var receivedReq *http.Request
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedReq = r
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		rt := &postToGetRoundTripper{underlying: http.DefaultTransport}

		body := strings.NewReader("query=up&time=1234")
		req, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/query", body)
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := rt.RoundTrip(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.MethodGet, receivedReq.Method)
		assert.Equal(t, "up", receivedReq.URL.Query().Get("query"))
		assert.Equal(t, "1234", receivedReq.URL.Query().Get("time"))
		assert.Empty(t, receivedReq.Header.Get("Content-Type"))
	})

	t.Run("passes GET requests through unchanged", func(t *testing.T) {
		var receivedReq *http.Request
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedReq = r
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		rt := &postToGetRoundTripper{underlying: http.DefaultTransport}

		req, err := http.NewRequest(http.MethodGet, server.URL+"/api/v1/query?query=up", nil)
		require.NoError(t, err)

		resp, err := rt.RoundTrip(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.MethodGet, receivedReq.Method)
		assert.Equal(t, "up", receivedReq.URL.Query().Get("query"))
	})

	t.Run("merges body params with existing query params", func(t *testing.T) {
		var receivedReq *http.Request
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedReq = r
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		rt := &postToGetRoundTripper{underlying: http.DefaultTransport}

		body := strings.NewReader("query=up")
		req, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/query?existing=param", body)
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := rt.RoundTrip(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.MethodGet, receivedReq.Method)
		assert.Equal(t, "param", receivedReq.URL.Query().Get("existing"))
		assert.Equal(t, "up", receivedReq.URL.Query().Get("query"))
	})

	t.Run("does not modify original request", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		rt := &postToGetRoundTripper{underlying: http.DefaultTransport}

		body := strings.NewReader("query=up")
		req, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/query", body)
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := rt.RoundTrip(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		// Original request should still be POST
		assert.Equal(t, http.MethodPost, req.Method)
	})

	t.Run("handles content-type with charset parameter", func(t *testing.T) {
		var receivedReq *http.Request
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedReq = r
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		rt := &postToGetRoundTripper{underlying: http.DefaultTransport}

		body := strings.NewReader("query=up&time=1234")
		req, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/query", body)
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")

		resp, err := rt.RoundTrip(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.MethodGet, receivedReq.Method)
		assert.Equal(t, "up", receivedReq.URL.Query().Get("query"))
		assert.Equal(t, "1234", receivedReq.URL.Query().Get("time"))
		assert.Empty(t, receivedReq.Header.Get("Content-Type"))
	})

	t.Run("handles POST with nil body", func(t *testing.T) {
		var receivedReq *http.Request
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedReq = r
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		rt := &postToGetRoundTripper{underlying: http.DefaultTransport}

		req, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/query", nil)
		require.NoError(t, err)

		resp, err := rt.RoundTrip(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.MethodGet, receivedReq.Method)
		receivedBody, _ := io.ReadAll(receivedReq.Body)
		assert.Empty(t, receivedBody)
	})
}

func TestQueryPrometheusHistogramPercentileValidation(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name       string
		percentile float64
		wantErr    bool
		errMsg     string
	}{
		{name: "invalid negative", percentile: -1, wantErr: true, errMsg: "percentile must be between 0 and 100"},
		{name: "invalid over 100", percentile: 101, wantErr: true, errMsg: "percentile must be between 0 and 100"},
		{name: "invalid large negative", percentile: -50, wantErr: true, errMsg: "percentile must be between 0 and 100"},
		{name: "invalid large positive", percentile: 200, wantErr: true, errMsg: "percentile must be between 0 and 100"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			args := QueryPrometheusHistogramParams{
				DatasourceUID: "test-prometheus",
				Metric:        "http_request_duration_seconds",
				Percentile:    tc.percentile,
			}
			_, err := queryPrometheusHistogram(ctx, args)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.errMsg)
		})
	}
}

func TestSelectorUnmarshalJSON(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected Selector
	}{
		{
			name:  "selector string",
			input: `"{job=\"api\", env!=\"dev\"}"`,
			expected: Selector{Filters: []LabelMatcher{
				{Name: "job", Type: "=", Value: "api"},
				{Name: "env", Type: "!=", Value: "dev"},
			}},
		},
		{
			name:     "selector string without braces",
			input:    `"job=\"api\""`,
			expected: Selector{Filters: []LabelMatcher{{Name: "job", Type: "=", Value: "api"}}},
		},
		{
			name:  "selector string with regex matchers",
			input: `"{job=~\"api.*\", env!~\"dev|test\"}"`,
			expected: Selector{Filters: []LabelMatcher{
				{Name: "job", Type: "=~", Value: "api.*"},
				{Name: "env", Type: "!~", Value: "dev|test"},
			}},
		},
		{
			name:     "bare metric name",
			input:    `"up"`,
			expected: Selector{Filters: []LabelMatcher{{Name: "__name__", Type: "=", Value: "up"}}},
		},
		{
			name:  "metric-prefixed selector",
			input: `"http_requests_total{job=\"api\"}"`,
			expected: Selector{Filters: []LabelMatcher{
				{Name: "job", Type: "=", Value: "api"},
				{Name: "__name__", Type: "=", Value: "http_requests_total"},
			}},
		},
		{
			name:     "quoted value containing an equals sign",
			input:    `"{path=\"/search?q=abc\"}"`,
			expected: Selector{Filters: []LabelMatcher{{Name: "path", Type: "=", Value: "/search?q=abc"}}},
		},
		{
			name:     "unquoted value",
			input:    `"{severity=critical}"`,
			expected: Selector{Filters: []LabelMatcher{{Name: "severity", Type: "=", Value: "critical"}}},
		},
		{
			name:  "metric-prefixed selector with unquoted value",
			input: `"http_requests_total{job=api}"`,
			expected: Selector{Filters: []LabelMatcher{
				{Name: "job", Type: "=", Value: "api"},
				{Name: "__name__", Type: "=", Value: "http_requests_total"},
			}},
		},
		{
			name:  "unquoted value next to a quoted value containing an equals sign",
			input: `"{path=\"/a?b=c\", severity=critical}"`,
			expected: Selector{Filters: []LabelMatcher{
				{Name: "path", Type: "=", Value: "/a?b=c"},
				{Name: "severity", Type: "=", Value: "critical"},
			}},
		},
		{
			name:     "empty string",
			input:    `""`,
			expected: Selector{},
		},
		{
			name:     "blank string",
			input:    `"  "`,
			expected: Selector{},
		},
		{
			name:     "empty braces",
			input:    `"{}"`,
			expected: Selector{},
		},
		{
			name:     "filters object",
			input:    `{"filters":[{"name":"job","value":"api","type":"="}]}`,
			expected: Selector{Filters: []LabelMatcher{{Name: "job", Type: "=", Value: "api"}}},
		},
		{
			name:     "null",
			input:    `null`,
			expected: Selector{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var selector Selector
			require.NoError(t, json.Unmarshal([]byte(tc.input), &selector))
			assert.Equal(t, tc.expected, selector)
		})
	}

	t.Run("invalid selector string", func(t *testing.T) {
		var selector Selector
		err := json.Unmarshal([]byte(`"not a selector{"`), &selector)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `invalid label selector "not a selector{"`)
	})

	t.Run("label values params with selector strings", func(t *testing.T) {
		var params ListPrometheusLabelValuesParams
		err := json.Unmarshal([]byte(`{"datasourceUid":"prometheus","labelName":"job","matches":["{job=\"api\"}"]}`), &params)
		require.NoError(t, err)
		require.Len(t, params.Matches, 1)
		assert.Equal(t, `{job="api"}`, params.Matches[0].String())
	})
}

func TestSelectorStringRoundTrip(t *testing.T) {
	selectors := []string{
		`{job="api", env!="dev"}`,
		`http_requests_total{job="api"}`,
		`{owner="O'Reilly"}`,
		`{instance=~"host\\.example\\.com"}`,
		`{path="C:\\temp"}`,
		`{msg="line\nbreak"}`,
		`{"service.name"="api"}`,
	}

	for _, selector := range selectors {
		t.Run(selector, func(t *testing.T) {
			input, err := json.Marshal(selector)
			require.NoError(t, err)
			var decoded Selector
			require.NoError(t, json.Unmarshal(input, &decoded))

			expected, err := promqlParser.ParseMetricSelector(selector)
			require.NoError(t, err)
			actual, err := promqlParser.ParseMetricSelector(decoded.String())
			require.NoError(t, err, "rebuilt selector %s", decoded.String())
			assert.ElementsMatch(t, matcherStrings(expected), matcherStrings(actual))
		})
	}

	t.Run("filters object with quote in value", func(t *testing.T) {
		selector := Selector{Filters: []LabelMatcher{{Name: "owner", Type: "=", Value: "O'Reilly"}}}
		assert.Equal(t, `{owner="O'Reilly"}`, selector.String())
	})

	t.Run("unknown operator is passed through", func(t *testing.T) {
		selector := Selector{Filters: []LabelMatcher{{Name: "job", Type: "==", Value: "api"}}}
		assert.Equal(t, `{job=="api"}`, selector.String())
	})
}

func TestSelectorMatchersSkipsEmptySelectors(t *testing.T) {
	selectors := []Selector{
		{},
		{Filters: []LabelMatcher{{Name: "job", Type: "=", Value: "api"}}},
		{Filters: []LabelMatcher{}},
	}
	assert.Equal(t, []string{`{job="api"}`}, selectorMatchers(selectors))
	assert.Empty(t, selectorMatchers([]Selector{{}}))
}

func TestSelectorInputSchemaAcceptsString(t *testing.T) {
	for _, tool := range []mcpgrafana.Tool{ListPrometheusLabelNames, ListPrometheusLabelValues} {
		t.Run(tool.Tool.Name, func(t *testing.T) {
			raw, err := json.Marshal(tool.Tool.InputSchema)
			require.NoError(t, err)
			var schema struct {
				Properties map[string]struct {
					Items struct {
						OneOf []struct {
							Type       string         `json:"type"`
							Properties map[string]any `json:"properties"`
						} `json:"oneOf"`
					} `json:"items"`
				} `json:"properties"`
			}
			require.NoError(t, json.Unmarshal(raw, &schema))
			oneOf := schema.Properties["matches"].Items.OneOf
			require.Len(t, oneOf, 2)
			assert.Equal(t, "string", oneOf[0].Type)
			assert.Equal(t, "object", oneOf[1].Type)
			assert.Contains(t, oneOf[1].Properties, "filters")
		})
	}
}

func matcherStrings(matchers []*labels.Matcher) []string {
	out := make([]string, 0, len(matchers))
	for _, m := range matchers {
		out = append(out, m.String())
	}
	return out
}

func TestQueryPrometheusRangeRequiresStartTime(t *testing.T) {
	for _, startTime := range []string{"", "  "} {
		_, err := queryPrometheusWithHints(context.Background(), QueryPrometheusParams{
			DatasourceUID: "prometheus",
			Expr:          "up",
			StartTime:     startTime,
			EndTime:       "now",
			StepSeconds:   60,
		})
		require.Error(t, err)
		assert.Equal(t, "startTime must be provided when queryType is 'range'", err.Error())
	}
}

// Time parse errors must carry the same hint for startTime as endTime already does.
func TestQueryPrometheusTimeParseErrorsCarryHint(t *testing.T) {
	tests := []struct {
		name      string
		startTime string
		endTime   string
		wantErr   string
	}{
		{"unparseable start", "yesterday", "now", "parsing start time"},
		{"fractional start", "now-1.5h", "now", "parsing start time"},
		{"unparseable end", "now-1h", "garbage", "parsing end time"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := queryPrometheusWithHints(context.Background(), QueryPrometheusParams{
				DatasourceUID: "prometheus",
				Expr:          "up",
				StartTime:     tt.startTime,
				EndTime:       tt.endTime,
				StepSeconds:   60,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
			assert.Contains(t, err.Error(), timeParamHint())
		})
	}
}

// The startTime and endTime descriptions are what callers copy from, so every
// example and unit they list must parse with the parser used for that field.
func TestQueryPrometheusTimeDescriptionsParse(t *testing.T) {
	units := []struct {
		unit  string
		input string
		delta time.Duration // 0 skips the value check (calendar units)
	}{
		{"s", "now-30s", -30 * time.Second},
		{"m", "now-90m", -90 * time.Minute},
		{"h", "now-1h", -time.Hour},
		{"d", "now-1d", -24 * time.Hour},
		{"w", "now-1w", -7 * 24 * time.Hour},
		{"M", "now-1M", 0},
		{"y", "now-1y", 0},
	}
	exampleRE := regexp.MustCompile(`'(now[^']*|\d{4}-\d{2}-\d{2}T[^']*)'`)
	fields := []struct {
		field string
		parse func(string) (time.Time, error)
	}{
		{"StartTime", parseTime},
		{"EndTime", parseEndTime},
	}
	for _, f := range fields {
		t.Run(f.field, func(t *testing.T) {
			sf, ok := reflect.TypeOf(QueryPrometheusParams{}).FieldByName(f.field)
			require.True(t, ok)
			// The jsonschema tag escapes commas as `\,`; undo that to read the text.
			desc := strings.ReplaceAll(sf.Tag.Get("jsonschema"), `\,`, ",")

			for _, removed := range []string{"now-1.5h", "now-2h45m", "'ns'", "'us'", "'ms'"} {
				assert.NotContains(t, desc, removed)
			}

			examples := exampleRE.FindAllStringSubmatch(desc, -1)
			require.NotEmpty(t, examples, "description lists no examples")
			for _, m := range examples {
				_, err := f.parse(m[1])
				assert.NoError(t, err, "documented example %q must parse", m[1])
			}

			for _, u := range units {
				assert.Contains(t, desc, "'"+u.unit+"'", "unit %q missing from description", u.unit)
				got, err := f.parse(u.input)
				require.NoError(t, err, "unit %q (%s) must parse", u.unit, u.input)
				if u.delta != 0 {
					assert.WithinDuration(t, time.Now().Add(u.delta), got, 5*time.Second, "%s", u.input)
				}
			}
		})
	}
}
