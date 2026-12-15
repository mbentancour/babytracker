package models

import (
	"slices"
	"testing"
)

func TestCheckRolePermissions(t *testing.T) {
	good := []map[string]string{
		nil,
		{},
		{"feeding": "none", "sleep": "read", "photo": "write"},
	}
	for _, perms := range good {
		if err := CheckRolePermissions(perms); err != nil {
			t.Errorf("%v refused: %v", perms, err)
		}
	}
	bad := []map[string]string{
		{"feedings": "read"},
		{"Feeding": "read"},
		{"": "read"},
		{"feeding": "admin"},
		{"feeding": ""},
		{"feeding": "Write"},
		{"sleep": "read", "milk_waste": "read"},
	}
	for _, perms := range bad {
		if err := CheckRolePermissions(perms); err == nil {
			t.Errorf("%v accepted", perms)
		}
	}
}

// Features is what a role can be given a level for, and so it has to have
// every feature an entry is gated by: one missing from it could no longer be
// granted to anybody.
func TestFeaturesCoverEveryGatedTable(t *testing.T) {
	for table, feature := range childOwnedTables {
		if !slices.Contains(Features, feature) {
			t.Errorf("%s is gated by %q, which is not in Features", table, feature)
		}
	}
	seen := map[string]bool{}
	for _, feature := range Features {
		if seen[feature] {
			t.Errorf("%q is in Features twice", feature)
		}
		seen[feature] = true
	}
}
