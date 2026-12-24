package admin

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAccountStickySessionsUpdateFlag(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := newStubAdminService()
	h := &AccountHandler{adminService: svc}
	router := gin.New()
	router.PUT("/accounts/:id", h.Update)
	router.POST("/accounts/bulk-update", h.BulkUpdate)
	enabled, disabled := true, false
	for _, tc := range []struct {
		body string
		want *bool
	}{
		{`{"priority":50,"load_factor":1}`, nil},
		{`{"priority":50,"clear_sticky_sessions":false}`, &disabled},
		{`{"priority":50,"clear_sticky_sessions":true}`, &enabled},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/accounts/7", strings.NewReader(tc.body)))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, tc.want, svc.lastUpdateAccountInput.ClearStickySessions)
		require.Equal(t, 50, *svc.lastUpdateAccountInput.Priority)
		require.False(t, gjson.Get(w.Body.String(), "data.clear_sticky_sessions").Exists())
	}

	for _, body := range []string{
		`{"account_ids":[7,8],"priority":50,"clear_sticky_sessions":true}`,
		`{"account_ids":[7,8],"clear_sticky_sessions":true}`,
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/accounts/bulk-update", strings.NewReader(body)))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.True(t, *svc.lastBulkUpdateAccountInput.ClearStickySessions)
	}
}

func TestAccountClearStickySessionsEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := newStubAdminService()
	h := &AccountHandler{adminService: svc}
	router := gin.New()
	const path = "/api/v1/admin/accounts/:id/sticky-sessions"
	router.DELETE(path, h.ClearStickySessions)
	for _, tc := range []struct {
		id     string
		err    error
		status int
	}{
		{"invalid", nil, http.StatusBadRequest},
		{"0", nil, http.StatusBadRequest},
		{"7", nil, http.StatusOK},
		{"8", service.ErrAccountNotFound, http.StatusNotFound},
		{"9", errors.New("redis unavailable"), http.StatusInternalServerError},
	} {
		svc.clearStickyErr = tc.err
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, strings.Replace(path, ":id", tc.id, 1), nil))
		require.Equal(t, tc.status, w.Code, w.Body.String())
		if tc.status == http.StatusOK {
			require.Equal(t, int64(7), svc.clearStickyAccountID)
			require.JSONEq(t, `{"account_id":7,"invalidated_at_us":1780000000123456}`, gjson.Get(w.Body.String(), "data").Raw)
		}
	}
	policy := adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.status"}, AllGroups: true}}}
	require.True(t, adminaccess.RouteAllowed(policy, http.MethodDelete, path))
	policy.Rules[0].Permissions = []string{"accounts.read"}
	require.False(t, adminaccess.RouteAllowed(policy, http.MethodDelete, path))
}
