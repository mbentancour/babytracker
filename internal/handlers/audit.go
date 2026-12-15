package handlers

import (
	"log/slog"
	"net/http"

	"github.com/mbentancour/babytracker/internal/middleware"
)

// audit writes a line to the server log for something worth knowing about
// afterwards: who signed in, and what changed about who can do what. It
// names accounts and never carries a password or a token.
func audit(r *http.Request, action string, attrs ...any) {
	fields := []any{"action", action, "ip", middleware.ClientIP(r)}
	if id := middleware.GetUserID(r.Context()); id != 0 {
		fields = append(fields, "by_user_id", id)
	}
	if tokenID, _, ok := middleware.APIToken(r.Context()); ok {
		fields = append(fields, "by_api_token_id", tokenID)
	}
	slog.Info("audit", append(fields, attrs...)...)
}
