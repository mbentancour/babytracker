package config

import (
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/mbentancour/babytracker/internal/outbound"
)

type Config struct {
	Port            string
	DataDir         string
	DatabaseURL     string
	JWTSecret       string
	UnitSystem      string
	RefreshInterval int
	DemoMode        bool
	ProxyURL        string // If set, proxy all requests to this URL (external mode)
	MediaPath       string // Path to scan for external photos (HA media directory)
	TLSCert         string // Path to TLS certificate file (self-signed)
	TLSKey          string // Path to TLS private key file (self-signed)
	TLSDomain       string // Custom domain for Let's Encrypt autocert (empty = disabled)
	CertsDir        string // Directory for autocert certificate cache
	TLSEnabled      bool   // When false, serve plain HTTP (e.g. HA add-on behind ingress proxy)
	ACMEDNSProvider string // DNS provider for DNS-01 challenge (cloudflare, route53, duckdns, namecheap, simply)
	ACMEEmail       string // Email for ACME account registration
	ACMEManageA     bool   // Create/update A record via DNS provider
	ACMEIP          string // IP for the A record (empty = auto-detect)

	// KeepDatabaseSuperuser turns off the switch to an unprivileged role
	// when DatabaseURL signs in as a superuser (DATABASE_KEEP_SUPERUSER).
	KeepDatabaseSuperuser bool

	// TrustedProxies is TRUSTED_PROXIES as given: the reverse proxies whose
	// forwarding headers count — see middleware.ParseTrustedProxies.
	TrustedProxies string

	// WebhookAllow is WEBHOOK_ALLOW: addresses webhooks may be delivered to
	// besides public and private-network ones — see WebhookReach.
	WebhookAllow []netip.Prefix

	// OIDC configures sign-in through an OpenID Connect provider. Off unless
	// both OIDC_ISSUER_URL and OIDC_CLIENT_ID are set — see OIDCConfig.
	OIDC OIDCConfig

	// setupMode tracks whether .needs-setup is active. Atomic so the
	// RequireSetupMode middleware (reader on every request) and the
	// Complete handler (writer on cutover) can race without a mutex or
	// visibility gaps — see IsSetupMode / SetSetupMode.
	setupMode atomic.Bool

	// ACMEManager is set at runtime by main.go when the ACME manager is started.
	// Handlers use it to reconfigure TLS and query certificate status.
	ACMEManager any // *acme.Manager (any to avoid import cycle)

	// DisplaySubs holds a handle to the display SSE handler so main.go can
	// close all SSE subscribers at shutdown (prevents the HTTP Shutdown()
	// from blocking on long-lived connections).
	DisplaySubs any // *handlers.DisplayHandler, closer via CloseAll()

	// LiveSubs is the same for the live-update stream (/api/events).
	LiveSubs any // *handlers.LiveHandler, closer via CloseAll()


	// BackupLocalRoots is the allow-list of filesystem prefixes a Local backup
	// destination's path may resolve into. Defaults to {DataDir}/backups plus
	// any colon-separated value of BACKUP_LOCAL_ROOTS. Prevents an admin from
	// accidentally (or maliciously) pointing a destination at /etc or /var/log.
	BackupLocalRoots []string

	// MigrationsFS is the embedded migrations filesystem from main.go. The
	// restore handlers re-run migrations after dump replay so a backup taken
	// on an older schema doesn't leave the running server with a downgraded
	// public schema until the next process restart.
	MigrationsFS fs.FS
}

// OIDCConfig holds the OpenID Connect single sign-on settings. Everything is
// optional: without an issuer and client ID the feature is simply absent and
// password sign-in works as it always has.
type OIDCConfig struct {
	IssuerURL    string   // OIDC_ISSUER_URL — exactly as the provider's discovery document states it
	ClientID     string   // OIDC_CLIENT_ID
	ClientSecret string   // OIDC_CLIENT_SECRET — empty for a public client (PKCE only)
	RedirectURL  string   // OIDC_REDIRECT_URL — empty = derived from each request
	Scopes       []string // OIDC_SCOPES — "openid" is always included
	ProviderName string   // OIDC_PROVIDER_NAME — label on the sign-in button

	// AutoProvision creates a local account the first time someone the
	// provider vouches for signs in. Without it only accounts that are already
	// linked (and the very first account, on a fresh install) can sign in.
	AutoProvision bool // OIDC_AUTO_PROVISION

	// AdminGroup, when set, makes the provider authoritative for the admin
	// flag: it is granted and revoked on every OIDC sign-in.
	AdminGroup string // OIDC_ADMIN_GROUP

	// AllowedGroups, when set, refuses OIDC sign-in to anyone in none of them.
	AllowedGroups []string // OIDC_ALLOWED_GROUPS

	// DisablePasswordLogin turns the username/password form (and first-run
	// registration with a password) off. Only honoured while OIDC is enabled,
	// so a typo in the OIDC settings can't lock everyone out.
	DisablePasswordLogin bool // OIDC_DISABLE_PASSWORD_LOGIN
}

// Enabled reports whether enough is configured to attempt an OIDC sign-in.
func (o OIDCConfig) Enabled() bool {
	return o.IssuerURL != "" && o.ClientID != ""
}

func oidcFromEnv() OIDCConfig {
	return OIDCConfig{
		IssuerURL:            strings.TrimSpace(os.Getenv("OIDC_ISSUER_URL")),
		ClientID:             strings.TrimSpace(os.Getenv("OIDC_CLIENT_ID")),
		ClientSecret:         os.Getenv("OIDC_CLIENT_SECRET"),
		RedirectURL:          strings.TrimSpace(os.Getenv("OIDC_REDIRECT_URL")),
		Scopes:               parseOIDCScopes(envOrDefault("OIDC_SCOPES", "openid profile email groups")),
		ProviderName:         envOrDefault("OIDC_PROVIDER_NAME", "SSO"),
		AutoProvision:        os.Getenv("OIDC_AUTO_PROVISION") == "true",
		AdminGroup:           strings.TrimSpace(os.Getenv("OIDC_ADMIN_GROUP")),
		AllowedGroups:        splitList(os.Getenv("OIDC_ALLOWED_GROUPS")),
		DisablePasswordLogin: os.Getenv("OIDC_DISABLE_PASSWORD_LOGIN") == "true",
	}
}

// parseOIDCScopes splits a space- or comma-separated scope list and makes sure
// "openid" is in it — without it the provider returns no ID token at all.
func parseOIDCScopes(raw string) []string {
	scopes := []string{"openid"}
	for _, s := range splitList(raw) {
		if s != "openid" {
			scopes = append(scopes, s)
		}
	}
	return scopes
}

// splitList splits on commas and whitespace, dropping empty entries.
func splitList(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
}

// WebhookReach is where webhooks may be delivered: public addresses and the
// private networks, where a Home Assistant usually is, but not this machine
// or link-local addresses unless WEBHOOK_ALLOW lists them.
func (c *Config) WebhookReach() outbound.Policy {
	return outbound.Policy{Private: true, Also: c.WebhookAllow}
}

func (c *Config) IsProxyMode() bool {
	return c.ProxyURL != ""
}

// IsSetupMode reports whether the first-boot setup portal is active.
func (c *Config) IsSetupMode() bool {
	return c.setupMode.Load()
}

// SetSetupMode toggles the in-memory setup flag atomically.
func (c *Config) SetSetupMode(v bool) {
	c.setupMode.Store(v)
}

// minJWTSecret is the shortest JWT_SECRET that goes without a warning, the
// length of the ones loadOrCreateSecret accepts from its file.
const minJWTSecret = 32

func New() *Config {
	dataDir := envOrDefault("DATA_DIR", "/var/lib/babytracker")

	// Demo mode is frontend-only — there's no DB and nothing to sign or
	// encrypt, so skip the JWT-secret file handling entirely. Without this
	// guard we'd emit a scary "permission denied" warning whenever someone
	// runs `DEMO_MODE=true go run` without a writable /var/lib/babytracker.
	demoMode := os.Getenv("DEMO_MODE") == "true"
	jwtSecret := os.Getenv("JWT_SECRET")
	if !demoMode && (jwtSecret == "" || jwtSecret == "change-me-in-production") {
		jwtSecret = loadOrCreateSecret(dataDir)
	} else if !demoMode && len(jwtSecret) < minJWTSecret {
		slog.Warn("JWT_SECRET is short: it signs every session and is the key stored credentials are encrypted with",
			"length", len(jwtSecret), "hint", "use at least 32 random characters, e.g. `openssl rand -hex 32`, or leave it unset to have one generated")
	}

	databaseURL := escapeUserinfoAt(envOrDefault("DATABASE_URL", "postgres://babytracker:babytracker@localhost:5432/babytracker?sslmode=prefer"))
	warnIfInsecureDatabaseURL(databaseURL)

	c := &Config{
		Port:            envOrDefault("PORT", "443"),
		DataDir:         dataDir,
		DatabaseURL:     databaseURL,
		JWTSecret:       jwtSecret,
		UnitSystem:      envOrDefault("UNIT_SYSTEM", "metric"),
		RefreshInterval: 30,
		DemoMode:        os.Getenv("DEMO_MODE") == "true",
		ProxyURL:        os.Getenv("BABYTRACKER_PROXY_URL"),
		MediaPath:       os.Getenv("MEDIA_PATH"),
		TLSCert:         os.Getenv("TLS_CERT"),
		TLSKey:          os.Getenv("TLS_KEY"),
		TLSDomain:       os.Getenv("TLS_DOMAIN"),
		CertsDir:        envOrDefault("CERTS_DIR", filepath.Join(dataDir, "certs")),
		TLSEnabled:      os.Getenv("TLS_ENABLED") != "false", // default true
		ACMEDNSProvider: os.Getenv("ACME_DNS_PROVIDER"),
		ACMEEmail:       os.Getenv("ACME_EMAIL"),
		ACMEManageA:     os.Getenv("ACME_MANAGE_A") != "false", // default true
		ACMEIP:          os.Getenv("ACME_IP"),
		BackupLocalRoots: parseBackupLocalRoots(dataDir, os.Getenv("BACKUP_LOCAL_ROOTS")),
		OIDC:             oidcFromEnv(),
	}
	c.KeepDatabaseSuperuser = os.Getenv("DATABASE_KEEP_SUPERUSER") == "true"
	c.TrustedProxies = os.Getenv("TRUSTED_PROXIES")
	allow, err := outbound.ParseAllow(os.Getenv("WEBHOOK_ALLOW"))
	if err != nil {
		slog.Error("WEBHOOK_ALLOW: leaving out what could not be read", "error", err)
	}
	c.WebhookAllow = allow
	c.setupMode.Store(fileExists(filepath.Join(dataDir, ".needs-setup")))
	return c
}

// escapeUserinfoAt percent-encodes every "@" in a postgres:// URL's userinfo
// except the one that ends it. Since 5.11, pgx parses URLs the way libpq
// does, ending the userinfo at the first "@"; net/url, which pgx used before
// and migrations and backups still use, ends it at the last. docker-compose
// builds DATABASE_URL from POSTGRES_PASSWORD unencoded, so a password with an
// "@" in it connected before 5.11 and afterwards sent the rest of the password
// to DNS as the host name. Encoded, every parser reads the same credentials.
func escapeUserinfoAt(raw string) string {
	scheme := "postgres://"
	rest, ok := strings.CutPrefix(raw, scheme)
	if !ok {
		scheme = "postgresql://"
		if rest, ok = strings.CutPrefix(raw, scheme); !ok {
			return raw
		}
	}
	authEnd := strings.IndexAny(rest, "/?")
	if authEnd < 0 {
		authEnd = len(rest)
	}
	last := strings.LastIndex(rest[:authEnd], "@")
	if last < 0 || !strings.Contains(rest[:last], "@") {
		return raw
	}
	return scheme + strings.ReplaceAll(rest[:last], "@", "%40") + rest[last:]
}

// warnIfInsecureDatabaseURL logs a warning when the DATABASE_URL points at a
// non-loopback host with an sslmode that can fall back to plaintext (disable,
// allow, prefer). Prefer is fine for a sibling docker container on a private
// network but dangerous for a WAN-facing DB — the driver silently downgrades
// when the server doesn't advertise TLS. We don't refuse to start (self-hosted
// admins sometimes know what they're doing), but we want the warning in logs.
func warnIfInsecureDatabaseURL(raw string) {
	u, err := url.Parse(raw)
	if err != nil {
		return
	}
	host := u.Hostname()
	// Unix socket DSNs put the socket path in the `host` query param rather
	// than the URL host — always considered local.
	if host == "" || u.Query().Get("host") != "" {
		return
	}
	mode := strings.ToLower(u.Query().Get("sslmode"))
	if mode != "disable" && mode != "allow" && mode != "prefer" && mode != "" {
		return // require / verify-ca / verify-full
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return
	}
	if host == "localhost" || host == "db" { // common docker-compose service name
		return
	}
	slog.Warn("DATABASE_URL may fall back to plaintext over the network",
		"host", host, "sslmode", mode,
		"hint", "use sslmode=verify-full with a CA bundle for remote databases")
}

// parseBackupLocalRoots returns the allow-list of filesystem roots a Local
// destination may point into. The default backups directory is always
// included; BACKUP_LOCAL_ROOTS (colon-separated) appends extras — typically
// an operator would set it to something like "/mnt/usb:/mnt/nas".
func parseBackupLocalRoots(dataDir, extra string) []string {
	roots := []string{filepath.Join(dataDir, "backups")}
	for _, p := range strings.Split(extra, ":") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		roots = append(roots, p)
	}
	return roots
}

// loadOrCreateSecret reads the JWT secret from a file in the data directory.
// If the file doesn't exist, it generates a new secret and saves it.
// This ensures sessions survive server restarts without requiring an env var.
func loadOrCreateSecret(dataDir string) string {
	secretPath := filepath.Join(dataDir, ".jwt_secret")

	if data, err := os.ReadFile(secretPath); err == nil {
		secret := string(data)
		if len(secret) >= 32 {
			return secret
		}
	}

	// Generate and persist a new secret
	secret := generateRandomSecret()
	os.MkdirAll(dataDir, 0700)
	if err := os.WriteFile(secretPath, []byte(secret), 0600); err != nil {
		slog.Warn("could not persist JWT secret to file, sessions will not survive restart", "error", err)
	} else {
		slog.Info("generated and saved JWT secret", "path", secretPath)
	}
	return secret
}

func generateRandomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("failed to generate random secret: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func (c *Config) PhotosDir() string {
	// When HA media path is configured, store photos there so they
	// appear in HA's media browser and are included in HA backups.
	if c.MediaPath != "" {
		return c.MediaPath
	}
	return filepath.Join(c.DataDir, "photos")
}

func (c *Config) BackupsDir() string {
	return filepath.Join(c.DataDir, "backups")
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
