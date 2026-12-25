# Rocket Tracker

Rocket Tracker is a prototype for following upcoming rocket launches on an
ESP32 device with an OLED display. A Go backend provides HTTP endpoints and
uses MQTT for status messages.

## Project components

- `backend/` — Go API, database, and MQTT services.
- `firmware/` — PlatformIO firmware for ESP32.
- `mosquitto/` — MQTT broker configuration.
- `docs/` — Project requirements, design, and architecture.

The project is under active development. The ingestion service retrieves
launch schedules and status events from the configured provider; some MQTT
messages are still placeholders. Telemetry and
trajectory features are planned simulations, not live rocket data.

## Run with Docker Compose

You will need Docker and Docker Compose. Create a local `.env` file with the
MQTT settings `MQTT_BROKER`, `MQTT_USERNAME`, and `MQTT_PASSWORD`, then start
the services:

```sh
docker compose up --build
```

The reverse proxy listens only at `127.0.0.1:8088`; its public HTTPS/WSS
endpoint requires a separately configured Tailscale Funnel. Local health is
available at [http://127.0.0.1:8088/health](http://127.0.0.1:8088/health).
See [deployment](docs/02-architecture/deployment.md) for provisioning,
Funnel, rotation, and rollback.

The API and ingestion service share `./data/rocket-tracker.db` by default.
If overriding `DATABASE_PATH` for Compose, use a path inside `/app/data`.
Back up the database before upgrading. Databases using the current baseline
are migrated automatically; older unsupported schemas require a new database.
The ingestion service uses the single provider configured in the database.
Set `ORBITALRADAR_COOKIE` and `ORBITALRADAR_TOKEN` in the private `.env`
when required by the provider; never commit their values. If the cookie is
bound to a browser user agent, set `ORBITALRADAR_USER_AGENT` to match.
These credentials can expire and must be refreshed manually.

Ingestion fetches a complete schedule at 00:00 UTC, on first startup, and
after a missed or failed sync. Failures are logged and retried every five
minutes. The optional event stream reconnects after disconnection. Status
events are stored in SQLite; this does not yet publish those events to MQTT.
Only launches with a matching seeded rocket name are imported. The provider
response and streaming endpoint may change, and live access requires valid
provider credentials.

## API

- `GET /health` — public service health
- `GET /api/v1/launches/next/compact` — device bearer token required
- `POST /api/v1/devices/heartbeat` — own device token required; returns
  `204` with no action or `200 {"config":true}` when an action is pending
- `GET /api/v1/devices/config` — own device token required; returns one pending
  `{"brightness":N}` or `{"resetNvs":true}` payload, then consumes it
- `POST /api/v1/devices/{device_id}/heartbeat` — legacy compatibility route;
  the bearer token must match the path device
- `POST /api/v1/testlaunch/time` — device bearer token required; send
  `{"time":120}` to override the next launch time to 120 seconds from now
  for testing. The override is shared by devices in the API process, is
  discarded on restart, and does not change the stored schedule.
- `PUT /api/v1/admin/devices/{device_id}/config` — `Bearer <ADMIN_API_TOKEN>`
  admin authorization; accepts exactly `{"brightness":N}` or
  `{"resetNvs":true}`
- `PUT /api/v1/admin/devices/{device_id}/brightness` — admin authorization;
  accepts `{"brightness":N}` with `N` from 0 through 255
- `POST /api/v1/admin/devices/{device_id}/reset-nvs` — admin authorization;
  queues `{"resetNvs":true}`

Set `ADMIN_API_TOKEN` to enable administrative configuration endpoints.
Other device API operations are denied. MQTT credentials and ACLs are separate
from HTTP and admin tokens.

## Firmware

Install PlatformIO, copy `firmware/example/config.example.h` to
`firmware/secrets/config.h`, and provision Wi-Fi, MQTT, the device HTTP token,
HTTPS/WSS URLs, and trusted CA certificates locally.
Build the firmware with:

```sh
pio run -d firmware
```
