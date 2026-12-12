# Rydr

A self-hosted training log for **one person**. Upload your rides, runs and
walks, look at them on a map and see how *you* improve over time. No
followers, no kudos, no leaderboards.

Rydr is a single Go binary with an SQLite database. It runs comfortably next to
other services on a small home server.

## Status

Early. Working today:

- Account setup on first start, login (Argon2id, throttled after failed attempts)
- Upload of FIT, GPX and TCX files (also gzip-compressed) in the browser or with `rydr import`
- Strava account export import (activities, titles, descriptions, photos) in the browser – chunked and resumable,
  so it works behind Cloudflare's 100 MB limit – or with `rydr import-strava`; the CSV may be in any language
  and the import can be repeated
- Photos: upload from the phone, EXIF orientation/time/position, scaled copies without metadata, gallery,
  lightbox, photos on the map
- Duplicate detection: the same file, or the same sport starting within a minute
- Activity list with search and filter, and an overview with week, month and year totals and a weekly streak
- Activity page with metrics, a map (Leaflet + OpenStreetMap), an elevation/heart rate/power/speed chart, laps,
  editing, deleting and downloading the original file
- Your own progress, compared only with yourself: power curve per year, best times over distances, badges for
  new personal bests, time in power and heart rate zones (FTP and maximum heart rate are estimated unless you
  enter them), weekly/monthly/yearly volume, a year comparison with an optional yearly goal, streaks and an
  activity calendar
- Training load, fitness, fatigue and form; FTP history from ramp or 20-minute tests and estimates
- Routes you repeat are recognised by themselves; segments you mark on an activity's chart are found in all
  activities; personal rankings only, no leaderboards; a heatmap of everything outdoors
- A Strava-compatible API for apps (see below)
- English and German, light and dark mode, usable on a phone

Planned: release polish. See [PLAN.md](PLAN.md) (German).

## Running with Docker and a Cloudflare Tunnel

1. In Cloudflare Zero Trust create a tunnel (*Networks → Tunnels*) and add a public hostname, e.g.
   `rydr.example.org`, with the service `http://rydr:8080`. Copy the tunnel token.
2. On the server:

   ```sh
   git clone <this repository> rydr && cd rydr
   cp .env.example .env    # fill in RYDR_BASE_URL, RYDR_TIMEZONE, your uid/gid and the tunnel token
   mkdir -p data
   docker compose up -d --build
   ```

3. Open your hostname and create the account.

Uploads go through Cloudflare, which limits a request to 100 MB. Single
activity files are far below that.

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

Everything lives in the data directory. Back it up as a whole; for a
consistent database copy while Rydr is running, use
`docker compose exec rydr /rydr backup /data/backup.db` first.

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
