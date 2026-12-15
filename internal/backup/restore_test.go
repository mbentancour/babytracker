package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// archiveEntry is one member of a test archive.
type archiveEntry struct {
	name     string
	body     string
	typeflag byte
	linkname string
	modTime  time.Time
}

// makeArchive builds a backup archive holding the given entries.
func makeArchive(t *testing.T, entries ...archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0644, Typeflag: tar.TypeReg, ModTime: e.modTime}
		if e.typeflag != 0 {
			hdr.Typeflag = e.typeflag
		}
		hdr.Linkname = e.linkname
		if hdr.Typeflag == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sanitized(t *testing.T, dump string) string {
	t.Helper()
	var out bytes.Buffer
	if err := sanitizeDump(&out, strings.NewReader(dump)); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestSanitizeDumpDropsOnlyWhatARestoreMustNotReplay(t *testing.T) {
	dump := strings.Join([]string{
		`\restrict AbCdEf0123`,
		`SET statement_timeout = 0;`,
		`SET transaction_timeout = 0;`,
		`  set IDLE_IN_TRANSACTION_SESSION_TIMEOUT = 0;`,
		`CREATE TABLE public.notes (id integer, note text);`,
		`COPY public.notes (id, note) FROM stdin;`,
		// Rows are data, whatever they look like.
		`\restrict inside data`,
		`\unrestrict inside data`,
		`SET transaction_timeout = 0;`,
		`\.`,
		`\unrestrict AbCdEf0123`,
		``,
	}, "\n")

	want := strings.Join([]string{
		`SET statement_timeout = 0;`,
		`CREATE TABLE public.notes (id integer, note text);`,
		`COPY public.notes (id, note) FROM stdin;`,
		`\restrict inside data`,
		`\unrestrict inside data`,
		`SET transaction_timeout = 0;`,
		`\.`,
		``,
	}, "\n")

	if got := sanitized(t, dump); got != want {
		t.Errorf("sanitizeDump output:\n%s\nwant:\n%s", got, want)
	}
}

func TestSanitizeDumpLeavesCopyDataAfterWindowsLineEnd(t *testing.T) {
	dump := "COPY public.t (a) FROM stdin;\r\n1\r\n\\.\r\n\\restrict k\r\nSELECT 1;\n"
	got := sanitized(t, dump)
	if strings.Contains(got, `\restrict`) {
		t.Errorf("a \\restrict line after the end of COPY data was kept:\n%q", got)
	}
	if !strings.Contains(got, "SELECT 1;") {
		t.Errorf("statement after COPY data was dropped:\n%q", got)
	}
}

func TestSanitizeDumpKeepsOtherBackslashLines(t *testing.T) {
	// Not removed here on purpose: psql's restricted mode rejects them, which
	// fails the restore instead of quietly changing what the dump says.
	dump := "\\! id\n\\connect other\nSELECT 1;\n"
	if got := sanitized(t, dump); got != dump {
		t.Errorf("sanitizeDump changed the dump:\n%q", got)
	}
}

func TestSanitizeDumpRejectsDumpCutOffInsideCopyData(t *testing.T) {
	dump := "COPY public.t (a) FROM stdin;\n1\n2\n"
	if err := sanitizeDump(io.Discard, strings.NewReader(dump)); err == nil {
		t.Fatal("expected an error for a dump that ends inside COPY data")
	}
}

func TestSanitizeDumpRejectsOverlongLine(t *testing.T) {
	dump := strings.Repeat("x", maxDumpLineBytes+1) + "\n"
	if err := sanitizeDump(io.Discard, strings.NewReader(dump)); err == nil {
		t.Fatal("expected an error for a line longer than the limit")
	}
}

type nopWriteCloser struct {
	bytes.Buffer
	closed bool
}

func (w *nopWriteCloser) Close() error { w.closed = true; return nil }

func TestWriteRestoreScriptWrapsDumpInRestrictedSection(t *testing.T) {
	var out nopWriteCloser
	dump := "\\restrict fromDump\nCREATE TABLE public.users (id integer);\n\\unrestrict fromDump\n"
	if err := writeRestoreScript(&out, strings.NewReader(dump), "KEY123"); err != nil {
		t.Fatal(err)
	}
	if !out.closed {
		t.Error("the script writer was not closed")
	}
	got := out.String()

	head := "\\restrict KEY123\n" + restorePrologue
	if !strings.HasPrefix(got, head) {
		t.Errorf("script does not start with the restricted section and the schema reset:\n%s", got)
	}
	tail := restoreEpilogue + "\\unrestrict KEY123\n"
	if !strings.HasSuffix(got, tail) {
		t.Errorf("script does not end with the final checks and \\unrestrict:\n%s", got)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(got, head), tail)
	if body != "CREATE TABLE public.users (id integer);\n" {
		t.Errorf("unexpected script body: %q", body)
	}
}

func TestRestrictKeyIsAlphanumeric(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		key, err := restrictKey()
		if err != nil {
			t.Fatal(err)
		}
		if len(key) != 32 {
			t.Fatalf("key length = %d, want 32", len(key))
		}
		for _, c := range key {
			if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') {
				t.Fatalf("key %q has a non-alphanumeric character", key)
			}
		}
		if seen[key] {
			t.Fatalf("key %q was generated twice", key)
		}
		seen[key] = true
	}
}

func TestPhotoEntryName(t *testing.T) {
	cases := []struct {
		name     string
		hdr      tar.Header
		wantName string
		wantOK   bool
	}{
		{"plain photo", tar.Header{Name: "photos/a.jpg", Typeflag: tar.TypeReg, Size: 10}, "a.jpg", true},
		{"at the size limit", tar.Header{Name: "photos/a.jpg", Typeflag: tar.TypeReg, Size: maxPhotoEntryBytes}, "a.jpg", true},
		{"too large", tar.Header{Name: "photos/a.jpg", Typeflag: tar.TypeReg, Size: maxPhotoEntryBytes + 1}, "", false},
		{"outside photos", tar.Header{Name: "other/a.jpg", Typeflag: tar.TypeReg}, "", false},
		{"parent directory", tar.Header{Name: "photos/../a.jpg", Typeflag: tar.TypeReg}, "", false},
		{"nested", tar.Header{Name: "photos/sub/a.jpg", Typeflag: tar.TypeReg}, "", false},
		{"absolute", tar.Header{Name: "photos//etc/passwd", Typeflag: tar.TypeReg}, "", false},
		{"backslash", tar.Header{Name: `photos/..\a.jpg`, Typeflag: tar.TypeReg}, "", false},
		{"dot file", tar.Header{Name: "photos/.thumbs", Typeflag: tar.TypeReg}, "", false},
		{"empty name", tar.Header{Name: "photos/", Typeflag: tar.TypeReg}, "", false},
		{"control character", tar.Header{Name: "photos/a\n.jpg", Typeflag: tar.TypeReg}, "", false},
		{"symlink", tar.Header{Name: "photos/a.jpg", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, "", false},
		{"hard link", tar.Header{Name: "photos/a.jpg", Typeflag: tar.TypeLink, Linkname: "database.sql"}, "", false},
		{"directory", tar.Header{Name: "photos/a", Typeflag: tar.TypeDir}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := photoEntryName(&tc.hdr)
			if got != tc.wantName || ok != tc.wantOK {
				t.Errorf("photoEntryName(%q) = %q, %v; want %q, %v", tc.hdr.Name, got, ok, tc.wantName, tc.wantOK)
			}
		})
	}
}

func inspect(t *testing.T, archive []byte) error {
	t.Helper()
	return inspectArchive(&archiveSource{rs: bytes.NewReader(archive)}, t.TempDir())
}

func TestInspectArchiveAcceptsABackup(t *testing.T) {
	archive := makeArchive(t,
		archiveEntry{name: "database.sql", body: "SELECT 1;\n"},
		archiveEntry{name: "photos/a.jpg", body: "jpeg"},
	)
	if err := inspect(t, archive); err != nil {
		t.Fatalf("inspectArchive: %v", err)
	}
}

func TestInspectArchiveRejections(t *testing.T) {
	valid := makeArchive(t, archiveEntry{name: "database.sql", body: "SELECT 1;\n"})

	var zeros bytes.Buffer
	gz := gzip.NewWriter(&zeros)
	tw := tar.NewWriter(gz)
	const bombSize = 96 << 20
	if err := tw.WriteHeader(&tar.Header{Name: "photos/zero.bin", Typeflag: tar.TypeReg, Mode: 0644, Size: bombSize}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(tw, zeroReader{}, bombSize); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()

	cases := []struct {
		name    string
		archive []byte
	}{
		{"not gzip", []byte("this is not an archive")},
		{"empty", nil},
		{"cut short", valid[:len(valid)-12]},
		{"no dump", makeArchive(t, archiveEntry{name: "photos/a.jpg", body: "jpeg"})},
		{"two dumps", makeArchive(t,
			archiveEntry{name: "database.sql", body: "SELECT 1;\n"},
			archiveEntry{name: "database.sql", body: "SELECT 2;\n"},
		)},
		{"dump is a link", makeArchive(t,
			archiveEntry{name: "database.sql", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
		)},
		{"unpacks to far more than its size", zeros.Bytes()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := inspect(t, tc.archive)
			if !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("inspectArchive error = %v, want ErrInvalidArchive", err)
			}
		})
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestRestorePhotosWritesOnlySafeEntries(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	// A link already in the photos directory must be replaced, not written
	// through.
	if err := os.Symlink(outside, filepath.Join(dir, "linked.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kept.jpg"), []byte("existing"), 0644); err != nil {
		t.Fatal(err)
	}

	taken := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	archive := makeArchive(t,
		archiveEntry{name: "database.sql", body: "SELECT 1;\n"},
		archiveEntry{name: "photos/a.jpg", body: "photo a", modTime: taken},
		archiveEntry{name: "photos/linked.jpg", body: "photo linked"},
		archiveEntry{name: "photos/../escape.jpg", body: "x"},
		archiveEntry{name: "photos/sub/nested.jpg", body: "x"},
		archiveEntry{name: "photos/.hidden", body: "x"},
		archiveEntry{name: "photos/link.jpg", typeflag: tar.TypeSymlink, linkname: outside},
		archiveEntry{name: "../../etc/cron.d/x", body: "x"},
	)
	if err := restorePhotos(&archiveSource{rs: bytes.NewReader(archive)}, dir, false); err != nil {
		t.Fatalf("restorePhotos: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got, want := strings.Join(names, ","), "a.jpg,kept.jpg,linked.jpg"; got != want {
		t.Errorf("photos directory holds %s, want %s", got, want)
	}

	if got, _ := os.ReadFile(outside); string(got) != "untouched" {
		t.Errorf("a file outside the photos directory was changed: %q", got)
	}
	info, err := os.Lstat(filepath.Join(dir, "linked.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("linked.jpg is still not a regular file: %v", info.Mode())
	}
	info, err = os.Stat(filepath.Join(dir, "a.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(taken) {
		t.Errorf("a.jpg modification time = %v, want %v", info.ModTime(), taken)
	}
	if info.Mode().Perm() != 0644 {
		t.Errorf("a.jpg mode = %v, want 0644", info.Mode().Perm())
	}
}

func TestRestorePhotosWipe(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "old.jpg"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".thumbs", "200"), 0755); err != nil {
		t.Fatal(err)
	}
	archive := makeArchive(t,
		archiveEntry{name: "database.sql", body: "SELECT 1;\n"},
		archiveEntry{name: "photos/new.jpg", body: "new"},
	)
	if err := restorePhotos(&archiveSource{rs: bytes.NewReader(archive)}, dir, true); err != nil {
		t.Fatalf("restorePhotos: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.jpg")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old.jpg should have been removed, stat error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".thumbs")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the thumbnail cache should have been cleared, stat error = %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "new.jpg")); string(got) != "new" {
		t.Errorf("new.jpg = %q", got)
	}
}

func TestRestoreRefusesToRunTwiceAtOnce(t *testing.T) {
	restoreMu.Lock()
	defer restoreMu.Unlock()
	err := restoreFromReader(bytes.NewReader(nil), "postgres://u@localhost/db", t.TempDir(), false)
	if !errors.Is(err, ErrRestoreInProgress) {
		t.Fatalf("error = %v, want ErrRestoreInProgress", err)
	}
}

func envMap(env []string) map[string]string {
	m := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

func TestPgEnvPassesOnlyWhatThePostgresToolsNeed(t *testing.T) {
	t.Setenv("JWT_SECRET", "must-not-reach-child-processes")
	t.Setenv("OIDC_CLIENT_SECRET", "nor-this")
	t.Setenv("PGCONNECT_TIMEOUT", "7")
	t.Setenv("PGPASSWORD", "from-environment")

	env, err := pgEnv("postgres://app:s3cr%40t@db.example:6543/tracker?sslmode=verify-full&sslrootcert=/ca.pem")
	if err != nil {
		t.Fatal(err)
	}
	got := envMap(env)

	for _, name := range []string{"JWT_SECRET", "OIDC_CLIENT_SECRET"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s was passed on", name)
		}
	}
	want := map[string]string{
		"PGHOST":            "db.example",
		"PGPORT":            "6543",
		"PGUSER":            "app",
		"PGPASSWORD":        "s3cr@t",
		"PGDATABASE":        "tracker",
		"PGSSLMODE":         "verify-full",
		"PGSSLROOTCERT":     "/ca.pem",
		"PGCONNECT_TIMEOUT": "7",
		"LC_ALL":            "C",
		"PATH":              os.Getenv("PATH"),
	}
	for name, value := range want {
		if got[name] != value {
			t.Errorf("%s = %q, want %q", name, got[name], value)
		}
	}
}

func TestPgEnvUnixSocket(t *testing.T) {
	env, err := pgEnv("postgres://postgres@/babytracker?host=/run/postgresql&sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	got := envMap(env)
	if got["PGHOST"] != "/run/postgresql" || got["PGUSER"] != "postgres" || got["PGDATABASE"] != "babytracker" {
		t.Errorf("unexpected environment: %v", got)
	}
	if _, ok := got["PGPASSWORD"]; ok && os.Getenv("PGPASSWORD") == "" {
		t.Error("PGPASSWORD set for a URL without a password")
	}
}

func TestPgEnvRejectsOtherSchemes(t *testing.T) {
	if _, err := pgEnv("mysql://u:p@h/db"); err == nil {
		t.Fatal("expected an error for a non-PostgreSQL URL")
	}
}
