//go:build unit

package tools

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A user whose lookup fails is still on call, so the result names them
// instead of reporting fewer people on call.
func TestGetCurrentOnCallUsersReportsFailedLookups(t *testing.T) {
	forbidden := func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"forbidden"}`, http.StatusForbidden)
	}
	check := func(t *testing.T, res *CurrentOnCallUsers) {
		t.Helper()
		require.Len(t, res.Users, 1)
		assert.Equal(t, "alice", res.Users[0].Username)
		assert.Equal(t, []string{"U2"}, res.UnresolvedUserIDs)
	}

	t.Run("public API", func(t *testing.T) {
		ctx, mux := newOnCallPublicRoutingServer(t)
		mux.HandleFunc("GET /api/v1/schedules/S1/", func(w http.ResponseWriter, r *http.Request) {
			serveOnCallJSON(t, w, map[string]any{"id": "S1", "name": "Primary", "on_call_now": []string{"U1", "U2"}})
		})
		mux.HandleFunc("GET /api/v1/users/U1/", func(w http.ResponseWriter, r *http.Request) {
			serveOnCallJSON(t, w, map[string]any{"id": "U1", "username": "alice"})
		})
		mux.HandleFunc("GET /api/v1/users/U2/", forbidden)

		res, err := getCurrentOnCallUsers(ctx, GetCurrentOnCallUsersParams{ScheduleID: "S1"})
		require.NoError(t, err)
		check(t, res)
	})

	t.Run("plugin proxy", func(t *testing.T) {
		ctx, handle := newOnCallProxyRoutingServer(t)
		handle("GET schedules/S1/", func(w http.ResponseWriter, r *http.Request) {
			serveOnCallJSON(t, w, map[string]any{"id": "S1", "name": "Primary", "on_call_now": []any{
				map[string]any{"pk": "U1", "username": "alice"},
				map[string]any{"pk": "U2", "username": "bob"},
			}})
		})
		handle("GET users/U1/", func(w http.ResponseWriter, r *http.Request) {
			serveOnCallJSON(t, w, map[string]any{"pk": "U1", "username": "alice"})
		})
		handle("GET users/U2/", forbidden)

		res, err := getCurrentOnCallUsers(ctx, GetCurrentOnCallUsersParams{ScheduleID: "S1"})
		require.NoError(t, err)
		check(t, res)
	})
}
