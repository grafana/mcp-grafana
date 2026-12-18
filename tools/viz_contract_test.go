//go:build unit

package tools

import (
	"encoding/json"
	"io/fs"
	"os"
	"strings"
	"testing"

	vizcontract "github.com/grafana/viz-contract"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
)

func TestJSONArrayEach(t *testing.T) {
	for raw, want := range map[string][]string{
		`[]`:                      nil,
		` [ ] `:                   nil,
		`[1]`:                     {"1"},
		`[1, null ,-2.5e3]`:       {"1", "null", "-2.5e3"},
		`["a,b", "c\"]d", "e\\"]`: {`"a,b"`, `"c\"]d"`, `"e\\"`},
		`[[1,2],{"a":[3,4]},[]]`:  {"[1,2]", `{"a":[3,4]}`, "[]"},
		`null`:                    nil,
		`{"a":1}`:                 nil,
		`"[1,2]"`:                 nil,
		`5`:                       nil,
	} {
		var got []string
		n := jsonArrayEach(json.RawMessage(raw), func(elem []byte) bool {
			got = append(got, string(elem))
			return true
		})
		assert.Equal(t, want, got, raw)
		assert.Equal(t, len(want), n, raw)
		assert.Equal(t, len(want), jsonArrayEach(json.RawMessage(raw), nil), raw)
	}
}

func TestJSONArrayEachStops(t *testing.T) {
	var seen []string
	jsonArrayEach(json.RawMessage(`[1,2,3,4]`), func(elem []byte) bool {
		seen = append(seen, string(elem))
		return len(seen) < 2
	})
	assert.Equal(t, []string{"1", "2"}, seen)
}

func TestIsInstant(t *testing.T) {
	frame := func(times string) map[string]vizResult {
		var results map[string]vizResult
		body := `{"A":{"frames":[{"schema":{"fields":[{"name":"Time","type":"time"},{"name":"Value","type":"number"}]},"data":{"values":[` + times + `,[1,2,3]]}}]}}`
		if err := json.Unmarshal([]byte(body), &results); err != nil {
			t.Fatal(err)
		}
		return results
	}
	assert.Equal(t, true, vizSummary(frame(`[5,5,5]`))["isInstant"])
	assert.Equal(t, true, vizSummary(frame(`[null,5,5]`))["isInstant"])
	assert.Equal(t, false, vizSummary(frame(`[5,6,5]`))["isInstant"])
	assert.Equal(t, false, vizSummary(frame(`[null,null,null]`))["isInstant"])
	assert.Equal(t, 3, vizSummary(frame(`[5,6,5]`))["rowCountTotal"])
}

func TestVizContractVersionsMatch(t *testing.T) {
	goMod, err := os.ReadFile("../go.mod")
	require.NoError(t, err)
	mod, err := modfile.Parse("go.mod", goMod, nil)
	require.NoError(t, err)

	var goVersion string
	for _, dep := range mod.Require {
		if dep.Mod.Path == "github.com/grafana/viz-contract" {
			goVersion = dep.Mod.Version
			break
		}
	}
	require.NotEmpty(t, goVersion, "missing github.com/grafana/viz-contract in go.mod")

	packageJSON, err := os.ReadFile("../ui/mcp-apps/package.json")
	require.NoError(t, err)
	var pkg struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	require.NoError(t, json.Unmarshal(packageJSON, &pkg))
	npmVersion := pkg.DevDependencies["@grafana/viz-contract"]
	require.NotEmpty(t, npmVersion, "missing @grafana/viz-contract in ui/mcp-apps/package.json devDependencies")

	if strings.TrimPrefix(goVersion, "v") != npmVersion {
		t.Fatalf("viz-contract versions differ: go.mod has %s, ui/mcp-apps/package.json has %s", goVersion, npmVersion)
	}
}

func TestIsClassicHistogram(t *testing.T) {
	bucket := func(le, labels string) string {
		return `{"schema":{"meta":{"type":"timeseries-multi"},"fields":[{"name":"Time","type":"time"},{"name":"Value","type":"number","labels":{` + labels + `"le":"` + le + `"}}]},"data":{"values":[[1],[1]]}}`
	}
	results := func(entries ...string) map[string]vizResult {
		r := map[string]vizResult{}
		for i, frames := range entries {
			var e vizResult
			require.NoError(t, json.Unmarshal([]byte(`{"frames":[`+frames+`]}`), &e))
			r[string(rune('A'+i))] = e
		}
		return r
	}
	one := bucket("0.1", "") + "," + bucket("+Inf", "")
	assert.True(t, vizIsClassicHistogram(results(one)))
	assert.True(t, vizIsClassicHistogram(results(one, "")), "an entry with no frames")
	assert.True(t, vizIsClassicHistogram(results(bucket("1e-400", "")+","+one)), "an underflow is 0")
	assert.True(t, vizIsClassicHistogram(results(one+","+`{"schema":{"meta":{"type":"timeseries-multi","dataTopic":"annotations"},"fields":[{"name":"Time","type":"time"}]}}`)), "an annotation frame")
	for name, r := range map[string]map[string]vizResult{
		"no +Inf":           results(bucket("0.1", "") + "," + bucket("0.5", "")),
		"only +Inf":         results(bucket("+Inf", "")),
		"a bound two times": results(bucket("0.1", "") + "," + one),
		"not a number":      results(bucket("x", "") + "," + bucket("+Inf", "")),
		"an overflow":       results(bucket("1e400", "") + "," + bucket("+Inf", "")),
		"a hex bound":       results(bucket("0x10", "") + "," + bucket("+Inf", "")),
		"a space":           results(bucket(" 0.1", "") + "," + bucket("+Inf", "")),
		"two groups":        results(bucket("0.1", `"job":"a",`) + "," + bucket("+Inf", `"job":"a",`) + "," + bucket("0.1", `"job":"b",`) + "," + bucket("+Inf", `"job":"b",`)),
		"two entries":       results(one, one),
		"no le":             results(one + `,{"schema":{"meta":{"type":"timeseries-multi"},"fields":[{"name":"Time","type":"time"},{"name":"Value","type":"number"}]}}`),
		"not multi":         results(bucket("0.1", "") + `,{"schema":{"meta":{"type":"timeseries-wide"},"fields":[{"name":"Time","type":"time"},{"name":"Value","type":"number","labels":{"le":"+Inf"}}]}}`),
		"no frames":         results(""),
	} {
		assert.False(t, vizIsClassicHistogram(r), name)
	}
}

// The Go constants are those of registry/constants.json of the pinned contract.
func TestVizContractConstants(t *testing.T) {
	data, err := fs.ReadFile(vizcontract.Registry(), "constants.json")
	require.NoError(t, err)
	var constants map[string]struct{ Value any }
	require.NoError(t, json.Unmarshal(data, &constants))
	for name, got := range map[string]any{
		"defaultFrom":          defaultDSFrom,
		"defaultTo":            defaultDSTo,
		"defaultMaxDataPoints": float64(defaultDSMaxDataPoints),
		"maxResultBytes":       float64(maxDSResultBytes),
		"maxTitleChars":        float64(maxDSTitleChars),
		"maxAppNotes":          float64(maxAppNotes),
		"maxAppNoteChars":      float64(maxAppNoteChars),
	} {
		c, ok := constants[name]
		require.True(t, ok, name)
		assert.Equal(t, c.Value, got, name)
	}
}

func TestVizContractRegistryIsConsistent(t *testing.T) {
	names := map[string]bool{}
	for _, c := range vizCharts {
		assert.False(t, names[c.Name], "chart %s is twice in chart-types.json", c.Name)
		names[c.Name] = true
		assert.NotEmpty(t, c.Fits, "chart %s has no fits", c.Name)
		assert.NotNil(t, c.Options, "chart %s has no options", c.Name)
	}
	for _, rule := range vizPickRules {
		assert.True(t, names[rule.Chart], "rule %s has the unknown chart %s", rule.ID, rule.Chart)
	}
}

// fixtures.6: each rule of pick.json is the first match of at least one fixture set.
func TestVizContractEachPickRuleHasAFixture(t *testing.T) {
	hit := map[string]bool{}
	for _, dir := range vizSourceFixtures(t) {
		var response struct {
			Status int `json:"status"`
			Body   struct {
				Results map[string]vizResult `json:"results"`
			} `json:"body"`
		}
		readFixtureJSON(t, dir, "response.json", &response)
		if response.Status != 200 {
			continue
		}
		if rule := vizMatchingRule(vizSummary(response.Body.Results)); rule != nil {
			hit[rule.ID] = true
		}
	}
	for _, rule := range vizPickRules {
		assert.True(t, hit[rule.ID], "no fixture set reaches the rule %s", rule.ID)
	}
}
