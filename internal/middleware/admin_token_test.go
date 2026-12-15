package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mbentancour/babytracker/internal/models"
)

func TestRequireAdminToken(t *testing.T) {
	cases := []struct {
		name  string
		scope any // nil: a signed-in session, which carries no token scope
		want  int
	}{
		{"session", nil, http.StatusOK},
		{"admin token", models.TokenAdmin, http.StatusOK},
		{"read-write token", models.TokenReadWrite, http.StatusForbidden},
		{"read token", models.TokenRead, http.StatusForbidden},
		{"unknown permission", "Admin", http.StatusForbidden},
		{"empty permission", "", http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			next := &okHandler{}
			req := httptest.NewRequest(http.MethodGet, "/api/users/", nil)
			if c.scope != nil {
				req = req.WithContext(context.WithValue(req.Context(), TokenScopeKey, c.scope))
			}
			rec := httptest.NewRecorder()
			RequireAdminToken(next).ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Errorf("status = %d, want %d", rec.Code, c.want)
			}
			if next.called != (c.want == http.StatusOK) {
				t.Errorf("handler called = %v", next.called)
			}
		})
	}
}
