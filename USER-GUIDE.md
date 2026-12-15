# BabyTracker User Guide

A practical guide for parents using BabyTracker to track their baby's daily activities, growth, and milestones.

---

## Getting Started

On first launch you'll see four options:

- **Start fresh** — create a new admin account, then add your baby.
- **Restore from a backup** — upload a `.tar.gz` (or `.tar.gz.enc` if encrypted) backup file. After the restore completes, sign in with the **credentials from the original server**; you will not be asked to create a new account.
- **Import from Baby Buddy** — create an admin account, then enter your Baby Buddy URL and API token to migrate existing data.
- **Import from Nara Baby** — create an admin account, then upload the CSV file from Nara Baby (tap your baby's avatar on the Activity screen, then **Export Data**). BabyTracker shows what's in the file and fills in your baby's name, birth date and sex from it; check them, choose whether to save amounts in metric or imperial units, and start the import. This device then switches to the units you chose; other phones and tablets keep their own, so set the same **Unit system** under **Settings → Preferences** on them. Feeds, sleep, diapers, pumping, growth, medications, temperatures and milestones are imported. The summary lists anything saved as a note instead, rows imported with an assumption (for example a bottle with no milk type), and rows that couldn't be read, with their line in the file. Nara exports one baby per file: import a second baby from **Settings → Data**. Don't open the export in a spreadsheet app first; re-saving it rounds the times.

For a fresh install, after creating the account:

1. **Add your baby.** Enter the first name, last name (optional), birth date, and — if you want WHO growth percentile charts — sex.
2. **Start tracking.** The main screen shows your baby's dashboard, where you can see today's activity at a glance and log new entries.

To **add another baby** later, tap your current baby's name or photo to open the edit screen; there is an "+ Add Your Baby" button at the top right.

---

## The Dashboard

Your baby's dashboard is organized into tabs. Four are always there; **Day** and
**Routine** are optional and can be switched off per device under
Settings → Preferences → Views.

The screen keeps itself up to date: an entry logged on another phone or tablet
shows up within a second or two, in every interface. Where that live connection
cannot be made, it can take up to 30 seconds.

- **Overview** -- Today's summary at a glance: last feeding, last sleep, last diaper change, and any active timers.

  ![Overview tab](docs/screenshots/Overview.png)

- **Day** -- Everything logged on a single day, in the order it happened: feeds,
  naps, changes, measurements, notes. Use the arrows or the date field to look
  back at any past day. Tap a row to edit that entry. A sleep that started the
  previous evening appears at the top of the day with an arrow, so a long night
  isn't missing from the morning.

- **Routine** -- The last seven days on a 24-hour grid, one column per day. Each
  entry is a coloured mark placed at the hour it happened; sleep and tummy time
  are drawn as bars spanning the hours they cover. This is where a rhythm becomes
  visible — that nights are getting longer, or that feeds have drifted an hour
  later across the week. Use the chips above the grid to hide activity types you
  aren't looking at.

- **Growth** -- Charts showing weight, height, head circumference, and BMI over time, with optional WHO percentile overlays. The page also charts daily feeding, sleep and pumping for the last 30 days. Use **Customize** above the graphs to put them in the order you want and to hide the ones you don't use; **Reset** brings back the original arrangement. The arrangement is saved on the device you set it on, so a phone and a tablet can each show what suits them.

  ![Growth tab](docs/screenshots/Growth.png)

- **Journal** -- A chronological log of all entries. You can filter by activity type to find what you need.

  ![Journal tab](docs/screenshots/Journal.png)

- **Photos** -- A gallery of all photos attached to entries, milestones, measurements, and standalone uploads.

  ![Photos tab](docs/screenshots/Photos.png)

---

## The Simple Interface

BabyTracker has a second, simpler interface for people who only want to log the everyday things. It shows one row per activity (feeding, sleep, diaper, tummy time, pumping) with when it last happened, and a button to log the next one.

| Home | Logging a feeding |
|---|---|
| ![Simple interface: one row per activity with when it last happened](docs/screenshots/Simple-Home.png) | ![Simple interface: the feeding sheet with what, how, amount and when](docs/screenshots/Simple-Feeding.png) |

- **Feeding:** what (breast milk, formula, fortified breast milk or solid food), how, the amount for a bottle or how long for a breastfeed, and when. It opens on what was fed last time. A feed on both breasts asks how long each side took.
- **Diaper:** one tap on Wet, Solid or Wet + solid saves it.
- **Sleep and tummy time:** start a timer and tap **Wake up** or **Finish** later, or log one that already happened.
- **Pumping:** the amount and when. **Each side** asks what the left and the right breast gave and adds the two up; the sheet opens the way the last session was logged.
- **When** is Now, 15 or 30 minutes ago, or a clock time. A clock time means the last time the clock showed it, so "23:40" entered just after midnight is yesterday evening.
- After saving, **Undo** removes the entry again.
- **More options** on every sheet opens the full form (notes, tags, photos, another date).
- **History** shows the day's timeline, where entries can be edited.

Measurements, notes, medications and charts are not in the simple interface; the other two have them.

## The Timeline Interface

A third interface tells the day as a list you add to. Entries run from oldest to newest and end at "Now", right above the buttons that log the next one.

| Home | Logging a feeding | A new entry |
|---|---|---|
| ![Timeline interface: how things stand at the top, then today's entries in order, ending at Now above the buttons](docs/screenshots/Timeline-Home.png) | ![Timeline interface: the feeding tray offers the usual feeds, each saved with one tap](docs/screenshots/Timeline-Feeding.png) | ![Timeline interface: a bottle just logged, with buttons to move it, change the amount or undo it](docs/screenshots/Timeline-Entry.png) |

On a wide screen the list sits beside today so far and the week's sleep:

![Timeline interface on a wide screen](docs/screenshots/Timeline-Desktop.png)

- **The top of the screen** is drawn as the sky at the current time of day, so it is dark at night. It says whether the baby is asleep or awake and for how long, and when the last feed and the last diaper were. When the past week holds enough to go by, it also says about when the next sleep and the next feed usually come. A narrow strip in it shows the last 24 hours, with sleep and feeds marked. With several children, their names stand at the top; tap one to switch.
- **Feeding** says what was fed last and how long ago, and offers the feeds given most often, each with its last amount, so logging a usual feed is one tap on it; **Something else** is for any other. A feed logged with one tap is recorded as 15 minutes long, ending at the time given, as in the simple interface. Under **Something else**, a breastfeed also asks how long it took, starting from how long the last one did, and a feed on both breasts asks for each side. **Diaper** is one tap on Wet, Solid or Wet + solid.
- **Sleep** starts now, or from 15 or 30 minutes ago or another time when the baby went down a while back. A sleep that is already over can be entered with both its times.
- **Sleep, feeding and tummy time** can run as timers. A timed feed asks how it was given when it ends. A feed or tummy time that is being timed has a pause button beside **Finish**, for when the baby takes a break; the time spent paused is not counted. A sleep is paused from the strip that opens when its entry is tapped.
- **More** has tummy time and pumping, and opens the full form for everything else (temperature, measurements, notes, medications, milestones). Pumping takes one amount, or with **Each side** what the left and the right breast gave.
- **A new entry** appears at once, with a strip to move it five minutes earlier or later, change its amount, or **Undo** it. Tapping any entry opens the same strip, with **Edit** for the full form and **Delete**, which asks for a second tap. The amount of a bottle can be put right there at any time, for when less was drunk than was poured.
- **Under each day's name** are the day's feeds and how much they came to, the sleep and the diapers.
- **Other days:** the list starts with today and yesterday. **Show earlier days** goes back through the week, and **Older days** opens any day before that. Tapping a day's date opens that day on its own, from where any other day is a step or a date away.
- **Overview** sits beside the list on a wide screen and behind the chart button on a phone. It compares today so far with a usual day (feeds, how much was drunk, sleep, diapers), shows the week's sleep, and leads to Growth, Routine, Journal and Photos.

## Choosing the Interface

Each person picks theirs under **Settings → Account → Interface**; it follows them to every device. An admin can set it for others under **Settings → Users & Roles**. The same page has **Default interface for everyone**: what every account gets until it chooses its own, so a household can move to another interface in one step instead of changing each person. In a person's own picker, **Default** follows that setting. A single device can use a different one under **Settings → Preferences → Interface on this device**, for example a shared tablet that should always show the simple interface.

## Tracking Activities

### Feedings

Record what your baby eats and how.

- **Type:** Breast milk, formula, fortified breast milk, or solid food.
- **Method:** Bottle, left breast, right breast, both breasts, parent fed, or self fed.
- **Amount and duration:** Optionally record how much (in ml or oz) and how long the feeding lasted.
- **Each side:** A feed on both breasts can also say how many minutes the left and the right side took. The two are shown under the entry.
- **Timer support:** Start a timer when a feeding begins, then log the details when it is done.

### Sleep

Track when your baby sleeps.

- Record a start and end time.
- Mark whether it was a nap or nighttime sleep.
- Timer support: start a timer at bedtime and stop it when your baby wakes.

### Diapers

Log diaper changes quickly.

- Mark the diaper as wet, solid, or both.
- Optionally track the color (black, brown, green, or yellow) -- helpful for newborns.

### Tummy Time

Track tummy time sessions.

- Record a start and end time.
- Add optional milestone notes (e.g., "lifted head for 10 seconds").
- Timer support.

### Temperature

Record temperature readings when your baby is unwell or for routine checks.

### Weight, Height, Head Circumference

Track growth measurements over time. These are displayed as charts on the Growth tab so you can see trends.

If your child's sex is set (in the edit-child screen), you can toggle **WHO** on any of the Weight/Height/Head Circumference/BMI charts to overlay the official [WHO growth percentile curves](https://www.who.int/tools/child-growth-standards). Your child's measurements appear as dots against the 3rd / 15th / 50th / 85th / 97th percentile lines. The overlay is for reference only — consult your paediatrician for medical advice.

The lines are WHO's own figures for every week of the first three months and every month after that, up to 5 years. They are drawn in your device's units, so on a device set to imperial they are in pounds and inches. The Height and BMI lines have a small step at 24 months: WHO measures a child lying down until then and standing afterwards, which comes out 0.7 cm shorter.

### BMI

Body mass index can be calculated automatically from weight and height, or entered manually.

A BMI is calculated for a weight only when a height was measured within three days of it. A baby grows too fast for an older height to do: with a height from a month earlier the BMI would read far too high. So a weight with no height that close gets no BMI, and the BMI tile shows the latest one that could be calculated, with the two measurements it came from and their date.

### Medications

Keep a record of any medications your baby takes.

- Name of the medication.
- Dosage amount and unit.
- Time it was given.

### Milestones

Record your baby's developmental milestones -- first smile, first steps, first words, and everything in between. You can attach a photo to each milestone.

### Notes

A simple way to jot down general observations that do not fit neatly into other categories.

### Pumping

Track pumping sessions with the amount collected and the duration. Today's
sessions appear on the Overview alongside a weekly chart, and the Growth tab
shows 30-day amount and session-count trends.

A session can say what each breast gave instead of one amount: fill in **Left**
and **Right**, and the total is added up for you. The charts and the milk stock
use the total, so they are the same either way.

### Milk stock and uneaten milk

If you pump and store, turn on **Milk stock** in Settings → Preferences → Views.
A card then appears on the Overview showing your running balance:

**pumped − bottles of expressed milk − milk poured away**

Only bottles count against the stash: nursing at the breast never touches it, and
formula never came from it. Fortified breast milk does count, since its base is
thawed expressed milk.

Turning the view on also adds an **Uneaten** action for logging milk that was
prepared but poured away. It's a separate kind of entry on purpose — you thaw
120 mL, the baby drinks 90, and the 30 mL you tip out has to come off the stash
without being counted as a feed.

The figure is an estimate and only reconciles if every pumping session and every
bottle is logged with an amount. If it goes negative, that's information rather
than an error: something isn't being logged — often nursing recorded as a bottle,
or pumping logged without amounts.

---

## Using Timers

Timers make logging faster and more accurate.

1. Tap the timer button on the main screen to start a timer.
2. The timer runs in the background -- you can close the app and come back later.
3. When you are done, tap the timer to open a pre-filled form with the duration already calculated.
4. Timers are per-child, so they will not get mixed up if you are tracking more than one baby.

---

## Photos

- **Attach photos to entries.** When logging a feeding, milestone, measurement, or any other activity, you can attach a photo.
- **Upload photos directly.** Go to the Photos tab to upload photos without attaching them to a specific entry.
- **Profile pictures.** Set a profile picture for each child.
- **Tag photos with children.** Photos can be tagged with one or more children so they appear in the right gallery.
- **Cross-child tagging.** Each gallery only lists photos tagged to the child it belongs to (plus untagged shared photos). To add a second child's tag to a photo, open it in the gallery of a child it is already tagged to and tick the other child's name there — you can't add the first tag to a photo from a sibling's gallery.
- **Click to enlarge.** Tap any photo in the gallery to open it full-screen. Use the left/right arrows (or keyboard arrow keys) to browse, Escape or tap outside to close.
- Untagged photos are treated as shared and will appear in every child's gallery.
- **Deleting.** Deleting a photo that is tagged with several children removes it for all of them only if you may edit photos for each; otherwise it just leaves the galleries you can edit. Deleting an entry or a child also deletes the photos stored for it.
- The gallery displays thumbnails for fast loading; full-resolution originals are used only when a photo is opened or shown in picture frame mode.

---

## Picture Frame Mode

Turn a spare tablet into a digital photo frame that cycles through your baby's pictures.

- **Idle timeout:** In Settings → Preferences → Picture Frame, set an idle timeout so picture frame mode activates automatically after a period of inactivity.
- **Always-on mode:** Add `?slideshow=true` to the URL to start picture frame mode immediately.
- **Filter photos:** In Settings → Preferences → Picture Frame, choose which types of photos to include in the slideshow.
- **Live status overlay:** Optionally show small status items on top of the slideshow — time since last feeding / sleep / diaper, running timers, or the current time. Configurable per-item in Settings → Preferences → Picture Frame → Live status overlay.
- **Live updates:** When someone uploads a new photo anywhere, every active slideshow picks it up within a few seconds and shows it as the next slide — no restart needed.
- **Remote control:** If you have named your device in Settings, you can control picture frame mode from another device via **Settings → Server → Display Control** (admin-only), or via the Display Control API from Home Assistant. Target one device by name or broadcast to every connected display.

---

## Settings

### Per-device vs. shared settings

Some settings are saved **in this device's browser only**, others are stored on the BabyTracker server and **apply to every user and device**. This is intentional — it lets you tailor each device to how it is used:

- A wall-mounted tablet can run in dark theme with a long picture-frame timeout; your phone stays on light theme with no slideshow.
- Your partner can have a different language than you without changing yours.
- A kitchen iPad can hide features you rarely track on that device, keeping the interface simple.
- Form defaults (your preferred feeding type, diaper color, etc.) can differ per device — useful if one device is typically used at night and another during the day.

**Per-device** (saved in the browser, different on every phone/tablet/computer):
- Unit system
- Theme
- Language
- Picture frame timeout and overlay items
- Device name
- Feature visibility toggles
- Optional view toggles (Day, Routine, Milk stock)
- Form defaults (feeding type/method, diaper color, medication dosage unit, auto-calculate BMI)

**Shared** (stored on the server, same for everyone):
- Your user account and password
- Children and all tracked data (feedings, sleep, photos, etc.)
- Backup destinations and their schedules
- API tokens and webhooks
- Users and roles
- TLS/HTTPS certificate, domain, device restart/shutdown (Server tab, admin)

If you clear your browser data or sign in from a new device, the per-device settings reset to defaults — your tracked data is not affected.

Settings are organized into six tabs in the sidebar (fewer if you're not an admin):

- **Preferences** — per-device settings (see below)
- **Data** — export, tags, backups
- **Integrations** (admin) — API tokens, webhooks
- **Server** (admin) — storage, display control, TLS/HTTPS, restart/shutdown
- **Account** — change password, sign out
- **Users** (admin) — users, roles, child access

### Preferences

Everything on this tab is stored in your browser and applies only to this
device. The tab is split into sections:

**Appearance + device**

- **Unit system:** metric or imperial.
- **Theme:** light, dark, or match your system setting.
- **Language:** English, Danish, German, Spanish, French, or Italian.
- **Device name:** give this device a name used for remote display control and HA integrations.

**Picture frame** — all the slideshow controls. Timeout, slide duration,
which child's photos to show, which entry types (milestones, weights…) to
include, and the live status overlay toggles.

**Features** — toggle which tracking features are visible on this device.
If you don't track pumping or medications, for example, you can hide them
to keep the interface simple.

**Views** — extra ways of looking at the data you already track, rather than new
things to track. **Day** and **Routine** add their own tabs and are on by
default; **Milk stock** adds the stash card and the Uneaten action and is off by
default, since it only means anything if you both pump and store. Switching a
view off removes its tab and stops it fetching anything, so the app costs exactly
what it did before.

**Defaults** — save time by setting default values for things you log often:

- Default feeding type and method.
- Default diaper color.
- Default medication dosage unit.
- Auto-calculate BMI from weight + height.

### Data

- **Export as CSV:** Download all your data as a spreadsheet-friendly CSV file.
- **Backup destinations:** Add one or more places where backups should be stored. Each destination is independent — you can mix a local folder with a remote WebDAV server, give them different schedules, retention counts, and encryption settings.
- **Backups:** Create a manual backup, download/restore/delete existing ones, choose which destinations a manual backup should be sent to.
- **Import from Nara Baby (admins):** Add a baby from a Nara Baby export, one file per baby. This works like the first-run import described above, except that there's no unit choice: amounts are saved in this device's unit system, so they show in the same units as your other babies' entries. (BabyTracker stores amounts without a unit, so switching the unit system relabels them rather than converting them.) Nara can include the family's pumping in every child's export; pumping sessions already saved for another baby are skipped unless you tick the box to import them for this baby too. The box starts ticked when that baby has the same name as the one you're importing, since that's usually the same baby imported again, for example after a trial import you're going to delete.

Importing from Baby Buddy is only offered on first run, before any baby has been added.

#### Backup destinations in detail

A fresh install ships with a single **Local** destination pointing at the server's data directory, with a daily 03:00 backup and a 7-backup retention. Click **+ Add destination** to set up more.

**Types**

- **Local path** — any directory on the server. Useful for USB sticks, NFS mounts, or external drives.
- **WebDAV** — generic WebDAV. Works with Nextcloud, ownCloud, Synology WebDAV, Infomaniak kDrive, and similar.
  - For Nextcloud, the URL has the form `https://your-nextcloud/remote.php/dav/files/USERNAME/`.
  - Use a **Nextcloud app password** (Settings → Personal → Security → Devices & sessions), not your login password — especially if 2FA is enabled.
  - **TLS verification** — choose one of:
    - *Verify normally* (default): the server's certificate must be signed by a trusted CA. Works for public providers (Nextcloud Cloud, Infomaniak kDrive) or any server with a Let's Encrypt certificate.
    - *Trust a specific certificate*: for home servers (Synology DSM, TrueNAS, QNAP) that use a self-signed certificate. Click **Fetch certificate**, compare the displayed SHA-256 fingerprint against what your server's admin panel shows, then click OK to pin it. The connection now succeeds only with that exact certificate — an attacker on your network can't swap it out.
    - *Skip verification*: for LAN servers where you accept that an on-network attacker could impersonate the server. Required for plain-HTTP WebDAV (which also sends your credentials and backup contents in cleartext — avoid except on fully trusted wired LANs).
- **S3-compatible** — AWS S3 and any service speaking the S3 API: Cloudflare R2, Backblaze B2, MinIO, Wasabi, DigitalOcean Spaces, etc.
  - **Bucket / Region / Prefix** — bucket name, region (`auto` for R2, `us-east-1` etc. for AWS), and optional key prefix (a folder within the bucket).
  - **Access Key ID / Secret Access Key** — prefer scoped credentials. A minimal policy only needs `PutObject`, `GetObject`, `DeleteObject` and `ListBucket` on the single bucket. **Do not use account-wide or root keys** — a leak could cost real money.
  - **Endpoint URL** — leave blank for AWS. For other services, use the provider's endpoint (e.g. `https://<account-id>.r2.cloudflarestorage.com` for R2, `https://minio.internal:9000` for self-hosted MinIO).
  - **Use path-style addressing** — enable for MinIO, R2, and most non-AWS providers. Disable for AWS.
  - **Hardening worth doing on the bucket side:** enable object versioning so a leaked key can't permanently delete old backups, and set a lifecycle rule to expire non-current versions after 30 days.
  - Credentials entered here are **encrypted at rest** in the BabyTracker database using a key derived from the server's JWT secret — a leaked DB dump alone is not enough to recover them.

**Per-destination settings**

- **Schedule** — choose a preset (Off, Hourly, Every 6h, Every 12h, Daily, Weekly) or click **Custom** to enter your own cron expression. The friendly summary below ("Daily at 03:00", etc.) tells you exactly what's about to happen. Schedules run in the server's local timezone.
- **Retention** — how many backups to keep at this destination. Older ones are pruned after each successful upload.
- **Encryption** — opt in to AES-256-GCM with a passphrase you choose. The passphrase is needed to restore. You can let the server store it (required for scheduled backups, but reduces protection if the server itself is compromised), or be prompted manually for each backup.
- **Test** — verifies connectivity (and credentials, for WebDAV) before the first scheduled run.

**Restoring**

- From an existing instance: pick a destination, select a backup from the list, and restore. If the backup is encrypted, you'll be asked for the passphrase. You can also restore by uploading a `.tar.gz` (or `.tar.gz.enc`) file directly.
- On a brand-new instance: the first-boot screen has a **Restore from a backup** option. After the restore completes, sign in with the credentials from the original server — the backup includes the user accounts.
- Restore always wipes and recreates the database schema. The **Delete photos not in this backup** checkbox controls what happens to existing photo files: leave it unchecked when your photos directory is shared with another app (e.g. Home Assistant media), check it for a clean restore on a dedicated install.

### Integrations (admin only)

- **API tokens:** Create tokens so external systems (Home Assistant, scripts, etc.) can read or write your data. Choose Read only or Read & Write scope; Full access also lets the token administer the instance (users, backup downloads and restore, settings), so keep it for tools you trust as much as your own account.
- **Webhooks:** Send HTTP notifications to another system whenever data changes. Useful for triggering automations outside BabyTracker.

### Server (admin only)

- **Storage:** Disk usage for the system and (where applicable) the BabyTracker data volume, with colour-coded progress bars that turn orange >75% and red >90%.
- **Display control:** Push picture frame on/off to specific tablets or broadcast to every connected device. The list shows which devices are currently connected via SSE.
- **TLS / HTTPS:** Configure a Let's Encrypt certificate via DNS-01 challenge with Cloudflare, Route53, DuckDNS, Namecheap, or Simply.com. Auto-renews 30 days before expiry. The server starts immediately with a self-signed certificate; the Let's Encrypt cert is obtained in the background and swapped in without a restart.
- **Custom domain** (appliance mode only): point a domain at the device.
- **Restart / Shut down** (appliance mode only): safely reboot or power down the device.

### Account

- **Change password:** update your login password.
- **Sign out:** log out of this browser.

### Users & Roles (admin only)

- **Create accounts:** Add user accounts for partners, grandparents, or caregivers.
- **Create custom roles:** Define roles with specific permissions per feature (none, read, or write).
- **Grant access:** Assign users access to specific children with specific roles.
- **Reset passwords:** Reset the password for any user account.

---

## Multi-Child Support

- Add multiple children from the dashboard.
- Switch between children using the selector at the top of the screen.
- Each child has independent data, photos, and a profile picture.
- Users can be granted access to specific children, so you can share selectively.

---

## Home Assistant

If you use Home Assistant, there is a dedicated integration that exposes per-child sensors, fires events when new activity is logged, and provides services to log activities from automations. See the [babytracker-homeassistant](https://github.com/mbentancour/babytracker-homeassistant) repository for installation and examples.

Typical things you can do:

- Show a card on your dashboard with "last feeding was 2h 15m ago"
- Get a phone notification if temperature is above 38°C
- Turn on a nightlight when a sleep timer is running
- Tap a button to log a wet diaper without opening the app
- Start the picture frame slideshow on a bedroom tablet when the lights go off

## Tips

- **Use timers for feedings and sleep.** They make logging much faster and you will not have to remember exact start times.
- **Check the Journal tab for patterns.** It is a great way to spot trends in sleep, feeding, or diaper changes.
- **Set up at least one off-machine backup destination.** Go to Settings > Data > Backup destinations and add a WebDAV (Nextcloud, etc.) target. A backup that lives only on the same SD card as the database is one card failure away from being useless.
- **Try picture frame mode on a tablet.** It is a lovely way to display your favorite baby photos as a screensaver when the tablet is not in use.
