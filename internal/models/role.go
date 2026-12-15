package models

import (
	"fmt"
	"slices"
	"time"

	"github.com/jmoiron/sqlx"
)

type Role struct {
	ID          int       `db:"id" json:"id"`
	Name        string    `db:"name" json:"name"`
	Description string    `db:"description" json:"description"`
	IsSystem    bool      `db:"is_system" json:"is_system"`
	CreatedAt   time.Time `db:"created_at" json:"-"`
}

type RolePermission struct {
	ID          int    `db:"id" json:"id"`
	RoleID      int    `db:"role_id" json:"role_id"`
	Feature     string `db:"feature" json:"feature"`
	AccessLevel string `db:"access_level" json:"access_level"`
}

type UserChild struct {
	ID        int       `db:"id" json:"id"`
	UserID    int       `db:"user_id" json:"user_id"`
	ChildID   int       `db:"child_id" json:"child_id"`
	RoleID    int       `db:"role_id" json:"role_id"`
	CreatedAt time.Time `db:"created_at" json:"-"`
}

// RoleWithPermissions is returned by the API for display
type RoleWithPermissions struct {
	Role
	Permissions []RolePermission `json:"permissions"`
}

// UserAccess describes what a user can access
type UserAccess struct {
	ChildID     int              `json:"child_id"`
	ChildName   string           `json:"child_name"`
	RoleID      int              `json:"role_id"`
	RoleName    string           `json:"role_name"`
	Permissions []RolePermission `json:"permissions"`
}

func ListRoles(db *sqlx.DB) ([]Role, error) {
	var roles []Role
	err := db.Select(&roles, `SELECT * FROM roles ORDER BY is_system DESC, name`)
	if err != nil {
		return nil, err
	}
	if roles == nil {
		roles = []Role{}
	}
	return roles, nil
}

func GetRole(db *sqlx.DB, id int) (*Role, error) {
	var role Role
	err := db.Get(&role, `SELECT * FROM roles WHERE id = $1`, id)
	return &role, err
}

func CreateRole(db *sqlx.DB, name, description string) (*Role, error) {
	var role Role
	err := db.QueryRowx(
		`INSERT INTO roles (name, description) VALUES ($1, $2) RETURNING *`,
		name, description,
	).StructScan(&role)
	return &role, err
}

// DeleteRole removes a custom role and returns it, or nil when id is not a
// custom role.
func DeleteRole(db *sqlx.DB, id int) (*Role, error) {
	// Don't allow deleting system roles
	var role Role
	return removed(&role, db.Get(&role, `DELETE FROM roles WHERE id = $1 AND is_system = FALSE RETURNING *`, id))
}

func GetRolePermissions(db *sqlx.DB, roleID int) ([]RolePermission, error) {
	var perms []RolePermission
	err := db.Select(&perms, `SELECT * FROM role_permissions WHERE role_id = $1 ORDER BY feature`, roleID)
	if err != nil {
		return nil, err
	}
	if perms == nil {
		perms = []RolePermission{}
	}
	return perms, nil
}

func SetRolePermission(db *sqlx.DB, roleID int, feature, accessLevel string) error {
	_, err := db.Exec(
		`INSERT INTO role_permissions (role_id, feature, access_level)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (role_id, feature) DO UPDATE SET access_level = $3`,
		roleID, feature, accessLevel,
	)
	return err
}

// Features are the names a role's permissions are keyed by.
var Features = []string{
	"feeding", "sleep", "diaper", "tummy", "temp", "weight", "height",
	"headcirc", "pumping", "bmi", "medication", "milestone", "note", "photo",
}

// CheckRolePermissions reports an entry of a feature → access level map that
// is not a permission a role can have.
func CheckRolePermissions(perms map[string]string) error {
	for feature, level := range perms {
		if !slices.Contains(Features, feature) {
			return fmt.Errorf("unknown feature %q", feature)
		}
		if level != "none" && level != "read" && level != "write" {
			return fmt.Errorf("access level for %s must be none, read or write", feature)
		}
	}
	return nil
}

func SetRolePermissions(db *sqlx.DB, roleID int, perms map[string]string) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for feature, level := range perms {
		_, err = tx.Exec(
			`INSERT INTO role_permissions (role_id, feature, access_level)
			 VALUES ($1, $2, $3)
			 ON CONFLICT (role_id, feature) DO UPDATE SET access_level = $3`,
			roleID, feature, level,
		)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// User-child access

func GetUserChildAccess(db *sqlx.DB, userID int) ([]UserAccess, error) {
	var results []UserAccess
	rows, err := db.Queryx(`
		SELECT uc.child_id, c.first_name AS child_name, uc.role_id, r.name AS role_name
		FROM user_children uc
		JOIN children c ON c.id = uc.child_id
		JOIN roles r ON r.id = uc.role_id
		WHERE uc.user_id = $1
		ORDER BY c.first_name
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var ua UserAccess
		if err := rows.Scan(&ua.ChildID, &ua.ChildName, &ua.RoleID, &ua.RoleName); err != nil {
			continue
		}
		ua.Permissions, _ = GetRolePermissions(db, ua.RoleID)
		results = append(results, ua)
	}
	if results == nil {
		results = []UserAccess{}
	}
	return results, nil
}

func GrantChildAccess(db *sqlx.DB, userID, childID, roleID int) error {
	_, err := db.Exec(
		`INSERT INTO user_children (user_id, child_id, role_id)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (user_id, child_id) DO UPDATE SET role_id = $3`,
		userID, childID, roleID,
	)
	return err
}

// RevokeChildAccess takes a user's access to a child away, and reports
// whether the user had any.
func RevokeChildAccess(db *sqlx.DB, userID, childID int) (bool, error) {
	res, err := db.Exec(
		`DELETE FROM user_children WHERE user_id = $1 AND child_id = $2`,
		userID, childID,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CheckAccess returns the access level for a user+child+feature combination.
// Admin users always get "write". Returns "none" if no access.
func CheckAccess(db *sqlx.DB, userID int, childID int, feature string) string {
	// Check if admin
	var isAdmin bool
	db.Get(&isAdmin, `SELECT is_admin FROM users WHERE id = $1`, userID)
	if isAdmin {
		return "write"
	}

	var level string
	err := db.Get(&level, `
		SELECT rp.access_level
		FROM user_children uc
		JOIN role_permissions rp ON rp.role_id = uc.role_id
		WHERE uc.user_id = $1 AND uc.child_id = $2 AND rp.feature = $3
	`, userID, childID, feature)
	if err != nil {
		return "none"
	}
	return level
}

// GetAccessibleChildIDs returns which child IDs a user can access.
// Admins get all children.
func GetAccessibleChildIDs(db *sqlx.DB, userID int) ([]int, error) {
	var isAdmin bool
	db.Get(&isAdmin, `SELECT is_admin FROM users WHERE id = $1`, userID)
	if isAdmin {
		var ids []int
		err := db.Select(&ids, `SELECT id FROM children ORDER BY id`)
		return ids, err
	}

	var ids []int
	err := db.Select(&ids, `SELECT child_id FROM user_children WHERE user_id = $1`, userID)
	return ids, err
}

// GetReadableChildIDs returns the children for which a user may read one
// feature (see TableFeature): the scope of a listing of that feature's
// entries. Admins get all children.
//
// GetAccessibleChildIDs is not that scope. It says which children a user has
// been given any role for, and a role need not include every feature.
func GetReadableChildIDs(db *sqlx.DB, userID int, feature string) ([]int, error) {
	var isAdmin bool
	db.Get(&isAdmin, `SELECT is_admin FROM users WHERE id = $1`, userID)
	if isAdmin {
		var ids []int
		err := db.Select(&ids, `SELECT id FROM children ORDER BY id`)
		return ids, err
	}

	var ids []int
	err := db.Select(&ids, `
		SELECT uc.child_id
		FROM user_children uc
		JOIN role_permissions rp ON rp.role_id = uc.role_id
		WHERE uc.user_id = $1 AND rp.feature = $2 AND rp.access_level IN ('read', 'write')
		ORDER BY uc.child_id`, userID, feature)
	return ids, err
}

// GetChildViewerIDs returns the users who can see at least one of these
// children: the other way round from GetAccessibleChildIDs. Admins see every
// child, so they are always among them.
func GetChildViewerIDs(db *sqlx.DB, childIDs []int) ([]int, error) {
	ids := []int{}
	if len(childIDs) == 0 {
		return ids, nil
	}
	query, args, err := sqlx.In(`
		SELECT id FROM users WHERE is_admin
		UNION
		SELECT user_id FROM user_children WHERE child_id IN (?)`, childIDs)
	if err != nil {
		return nil, err
	}
	err = db.Select(&ids, db.Rebind(query), args...)
	return ids, err
}

func ListUsers(db *sqlx.DB) ([]User, error) {
	var users []User
	err := db.Select(&users, `SELECT * FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	if users == nil {
		users = []User{}
	}
	return users, nil
}
