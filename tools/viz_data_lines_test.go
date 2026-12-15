//go:build unit

package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The examples of tool.56, and a round that adds a digit.
func TestDataNumber(t *testing.T) {
	for in, want := range map[float64]string{
		12345: "12350", 1.2345: "1.235", -0.00012345: "-0.0001235", 1.5e21: "1.5e+21", -1.2345e-7: "-1.235e-7",
		0.000001: "0.000001", 9.9996: "10", 99995: "100000", 0: "0", 3: "3", 0.003842: "0.003842",
	} {
		assert.Equal(t, want, dataNumber(in), "%v", in)
	}
}

func TestAppTextHasTheDataLinesBeforeTheDebugLines(t *testing.T) {
	result := &QueryDatasourceResult{Chart: "timeseries", notes: []string{"note"}, dataLines: []string{"Data: 1 frames, 1 number fields, 0 rows."}}
	assert.Equal(t, "Sent the query_datasource result to the Grafana App. The view draws after this result.\n"+
		"Chart: timeseries. get_chart_options lists its options.\nData: 1 frames, 1 number fields, 0 rows.\ndebug\nnote",
		appText("query_datasource", result, []string{"debug"}))
}

// A number below the float64 range is a point of 0, as JSON.parse reads it; one above it is an infinity, a null.
func TestFieldNumbersOutOfRange(t *testing.T) {
	assert.Equal(t, "2 points, 1 nulls, min 0, max 3, last 3", fieldNumbers([]byte(`[1e-400,1e400,3]`)))
}

// A number field with enums is a string, as the summary counts it, so it gets no field line (tool.55).
func TestDataLinesSkipANumberFieldWithEnums(t *testing.T) {
	results, _, err := decodeDSResults([]byte(`{"results":{"A":{"frames":[{"schema":{"refId":"A","fields":[` +
		`{"name":"state","type":"number"},{"name":"value","type":"number"}]},` +
		`"data":{"values":[[0,1],[2,3]],"enums":[["ok","down"],null]}}]}}}`))
	assert.NoError(t, err)
	assert.Equal(t, []string{
		"Data: 1 frames, 1 number fields, 2 rows.",
		`2 points, 0 nulls, min 2, max 3, last 3: "A" "value" {}`,
	}, vizDataLines([]string{"A"}, results, vizSummary(results)))
}
