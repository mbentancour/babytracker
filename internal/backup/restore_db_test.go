package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"

	"github.com/mbentancour/babytracker/internal/database"
)

var restoreTestDBs atomic.Int32

// psqlHasRestrictedMode reports whether the psql on PATH knows \restrict,
// which first shipped in 17.6, 16.10, 15.14, 14.19 and 13.22.
func psqlHasRestrictedMode() (bool, string) {
	out, err := exec.Command("psql", "--version").Output()
	if err != nil {
		return false, "psql is not installed"
	}
	m := regexp.MustCompile(`(\d+)\.(\d+)`).FindStringSubmatch(string(out))
	if m == nil {
		return false, "unrecognised psql version: " + strings.TrimSpace(string(out))
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	firstMinor := map[int]int{13: 22, 14: 19, 15: 14, 16: 10, 17: 6}
	if min, ok := firstMinor[major]; ok {
		return minor >= min, strings.TrimSpace(string(out))
	}
	return major > 17, strings.TrimSpace(string(out))
}

// restoreTestDB creates an empty database for one test and returns its URL
// and a connection to it. Restores replace the whole public schema, so these
// tests cannot share the database the other packages' tests use.
func restoreTestDB(t *testing.T) (string, *sqlx.DB) {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("set TEST_DATABASE_URL to run restore integration tests")
	}
	if ok, why := psqlHasRestrictedMode(); !ok {
		t.Skipf("restore integration tests need a psql with restricted mode (%s)", why)
	}

	admin, err := sqlx.Connect("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	name := fmt.Sprintf("babytracker_restore_test_%d_%d", os.Getpid(), restoreTestDBs.Add(1))
	drop := `DROP DATABASE IF EXISTS ` + name + ` WITH (FORCE)`
	if _, err := admin.Exec(drop); err != nil {
		t.Fatalf("drop leftover test database: %v", err)
	}
	if _, err := admin.Exec(`CREATE DATABASE ` + name); err != nil {
		t.Fatalf("create test database (the TEST_DATABASE_URL role needs CREATEDB): %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(drop); err != nil {
			t.Logf("drop test database %s: %v", name, err)
		}
		// The runtime role, where a test had the server create one.
		_, _ = admin.Exec(`DROP ROLE IF EXISTS ` + name + `_app`)
	})

	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	db, err := sqlx.Connect("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return u.String(), db
}

// seedExistingData gives the database something a failed restore must leave
// in place, replacing whatever an earlier test left there.
func seedExistingData(t *testing.T, db *sqlx.DB) {
	t.Helper()
	db.MustExec(`DROP SCHEMA IF EXISTS public CASCADE`)
	db.MustExec(`CREATE SCHEMA public`)
	db.MustExec(`CREATE TABLE users (id integer PRIMARY KEY, username text NOT NULL)`)
	db.MustExec(`INSERT INTO users VALUES (1, 'current-admin')`)
	db.MustExec(`CREATE TABLE canary (id integer PRIMARY KEY)`)
	db.MustExec(`INSERT INTO canary VALUES (42)`)
}

func assertExistingDataIntact(t *testing.T, db *sqlx.DB) {
	t.Helper()
	var username string
	if err := db.Get(&username, `SELECT username FROM users WHERE id = 1`); err != nil || username != "current-admin" {
		t.Errorf("the existing users table was changed by a failed restore: %q, %v", username, err)
	}
	var canary int
	if err := db.Get(&canary, `SELECT id FROM canary`); err != nil || canary != 42 {
		t.Errorf("the existing data was changed by a failed restore: %d, %v", canary, err)
	}
}

const validDump = `--
-- PostgreSQL database dump
--

\restrict QxJ2k9dumpKey

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET client_min_messages = warning;
SET row_security = off;

DROP TABLE IF EXISTS public.notes;
DROP TABLE IF EXISTS public.refresh_tokens;
DROP TABLE IF EXISTS public.users;

CREATE TABLE public.users (
    id integer NOT NULL,
    username text NOT NULL
);

CREATE TABLE public.refresh_tokens (
    id integer NOT NULL,
    user_id integer NOT NULL,
    token_hash text NOT NULL
);

CREATE TABLE public.notes (
    id integer NOT NULL,
    note text
);

COPY public.users (id, username) FROM stdin;
1	restored-admin
\.

COPY public.refresh_tokens (id, user_id, token_hash) FROM stdin;
1	1	0123456789abcdef
\.

COPY public.notes (id, note) FROM stdin;
1	first line\nsecond line
2	\\restrict is only text here
3	SET transaction_timeout = 0;
\.

ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);

\unrestrict QxJ2k9dumpKey

--
-- PostgreSQL database dump complete
--
`

func TestRestoreReplacesDatabaseAndPhotos(t *testing.T) {
	dbURL, db := restoreTestDB(t)
	seedExistingData(t, db)
	dataDir := t.TempDir()

	archive := makeArchive(t,
		archiveEntry{name: "database.sql", body: validDump},
		archiveEntry{name: "photos/a.jpg", body: "photo a"},
	)
	if err := restoreFromReader(bytes.NewReader(archive), dbURL, dataDir, false); err != nil {
		t.Fatalf("restore: %v", err)
	}

	var username string
	if err := db.Get(&username, `SELECT username FROM users WHERE id = 1`); err != nil || username != "restored-admin" {
		t.Errorf("users after restore: %q, %v", username, err)
	}
	var exists bool
	if err := db.Get(&exists, `SELECT to_regclass('public.canary') IS NOT NULL`); err != nil || exists {
		t.Errorf("a table that is not in the backup survived the restore (exists=%v, err=%v)", exists, err)
	}
	var notes []string
	if err := db.Select(&notes, `SELECT note FROM notes ORDER BY id`); err != nil {
		t.Fatal(err)
	}
	want := []string{"first line\nsecond line", `\restrict is only text here`, "SET transaction_timeout = 0;"}
	if strings.Join(notes, "|") != strings.Join(want, "|") {
		t.Errorf("notes after restore = %q, want %q", notes, want)
	}
	var sessions int
	if err := db.Get(&sessions, `SELECT count(*) FROM refresh_tokens`); err != nil || sessions != 0 {
		t.Errorf("sessions from the backup are still valid after the restore: %d, %v", sessions, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dataDir, "photos", "a.jpg")); string(got) != "photo a" {
		t.Errorf("restored photo = %q", got)
	}
}

// TestRestoreRefusesClientSideCommands feeds dumps that try to make psql act
// on the machine the server runs on. Each one must fail as a whole: nothing
// runs, and the database keeps its current contents.
func TestRestoreRefusesClientSideCommands(t *testing.T) {
	dbURL, db := restoreTestDB(t)
	proof := filepath.Join(t.TempDir(), "proof")

	lines := map[string]string{
		"shell":                `\! touch ` + proof,
		"copy from program":    `\copy public.users from program 'touch ` + proof + `'`,
		"output to program":    `\o |touch ` + proof,
		"output to file":       `\o ` + proof,
		"write buffer to file": `\w ` + proof,
		"include file":         `\i /etc/hostname`,
		"set environment":      `\setenv PATH /tmp`,
		"change directory":     `\cd /tmp`,
		"set variable":         `\set ON_ERROR_STOP 0`,
		"reconnect":            `\connect postgres`,
		"execute result":       `SELECT 'DROP TABLE public.canary' \gexec`,
		"pipe result":          `SELECT 1 \g |touch ` + proof,
		"hidden after spaces":  `   \! touch ` + proof,
		"after a statement":    `SELECT 1; \! touch ` + proof,
		// Leaving restricted mode takes the key that only the restore knows.
		"leave restricted":                   `  \unrestrict guess`,
		"leave restricted after a statement": `SELECT 1 \unrestrict guess`,
		"leave restricted, then shell":       "  \\unrestrict guess\n\\! touch " + proof,
	}
	for name, line := range lines {
		t.Run(name, func(t *testing.T) {
			seedExistingData(t, db)
			dataDir := t.TempDir()
			dump := "CREATE TABLE public.users (id integer, username text);\n" +
				"INSERT INTO public.users VALUES (7, 'planted');\n" +
				line + "\n" +
				"SELECT 1;\n"
			archive := makeArchive(t,
				archiveEntry{name: "database.sql", body: dump},
				archiveEntry{name: "photos/planted.jpg", body: "x"},
			)
			err := restoreFromReader(bytes.NewReader(archive), dbURL, dataDir, true)
			if err == nil {
				t.Fatal("the restore succeeded")
			}
			if errors.Is(err, ErrRestrictedModeUnsupported) {
				t.Fatalf("psql refused restricted mode: %v", err)
			}
			if _, statErr := os.Stat(proof); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("the dump acted on the local machine (stat error = %v)", statErr)
			}
			assertExistingDataIntact(t, db)
			if _, statErr := os.Stat(filepath.Join(dataDir, "photos", "planted.jpg")); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("photos were written although the database restore failed (stat error = %v)", statErr)
			}
		})
	}
}

func TestRestoreIsAllOrNothing(t *testing.T) {
	dbURL, db := restoreTestDB(t)
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "photos"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "photos", "existing.jpg"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}

	dumps := map[string]string{
		"statement fails halfway": "CREATE TABLE public.users (id integer, username text);\n" +
			"INSERT INTO public.users VALUES (7, 'planted');\n" +
			"SELECT * FROM public.does_not_exist;\n",
		"no users table": "CREATE TABLE public.other (id integer);\n",
		"no accounts":    "CREATE TABLE public.users (id integer, username text);\n",
		// Without the end-of-data line the rest of the restore script would
		// be read as rows of this table.
		"cut off inside table data": "CREATE TABLE public.users (username text);\n" +
			"COPY public.users (username) FROM stdin;\nplanted\n",
	}
	for name, dump := range dumps {
		t.Run(name, func(t *testing.T) {
			seedExistingData(t, db)
			archive := makeArchive(t,
				archiveEntry{name: "database.sql", body: dump},
				archiveEntry{name: "photos/new.jpg", body: "x"},
			)
			if err := restoreFromReader(bytes.NewReader(archive), dbURL, dataDir, true); err == nil {
				t.Fatal("the restore succeeded")
			}
			assertExistingDataIntact(t, db)
			if got, _ := os.ReadFile(filepath.Join(dataDir, "photos", "existing.jpg")); string(got) != "keep" {
				t.Errorf("existing photos were removed although the restore failed")
			}
			if _, err := os.Stat(filepath.Join(dataDir, "photos", "new.jpg")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("photos were written although the restore failed (stat error = %v)", err)
			}
		})
	}
}

func TestRestoreRejectsBrokenArchiveBeforeTouchingAnything(t *testing.T) {
	dbURL, db := restoreTestDB(t)
	seedExistingData(t, db)
	dataDir := t.TempDir()

	archive := makeArchive(t,
		archiveEntry{name: "database.sql", body: validDump},
		archiveEntry{name: "photos/a.jpg", body: strings.Repeat("photo", 4096)},
	)
	err := restoreFromReader(bytes.NewReader(archive[:len(archive)-64]), dbURL, dataDir, true)
	if !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("error = %v, want ErrInvalidArchive", err)
	}
	assertExistingDataIntact(t, db)
}

// With a superuser in DATABASE_URL the server works as an unprivileged role.
// A dump replayed as that role cannot use the server-side features that reach
// the database host either.
func TestRestoreAsRuntimeRoleCannotReachTheDatabaseHost(t *testing.T) {
	adminURL, _ := restoreTestDB(t)
	appURL := database.RuntimeURL(context.Background(), adminURL, "restore-test-secret-0123456789abcdef")
	if appURL == adminURL {
		t.Skip("needs TEST_DATABASE_URL to sign in as a superuser")
	}
	db, err := sqlx.Connect("pgx", appURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	dataDir := t.TempDir()

	statements := map[string]string{
		"program":    `COPY (SELECT 1) TO PROGRAM 'true';`,
		"write file": `COPY (SELECT 1) TO '/tmp/babytracker-restore-test';`,
		"read file":  `CREATE TABLE public.leak AS SELECT pg_read_file('/etc/hostname');`,
		"new role":   `CREATE ROLE babytracker_restore_test_escalation SUPERUSER;`,
	}
	for name, stmt := range statements {
		t.Run(name, func(t *testing.T) {
			seedExistingData(t, db)
			dump := "CREATE TABLE public.users (id integer, username text);\n" +
				"INSERT INTO public.users VALUES (7, 'planted');\n" + stmt + "\n"
			archive := makeArchive(t, archiveEntry{name: "database.sql", body: dump})
			err := restoreFromReader(bytes.NewReader(archive), appURL, dataDir, false)
			if err == nil {
				t.Fatal("the restore succeeded")
			}
			// Refused for lack of privilege, not for some unrelated reason.
			if msg := err.Error(); !strings.Contains(msg, "permission denied") && !strings.Contains(msg, "must be superuser") {
				t.Errorf("unexpected failure: %v", err)
			}
			assertExistingDataIntact(t, db)
		})
	}

	// An ordinary backup still restores.
	seedExistingData(t, db)
	archive := makeArchive(t, archiveEntry{name: "database.sql", body: validDump})
	if err := restoreFromReader(bytes.NewReader(archive), appURL, dataDir, false); err != nil {
		t.Fatalf("restore as the runtime role: %v", err)
	}
	var username string
	if err := db.Get(&username, `SELECT username FROM users WHERE id = 1`); err != nil || username != "restored-admin" {
		t.Errorf("users after restore: %q, %v", username, err)
	}
}
