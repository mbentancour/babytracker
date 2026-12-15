# BabyTracker API Documentation

Base URL: `https://<host>/api` (production — default port 443)

> The Home Assistant add-on runs on port 8099 internally, behind HA's
> ingress proxy. External clients should use the HA-provided URL, not
> the internal port.

Paths are exact, trailing slash included. A path the API does not have is
answered with a 404 and `{"error": "not found"}`, and one it has for other
methods with a 405 and an `Allow` header.

## Authentication

All API endpoints require authentication. Two methods are supported:

### JWT Bearer Token (for browser/frontend)

```
POST /api/auth/login
Content-Type: application/json

{"username": "admin", "password": "yourpassword"}
```

Response:
```json
{
  "access_token": "eyJ...",
  "token_type": "Bearer",
  "expires_in": 3600
}
```

Use in requests:
```
Authorization: Bearer <access_token>
```

The access token lasts an hour, or until the account is deleted or its password
changes: every request is checked against the account as it is now, so a change
of role or admin status applies at once. Renew it with:

```
POST /api/auth/refresh
```

which reads the long-lived (30-day) refresh token from the `refresh_token`
cookie set at login, rotates it, and returns a fresh access token.

`POST /api/auth/logout` revokes the session server-side.

#### Sessions under Home Assistant ingress

Inside the ingress iframe the browser frequently drops the refresh cookie. When
BabyTracker detects it is running as an add-on, the login/refresh response
additionally carries the refresh token in the body:

```json
{
  "access_token": "eyJ...",
  "token_type": "Bearer",
  "expires_in": 3600,
  "refresh_token": "..."
}
```

and `/api/auth/refresh` and `/api/auth/logout` accept it back the same way:

```
POST /api/auth/refresh
Content-Type: application/json

{"refresh_token": "..."}
```

The body token takes precedence over the cookie there, because a cookie the
browser kept after missing a `Set-Cookie` points at a rotation that has already
happened. **Outside the add-on this field is absent and a body token is
ignored** — the cookie works there and is `HttpOnly`, which is worth keeping.

#### Rate limits

`/api/auth/login` allows 10 failed attempts per minute **per account and client
address**, and 50 per account from all addresses together; a successful sign-in
is not counted. `/api/auth/refresh` allows 30 per minute **per user**. Neither
is keyed by IP alone: under ingress, and behind a reverse proxy that
`TRUSTED_PROXIES` does not list, every request arrives from one address, so an
IP-keyed limit is a single allowance shared by the entire household. There the
sign-in limit is simply the account's. Coarser per-address ceilings still apply
as flood guards.

Exceeding a limit returns `429` with a `Retry-After` header. A `429` is a
transient condition — **only `401` means the session is gone.** So is a `503`
with `Retry-After` from an endpoint that takes a password: only a few passwords
are checked at a time, and this one did not get its turn.

### API Token (for integrations)

Create a token in Settings > Integrations > API Tokens, or via the API:

```
POST /api/tokens/
Authorization: Bearer <admin_token>
Content-Type: application/json

{"name": "Home Assistant", "permissions": "read_write"}
```

Response includes a `token` field — save it, it's only shown once.

Use in requests:
```
Authorization: Token <token>
```

A token acts as the user who created it, within its permissions:

| Permission | Allows |
|---|---|
| `read` (default) | `GET` requests, including the lists of backups and backup destinations |
| `read_write` | Also creating, changing and deleting entries, children, tags and photos, controlling the display, starting a backup, and registering webhooks |
| `admin` | Everything its owner can do: also users, roles, API tokens, backup downloads, deletion and restore, backup destinations, imports, settings and system controls |

Any other value is refused with `400`.

---

## Display Control (Picture Frame / Slideshow)

Control the picture frame slideshow mode on connected browser clients. Designed for Home Assistant and similar automation tools.

### How it works

1. Each browser connects to an SSE (Server-Sent Events) stream
2. Browsers register with a **device name** (set in Settings > General > Device Name)
3. The API can target all devices or a specific device by name
4. Commands are pushed in real time — no polling, no page refresh

### List connected devices

```
GET /api/display
Authorization: Token <token>
```

Response:
```json
{
  "connected_devices": ["nursery-tablet", "kitchen-screen"]
}
```

### Start slideshow

Target all devices:
```
PUT /api/display
Authorization: Token <token>
Content-Type: application/json

{"picture_frame": true}
```

Target a specific device:
```
PUT /api/display
Authorization: Token <token>
Content-Type: application/json

{"picture_frame": true, "device": "nursery-tablet"}
```

Response:
```json
{
  "picture_frame": true,
  "device": "nursery-tablet",
  "devices_targeted": 1
}
```

### Stop slideshow

```
PUT /api/display
Authorization: Token <token>
Content-Type: application/json

{"picture_frame": false, "device": "nursery-tablet"}
```

### URL-based slideshow (for Fully Kiosk Browser)

Navigate to this URL to start the slideshow immediately:
```
https://<host>/?slideshow=true
```

Tapping the screen exits the slideshow and removes the query parameter.

### SSE stream (for custom integrations)

```
GET /api/display/events?device=<device_name>
```

This is a Server-Sent Events stream. Each message is a JSON object:
```
data: {"picture_frame": true, "device": "nursery-tablet"}
```

### Home Assistant configuration

```yaml
# rest_command in configuration.yaml
rest_command:
  babytracker_slideshow_start:
    url: "https://babytracker.local/api/display"
    method: PUT
    headers:
      Authorization: "Token YOUR_API_TOKEN"
      Content-Type: "application/json"
    payload: '{"picture_frame": true, "device": "{{ device }}"}'

  babytracker_slideshow_stop:
    url: "https://babytracker.local/api/display"
    method: PUT
    headers:
      Authorization: "Token YOUR_API_TOKEN"
      Content-Type: "application/json"
    payload: '{"picture_frame": false, "device": "{{ device }}"}'
```

Example automations:
```yaml
# Start slideshow when nursery lights turn off
automation:
  - alias: "Nursery slideshow on"
    trigger:
      - platform: state
        entity_id: light.nursery
        to: "off"
    action:
      - service: rest_command.babytracker_slideshow_start
        data:
          device: nursery-tablet

  # Stop slideshow on motion
  - alias: "Nursery slideshow off"
    trigger:
      - platform: state
        entity_id: binary_sensor.nursery_motion
        to: "on"
    action:
      - service: rest_command.babytracker_slideshow_stop
        data:
          device: nursery-tablet
```

---

## Live Updates

The web app keeps one event stream open, so a change made on one device shows on the others without waiting for the next poll.

```
GET /api/events
```

This is a Server-Sent Events stream for browser sessions. It is signed in by either of:

- the `refresh_token` cookie set at login, or
- the access token, as `Authorization: Bearer <access_token>`, for a browser that has no cookie that still counts. Inside the Home Assistant ingress panel the cookie is often missing.

The cookie is looked at first. An API token (`Authorization: Token`) is not accepted, and a request with neither gets `401`.

A stream signed in by access token ends when that token expires. The client then renews the token as for any other request and opens the stream again. A stream signed in by the cookie stays open.

An `EventSource` cannot send an `Authorization` header, so a client that signs in by token reads the stream with `fetch` instead, as the web app does, and reconnects by itself.

The messages carry no data:

```
data: {"connected":true}

data: {"changed":true}
```

`connected` is sent once each time a stream opens. `changed` follows a successful write (`POST`, `PUT`, `PATCH` or `DELETE` answered with a 2xx status), except signing in and token refreshes, display commands and first-boot setup.

Who receives it depends on what was written. A change to one child's data goes to the screens of the users who can see that child, admins included. A change that is not tied to one child (settings, users, tags, gallery photos, the list of children) goes to everyone. The message does not say what changed: the client refetches through the normal endpoints, which apply its permissions as usual. Writes in quick succession may arrive as one message, and a comment line (`: keep-alive`) is sent every 25 seconds.

The stream is an addition to polling, not a replacement. A client that cannot open it or that loses it is as fresh as its poll interval. After a stream has been reopened, a client should refetch once, because changes made in between were not announced to it.

---

## Data Endpoints

All data endpoints follow the same pattern and return paginated responses:

```json
{
  "count": 42,
  "next": null,
  "previous": null,
  "results": [...]
}
```

### Common query parameters

| Parameter | Description | Example |
|-----------|-------------|---------|
| `child` | Filter by child ID | `?child=1` |
| `limit` | Results per page (max 1000) | `?limit=50` |
| `offset` | Skip N results | `?offset=50` |
| `ordering` | Sort field (prefix `-` for DESC) | `?ordering=-start` |
| `start_min` | Filter entries after this time | `?start_min=2026-01-01T00:00:00` |
| `start_max` | Filter entries before this time | `?start_max=2026-12-31T23:59:59` |
| `date_min` | Filter by date (for date-based entities) | `?date_min=2026-01-01` |
| `date_max` | Filter by date | `?date_max=2026-12-31` |

### Children

```
GET    /api/children/          List children
POST   /api/children/          Create child (admin only)
PATCH  /api/children/{id}/     Update child (admin only)
DELETE /api/children/{id}/     Delete child (admin only)
POST   /api/children/{id}/photo  Upload the child's picture (admin only)
PUT    /api/children/{id}/photo  Use a photo already in the gallery: {"filename": "..."} (admin only)
DELETE /api/children/{id}/photo  Remove the child's picture (admin only)
```

Body (create/update):
```json
{
  "first_name": "Lily",
  "last_name": "",
  "birth_date": "2024-06-01",
  "sex": "female"
}
```

Fields:
- `sex`: `"male"`, `"female"`, or `null`. Required for WHO growth percentile charts. Nullable.
- `picture` (read-only): file name of the child's picture, set through the photo endpoints above. A picture that gets replaced stays in the child's gallery.

### Feedings

```
GET    /api/feedings/          List (filters: child, start_min, start_max, ordering)
POST   /api/feedings/          Create
PATCH  /api/feedings/{id}/     Update
DELETE /api/feedings/{id}/     Delete
```

Body (create):
```json
{
  "child": 1,
  "start": "2026-04-13T08:00:00",
  "end": "2026-04-13T08:15:00",
  "type": "breast milk",
  "method": "bottle",
  "amount": 120,
  "notes": ""
}
```

Types: `breast milk`, `formula`, `fortified breast milk`, `solid food`
Methods: `bottle`, `left breast`, `right breast`, `both breasts`, `parent fed`, `self fed`

A feed on `both breasts` can also say how long each side took: `left_seconds` and `right_seconds`, whole numbers of zero or more, or `null`. Either can be given without the other. They are kept for that method only: on a feed given any other way they are saved as `null`, and changing a feed's method away from `both breasts` clears them. They are not checked against `start` and `end`; a feed can have had breaks in it.

With timer: send `{"child": 1, "type": "...", "method": "...", "timer": 5}` — the timer's start time is used, current time is the end, and the timer is deleted. The timer has to be the same child's; another child's is answered like one that does not exist (400). The same holds for sleep and tummy time.

### Sleep

```
GET    /api/sleep/             List
POST   /api/sleep/             Create
PATCH  /api/sleep/{id}/        Update
DELETE /api/sleep/{id}/        Delete
```

Body: `{child, start, end, nap, notes}` or `{child, timer, nap}`

### Diaper Changes

```
GET    /api/changes/           List (filters: child, date_min, date_max)
POST   /api/changes/           Create
PATCH  /api/changes/{id}/      Update
DELETE /api/changes/{id}/      Delete
```

Body: `{child, time, wet, solid, color, notes}`
Colors: `""`, `black`, `brown`, `green`, `yellow`

### Tummy Time

```
GET    /api/tummy-times/       List
POST   /api/tummy-times/       Create
PATCH  /api/tummy-times/{id}/  Update
DELETE /api/tummy-times/{id}/  Delete
```

Body: `{child, start, end, milestone, notes}` or `{child, timer}`

### Temperature

```
GET    /api/temperature/       List (filters: child, date_min, date_max)
POST   /api/temperature/       Create
PATCH  /api/temperature/{id}/  Update
DELETE /api/temperature/{id}/  Delete
```

Body: `{child, time, temperature, notes}`

### Weight

```
GET    /api/weight/            List (filters: child, date_min, date_max)
POST   /api/weight/            Create
PATCH  /api/weight/{id}/       Update
DELETE /api/weight/{id}/       Delete
```

Body: `{child, date, weight, notes}`

### Height

```
GET    /api/height/            List
POST   /api/height/            Create
PATCH  /api/height/{id}/       Update
DELETE /api/height/{id}/       Delete
```

Body: `{child, date, height, notes}`

### Head Circumference

```
GET    /api/head-circumference/        List
POST   /api/head-circumference/        Create
PATCH  /api/head-circumference/{id}/   Update
DELETE /api/head-circumference/{id}/   Delete
```

Body: `{child, date, head_circumference, notes}`

### BMI

```
GET    /api/bmi/               List
POST   /api/bmi/               Create
PATCH  /api/bmi/{id}/          Update
DELETE /api/bmi/{id}/          Delete
```

Body: `{child, date, bmi, notes}`

### Pumping

```
GET    /api/pumping/           List
POST   /api/pumping/           Create
PATCH  /api/pumping/{id}/      Update
DELETE /api/pumping/{id}/      Delete
```

Body: `{child, start, end, amount, amount_left, amount_right}`

`amount` is the session's total. A session can instead say what each breast gave, in `amount_left` and `amount_right` (zero or more, or `null`; either can be given alone). The total is then their sum, worked out by the server:

- **Create:** with a side in the body, `amount` is the sum of the sides and any `amount` sent is ignored.
- **Update with a side:** the sides are as the body leaves them (one that is not mentioned keeps its value, `null` clears one) and `amount` becomes their sum. With both sides cleared, `amount` is what the body says, or stays as it was.
- **Update with `amount` alone:** if the session has sides and the new amount is not their sum, the sides are cleared, since they would no longer add up to it.

Everything that reads a session (the charts, the milk stock) reads `amount`, so nothing else changes for a session logged this way.

### Uneaten milk

Expressed milk that was prepared but poured away. It is not a feeding — it never
counts as intake — but it does leave the stash, so the milk-stock balance
subtracts it. `amount` is required and must be greater than zero.

```
GET    /api/milk-waste/        List
POST   /api/milk-waste/        Create
PATCH  /api/milk-waste/{id}/   Update
DELETE /api/milk-waste/{id}/   Delete
```

Body: `{child, time, amount, notes}`

Gated by the `pumping` RBAC feature rather than one of its own, so no extra role
permissions are needed. Unlike the other entry types it carries no photo and
cannot be tagged.

### Milk stock

```
GET /api/milk-stock?child=1
```

Returns the running stash balance over all time — a stash is cumulative, so a
per-period figure would be meaningless:

```json
{"pumped": 200, "bottle_fed": 70, "discarded": 30, "stock": 100}
```

`bottle_fed` counts only bottle feeds of `breast milk` or `fortified breast
milk`: nursing at the breast never touches the stash, and formula never came
from it. The balance is an estimate — it only reconciles if every pumping
session and every bottle is logged with an amount. A negative `stock` is
returned as-is rather than clamped, because it means something isn't being
logged.

### Medications

```
GET    /api/medications/       List
POST   /api/medications/       Create
PATCH  /api/medications/{id}/  Update
DELETE /api/medications/{id}/  Delete
```

Body: `{child, time, name, dosage, dosage_unit, notes}`

### Milestones

```
GET    /api/milestones/        List
POST   /api/milestones/        Create
PATCH  /api/milestones/{id}/   Update
DELETE /api/milestones/{id}/   Delete
```

Body: `{child, date, title, category, description}`
Categories: `motor`, `cognitive`, `social`, `language`, `other`

### Notes

```
GET    /api/notes/             List
POST   /api/notes/             Create
PATCH  /api/notes/{id}/        Update
DELETE /api/notes/{id}/        Delete
```

Body: `{child, time, note}`

### Timers

```
GET    /api/timers/            List all active timers
POST   /api/timers/            Create
PATCH  /api/timers/{id}/       Update (e.g., change start time)
POST   /api/timers/{id}/pause/ Pause a running timer (409 if already paused)
POST   /api/timers/{id}/resume/ Resume a paused timer (404 if not paused)
DELETE /api/timers/{id}/       Delete (discard timer)
```

Body (create): `{child, name}` — `name` is e.g. "Feeding", "Sleep", "Tummy Time"

Timer responses carry `is_paused` and `pauses`, a list of `{start, end}`
periods where `end` is `null` for the pause that is still open. When an entry
is created from a timer, its `end` is the real end time and the paused time is
stored in `paused_seconds`; the entry's `duration` excludes it.

---

## Photos

### Standalone photos (bulk upload)

```
POST /api/photos/
Authorization: Token <token>
Content-Type: multipart/form-data

child=1
photos=@photo1.jpg
photos=@photo2.jpg
```

Date is extracted from EXIF metadata automatically. Falls back to today if no EXIF data.

Uploaded files must be JPEG, PNG, WebP or GIF, judged by their content, and at most 10 MB each (5 MB for entry and child photos). The server picks the stored file name; the response carries it.

```
GET    /api/photos/            List standalone photos
PATCH  /api/photos/{id}/       Update caption/date
DELETE /api/photos/{id}/       Delete photo
```

`DELETE` removes the photo and its file when the caller has `photo: write` on every child it is tagged with (or is an admin). A caller who has it on only some of them takes the photo out of those children's galleries; it stays for the others.

### Entry photos

Attach a photo to any entry:
```
POST /api/{entity_type}/{id}/photo
Content-Type: multipart/form-data

photo=@image.jpg
```

Entity types: `feedings`, `sleep`, `changes`, `tummy-times`, `temperature`, `weight`, `height`, `head-circumference`, `pumping`, `medications`, `milestones`, `notes`, `bmi`, `children`

Remove a photo from an entry:
```
DELETE /api/{entity_type}/{id}/photo
```

The `photo` field of an entry is read-only in create and update bodies.

### Photo gallery

Returns all photos (standalone + entry photos) for a child:
```
GET /api/gallery/?child=1
```

Tagging is `POST /api/gallery/tag`, described under Photo Gallery further down.

### Serving photos

```
GET /api/media/photos/{filename}
GET /api/media/photos/{filename}?size=thumb
GET /api/media/photos/{filename}?size=medium
```

Requires authentication via refresh token cookie or Authorization header. `{filename}` is the URL-encoded name of an image file in the photos directory; files in subdirectories are not served.

Who can fetch a photo (admins can fetch all):

| Photo | Needs |
|---|---|
| Attached to an entry | The entry's feature, or `photo`, on the entry's child |
| A child's picture | Any role on that child |
| Tagged with children | `photo` on one of them |
| Not attached to anything (e.g. copied into the photos directory) | `photo` on any child |

A file the app stored itself that is no longer attached to anything is visible to admins only.

The optional `?size=` parameter returns a cached resized JPEG:
- `thumb` — longest edge 300 px (used by the gallery grid)
- `medium` — longest edge 800 px
- omitted — original file, untouched

Thumbnails are generated on first request, cached on disk, and respect EXIF orientation. Served with a 24-hour `Cache-Control` header.

---

## Data Export

```
GET /api/export/csv?child=1&type=all
```

Types: `all`, `feedings`, `sleep`, `changes`, `tummy_times`, `weight`, `height`, `head_circumference`, `temperature`, `pumping`, `milk_waste`, `medications`, `milestones`

Returns a CSV file download. Each type needs `read` on its feature for the child (403 otherwise); `all` holds the types the caller may read.

The feedings table ends with `Left Duration` and `Right Duration` (`HH:MM:SS`), and the pumping table with `Left Amount` and `Right Amount`; they are empty for an entry that doesn't record its two sides. They come after the columns that were already there, which keep their positions.

---

## User Management (admin only)

### Users

```
GET    /api/users/             List all users with their access
POST   /api/users/             Create user: {username, password, is_admin}
DELETE /api/users/{id}/        Delete user
GET    /api/users/me           Get current user's info and permissions
```

### Child access

```
POST   /api/users/{id}/access              Grant access: {child_id, role_id}
DELETE /api/users/{userId}/access/{childId} Revoke access
```

### Roles

```
GET    /api/roles/                     List roles with permissions
POST   /api/roles/                     Create custom role: {name, description, permissions}
PUT    /api/roles/{id}/permissions     Update permissions: {permissions: {feature: level}}
DELETE /api/roles/{id}/                Delete custom role
```

Predefined roles: `parent` (full write), `caregiver` (write daily, read measurements), `viewer` (read only)

Permission levels: `none`, `read`, `write`

A user who is not an admin needs `write` on a feature, for the child concerned, to create, change or delete its entries. For a create that is the child in the request body, whatever else the request names; for a change or a delete it is the child the entry belongs to. A request without that access is answered with 403.

Reading needs `read` on the feature. A list requested without `?child=` holds the entries of the children the caller has that for; with `?child=`, a child without it is answered with 403.

Features: `feeding`, `sleep`, `diaper`, `tummy`, `temp`, `weight`, `height`, `headcirc`, `pumping`, `bmi`, `medication`, `milestone`, `note`, `photo`

A role is given levels for these features only: another feature name or level is answered with 400, and an update of a role that does not exist with 404.

---

## Webhooks

```
GET    /api/webhooks/          List webhooks
POST   /api/webhooks/          Create: {name, url, secret, events, active}
PATCH  /api/webhooks/{id}/     Update
DELETE /api/webhooks/{id}/     Delete
```

`events` is `*` (all) or a comma-separated list of exact event names (see below). `secret` must be ≥16 chars — it's the HMAC-SHA256 key used to sign every delivery. It is stored encrypted like backup destination credentials; a webhook restored from a backup of an installation with a different JWT secret gets no deliveries until its secret is set again.

A webhook registered with an API token that has no `admin` permission belongs to that token (`api_token_id`): the token lists and changes only its own webhooks, and they are deleted with the token and get no events once it has expired.

### Event delivery

When activity occurs, BabyTracker POSTs JSON to every active webhook whose `events` filter matches. The body is:

```json
{
  "event": "feeding.created",
  "timestamp": "2026-04-15T14:23:15.123Z",
  "data": { /* the row that was just written, same shape as the create-endpoint response */ }
}
```

Request headers:

| Header | Value |
|---|---|
| `Content-Type` | `application/json` |
| `X-Webhook-Event` | event name (duplicated for routing-table convenience) |
| `X-Webhook-Signature` | `sha256=<hex(hmac_sha256(secret, raw_body))>` — GitHub-style |
| `User-Agent` | `BabyTracker-Webhook/1` |

Subscribers **must** verify the signature before trusting the payload. Pseudocode:

```python
import hmac, hashlib
expected = "sha256=" + hmac.new(secret.encode(), raw_body, hashlib.sha256).hexdigest()
if not hmac.compare_digest(request.headers["X-Webhook-Signature"], expected):
    return 401
```

### Delivery semantics

- Fire-and-forget from the HTTP handler — delivery is asynchronous on a bounded in-process queue.
- 5 second per-request timeout.
- `url` must be `http://` or `https://`. Deliveries go to public and private-network addresses. A URL that leads to the server itself (loopback) or to a link-local address is refused when it is saved, or gets no deliveries if a host name leads there, unless `WEBHOOK_ALLOW` lists the address.
- Redirects are not followed; a `3xx` response counts as a failed delivery.
- Retries: 3 attempts total on failure, backing off 1s / 5s / 25s.
- After all retries exhaust, the row's `last_status_code` is updated with the last non-2xx code (or `0` on connection failure) and the event is dropped.
- If the queue fills up (unusual — 256-slot buffer), events are dropped with a warning log rather than blocking the HTTP handler. The HA integration's polling fallback catches any missed events.

### Event names (v1)

Activity events fire on `POST` (or `DELETE` for timers):

| Event | Fired when |
|---|---|
| `feeding.created` | `POST /api/feedings/` succeeds |
| `sleep.created` | `POST /api/sleep/` |
| `diaper.created` | `POST /api/changes/` |
| `tummy_time.created` | `POST /api/tummy-times/` |
| `pumping.created` | `POST /api/pumping/` |
| `milk_waste.created` | `POST /api/milk-waste/` |
| `temperature.created` | `POST /api/temperature/` |
| `medication.created` | `POST /api/medications/` |
| `note.created` | `POST /api/notes/` |
| `milestone.created` | `POST /api/milestones/` |
| `weight.created` | `POST /api/weight/` |
| `height.created` | `POST /api/height/` |
| `head_circumference.created` | `POST /api/head-circumference/` |
| `bmi.created` | `POST /api/bmi/` |
| `timer.started` | `POST /api/timers/` |
| `timer.paused` | `POST /api/timers/{id}/pause/` |
| `timer.resumed` | `POST /api/timers/{id}/resume/` |
| `timer.stopped` | `DELETE /api/timers/{id}/` |

`*.updated` / `*.deleted` events are not emitted in v1 — use polling (or the explicit API) to reconcile state changes.

---

## API Tokens

```
GET    /api/tokens/            List tokens (token value is hidden)
POST   /api/tokens/            Create: {name, permissions, expires_at?} — returns token once
DELETE /api/tokens/{id}/       Revoke token
```

`expires_at` is an optional RFC 3339 timestamp (e.g. `"2026-12-31T00:00:00Z"`). Omit it for a non-expiring token. Past timestamps are rejected with `400`. Expired tokens return `401` on use and are filtered from DB lookups.

---

## Tags

```
GET    /api/tags/                          List all tags
POST   /api/tags/                          Create: {name, color}
PATCH  /api/tags/{id}/                     Update
DELETE /api/tags/{id}/                     Delete
GET    /api/tags/{entityType}/{entityId}/  Get tags for an entry
PUT    /api/tags/{entityType}/{entityId}/  Set tags: {tag_ids: [1, 2]}
```

---

## Configuration

```
GET /api/config
```

Public endpoint (no auth required). Returns:
```json
{
  "refresh_interval": 30,
  "demo_mode": false,
  "unit_system": "metric",
  "setup_mode": false,
  "appliance_mode": false
}
```

- `setup_mode`: true during first-boot Wi-Fi setup (Pi image only)
- `appliance_mode`: true when running as a Pi appliance (TLS configured)

---

## Backups (admin only)

Backups are `.tar.gz` files containing a PostgreSQL dump and all photos. Encrypted backups have an additional `.enc` suffix and are AES-256-GCM streams keyed by an Argon2id-derived key from the per-destination passphrase.

### Listing backups

```
GET /api/backups/
```

Returns one entry per unique filename, with the destinations holding a copy:

```json
{
  "count": 2,
  "results": [
    {
      "name": "backup_20260415_030000.tar.gz",
      "size": 4823901,
      "date": "2026-04-15 03:00:01",
      "encrypted": false,
      "destinations": [
        {"id": 1, "name": "Local",     "type": "local"},
        {"id": 2, "name": "Nextcloud", "type": "webdav"}
      ]
    }
  ]
}
```

### Creating a backup

```
POST /api/backups/
Content-Type: application/json

{
  "destination_ids": [1, 2],
  "passphrases": {"2": "the-passphrase"}
}
```

Both fields are optional. Empty `destination_ids` targets every enabled destination. `passphrases` is keyed by destination ID and only required for encrypted destinations whose passphrase isn't stored on the server.

The response reports per-destination success/failure:

```json
{
  "results": [
    {"destination_id": 1, "destination": "Local",     "filename": "backup_20260415_103015.tar.gz"},
    {"destination_id": 2, "destination": "Nextcloud", "filename": "backup_20260415_103015.tar.gz.enc"}
  ]
}
```

### Download / delete

```
GET    /api/backups/download?name=<file>&destination_id=<id>
DELETE /api/backups/?name=<file>&destination_id=<id>
```

`destination_id` is required: a backup file may exist at multiple destinations and each is independent.

### Restore

```
POST /api/backups/restore
Content-Type: multipart/form-data
```

Two modes:

| Field | Mode |
|-------|------|
| `backup=<file>` | Upload a `.tar.gz` (or `.tar.gz.enc`) directly. |
| `destination_id=<id>` + `name=<file>` | Pull from a configured destination. |

Optional fields (both modes):

- `passphrase=<string>` — required for encrypted backups.
- `wipe_photos=true` — also delete photo files in `DATA_DIR/photos` that aren't in the backup. Default is `false` (safe for shared `MEDIA_PATH` setups, e.g. Home Assistant media).

The archive is checked as a whole before anything changes. The `public` schema is then dropped, recreated and refilled from the dump in a single transaction (psql restricted mode, `ON_ERROR_STOP=1`), the photos are written, and every session is signed out.

| Status | Meaning |
|--------|---------|
| `400` | Not a backup archive, or a wrong or missing passphrase |
| `409` | Another restore is running |
| `507` | Not enough free disk space for the photos |
| `500` | The restore failed; details are in the server log |

### First-boot restore (no auth)

```
POST /api/auth/setup-restore
Content-Type: multipart/form-data

backup=<file>
[passphrase=<string>]
```

Available only until the instance has its first account (403 from then on, even if the accounts are removed later). Used by the first-boot screen so a backup can be restored before signing in. Existing photo files are never deleted here. Rate-limited to 3 requests/minute.

### Backup destinations (admin only)

```
GET    /api/backups/destinations             List destinations
POST   /api/backups/destinations             Create
PATCH  /api/backups/destinations/{id}        Update
DELETE /api/backups/destinations/{id}        Delete (does not touch remote files)
POST   /api/backups/destinations/{id}/test   Connectivity test
POST   /api/backups/destinations/inspect-cert  Fetch a server's TLS cert (pre-create)
```

A destination row:

```json
{
  "id": 2,
  "name": "Nextcloud",
  "type": "webdav",
  "config": {
    "url": "https://cloud.example.com/remote.php/dav/files/me/",
    "username": "me",
    "directory": "BabyTracker/backups",
    "password_set": true,
    "tls": {
      "mode": "pin",
      "subject": "CN=cloud.example.com",
      "fingerprint": "A3:B1:F2:...:89",
      "not_after": "2027-04-15T00:00:00Z"
    },
    "encryption": {"enabled": true, "passphrase_saved": true}
  },
  "retention_count": 30,
  "auto_backup": true,
  "enabled": true,
  "schedule": "0 3 * * *",
  "created_at": "2026-04-15T10:00:00Z",
  "updated_at": "2026-04-15T10:00:00Z"
}
```

Passwords, stored passphrases, S3 access/secret keys, and raw pinned-certificate PEMs are never returned in `GET` responses — only the boolean `password_set` / `passphrase_saved` / `s3_access_key_id_set` / `s3_secret_access_key_set` flags and the certificate metadata needed to display the pinned cert (fingerprint, subject, expiry).

Passwords, saved passphrases and S3 keys are **encrypted at rest** in the database using a key derived from the server's JWT secret (see `internal/crypto/secrets.go`). A leaked DB dump alone is not enough to recover them — the `.jwt_secret` file on the host is also required. Restored onto an installation with a different JWT secret they cannot be read; a saved passphrase then reports `passphrase_saved: false` until it is saved again.

`POST` / `PATCH` request body shape:

| Field | Type | Notes |
|-------|------|-------|
| `name` | string | Required on create. |
| `type` | string | `local`, `webdav`, or `s3`. Immutable after create. |
| `config` | object | Type-specific. Local: `{path}`. WebDAV: `{url, username, password, directory}`. S3: `{s3_bucket, s3_region, s3_prefix, s3_access_key_id, s3_secret_access_key, s3_endpoint_url, s3_use_path_style}`. Secret fields (`password`, `s3_access_key_id`, `s3_secret_access_key`) may be omitted on PATCH to keep the existing values. |
| `retention_count` | int | ≥ 1. Older backups at this destination are pruned after each upload. |
| `auto_backup` | bool | Whether the scheduler should fire this destination. |
| `enabled` | bool | Disabled destinations are listed but never used. |
| `schedule` | string | Cron expression (5 fields, server-local timezone). Empty string disables scheduling. |
| `enable_encryption` | bool | Set with `passphrase` to turn on encryption. |
| `passphrase` | string | New encryption passphrase. Stored as a verifier (Argon2id salt + AES-GCM-encrypted token); the raw value is only persisted when `save_passphrase=true`. |
| `save_passphrase` | bool | Required for scheduled backups against an encrypted destination. |
| `disable_encryption` | bool | PATCH-only. Removes encryption config from the destination. |
| `config.tls_mode` | string | WebDAV only. `strict` (default), `pin`, or `skip`. |
| `config.pinned_cert_pem` | string | Required when `tls_mode=pin` on create (or when rotating the pinned cert on PATCH). The PEM obtained from `inspect-cert`. |

Plain-HTTP WebDAV URLs are rejected unless `tls_mode=skip` is also set.

`POST /api/backups/destinations/{id}/test` returns `{"ok": true}` or `{"ok": false, "error": "..."}` (HTTP 200 either way).

### Inspect a server's TLS certificate (admin only)

Used by the UI when adding a WebDAV destination with a self-signed certificate. Opens a raw TLS handshake to the given URL (chain validation disabled — the whole point is to surface a cert the system doesn't yet trust) and returns its metadata so the user can verify the fingerprint against their server's admin panel before pinning it.

```
POST /api/backups/destinations/inspect-cert
Content-Type: application/json

{"url": "https://nas.home.lan/remote.php/dav/files/me/"}
```

Response:

```json
{
  "subject": "CN=nas.home.lan",
  "issuer": "CN=nas.home.lan",
  "not_before": "2026-04-10T00:00:00Z",
  "not_after": "2027-04-10T00:00:00Z",
  "sha256_fingerprint": "A3:B1:F2:...:89",
  "self_signed": true,
  "pem": "-----BEGIN CERTIFICATE-----\n..."
}
```

To pin the returned cert, send its `pem` back as `config.pinned_cert_pem` in a subsequent create or update request with `config.tls_mode=pin`.

---

## Baby Buddy Import (admin only)

Import data from an existing Baby Buddy instance:

```
POST /api/import/babybuddy
Authorization: Bearer <admin_token>
Content-Type: application/json

{
  "url": "https://babybuddy.example.com",
  "token": "baby-buddy-api-key"
}
```

Fetches all children, feedings, sleep, changes, tummy times, temperature, weight, height, pumping, and notes via the Baby Buddy API. Handles pagination automatically.

---

## Nara Baby Import (admin only)

Import a Nara Baby CSV export ("Export Data" in Nara) into a new child. Nara exports one child per file, so import one file per child. Both endpoints take a multipart upload of up to 50 MB. They allow 10 minutes for the upload and the response, rather than the server's usual 5; an import still running after 9 minutes is rolled back and fails with `import_failed`.

**Preview** parses the export and reports what an import would bring over, without saving anything. It also returns the baby's details from the export's profile row, so a form can be prefilled:

```
POST /api/import/nara/preview
Authorization: Bearer <admin_token>
Content-Type: multipart/form-data

file=<export.csv>
unit_system=metric        (optional: metric or imperial; anything else means the server's UNIT_SYSTEM)
timezone=Europe/Madrid    (optional IANA name; omitted or unknown means UTC)
duplicate_pumping=import  (optional; see below)
```

**Import** creates the child and imports the export in one transaction:

```
POST /api/import/nara
Authorization: Bearer <admin_token>
Content-Type: multipart/form-data

file=<export.csv>
first_name=Emma
last_name=                (optional)
birth_date=2026-08-09
sex=female                (optional: female, male, or empty)
unit_system=metric        (optional, as above)
timezone=Europe/Madrid    (optional, as above)
duplicate_pumping=import  (optional; see below)
```

- **Units.** Stored amounts carry no unit, and each device labels them with its own unit setting, so amounts are converted to `unit_system`, which should be the system the devices show. The web app sends its device's setting. Only on first run, with no data yet, does the user pick the units on the import form; the device then switches to them.
- **Time zone.** Each Nara row carries its own time zone. It is used for dates (growth, milestones), to tell naps from night sleep, and to read a row's local `Start Date/time` and `End Date/time` text when its epoch column is blank. `timezone` is the fallback for rows with no time zone or one that isn't recognised.
- **Family pumping.** Nara can include the family's pumping (rows with no profile) in each child's export. Family sessions whose start and end match a session already in BabyTracker (from a sibling's import, or an earlier import of this baby) are left out and reported in `duplicate_pumping`. Send `duplicate_pumping=import` to import them for this child too; a preview sent with it counts them as imported.

What is imported:

| Nara row type | Imported as |
|---|---|
| Breastfeed | Feeding (left, right, or both breasts) lasting the recorded left + right seconds; a feed timed on both keeps how long each side took. Untimed feeds take the side from Begin/End Side |
| Bottle Feed | Bottle feeding. A mixed bottle with both shares becomes two feedings (breast milk and formula); with one share and a total at least 1 mL larger, the other share is the difference |
| Combo Feed | A breastfeed plus a bottle feeding (one or two, as above); a half with nothing recorded is left out |
| Solid Feed | Solid food feeding, saved as "parent fed" (Nara doesn't record who fed), with the foods, their tags and the meal in the notes |
| Diaper | Diaper change (wet/solid, color; texture, other colors, blowout and rash in the notes). A dry check becomes a note, since diapers here are wet and/or solid |
| Pump | Pumping session (Nara's total, else left + right). What each side gave is kept when the two add up to the total, give or take the rounding of a unit conversion, and the total is then exactly their sum; sides that contradict Nara's total are left out. Its note becomes a separate note, since pumping has none; a Pump row with nothing recorded but a note becomes just a note |
| Sleep | Sleep. Nara doesn't mark naps, so sleeps starting 07:00–19:00 local time and shorter than 4 hours are saved as naps |
| Growth | Weight, height and head circumference, dated in the row's time zone, rounded to 0.01 (weight) and 0.1 (lengths) |
| Medical | Medications (`Name, 2.5 (ML)` is split into name, dosage and unit; each line of the cell becomes one medication) and temperature (30–45 °C); a Medical row with only a note becomes a note |
| Milestone, Baby First | Milestones |
| Routine, Vaccine | Notes |

Other row types are not imported, but a note written on one is kept as a note. Rows typed "Postpartum …" (reportedly from a parent's export) are skipped, notes and all.

Response (the same shape for preview, with `"status": "preview"`, a `profile` object and no `child_id`):

```json
{
  "status": "completed",
  "child_id": 3,
  "stats": {
    "feedings": 466, "sleep": 410, "changes": 271, "pumping": 70, "weight": 12, "height": 9,
    "head_circumference": 9, "temperature": 2, "medications": 3, "milestones": 4, "notes": 151
  },
  "units": { "volume": "mL", "weight": "kg", "length": "cm", "temperature": "°C" },
  "skipped": { "Journal": 1 },
  "as_notes": { "Routine": 139, "Vaccine": 2, "Dry diaper": 5 },
  "duplicate_pumping": { "count": 0, "children": [], "included": false },
  "solid_feeds": 55,
  "rejected": [
    { "line": 812, "type": "Diaper", "code": "unknown_diaper_type", "detail": "[Diaper] Type", "value": "Sparkly", "reason": "unrecognized diaper type \"Sparkly\"" }
  ],
  "rejected_count": 1,
  "warnings": [
    { "line": 95, "type": "Bottle Feed", "code": "milk_type_unknown", "reason": "milk type not recorded; imported as breast milk" }
  ],
  "warning_count": 1
}
```

The preview's `profile` is `{"name": "Emma", "birth_date": "2026-08-09", "sex": "female"}`, with empty strings for anything the export doesn't have.

- `stats` counts the entries imported (in a preview: that would be), by BabyTracker type. `notes` includes the notes made from pump notes and from rows kept as notes.
- `units` names the units amounts were converted to: `mL`, `kg`, `cm` and `°C`, or `oz`, `lb`, `in` and `°F` for imperial.
- `skipped` counts rows that weren't imported, by Nara `Type`. `as_notes` counts rows saved as notes instead (types BabyTracker has no entry for, and rows with nothing recorded but a note), by Nara `Type`, plus `Dry diaper` for dry diaper checks.
- `solid_feeds` counts the feedings made from Solid Feed rows, which are saved as "parent fed".
- `duplicate_pumping`: `count` is how many family pumping sessions in the file are already in BabyTracker, and `children` the first names of all the children that hold them. `included` is true when the request sent `duplicate_pumping=import`: those sessions were imported (in a preview: would be) and are counted in `stats.pumping`. Otherwise they're left out.
- `rejected` lists rows that couldn't be read; `warnings` lists rows imported with an assumption. Each holds at most 50 entries; `rejected_count` and `warning_count` are the totals. `line` is the physical line in the CSV file, `code` identifies the reason, `detail` is usually the Nara column and `value` the value read, and `reason` is English text.
- Row codes: `bad_start_time`, `bad_end_time`, `implausible_start_time`, `implausible_end_time`, `bad_number`, `missing_unit`, `unknown_unit`, `out_of_range`, `missing_diaper_type`, `unknown_diaper_type`, `end_before_start`, `no_end_time`, `zero_length`, `too_long` (over 24 hours), `no_measurements`, `field_count`, `empty_entry`, `invalid` (any other problem). Warning codes: `milk_type_unknown`, `mixed_no_split`, `mixed_partial`, `mixed_derived`, `side_unknown`, `text_repaired`.
- Errors return `{"error": "...", "code": "...", "detail": "..."}`:

| Status | Code | Meaning |
|---|---|---|
| 400 | `not_nara_export` | No `Type` or `Start Date/time (Epoch)` column, or no readable header line (an empty file) |
| 400 | `bad_csv` | Not valid CSV; `detail` is the line the bad record starts on |
| 400 | `spreadsheet_rounded` | A spreadsheet app re-saved the file, rounding the timestamps |
| 400 | `invalid_upload` | Not a multipart upload, or no `file` |
| 400 | `missing_name`, `invalid_birth_date`, `invalid_sex` | Import form fields |
| 413 | `too_large` | Over the upload limit; `detail` is the limit in MB |
| 422 | `nothing_to_import` | Nothing in the file can be imported, or all that's left is family pumping already in BabyTracker (send `duplicate_pumping=import` to import it). The body also has the summary fields above; no child is created |
| 500 | `import_failed` | The import failed and nothing was saved |
| 500 | `generic` | The preview couldn't read the database |

  401 and 403 come from the auth middleware, as `{"error": "..."}` without a code.


---

## Baby Tracker (Nighp) Import (admin only)

Import an export from the Baby Tracker app by Nighp Software into a new child. The app exports a zip with one CSV per activity; upload the zip, or any of the CSVs inside it, as one or more `file` fields. Limits and timeouts are as for the Nara import, and an upload may hold at most 100 files and 50 MB of CSV once unzipped (20 MB per file).

```
POST /api/import/nighp-babytracker/preview
POST /api/import/nighp-babytracker
Authorization: Bearer <admin_token>
Content-Type: multipart/form-data

file=<export.zip>         (repeatable: a zip and/or .csv files)
first_name=Emma           (import only; last_name, birth_date and sex as for Nara)
birth_date=2026-08-09
unit_system=metric        (optional, as for Nara)
timezone=Europe/Madrid    (optional IANA name; omitted or unknown means UTC)
baby=Emma                 (only when the upload holds several babies; see below)
date_order=mdy            (optional: mdy or dmy; see below)
duplicate_pumping=import  (optional, as for Nara)
```

- **Files.** Each file's activity is recognised from its header, so renamed files still import. Expressed-milk and formula bottles share a header and are told apart by `expressed` or `formula` in the file name. Files that aren't recognised are not imported and are counted in `skipped` under their file name.
- **Units.** The export names its units in the headers (`Amount (oz.)`, `Weight (lbs.)`, `Length (inches)`), and values are converted from those to `unit_system`. A value whose header names no unit is rejected rather than guessed.
- **Times.** The export writes local times with no time zone (`6/17/2026 17:15`, `7/7/26 11:04 PM`), so they are read in `timezone`.
- **Day or month first.** The export doesn't say whether dates are month/day or day/month; it depends on the phone's region. Any date with a number over 12 settles it. If none does, month first is assumed and the response has `"date_order_assumed": true`. If dates point both ways the upload is refused with `mixed_date_formats`. Send `date_order` to decide it yourself.
- **One baby at a time.** A baby's rows carry its name. If the upload holds more than one baby it is refused with `multiple_babies` (the names are in `detail`) unless `baby` names the one to import. Pumping is logged for the family and has no baby, so it is imported with every baby and handled like Nara's family pumping (`duplicate_pumping`).

What is imported:

| File | Imported as |
|---|---|
| `<Baby>_nursing.csv` | Breast milk feeding lasting left + right minutes (else the total); the method is left, right or both breasts from the timed sides, else from Start side. A feed timed on both keeps how long each side took |
| `<Baby>_expressed.csv`, `<Baby>_formula.csv` | Bottle feeding of breast milk or formula with its amount |
| `<Baby>_sleep.csv` | Sleep. Naps aren't marked, so sleeps starting 07:00–19:00 local time and shorter than 4 hours are saved as naps |
| `<Baby>_diaper.csv` | Diaper change: Wet, Dirty (solid) or Mixed (both). A Dry status becomes a note |
| `<Baby>_growth.csv` | Weight, height and head circumference, dated in `timezone`, rounded to 0.01 (weight) and 0.1 (lengths) |
| `pump.csv` | Pumping session lasting the total minutes (else left + right), with the total amount (else left + right). What each side gave is kept when the two add up to the total, as for Nara. Its note becomes a separate note |

The formats were worked out from one sample export; the app publishes no specification. Only the files above are imported.

The response has the Nara import's shape, plus `babies` (the names found), `date_order` (`mdy` or `dmy`) and `date_order_assumed`. In `rejected` and `warnings`, `type` is the file name and `line` is the line in that file. Errors are as for Nara, plus `not_nighp_export`, `multiple_babies`, `unknown_baby`, `mixed_date_formats` and `bad_zip`.
---

## Password Management

Change your own password:
```
PUT /api/users/me/password
Content-Type: application/json

{"current_password": "old", "new_password": "new"}
```

Reset another user's password (admin only):
```
PUT /api/users/{id}/password
Content-Type: application/json

{"new_password": "new"}
```

Either one signs the account out everywhere: its refresh tokens are deleted and its access tokens are refused from then on. When the password is the caller's own, the response is a new session in the shape of a login response (and sets the `refresh_token` cookie), so the device the change was made on stays signed in. API tokens are not affected.

A wrong `current_password` counts as a failed sign-in for the account (see [Rate limits](#rate-limits)).

---

## Interface choice

Each user can have a preferred UI, stored on their account. The value is the id of a UI the web app ships (such as `full` or `simple`); an empty string means the default. The server stores any well-formed id (lowercase letters, digits and hyphens, at most 32 characters) and the web app falls back to its default for an id it does not have. A device can override the account's choice locally; that override is kept in the browser and never sent to the server.

`GET /api/users/me` and `GET /api/users/` include the value as `ui`.

Set your own:
```
PUT /api/users/me/ui
Content-Type: application/json

{"ui": "full"}
```

Set another user's (admin only):
```
PUT /api/users/{id}/ui
Content-Type: application/json

{"ui": ""}
```

Both return `{"ui": "..."}`. A malformed id is a 400; an unknown user is a 404.

An admin can also set one default for the whole installation. It applies to every account whose own `ui` is empty, so everyone can be moved to another UI without changing each user:
```
PUT /api/settings/ui
Content-Type: application/json

{"ui": "simple"}
```

It returns `{"ui": "..."}`; an empty string clears it. `GET /api/users/me` includes the current value as `default_ui` (empty when none is set). The web app picks, in order: the device's own override, the account's `ui`, `default_ui`, then the default it was built with.

---

## Photo Gallery

Aggregated view of all photos (standalone + entry-attached) for a child:

```
GET /api/gallery/?child=1
```

Set the children a photo is tagged with:
```
POST /api/gallery/tag
Content-Type: application/json

{"filename": "photo-1-9f2c4e6a8b0d1f35.jpg", "child_ids": [1, 2]}
```

`child_ids` is the complete list the photo should end up with; the response returns the resulting list. Non-admins need `photo: write` on every child they add or remove (other tags are left as they are), and on at least one child the photo already belongs to — unless it is not attached to anything yet.

---

## Domain Settings (admin only, appliance mode)

Get current custom domain:
```
GET /api/settings/domain
```

Response: `{"domain": "baby.example.com"}`

Set custom domain (enables Let's Encrypt):
```
PUT /api/settings/domain
Content-Type: application/json

{"domain": "baby.example.com"}
```

Requires DNS A record pointing to the device and port 443 forwarded. Restart required after changing.

---

## System Controls (admin only, appliance mode)

Restart the device:
```
POST /api/system/restart
```

Shut down the device:
```
POST /api/system/shutdown
```

These only work when running as a Pi appliance (appliance mode). The response is sent before the action executes.

---

## Setup (Pi first boot only)

These endpoints are only available when the device is in setup mode (first boot). They require no authentication.

```
GET  /api/setup/status          Setup status (see below)
POST /api/setup/ethernet        Finalize setup using Ethernet
POST /api/setup/wifi/connect    Connect to Wi-Fi and finalize setup
GET  /api/setup/wifi/scan       Scan for Wi-Fi networks (legacy — see note)
POST /api/setup/complete        Mark setup as complete (no network change)
```

### GET /api/setup/status

Returns which network interfaces the device has and their state, so the
wizard can decide what options to show.

```json
{
  "setup_mode": true,
  "connected": true,
  "has_ethernet": true,
  "ethernet_up": true,
  "ethernet_ip": "192.168.1.50",
  "has_wifi": true,
  "wifi_connected": false
}
```

### POST /api/setup/ethernet

Finalize setup using the wired connection. DHCP is the default; pass
`address`, `gateway`, and optionally `dns` for a static IP.

```json
{ "mode": "dhcp" }
```
```json
{
  "mode": "static",
  "address": "192.168.1.50/24",
  "gateway": "192.168.1.1",
  "dns": "1.1.1.1,8.8.8.8"
}
```

Response:
```json
{
  "success": true,
  "message": "Ethernet configured. BabyTracker is now available on your network.",
  "ip": "192.168.1.50",
  "hostname": "babytracker.local"
}
```

### POST /api/setup/wifi/connect

Connect to Wi-Fi. Optional `address`/`gateway`/`dns` apply a static IP
to the Wi-Fi connection. Response mirrors `/api/setup/ethernet`.

```json
{
  "ssid": "HomeNetwork",
  "password": "•••",
  "address": "192.168.1.50/24",
  "gateway": "192.168.1.1"
}
```

### GET /api/setup/wifi/scan (legacy)

The current setup wizard asks the user to type the SSID instead of scanning
(Pi WiFi chips can't scan while hostapd is holding the interface, and the
minimal image doesn't ship `iw`). The endpoint still returns the NetworkManager
scan cache for compatibility:

```json
[
  {"ssid": "HomeNetwork", "signal": "85", "security": "WPA2"},
  {"ssid": "Neighbor", "signal": "42", "security": "WPA2"}
]
```
