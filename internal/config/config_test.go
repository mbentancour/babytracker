package config

import (
	"bytes"
	"log"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// A password with "@" in it, as docker-compose interpolates POSTGRES_PASSWORD,
// must reach pgx (libpq-style parsing) and net/url (migrations, backups) as
// the same host and password.
func TestEscapeUserinfoAtPasswordWithAt(t *testing.T) {
	for _, raw := range []string{
		"postgres://babytracker:pa@ss@db:5432/babytracker?sslmode=prefer",
		"postgresql://babytracker:p@a@ss@db:5432/babytracker",
	} {
		escaped := escapeUserinfoAt(raw)

		cfg, err := pgconn.ParseConfig(escaped)
		if err != nil {
			t.Fatalf("pgconn.ParseConfig(%q): %v", escaped, err)
		}
		u, err := url.Parse(escaped)
		if err != nil {
			t.Fatalf("url.Parse(%q): %v", escaped, err)
		}
		want, _ := url.Parse(raw)
		wantPW, _ := want.User.Password()
		gotPW, _ := u.User.Password()

		if cfg.Host != "db" || u.Hostname() != "db" {
			t.Errorf("%q: pgx host %q, net/url host %q, want db", raw, cfg.Host, u.Hostname())
		}
		if cfg.Password != wantPW || gotPW != wantPW {
			t.Errorf("%q: pgx password %q, net/url password %q, want %q", raw, cfg.Password, gotPW, wantPW)
		}
	}
}

func TestEscapeUserinfoAtLeavesOtherURLsAlone(t *testing.T) {
	for _, raw := range []string{
		"postgres://babytracker:babytracker@localhost:5432/babytracker?sslmode=prefer",
		"postgres://babytracker:pa%40ss@db:5432/babytracker",
		"postgres://babytracker@/babytracker?host=/run/postgresql&sslmode=disable",
		"postgres://db/babytracker?options=a@b@c",
		"postgres://localhost/babytracker",
		"host=db user=babytracker password=pa@ss",
	} {
		if got := escapeUserinfoAt(raw); got != raw {
			t.Errorf("escapeUserinfoAt(%q) = %q, want unchanged", raw, got)
		}
	}
}

func TestParseOIDCScopesAlwaysIncludesOpenID(t *testing.T) {
	for raw, want := range map[string]string{
		"openid profile email groups": "openid profile email groups",
		"profile,email":               "openid profile email",
		"  groups  openid ":           "openid groups",
		"":                            "openid",
	} {
		if got := strings.Join(parseOIDCScopes(raw), " "); got != want {
			t.Errorf("parseOIDCScopes(%q) = %q, want %q", raw, got, want)
		}
	}
}

// warningsFrom runs New with the given JWT_SECRET and returns what it logged.
func warningsFrom(t *testing.T, secret string, demo bool) string {
	t.Helper()
	var logged bytes.Buffer
	logger, out, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(out)
		log.SetFlags(flags)
	})

	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("JWT_SECRET", secret)
	t.Setenv("DEMO_MODE", "")
	if demo {
		t.Setenv("DEMO_MODE", "true")
	}
	if got := New().JWTSecret; got != secret {
		t.Fatalf("JWT_SECRET was not used as given: %q", got)
	}
	return logged.String()
}

// A short JWT_SECRET still starts the server, as it always has, but not
// without a word about it. The word does not repeat the secret.
func TestShortJWTSecretIsWarnedAbout(t *testing.T) {
	const short = "your-secret-here"
	got := warningsFrom(t, short, false)
	if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "JWT_SECRET is short") {
		t.Errorf("no warning for a %d-character secret: %q", len(short), got)
	}
	if strings.Contains(got, short) {
		t.Errorf("the warning repeats the secret: %q", got)
	}

	if got := warningsFrom(t, strings.Repeat("k", minJWTSecret-1), false); !strings.Contains(got, "JWT_SECRET is short") {
		t.Errorf("no warning one character under the minimum: %q", got)
	}
	if got := warningsFrom(t, strings.Repeat("k", minJWTSecret), false); strings.Contains(got, "JWT_SECRET") {
		t.Errorf("a %d-character secret was warned about: %q", minJWTSecret, got)
	}
	// The demo has no sessions and stores nothing.
	if got := warningsFrom(t, short, true); strings.Contains(got, "JWT_SECRET") {
		t.Errorf("warned in demo mode: %q", got)
	}
}
