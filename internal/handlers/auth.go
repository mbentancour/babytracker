package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/firstrun"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

type AuthHandler struct {
	db  *sqlx.DB
	cfg *config.Config

	// Keyed by credential rather than by IP. The route-level RateLimit
	// middleware still caps total volume, but under HA ingress its key is the
	// Supervisor's address for the whole household — so on its own it let one
	// device's burst lock everyone else out. These do the real work:
	// loginLimiter follows the account being guessed at from one client
	// address, accountLimiter the same account from all of them, and
	// refreshLimiter the session being renewed.
	loginLimiter   *middleware.Limiter
	accountLimiter *middleware.Limiter
	refreshLimiter *middleware.Limiter

	// Whether this process is an HA add-on. Held as a field rather than read
	// from middleware at each call so tests can exercise both deployments.
	inIngress bool
}

func NewAuthHandler(db *sqlx.DB, cfg *config.Config) *AuthHandler {
	return &AuthHandler{
		db:             db,
		cfg:            cfg,
		loginLimiter:   middleware.NewLimiter(10, time.Minute),
		accountLimiter: middleware.NewLimiter(50, time.Minute),
		refreshLimiter: middleware.NewLimiter(30, time.Minute),
		inIngress:      middleware.InIngress(),
	}
}

type registerRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type authResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	// Only populated under HA ingress — see issueTokens.
	RefreshToken string `json:"refresh_token,omitempty"`
}

// refreshRequest carries the refresh token for clients that can't rely on the
// cookie. Empty everywhere except the HA add-on.
type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// sessionToken finds the refresh token for this request: the cookie normally,
// the request body inside HA ingress where the cookie frequently isn't there.
//
// The body is only consulted under ingress. Elsewhere the cookie works and is
// HttpOnly, and accepting a body token would hand script on the page a way to
// present a credential it is otherwise unable to read.
func (h *AuthHandler) sessionToken(r *http.Request) string {
	cookieToken := ""
	if cookie, err := r.Cookie("refresh_token"); err == nil {
		cookieToken = cookie.Value
	}
	if !h.inIngress {
		return cookieToken
	}

	// Under ingress the client's own copy wins. The browser can drop a
	// Set-Cookie inside the iframe and then go on presenting the stale cookie
	// it kept — whose row was rotated away seconds after the refresh it missed.
	// Preferring the cookie there would reject the one token that is still good.
	var body refreshRequest
	// A missing or unparseable body just means "no token here".
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.RefreshToken != "" {
		return body.RefreshToken
	}
	return cookieToken
}

// passwordLoginDisabled reports whether OIDC_DISABLE_PASSWORD_LOGIN is in
// effect. It only counts while OIDC sign-in is actually available, so a broken
// OIDC configuration falls back to passwords instead of locking everyone out.
func (h *AuthHandler) passwordLoginDisabled() bool {
	return h.cfg.OIDC.DisablePasswordLogin && oidcAvailable(h.cfg, h.inIngress)
}

func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	if h.passwordLoginDisabled() {
		pagination.WriteError(w, http.StatusForbidden, "password sign-in is disabled")
		return
	}

	// Only allow registration while the instance waits for its first account
	pending, err := firstrun.Pending(h.db, h.cfg.DataDir)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "database error")
		return
	}
	if !pending {
		pagination.WriteError(w, http.StatusForbidden, "registration is disabled after initial setup")
		return
	}

	var req registerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if len(req.Username) < 3 {
		pagination.WriteError(w, http.StatusBadRequest, "username must be at least 3 characters")
		return
	}
	if err := crypto.ValidatePassword(req.Password); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	hash, err := crypto.HashPassword(r.Context(), req.Password)
	if passwordBusy(w, err) {
		return
	}
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}

	user, err := models.CreateFirstUser(h.db, req.Username, hash) // First user is always admin
	if errors.Is(err, models.ErrUsersExist) {
		pagination.WriteError(w, http.StatusForbidden, "registration is disabled after initial setup")
		return
	}
	if err != nil {
		slog.Error("failed to create the first account", "error", err)
		pagination.WriteError(w, http.StatusInternalServerError, "failed to create account")
		return
	}
	firstrun.MarkDone(h.cfg.DataDir)

	audit(r, "first account created", "user_id", user.ID, "username", user.Username)
	h.issueTokens(w, r, user)
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	if h.passwordLoginDisabled() {
		pagination.WriteError(w, http.StatusForbidden, "password sign-in is disabled")
		return
	}

	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Throttle per account, not per source address alone. Guessing at an
	// account burns that account's budget (see passwordAttempt for whose
	// share of it), and a household behind one ingress proxy no longer shares
	// a single allowance — which used to mean that after a mass sign-out, four
	// people reaching for their phones could lock each other out of signing
	// back in.
	allowed, forgive := h.passwordAttempt(r, req.Username)
	if !allowed {
		w.Header().Set("Retry-After", "60")
		pagination.WriteError(w, http.StatusTooManyRequests, "too many sign-in attempts for this account")
		return
	}

	user, err := models.GetUserByUsername(h.db, req.Username)
	if err != nil {
		// Burn the same argon2 work as the real check below — returning
		// early would let an attacker enumerate usernames by timing.
		if passwordBusy(w, crypto.FakeVerify(r.Context(), req.Password)) {
			forgive()
			return
		}
		// Without the name: what gets typed into the wrong field is
		// sometimes a password.
		slog.Warn("sign-in failed: no such account", "ip", middleware.ClientIP(r))
		pagination.WriteError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	valid, err := crypto.VerifyPassword(r.Context(), req.Password, user.PasswordHash)
	if passwordBusy(w, err) {
		forgive()
		return
	}
	if err != nil || !valid {
		slog.Warn("sign-in failed: wrong password", "username", user.Username, "ip", middleware.ClientIP(r))
		pagination.WriteError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	forgive()
	audit(r, "signed in", "user_id", user.ID, "username", user.Username)
	h.issueTokens(w, r, user)
}

// passwordAttempt opens an attempt at an account's password. It reports
// whether one is allowed right now, and returns what takes the attempt back
// off the books once the password turned out to be right (or could not be
// checked), so that only failures count.
//
// Failures count against the account at the address they come from: ten a
// minute, after which that client waits while the account's owner, somewhere
// else, still signs in. A higher ceiling across all addresses bounds guessing
// that is spread over many of them. Where every client arrives from the same
// address (HA ingress, or a reverse proxy TRUSTED_PROXIES does not list) the
// first limit is simply the account's.
func (h *AuthHandler) passwordAttempt(r *http.Request, username string) (allowed bool, forgive func()) {
	if h == nil {
		return true, func() {}
	}
	// Hashed, so that what is kept per attempt has one size whatever was sent.
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(username))))
	account := hex.EncodeToString(sum[:16])
	client := account + " " + middleware.ClientKey(r)

	if !h.loginLimiter.Allow(client) {
		slog.Warn("password attempts throttled for one client", "username", shortened(username), "ip", middleware.ClientIP(r))
		return false, nil
	}
	if !h.accountLimiter.Allow(account) {
		h.loginLimiter.Forgive(client)
		slog.Warn("password attempts throttled for the account", "username", shortened(username), "ip", middleware.ClientIP(r))
		return false, nil
	}
	return true, func() {
		h.loginLimiter.Forgive(client)
		h.accountLimiter.Forgive(account)
	}
}

// shortened keeps a client-supplied value to a length worth logging.
func shortened(s string) string {
	const max = 64
	if len(s) <= max {
		return s
	}
	return strings.ToValidUTF8(s[:max], "") + "…"
}

// passwordBusy answers for a password that could not be hashed because too
// many are being hashed already, and reports whether that was the case.
func passwordBusy(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, crypto.ErrBusy) {
		return false
	}
	w.Header().Set("Retry-After", "5")
	pagination.WriteError(w, http.StatusServiceUnavailable, "the server is busy, try again in a moment")
	return true
}

// refreshGracePeriod keeps a just-rotated refresh token valid for a short
// window so concurrent refresh calls from the same user (multi-tab, a
// background poll firing during idle-wake, SSE reconnect, HA restart race)
// don't race to failure and get kicked to the login screen. Empirically,
// 10s is comfortably longer than any realistic in-flight window.
const refreshGracePeriod = 10 * time.Second

func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	presented := h.sessionToken(r)
	if presented == "" {
		pagination.WriteError(w, http.StatusUnauthorized, "no refresh token")
		return
	}

	tokenHash := crypto.HashRefreshToken(presented)

	rt, err := models.GetRefreshTokenByHash(h.db, tokenHash)
	if err != nil {
		pagination.WriteError(w, http.StatusUnauthorized, "invalid refresh token")
		return
	}

	// Keyed by user, and therefore after the lookup — every success rotates the
	// token, so keying by the token itself would hand each attempt a brand new
	// bucket and cap nothing. Keying by user gives each family member their own
	// allowance instead of the single Supervisor-address bucket they used to
	// share. Nothing is lost by limiting after the lookup: refresh tokens are
	// 32 random bytes, so this is not a guessing surface, and the coarse
	// route-level ceiling still bounds total volume.
	if !h.refreshLimiter.Allow(fmt.Sprintf("user:%d", rt.UserID)) {
		w.Header().Set("Retry-After", "60")
		pagination.WriteError(w, http.StatusTooManyRequests, "too many refresh attempts")
		return
	}

	// Rotate, but keep the old token redeemable for `refreshGracePeriod`
	// before deleting it. Idempotent: if another call already deleted it in
	// the meantime, the DELETE is a no-op.
	go func(hash string) {
		time.Sleep(refreshGracePeriod)
		_ = models.DeleteRefreshToken(h.db, hash)
	}(tokenHash)

	user, err := models.GetUserByID(h.db, rt.UserID)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "user not found")
		return
	}

	h.issueTokens(w, r, user)
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	// Also reads the body under ingress: without a cookie the server would
	// otherwise have no idea which session to revoke, and signing out would
	// leave a working 30-day token behind.
	if presented := h.sessionToken(r); presented != "" {
		_ = models.DeleteRefreshToken(h.db, crypto.HashRefreshToken(presented))
	}

	http.SetCookie(w, h.refreshCookie(r, "", -1))
	w.WriteHeader(http.StatusNoContent)
}

func (h *AuthHandler) Status(w http.ResponseWriter, r *http.Request) {
	pending, err := firstrun.Pending(h.db, h.cfg.DataDir)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "database error")
		return
	}
	pagination.WriteJSON(w, http.StatusOK, map[string]any{
		"setup_required": pending,
	})
}

// startSession stores a new refresh token for the user and sets it as the
// refresh_token cookie. Shared by every way of signing in, so a session that
// began at an OIDC provider is indistinguishable from a password one.
func (h *AuthHandler) startSession(w http.ResponseWriter, r *http.Request, user *models.User) (string, error) {
	refreshToken, err := crypto.GenerateRefreshToken()
	if err != nil {
		return "", fmt.Errorf("failed to generate refresh token")
	}

	tokenHash := crypto.HashRefreshToken(refreshToken)
	expiresAt := time.Now().Add(crypto.RefreshTokenExpiry)
	if err := models.CreateRefreshToken(h.db, user.ID, tokenHash, expiresAt); err != nil {
		return "", fmt.Errorf("failed to store refresh token")
	}

	http.SetCookie(w, h.refreshCookie(r, refreshToken, int(crypto.RefreshTokenExpiry.Seconds())))
	return refreshToken, nil
}

func (h *AuthHandler) issueTokens(w http.ResponseWriter, r *http.Request, user *models.User) {
	accessToken, err := crypto.GenerateAccessToken(h.cfg.JWTSecret, user.ID, user.Username, user.IsAdmin, user.SessionStamp)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}

	refreshToken, err := h.startSession(w, r, user)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := authResponse{
		AccessToken: accessToken,
		TokenType:   "Bearer",
		ExpiresIn:   int(crypto.AccessTokenExpiry.Seconds()),
	}

	// Inside the HA ingress iframe the browser regularly drops this cookie, so
	// the refresh token also goes back in the body for the client to store
	// alongside the access token it already keeps there.
	//
	// This is a deliberate trade. It widens what script on the page could
	// exfiltrate from one hour of access to a 30-day session — but only in the
	// deployment where the alternative is the cookie silently vanishing and
	// everyone being signed out roughly hourly. Everywhere else the cookie
	// works, the field stays empty, and the token remains HttpOnly.
	if h.inIngress {
		resp.RefreshToken = refreshToken
	}

	pagination.WriteJSON(w, http.StatusOK, resp)
}

// refreshCookie builds the refresh token cookie with Secure set only over HTTPS.
func (h *AuthHandler) refreshCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	return &http.Cookie{
		Name:     "refresh_token",
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
}
