# Rydr

A self-hosted training log for **one person**. Upload your rides, runs and
walks, look at them on a map and see how *you* improve over time. No
followers, no kudos, no leaderboards.

Rydr is a single Go binary with an SQLite database. It runs comfortably next to
other services on a small home server.

*Deutsch: [README.de.md](README.de.md)*

## What it does

- **Upload** FIT, GPX and TCX files (also gzip-compressed) in the browser, from the command line or from apps
  through a Strava-compatible API. The original file is always kept, so everything can be recomputed when Rydr
  gets better (`rydr reprocess`).
- **Take over a Strava account export**: activities, titles, descriptions, photos and bikes. The CSV may be in
  any language, the import can be repeated, and the browser uploads the ZIP in parts so it passes Cloudflare's
  100 MB limit.
- **Duplicates** are recognised (the same file, or the same sport starting within a minute), so during a
  transition apps can upload to Strava and Rydr at the same time.
- **Each activity**: map with photos, elevation/heart rate/power/speed/cadence chart, laps, time in zones, power
  curve against your best of the previous 90 days, badges for personal bests; edit, download, join activities
  recorded in parts.
- **Progress, compared only with yourself**: power curve per year, best times over distances, weekly/monthly/yearly
  volume, a year comparison with an optional goal, streaks and an activity calendar, training load, fitness and
  form, FTP history. Filter by sport and by outdoors or trainer/virtual.
- **Routes** you repeat are recognised by themselves; **segments** you mark on an activity's chart are found in
  all activities; personal rankings only. A **heatmap** of everything outdoors.
- **Bikes** with a default for new rides outdoors and kilometres per bike.
- **Photos** from the phone (JPEG, HEIC, PNG, WebP): EXIF orientation, time and position (or the position on the track at that time),
  scaled copies without metadata.
- English and German (from the browser's language), light and dark mode, usable on a phone.
- **Installable web app**: add Rydr to the home screen (on Android: Chrome menu → *Install app*). It then appears in
  the share menu: share a FIT/GPX/TCX file from any app, or photos from the gallery. Photos go to the activity that
  was under way when they were taken, or to one you choose. Sharing needs HTTPS (or `localhost`).

Not included, on purpose: followers, kudos, leaderboards, clubs, a native mobile app.

## Running with Docker and a Cloudflare Tunnel

A Cloudflare Tunnel makes Rydr reachable at your own domain without opening a port on your router. You need a
domain on Cloudflare (the free plan is enough) and a server with Docker.

1. **Create the tunnel.** In the Cloudflare dashboard go to *Zero Trust → Networks → Tunnels*, create a tunnel
   of type *Cloudflared* and choose *Docker* as the environment. Copy the token from the command it shows
   (the long string after `--token`); you don't need to run that command.
2. **Add a public hostname** to the tunnel, e.g. `rydr.example.org`, with service type `HTTP` and URL
   `rydr:8080` (the container's name in `docker-compose.yml`).
3. **Start Rydr** on the server:

   ```sh
   git clone <this repository> rydr && cd rydr
   cp .env.example .env    # fill in RYDR_BASE_URL, RYDR_TIMEZONE, your uid/gid (id -u, id -g) and the token
   mkdir -p data
   docker compose up -d --build
   ```

4. **Create your account**: open your hostname. As long as there is no account, Rydr shows a setup page.
   Do this right away, before anyone else finds the address.

Rydr has its own login, so don't put a Cloudflare Access policy in front of it: the apps' uploads and their
OAuth sign-in could not pass it.

**First steps:** under *Settings*, enter your FTP, weight and maximum heart rate if you know them (otherwise Rydr
estimates FTP and maximum heart rate from your activities). Import your Strava export under *Upload → Strava
import*, and register your apps under *Settings → Apps*.

**Updating:** `git pull && docker compose up -d --build`. The database is migrated on start. After an update that
improves the file parsers, `docker compose exec rydr /rydr reprocess` recomputes all activities.

**Without Cloudflare:** remove the `cloudflared` service, publish port 8080 and put Rydr behind a reverse proxy
with HTTPS. In `docker-compose.yml`, set `RYDR_CLIENT_IP_HEADER` to the header your proxy puts the client's
address in (e.g. `X-Real-IP`), or remove it.

## Configuration

All settings are environment variables:

| variable | default | meaning |
|---|---|---|
| `RYDR_DATA` | `./data` (`/data` in Docker) | data directory: database, original files, photos |
| `RYDR_LISTEN` | `:8080` | listen address |
| `RYDR_BASE_URL` | – | public address, e.g. `https://rydr.example.org`; enables secure cookies and checks the origin of form posts |
| `RYDR_TIMEZONE` | `TZ`, else the system's | time zone for files that don't record theirs (GPX, TCX) |
| `RYDR_CLIENT_IP_HEADER` | – | header with the real client address from a trusted proxy, e.g. `CF-Connecting-IP` |
| `RYDR_TILE_URL` | OpenStreetMap | map tile URL template |
| `RYDR_TILE_ATTRIBUTION` | OpenStreetMap | attribution shown on the map (HTML) |

## Command line

```
rydr serve              run the web server (default)
rydr import FILE…       import activity files
rydr import-strava ZIP  take over a Strava account export
rydr reprocess          recompute all activities from their original files
rydr passwd             set a new password (reads it from stdin)
rydr backup FILE        write a consistent copy of the database to FILE
```

In Docker: `docker compose exec rydr /rydr passwd`.

## Apps (Strava-compatible API)

Apps that upload to Strava can upload to Rydr with little change: Rydr speaks
the same OAuth flow and the part of Strava's API v3 that upload apps use. In the
app, replace `https://www.strava.com` with your Rydr address.

1. In Rydr, *Settings → Apps → Register an app*: give it a name and the
   callback domain (the host of the app's redirect URI, usually `localhost`).
   Rydr shows a client ID and a client secret – the secret only once.
2. Enter both in the app and connect. The browser shows Rydr's consent page.

| Endpoint | |
|---|---|
| `GET /oauth/authorize`, `GET /oauth/mobile/authorize` | consent page (needs the Rydr login) |
| `POST /oauth/token` | `authorization_code` and `refresh_token`; access tokens last 6 hours |
| `POST /oauth/deauthorize` | ends the connection |
| `GET /api/v3/athlete` | |
| `GET /api/v3/athlete/activities` | `page`, `per_page`, `before`, `after` |
| `GET /api/v3/activities/{id}` | |
| `PUT /api/v3/activities/{id}` | `name`, `description`, `sport_type`/`type`, `trainer` (JSON or form) |
| `GET /api/v3/activities/{id}/streams` | `keys` (time, latlng, distance, altitude, velocity_smooth, heartrate, cadence, watts, temp), `key_by_type` |
| `POST /api/v3/uploads` | multipart `file`, `data_type`, `name`, `description`, `external_id`, `trainer`; processed at once, so the reply already carries `activity_id` |
| `GET /api/v3/uploads/{id}` | |
| `GET /api/v3/athlete/routes` | empty for now |

Scopes are Strava's (`read`, `activity:read`, `activity:read_all`,
`activity:write`, …). A duplicate upload answers, as Strava does, with an
error such as `ride.fit duplicate of /activities/123`.

## Backup

Everything Rydr keeps lives in the data directory (`./data` next to `docker-compose.yml`):

| | |
|---|---|
| `rydr.db` (+ `-wal`, `-shm`) | the database: activities, analyses, settings, accounts |
| `originals/` | every uploaded file, unchanged |
| `photos/` | the photos and their scaled copies |
| `import/` | Strava exports waiting to be imported; not needed in a backup |

Copying the database file while Rydr runs can catch it in the middle of a write. `rydr backup` writes a
consistent copy instead, and replaces the previous copy only when the new one is complete. So back up in two
steps, e.g. nightly with cron on the server:

```sh
cd /path/to/rydr
docker compose exec -T rydr /rydr backup /data/backup.db
rsync -a --delete --exclude import/ --exclude 'rydr.db*' data/ /mnt/backup/rydr/
```

`backup.db` is in that copy; the live database files are left out on purpose.

**Restore:**

```sh
docker compose down
cp -a /mnt/backup/rydr/. data/          # originals/, photos/ and backup.db
mv data/backup.db data/rydr.db
rm -f data/rydr.db-wal data/rydr.db-shm
docker compose up -d
```

Even without a database backup no recording is lost: uploading the files in `originals/` again brings the
activities back, though not their titles, descriptions, photos and bikes, which only the database holds.

## Development

Requires Go 1.27+.

```sh
go test ./...
RYDR_DATA=./data go run ./cmd/rydr
```

Real recordings stay out of the repository (they reveal where people live).
To check the parsers against your own files:
`RYDR_SAMPLES=/path/to/files go test ./internal/formats -run RealFiles -v`.

## Licence

Rydr is free software under the [GNU Affero General Public License v3.0](LICENSE).
If you run a modified version as a network service, you have to offer its source code to its users.

Leaflet is included under its BSD-2-Clause licence (`internal/web/static/vendor/leaflet/LICENSE`).
