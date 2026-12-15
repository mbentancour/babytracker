package database

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// managedRoleComment marks a role as created by RuntimeURL. A role of the
// same name without it belongs to someone else and is left alone.
const managedRoleComment = "BabyTracker runtime role, managed by the server"

// errKeepConfiguredRole is wrapped by the reasons for which RuntimeURL keeps
// using the configured superuser without that being a failure.
var errKeepConfiguredRole = errors.New("keeping the configured database role")

// RuntimeURL returns the connection URL the server should work with.
//
// Everything the server does in PostgreSQL stays inside its own database, and
// a restore replays SQL from a backup file with the privileges of the server's
// role. A superuser is far more than that needs: it can read and write files
// and start programs on the database host. Some installations nevertheless
// configure one, because the role the official PostgreSQL image creates from
// POSTGRES_USER is a superuser.
//
// When databaseURL signs in as a superuser, RuntimeURL therefore creates (or
// updates) the login role "<database>_app" without any special attribute,
// hands it the public schema and what is in it, and returns a URL that signs
// in as that role. Its password is derived from secret, so nothing new has to
// be stored or configured. The superuser is only used again at the next start.
//
// The configured URL is returned unchanged when it is not a superuser, and,
// with a warning, whenever the unprivileged role cannot be set up or used.
func RuntimeURL(ctx context.Context, databaseURL, secret string) string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	runtimeURL, role, err := runtimeURL(ctx, databaseURL, secret)
	switch {
	case err != nil:
		slog.Warn("DATABASE_URL signs in as a PostgreSQL superuser and the unprivileged runtime role could not be used; "+
			"continuing as the superuser", "reason", err)
		return databaseURL
	case role != "":
		slog.Info("DATABASE_URL signs in as a PostgreSQL superuser; working as an unprivileged role instead", "role", role)
	}
	return runtimeURL
}

func runtimeURL(ctx context.Context, databaseURL, secret string) (string, string, error) {
	u, err := url.Parse(databaseURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return databaseURL, "", nil
	}
	admin, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		// Not this function's error to report: the caller connects next.
		return databaseURL, "", nil
	}
	defer admin.Close(context.WithoutCancel(ctx))

	var superuser bool
	var database string
	err = admin.QueryRow(ctx,
		`SELECT r.rolsuper, current_database() FROM pg_roles r WHERE r.rolname = current_user`).Scan(&superuser, &database)
	if err != nil {
		return "", "", fmt.Errorf("inspect the configured role: %w", err)
	}
	if !superuser {
		return databaseURL, "", nil
	}

	role := database + "_app"
	if len(role) > 63 {
		return "", "", fmt.Errorf("%w: the database name is too long to derive a role name from", errKeepConfiguredRole)
	}
	if secret == "" {
		return "", "", fmt.Errorf("%w: there is no server secret to derive the role's password from", errKeepConfiguredRole)
	}
	if err := dedicatedDatabase(ctx, admin); err != nil {
		return "", "", err
	}

	password := rolePassword(secret, role)
	created, err := ensureRole(ctx, admin, role, password)
	if err != nil {
		return "", "", err
	}

	u.User = url.UserPassword(role, password)
	appURL := u.String()
	if err := canSignIn(ctx, appURL); err != nil {
		if created {
			// Nothing has been handed to it yet.
			_, _ = admin.Exec(ctx, `DROP ROLE IF EXISTS `+pgx.Identifier{role}.Sanitize())
		}
		return "", "", fmt.Errorf("role %q cannot sign in: %w", role, err)
	}
	if err := handOver(ctx, admin, database, role); err != nil {
		return "", "", err
	}
	return appURL, role, nil
}

// dedicatedDatabase checks that the database holds nothing but the server's
// own public schema. With other schemas or extensions in it, backups taken as
// the unprivileged role could miss or fail on objects it has no rights to.
func dedicatedDatabase(ctx context.Context, conn *pgx.Conn) error {
	var schemas, extensions int
	err := conn.QueryRow(ctx, `
		SELECT
		  (SELECT count(*) FROM pg_namespace
		    WHERE nspname <> 'public' AND nspname <> 'information_schema' AND nspname !~ '^pg_'),
		  (SELECT count(*) FROM pg_extension WHERE extname <> 'plpgsql')`).Scan(&schemas, &extensions)
	if err != nil {
		return fmt.Errorf("inspect the database: %w", err)
	}
	if schemas > 0 || extensions > 0 {
		return fmt.Errorf("%w: the database holds other schemas or extensions", errKeepConfiguredRole)
	}
	return nil
}

// ensureRole creates the runtime role or brings an existing one back to its
// intended state. It reports whether the role was created by this call.
func ensureRole(ctx context.Context, conn *pgx.Conn, role, password string) (bool, error) {
	verifier, err := scramVerifier(password)
	if err != nil {
		return false, err
	}
	// The password never travels in clear text: PostgreSQL stores a SCRAM
	// verifier as it is given.
	attributes := ` LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD ` + quoteLiteral(verifier)
	name := pgx.Identifier{role}.Sanitize()

	var comment string
	err = conn.QueryRow(ctx,
		`SELECT coalesce(shobj_description(oid, 'pg_authid'), '') FROM pg_roles WHERE rolname = $1`, role).Scan(&comment)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if _, err := conn.Exec(ctx, `CREATE ROLE `+name+attributes); err != nil {
			return false, fmt.Errorf("create role %q: %w", role, err)
		}
		if _, err := conn.Exec(ctx, `COMMENT ON ROLE `+name+` IS `+quoteLiteral(managedRoleComment)); err != nil {
			_, _ = conn.Exec(ctx, `DROP ROLE IF EXISTS `+name)
			return false, fmt.Errorf("mark role %q: %w", role, err)
		}
		return true, nil
	case err != nil:
		return false, fmt.Errorf("look up role %q: %w", role, err)
	case comment != managedRoleComment:
		return false, fmt.Errorf("%w: a role named %q exists and was not created by BabyTracker", errKeepConfiguredRole, role)
	}
	if _, err := conn.Exec(ctx, `ALTER ROLE `+name+attributes); err != nil {
		return false, fmt.Errorf("update role %q: %w", role, err)
	}
	return false, nil
}

func canSignIn(ctx context.Context, appURL string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, appURL)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	var one int
	return conn.QueryRow(ctx, `SELECT 1`).Scan(&one)
}

// handOver makes role the owner of the public schema and of the tables,
// sequences, views, types and routines in it, and lets it create schemas in
// the database, which a restore needs. Running it again changes nothing.
func handOver(ctx context.Context, conn *pgx.Conn, database, role string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))

	// One server at a time, should several start together.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('babytracker runtime role'))`); err != nil {
		return err
	}
	// regprocedure prints schema-qualified names with this search path.
	if _, err := tx.Exec(ctx, `SET LOCAL search_path = pg_catalog`); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
		WITH app AS (SELECT oid FROM pg_roles WHERE rolname = $1),
		     pub AS (SELECT oid FROM pg_namespace WHERE nspname = 'public')
		SELECT 'SCHEMA', 'public'
		  FROM pg_namespace n, app
		 WHERE n.nspname = 'public' AND n.nspowner <> app.oid
		UNION ALL
		SELECT CASE c.relkind WHEN 'S' THEN 'SEQUENCE' WHEN 'v' THEN 'VIEW'
		                      WHEN 'm' THEN 'MATERIALIZED VIEW' WHEN 'f' THEN 'FOREIGN TABLE'
		                      ELSE 'TABLE' END,
		       quote_ident('public') || '.' || quote_ident(c.relname)
		  FROM pg_class c, app, pub
		 WHERE c.relnamespace = pub.oid AND c.relowner <> app.oid
		   AND c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
		   -- A sequence that belongs to a column follows its table.
		   AND NOT (c.relkind = 'S' AND EXISTS (
		         SELECT 1 FROM pg_depend d
		          WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype IN ('a', 'i')))
		UNION ALL
		SELECT CASE t.typtype WHEN 'd' THEN 'DOMAIN' ELSE 'TYPE' END,
		       quote_ident('public') || '.' || quote_ident(t.typname)
		  FROM pg_type t, app, pub
		 WHERE t.typnamespace = pub.oid AND t.typowner <> app.oid
		   AND (t.typtype IN ('e', 'd', 'r')
		        OR (t.typtype = 'c' AND (SELECT relkind FROM pg_class WHERE oid = t.typrelid) = 'c'))
		UNION ALL
		SELECT 'ROUTINE', p.oid::regprocedure::text
		  FROM pg_proc p, app, pub
		 WHERE p.pronamespace = pub.oid AND p.proowner <> app.oid`, role)
	if err != nil {
		return fmt.Errorf("list objects to hand over: %w", err)
	}
	objects, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) ([2]string, error) {
		var kind, name string
		err := row.Scan(&kind, &name)
		return [2]string{kind, name}, err
	})
	if err != nil {
		return fmt.Errorf("list objects to hand over: %w", err)
	}

	owner := pgx.Identifier{role}.Sanitize()
	for _, o := range objects {
		if _, err := tx.Exec(ctx, `ALTER `+o[0]+` `+o[1]+` OWNER TO `+owner); err != nil {
			return fmt.Errorf("hand over %s %s: %w", strings.ToLower(o[0]), o[1], err)
		}
	}
	grant := `GRANT CREATE, CONNECT, TEMPORARY ON DATABASE ` + pgx.Identifier{database}.Sanitize() + ` TO ` + owner
	if _, err := tx.Exec(ctx, grant); err != nil {
		return fmt.Errorf("grant database privileges: %w", err)
	}
	return tx.Commit(ctx)
}

// rolePassword derives the runtime role's password from the server secret.
func rolePassword(secret, role string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("babytracker database role\x00" + role))
	return hex.EncodeToString(mac.Sum(nil))
}

// scramVerifier returns the SCRAM-SHA-256 verifier PostgreSQL stores for a
// password (RFC 5803 layout, as produced by libpq's PQencryptPasswordConn).
func scramVerifier(password string) (string, error) {
	const iterations = 4096
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", err
	}
	clientKey := hmacSHA256(salted, "Client Key")
	storedKey := sha256.Sum256(clientKey)
	serverKey := hmacSHA256(salted, "Server Key")
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", iterations, b64(salt), b64(storedKey[:]), b64(serverKey)), nil
}

func hmacSHA256(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return mac.Sum(nil)
}

// quoteLiteral quotes s as an SQL string constant in escape-string form, which
// does not depend on the server's standard_conforming_strings setting.
func quoteLiteral(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `''`)
	return `E'` + s + `'`
}
