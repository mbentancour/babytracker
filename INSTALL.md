# BabyTracker Installation Guide

## 1. Raspberry Pi Appliance (recommended for non-technical users)

The simplest way to run BabyTracker. Download a pre-built image, flash it, and go.

**Supported hardware:** Raspberry Pi Zero 2W, Pi 3B+, Pi 4, Pi 5 (all 64-bit).

### Steps

1. Download the latest `.img.xz` from [GitHub Releases](https://github.com/mbentancour/babytracker/releases).
2. Flash to an SD card using [Raspberry Pi Imager](https://www.raspberrypi.com/software/) or [balenaEtcher](https://etcher.balena.io/).
3. Insert the SD card into your Pi and power it on.
4. On your phone, connect to the **BabyTracker-Setup** Wi-Fi hotspot.
5. Follow the setup wizard to connect the Pi to your home Wi-Fi network.
6. Once connected, visit **https://babytracker.local** in your browser to create your account.

### Notes

- SSH is disabled by default.
- Automatic security updates are enabled.
- A self-signed TLS certificate is generated on first boot (your browser will show a certificate warning -- this is expected).

---

## 2. Home Assistant Add-on

Two modes are available: **Local** and **External**.

### Local (recommended)

Runs BabyTracker and PostgreSQL inside a single Home Assistant add-on container.

1. Add the BabyTracker repository to your Home Assistant instance by clicking this button and confirming:

   [![Add repository to Home Assistant](https://my.home-assistant.io/badges/supervisor_add_addon_repository.svg)](https://my.home-assistant.io/redirect/supervisor_add_addon_repository/?repository_url=https%3A%2F%2Fgithub.com%2Fmbentancour%2Fbabytracker)

   Or add it manually: go to **Settings > Add-ons > Add-on Store**, click the three-dot menu, select **Repositories**, and add `https://github.com/mbentancour/babytracker`.
2. Find and install the **BabyTracker** add-on in the Add-on Store.
3. Start the add-on. PostgreSQL runs inside the container automatically.
4. Access BabyTracker via the HA sidebar (ingress).

Data is persisted in the `/data/` volume managed by Home Assistant.

**Add-on configuration options:**

| Option | Default | Description |
|--------|---------|-------------|
| `unit_system` | `metric` | `metric` or `imperial` |
| `demo_mode` | `false` | Skip authentication (for demos) |
| `media_path` | (empty) | Path to HA media directory for photos |

> Backup schedules are now configured per-destination from the UI (Settings → Data → Backup destinations), not via add-on options.

> **Session persistence in the HA iframe:** Home Assistant loads add-ons in
> an iframe, which makes cookies unreliable in some browsers (Firefox ETP,
> Safari ITP). BabyTracker detects when it's running behind HA ingress
> (`SUPERVISOR_TOKEN` env var) and persists the access token to
> `localStorage` so sessions survive reloads without a silent logout. On
> non-HA deployments the token is kept in memory only and relies on the
> refresh cookie, which works fine there.

### External (proxy to existing instance)

Use this if you already have BabyTracker running elsewhere and want HA ingress access.

1. Install the BabyTracker add-on as above.
2. In the add-on configuration, set `mode` to `external`.
3. Set `external_url` to your existing BabyTracker instance URL (e.g., `https://192.168.1.50`).
4. Start the add-on. It proxies all requests to your external instance.

### Home Assistant integration (sensors, events, services)

If you want per-child sensors, event triggers (new feeding, new sleep, etc.),
and services to log activities from automations, install the separate
integration:

- Repo: [github.com/mbentancour/babytracker-homeassistant](https://github.com/mbentancour/babytracker-homeassistant)
- Install via HACS (Custom Repositories → Integration) or manually copy
  `custom_components/babytracker/` to your HA `config/` directory.

The integration connects to any running BabyTracker instance (add-on, Pi
image, Docker, or remote) using an API token created in BabyTracker →
Settings → Integrations → API Tokens.

> HACS doesn't manage Home Assistant add-ons, which is why the integration
> lives in a separate repository.

---

## 3. Proxmox (LXC or VM)

Run BabyTracker on a Proxmox hypervisor as a lightweight LXC container or a full VM.

### LXC Container

SSH into your Proxmox host, download the install script and run it:

```bash
wget https://raw.githubusercontent.com/mbentancour/babytracker/main/deploy/proxmox/lxc/install.sh
bash install.sh
```

The script runs as root on the Proxmox host, so read it before running it. It downloads the pre-built LXC template from GitHub Releases, checks it against the release's checksum, creates a container, and starts it. First boot initializes PostgreSQL, generates a TLS certificate, and starts BabyTracker.

Optional environment variables to customize the container:

| Variable | Default | Description |
|----------|---------|-------------|
| `BT_VMID` | (next available) | Container ID |
| `BT_STORAGE` | `local-lvm` | Storage pool |
| `BT_BRIDGE` | `vmbr0` | Network bridge |
| `BT_MEMORY` | `1024` | Memory in MB |
| `BT_CORES` | `2` | CPU cores |
| `BT_DISK` | `4` | Disk size in GB |
| `BT_VERSION` | `latest` | Release tag to download |

Example with custom settings:

```bash
BT_VMID=200 BT_MEMORY=2048 bash install.sh
```

### VM (Packer)

For a full VM, use the Packer template with the `proxmox-clone` builder. See [deploy/proxmox/README.md](deploy/proxmox/README.md) for prerequisites and instructions.

---

## 4. Kubernetes (Helm)

A Helm chart is included for deploying to Kubernetes clusters.

```bash
git clone https://github.com/mbentancour/babytracker.git
cd babytracker

helm install babytracker ./deploy/helm/babytracker \
  --set secrets.postgresPassword=$(openssl rand -base64 32)
```

The chart deploys:

- BabyTracker app (1 replica, `Recreate` strategy — uses local volumes)
- PostgreSQL 18 StatefulSet (optional, bundled by default)
- Services and PVCs

See [deploy/helm/babytracker/README.md](deploy/helm/babytracker/README.md) for the full configuration reference (TLS modes, external database, ingress setup).

---

## 5. Docker Compose (recommended for servers)

A `docker-compose.yml` is included in the repository.

```bash
git clone https://github.com/mbentancour/babytracker.git
cd babytracker

# The database needs a password, in the .env file next to the compose file
echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)" > deploy/docker/.env

docker compose -f deploy/docker/docker-compose.yml up -d
```

This starts two containers: the BabyTracker app and PostgreSQL 18.

- Default port: **443** (HTTPS)
- The database is kept in the `pgdata` volume, and the app's data directory (photos, local backups, certificates, the generated JWT secret) in the `appdata` volume.

Compose looks for `.env` in the directory of the compose file, so here it is `deploy/docker/.env`; a `.env` in the repository root is not read. Keep the file: the database takes its password when it is first created, and every later `docker compose` command reads it.

`JWT_SECRET` can stay unset: the app creates one and keeps it in `appdata`. To set your own, put it in the `.env` file next to the compose file, so that every start uses the same one.

### Moving an existing installation onto the `appdata` volume

Started from a compose file without the `appdata` volume, the app keeps its data directory inside the container, where it is lost when the container is recreated. Copy it into the volume before the app first starts on it:

```bash
# Stop the app and copy its data directory out of the old container
docker compose -f deploy/docker/docker-compose.yml stop app
docker compose -f deploy/docker/docker-compose.yml cp app:/var/lib/babytracker - > babytracker-data.tar

# Get the new version, and unpack the copy into its volume
git pull
docker compose -f deploy/docker/docker-compose.yml build --pull
docker compose -f deploy/docker/docker-compose.yml run --rm --no-deps -T --entrypoint tar app -xf - -C /var/lib < babytracker-data.tar

# Start it
docker compose -f deploy/docker/docker-compose.yml up -d
```

`babytracker-data.tar` holds the JWT secret and the certificate's key: delete it once the photos show up in the app.

### Environment variables

The compose file takes these from `deploy/docker/.env`:

`POSTGRES_PASSWORD` (required), `POSTGRES_USER`, `POSTGRES_DB`, `DATABASE_URL`, `JWT_SECRET`, `UNIT_SYSTEM`, `DEMO_MODE`

Any other setting goes under `environment` in the compose file. See the [Configuration Reference](#7-configuration-reference) for the full list.

---

## 6. Manual Installation (for developers)

### Prerequisites

- Go 1.26+
- Node.js 22+
- PostgreSQL 17 or 18

### Steps

```bash
# Clone the repository
git clone https://github.com/mbentancour/babytracker.git
cd babytracker

# Build the frontend
cd frontend && npm ci && npm run build && cd ..

# Copy built assets to the embed directory
cp -r frontend/dist/* internal/router/static/

# Build the Go binary
go build -o babytracker ./cmd/babytracker/

# Create the database
createdb babytracker

# Run
DATABASE_URL="postgres://localhost/babytracker?sslmode=disable" ./babytracker
```

BabyTracker will be available at `https://localhost`.

---

## 7. Configuration Reference

All configuration is done through environment variables.

| Variable | Default | Description |
|----------|---------|-------------|
| `PORT` | `443` | HTTPS listen port |
| `DATA_DIR` | `/var/lib/babytracker` | Directory for photos, backups, the JWT secret and the first-run marker (`.initialized`). Registration and the first-boot restore are only open until that marker exists; delete it to run first-time setup again on an empty database. |
| `DATABASE_URL` | `postgres://babytracker:babytracker@localhost:5432/babytracker?sslmode=disable` | PostgreSQL connection string |
| `DATABASE_KEEP_SUPERUSER` | `false` | When `DATABASE_URL` signs in as a PostgreSQL superuser (the role the official image creates from `POSTGRES_USER` is one), BabyTracker creates the unprivileged role `<database>_app` at startup, makes it the owner of the `public` schema and its contents, and does all its work as that role. Set to `true` to keep working as the superuser. |
| `JWT_SECRET` | (auto-generated) | Signs sessions, and is the key stored credentials are encrypted with. If not set, one is created and kept in `DATA_DIR/.jwt_secret`. When you set it, use at least 32 random characters (`openssl rand -hex 32`); a shorter one is warned about at startup. |
| `UNIT_SYSTEM` | `metric` | `metric` or `imperial` |
| `DEMO_MODE` | `false` | Skip authentication (for demos) |
| `TLS_CERT` | (empty) | Path to TLS certificate file |
| `TLS_KEY` | (empty) | Path to TLS private key file |
| `TLS_DOMAIN` | (empty) | Domain for Let's Encrypt autocert |
| `ACME_DNS_PROVIDER` | (empty) | DNS provider for DNS-01 challenge: `cloudflare`, `route53`, `duckdns`, `namecheap`, `simply` |
| `ACME_EMAIL` | `admin@{TLS_DOMAIN}` | Email for Let's Encrypt account (expiry notifications) |
| `ACME_MANAGE_A` | `true` | Automatically create/update the DNS A record for the domain |
| `ACME_IP` | (auto-detect) | IP for the A record. Empty = server's LAN IP. Set to public IP for external access. |
| `CERTS_DIR` | `{DATA_DIR}/certs` | Autocert cache directory |
| `MEDIA_PATH` | (empty) | External photo directory (used with HA media) |
| `BABYTRACKER_PROXY_URL` | (empty) | Proxy mode: forward all requests to this URL |
| `BACKUP_LOCAL_ROOTS` | (empty) | Colon-separated list of extra filesystem roots a Local backup destination may resolve into. `{DATA_DIR}/backups` is always allowed. Example: `/mnt/usb:/mnt/nas`. |
| `TRUSTED_PROXIES` | (private addresses) | The reverse proxies in front of BabyTracker: comma-separated IP addresses or CIDR ranges, or `none`. `X-Forwarded-Proto` and `X-Forwarded-Host` only count on connections from them. Unset, that is every loopback, private or link-local address. With the proxies listed, sign-in limits also tell the clients behind them apart, by the address the proxy reports in `X-Forwarded-For`; list only the proxies, not the networks their clients are on. |
| `WEBHOOK_ALLOW` | (empty) | Comma-separated IP addresses or CIDR ranges that webhooks may be delivered to besides public and private-network addresses. Loopback and link-local addresses get no deliveries unless listed, e.g. `127.0.0.1` for a receiver on the same host. |
| `BABYTRACKER_HSTS_PRELOAD` | `false` | When `true` and the request arrived over TLS, append `preload` to the HSTS header. Only enable if you've registered the domain at [hstspreload.org](https://hstspreload.org) — it's a long-lived commitment. |
| `OIDC_ISSUER_URL` | (empty) | OpenID Connect issuer. Together with `OIDC_CLIENT_ID`, enables "Sign in with …". See [Single sign-on (OIDC)](#11-single-sign-on-oidc). |
| `OIDC_CLIENT_ID` | (empty) | OAuth2 client ID registered at the provider |
| `OIDC_CLIENT_SECRET` | (empty) | Client secret. Leave empty for a public client (PKCE only). |
| `OIDC_REDIRECT_URL` | (derived) | Callback URL, `https://<host>/api/auth/oidc/callback`. Derived from the request (`X-Forwarded-Proto`/`X-Forwarded-Host`) when empty; set it explicitly behind a proxy. |
| `OIDC_SCOPES` | `openid profile email groups` | Requested scopes; `openid` is always added |
| `OIDC_PROVIDER_NAME` | `SSO` | Label on the sign-in button |
| `OIDC_AUTO_PROVISION` | `false` | Create an account on first OIDC sign-in |
| `OIDC_ADMIN_GROUP` | (empty) | Group whose members are admins; checked on every OIDC sign-in |
| `OIDC_ALLOWED_GROUPS` | (empty) | Comma-separated groups; when set, only their members may sign in via OIDC |
| `OIDC_DISABLE_PASSWORD_LOGIN` | `false` | Hide the password form and refuse password sign-in/registration (only while OIDC is enabled) |

---

## 8. Updating

**Raspberry Pi image:** Re-flashing replaces the entire SD card and **wipes all user data**. Before re-flashing, take a backup from **Settings → Data → Backups** (push it to a Local destination on a USB stick, or a WebDAV destination like Nextcloud). Flash the new image, go through first-boot setup, then restore from that backup on the first-boot screen.

> Automated unattended-upgrades handle security patches on the running system, so reflashing is only required for major version upgrades of BabyTracker itself.

**Home Assistant add-on:** Update through the HA UI (**Settings > Add-ons > BabyTracker > Update**).

**Docker Compose:** (an installation without the `appdata` volume: [move its data onto it](#moving-an-existing-installation-onto-the-appdata-volume) instead)

```bash
git pull
docker compose -f deploy/docker/docker-compose.yml build --pull
docker compose -f deploy/docker/docker-compose.yml up -d
```

`build --pull` also fetches the current base images, and with them the Go toolchain and system packages the app is built on.

**Manual:** Pull the latest code, rebuild the frontend and Go binary, then restart the process.

---

## 9. Backups

> **Default PostgreSQL version by install mode:**
> - Docker Compose + Home Assistant add-on: **PG 18** (Alpine 3.23 / `postgres:18-alpine`)
> - Raspberry Pi appliance: **PG 17** (Debian Trixie's default meta-package)
>
> The gap exists because Debian Trixie doesn't ship PG 18 in its main archive yet. Backups are portable across the gap — the restore path filters incompatible `SET` statements from newer-client dumps and drops-then-recreates the schema in a single transaction, so a PG 18 dump restores cleanly onto PG 17 (and vice versa).

Backups are configured per-destination from **Settings > Data > Backup destinations** in the BabyTracker UI. Each destination has its own cron schedule, retention count, and optional AES-256-GCM encryption.

- A fresh install ships with a default **Local** destination at `{DATA_DIR}/backups/` running daily at 03:00, keeping the last 7.
- Add additional destinations for redundancy: another local path (USB, NFS mount), or a WebDAV server (Nextcloud, ownCloud, Synology, Infomaniak kDrive, etc.).
- Backups include a full database dump and all photos, packaged as a `.tar.gz` (or `.tar.gz.enc` when encrypted).
- The dump uses `pg_dump --clean --if-exists --no-owner --no-privileges`. A restore checks the whole archive first, then drops, recreates and refills the `public` schema in one transaction (`psql --single-transaction` with `ON_ERROR_STOP=1`), so a restore that fails leaves the database as it was. Photos are written once the database is in place.
- The dump is replayed in psql's restricted mode, which keeps a backup file from running commands on the server. This needs `psql` 17.6, 16.10, 15.14, 14.19, 13.22 or later; an older client refuses the restore.
- A restore replaces every account and signs out all sessions. Only restore backups you trust.
- Destination passwords and access keys, saved backup passphrases, DNS provider credentials and webhook secrets are stored encrypted with a key derived from `JWT_SECRET`, which is not part of a backup. Restored onto an installation with a different `JWT_SECRET` they cannot be read and have to be entered again: until then backups to such a destination fail or are skipped, and such a webhook gets no deliveries (remove and re-add the Home Assistant integration to register a new one). Bringing `DATA_DIR/.jwt_secret` along with the backup avoids this.
- Restore options: from any configured destination, by uploading a file in the UI, or — on a brand-new install — from the first-boot screen (no admin account needed beforehand; sign in with the credentials from the backup).
- WebDAV note for Nextcloud: use `https://your-nextcloud/remote.php/dav/files/USERNAME/` and a Nextcloud **app password**, not your login password (Settings → Personal → Security → Devices & sessions). 2FA-enabled accounts will not authenticate with the login password at all.
- `pg_dump` and `psql` major versions should match the running PostgreSQL server. Mismatches (e.g. PG 17 client tools against a PG 16 server) can emit `SET` statements the server doesn't know — the restorer transparently filters known-incompatible ones, but matching versions avoids the issue entirely.
- Database credentials are passed to `pg_dump` / `psql` via the `PGHOST`/`PGPORT`/`PGUSER`/`PGPASSWORD`/`PGDATABASE`/`PGSSLMODE` environment variables (parsed once from `DATABASE_URL`), **not** on the command line. This keeps the password out of `/proc/<pid>/cmdline`, which is world-readable on Linux.
- The on-disk format for encrypted backups is versioned at `0x02`. The format includes per-chunk ordering and end-of-stream binding in the AES-GCM AAD so truncation and reordering attacks against stored archives are detected on restore. There is no backwards-compatibility path: if you have archives from an older build, decrypt them on that build and re-encrypt once upgraded.

---

## 10. HTTPS / TLS

### Self-signed (default on Pi image)

A self-signed certificate is generated on first boot. Access BabyTracker at `https://babytracker.local`. Your browser will show a certificate warning -- accept it to proceed.

### Let's Encrypt with DNS-01 (recommended)

Get a valid TLS certificate using DNS validation. This works behind NAT on a private network — no port forwarding is needed for the certificate itself.

BabyTracker will:
1. Create/update a DNS **A record** pointing your domain to this server's IP (auto-detected or manually specified)
2. Create a DNS **TXT record** for the ACME DNS-01 challenge
3. Obtain and cache a Let's Encrypt certificate
4. Renew it automatically 30 days before expiry

**DNS A record behavior:** By default, BabyTracker sets the A record to your server's LAN IP. This means the domain resolves to your server on your local network — browsers on the same network can access it at `https://baby.example.com` with a valid certificate and no warnings.

**External access:** If you want to access BabyTracker from outside your network, set `ACME_IP` to your **public** IP address (or use the Settings UI) and forward **port 443** on your router to the server. Without port forwarding, the domain will only work from within your LAN.

Set `TLS_DOMAIN`, `ACME_DNS_PROVIDER`, and the provider's credentials:

**Cloudflare:**

```bash
TLS_DOMAIN=baby.example.com
ACME_DNS_PROVIDER=cloudflare
CF_DNS_API_TOKEN=your-api-token      # Zone:DNS:Edit permission
```

**Route53 (AWS):**

```bash
TLS_DOMAIN=baby.example.com
ACME_DNS_PROVIDER=route53
AWS_ACCESS_KEY_ID=...
AWS_SECRET_ACCESS_KEY=...
AWS_HOSTED_ZONE_ID=Z1234567890       # optional, speeds up lookup
```

**DuckDNS:**

```bash
TLS_DOMAIN=yourname.duckdns.org
ACME_DNS_PROVIDER=duckdns
DUCKDNS_TOKEN=your-token
```

**Namecheap:**

```bash
TLS_DOMAIN=baby.example.com
ACME_DNS_PROVIDER=namecheap
NAMECHEAP_API_USER=your-username
NAMECHEAP_API_KEY=your-api-key
```

**Simply.com:**

```bash
TLS_DOMAIN=baby.example.com
ACME_DNS_PROVIDER=simply
SIMPLY_ACCOUNT_NAME=your-account
SIMPLY_API_KEY=your-api-key
```

**Additional options:**

| Variable | Default | Description |
|----------|---------|-------------|
| `ACME_MANAGE_A` | `true` | Set to `false` to skip A record management (if you manage DNS records yourself) |
| `ACME_IP` | (auto-detect) | IP address for the A record. Auto-detects LAN IP if empty. Set to your public IP for external access. |

Certificates are cached in `CERTS_DIR` and renewed automatically 30 days before expiry. The server starts immediately with a self-signed certificate while the Let's Encrypt cert is obtained in the background — if ACME fails, the server stays up and you can fix the configuration in Settings.

### Let's Encrypt with HTTP-01

If your server is publicly reachable on port 443:

1. Create a DNS A record pointing to your server's public IP.
2. Forward port **443** on your router to the device.
3. Set `TLS_DOMAIN` to your domain (without `ACME_DNS_PROVIDER`).

BabyTracker will use the HTTP-01 challenge on port 80 to validate and obtain a certificate.

### Manual TLS

To use your own certificate files, set `TLS_CERT` and `TLS_KEY` to the paths of your certificate and private key files.

---

## 11. Single sign-on (OIDC)

BabyTracker can sign people in through an OpenID Connect provider (Kanidm, Authelia, Authentik, Keycloak, …) alongside or instead of passwords. It is meant for Docker, Kubernetes and bare-metal installs; it is not offered inside the Home Assistant add-on, where HA already authenticates everyone who opens the panel.

At the provider, register a client with:

- **Redirect URI:** `https://<your-babytracker-host>/api/auth/oidc/callback`
- **Grant:** authorization code. BabyTracker always uses PKCE (S256), `state` and `nonce`, so public clients work.
- **Scopes:** `openid profile email`, plus `groups` if you use `OIDC_ADMIN_GROUP` or `OIDC_ALLOWED_GROUPS`.

Then set at least `OIDC_ISSUER_URL` and `OIDC_CLIENT_ID` (see the [Configuration Reference](#7-configuration-reference)). When BabyTracker runs behind a reverse proxy that terminates TLS (`TLS_ENABLED=false`), also set `OIDC_REDIRECT_URL` to the exact URL registered at the provider.

**How accounts are matched.** BabyTracker remembers each provider account by its issuer and stable subject (`sub`) and never matches by username or email, which a user may be able to change at the provider.

- On a fresh install, the first person to sign in through the provider becomes the admin, just as the first registered account would.
- With `OIDC_AUTO_PROVISION=true`, anyone else the provider signs in (and who passes `OIDC_ALLOWED_GROUPS`) gets a new account named after their `preferred_username`. New accounts can't see any child until an admin grants access in **Settings → Users**, unless they are admins.
- An existing password account is linked from inside it: sign in with the password, then **Settings → Account → Link … account**. If an unlinked account already has the provider's username, auto-provisioning stops with an error rather than taking it over.

**Groups.** `OIDC_ADMIN_GROUP` and `OIDC_ALLOWED_GROUPS` are compared exactly against the `groups` claim (from the ID token, or from userinfo if the ID token has none). If the provider sends no groups claim at all, admin flags are left unchanged. The last remaining admin is never demoted.

**Sessions.** After the provider signs someone in, BabyTracker issues its own session exactly as for a password sign-in, so API tokens, the Home Assistant integration and the picture frame keep working. Signing out of BabyTracker doesn't sign out of the provider, and removing someone at the provider doesn't end a BabyTracker session they already have — delete or demote the user in BabyTracker for that.

### Example: Kanidm

```bash
kanidm system oauth2 create-public babytracker "BabyTracker" https://baby.example.com
kanidm system oauth2 add-redirect-url babytracker https://baby.example.com/api/auth/oidc/callback
kanidm system oauth2 update-scope-map babytracker family openid profile email groups
# Optional: send "alice" instead of "alice@idm.example.com" as preferred_username
kanidm system oauth2 prefer-short-username babytracker
```

```bash
OIDC_ISSUER_URL=https://idm.example.com/oauth2/openid/babytracker
OIDC_CLIENT_ID=babytracker
OIDC_REDIRECT_URL=https://baby.example.com/api/auth/oidc/callback
OIDC_PROVIDER_NAME=Kanidm
OIDC_AUTO_PROVISION=true
OIDC_ALLOWED_GROUPS=family@idm.example.com
OIDC_ADMIN_GROUP=babytracker_admins@idm.example.com
```

Kanidm's issuer is per client (`/oauth2/openid/<client_id>`), it signs ID tokens with ES256 and requires PKCE, all of which BabyTracker handles. Groups arrive as SPNs (`name@domain`) and UUIDs; use either form in the group settings. For a confidential client use `kanidm system oauth2 create` and set `OIDC_CLIENT_SECRET` from `kanidm system oauth2 show-basic-secret babytracker`.

---

## 12. Logs

BabyTracker logs to standard output, one JSON object per line. Lines with `"msg":"audit"` record who signed in and what changed about who can do what: accounts created and deleted, passwords changed and reset, API tokens created and deleted, roles, and access to children. Each has the `action`, the account, token or role concerned, who did it (`by_user_id`, plus `by_api_token_id` when it was done with an API token) and the address it came from (`ip`). Refused sign-ins are logged as warnings.
