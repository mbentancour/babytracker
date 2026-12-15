package middleware

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

type contextKey string

const UserIDKey contextKey = "user_id"
const UsernameKey contextKey = "username"
const IsAdminKey contextKey = "is_admin"

// TokenScopeKey holds the permissions of the API token a request was made
// with (models.TokenRead, TokenReadWrite or TokenAdmin), and TokenIDKey its
// id. Neither is set for a signed-in session.
const TokenScopeKey contextKey = "token_scope"
const TokenIDKey contextKey = "token_id"

// Auth middleware that supports both JWT Bearer tokens and API tokens.
// API tokens use "Token <token>" format, JWT uses "Bearer <token>".
func Auth(jwtSecret string, db *sqlx.DB) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				pagination.WriteError(w, http.StatusUnauthorized, "missing authorization header")
				return
			}

			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 {
				pagination.WriteError(w, http.StatusUnauthorized, "invalid authorization header")
				return
			}

			switch parts[0] {
			case "Bearer":
				// JWT token auth
				claims, err := BearerClaims(jwtSecret, r)
				if err != nil {
					pagination.WriteError(w, http.StatusUnauthorized, "invalid or expired token")
					return
				}
				// The token says who signed in. What they are now (still
				// there, still signed in, an admin or not) is in the database.
				user, err := SessionUser(db, claims)
				if errors.Is(err, ErrSessionEnded) {
					pagination.WriteError(w, http.StatusUnauthorized, "invalid or expired token")
					return
				}
				if err != nil {
					// Not a 401: clients take that to mean "sign in again".
					slog.Error("session check failed", "error", err)
					pagination.WriteError(w, http.StatusInternalServerError, "could not check the session")
					return
				}
				ctx := context.WithValue(r.Context(), UserIDKey, user.ID)
				ctx = context.WithValue(ctx, UsernameKey, user.Username)
				ctx = context.WithValue(ctx, IsAdminKey, user.IsAdmin)
				next.ServeHTTP(w, r.WithContext(ctx))

			case "Token":
				// API token auth for external integrations
				tokenHash := crypto.HashRefreshToken(parts[1])
				apiToken, err := models.GetAPITokenByHash(db, tokenHash)
				if err != nil {
					pagination.WriteError(w, http.StatusUnauthorized, "invalid API token")
					return
				}
				// Defence-in-depth expiry check — GetAPITokenByHash already
				// filters expired rows, but re-checking here keeps the contract
				// explicit if that query ever changes.
				if apiToken.ExpiresAt != nil && time.Now().After(*apiToken.ExpiresAt) {
					pagination.WriteError(w, http.StatusUnauthorized, "API token expired")
					return
				}

				// What the token may do. Only GET and HEAD count as reads, and
				// only a permission this code knows allows more than reading.
				scope := apiToken.Permissions
				if scope != models.TokenReadWrite && scope != models.TokenAdmin {
					scope = models.TokenRead
				}
				if scope == models.TokenRead && r.Method != http.MethodGet && r.Method != http.MethodHead {
					pagination.WriteError(w, http.StatusForbidden, "API token does not have write permission")
					return
				}

				// Update last used timestamp (fire and forget)
				go models.UpdateAPITokenLastUsed(db, apiToken.ID)

				user, err := models.GetUserByID(db, apiToken.UserID)
				if err != nil {
					pagination.WriteError(w, http.StatusUnauthorized, "token user not found")
					return
				}

				ctx := context.WithValue(r.Context(), UserIDKey, user.ID)
				ctx = context.WithValue(ctx, UsernameKey, user.Username)
				ctx = context.WithValue(ctx, IsAdminKey, user.IsAdmin)
				ctx = context.WithValue(ctx, TokenScopeKey, scope)
				ctx = context.WithValue(ctx, TokenIDKey, apiToken.ID)
				next.ServeHTTP(w, r.WithContext(ctx))

			default:
				pagination.WriteError(w, http.StatusUnauthorized, "invalid authorization scheme, use Bearer or Token")
			}
		})
	}
}

var errNoBearerToken = errors.New("no bearer token")

// BearerClaims returns the claims of the JWT access token in the request's
// "Authorization: Bearer <token>" header, or an error when there is none or
// it is not valid any more. It is the check Auth makes for a signed-in
// browser, on its own for the few endpoints that sit outside Auth because
// they also accept the session cookie (the live-update stream).
func BearerClaims(jwtSecret string, r *http.Request) (*crypto.Claims, error) {
	parts := strings.SplitN(r.Header.Get("Authorization"), " ", 2)
	if len(parts) != 2 || parts[0] != "Bearer" {
		return nil, errNoBearerToken
	}
	return crypto.ValidateAccessToken(jwtSecret, parts[1])
}

// ErrSessionEnded is what SessionUser returns for an access token that has
// not expired but is not good any more.
var ErrSessionEnded = errors.New("session ended")

// SessionUser returns the account an access token was issued to, as it is in
// the database now. A token lives for crypto.AccessTokenExpiry; without this
// look it would keep working for the rest of that time after the account was
// deleted, lost its admin flag or changed its password.
//
// The error is ErrSessionEnded when the account is gone, or when its sessions
// were ended after the token was issued (the session stamp differs). Any
// other error is a database problem, which signs nobody out.
func SessionUser(db *sqlx.DB, claims *crypto.Claims) (*models.User, error) {
	user, err := models.GetUserByID(db, claims.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionEnded
	}
	if err != nil {
		return nil, err
	}
	if claims.Stamp != user.SessionStamp {
		return nil, ErrSessionEnded
	}
	return user, nil
}

// RequireAdminToken keeps API tokens away from the endpoints that administer
// the instance, unless the token was given the admin permission for it. A
// token is handed to an integration to read or log entries; without this it
// could also do whatever else its owner may, such as download a backup or
// create further tokens.
//
// It only looks at the token: a signed-in session passes, and whether the
// caller is an admin at all is for the checks around this one.
func RequireAdminToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, scope, ok := APIToken(r.Context()); ok && scope != models.TokenAdmin {
			pagination.WriteError(w, http.StatusForbidden, "API token does not have admin permission")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// APIToken returns the id and the permissions of the API token a request was
// made with. ok is false for a signed-in session.
func APIToken(ctx context.Context) (id int, scope string, ok bool) {
	scope, ok = ctx.Value(TokenScopeKey).(string)
	id, _ = ctx.Value(TokenIDKey).(int)
	return id, scope, ok
}

func GetUserID(ctx context.Context) int {
	if v, ok := ctx.Value(UserIDKey).(int); ok {
		return v
	}
	return 0
}
