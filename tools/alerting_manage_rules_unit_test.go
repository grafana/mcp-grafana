package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/strfmt"
	"github.com/grafana/grafana-openapi-client-go/models"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// Unit tests for parameter validation (no integration tag needed)
func TestCreateAlertRuleParams_Validate(t *testing.T) {
	t.Run("valid parameters", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}
		err := params.validate()
		require.NoError(t, err)
	})

	t.Run("missing title", func(t *testing.T) {
		params := CreateAlertRuleParams{
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "title is required")
	})

	t.Run("missing rule group", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "rule_group is required")
	})

	t.Run("missing folder UID", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "folder_uid is required")
	})

	t.Run("missing condition", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "condition is required")
	})

	t.Run("missing data", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "data is required")
	})

	t.Run("missing no data state", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "no_data_state is required")
	})

	t.Run("missing exec error state", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:       "Test Rule",
			RuleGroup:   "test-group",
			FolderUID:   "test-folder",
			Condition:   "A",
			Data:        []*AlertQuery{{RefID: "A"}},
			NoDataState: "OK",
			For:         "5m",
			OrgID:       1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "exec_err_state is required")
	})

	t.Run("missing for duration", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			OrgID:        1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "for duration is required")
	})

	t.Run("invalid org ID", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        0,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "org_id is required and must be greater than 0")
	})

	t.Run("with disableProvenance true", func(t *testing.T) {
		disableProvenance := true
		params := CreateAlertRuleParams{
			Title:             "Test Rule",
			RuleGroup:         "test-group",
			FolderUID:         "test-folder",
			Condition:         "A",
			Data:              []*AlertQuery{{RefID: "A"}},
			NoDataState:       "OK",
			ExecErrState:      "OK",
			For:               "5m",
			OrgID:             1,
			DisableProvenance: &disableProvenance,
		}
		err := params.validate()
		require.NoError(t, err)
	})

	t.Run("with disableProvenance false", func(t *testing.T) {
		disableProvenance := false
		params := CreateAlertRuleParams{
			Title:             "Test Rule",
			RuleGroup:         "test-group",
			FolderUID:         "test-folder",
			Condition:         "A",
			Data:              []*AlertQuery{{RefID: "A"}},
			NoDataState:       "OK",
			ExecErrState:      "OK",
			For:               "5m",
			OrgID:             1,
			DisableProvenance: &disableProvenance,
		}
		err := params.validate()
		require.NoError(t, err)
	})

	t.Run("with disableProvenance nil (default)", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:             "Test Rule",
			RuleGroup:         "test-group",
			FolderUID:         "test-folder",
			Condition:         "A",
			Data:              []*AlertQuery{{RefID: "A"}},
			NoDataState:       "OK",
			ExecErrState:      "OK",
			For:               "5m",
			OrgID:             1,
			DisableProvenance: nil,
		}
		err := params.validate()
		require.NoError(t, err)
	})
}

func TestUpdateAlertRuleParams_Validate(t *testing.T) {
	t.Run("valid parameters", func(t *testing.T) {
		params := UpdateAlertRuleParams{
			UID:          "test-uid",
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}
		err := params.validate()
		require.NoError(t, err)
	})

	t.Run("missing UID", func(t *testing.T) {
		params := UpdateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "rule_uid is required")
	})

	t.Run("invalid org ID", func(t *testing.T) {
		params := UpdateAlertRuleParams{
			UID:          "test-uid",
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        -1,
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "org_id is required and must be greater than 0")
	})

	t.Run("with disableProvenance true", func(t *testing.T) {
		disableProvenance := true
		params := UpdateAlertRuleParams{
			UID:               "test-uid",
			Title:             "Test Rule",
			RuleGroup:         "test-group",
			FolderUID:         "test-folder",
			Condition:         "A",
			Data:              []*AlertQuery{{RefID: "A"}},
			NoDataState:       "OK",
			ExecErrState:      "OK",
			For:               "5m",
			OrgID:             1,
			DisableProvenance: &disableProvenance,
		}
		err := params.validate()
		require.NoError(t, err)
	})

	t.Run("with disableProvenance false", func(t *testing.T) {
		disableProvenance := false
		params := UpdateAlertRuleParams{
			UID:               "test-uid",
			Title:             "Test Rule",
			RuleGroup:         "test-group",
			FolderUID:         "test-folder",
			Condition:         "A",
			Data:              []*AlertQuery{{RefID: "A"}},
			NoDataState:       "OK",
			ExecErrState:      "OK",
			For:               "5m",
			OrgID:             1,
			DisableProvenance: &disableProvenance,
		}
		err := params.validate()
		require.NoError(t, err)
	})

	t.Run("with disableProvenance nil (default)", func(t *testing.T) {
		params := UpdateAlertRuleParams{
			UID:               "test-uid",
			Title:             "Test Rule",
			RuleGroup:         "test-group",
			FolderUID:         "test-folder",
			Condition:         "A",
			Data:              []*AlertQuery{{RefID: "A"}},
			NoDataState:       "OK",
			ExecErrState:      "OK",
			For:               "5m",
			OrgID:             1,
			DisableProvenance: nil,
		}
		err := params.validate()
		require.NoError(t, err)
	})
}

func TestUpdateAlertRule_ConflictSaysWhy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPut, r.Method)
		require.Equal(t, "/api/v1/provisioning/alert-rules/test-uid", r.URL.Path)
		require.Equal(t, "true", r.Header.Get("X-Disable-Provenance"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"cannot update with provided provenance '', needs 'api'"}`))
	}))
	t.Cleanup(server.Close)

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: server.URL})
	ctx = mcpgrafana.WithGrafanaClient(ctx, mcpgrafana.NewGrafanaClient(ctx, server.URL, "test-api-key", nil))

	_, err := updateAlertRule(ctx, UpdateAlertRuleParams{
		UID:          "test-uid",
		Title:        "Test Rule",
		RuleGroup:    "test-group",
		FolderUID:    "test-folder",
		Condition:    "A",
		Data:         []*AlertQuery{{RefID: "A"}},
		NoDataState:  "OK",
		ExecErrState: "OK",
		For:          "5m",
		OrgID:        1,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "provisioned")
	require.Contains(t, err.Error(), "Ask the user")
	require.Contains(t, err.Error(), "disable_provenance=false")
	require.Contains(t, err.Error(), "status 409")
}

func TestDeleteAlertRuleParams_Validate(t *testing.T) {
	t.Run("valid parameters", func(t *testing.T) {
		params := DeleteAlertRuleParams{
			UID: "test-uid",
		}
		err := params.validate()
		require.NoError(t, err)
	})

	t.Run("missing UID", func(t *testing.T) {
		params := DeleteAlertRuleParams{
			UID: "",
		}
		err := params.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "uid is required")
	})
}

func TestBuiltInValidationCatchesInvalidData(t *testing.T) {
	t.Run("invalid NoDataState enum value", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "InvalidValue", // Invalid enum
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}

		err := params.validate()
		require.EqualError(t, err, `no_data_state must be one of Alerting, NoData, OK, got "InvalidValue"`)
	})

	t.Run("invalid ExecErrState enum value", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "BadValue", // Invalid enum
			For:          "5m",
			OrgID:        1,
		}

		err := params.validate()
		require.EqualError(t, err, `exec_err_state must be one of OK, Alerting, Error, got "BadValue"`)
	})

	t.Run("title too long", func(t *testing.T) {
		longTitle := make([]byte, 200) // Max is 190
		for i := range longTitle {
			longTitle[i] = 'A'
		}

		params := CreateAlertRuleParams{
			Title:        string(longTitle),
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []*AlertQuery{{RefID: "A"}},
			NoDataState:  "OK",
			ExecErrState: "OK",
			For:          "5m",
			OrgID:        1,
		}

		// Simple validation only checks if title is empty, not length
		err := params.validate()
		require.NoError(t, err, "Simple validation doesn't check length constraints")
	})
}
func TestRecord_Validate(t *testing.T) {
	from := "A"
	metric := "my_metric"

	t.Run("valid record", func(t *testing.T) {
		r := &Record{From: &from, Metric: &metric}
		require.NoError(t, r.validate())
	})

	t.Run("nil From", func(t *testing.T) {
		r := &Record{From: nil, Metric: &metric}
		err := r.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "record.from is required")
	})

	t.Run("empty From", func(t *testing.T) {
		empty := ""
		r := &Record{From: &empty, Metric: &metric}
		err := r.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "record.from is required")
	})

	t.Run("nil Metric", func(t *testing.T) {
		r := &Record{From: &from, Metric: nil}
		err := r.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "record.metric is required")
	})

	t.Run("empty Metric", func(t *testing.T) {
		empty := ""
		r := &Record{From: &from, Metric: &empty}
		err := r.validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "record.metric is required")
	})
}

func setupManageRulesTestContext(t *testing.T, assertRequest func(t *testing.T, r *http.Request)) context.Context {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if assertRequest != nil {
			assertRequest(t, r)
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(mockrulesResponse())
		require.NoError(t, err)
	}))
	t.Cleanup(server.Close)
	return mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
		URL:    server.URL,
		APIKey: "test-api-key",
	})
}

var expectedMockRuleSummary = alertRuleSummary{
	UID:       "test-rule-uid",
	Title:     "Test Alert Rule",
	State:     "firing",
	Health:    "",
	FolderUID: "test-folder",
	RuleGroup: "TestGroup",
	Labels:    map[string]string{"severity": "critical"},
}

func TestManageRules_ListRules(t *testing.T) {
	tests := []struct {
		name          string
		params        ManageRulesReadParams
		assertRequest func(t *testing.T, r *http.Request)
		wantErr       string
		expectedRules []alertRuleSummary
	}{
		// Validation errors (mock server is never hit)
		{
			name:    "negative rule_limit",
			params:  ManageRulesReadParams{listFilterParams: listFilterParams{RuleLimit: -1}, Operation: "list"},
			wantErr: "invalid rule_limit",
		},
		{
			name:    "folder_uid and search_folder mutually exclusive",
			params:  ManageRulesReadParams{listFilterParams: listFilterParams{SearchFolder: "Production"}, Operation: "list", FolderUID: "folder-1"},
			wantErr: "mutually exclusive",
		},
		{
			name:    "invalid matcher type",
			params:  ManageRulesReadParams{listFilterParams: listFilterParams{Matchers: []string{"severity>>critical"}}, Operation: "list"},
			wantErr: "invalid matcher",
		},
		{
			name:    "invalid regex matcher value",
			params:  ManageRulesReadParams{listFilterParams: listFilterParams{Matchers: []string{`severity=~[invalid`}}, Operation: "list"},
			wantErr: "invalid matcher",
		},
		{
			name:    "get without rule_uid",
			params:  ManageRulesReadParams{Operation: "get"},
			wantErr: "rule_uid is required",
		},
		{
			name:    "unknown operation",
			params:  ManageRulesReadParams{Operation: "create"},
			wantErr: "unknown operation",
		},
		// Successful list with query params forwarded
		{
			name:   "list with defaults",
			params: ManageRulesReadParams{Operation: "list"},
			assertRequest: func(t *testing.T, r *http.Request) {
				t.Helper()
				require.Equal(t, "/api/prometheus/grafana/api/v1/rules", r.URL.Path)
				require.Equal(t, "true", r.URL.Query().Get("includeInternalLabels"))
				require.Equal(t, "0", r.URL.Query().Get("limit_alerts"))
			},
			expectedRules: []alertRuleSummary{expectedMockRuleSummary},
		},
		{
			name: "list always omits alerts even when limit_alerts is set",
			params: ManageRulesReadParams{
				listFilterParams: listFilterParams{LimitAlerts: 50},
				Operation:        "list",
			},
			assertRequest: func(t *testing.T, r *http.Request) {
				t.Helper()
				require.Equal(t, "0", r.URL.Query().Get("limit_alerts"))
			},
			expectedRules: []alertRuleSummary{expectedMockRuleSummary},
		},
		{
			name: "list with folder_uid",
			params: ManageRulesReadParams{
				Operation: "list",
				FolderUID: "test-folder",
			},
			assertRequest: func(t *testing.T, r *http.Request) {
				t.Helper()
				require.Equal(t, "test-folder", r.URL.Query().Get("folder_uid"))
			},
			expectedRules: []alertRuleSummary{expectedMockRuleSummary},
		},
		{
			name: "list with all filter params",
			params: ManageRulesReadParams{
				listFilterParams: listFilterParams{
					RuleLimit:      10,
					SearchRuleName: "cpu",
					RuleType:       "alerting",
					States:         []string{"firing"},
					Matchers:       []string{`severity="critical"`},
				},
				Operation: "list",
				FolderUID: "test-folder",
				RuleGroup: "test-group",
			},
			assertRequest: func(t *testing.T, r *http.Request) {
				t.Helper()
				q := r.URL.Query()
				require.Equal(t, "test-folder", q.Get("folder_uid"))
				require.Equal(t, "test-group", q.Get("rule_group"))
				require.Equal(t, "cpu", q.Get("search.rule_name"))
				require.Equal(t, "alerting", q.Get("rule_type"))
				require.Equal(t, []string{"firing"}, q["state"])
				require.Equal(t, "10", q.Get("rule_limit"))
				require.NotEmpty(t, q.Get("matcher"))
			},
			expectedRules: []alertRuleSummary{expectedMockRuleSummary},
		},
		{
			name: "list with label selector filters matching rule",
			params: ManageRulesReadParams{
				listFilterParams: listFilterParams{
					LabelSelectors: []string{`{severity="critical"}`},
				},
				Operation: "list",
			},
			expectedRules: []alertRuleSummary{expectedMockRuleSummary},
		},
		{
			name: "list with label selector filters not matching",
			params: ManageRulesReadParams{
				listFilterParams: listFilterParams{
					LabelSelectors: []string{`{severity="warning"}`},
				},
				Operation: "list",
			},
			expectedRules: []alertRuleSummary{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := setupManageRulesTestContext(t, tc.assertRequest)
			result, err := manageRulesRead(ctx, tc.params)
			if tc.wantErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			list, ok := result.(*alertRuleList)
			require.True(t, ok)
			require.Equal(t, tc.expectedRules, list.Rules)
		})
	}
}

func TestManageRules_GetAlertRuleDetail_QueryParams(t *testing.T) {
	tests := []struct {
		name            string
		limitAlerts     int
		wantLimitAlerts string
	}{
		{name: "default 0 caps at 200", limitAlerts: 0, wantLimitAlerts: "200"},
		{name: "negative defaults to 200", limitAlerts: -5, wantLimitAlerts: "200"},
		{name: "explicit positive value forwarded", limitAlerts: 25, wantLimitAlerts: "25"},
		{name: "oversized value capped at 200", limitAlerts: 500, wantLimitAlerts: "200"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotRulesQuery url.Values
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/provisioning/alert-rules/test-rule-uid":
					_, _ = w.Write([]byte(`{
						"uid": "test-rule-uid",
						"title": "Test Alert Rule",
						"folderUID": "test-folder",
						"ruleGroup": "TestGroup",
						"condition": "A",
						"for": "5m",
						"noDataState": "NoData",
						"execErrState": "Error",
						"orgID": 1
					}`))
				case "/api/prometheus/grafana/api/v1/rules":
					gotRulesQuery = r.URL.Query()
					require.NoError(t, json.NewEncoder(w).Encode(mockrulesResponse()))
				default:
					t.Fatalf("unexpected path %s", r.URL.Path)
				}
			}))
			t.Cleanup(server.Close)

			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
				URL:    server.URL,
				APIKey: "test-api-key",
			})
			ctx = mcpgrafana.WithGrafanaClient(ctx, mcpgrafana.NewGrafanaClient(ctx, server.URL, "test-api-key", nil))

			res, err := manageRulesRead(ctx, ManageRulesReadParams{
				listFilterParams: listFilterParams{LimitAlerts: tc.limitAlerts},
				Operation:        "get",
				RuleUID:          "test-rule-uid",
			})
			require.NoError(t, err)
			detail, ok := res.(*alertRuleDetail)
			require.True(t, ok)
			require.Equal(t, "test-rule-uid", detail.UID)
			require.Equal(t, "firing", detail.State)
			require.Len(t, detail.Alerts, 1)

			require.Equal(t, "test-rule-uid", gotRulesQuery.Get("rule_uid"))
			require.Equal(t, "test-folder", gotRulesQuery.Get("folder_uid"))
			require.Equal(t, "TestGroup", gotRulesQuery.Get("rule_group"))
			require.Equal(t, tc.wantLimitAlerts, gotRulesQuery.Get("limit_alerts"))
			require.Equal(t, "true", gotRulesQuery.Get("includeInternalLabels"))
		})
	}
}

func TestManageRulesWrite_ValidationErrors(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		call    func() (any, error)
		wantErr string
	}{
		{
			name: "list is rejected",
			call: func() (any, error) {
				return manageRulesWrite(ctx, ManageRulesWriteParams{Operation: "list"})
			},
			wantErr: "unknown operation",
		},
		{
			name: "get is rejected",
			call: func() (any, error) {
				return manageRulesWrite(ctx, ManageRulesWriteParams{Operation: "get", RuleUID: "abc"})
			},
			wantErr: "unknown operation",
		},
		{
			name: "create missing title",
			call: func() (any, error) {
				return manageRulesWrite(ctx, ManageRulesWriteParams{
					Operation: "create", RuleGroup: "test-group", FolderUID: "test-folder",
					Condition: "A", Data: []map[string]any{{"refId": "A"}},
					NoDataState: "OK", ExecErrState: "OK", For: "5m", OrgID: 1,
				})
			},
			wantErr: "title is required",
		},
		{
			name: "update missing rule_uid",
			call: func() (any, error) {
				return manageRulesWrite(ctx, ManageRulesWriteParams{
					Operation: "update", Title: "Test Rule", RuleGroup: "test-group", FolderUID: "test-folder",
					Condition: "A", Data: []map[string]any{{"refId": "A"}},
					NoDataState: "OK", ExecErrState: "OK", For: "5m", OrgID: 1,
				})
			},
			wantErr: "rule_uid is required",
		},
		{
			name:    "delete without rule_uid",
			call:    func() (any, error) { return manageRulesWrite(ctx, ManageRulesWriteParams{Operation: "delete"}) },
			wantErr: "rule_uid is required",
		},
		{
			name: "unknown operation",
			call: func() (any, error) {
				return manageRulesWrite(ctx, ManageRulesWriteParams{Operation: "invalid"})
			},
			wantErr: "unknown operation",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.call()
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestManageRulesWriteParams_ToCreateParams(t *testing.T) {
	t.Run("converts all fields", func(t *testing.T) {
		disableProvenance := true
		params := ManageRulesWriteParams{
			Operation:         "create",
			RuleUID:           "custom-uid",
			Title:             "Test Rule",
			RuleGroup:         "test-group",
			FolderUID:         "test-folder",
			Condition:         "B",
			Data:              []map[string]any{{"refId": "A", "datasourceUid": "prom"}, {"refId": "B", "datasourceUid": "__expr__"}},
			NoDataState:       "Alerting",
			ExecErrState:      "OK",
			For:               "10m",
			Annotations:       map[string]string{"summary": "test"},
			Labels:            map[string]string{"team": "backend"},
			OrgID:             1,
			DisableProvenance: &disableProvenance,
		}

		result, err := params.toCreateParams()
		require.NoError(t, err)
		require.Equal(t, "Test Rule", result.Title)
		require.Equal(t, "test-group", result.RuleGroup)
		require.Equal(t, "test-folder", result.FolderUID)
		require.Equal(t, "B", result.Condition)
		require.Len(t, result.Data, 2)
		require.Equal(t, "Alerting", result.NoDataState)
		require.Equal(t, "OK", result.ExecErrState)
		require.Equal(t, "10m", result.For)
		require.Equal(t, map[string]string{"summary": "test"}, result.Annotations)
		require.Equal(t, map[string]string{"team": "backend"}, result.Labels)
		require.Equal(t, int64(1), result.OrgID)
		require.NotNil(t, result.UID)
		require.Equal(t, "custom-uid", *result.UID)
		require.NotNil(t, result.DisableProvenance)
		require.True(t, *result.DisableProvenance)
	})

	t.Run("empty rule_uid results in nil UID", func(t *testing.T) {
		params := ManageRulesWriteParams{
			Operation: "create",
			Title:     "Test Rule",
		}

		result, err := params.toCreateParams()
		require.NoError(t, err)
		require.Nil(t, result.UID)
	})
}

func TestManageRulesWriteParams_ToUpdateParams(t *testing.T) {
	t.Run("converts all fields", func(t *testing.T) {
		disableProvenance := false
		params := ManageRulesWriteParams{
			Operation:         "update",
			RuleUID:           "rule-uid-123",
			Title:             "Updated Rule",
			RuleGroup:         "updated-group",
			FolderUID:         "updated-folder",
			Condition:         "A",
			Data:              []map[string]any{{"refId": "A", "datasourceUid": "prom"}},
			NoDataState:       "NoData",
			ExecErrState:      "Alerting",
			For:               "15m",
			Annotations:       map[string]string{"description": "updated"},
			Labels:            map[string]string{"env": "prod"},
			OrgID:             2,
			DisableProvenance: &disableProvenance,
		}

		result, err := params.toUpdateParams()
		require.NoError(t, err)
		require.Equal(t, "rule-uid-123", result.UID)
		require.Equal(t, "Updated Rule", result.Title)
		require.Equal(t, "updated-group", result.RuleGroup)
		require.Equal(t, "updated-folder", result.FolderUID)
		require.Equal(t, "A", result.Condition)
		require.Len(t, result.Data, 1)
		require.Equal(t, "NoData", result.NoDataState)
		require.Equal(t, "Alerting", result.ExecErrState)
		require.Equal(t, "15m", result.For)
		require.Equal(t, map[string]string{"description": "updated"}, result.Annotations)
		require.Equal(t, map[string]string{"env": "prod"}, result.Labels)
		require.Equal(t, int64(2), result.OrgID)
		require.NotNil(t, result.DisableProvenance)
		require.False(t, *result.DisableProvenance)
	})
}

func TestManageRulesWriteParams_NotificationSettingsKeys(t *testing.T) {
	receiver := "oncall"
	full := &models.AlertRuleNotificationSettings{
		Receiver:            &receiver,
		GroupBy:             []string{"alertname", "team"},
		GroupWait:           "45s",
		GroupInterval:       "7m",
		RepeatInterval:      "3h",
		MuteTimeIntervals:   []string{"weekends"},
		ActiveTimeIntervals: []string{"workhours"},
	}
	asMap := func(t *testing.T, v any) map[string]any {
		t.Helper()
		b, err := json.Marshal(v)
		require.NoError(t, err)
		var m map[string]any
		require.NoError(t, json.Unmarshal(b, &m))
		return m
	}

	t.Run("settings as alerting_rules_read returns them survive create and update", func(t *testing.T) {
		readBack := asMap(t, full)
		require.Contains(t, readBack, "mute_time_intervals")

		up, err := ManageRulesWriteParams{Operation: "update", NotificationSettings: readBack}.toUpdateParams()
		require.NoError(t, err)
		require.Equal(t, full, convertNotificationSettings(up.NotificationSettings))

		cp, err := ManageRulesWriteParams{Operation: "create", NotificationSettings: readBack}.toCreateParams()
		require.NoError(t, err)
		require.Equal(t, full, convertNotificationSettings(cp.NotificationSettings))
	})

	t.Run("camelCase keys still work", func(t *testing.T) {
		camel := asMap(t, &NotificationSettings{
			Receiver:            &receiver,
			GroupBy:             full.GroupBy,
			GroupWait:           full.GroupWait,
			GroupInterval:       full.GroupInterval,
			RepeatInterval:      full.RepeatInterval,
			MuteTimeIntervals:   full.MuteTimeIntervals,
			ActiveTimeIntervals: full.ActiveTimeIntervals,
		})
		up, err := ManageRulesWriteParams{Operation: "update", NotificationSettings: camel}.toUpdateParams()
		require.NoError(t, err)
		require.Equal(t, full, convertNotificationSettings(up.NotificationSettings))
	})

	t.Run("an unknown key is an error, not dropped", func(t *testing.T) {
		_, err := ManageRulesWriteParams{Operation: "update", NotificationSettings: map[string]any{
			"receiver": "oncall", "mute_timings": []any{"weekends"},
		}}.toUpdateParams()
		require.ErrorContains(t, err, `"mute_timings"`)
		require.ErrorContains(t, err, "mute_time_intervals")
	})

	t.Run("a null from the read output does not clash with a camelCase key", func(t *testing.T) {
		// A rule with only a receiver reads back with null lists.
		readBack := asMap(t, &models.AlertRuleNotificationSettings{Receiver: &receiver})
		require.Contains(t, readBack, "mute_time_intervals")
		readBack["muteTimeIntervals"] = []any{"weekends"}

		up, err := ManageRulesWriteParams{Operation: "update", NotificationSettings: readBack}.toUpdateParams()
		require.NoError(t, err)
		require.Equal(t, []string{"weekends"}, up.NotificationSettings.MuteTimeIntervals)
	})

	t.Run("both spellings of one key is an error", func(t *testing.T) {
		for _, other := range []string{"groupBy", "GroupBy"} {
			_, err := ManageRulesWriteParams{Operation: "update", NotificationSettings: map[string]any{
				"receiver": "oncall", "group_by": []any{"a"}, other: []any{"b"},
			}}.toUpdateParams()
			require.ErrorContains(t, err, "not both", other)
			require.ErrorContains(t, err, other)
		}
	})
}

func TestMergeRuleDetail(t *testing.T) {
	t.Run("merges provisioned config with runtime state", func(t *testing.T) {
		title := "High CPU Alert"
		folderUID := "folder-1"
		ruleGroup := "infra"
		condition := "A"
		noDataState := "OK"
		execErrState := "Alerting"
		forDuration := strfmt.Duration(5 * time.Minute)

		receiver := "slack-notifications"
		provisioned := &models.ProvisionedAlertRule{
			UID:          "rule-123",
			Title:        &title,
			FolderUID:    &folderUID,
			RuleGroup:    &ruleGroup,
			Condition:    &condition,
			NoDataState:  &noDataState,
			ExecErrState: &execErrState,
			For:          &forDuration,
			Labels:       map[string]string{"severity": "critical"},
			Annotations:  map[string]string{"summary": "CPU is high"},
			IsPaused:     true,
			NotificationSettings: &models.AlertRuleNotificationSettings{
				Receiver: &receiver,
			},
			Data: []*models.AlertQuery{
				{
					RefID:         "A",
					DatasourceUID: "prometheus-uid",
					Model:         map[string]any{"expr": "up{job=\"api\"}"},
				},
				{
					RefID:         "B",
					DatasourceUID: "__expr__",
					Model:         map[string]any{"expression": "$A > 0", "type": "math"},
				},
			},
		}

		evalTime := time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC)
		runtime := &alertingRule{
			State:          "firing",
			Health:         "ok",
			Type:           "alerting",
			LastEvaluation: evalTime,
			LastError:      "some transient error",
			Alerts: []alert{
				{
					Labels: labels.New(labels.Label{Name: "instance", Value: "server-1"}),
					State:  "firing",
					Value:  "95.2",
				},
			},
		}

		detail := mergeRuleDetail(provisioned, runtime)

		require.Equal(t, "rule-123", detail.UID)
		require.Equal(t, "High CPU Alert", detail.Title)
		require.Equal(t, "folder-1", detail.FolderUID)
		require.Equal(t, "infra", detail.RuleGroup)
		require.Equal(t, "A", detail.Condition)
		require.Equal(t, "OK", detail.NoDataState)
		require.Equal(t, "Alerting", detail.ExecErrState)
		require.Equal(t, "5m0s", detail.For)
		require.Equal(t, map[string]string{"severity": "critical"}, detail.Labels)
		require.Equal(t, map[string]string{"summary": "CPU is high"}, detail.Annotations)

		// New provisioned fields
		require.True(t, detail.IsPaused)
		require.NotNil(t, detail.NotificationSettings)
		require.Equal(t, "slack-notifications", *detail.NotificationSettings.Receiver)

		// Full query data should be preserved for round-tripping
		require.Len(t, detail.Data, 2, "Data should contain full query models from provisioning API")
		require.Equal(t, "A", detail.Data[0].RefID)
		require.Equal(t, "prometheus-uid", detail.Data[0].DatasourceUID)
		model0, ok := detail.Data[0].Model.(map[string]any)
		require.True(t, ok, "Data[0].Model should be a map")
		require.Equal(t, "up{job=\"api\"}", model0["expr"])
		require.Equal(t, "B", detail.Data[1].RefID)
		require.Equal(t, "__expr__", detail.Data[1].DatasourceUID)

		// Runtime fields
		require.Equal(t, "firing", detail.State)
		require.Equal(t, "ok", detail.Health)
		require.Equal(t, "alerting", detail.Type)
		require.Equal(t, "2026-02-28T12:00:00Z", detail.LastEvaluation)
		require.Equal(t, "some transient error", detail.LastError)
		require.Len(t, detail.Alerts, 1)
		require.Equal(t, "firing", detail.Alerts[0].State)
	})

	t.Run("merges provisioned recording rule config with runtime state", func(t *testing.T) {
		title := "High CPU Recording"
		folderUID := "folder-1"
		ruleGroup := "infra"
		condition := "A"

		from := "A"
		metric := "cpu_usage_avg"
		record := &models.Record{
			From:   &from,
			Metric: &metric,
		}

		provisioned := &models.ProvisionedAlertRule{
			UID:       "record-123",
			Title:     &title,
			FolderUID: &folderUID,
			RuleGroup: &ruleGroup,
			Condition: &condition,
			Record:    record,
			Data: []*models.AlertQuery{
				{
					RefID:         "A",
					DatasourceUID: "prometheus-uid",
					Model:         map[string]any{"expr": "avg(up{job=\"api\"})"},
				},
			},
		}

		evalTime := time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC)
		runtime := &alertingRule{
			State:          "inactive",
			Health:         "ok",
			Type:           "recording",
			LastEvaluation: evalTime,
		}

		detail := mergeRuleDetail(provisioned, runtime)
		t.Logf("detail: %+v", detail)

		require.Equal(t, "record-123", detail.UID, "the rule UID should match")
		require.Equal(t, "High CPU Recording", detail.Title, "the rule title should match")
		require.Equal(t, "folder-1", detail.FolderUID, "the folder UID should match")
		require.Equal(t, "infra", detail.RuleGroup, "the rule group name should match")
		require.NotNil(t, detail.Record, "the recording configuration should not be nil")
		require.Equal(t, "A", *detail.Record.From, "the from identifier in recording config should match")
		require.Equal(t, "cpu_usage_avg", *detail.Record.Metric, "the target metric name in recording config should match")

		// Runtime fields
		require.Equal(t, "normal", detail.State, "the rule state should be normalized from inactive to normal")
		require.Equal(t, "ok", detail.Health, "the health status should match")
		require.Equal(t, "recording", detail.Type, "the rule type should be 'recording'")
		require.Equal(t, "2026-02-28T12:00:00Z", detail.LastEvaluation, "the last evaluation time should match formatted UTC time")
	})

	t.Run("Data preserves full Graphite query model for round-tripping", func(t *testing.T) {
		title := "DLB Error Rate"
		folderUID := "folder-1"
		ruleGroup := "infra"
		condition := "A"

		graphiteModel := map[string]any{
			"datasource": map[string]any{"type": "graphite", "uid": "000000004"},
			"target":     "alias(asPercent(sumSeries(a), sumSeries(b)), 'error rate')",
			"textEditor": true,
			"intervalMs": float64(1000),
			"refId":      "C",
		}

		provisioned := &models.ProvisionedAlertRule{
			UID:       "rule-graphite",
			Title:     &title,
			FolderUID: &folderUID,
			RuleGroup: &ruleGroup,
			Condition: &condition,
			Data: []*models.AlertQuery{
				{
					RefID:         "C",
					DatasourceUID: "000000004",
					Model:         graphiteModel,
				},
			},
		}

		detail := mergeRuleDetail(provisioned, nil)

		// Data should have the full model for round-tripping
		require.Len(t, detail.Data, 1, "Data must be populated with full query models")
		require.Equal(t, "C", detail.Data[0].RefID)
		require.Equal(t, "000000004", detail.Data[0].DatasourceUID)
		model, ok := detail.Data[0].Model.(map[string]any)
		require.True(t, ok)
		require.Equal(t, "alias(asPercent(sumSeries(a), sumSeries(b)), 'error rate')", model["target"], "Graphite target must survive in Data")
		require.Equal(t, true, model["textEditor"], "textEditor must survive in Data")
		ds, ok := model["datasource"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "graphite", ds["type"])
	})

	t.Run("nil runtime leaves state fields empty", func(t *testing.T) {
		title := "Disk Alert"
		provisioned := &models.ProvisionedAlertRule{
			UID:   "rule-456",
			Title: &title,
		}

		detail := mergeRuleDetail(provisioned, nil)

		require.Equal(t, "rule-456", detail.UID)
		require.Equal(t, "Disk Alert", detail.Title)
		require.Empty(t, detail.State)
		require.Empty(t, detail.Health)
		require.Empty(t, detail.Type)
		require.Empty(t, detail.LastEvaluation)
		require.Empty(t, detail.LastError)
		require.Nil(t, detail.Alerts)
		require.False(t, detail.IsPaused)
		require.Nil(t, detail.NotificationSettings)
	})

	t.Run("provisioned with nil pointer fields", func(t *testing.T) {
		provisioned := &models.ProvisionedAlertRule{
			UID: "rule-789",
		}

		detail := mergeRuleDetail(provisioned, nil)

		require.Equal(t, "rule-789", detail.UID)
		require.Empty(t, detail.Title)
		require.Empty(t, detail.FolderUID)
		require.Empty(t, detail.RuleGroup)
		require.Empty(t, detail.Condition)
		require.Empty(t, detail.NoDataState)
		require.Empty(t, detail.ExecErrState)
		require.Empty(t, detail.For)
	})

	t.Run("inactive state is normalized to normal", func(t *testing.T) {
		title := "Quiet Rule"
		provisioned := &models.ProvisionedAlertRule{
			UID:   "rule-quiet",
			Title: &title,
		}

		evalTime := time.Date(2026, 2, 28, 10, 30, 0, 0, time.UTC)
		runtime := &alertingRule{
			State:          "inactive",
			Health:         "ok",
			Type:           "alerting",
			LastEvaluation: evalTime,
			Alerts:         nil,
		}

		detail := mergeRuleDetail(provisioned, runtime)

		require.Equal(t, "normal", detail.State, "inactive should be normalized to normal")
		require.Equal(t, "ok", detail.Health)
		require.Equal(t, "alerting", detail.Type)
		require.Equal(t, "2026-02-28T10:30:00Z", detail.LastEvaluation)
		require.Empty(t, detail.LastError)
		require.Nil(t, detail.Alerts)
	})
}

func TestConvertRulesResponseToSummary(t *testing.T) {
	evalTime := time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC)

	t.Run("converts multiple groups and rules", func(t *testing.T) {
		resp := &rulesResponse{}
		resp.Data.RuleGroups = []ruleGroup{
			{
				Name:      "group-1",
				FolderUID: "folder-a",
				Rules: []alertingRule{
					{
						UID:            "uid-1",
						Name:           "High CPU",
						State:          "firing",
						Health:         "ok",
						LastEvaluation: evalTime,
						Duration:       300, // 5m
						Labels:         labels.FromStrings("severity", "critical"),
						Annotations:    labels.FromStrings("summary", "CPU is high"),
					},
					{
						UID:            "uid-2",
						Name:           "Low Memory",
						State:          "inactive",
						Health:         "ok",
						LastEvaluation: evalTime,
					},
				},
			},
			{
				Name:      "group-2",
				FolderUID: "folder-b",
				Rules: []alertingRule{
					{
						UID:            "uid-3",
						Name:           "Disk Full",
						State:          "pending",
						Health:         "ok",
						LastEvaluation: evalTime,
						Duration:       600, // 10m
					},
				},
			},
		}

		summaries := convertRulesResponseToSummary(resp)
		require.Len(t, summaries, 3)

		require.Equal(t, "uid-1", summaries[0].UID)
		require.Equal(t, "High CPU", summaries[0].Title)
		require.Equal(t, "firing", summaries[0].State)
		require.Equal(t, "ok", summaries[0].Health)
		require.Equal(t, "folder-a", summaries[0].FolderUID)
		require.Equal(t, "group-1", summaries[0].RuleGroup)
		require.Equal(t, "5m0s", summaries[0].For)
		require.Equal(t, "2026-02-28T12:00:00Z", summaries[0].LastEvaluation)
		require.Equal(t, map[string]string{"severity": "critical"}, summaries[0].Labels)
		require.Equal(t, map[string]string{"summary": "CPU is high"}, summaries[0].Annotations)

		require.Equal(t, "uid-2", summaries[1].UID)
		require.Equal(t, "Low Memory", summaries[1].Title)
		require.Equal(t, "normal", summaries[1].State)
		require.Equal(t, "folder-a", summaries[1].FolderUID)
		require.Equal(t, "group-1", summaries[1].RuleGroup)
		require.Empty(t, summaries[1].For)
		require.Nil(t, summaries[1].Labels)
		require.Nil(t, summaries[1].Annotations)

		require.Equal(t, "uid-3", summaries[2].UID)
		require.Equal(t, "Disk Full", summaries[2].Title)
		require.Equal(t, "pending", summaries[2].State)
		require.Equal(t, "folder-b", summaries[2].FolderUID)
		require.Equal(t, "group-2", summaries[2].RuleGroup)
		require.Equal(t, "10m0s", summaries[2].For)
	})

	t.Run("empty response returns nil", func(t *testing.T) {
		resp := &rulesResponse{}
		summaries := convertRulesResponseToSummary(resp)
		require.Nil(t, summaries)
	})

	t.Run("zero last evaluation is omitted", func(t *testing.T) {
		resp := &rulesResponse{}
		resp.Data.RuleGroups = []ruleGroup{
			{
				Name:      "g",
				FolderUID: "f",
				Rules: []alertingRule{
					{UID: "uid-4", Name: "Zero Eval", State: "inactive", Health: "ok"},
				},
			},
		}

		summaries := convertRulesResponseToSummary(resp)
		require.Len(t, summaries, 1)
		require.Empty(t, summaries[0].LastEvaluation)
	})

	t.Run("fills Grafana-managed UID from internal labels when response omits top-level UID", func(t *testing.T) {
		resp := &rulesResponse{}
		resp.Data.RuleGroups = []ruleGroup{
			{
				Name: "LegacyGroup",
				Rules: []alertingRule{
					{
						Name:   "Legacy Alert",
						State:  "inactive",
						Health: "ok",
						Labels: labels.FromStrings(
							"severity", "critical",
							"__alert_rule_uid__", "legacy-rule-uid",
							"__alert_rule_namespace_uid__", "legacy-folder-uid",
						),
					},
				},
			},
		}

		summaries := convertRulesResponseToSummary(resp)
		require.Len(t, summaries, 1)
		require.Equal(t, "legacy-rule-uid", summaries[0].UID)
		require.Equal(t, "legacy-folder-uid", summaries[0].FolderUID)
		require.Equal(t, "LegacyGroup", summaries[0].RuleGroup)
		require.Equal(t, map[string]string{"severity": "critical"}, summaries[0].Labels)
	})
}

func TestFilterSummaryByLabels(t *testing.T) {
	summaries := []alertRuleSummary{
		{UID: "r1", Title: "Rule 1", Labels: map[string]string{"severity": "critical", "team": "backend"}},
		{UID: "r2", Title: "Rule 2", Labels: map[string]string{"severity": "warning", "team": "frontend"}},
		{UID: "r3", Title: "Rule 3", Labels: map[string]string{"severity": "critical", "team": "frontend"}},
		{UID: "r4", Title: "Rule 4"},
	}

	t.Run("no selectors returns all", func(t *testing.T) {
		filtered, err := filterSummaryByLabels(summaries, nil)
		require.NoError(t, err)
		require.Len(t, filtered, 4)
	})

	t.Run("filter by single label", func(t *testing.T) {
		filtered, err := filterSummaryByLabels(summaries, []Selector{
			{Filters: []LabelMatcher{{Name: "severity", Type: "=", Value: "critical"}}},
		})
		require.NoError(t, err)
		require.Len(t, filtered, 2)
		require.Equal(t, "r1", filtered[0].UID)
		require.Equal(t, "r3", filtered[1].UID)
	})

	t.Run("filter by multiple labels", func(t *testing.T) {
		filtered, err := filterSummaryByLabels(summaries, []Selector{
			{Filters: []LabelMatcher{
				{Name: "severity", Type: "=", Value: "critical"},
				{Name: "team", Type: "=", Value: "backend"},
			}},
		})
		require.NoError(t, err)
		require.Len(t, filtered, 1)
		require.Equal(t, "r1", filtered[0].UID)
	})

	t.Run("nil labels are treated as empty map", func(t *testing.T) {
		filtered, err := filterSummaryByLabels(summaries, []Selector{
			{Filters: []LabelMatcher{{Name: "severity", Type: "=", Value: "critical"}}},
		})
		require.NoError(t, err)
		// r4 has nil labels, should not match
		for _, s := range filtered {
			require.NotEqual(t, "r4", s.UID)
		}
	})
}

func TestFilterSummaryByRuleType(t *testing.T) {
	summaries := []alertRuleSummary{
		{UID: "r1", Title: "Alert 1", Type: "alerting"},
		{UID: "r2", Title: "Recording 1", Type: "recording"},
		{UID: "r3", Title: "Alert 2", Type: "alerting"},
	}

	t.Run("filter alerting", func(t *testing.T) {
		filtered := filterSummaryByRuleType(summaries, "alerting")
		require.Len(t, filtered, 2)
		require.Equal(t, "r1", filtered[0].UID)
		require.Equal(t, "r3", filtered[1].UID)
	})

	t.Run("filter recording", func(t *testing.T) {
		filtered := filterSummaryByRuleType(summaries, "recording")
		require.Len(t, filtered, 1)
		require.Equal(t, "r2", filtered[0].UID)
	})

	t.Run("unknown type returns empty", func(t *testing.T) {
		filtered := filterSummaryByRuleType(summaries, "unknown")
		require.Empty(t, filtered)
	})
}

func TestFilterSummaryByRuleName(t *testing.T) {
	summaries := []alertRuleSummary{
		{UID: "r1", Title: "HighNoQuotesRateForT2Chains"},
		{UID: "r2", Title: "HighNoQuotesRateForT1Chains"},
		{UID: "r3", Title: "GetQuoteErrorRate5Percent"},
		{UID: "r4", Title: "GatewayAPINoHeartbeatsSent"},
	}

	t.Run("exact match", func(t *testing.T) {
		filtered := filterSummaryByRuleName(summaries, "HighNoQuotesRateForT2Chains")
		require.Len(t, filtered, 1)
		require.Equal(t, "r1", filtered[0].UID)
	})

	t.Run("partial match", func(t *testing.T) {
		filtered := filterSummaryByRuleName(summaries, "NoQuotesRate")
		require.Len(t, filtered, 2)
		require.Equal(t, "r1", filtered[0].UID)
		require.Equal(t, "r2", filtered[1].UID)
	})

	t.Run("case-insensitive match", func(t *testing.T) {
		filtered := filterSummaryByRuleName(summaries, "highnoquotes")
		require.Len(t, filtered, 2)
	})

	t.Run("no match returns empty", func(t *testing.T) {
		filtered := filterSummaryByRuleName(summaries, "DoesNotExist")
		require.Empty(t, filtered)
	})

	t.Run("empty name keeps all", func(t *testing.T) {
		// Callers guard on empty RuleName before invoking the filter,
		// but the filter itself must not drop everything on "".
		filtered := filterSummaryByRuleName(summaries, "")
		require.Len(t, filtered, 4)
	})
}

func TestFindRuleInResponse(t *testing.T) {
	evalTime := time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC)

	resp := &rulesResponse{}
	resp.Data.RuleGroups = []ruleGroup{
		{
			Name:      "group-1",
			FolderUID: "folder-a",
			Rules: []alertingRule{
				{
					UID:            "uid-1",
					Name:           "Rule One",
					State:          "firing",
					Health:         "ok",
					LastEvaluation: evalTime,
				},
				{
					UID:            "uid-2",
					Name:           "Rule Two",
					State:          "inactive",
					Health:         "ok",
					LastEvaluation: evalTime,
				},
			},
		},
		{
			Name:      "group-2",
			FolderUID: "folder-b",
			Rules: []alertingRule{
				{
					UID:            "uid-3",
					Name:           "Rule Three",
					State:          "pending",
					Health:         "ok",
					LastEvaluation: evalTime,
				},
			},
		},
	}

	t.Run("finds rule in first group", func(t *testing.T) {
		rule := findRuleInResponse(resp, "uid-1")
		require.NotNil(t, rule)
		require.Equal(t, "Rule One", rule.Name)
		require.Equal(t, "firing", rule.State)
	})

	t.Run("finds rule in second group", func(t *testing.T) {
		rule := findRuleInResponse(resp, "uid-3")
		require.NotNil(t, rule)
		require.Equal(t, "Rule Three", rule.Name)
		require.Equal(t, "pending", rule.State)
	})

	t.Run("finds rule by internal UID label when top-level UID is missing", func(t *testing.T) {
		legacyResp := &rulesResponse{}
		legacyResp.Data.RuleGroups = []ruleGroup{
			{
				Name: "legacy-group",
				Rules: []alertingRule{
					{
						Name:   "Legacy Rule",
						Labels: labels.FromStrings(alertRuleUIDLabel, "legacy-uid"),
					},
				},
			},
		}

		rule := findRuleInResponse(legacyResp, "legacy-uid")
		require.NotNil(t, rule)
		require.Equal(t, "Legacy Rule", rule.Name)
	})

	t.Run("returns nil for nonexistent UID", func(t *testing.T) {
		rule := findRuleInResponse(resp, "uid-missing")
		require.Nil(t, rule)
	})

	t.Run("returns nil for empty response", func(t *testing.T) {
		emptyResp := &rulesResponse{}
		rule := findRuleInResponse(emptyResp, "uid-1")
		require.Nil(t, rule)
	})

	t.Run("returns pointer to original rule (not copy)", func(t *testing.T) {
		rule := findRuleInResponse(resp, "uid-2")
		require.NotNil(t, rule)
		require.Equal(t, "Rule Two", rule.Name)
		// Verify it's a pointer into the original slice
		rule.Name = "Modified"
		require.Equal(t, "Modified", resp.Data.RuleGroups[0].Rules[1].Name)
		// Restore
		resp.Data.RuleGroups[0].Rules[1].Name = "Rule Two"
	})
}

func TestConvertAlertQueries(t *testing.T) {
	t.Run("auto-assigns RefID from index when empty", func(t *testing.T) {
		queries := []*AlertQuery{
			{DatasourceUID: "prometheus", Model: AlertQueryModel{Expr: "up"}},
			{DatasourceUID: "__expr__", Model: AlertQueryModel{Type: "math", Expression: "$A > 0"}},
		}
		result, err := convertAlertQueries(queries)
		require.NoError(t, err)
		require.Len(t, result, 2)
		require.Equal(t, "A", result[0].RefID)
		require.Equal(t, "B", result[1].RefID)
	})

	t.Run("preserves explicit RefID", func(t *testing.T) {
		queries := []*AlertQuery{
			{RefID: "X", DatasourceUID: "prometheus", Model: AlertQueryModel{Expr: "up"}},
		}
		result, err := convertAlertQueries(queries)
		require.NoError(t, err)
		require.Equal(t, "X", result[0].RefID)
	})

	t.Run("defaults RelativeTimeRange for non-expression queries", func(t *testing.T) {
		queries := []*AlertQuery{
			{DatasourceUID: "prometheus", Model: AlertQueryModel{Expr: "up"}},
		}
		result, err := convertAlertQueries(queries)
		require.NoError(t, err)
		require.NotNil(t, result[0].RelativeTimeRange)
		require.Equal(t, models.Duration(600), result[0].RelativeTimeRange.From)
		require.Equal(t, models.Duration(0), result[0].RelativeTimeRange.To)
	})

	t.Run("does not default RelativeTimeRange for __expr__ queries", func(t *testing.T) {
		queries := []*AlertQuery{
			{DatasourceUID: "__expr__", Model: AlertQueryModel{Type: "math", Expression: "$A > 0"}},
		}
		result, err := convertAlertQueries(queries)
		require.NoError(t, err)
		require.Nil(t, result[0].RelativeTimeRange)
	})

	t.Run("handles empty model", func(t *testing.T) {
		queries := []*AlertQuery{
			{DatasourceUID: "prometheus", Model: AlertQueryModel{}},
		}
		result, err := convertAlertQueries(queries)
		require.NoError(t, err)
		require.Len(t, result, 1)
		require.Equal(t, "A", result[0].RefID)
	})

	t.Run("mixed data source and expression queries", func(t *testing.T) {
		queries := []*AlertQuery{
			{
				DatasourceUID:     "prometheus",
				RelativeTimeRange: &RelativeTimeRange{From: 300, To: 0},
				Model:             AlertQueryModel{Expr: "up{job=\"api\"}"},
			},
			{
				DatasourceUID: "__expr__",
				Model: AlertQueryModel{
					Type:       "reduce",
					Expression: "A",
					Reducer:    "last",
				},
			},
			{
				DatasourceUID: "__expr__",
				Model: AlertQueryModel{
					Type:       "threshold",
					Expression: "B",
					Conditions: []AlertCondition{
						{Evaluator: ConditionEvaluator{Type: "gt", Params: []float64{0.95}}},
					},
				},
			},
		}
		result, err := convertAlertQueries(queries)
		require.NoError(t, err)
		require.Len(t, result, 3)

		// Data source query
		require.Equal(t, "A", result[0].RefID)
		require.Equal(t, "prometheus", result[0].DatasourceUID)
		require.NotNil(t, result[0].RelativeTimeRange)
		require.Equal(t, models.Duration(300), result[0].RelativeTimeRange.From)

		// Reduce expression
		require.Equal(t, "B", result[1].RefID)
		require.Equal(t, "__expr__", result[1].DatasourceUID)
		require.Nil(t, result[1].RelativeTimeRange)

		// Threshold expression
		require.Equal(t, "C", result[2].RefID)
		require.Equal(t, "__expr__", result[2].DatasourceUID)
	})

	t.Run("empty input returns empty output", func(t *testing.T) {
		result, err := convertAlertQueries(nil)
		require.NoError(t, err)
		require.Empty(t, result)
	})

	t.Run("preserves explicit RelativeTimeRange", func(t *testing.T) {
		queries := []*AlertQuery{
			{
				DatasourceUID:     "prometheus",
				RelativeTimeRange: &RelativeTimeRange{From: 3600, To: 1800},
				Model:             AlertQueryModel{Expr: "up"},
			},
		}
		result, err := convertAlertQueries(queries)
		require.NoError(t, err)
		require.NotNil(t, result[0].RelativeTimeRange)
		require.Equal(t, models.Duration(3600), result[0].RelativeTimeRange.From)
		require.Equal(t, models.Duration(1800), result[0].RelativeTimeRange.To)
	})

	t.Run("preserves extra model fields for Graphite queries", func(t *testing.T) {
		queries := []*AlertQuery{
			{
				RefID:             "C",
				DatasourceUID:     "000000004",
				RelativeTimeRange: &RelativeTimeRange{From: 300, To: 0},
				Model: AlertQueryModel{
					Extra: map[string]any{
						"datasource": map[string]any{"type": "graphite", "uid": "000000004"},
						"target":     "alias(asPercent(sumSeries(a), sumSeries(b)), 'error rate')",
						"textEditor": true,
						"refId":      "C",
					},
				},
			},
		}
		result, err := convertAlertQueries(queries)
		require.NoError(t, err)
		require.Len(t, result, 1)
		require.Equal(t, "C", result[0].RefID)

		model := result[0].Model.(map[string]any)
		require.Equal(t, "alias(asPercent(sumSeries(a), sumSeries(b)), 'error rate')", model["target"])
		require.Equal(t, true, model["textEditor"])
		ds, ok := model["datasource"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "graphite", ds["type"])
	})

	t.Run("preserves classic_conditions with operator, query, and reducer", func(t *testing.T) {
		queries := []*AlertQuery{
			{
				RefID:         "A",
				DatasourceUID: "__expr__",
				Model: AlertQueryModel{
					Type: "classic_conditions",
					Conditions: []AlertCondition{
						{
							Evaluator: ConditionEvaluator{Type: "gt", Params: []float64{0.1}},
							Operator:  &ConditionOperator{Type: "and"},
							Query:     &ConditionQuery{Params: []string{"C"}},
							Reducer:   &ConditionReducer{Type: "avg"},
						},
					},
				},
			},
		}
		result, err := convertAlertQueries(queries)
		require.NoError(t, err)
		require.Len(t, result, 1)

		model := result[0].Model.(map[string]any)
		conditions, ok := model["conditions"].([]any)
		require.True(t, ok)
		require.Len(t, conditions, 1)

		cond := conditions[0].(map[string]any)
		// Verify evaluator
		evaluator := cond["evaluator"].(map[string]any)
		require.Equal(t, "gt", evaluator["type"])
		// Verify operator is preserved
		operator := cond["operator"].(map[string]any)
		require.Equal(t, "and", operator["type"])
		// Verify query params (RefID reference) is preserved
		query := cond["query"].(map[string]any)
		params := query["params"].([]any)
		require.Equal(t, "C", params[0])
		// Verify reducer is preserved
		reducer := cond["reducer"].(map[string]any)
		require.Equal(t, "avg", reducer["type"])
	})
}

func TestAlertQueryModel_JSONRoundTrip(t *testing.T) {
	t.Run("round-trips Graphite model without data loss", func(t *testing.T) {
		input := `{
			"datasource": {"type": "graphite", "uid": "000000004"},
			"target": "alias(asPercent(a, b), 'rate')",
			"textEditor": true,
			"intervalMs": 1000,
			"maxDataPoints": 43200,
			"refCount": 0,
			"refId": "C"
		}`

		var model AlertQueryModel
		err := json.Unmarshal([]byte(input), &model)
		require.NoError(t, err)

		// Typed fields should be empty (Graphite doesn't use them)
		require.Empty(t, model.Expr)
		require.Empty(t, model.Type)

		// Extra should have all Graphite-specific fields
		require.Equal(t, "alias(asPercent(a, b), 'rate')", model.Extra["target"])
		require.Equal(t, true, model.Extra["textEditor"])
		require.Equal(t, float64(1000), model.Extra["intervalMs"])

		// Re-marshal and verify no data loss
		output, err := json.Marshal(model)
		require.NoError(t, err)

		var roundTripped map[string]any
		err = json.Unmarshal(output, &roundTripped)
		require.NoError(t, err)

		require.Equal(t, "alias(asPercent(a, b), 'rate')", roundTripped["target"])
		require.Equal(t, true, roundTripped["textEditor"])
		require.Equal(t, float64(1000), roundTripped["intervalMs"])
	})

	t.Run("round-trips classic_conditions with all fields", func(t *testing.T) {
		input := `{
			"type": "classic_conditions",
			"conditions": [
				{
					"evaluator": {"type": "gt", "params": [0.1]},
					"operator": {"type": "and"},
					"query": {"params": ["C"]},
					"reducer": {"type": "avg"}
				}
			]
		}`

		var model AlertQueryModel
		err := json.Unmarshal([]byte(input), &model)
		require.NoError(t, err)
		require.Equal(t, "classic_conditions", model.Type)
		require.Len(t, model.Conditions, 1)
		require.NotNil(t, model.Conditions[0].Operator)
		require.Equal(t, "and", model.Conditions[0].Operator.Type)
		require.NotNil(t, model.Conditions[0].Query)
		require.Equal(t, []string{"C"}, model.Conditions[0].Query.Params)
		require.NotNil(t, model.Conditions[0].Reducer)
		require.Equal(t, "avg", model.Conditions[0].Reducer.Type)

		// Re-marshal
		output, err := json.Marshal(model)
		require.NoError(t, err)

		var roundTripped map[string]any
		err = json.Unmarshal(output, &roundTripped)
		require.NoError(t, err)

		conditions := roundTripped["conditions"].([]any)
		cond := conditions[0].(map[string]any)
		query := cond["query"].(map[string]any)
		params := query["params"].([]any)
		require.Equal(t, "C", params[0])
	})
}

func TestQuoteUnquotedLabelValues(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "already quoted",
			input:    `{severity="critical"}`,
			expected: `{severity="critical"}`,
		},
		{
			name:     "unquoted value",
			input:    `{severity=critical}`,
			expected: `{severity="critical"}`,
		},
		{
			name:     "unquoted regex",
			input:    `{team=~backend.*}`,
			expected: `{team=~"backend.*"}`,
		},
		{
			name:     "quoted regex unchanged",
			input:    `{team=~"backend.*"}`,
			expected: `{team=~"backend.*"}`,
		},
		{
			name:     "multiple unquoted",
			input:    `{severity=critical, team=backend}`,
			expected: `{severity="critical", team="backend"}`,
		},
		{
			name:     "mixed quoted and unquoted",
			input:    `{severity="critical", team=backend}`,
			expected: `{severity="critical", team="backend"}`,
		},
		{
			name:     "negation unquoted",
			input:    `{env!=dev}`,
			expected: `{env!="dev"}`,
		},
		{
			name:     "negative regex unquoted",
			input:    `{env!~staging.*}`,
			expected: `{env!~"staging.*"}`,
		},
		{
			name:     "equals sign inside quoted value unchanged",
			input:    `{path="/a?b=c", severity=critical}`,
			expected: `{path="/a?b=c", severity="critical"}`,
		},
		{
			name:     "single-quoted value unchanged",
			input:    `{team='a=b', env=dev}`,
			expected: `{team='a=b', env="dev"}`,
		},
		{
			name:     "empty selector",
			input:    `{}`,
			expected: `{}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := quoteUnquotedLabelValues(tc.input)
			require.Equal(t, tc.expected, result)
		})
	}
}

func TestBuildGetRulesOpts_StateValidation(t *testing.T) {
	t.Run("valid states accepted", func(t *testing.T) {
		for _, state := range []string{"firing", "pending", "normal", "recovering", "nodata", "error"} {
			_, err := buildGetRulesOpts(listFilterParams{States: []string{state}}, "", "")
			require.NoError(t, err, "state %q should be valid", state)
		}
	})

	t.Run("invalid state rejected", func(t *testing.T) {
		_, err := buildGetRulesOpts(listFilterParams{States: []string{"unknown"}}, "", "")
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid state")
	})

	t.Run("mixed valid and invalid states rejected", func(t *testing.T) {
		_, err := buildGetRulesOpts(listFilterParams{States: []string{"firing", "bogus"}}, "", "")
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid state")
	})
}

func TestParseSelectorStrings_UnquotedValues(t *testing.T) {
	t.Run("accepts unquoted values", func(t *testing.T) {
		selectors, err := parseSelectorStrings([]string{`{severity=critical}`})
		require.NoError(t, err)
		require.Len(t, selectors, 1)
		require.Len(t, selectors[0].Filters, 1)
		require.Equal(t, "severity", selectors[0].Filters[0].Name)
		require.Equal(t, "critical", selectors[0].Filters[0].Value)
	})

	t.Run("accepts already-quoted values", func(t *testing.T) {
		selectors, err := parseSelectorStrings([]string{`{severity="critical"}`})
		require.NoError(t, err)
		require.Len(t, selectors, 1)
		require.Equal(t, "critical", selectors[0].Filters[0].Value)
	})

	t.Run("accepts equals sign inside quoted value", func(t *testing.T) {
		selectors, err := parseSelectorStrings([]string{`{path="/search?q=abc"}`})
		require.NoError(t, err)
		require.Len(t, selectors, 1)
		require.Equal(t, "/search?q=abc", selectors[0].Filters[0].Value)
	})

	t.Run("accepts metric-prefixed selector with unquoted values", func(t *testing.T) {
		selectors, err := parseSelectorStrings([]string{`up{env!=dev, team=~back.*}`})
		require.NoError(t, err)
		require.Len(t, selectors, 1)
		require.ElementsMatch(t, []LabelMatcher{
			{Name: "__name__", Type: "=", Value: "up"},
			{Name: "env", Type: "!=", Value: "dev"},
			{Name: "team", Type: "=~", Value: "back.*"},
		}, selectors[0].Filters)
	})

	t.Run("error quotes the original selector", func(t *testing.T) {
		_, err := parseSelectorStrings([]string{`{severity=}`})
		require.Error(t, err)
		require.Contains(t, err.Error(), `invalid label selector "{severity=}"`)
	})
}

func TestParseMatcherStrings_UnquotedValues(t *testing.T) {
	t.Run("accepts unquoted values", func(t *testing.T) {
		matchers, err := parseMatcherStrings([]string{`severity=critical`})
		require.NoError(t, err)
		require.Len(t, matchers, 1)
		require.Equal(t, "severity", matchers[0].Name)
		require.Equal(t, "critical", matchers[0].Value)
	})

	t.Run("accepts already-quoted values", func(t *testing.T) {
		matchers, err := parseMatcherStrings([]string{`severity="critical"`})
		require.NoError(t, err)
		require.Len(t, matchers, 1)
		require.Equal(t, "critical", matchers[0].Value)
	})
}

// Every value/operator pair must survive each selector shape LLMs send.
func TestParseSelectorStrings_Shapes(t *testing.T) {
	values := []string{"api", "/users/{id}", "/a?b=c", "x,y", "a}b", `q"=x`, "O'Reilly", `C:\temp`, "line\nbreak"}
	shapes := []struct{ input, canonical string }{
		{"{%s, env=dev}", `{%s, env="dev"}`},
		{"%s, env=dev", `{%s, env="dev"}`},
		{"env=dev, %s", `{env="dev", %s}`},
		{"up{%s}", "up{%s}"},
		{"up{%s, env=dev}", `up{%s, env="dev"}`},
	}

	for _, value := range values {
		for _, op := range []string{"=", "!=", "=~", "!~"} {
			matcher := "path" + op + strconv.Quote(value)
			for _, shape := range shapes {
				input := fmt.Sprintf(shape.input, matcher)
				t.Run(input, func(t *testing.T) {
					want, err := promqlParser.ParseMetricSelector(fmt.Sprintf(shape.canonical, matcher))
					require.NoError(t, err)

					selectors, err := parseSelectorStrings([]string{input})
					require.NoError(t, err)
					got, err := promqlParser.ParseMetricSelector(selectors[0].String())
					require.NoError(t, err)
					require.ElementsMatch(t, matcherStrings(want), matcherStrings(got))
				})
			}
		}
	}
}

func TestParseSelectorStrings_UnquotedValueShapes(t *testing.T) {
	for _, input := range []string{"path=api, env=dev", "{path=api, env=dev}", "up{path=api, env=dev}"} {
		t.Run(input, func(t *testing.T) {
			selectors, err := parseSelectorStrings([]string{input})
			require.NoError(t, err)
			require.Contains(t, selectors[0].Filters, LabelMatcher{Name: "path", Type: "=", Value: "api"})
			require.Contains(t, selectors[0].Filters, LabelMatcher{Name: "env", Type: "=", Value: "dev"})
		})
	}
}

func TestManageRulesWriteParams_RuleStates(t *testing.T) {
	base := func(noData, execErr string) ManageRulesWriteParams {
		return ManageRulesWriteParams{
			Operation:    "create",
			Title:        "Test Rule",
			RuleGroup:    "test-group",
			FolderUID:    "test-folder",
			Condition:    "A",
			Data:         []map[string]any{{"refId": "A", "datasourceUid": "prom", "model": map[string]any{"expr": "up"}}},
			NoDataState:  noData,
			ExecErrState: execErr,
			For:          "5m",
			OrgID:        1,
		}
	}

	t.Run("accepts Error for exec_err_state", func(t *testing.T) {
		cp, err := base("NoData", "Error").toCreateParams()
		require.NoError(t, err)
		require.Equal(t, "Error", cp.ExecErrState)
		require.NoError(t, cp.validate())
	})

	t.Run("normalizes case", func(t *testing.T) {
		cp, err := base("nodata", "ok").toCreateParams()
		require.NoError(t, err)
		require.Equal(t, "NoData", cp.NoDataState)
		require.Equal(t, "OK", cp.ExecErrState)

		up, err := ManageRulesWriteParams{Operation: "update", RuleUID: "r1", NoDataState: "ALERTING", ExecErrState: "error"}.toUpdateParams()
		require.NoError(t, err)
		require.Equal(t, "Alerting", up.NoDataState)
		require.Equal(t, "Error", up.ExecErrState)
	})

	t.Run("rejects NoData for exec_err_state with the accepted values", func(t *testing.T) {
		err := base("NoData", "NoData").validate()
		require.EqualError(t, err, `exec_err_state must be one of OK, Alerting, Error, got "NoData"`)
	})

	t.Run("rejects Error for no_data_state with the accepted values", func(t *testing.T) {
		_, err := base("Error", "OK").toCreateParams()
		require.EqualError(t, err, `no_data_state must be one of Alerting, NoData, OK, got "Error"`)
	})

	t.Run("leaves empty states to the required checks", func(t *testing.T) {
		err := base("", "OK").validate()
		require.EqualError(t, err, "no_data_state is required")
	})

	t.Run("direct params reject values Grafana refuses", func(t *testing.T) {
		params := CreateAlertRuleParams{
			Title: "Test Rule", RuleGroup: "g", FolderUID: "f", Condition: "A",
			Data: []*AlertQuery{{RefID: "A"}}, NoDataState: "OK", ExecErrState: "NoData", For: "5m", OrgID: 1,
		}
		require.EqualError(t, params.validate(), `exec_err_state must be one of OK, Alerting, Error, got "NoData"`)
	})
}

func TestRuleStatesMatchClientValidation(t *testing.T) {
	// The generated client validates states before sending, so every value
	// the tool accepts must pass it, and NoData must fail for exec_err_state.
	stateError := func(rule *models.ProvisionedAlertRule, field string) bool {
		return strings.Contains(fmt.Sprint(rule.Validate(strfmt.Default)), field+" in body should be one of")
	}
	for _, state := range execErrStates {
		require.False(t, stateError(&models.ProvisionedAlertRule{ExecErrState: &state}, "execErrState"), state)
	}
	for _, state := range noDataStates {
		require.False(t, stateError(&models.ProvisionedAlertRule{NoDataState: &state}, "noDataState"), state)
	}
	noData := "NoData"
	require.True(t, stateError(&models.ProvisionedAlertRule{ExecErrState: &noData}, "execErrState"))
}
