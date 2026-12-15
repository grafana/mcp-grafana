package tools

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func boolPtr(b bool) *bool { return &b }

// rfc3339 renders an offset from now, so tests exercising the "already
// expired" check stay valid as the clock moves.
func rfc3339(offset time.Duration) string {
	return time.Now().Add(offset).UTC().Format(time.RFC3339)
}

func TestManageSilencesParams_Validate(t *testing.T) {
	validMatchers := []SilenceMatcherParam{{Name: "severity", Value: "critical"}}
	start := rfc3339(time.Hour)
	end := rfc3339(2 * time.Hour)
	comment := "maintenance window"

	tests := []struct {
		name    string
		params  ManageSilencesParams
		wantErr string
	}{
		{
			name:    "list is rejected",
			params:  ManageSilencesParams{Operation: "list"},
			wantErr: "unknown operation",
		},
		{
			name: "get is rejected",
			params: ManageSilencesParams{
				Operation: "get",
				SilenceID: strPtr("sil-1"),
			},
			wantErr: "unknown operation",
		},
		{
			name: "create with all required fields is valid",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   &comment,
			},
		},
		{
			name: "create with silence_id is rejected",
			params: ManageSilencesParams{
				Operation: "create",
				SilenceID: strPtr("abc123"),
				Matchers:  validMatchers,
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   &comment,
			},
			wantErr: "silence_id must not be set for 'create'",
		},
		{
			name: "create with an empty silence_id is valid",
			params: ManageSilencesParams{
				Operation: "create",
				SilenceID: strPtr(""),
				Matchers:  validMatchers,
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   &comment,
			},
		},
		{
			name: "create without matchers",
			params: ManageSilencesParams{
				Operation: "create",
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   &comment,
			},
			wantErr: "matchers is required",
		},
		{
			name: "create with empty matchers slice",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  []SilenceMatcherParam{},
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   &comment,
			},
			wantErr: "matchers is required",
		},
		{
			name: "create with matcher missing name",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  []SilenceMatcherParam{{Value: "critical"}},
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   &comment,
			},
			wantErr: "name is required",
		},
		{
			name: "create without starts_at",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				EndsAt:    &end,
				Comment:   &comment,
			},
			wantErr: "starts_at is required",
		},
		{
			name: "create without ends_at",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  &start,
				Comment:   &comment,
			},
			wantErr: "ends_at is required",
		},
		{
			name: "create with invalid starts_at",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  strPtr("not-a-timestamp"),
				EndsAt:    &end,
				Comment:   &comment,
			},
			wantErr: "starts_at must be a valid RFC3339 timestamp",
		},
		{
			name: "create with invalid ends_at",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  &start,
				EndsAt:    strPtr("2026-07-11 12:00"),
				Comment:   &comment,
			},
			wantErr: "ends_at must be a valid RFC3339 timestamp",
		},
		{
			name: "create without comment",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  &start,
				EndsAt:    &end,
			},
			wantErr: "comment is required",
		},
		{
			name: "create with empty comment",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   strPtr(""),
			},
			wantErr: "comment is required",
		},
		{
			name: "create with ends_at before starts_at",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  &end,
				EndsAt:    &start,
				Comment:   &comment,
			},
			wantErr: "must be after starts_at",
		},
		{
			name: "create with a zero-length window",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  &start,
				EndsAt:    &start,
				Comment:   &comment,
			},
			wantErr: "must be after starts_at",
		},
		{
			name: "create with a window entirely in the past",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  strPtr(rfc3339(-2 * time.Hour)),
				EndsAt:    strPtr(rfc3339(-time.Hour)),
				Comment:   &comment,
			},
			wantErr: "is in the past",
		},
		{
			name: "create starting in the past but ending in the future is valid",
			params: ManageSilencesParams{
				Operation: "create",
				Matchers:  validMatchers,
				StartsAt:  strPtr(rfc3339(-time.Hour)),
				EndsAt:    &end,
				Comment:   &comment,
			},
		},
		{
			name: "update with all required fields is valid",
			params: ManageSilencesParams{
				Operation: "update",
				SilenceID: strPtr("sil-1"),
				Matchers:  validMatchers,
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   &comment,
			},
		},
		{
			name: "update with a window that already closed points at delete",
			params: ManageSilencesParams{
				Operation: "update",
				SilenceID: strPtr("sil-1"),
				Matchers:  validMatchers,
				StartsAt:  strPtr(rfc3339(-time.Hour)),
				EndsAt:    strPtr(rfc3339(-time.Minute)),
				Comment:   &comment,
			},
			wantErr: "use the 'delete' operation to expire a silence early",
		},
		{
			name: "update still rejects an inverted window",
			params: ManageSilencesParams{
				Operation: "update",
				SilenceID: strPtr("sil-1"),
				Matchers:  validMatchers,
				StartsAt:  &end,
				EndsAt:    &start,
				Comment:   &comment,
			},
			wantErr: "must be after starts_at",
		},
		{
			name: "update without silence_id",
			params: ManageSilencesParams{
				Operation: "update",
				Matchers:  validMatchers,
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   &comment,
			},
			wantErr: "silence_id is required",
		},
		{
			name: "update without matchers still fails on payload",
			params: ManageSilencesParams{
				Operation: "update",
				SilenceID: strPtr("sil-1"),
				StartsAt:  &start,
				EndsAt:    &end,
				Comment:   &comment,
			},
			wantErr: "matchers is required",
		},
		{
			name: "delete with silence_id is valid",
			params: ManageSilencesParams{
				Operation: "delete",
				SilenceID: strPtr("sil-1"),
			},
		},
		{
			name:    "delete without silence_id",
			params:  ManageSilencesParams{Operation: "delete"},
			wantErr: "silence_id is required",
		},
		{
			name:    "unknown operation",
			params:  ManageSilencesParams{Operation: "expire"},
			wantErr: "unknown operation",
		},
		{
			name:    "empty operation",
			params:  ManageSilencesParams{Operation: ""},
			wantErr: "unknown operation",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.params.validate()
			if tc.wantErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestManageSilencesReadParams_Validate(t *testing.T) {
	tests := []struct {
		name    string
		params  ManageSilencesReadParams
		wantErr string
	}{
		{
			name:   "list is valid",
			params: ManageSilencesReadParams{Operation: "list"},
		},
		{
			name:   "list_notification_groups is valid",
			params: ManageSilencesReadParams{Operation: "list_notification_groups"},
		},
		{
			name: "list_notification_groups with filters and limits is valid",
			params: ManageSilencesReadParams{
				Operation: "list_notification_groups",
				AlertGroupFilterParams: AlertGroupFilterParams{
					Active:      boolPtr(true),
					Silenced:    boolPtr(false),
					Inhibited:   boolPtr(false),
					Filter:      []string{"severity=critical"},
					Receiver:    "slack-ops",
					GroupLimit:  10,
					LimitAlerts: 5,
				},
			},
		},
		{
			name: "list_notification_groups rejects silence fields",
			params: ManageSilencesReadParams{
				Operation: "list_notification_groups",
				Matchers:  []SilenceMatcherParam{{Name: "severity", Value: "critical"}},
			},
			wantErr: "only apply to the silence operations",
		},
		{
			name: "list_notification_groups rejects silence_id",
			params: ManageSilencesReadParams{
				Operation: "list_notification_groups",
				SilenceID: strPtr("sil-1"),
			},
			wantErr: "only apply to the silence operations",
		},
		{
			name: "list_notification_groups accepts an empty silence_id",
			params: ManageSilencesReadParams{
				Operation: "list_notification_groups",
				SilenceID: strPtr(""),
			},
		},
		{
			name: "list_notification_groups rejects a negative group_limit",
			params: ManageSilencesReadParams{
				Operation:              "list_notification_groups",
				AlertGroupFilterParams: AlertGroupFilterParams{GroupLimit: -1},
			},
			wantErr: "invalid group_limit",
		},
		{
			name: "list_notification_groups rejects a negative limit_alerts",
			params: ManageSilencesReadParams{
				Operation:              "list_notification_groups",
				AlertGroupFilterParams: AlertGroupFilterParams{LimitAlerts: -1},
			},
			wantErr: "invalid limit_alerts",
		},
		{
			name: "list with filters is valid",
			params: ManageSilencesReadParams{
				Operation: "list",
				RuleUID:   strPtr("abc123"),
				Matchers:  []SilenceMatcherParam{{Name: "severity", Value: "critical"}},
			},
		},
		{
			name: "get with silence_id is valid",
			params: ManageSilencesReadParams{
				Operation: "get",
				SilenceID: strPtr("sil-1"),
			},
		},
		{
			name:    "get without silence_id",
			params:  ManageSilencesReadParams{Operation: "get"},
			wantErr: "silence_id is required",
		},
		{
			name: "list rejects group filters",
			params: ManageSilencesReadParams{
				Operation:              "list",
				AlertGroupFilterParams: AlertGroupFilterParams{Receiver: "slack-ops"},
			},
			wantErr: "only apply to 'list_notification_groups'",
		},
		{
			name: "list accepts an empty silence_id",
			params: ManageSilencesReadParams{
				Operation: "list",
				SilenceID: strPtr(""),
			},
		},
		{
			name: "list rejects silence_id",
			params: ManageSilencesReadParams{
				Operation: "list",
				SilenceID: strPtr("sil-1"),
			},
			wantErr: "only applies to the 'get' operation",
		},
		{
			name: "get rejects rule_uid",
			params: ManageSilencesReadParams{
				Operation: "get",
				SilenceID: strPtr("sil-1"),
				RuleUID:   strPtr("rule-1"),
			},
			wantErr: "only apply to the 'list' operation",
		},
		{
			name: "get accepts an empty rule_uid",
			params: ManageSilencesReadParams{
				Operation: "get",
				SilenceID: strPtr("sil-1"),
				RuleUID:   strPtr(""),
			},
		},
		{
			name: "get rejects group filters",
			params: ManageSilencesReadParams{
				Operation:              "get",
				SilenceID:              strPtr("sil-1"),
				AlertGroupFilterParams: AlertGroupFilterParams{Active: boolPtr(true)},
			},
			wantErr: "only apply to 'list_notification_groups'",
		},
		{
			name:    "create is rejected by read-only variant",
			params:  ManageSilencesReadParams{Operation: "create"},
			wantErr: "unknown operation",
		},
		{
			name:    "delete is rejected by read-only variant",
			params:  ManageSilencesReadParams{Operation: "delete"},
			wantErr: "unknown operation",
		},
		{
			name:    "empty operation",
			params:  ManageSilencesReadParams{Operation: ""},
			wantErr: "unknown operation",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.params.validate()
			if tc.wantErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestMatcherToFilterString(t *testing.T) {
	tests := []struct {
		name    string
		matcher SilenceMatcherParam
		want    string
	}{
		{
			name:    "equality (default isEqual)",
			matcher: SilenceMatcherParam{Name: "severity", Value: "critical"},
			want:    `severity="critical"`,
		},
		{
			name:    "explicit isEqual true",
			matcher: SilenceMatcherParam{Name: "severity", Value: "critical", IsEqual: boolPtr(true)},
			want:    `severity="critical"`,
		},
		{
			name:    "regex equality",
			matcher: SilenceMatcherParam{Name: "pod", Value: "api-.*", IsRegex: true},
			want:    `pod=~"api-.*"`,
		},
		{
			name:    "negative equality",
			matcher: SilenceMatcherParam{Name: "env", Value: "prod", IsEqual: boolPtr(false)},
			want:    `env!="prod"`,
		},
		{
			name:    "negative regex",
			matcher: SilenceMatcherParam{Name: "pod", Value: "api-.*", IsRegex: true, IsEqual: boolPtr(false)},
			want:    `pod!~"api-.*"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, matcherToFilterString(tc.matcher))
		})
	}
}

func TestBuildSilenceFilters(t *testing.T) {
	t.Run("no filters", func(t *testing.T) {
		require.Empty(t, buildSilenceFilters(nil, nil))
	})

	t.Run("rule_uid produces __alert_rule_uid__ matcher", func(t *testing.T) {
		got := buildSilenceFilters(strPtr("rule-xyz"), nil)
		require.Equal(t, []string{`__alert_rule_uid__="rule-xyz"`}, got)
	})

	t.Run("empty rule_uid is ignored", func(t *testing.T) {
		require.Empty(t, buildSilenceFilters(strPtr(""), nil))
	})

	t.Run("rule_uid and matchers combine in order", func(t *testing.T) {
		got := buildSilenceFilters(strPtr("rule-xyz"), []SilenceMatcherParam{
			{Name: "team", Value: "sre"},
		})
		require.Equal(t, []string{`__alert_rule_uid__="rule-xyz"`, `team="sre"`}, got)
	})
}

func TestToPostableSilence(t *testing.T) {
	start := "2026-07-11T10:00:00Z"
	end := "2026-07-11T12:00:00Z"
	comment := "maintenance"

	t.Run("create applies created_by default and no id", func(t *testing.T) {
		p := ManageSilencesParams{
			Operation: "create",
			Matchers:  []SilenceMatcherParam{{Name: "severity", Value: "critical", IsEqual: boolPtr(false)}},
			StartsAt:  &start,
			EndsAt:    &end,
			Comment:   &comment,
		}
		s, err := p.toPostableSilence()
		require.NoError(t, err)
		require.Empty(t, s.ID)
		require.Equal(t, defaultSilenceCreatedBy, *s.CreatedBy)
		require.Equal(t, comment, *s.Comment)
		require.True(t, time.Time(*s.StartsAt).Equal(mustParseRFC3339(t, start)))
		require.True(t, time.Time(*s.EndsAt).Equal(mustParseRFC3339(t, end)))
		require.Len(t, s.Matchers, 1)
		require.Equal(t, "severity", *s.Matchers[0].Name)
		require.Equal(t, "critical", *s.Matchers[0].Value)
		require.NotNil(t, s.Matchers[0].IsRegex)
		require.False(t, *s.Matchers[0].IsRegex)
		require.NotNil(t, s.Matchers[0].IsEqual)
		require.False(t, *s.Matchers[0].IsEqual)

		// created_by must be present in the outgoing JSON, not just the struct,
		// and the timestamps must survive the strfmt.DateTime round-trip.
		raw, err := json.Marshal(s)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(raw, &decoded))
		require.Equal(t, defaultSilenceCreatedBy, decoded["createdBy"])
		_, hasID := decoded["id"]
		require.False(t, hasID, "id should be omitted for create")

		gotStart, err := time.Parse(time.RFC3339, decoded["startsAt"].(string))
		require.NoError(t, err)
		require.True(t, gotStart.Equal(mustParseRFC3339(t, start)))
		gotEnd, err := time.Parse(time.RFC3339, decoded["endsAt"].(string))
		require.NoError(t, err)
		require.True(t, gotEnd.Equal(mustParseRFC3339(t, end)))
	})

	t.Run("explicit created_by is preserved", func(t *testing.T) {
		p := ManageSilencesParams{
			Operation: "create",
			Matchers:  []SilenceMatcherParam{{Name: "severity", Value: "critical"}},
			StartsAt:  &start,
			EndsAt:    &end,
			Comment:   &comment,
			CreatedBy: strPtr("alice"),
		}
		s, err := p.toPostableSilence()
		require.NoError(t, err)
		require.Equal(t, "alice", *s.CreatedBy)
	})

	t.Run("update carries silence id through", func(t *testing.T) {
		p := ManageSilencesParams{
			Operation: "update",
			SilenceID: strPtr("sil-42"),
			Matchers:  []SilenceMatcherParam{{Name: "severity", Value: "critical"}},
			StartsAt:  &start,
			EndsAt:    &end,
			Comment:   &comment,
		}
		s, err := p.toPostableSilence()
		require.NoError(t, err)
		require.Equal(t, "sil-42", s.ID)

		raw, err := json.Marshal(s)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(raw, &decoded))
		require.Equal(t, "sil-42", decoded["id"])
	})

	t.Run("unparseable timestamps surface an error", func(t *testing.T) {
		p := ManageSilencesParams{
			Operation: "create",
			Matchers:  []SilenceMatcherParam{{Name: "severity", Value: "critical"}},
			StartsAt:  strPtr("not-a-timestamp"),
			EndsAt:    &end,
			Comment:   &comment,
		}
		_, err := p.toPostableSilence()
		require.ErrorContains(t, err, "starts_at must be a valid RFC3339 timestamp")
	})
}

func mustParseRFC3339(t *testing.T, v string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, v)
	require.NoError(t, err)
	return parsed
}
