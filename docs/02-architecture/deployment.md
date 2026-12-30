# Deployment

## Current deployment

Compose builds the Go services and Nginx locally, runs Mosquitto 2, and
connects all five containers to one bridge network (`backend`).

| Service | Current role | Host-facing ports |
| --- | --- | --- |
| `nginx` | HTTP reverse proxy and MQTT-over-WebSockets proxy | `127.0.0.1:8088` |
| `api` | Go HTTP server; exposes health and device routes | None |
| `publisher` | Delivers pending SQLite outbox status events to MQTT | None |
| `ingestion` | Fetches provider schedules and consumes status events into SQLite | None |
| `mqtt` | Mosquitto broker with MQTT and WebSocket listeners | None |

Nginx proxies `/api/` and `/health` to `api:8080` without stripping the path,
and `/mqtt` to Mosquitto at `mqtt:9001` with WebSocket upgrades. Publisher
connections use the broker's internal listener. Access logs are disabled and
caller-supplied forwarding headers are stripped. Host users and other
containers on this network can reach plaintext internal services; treat the
host and bridge as trusted, and restrict Docker access.

The Compose file bind-mounts `./data` into the API, ingestion, and publisher
containers and Mosquitto's `config`, `data`, and `log` directories from
`./mosquitto`. Mosquitto has
persistence enabled and writes its database under `/mosquitto/data`; its
configured log destination is stdout, so container logs are the active log
stream despite the mounted log directory. The API, ingestion, and publisher use the same
`DATABASE_PATH` (default `/app/data/rocket-tracker.db`) to share SQLite data.

The server connects to MQTT in the background and retries failed or lost
connections with capped exponential backoff; broker unavailability does not
prevent the HTTP server from starting. The publisher connects to MQTT using
environment-provided broker and authentication settings. Compose loads these
from the local `.env` file; keep that file private and out of documentation and
source control. The broker configuration disables anonymous access and
references a password file. Do not copy credentials into this document,
Compose values, logs, or examples.

## Funnel and device provisioning

Funnel is public, not a private VPN. On the host, enable the tailnet's Funnel
and HTTPS prerequisites and configure Funnel to forward HTTPS to the
loopback listener, for example `tailscale funnel --bg 8088`. Consult the
current Tailscale documentation for policy and hostname requirements. Check
`tailscale funnel status` and use the assigned `https://<host>.<tailnet>.ts.net`
origin for the API and `wss://<host>.<tailnet>.ts.net/mqtt` for MQTT. This
configuration is not applied by Compose. Funnel terminates TLS; traffic from
Funnel to loopback and across the Docker bridge is plaintext. Protect those
boundaries and do not publish internal ports.

After the API starts and creates/migrates the database, provision each device
locally (simple URL-safe IDs such as `device-1` are recommended):

```sh
docker compose exec -T api ./device-credentials register device-1
docker compose exec -T api ./device-credentials issue device-1
docker compose exec -T api ./device-credentials list device-1
docker compose exec -T api ./device-credentials revoke device-1 CREDENTIAL_ID
docker compose exec -T api ./device-credentials revoke-all device-1
```

`issue` prints its token once, only to stdout. Configure the registered ID as
`API_DEVICE_ID` and provision its token privately as `API_DEVICE_TOKEN`; do not
pass the token in command arguments, record it in logs,
or store it in source control. The database stores a SHA-256 verifier, not the
token. The CLI requires an existing database; the configured `DATABASE_PATH`
must be the same as the running API's. MQTT usernames, passwords and Mosquitto
ACLs are provisioned independently.

For staged rotation, issue a second token, install it on the device, verify
access, then revoke the old credential by ID. If compromised, use `revoke-all`
and issue a replacement securely. Device bearer tokens permit compact launch
reads, only their own heartbeat, OTA releases, and the shared test
launch-time override; all other API routes are denied. Invalid
tokens receive 401, forbidden operations 403, and unavailable authentication
storage 503. `/health` is public. HTTP admin authentication is not implemented.

Use secure local secret storage and restrict file and Docker permissions.
`depends_on` controls ordering, not readiness. Configure and maintain a trusted
CA chain for both firmware HTTPS and WSS, matching the public Funnel hostname.
Verify certificate renewals and CA transitions before deploying to devices.

## Publishing firmware updates

The OTA endpoints are disabled unless both `OTA_STORAGE_DIR` and
`OTA_PUBLIC_ORIGIN` are set. In the Compose `.env`, set `OTA_STORAGE_DIR` to
`/app/ota` and `OTA_PUBLIC_ORIGIN` to the public HTTPS origin, for example
`https://host.tailnet.ts.net` (no path or trailing query). Compose mounts the
host `./ota-releases` directory there read-only for the API. Create that
directory before starting Compose, restrict access to trusted administrators,
and protect backups: firmware images contain device credentials. The directory
is ignored by Git and excluded from Docker build contexts.

Each device polls `GET /api/v1/ota/manifest` and downloads
`GET /api/v1/ota/firmware/<version>` with its existing bearer token. The API
constructs the manifest URL from `OTA_PUBLIC_ORIGIN` and calculates the image
SHA-256. Missing releases return 404; disabled OTA returns 503.

`OTA_RELEASE_MODE` selects the release layout:

- `global` (the default): all authenticated devices receive the same release,
  stored directly in `OTA_STORAGE_DIR` as `version.txt` and `<version>.bin`.
- `per-device`: the API uses the authenticated identity, not a caller-supplied
  device ID, to select a separate release directory as described below.

**Global releases are downloadable by every authenticated device.** Do not use
global mode for firmware containing device-specific credentials or configuration:
every device would receive them. Existing per-device installations must set
`OTA_RELEASE_MODE=per-device` to keep using their existing directories.

For a local server using per-device mode, from the repository root run
`bash firmware/scripts/release-ota.sh <version>`. It updates the configured
version, builds for the configured device and publishes the image and version
marker. See [firmware development](../../firmware/FIRMWARE_DEVELOPMENT.md)
for prerequisites, validation limits and failure behavior.

Alternatively, publish manually:

1. Build firmware appropriate for the selected mode and increase its positive
   integer `OTA_FIRMWARE_VERSION`. The build's version must match the published
   version. For per-device mode, preserve that device's Wi-Fi, MQTT and API
   credentials; for global mode, do not embed device-specific credentials.
2. In per-device mode, compute the directory name as the lowercase SHA-256 of
   the exact UTF-8 device ID, with no newline:
   `printf %s "$DEVICE_ID" | shasum -a 256`. Create `ota-releases/<digest>/`
   with access restricted to administrators. In global mode, use
   `ota-releases/` directly instead.
3. Copy `.pio/build/esp32-c3/firmware.bin` to a temporary file in that
   directory, then rename it to `<version>.bin`. Never overwrite a published
   version; keep older images while downloads may be in flight.
4. Write the decimal version followed by a newline to a temporary file in the
   same directory and atomically rename it to `version.txt`. This publishes the
   release. The API serves regular images up to 1,966,080 bytes. Keep files
   immutable after publication and ensure the API container can read them.

Configure the device with `OTA_AUTHENTICATED=1`, the same public origin in
`OTA_MANIFEST_URL` followed by `/api/v1/ota/manifest`, and a trusted
`OTA_CA_CERT`. The first authenticated-OTA build requires serial flashing.
Updates are not signed, do not automatically roll back, and reboot immediately
after installation. TLS terminates at Funnel; protect the host and Docker
network against access to internal plaintext traffic and private release files.

## Migration and rollback

Back up the SQLite database consistently (including WAL state) before
upgrading. Existing databases with the current baseline migrate automatically,
preserving devices; unsupported older schemas need a new database. Stage
credentials and firmware before switching public traffic. To roll back, first
disable Funnel or otherwise isolate public access: previous versions may allow
anonymous API access. Restore the prior application and a verified compatible
database backup if needed, accounting for writes lost since backup. Never
expose a rollback version without equivalent access controls.

Configuration belongs in these categories: Compose service/build, network,
port, restart, and volume settings; Nginx route, forwarded-header, and
WebSocket timeout settings; Mosquitto listener, authentication, persistence,
and logging settings; and private runtime environment values for broker
connection and authentication. Provider credentials are supplied privately as
`ORBITALRADAR_COOKIE` and `ORBITALRADAR_TOKEN`, with an optional matching
`ORBITALRADAR_USER_AGENT`; they may expire. Keep environment values and password-file
contents out of shared configuration examples.

## Data, simulation, and recovery

The current code does not implement a dashboard or a recovery/restore workflow.
The ingestion service atomically stores provider stream status transitions and
outbox events. Run exactly one publisher per database; it retries pending
events and records broker acknowledgments. Monitor publisher logs, outbox
backlog and disk use: published entries are not automatically deleted.
Snapshot sync status changes do not currently produce outbox events.
Telemetry and trajectory content used by a demo or future interface is
simulated, not live vehicle data, and must be clearly labeled as simulated.
Do not treat the current stack as a source of operational flight telemetry.

Mosquitto persistence and the mounted data directories provide storage
locations, but they do not by themselves constitute a tested backup or
recovery plan. For a private installation, arrange protected backups of
Mosquitto's persistent data and any application data that is actually written,
store backups separately from the host, and test restore procedures before
relying on them. Recovery steps, retention, and recovery objectives have not
yet been implemented or verified in this repository.
