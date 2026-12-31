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

You will need Docker and Docker Compose. Follow the
[Dynamic Security bootstrap and migration](docs/02-architecture/deployment.md#dynamic-security-bootstrap-and-migration)
steps before starting the services. Keep the local `.env` private; it contains
the broker-management and service MQTT secrets.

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
  configuration action, then consumes it. Supported payloads include
  `{"brightness":N}` (`N` from 0 through 255),
  `{"timezone":{"name":"America/Los_Angeles","posixRule":"PST8PDT,M3.2.0,M11.1.0"}}`,
  `{"timeFormat":"12-hour"}` or `{"timeFormat":"24-hour"}`,
  `{"dateFormat":"DD/MM"}`, `{"dateFormat":"MM/DD"}`, or
  `{"dateFormat":"YYYY-MM-DD"}`,
  `{"nightBrightness":{"enabled":true,"start":"22:00","end":"06:00","brightness":32}}`,
  `{"wifi":{"ssid":"Rocket WiFi","password":"network-password"}}`.
  Only one action is returned per response. Different settings remain queued
  together; a later change to the same setting replaces its pending value.
- `GET /api/v1/devices/initial-config` — own device token required; returns
  the initial template for a newly registered device, or `204` for devices
  registered before this feature. This endpoint is repeatable and does not
  consume a queued action.
- `POST /api/v1/devices/{device_id}/heartbeat` — legacy compatibility route;
  the bearer token must match the path device
- `POST /api/v1/testlaunch/time` — device bearer token required; send
  `{"time":120}` to override the next launch time to 120 seconds from now
  for testing. The override is shared by devices in the API process, is
  discarded on restart, and does not change the stored schedule.
- `PUT /api/v1/admin/devices/{device_id}/config` — `Bearer <ADMIN_API_TOKEN>`
  admin authorization; accepts exactly one supported configuration action
- `PUT /api/v1/admin/devices/{device_id}/brightness` — admin authorization;
  accepts `{"brightness":N}` with `N` from 0 through 255
- `PUT /api/v1/customer/devices/config?device_id=...` — customer session,
  exact dashboard Origin, and CSRF token required; queues one supported
  firmware configuration action for an owned device.
- `GET /api/v1/customer/devices/initial-config?device_id=...` — returns the
  initial template for an owned device. Administrators can use
  `GET /api/v1/admin/devices/initial-config?device_id=...`.

The customer and admin device lists include `configuration` and
`configuration_status` for each device. The configuration combines initial
defaults with the last successfully queued value of each setting and persists
after delivery. Its status is `assumed`, not confirmation that the device
applied the values. Older devices can have `null` or partial configurations;
unknown settings are omitted. Wi-Fi passwords are never returned, and the
saved Wi-Fi SSID is removed when a device is released.

Initial templates use the firmware defaults for brightness, timezone, time and
date formats, and night brightness. Their `status` is `assumed`: the API has
not verified that the device fetched or applied the template, and subsequent
queued changes do not update it. Existing devices are not backfilled. After
enrollment acknowledgment, compatible firmware must fetch and apply the
template itself; the existing firmware and dashboard need separate updates.
The template's field names follow the API configuration action schema, not
necessarily the representation used internally by firmware. In particular,
the current firmware uses `timezone.posix`, `12h`/`24h`, and `nightMode`;
integration must map `posixRule`, `12-hour`/`24-hour`, and
`nightBrightness` accordingly.

Timezone names must resolve as IANA zones; the POSIX rule is passed to the
device and must be non-empty ASCII without whitespace. Night schedule times
are local `HH:MM`, must differ, and may cross midnight. Wi-Fi SSIDs are 1–32
bytes; passwords are at most 64 bytes (empty for an open network). The device
retains its existing Wi-Fi credentials unless it successfully connects using
the new network credentials.

Set `ADMIN_API_TOKEN` to enable administrative configuration endpoints.
Other device API operations are denied. MQTT credentials and ACLs are separate
from HTTP and admin tokens.

## Server enrollment

The enrollment contract is additive and leaves legacy device bearer credentials
working. Enrollment APIs are disabled unless `ENROLLMENT_ENABLED=true`,
`BROKER_PROVISIONING_READY=true`, and `ENROLLMENT_ESCROW_KEY` is configured as
a stable 32-byte value encoded as base64. Keep the readiness flags false until
the Dynamic Security plugin is bootstrapped, broker provisioning is verified,
and compatible firmware is available.
Back up the escrow key with the SQLite database; changing or losing the key
invalidates pending credential escrow and must be handled as a failed enrollment.

Administrative routes include `POST /api/v1/admin/factory-devices` and
`GET|POST /api/v1/admin/invitations`; resend and revoke are also available.
Factory public keys are uncompressed SEC1 P-256 points (65 bytes, beginning
with `04`), encoded as unpadded base64url. The P-256 migration requires an
empty factory registry and fails without deleting existing records. Customer
sessions are issued by `POST /api/v1/customer/auth/sign-in`; customer
credentials are accepted only for the customer role and mutations require an
exact `Origin` and `X-CSRF-Token`. Session refresh/logout routes are
`GET /api/v1/customer/auth/session` and `POST
/api/v1/customer/auth/sign-out`. Enrollment uses
`/api/v1/enrollment/challenge`, `/start`, `/poll`, and `/ack`; claims use
`POST /api/v1/customer/claims/status` and `/claims` with a one-time
enrollment code. Customer devices and actions are scoped to the authenticated
owner.

Enrollment protocol `2` signs the UTF-8 bytes
`enrollment-v2\n{factory_id}\n{challenge_id}\n{nonce}\nenroll\n2\n{verifier}`
with ECDSA P-256 and SHA-256. The signature is the 64-byte big-endian
`r || s` representation encoded as unpadded base64url. The device persists
its random 32-byte verifier before requesting a challenge, then submits
`factory_id`, `challenge_id`, `nonce`, `action` (`enroll`), `protocol` (`2`),
`verifier`, and `signature` to `/start`. The start response includes
`expires_in_seconds` and `poll_interval_seconds`. Polling uses `/poll` with
`enrollment_id` and `verifier`; when `state` is `credentials_pending`, the
response includes `device_id`, `api.token`, and `mqtt.username`/`mqtt.password`.
The device uses its configured `MQTT_SUBSCRIBE_TOPIC`, durably stores the
credentials, and sends `/ack` with `enrollment_id`, `verifier`, and
`api.token`. Acknowledgment returns `state: active`. The API credential
cannot authenticate before acknowledgment. An expired start or pending
acknowledgment returns HTTP 410, requiring a new verifier and enrollment.
Claims do not establish ownership until the device acknowledges its
credentials. A new enrollment with a new verifier supersedes any incomplete
enrollment and revokes its pending credentials. An acknowledged device cannot
be claimed by another customer until its owner completes release.

An administrator can expire an incomplete enrollment immediately with
`POST /api/v1/admin/devices/enrollment/cancel?device_id=...` (empty body).
The device receives HTTP 410 on its next poll or acknowledgment and must start
again with a new verifier. Pending broker credentials are revoked asynchronously;
starting again may temporarily return a broker synchronization conflict.
Active enrollments and ownership are not affected.

Release requires compatible firmware and is disabled by default; set
`DEVICE_RELEASE_ENABLED=true` only after deploying firmware implementing this
protocol. The owner calls `POST /api/v1/customer/devices/release?device_id=...`
with the normal customer mutation protections, or an administrator calls
`POST /api/v1/admin/devices/release?device_id=...` with an admin bearer token.
Both require an empty body, an unrevoked factory identity and an active device
credential. Administrators may also release unowned devices; pending enrollments
can be cancelled separately. New enrollment and claims are blocked while a
release is pending. The API returns a `release_id` and retains
ownership and credentials while the device is offline. Heartbeats
indicate pending configuration and `/api/v1/devices/config` repeatedly returns
`{"releaseCredentials":"<release_id>"}` until release is acknowledged.
The device must persist the release ID, erase its API and MQTT credentials
without erasing Wi-Fi or its factory identity, and obtain a fresh enrollment
challenge. It then posts `factory_id`, `release_id`, `challenge_id`, `nonce`,
and `signature` to `/api/v1/enrollment/release/ack`. The signature is P-256
over SHA-256 of `release-v1\n{factory_id}\n{release_id}\n{challenge_id}\n{nonce}`,
encoded as the same unpadded base64url `r || s` format as enrollment. This
factory proof works after runtime credentials are erased, including after a
restart. Retry a lost acknowledgment with a fresh challenge. On acknowledgment
the API atomically removes ownership, revokes API and broker credentials, and
clears pending actions. Keep the release ID until acknowledgment succeeds.

Invitation delivery requires `RESEND_API_KEY` and
`INVITATION_PUBLIC_URL` as an HTTPS origin. `RESEND_FROM` optionally selects
the verified sender; it defaults to `onboarding@resend.dev`. Set
`DASHBOARD_PUBLIC_ORIGIN` to the exact dashboard browser origin for customer
login, invitation acceptance, and mutations. If Resend configuration is absent
or invalid, invitation routes are unavailable; a failed Resend send is not
reported as a successful invitation.

The same admin token protects these device-management routes. The dashboard
proxies only listing, renaming, and supported actions; manual registration,
deletion, and credential management remain backend-only:

- `GET /api/v1/admin/devices` — returns the device array, including nullable
  display name and heartbeat timestamp.
- `POST /api/v1/admin/devices` — registers `{"id":"...","display_name":null}`
  or a nonempty display name; registration does not issue a credential.
- `PATCH /api/v1/admin/devices?device_id=...` — changes or clears
  `display_name`; names are trimmed, at most 120 UTF-8 bytes, and cannot
  contain control characters.
- `DELETE /api/v1/admin/devices?device_id=...` — deletes the device,
  credentials, heartbeat record, and pending action.
- `GET` and `POST /api/v1/admin/credentials?device_id=...` — list credential
  metadata or issue an additional credential. Only the issue response
  contains the one-time token; metadata never includes token hashes.
- `DELETE /api/v1/admin/credentials?device_id=...&credential_id=...` and
  `POST /api/v1/admin/credentials/revoke-all?device_id=...` — revoke active
  credentials.
- `PUT /api/v1/admin/devices/brightness?device_id=...` — queue brightness using
  a query-based ID so Unicode and URL-special characters cannot change the
  target device.

Device IDs retain the registration constraints: 1–96 UTF-8 bytes, no leading
or trailing whitespace, and no control characters. Duplicate registration
returns `409`; malformed values return `400`; unknown devices or inactive
credentials return `404`. Admin responses use `Cache-Control: no-store`.
Deletion is serialized with action publication and consumption and evicts the
process-local action cache only after its database transaction commits. Run a
single API instance per shared database/action queue; horizontal API instances
are unsupported until action-cache coordination is shared across instances.

## Firmware

Install PlatformIO, copy `firmware/example/config.example.h` to
`firmware/secrets/config.h`, and provision Wi-Fi, MQTT, the device HTTP token,
HTTPS/WSS URLs, and trusted CA certificates locally.
Build the firmware with:

```sh
pio run -d firmware
```
