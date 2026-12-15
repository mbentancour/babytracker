package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

type UsersHandler struct {
	db *sqlx.DB
	// auth starts the session that replaces the ones a password change ends.
	auth *AuthHandler
}

func NewUsersHandler(db *sqlx.DB, auth *AuthHandler) *UsersHandler {
	return &UsersHandler{db: db, auth: auth}
}

func (h *UsersHandler) requireAdmin(r *http.Request) bool {
	if isAdmin, ok := r.Context().Value(middleware.IsAdminKey).(bool); ok {
		return isAdmin
	}
	return false
}

// List all users (admin only)
func (h *UsersHandler) List(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}
	users, err := models.ListUsers(h.db)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to list users")
		return
	}

	// Enrich with access info
	type userWithAccess struct {
		models.User
		Access []models.UserAccess `json:"access"`
	}
	var result []userWithAccess
	for _, u := range users {
		access, _ := models.GetUserChildAccess(h.db, u.ID)
		result = append(result, userWithAccess{User: u, Access: access})
	}

	pagination.WriteJSON(w, http.StatusOK, pagination.Response{
		Count:   len(result),
		Results: result,
	})
}

type createUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	IsAdmin  bool   `json:"is_admin"`
}

// Create a new user (admin only)
func (h *UsersHandler) Create(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}

	var req createUserRequest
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

	user, err := models.CreateUser(h.db, req.Username, hash, req.IsAdmin)
	if err != nil {
		pagination.WriteError(w, http.StatusConflict, "username already exists")
		return
	}

	audit(r, "account created", "user_id", user.ID, "username", user.Username, "admin", user.IsAdmin)
	pagination.WriteJSON(w, http.StatusCreated, user)
}

// Delete a user (admin only)
func (h *UsersHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}

	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}

	// Don't allow deleting yourself
	if id == middleware.GetUserID(r.Context()) {
		pagination.WriteError(w, http.StatusBadRequest, "cannot delete your own account")
		return
	}

	user, err := models.DeleteUser(h.db, id)
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "cannot delete this user")
		return
	}
	if user != nil {
		audit(r, "account deleted", "user_id", user.ID, "username", user.Username)
	}
	w.WriteHeader(http.StatusNoContent)
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// ChangeOwnPassword lets any user change their own password.
func (h *UsersHandler) ChangeOwnPassword(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())

	var req changePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := crypto.ValidatePassword(req.NewPassword); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "new "+err.Error())
		return
	}

	user, err := models.GetUserByID(h.db, userID)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "user not found")
		return
	}

	// The current password is a guess like any other, on the same budget as
	// signing in: a session is not a licence to try passwords.
	allowed, forgive := h.auth.passwordAttempt(r, user.Username)
	if !allowed {
		w.Header().Set("Retry-After", "60")
		pagination.WriteError(w, http.StatusTooManyRequests, "too many attempts at the current password")
		return
	}
	valid, err := crypto.VerifyPassword(r.Context(), req.CurrentPassword, user.PasswordHash)
	if passwordBusy(w, err) {
		forgive()
		return
	}
	if err != nil || !valid {
		slog.Warn("password change refused: wrong current password", "username", user.Username, "ip", middleware.ClientIP(r))
		pagination.WriteError(w, http.StatusUnauthorized, "current password is incorrect")
		return
	}
	forgive()

	hash, err := crypto.HashPassword(r.Context(), req.NewPassword)
	if passwordBusy(w, err) {
		return
	}
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}

	// Every session of the account ends with the old password, on every
	// device, this one included.
	user, err = models.SetUserPassword(h.db, userID, hash)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to update password")
		return
	}
	audit(r, "password changed", "user_id", user.ID, "username", user.Username)
	h.passwordChanged(w, r, user, "password changed")
}

// passwordChanged answers a request that changed the caller's own password.
// The change ended the session the request was made with, so the answer
// carries a new one, in the shape of a sign-in. An API token is not a session
// and goes on working: its caller gets the plain status.
func (h *UsersHandler) passwordChanged(w http.ResponseWriter, r *http.Request, user *models.User, status string) {
	if _, _, viaToken := middleware.APIToken(r.Context()); viaToken || h.auth == nil {
		pagination.WriteJSON(w, http.StatusOK, map[string]string{"status": status})
		return
	}
	h.auth.issueTokens(w, r, user)
}

type resetPasswordRequest struct {
	NewPassword string `json:"new_password"`
}

// ResetPassword lets an admin reset any user's password.
func (h *UsersHandler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}

	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}

	var req resetPasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := crypto.ValidatePassword(req.NewPassword); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "new "+err.Error())
		return
	}

	hash, err := crypto.HashPassword(r.Context(), req.NewPassword)
	if passwordBusy(w, err) {
		return
	}
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}

	// Every session of that account ends: whoever had the old password, or a
	// device signed in with it, is out at once.
	user, err := models.SetUserPassword(h.db, id, hash)
	if errors.Is(err, sql.ErrNoRows) {
		pagination.WriteError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to reset password")
		return
	}
	audit(r, "password reset", "user_id", user.ID, "username", user.Username)
	if id == middleware.GetUserID(r.Context()) {
		h.passwordChanged(w, r, user, "password reset")
		return
	}
	pagination.WriteJSON(w, http.StatusOK, map[string]string{"status": "password reset"})
}

type setUIRequest struct {
	UI string `json:"ui"`
}

// uiIDPattern is the shape of a UI id. The server stores the choice but does
// not know which UIs a given frontend build ships, so it checks only the
// shape; the frontend falls back to its default for an id it doesn't have.
var uiIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// decodeUI reads {"ui": "..."} from the body. "" is valid and means "the
// default UI". On a bad request it writes the error and returns false.
func decodeUI(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req setUIRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return "", false
	}
	if req.UI != "" && !uiIDPattern.MatchString(req.UI) {
		pagination.WriteError(w, http.StatusBadRequest, "ui must be empty or a short lowercase id (letters, digits, hyphens)")
		return "", false
	}
	return req.UI, true
}

// SetOwnUI lets the signed-in user choose which UI they get by default.
func (h *UsersHandler) SetOwnUI(w http.ResponseWriter, r *http.Request) {
	ui, ok := decodeUI(w, r)
	if !ok {
		return
	}
	found, err := models.SetUserUI(h.db, middleware.GetUserID(r.Context()), ui)
	if err != nil || !found {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to save ui")
		return
	}
	pagination.WriteJSON(w, http.StatusOK, map[string]string{"ui": ui})
}

// SetUserUI lets an admin choose which UI another user gets by default.
func (h *UsersHandler) SetUserUI(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}
	ui, ok := decodeUI(w, r)
	if !ok {
		return
	}
	found, err := models.SetUserUI(h.db, id, ui)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to save ui")
		return
	}
	if !found {
		pagination.WriteError(w, http.StatusNotFound, "user not found")
		return
	}
	pagination.WriteJSON(w, http.StatusOK, map[string]string{"ui": ui})
}

// SetDefaultUI lets an admin choose the UI for every account that has not
// chosen one of its own, so an installation can move everyone to another UI
// without editing each user. "" goes back to the frontend's built-in default.
func (h *UsersHandler) SetDefaultUI(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}
	ui, ok := decodeUI(w, r)
	if !ok {
		return
	}
	if err := models.SetDefaultUI(h.db, ui); err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to save ui")
		return
	}
	pagination.WriteJSON(w, http.StatusOK, map[string]string{"ui": ui})
}

type grantAccessRequest struct {
	ChildID int `json:"child_id"`
	RoleID  int `json:"role_id"`
}

// Grant a user access to a child with a specific role (admin only)
func (h *UsersHandler) GrantAccess(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}

	userID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	var req grantAccessRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := models.GrantChildAccess(h.db, userID, req.ChildID, req.RoleID); err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to grant access")
		return
	}
	audit(r, "child access granted", "user_id", userID, "child_id", req.ChildID, "role_id", req.RoleID)

	access, _ := models.GetUserChildAccess(h.db, userID)
	pagination.WriteJSON(w, http.StatusOK, access)
}

// Revoke a user's access to a child (admin only)
func (h *UsersHandler) RevokeAccess(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}

	userID, err := strconv.Atoi(chi.URLParam(r, "userId"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	childID, err := strconv.Atoi(chi.URLParam(r, "childId"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid child id")
		return
	}

	revoked, err := models.RevokeChildAccess(h.db, userID, childID)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to revoke access")
		return
	}
	if revoked {
		audit(r, "child access revoked", "user_id", userID, "child_id", childID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// List roles
func (h *UsersHandler) ListRoles(w http.ResponseWriter, r *http.Request) {
	roles, err := models.ListRoles(h.db)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to list roles")
		return
	}

	var result []models.RoleWithPermissions
	for _, role := range roles {
		perms, _ := models.GetRolePermissions(h.db, role.ID)
		result = append(result, models.RoleWithPermissions{Role: role, Permissions: perms})
	}

	pagination.WriteJSON(w, http.StatusOK, pagination.Response{
		Count:   len(result),
		Results: result,
	})
}

type createRoleRequest struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Permissions map[string]string `json:"permissions"`
}

// Create a custom role (admin only)
func (h *UsersHandler) CreateRole(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}

	var req createRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == "" {
		pagination.WriteError(w, http.StatusBadRequest, "name is required")
		return
	}
	if err := models.CheckRolePermissions(req.Permissions); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	role, err := models.CreateRole(h.db, req.Name, req.Description)
	if err != nil {
		pagination.WriteError(w, http.StatusConflict, "role name already exists")
		return
	}

	if len(req.Permissions) > 0 {
		models.SetRolePermissions(h.db, role.ID, req.Permissions)
	}
	audit(r, "role created", "role_id", role.ID, "name", role.Name, "permissions", req.Permissions)

	perms, _ := models.GetRolePermissions(h.db, role.ID)
	pagination.WriteJSON(w, http.StatusCreated, models.RoleWithPermissions{
		Role:        *role,
		Permissions: perms,
	})
}

type updateRolePermissionsRequest struct {
	Permissions map[string]string `json:"permissions"`
}

// Update role permissions (admin only, custom roles only)
func (h *UsersHandler) UpdateRolePermissions(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}

	roleID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid role id")
		return
	}

	var req updateRolePermissionsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	role, err := models.GetRole(h.db, roleID)
	if errors.Is(err, sql.ErrNoRows) {
		pagination.WriteError(w, http.StatusNotFound, "role not found")
		return
	}
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to update permissions")
		return
	}
	stored, err := models.GetRolePermissions(h.db, roleID)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to update permissions")
		return
	}

	// Only what differs from what the role has is looked at: the settings
	// screen sends every permission back, and a role may still hold a feature
	// name that was saved before names were checked.
	changes := make(map[string]string, len(req.Permissions))
	for feature, level := range req.Permissions {
		changes[feature] = level
	}
	for _, perm := range stored {
		if changes[perm.Feature] == perm.AccessLevel {
			delete(changes, perm.Feature)
		}
	}
	if err := models.CheckRolePermissions(changes); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	if len(changes) > 0 {
		if err := models.SetRolePermissions(h.db, roleID, changes); err != nil {
			pagination.WriteError(w, http.StatusInternalServerError, "failed to update permissions")
			return
		}
		audit(r, "role permissions changed", "role_id", roleID, "name", role.Name, "permissions", changes)
	}

	perms, _ := models.GetRolePermissions(h.db, roleID)
	pagination.WriteJSON(w, http.StatusOK, models.RoleWithPermissions{
		Role:        *role,
		Permissions: perms,
	})
}

// Delete a custom role (admin only)
func (h *UsersHandler) DeleteRole(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(r) {
		pagination.WriteError(w, http.StatusForbidden, "admin access required")
		return
	}

	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}
	role, err := models.DeleteRole(h.db, id)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to delete role")
		return
	}
	if role != nil {
		audit(r, "role deleted", "role_id", role.ID, "name", role.Name)
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetCurrentUserAccess returns the current user's access info
func (h *UsersHandler) GetCurrentUserAccess(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())

	var user models.User
	if err := h.db.Get(&user, `SELECT * FROM users WHERE id = $1`, userID); err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to get user")
		return
	}

	access, _ := models.GetUserChildAccess(h.db, userID)

	var oidcLinked bool
	_ = h.db.Get(&oidcLinked, `SELECT EXISTS (SELECT 1 FROM user_identities WHERE user_id = $1)`, userID)

	// What this account gets when its own choice is empty. A failed read is
	// not worth failing the sign-in for: the frontend falls back to its own
	// default.
	defaultUI, _ := models.GetDefaultUI(h.db)

	pagination.WriteJSON(w, http.StatusOK, map[string]any{
		"user":        user,
		"is_admin":    user.IsAdmin,
		"ui":          user.UI,
		"default_ui":  defaultUI,
		"access":      access,
		"oidc_linked": oidcLinked,
	})
}
