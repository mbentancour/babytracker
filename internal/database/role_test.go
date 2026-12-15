package database

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
)

var roleTestDBs atomic.Int32

// superuserTestDB creates an empty database through TEST_DATABASE_URL and
// returns a URL for it. The tests need that URL to be a superuser, as it is
// with the PostgreSQL container CI and the documented setup use; they skip
// otherwise. The database and its runtime role are dropped afterwards.
func superuserTestDB(t *testing.T) string {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("set TEST_DATABASE_URL to run database role tests")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	var superuser bool
	if err := admin.QueryRow(ctx, `SELECT rolsuper FROM pg_roles WHERE rolname = current_user`).Scan(&superuser); err != nil {
		t.Fatal(err)
	}
	if !superuser {
		t.Skip("database role tests need TEST_DATABASE_URL to sign in as a superuser")
	}

	name := fmt.Sprintf("babytracker_role_test_%d_%d", os.Getpid(), roleTestDBs.Add(1))
	role := pgx.Identifier{name + "_app"}.Sanitize()
	drop := func() error {
		if _, err := admin.Exec(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`); err != nil {
			return err
		}
		_, err := admin.Exec(ctx, `DROP ROLE IF EXISTS `+role)
		return err
	}
	if err := drop(); err != nil {
		t.Fatalf("drop leftovers: %v", err)
	}
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Logf("clean up %s: %v", name, err)
		}
	})

	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func connect(t *testing.T, databaseURL string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), databaseURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

const roleTestSecret = "role-test-secret-0123456789abcdef"

func TestRuntimeURLSwitchesSuperuserToUnprivilegedRole(t *testing.T) {
	adminURL := superuserTestDB(t)
	ctx := context.Background()

	// An existing installation: everything was created by the superuser.
	if err := RunMigrations(adminURL, os.DirFS("../../cmd/babytracker/migrations")); err != nil {
		t.Fatal(err)
	}
	admin := connect(t, adminURL)
	if _, err := admin.Exec(ctx, `INSERT INTO users (username, password_hash, is_admin) VALUES ('admin', 'x', true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `
		CREATE TYPE public.mood AS ENUM ('ok');
		CREATE SEQUENCE public.loose_seq;
		CREATE VIEW public.user_names AS SELECT username FROM public.users;
		CREATE FUNCTION public.one() RETURNS integer LANGUAGE sql AS 'SELECT 1';`); err != nil {
		t.Fatal(err)
	}

	appURL, role, err := runtimeURL(ctx, adminURL, roleTestSecret)
	if err != nil {
		t.Fatalf("runtimeURL: %v", err)
	}
	var database string
	if err := admin.QueryRow(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		t.Fatal(err)
	}
	if role != database+"_app" {
		t.Fatalf("role = %q, want %q", role, database+"_app")
	}
	if u, _ := url.Parse(appURL); u.User.Username() != role {
		t.Fatalf("the returned URL signs in as %q, want %q", u.User.Username(), role)
	}

	app := connect(t, appURL)
	var super, createDB, createRole, replication, bypassRLS bool
	err = app.QueryRow(ctx, `SELECT rolsuper, rolcreatedb, rolcreaterole, rolreplication, rolbypassrls
		FROM pg_roles WHERE rolname = current_user`).Scan(&super, &createDB, &createRole, &replication, &bypassRLS)
	if err != nil {
		t.Fatal(err)
	}
	if super || createDB || createRole || replication || bypassRLS {
		t.Errorf("the runtime role has special attributes: superuser=%v createdb=%v createrole=%v replication=%v bypassrls=%v",
			super, createDB, createRole, replication, bypassRLS)
	}

	// It owns everything in the public schema.
	var foreign []string
	rows, err := app.Query(ctx, `
		SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = 'public' AND pg_get_userbyid(c.relowner) <> current_user
		UNION ALL
		SELECT t.typname FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
		 WHERE n.nspname = 'public' AND pg_get_userbyid(t.typowner) <> current_user
		UNION ALL
		SELECT p.proname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		 WHERE n.nspname = 'public' AND pg_get_userbyid(p.proowner) <> current_user
		UNION ALL
		SELECT 'schema public' FROM pg_namespace
		 WHERE nspname = 'public' AND pg_get_userbyid(nspowner) <> current_user`)
	if err != nil {
		t.Fatal(err)
	}
	if foreign, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		t.Fatal(err)
	}
	if len(foreign) > 0 {
		t.Errorf("objects in the public schema not owned by the runtime role: %v", foreign)
	}

	// It can do the server's work: read the data, migrate, replace the schema.
	var users int
	if err := app.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&users); err != nil || users != 1 {
		t.Errorf("reading as the runtime role: %d users, %v", users, err)
	}
	if err := RunMigrations(appURL, os.DirFS("../../cmd/babytracker/migrations")); err != nil {
		t.Errorf("migrations as the runtime role: %v", err)
	}
	if _, err := app.Exec(ctx, `BEGIN; DROP SCHEMA public CASCADE; CREATE SCHEMA public; ROLLBACK`); err != nil {
		t.Errorf("replacing the schema as the runtime role: %v", err)
	}

	// It cannot reach beyond the database.
	for _, stmt := range []string{
		`COPY (SELECT 1) TO PROGRAM 'true'`,
		`COPY (SELECT 1) TO '/tmp/babytracker-role-test'`,
		`SELECT pg_read_file('/etc/hostname')`,
		`CREATE ROLE babytracker_role_test_escalation SUPERUSER`,
		`ALTER SYSTEM SET log_statement = 'all'`,
		`CREATE DATABASE babytracker_role_test_other`,
	} {
		if _, err := app.Exec(ctx, stmt); err == nil {
			t.Errorf("the runtime role was allowed to run: %s", stmt)
		}
	}

	// A second start finds everything in place.
	again, _, err := runtimeURL(ctx, adminURL, roleTestSecret)
	if err != nil || again != appURL {
		t.Errorf("second run: url changed=%v, err=%v", again != appURL, err)
	}

	// A new server secret gives the role a new password.
	rotated, _, err := runtimeURL(ctx, adminURL, roleTestSecret+"-rotated")
	if err != nil {
		t.Fatalf("after rotating the secret: %v", err)
	}
	connect(t, rotated)
	if conn, err := pgx.Connect(ctx, appURL); err == nil {
		conn.Close(ctx)
		t.Error("the previous password still works after the secret was rotated")
	}

	// A URL that is not a superuser is returned as it is.
	same, role, err := runtimeURL(ctx, rotated, roleTestSecret)
	if err != nil || same != rotated || role != "" {
		t.Errorf("unprivileged URL: changed=%v role=%q err=%v", same != rotated, role, err)
	}
}

func TestRuntimeURLOnAFreshDatabase(t *testing.T) {
	adminURL := superuserTestDB(t)
	ctx := context.Background()

	appURL, role, err := runtimeURL(ctx, adminURL, roleTestSecret)
	if err != nil || role == "" {
		t.Fatalf("runtimeURL: role=%q err=%v", role, err)
	}
	if err := RunMigrations(appURL, os.DirFS("../../cmd/babytracker/migrations")); err != nil {
		t.Fatalf("migrations as the runtime role on an empty database: %v", err)
	}
	app := connect(t, appURL)
	var owner string
	if err := app.QueryRow(ctx, `SELECT tableowner FROM pg_tables WHERE schemaname = 'public' AND tablename = 'users'`).Scan(&owner); err != nil || owner != role {
		t.Errorf("users table owner = %q, want %q (%v)", owner, role, err)
	}
}

func TestRuntimeURLLeavesForeignSetupsAlone(t *testing.T) {
	ctx := context.Background()

	t.Run("role name taken", func(t *testing.T) {
		adminURL := superuserTestDB(t)
		admin := connect(t, adminURL)
		var database string
		if err := admin.QueryRow(ctx, `SELECT current_database()`).Scan(&database); err != nil {
			t.Fatal(err)
		}
		role := pgx.Identifier{database + "_app"}.Sanitize()
		if _, err := admin.Exec(ctx, `CREATE ROLE `+role+` LOGIN PASSWORD 'someone-elses'`); err != nil {
			t.Fatal(err)
		}
		before := rolePasswordHash(t, admin, database+"_app")

		_, _, err := runtimeURL(ctx, adminURL, roleTestSecret)
		if !errors.Is(err, errKeepConfiguredRole) {
			t.Fatalf("error = %v, want errKeepConfiguredRole", err)
		}
		if after := rolePasswordHash(t, admin, database+"_app"); after != before {
			t.Error("a role that BabyTracker did not create was modified")
		}
	})

	t.Run("other schemas", func(t *testing.T) {
		adminURL := superuserTestDB(t)
		admin := connect(t, adminURL)
		if _, err := admin.Exec(ctx, `CREATE SCHEMA reporting`); err != nil {
			t.Fatal(err)
		}
		_, _, err := runtimeURL(ctx, adminURL, roleTestSecret)
		if !errors.Is(err, errKeepConfiguredRole) {
			t.Fatalf("error = %v, want errKeepConfiguredRole", err)
		}
		var roles int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM pg_roles WHERE rolname = current_database() || '_app'`).Scan(&roles); err != nil || roles != 0 {
			t.Errorf("a runtime role was created anyway: %d, %v", roles, err)
		}
	})

	t.Run("no secret", func(t *testing.T) {
		adminURL := superuserTestDB(t)
		if _, _, err := runtimeURL(ctx, adminURL, ""); !errors.Is(err, errKeepConfiguredRole) {
			t.Fatalf("error = %v, want errKeepConfiguredRole", err)
		}
	})
}

func rolePasswordHash(t *testing.T, conn *pgx.Conn, role string) string {
	t.Helper()
	var hash string
	if err := conn.QueryRow(context.Background(), `SELECT coalesce(rolpassword, '') FROM pg_authid WHERE rolname = $1`, role).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestRuntimeURLKeepsUnusableURLs(t *testing.T) {
	ctx := context.Background()
	for _, raw := range []string{
		"host=localhost user=postgres dbname=babytracker",
		"mysql://user:pw@localhost/db",
		"postgres://nobody:wrong@127.0.0.1:1/none?sslmode=disable&connect_timeout=1",
	} {
		got, role, err := runtimeURL(ctx, raw, roleTestSecret)
		if got != raw || role != "" || err != nil {
			t.Errorf("runtimeURL(%q) = %q, %q, %v; want it back unchanged", raw, got, role, err)
		}
	}
}

func TestScramVerifierFormat(t *testing.T) {
	v, err := scramVerifier("secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v, "SCRAM-SHA-256$4096:") || strings.Count(v, "$") != 2 || strings.Count(v, ":") != 2 {
		t.Errorf("unexpected verifier layout: %q", v)
	}
	other, _ := scramVerifier("secret")
	if other == v {
		t.Error("two verifiers for the same password share a salt")
	}
}

func TestRolePasswordDependsOnSecretAndRole(t *testing.T) {
	a := rolePassword("secret-a", "db_app")
	if len(a) != 64 {
		t.Fatalf("password length = %d, want 64", len(a))
	}
	if a != rolePassword("secret-a", "db_app") {
		t.Error("the derivation is not stable")
	}
	if a == rolePassword("secret-b", "db_app") || a == rolePassword("secret-a", "other_app") {
		t.Error("the password does not depend on both the secret and the role")
	}
}

func TestQuoteLiteral(t *testing.T) {
	if got := quoteLiteral(`it's a \ test`); got != `E'it''s a \\ test'` {
		t.Errorf("quoteLiteral = %s", got)
	}
}
