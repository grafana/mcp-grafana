package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtractNextPath(t *testing.T) {
	tests := []struct {
		name    string
		rawURL  string
		want    string
		wantErr bool
	}{
		{
			name:   "standard pagination URL",
			rawURL: "https://oncall-prod-us-east-0.grafana.net/oncall/api/internal/v1/alertgroups/?cursor=abc123",
			want:   "alertgroups/?cursor=abc123",
		},
		{
			name:   "pagination with page number",
			rawURL: "https://oncall-prod.grafana.net/oncall/api/internal/v1/schedules/?page=2",
			want:   "schedules/?page=2",
		},
		{
			name:   "no query params",
			rawURL: "https://oncall.grafana.net/oncall/api/internal/v1/users/",
			want:   "users/",
		},
		{
			name:   "fallback for non-standard URL",
			rawURL: "https://example.com/some/other/path?page=2",
			want:   "some/other/path?page=2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := extractNextPath(tt.rawURL)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestAlertGroupStatusToState(t *testing.T) {
	tests := []struct {
		status any
		want   string
	}{
		{float64(0), "new"},
		{float64(1), "acknowledged"},
		{float64(2), "resolved"},
		{float64(3), "silenced"},
		{float64(99), "unknown"},
		{"resolved", "resolved"},
		{nil, "unknown"},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("status_%v", tt.status), func(t *testing.T) {
			got := alertGroupStatusToState(tt.status)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestInternalAlertGroupConversion(t *testing.T) {
	ag := &onCallAlertGroupInternal{
		PK:          "ABC123",
		AlertsCount: 5,
		Status:      float64(2),
		StartedAt:   "2025-01-15T10:00:00Z",
		ResolvedAt:  "2025-01-15T11:00:00Z",
		SilencedAt:  "",
		AlertReceiveChannel: map[string]any{
			"id":   "INT456",
			"name": "My Integration",
		},
		Team: "TEAM789",
		RenderForWeb: &renderForWeb{
			Title:   "High CPU Alert",
			Message: "CPU usage exceeded 90%",
		},
		Permalinks: map[string]string{
			"slack": "https://slack.com/archives/C123",
			"web":   "https://grafana.com/a/grafana-irm-app/alert-groups/ABC123",
		},
	}

	result := ag.toOnCallAlertGroup()

	assert.Equal(t, "ABC123", result.ID)
	assert.Equal(t, 5, result.AlertsCount)
	assert.Equal(t, "resolved", result.State)
	assert.Equal(t, "2025-01-15T10:00:00Z", result.CreatedAt)
	assert.Equal(t, "2025-01-15T11:00:00Z", result.ResolvedAt)
	assert.Equal(t, "INT456", result.IntegrationID)
	assert.Equal(t, "TEAM789", result.Team)
	assert.Equal(t, "High CPU Alert", result.Title)
	assert.Equal(t, "https://slack.com/archives/C123", result.Permalinks["slack"])
}

func TestInternalUserConversion(t *testing.T) {
	u := &onCallUserInternal{
		PK:       "USER123",
		Username: "testuser",
		Email:    "test@example.com",
		Name:     "Test User",
		Role:     "admin",
	}

	result := u.toOnCallUser()

	assert.Equal(t, "USER123", result.ID)
	assert.Equal(t, "testuser", result.Username)
	assert.Equal(t, "test@example.com", result.Email)
	assert.Equal(t, "Test User", result.Name)
	assert.Equal(t, "admin", result.Role)
}

func TestInternalShiftConversion(t *testing.T) {
	s := &onCallShiftInternal{
		ID:            "SHIFT1",
		Name:          "Morning Shift",
		Type:          float64(2),
		Schedule:      "SCHED1",
		PriorityLevel: 1,
		ShiftStart:    "2025-01-15T08:00:00Z",
		ShiftEnd:      "2025-01-15T16:00:00Z",
		RotationStart: "2025-01-01T08:00:00Z",
		Until:         "2025-06-01T00:00:00Z",
		Frequency:     "weekly",
		Interval:      1,
		ByDay:         []string{"MO", "TU", "WE", "TH", "FR"},
		WeekStart:     "MO",
		RollingUsers:  []any{[]any{"USER1", "USER2"}},
	}

	result := s.toOnCallShift()

	assert.Equal(t, "SHIFT1", result.ID)
	assert.Equal(t, "Morning Shift", result.Name)
	assert.Equal(t, float64(2), result.Type)
	assert.Equal(t, "SCHED1", result.Schedule)
	assert.Equal(t, 1, result.PriorityLevel)
	assert.Equal(t, "2025-01-15T08:00:00Z", result.ShiftStart)
	assert.Equal(t, "2025-01-15T16:00:00Z", result.ShiftEnd)
	assert.Equal(t, "2025-01-01T08:00:00Z", result.RotationStart)
	assert.Equal(t, "2025-06-01T00:00:00Z", result.Until)
	assert.Equal(t, "weekly", result.Frequency)
	assert.Equal(t, 1, result.Interval)
	assert.Equal(t, []string{"MO", "TU", "WE", "TH", "FR"}, result.ByDay)
	assert.Equal(t, "MO", result.WeekStart)
}

func TestProxyUsernameExactMatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(paginatedResult[onCallUserInternal]{
			Results: []onCallUserInternal{
				{PK: "U1", Username: "ben"},
				{PK: "U2", Username: "benjamin"},
				{PK: "U3", Username: "benny"},
			},
		})
	}))
	defer server.Close()

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
		URL:         server.URL,
		AccessToken: "test-access",
		IDToken:     "test-id",
	})

	result, err := proxyListUsers(ctx, ListOnCallUsersParams{Username: "ben"})
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "U1", result[0].ID)
	assert.Equal(t, "ben", result[0].Username)
}

func TestExtractUserIDs(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  []string
	}{
		{
			name:  "string slice",
			input: []string{"user1", "user2"},
			want:  []string{"user1", "user2"},
		},
		{
			name:  "any slice",
			input: []any{"user1", "user2"},
			want:  []string{"user1", "user2"},
		},
		{
			name:  "nil",
			input: nil,
			want:  nil,
		},
		{
			name:  "empty any slice",
			input: []any{},
			want:  []string{},
		},
		{
			name:  "any slice of user objects",
			input: []any{map[string]any{"username": "jdoe", "pk": "U1A2B3C4D5E6F"}},
			want:  []string{"U1A2B3C4D5E6F"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractUserIDs(tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestUseOncallProxy(t *testing.T) {
	t.Run("with OBO tokens", func(t *testing.T) {
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
			URL:         "https://example.grafana.net",
			AccessToken: "access-token",
			IDToken:     "id-token",
		})
		assert.True(t, useOncallProxy(ctx))
	})

	t.Run("with API key only", func(t *testing.T) {
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
			URL:    "https://example.grafana.net",
			APIKey: "my-api-key",
		})
		assert.False(t, useOncallProxy(ctx))
	})

	t.Run("with no auth", func(t *testing.T) {
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
			URL: "https://example.grafana.net",
		})
		assert.False(t, useOncallProxy(ctx))
	})
}

func TestProxyListAlertGroups(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/api/plugins/grafana-irm-app/resources/alertgroups/")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(paginatedResult[onCallAlertGroupInternal]{
			Results: []onCallAlertGroupInternal{
				{
					PK:          "AG1",
					AlertsCount: 3,
					Status:      float64(0),
					StartedAt:   "2025-01-15T10:00:00Z",
					RenderForWeb: &renderForWeb{
						Title: "Test Alert",
					},
					Permalinks: map[string]string{"web": "https://example.com/ag1"},
				},
			},
		})
	}))
	defer server.Close()

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
		URL:         server.URL,
		AccessToken: "test-access",
		IDToken:     "test-id",
	})

	result, err := proxyListAlertGroups(ctx, ListAlertGroupsParams{})
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "AG1", result[0].ID)
	assert.Equal(t, "new", result[0].State)
	assert.Equal(t, "Test Alert", result[0].Title)
	assert.Equal(t, 3, result[0].AlertsCount)
}

func TestProxyGetAlertGroup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/api/plugins/grafana-irm-app/resources/alertgroups/AG123/")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(onCallAlertGroupInternal{
			PK:          "AG123",
			AlertsCount: 1,
			Status:      float64(1),
			StartedAt:   "2025-02-01T08:00:00Z",
			RenderForWeb: &renderForWeb{
				Title: "Acknowledged Alert",
			},
		})
	}))
	defer server.Close()

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
		URL:         server.URL,
		AccessToken: "test-access",
		IDToken:     "test-id",
	})

	result, err := proxyGetAlertGroup(ctx, "AG123")
	require.NoError(t, err)
	assert.Equal(t, "AG123", result.ID)
	assert.Equal(t, "acknowledged", result.State)
	assert.Equal(t, "Acknowledged Alert", result.Title)
}

func TestProxyListSchedules(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(paginatedResult[onCallScheduleInternal]{
			Results: []onCallScheduleInternal{
				{
					ID:       "SCHED1",
					Name:     "Primary Schedule",
					TimeZone: "UTC",
					Team:     "TEAM1",
					Shifts:   []string{"SHIFT1", "SHIFT2"},
				},
			},
		})
	}))
	defer server.Close()

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
		URL:         server.URL,
		AccessToken: "test-access",
		IDToken:     "test-id",
	})

	result, err := proxyListSchedules(ctx, ListOnCallSchedulesParams{})
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "SCHED1", result[0].ID)
	assert.Equal(t, "Primary Schedule", result[0].Name)
	assert.Equal(t, "UTC", result[0].Timezone)
	assert.Equal(t, "TEAM1", result[0].TeamID)
	assert.Equal(t, []string{"SHIFT1", "SHIFT2"}, result[0].Shifts)
}

func TestProxyUsernameSearchFollowsPages(t *testing.T) {
	page := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page++
		w.Header().Set("Content-Type", "application/json")
		if page == 1 {
			nextURL := "https://oncall-prod.grafana.net/oncall/api/internal/v1/users/?page=2"
			_ = json.NewEncoder(w).Encode(paginatedResult[onCallUserInternal]{
				Results: []onCallUserInternal{{PK: "U1", Username: "bennett"}},
				Next:    &nextURL,
			})
		} else {
			_ = json.NewEncoder(w).Encode(paginatedResult[onCallUserInternal]{
				Results: []onCallUserInternal{{PK: "U2", Username: "ben"}},
			})
		}
	}))
	defer server.Close()

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
		URL:         server.URL,
		AccessToken: "test-access",
		IDToken:     "test-id",
	})

	result, err := proxyListUsers(ctx, ListOnCallUsersParams{Username: "ben"})
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "U2", result[0].ID)
	assert.Equal(t, 2, page)
}

// newThreePageServer serves 3 pages of one item each and counts requests.
func newThreePageServer(t *testing.T, requests *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		page := 1
		if p := r.URL.Query().Get("page"); p != "" {
			_, err := fmt.Sscanf(p, "%d", &page)
			require.NoError(t, err)
		}
		id := fmt.Sprintf("P%d", page)
		resp := map[string]any{
			"results": []map[string]any{{"pk": id, "id": id, "username": id}},
		}
		if page < 3 {
			path := strings.TrimPrefix(r.URL.Path, irmProxyBasePath+"/")
			resp["next"] = fmt.Sprintf("https://oncall.example/oncall/api/internal/v1/%s?page=%d", path, page+1)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func TestProxyListToolsReturnOnePage(t *testing.T) {
	tools := map[string]func(ctx context.Context, page int) ([]string, error){
		"alert groups": func(ctx context.Context, page int) ([]string, error) {
			r, err := proxyListAlertGroups(ctx, ListAlertGroupsParams{Page: page})
			ids := make([]string, 0, len(r))
			for _, x := range r {
				ids = append(ids, x.ID)
			}
			return ids, err
		},
		"schedules": func(ctx context.Context, page int) ([]string, error) {
			r, err := proxyListSchedules(ctx, ListOnCallSchedulesParams{Page: page})
			ids := make([]string, 0, len(r))
			for _, x := range r {
				ids = append(ids, x.ID)
			}
			return ids, err
		},
		"users": func(ctx context.Context, page int) ([]string, error) {
			r, err := proxyListUsers(ctx, ListOnCallUsersParams{Page: page})
			ids := make([]string, 0, len(r))
			for _, x := range r {
				ids = append(ids, x.ID)
			}
			return ids, err
		},
		"teams": func(ctx context.Context, page int) ([]string, error) {
			r, err := proxyListTeams(ctx, ListOnCallTeamsParams{Page: page})
			ids := make([]string, 0, len(r))
			for _, x := range r {
				ids = append(ids, x.ID)
			}
			return ids, err
		},
	}

	for name, list := range tools {
		for _, tc := range []struct {
			page int
			want string
		}{{0, "P1"}, {2, "P2"}} {
			wantRequests := int32(1)
			if name == "alert groups" && tc.page == 2 {
				// Alert groups paginate by cursor, so page 2 follows the next link of page 1.
				wantRequests = 2
			}
			t.Run(fmt.Sprintf("%s page %d", name, tc.page), func(t *testing.T) {
				var requests atomic.Int32
				server := newThreePageServer(t, &requests)
				defer server.Close()

				ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
					URL:         server.URL,
					AccessToken: "test-access",
					IDToken:     "test-id",
				})

				ids, err := list(ctx, tc.page)
				require.NoError(t, err)
				assert.Equal(t, []string{tc.want}, ids)
				assert.Equal(t, wantRequests, requests.Load())
			})
		}
	}
}

// newCursorAlertGroupServer mimics the internal alert groups endpoint, which
// paginates by cursor (AlertGroupCursorPaginator in grafana/oncall): it reads
// only the cursor query parameter, never page, and builds the next link from
// the request URL so the other query parameters carry over. It serves six
// alert groups, two per page, and records every request URL.
func newCursorAlertGroupServer(t *testing.T, urls *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*urls = append(*urls, r.URL.RequestURI())
		first := 1
		if c := r.URL.Query().Get("cursor"); c != "" {
			_, err := fmt.Sscanf(c, "c%d", &first)
			require.NoError(t, err)
		}
		var results []map[string]any
		for i := first; i < first+2; i++ {
			results = append(results, map[string]any{"pk": fmt.Sprintf("AG%d", i), "status": 0})
		}
		resp := map[string]any{"results": results}
		if first+2 <= 6 {
			q := r.URL.Query()
			q.Set("cursor", fmt.Sprintf("c%d", first+2))
			resp["next"] = fmt.Sprintf("https://oncall.example/oncall/api/internal/v1/alertgroups/?%s", q.Encode())
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func TestProxyListAlertGroupsPaginatesByCursor(t *testing.T) {
	for _, tc := range []struct {
		name string
		page int
		want []string
	}{
		{"page omitted", 0, []string{"AG1", "AG2"}},
		{"page 1", 1, []string{"AG1", "AG2"}},
		{"page 2", 2, []string{"AG3", "AG4"}},
		{"page 3", 3, []string{"AG5", "AG6"}},
		{"past the last page", 4, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var urls []string
			server := newCursorAlertGroupServer(t, &urls)
			defer server.Close()

			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
				URL:         server.URL,
				AccessToken: "test-access",
				IDToken:     "test-id",
			})

			result, err := proxyListAlertGroups(ctx, ListAlertGroupsParams{Page: tc.page, State: "new"})
			require.NoError(t, err)
			ids := make([]string, 0, len(result))
			for _, ag := range result {
				ids = append(ids, ag.ID)
			}
			assert.Equal(t, tc.want, ids)
			for _, u := range urls {
				assert.Contains(t, u, "status=0", "the filter must reach every request")
				assert.NotContains(t, u, "page=", "the endpoint ignores a page number, so none is sent")
			}
		})
	}
}

func TestProxyListAlertGroupsFailurePartwayThroughWalk(t *testing.T) {
	// The second page fails, so page 3 cannot be reached: the call must return
	// the error and no groups, not an empty list a client would read as the end.
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) > 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{"pk": "AG1", "status": 0}},
			"next":    "https://oncall.example/oncall/api/internal/v1/alertgroups/?cursor=c2&status=0",
		})
	}))
	defer server.Close()

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{
		URL:         server.URL,
		AccessToken: "test-access",
		IDToken:     "test-id",
	})

	result, err := proxyListAlertGroups(ctx, ListAlertGroupsParams{Page: 3, State: "new"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "503")
	assert.Nil(t, result)
	assert.Equal(t, int32(2), requests.Load(), "the walk stops at the failed page")
}
