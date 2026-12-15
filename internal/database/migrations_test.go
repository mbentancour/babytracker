package database

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
)

// migrationsUpTo returns the migrations numbered up to and including last.
func migrationsUpTo(t *testing.T, all fs.FS, last string) fs.FS {
	t.Helper()
	entries, err := fs.ReadDir(all, ".")
	if err != nil {
		t.Fatal(err)
	}
	subset := fstest.MapFS{}
	for _, entry := range entries {
		number, _, _ := strings.Cut(entry.Name(), "_")
		if number > last {
			continue
		}
		data, err := fs.ReadFile(all, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		subset[entry.Name()] = &fstest.MapFile{Data: data}
	}
	return subset
}

// migratedTo returns a connection to a new database that has the migrations
// up to and including last, and a function that applies the rest.
func migratedTo(t *testing.T, last string) (*pgx.Conn, func() error) {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("set TEST_DATABASE_URL to run migration tests")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })

	name := fmt.Sprintf("babytracker_migration_test_%d_%s", os.Getpid(), last)
	drop := `DROP DATABASE IF EXISTS ` + name + ` WITH (FORCE)`
	if _, err := admin.Exec(ctx, drop); err != nil {
		t.Fatalf("drop leftover test database: %v", err)
	}
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatalf("create test database (the TEST_DATABASE_URL role needs CREATEDB): %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, drop); err != nil {
			t.Logf("drop test database %s: %v", name, err)
		}
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name

	all := os.DirFS("../../cmd/babytracker/migrations")
	if err := RunMigrations(u.String(), migrationsUpTo(t, all, last)); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	return conn, func() error { return RunMigrations(u.String(), all) }
}

// Migration 023 clears entry photos that are not plain file names, keeps the
// others, and has the database refuse such values afterwards.
func TestMigrationClearsPhotoPaths(t *testing.T) {
	conn, finish := migratedTo(t, "022")
	ctx := context.Background()

	var child int
	err := conn.QueryRow(ctx,
		`INSERT INTO children (first_name, last_name, birth_date) VALUES ('A', 'B', '2026-01-01') RETURNING id`).Scan(&child)
	if err != nil {
		t.Fatal(err)
	}
	// The columns a row of each table cannot do without, and values for them.
	tables := map[string][2]string{
		"bmi":                {"date, bmi", "CURRENT_DATE, 15"},
		"changes":            {"time", "NOW()"},
		"feedings":           {"start_time, end_time", "NOW(), NOW()"},
		"head_circumference": {"date, head_circumference", "CURRENT_DATE, 40"},
		"height":             {"date, height", "CURRENT_DATE, 60"},
		"medications":        {"time, name", "NOW(), 'x'"},
		"milestones":         {"date, title", "CURRENT_DATE, 'x'"},
		"notes":              {"time, note", "NOW(), 'x'"},
		"pumping":            {"start_time, end_time", "NOW(), NOW()"},
		"sleep":              {"start_time, end_time", "NOW(), NOW()"},
		"temperature":        {"time, temperature", "NOW(), 37"},
		"tummy_times":        {"start_time, end_time", "NOW(), NOW()"},
		"weight":             {"date, weight", "CURRENT_DATE, 4"},
	}
	kept := []string{"feedings-1.jpg", "feedings-1-0123456789abcdef.png", "IMG 0001 (2).jpg", "a..b.jpg", ""}
	cleared := []string{"../.jwt_secret", "../backups/b.tar.gz", "/etc/passwd", "sub/x.jpg", `..\x.jpg`, ".hidden.jpg", ".."}
	put := func(table string, photo any) error {
		_, err := conn.Exec(ctx, fmt.Sprintf(`INSERT INTO %s (child_id, photo, %s) VALUES ($1, $2, %s)`,
			table, tables[table][0], tables[table][1]), child, photo)
		return err
	}
	for table := range tables {
		for _, photo := range append(append([]string{}, kept...), cleared...) {
			if err := put(table, photo); err != nil {
				t.Fatalf("%s: %v", table, err)
			}
		}
		if err := put(table, nil); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
	}

	if err := finish(); err != nil {
		t.Fatalf("migrating a database that holds photo paths: %v", err)
	}

	for table := range tables {
		rows, err := conn.Query(ctx, fmt.Sprintf(`SELECT COALESCE(photo, '<null>') FROM %s WHERE photo IS DISTINCT FROM '' ORDER BY id`, table))
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		want := append(append([]string{}, kept[:len(kept)-1]...), "<null>")
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: photos after the migration are %q, want %q", table, got, want)
		}
		var total int
		if err := conn.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %s`, table)).Scan(&total); err != nil {
			t.Fatal(err)
		}
		if total != len(kept)+len(cleared)+1 {
			t.Errorf("%s: %d rows after the migration, want %d", table, total, len(kept)+len(cleared)+1)
		}

		for _, photo := range cleared {
			if err := put(table, photo); err == nil {
				t.Errorf("%s: the database still accepts %q as a photo", table, photo)
			}
		}
		for _, photo := range kept {
			if err := put(table, photo); err != nil {
				t.Errorf("%s: the database refuses %q as a photo: %v", table, photo, err)
			}
		}
	}
}

// Migration 024 leaves the API token permissions it knows alone, turns every
// other value into read, and has the database refuse such values afterwards.
func TestMigrationNormalisesTokenPermissions(t *testing.T) {
	conn, finish := migratedTo(t, "023")
	ctx := context.Background()

	var user int
	err := conn.QueryRow(ctx,
		`INSERT INTO users (username, password_hash) VALUES ('admin', 'x') RETURNING id`).Scan(&user)
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, permissions any) error {
		_, err := conn.Exec(ctx,
			`INSERT INTO api_tokens (user_id, name, token_hash, permissions) VALUES ($1, $2, $2, $3)`, user, name, permissions)
		return err
	}
	before := map[string]any{
		"read": "read", "read_write": "read_write", "admin": "admin",
		"capitalised": "Read", "readonly": "readonly", "none": "none", "write": "write", "empty": "", "null": nil,
	}
	for name, permissions := range before {
		if err := put(name, permissions); err != nil {
			t.Fatal(err)
		}
	}

	if err := finish(); err != nil {
		t.Fatalf("migrating a database that holds unknown token permissions: %v", err)
	}

	rows, err := conn.Query(ctx, `SELECT name || '=' || permissions FROM api_tokens ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"admin=admin", "capitalised=read", "empty=read", "none=read", "null=read",
		"read=read", "read_write=read_write", "readonly=read", "write=read",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("token permissions after the migration are %q, want %q", got, want)
	}
	for _, permissions := range []any{"Read", "write", "", nil} {
		if err := put(fmt.Sprintf("late-%v", permissions), permissions); err == nil {
			t.Errorf("the database still accepts %v as token permissions", permissions)
		}
	}
	if err := put("late-admin", "admin"); err != nil {
		t.Errorf("the database refuses admin as token permissions: %v", err)
	}
}
