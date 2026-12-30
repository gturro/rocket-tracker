# MQTT messaging specification

## Status and scope

This document records repository behavior separately from a proposed
versioned MQTT contract. The proposed contract is design work for the initial
prototype; it is **not implemented, accepted, or evidence that the target
protocol is available**. MQTT is a transport for current state and
notifications, not a guarantee of delivery, ordering, or durable history.

The domain terms in this document follow the data model:
`launch_id`, `device_id`, launch status snapshots, launch events, provider
synchronization, device connection status, simulated telemetry samples, and
simulated trajectory samples. Schedule times are plans and are not actual
launch times.

The target device uses MQTT only during the launch event sequence: it connects
at the first configured event, stays connected as needed through launch, and
disconnects after the final event before requesting the next launch over HTTP.
Periodic device heartbeats use HTTP independently of MQTT.

## Current repository behavior (verified)

The publisher implements a minimal status-event protocol:

- Accepted provider stream status events are committed to SQLite alongside an
  outbox entry. The publisher sends each pending entry to
  `launch/status/{launch_id}` with QoS 1 and `retain=false`.
- The UTF-8 JSON payload contains `event_id` (integer outbox ID), `launch_id`,
  normalized `status`, and RFC 3339 `occurred_at` (provider timestamp). The
  topic must fit 128 bytes and the payload 512 bytes. Launch IDs must be a
  single nonempty MQTT topic level without `+`, `#`, or NUL.
- The publisher waits for broker acknowledgment before marking an entry
  published. It polls once per second when idle and retries failures with
  exponential backoff from one to 30 seconds. A failed head entry blocks
  later entries; attempts and published timestamps remain in the outbox.
- Delivery is at least once: a lost acknowledgment or a crash before marking
  can cause duplicates. Consumers can deduplicate by `event_id` within one
  database history. IDs reflect local commit order, not source chronology.
  MQTT delivery order across disconnects or consumers is not guaranteed.
- Only one publisher instance may process a given database. Snapshot sync
  changes and previously stored outcomes do not create outbox entries; no
  retained snapshot or historical replay to new subscribers is provided.
- The ESP32 subscribes to its configured `MQTT_SUBSCRIBE_TOPIC` at QoS 0 after
  each MQTT connected callback. It must subscribe to the matching per-launch
  topic (or an appropriate wildcard) to receive these events. It accepts payloads up to 512 bytes, queues up to four messages,
  logs them, and displays wrapped text. It does not parse JSON or recognize a
  launch, event, telemetry, trajectory, source, timestamp, revision, or
  freshness value.
- The publisher manages reconnect and retries itself; the general backend MQTT
  helper also supports automatic reconnect.
- ESP-MQTT reconnects the device transport and the firmware re-requests the
  text subscription. It has no HTTP snapshot retrieval, state reconciliation,
  freshness check, clock synchronization, or retained-data classification.
- Mosquitto is configured with MQTT and WebSocket listeners, authentication,
  persistence, and non-anonymous access. The configuration does not by itself
  prove application authorization, TLS, or an end-to-end secure deployment.

The firmware does not yet interpret this JSON as status, and the proposed
versioned contract below is not implemented. Simulated telemetry and trajectory
messaging are not implemented.

## Proposed versioned target contract

### Envelope

Every target application message should be UTF-8 JSON with a bounded payload
and this common envelope:

| Field | Required | Meaning |
| --- | --- | --- |
| `schema_version` | yes | Contract version, initially proposed as `"1.0"` |
| `message_type` | yes | `status_snapshot`, `event`, `telemetry_sample`, or `trajectory_sample` |
| `message_id` | yes | Unique message identity for diagnostics and deduplication |
| `source` | yes | Opaque provider, system, simulation, or device source identity |
| `launch_id` | for launch messages | Local Rocket Tracker launch identity; never reconstructed from name/time |
| `event_id` | event messages | Stable event identity when the message represents a launch event |
| `observed_at`/`occurred_at`/`generated_at` | as applicable | Domain/source time; do not substitute receipt time |
| `received_at` | ingestion messages | Time Rocket Tracker received the value |
| `freshness` | snapshots/samples | `current`, `stale`, or `unknown` assessment |
| `revision` or `sequence` | when available | Monotonic source ordering value |

`created_at` and `updated_at` remain persistence lifecycle fields and are not
automatically transport timestamps. Unknown source time remains unknown.
Consumers must reject unsupported major versions and safely ignore unknown
optional fields. Minor-version compatibility and maximum sizes remain open.

### Proposed topics

The following topic hierarchy is actionable but remains **proposed**:

| Topic | Direction | Payload |
| --- | --- | --- |
| `rocket-tracker/v1/launches/{launch_id}/status` | backend -> devices | Latest launch status snapshot |
| `rocket-tracker/v1/launches/{launch_id}/events` | backend -> devices | Immutable launch event notification |
| `rocket-tracker/v1/launches/{launch_id}/telemetry` | backend -> devices | Simulated telemetry samples only |
| `rocket-tracker/v1/launches/{launch_id}/trajectory` | backend -> devices | Simulated trajectory samples only |

The backend remains authoritative for normalized launch state. A device
must not publish a confirmed launch state. HTTP provides heartbeat and
snapshot retrieval in the draft target API; MQTT request/reply is not required.

### Status snapshot example

This is an example of the proposed shape, not a message emitted today:

```json
{
  "schema_version": "1.0",
  "message_type": "status_snapshot",
  "message_id": "opaque-message-id",
  "source": "opaque-provider-or-system",
  "launch_id": "opaque-launch-id",
  "status": "HOLD",
  "observed_at": "2026-12-08T16:30:00Z",
  "received_at": "2026-12-08T16:30:02Z",
  "freshness": "current",
  "revision": 42,
  "window_start": "2026-12-08T17:00:00Z",
  "window_end": "2026-12-08T19:00:00Z"
}
```

`status` uses the approved normalized vocabulary when one is finalized (for
example `UNKNOWN`, `SCHEDULED`, `HOLD`, `GO`, `ABORTED`, `LAUNCHED`, and
`COMPLETED` from the state-machine proposal). A schedule window is not an
actual launch time. `launched_at` may be included only when an authoritative
source supplies it or an approved policy derives it.

### Event example

```json
{
  "schema_version": "1.0",
  "message_type": "event",
  "message_id": "opaque-event-id",
  "source": "opaque-provider-or-system",
  "launch_id": "opaque-launch-id",
  "event_id": "opaque-event-id",
  "event_type": "GO",
  "occurred_at": "2026-12-08T16:30:00Z",
  "received_at": "2026-12-08T16:30:02Z",
  "revision": 42
}
```

Events are immutable notifications and are distinct from the latest status
snapshot. A consumer must not infer an event from arbitrary text.

### Simulated telemetry and trajectory examples

These are deliberately labeled examples, not real measurements or an approved
numeric schema:

```json
{
  "schema_version": "1.0",
  "message_type": "telemetry_sample",
  "message_id": "opaque-sample-id",
  "source": "simulation:opaque-run-id",
  "launch_id": "opaque-launch-id",
  "simulation_id": "opaque-run-id",
  "simulated": true,
  "generated_at": "2026-12-08T16:31:00Z",
  "received_at": "2026-12-08T16:31:01Z",
  "freshness": "current",
  "sequence": 7,
  "values": {}
}
```

Trajectory uses the same required simulation marker and identity/timing rules,
with `message_type` set to `trajectory_sample`. `values` is intentionally
empty here because units, coordinate/reference system, and simulation model
have not been chosen. Every distributed, retained, and displayed telemetry or
trajectory value must have `simulated: true` and a human-visible **SIMULATED**
label. Stale or unknown simulated data must never be rendered as live data.

## Delivery, retention, and reconciliation proposals

The following defaults are proposals to validate in an end-to-end test:

| Message | QoS proposal | Retain proposal | Rationale |
| --- | --- | --- | --- |
| status snapshot | QoS 1 | yes, one latest snapshot per launch | New subscribers need last known state |
| event | QoS 1 | no | History belongs in persistence; replay must not be accidental |
| simulated telemetry | QoS 0 | no | Ephemeral prototype stream; avoid stale retained samples |
| simulated trajectory | QoS 0 | no | Ephemeral prototype stream |

QoS 1 permits duplicates and does not provide exactly-once application
processing. It does not guarantee delivery when a client, broker, network, or
publisher is unavailable. QoS 0 may lose messages. Retained messages are
last-known values, not proof of currentness, and broker persistence is not a
substitute for application persistence.

### Duplicate and order policy

Consumers perform identity checks separately from chronological reconciliation.
A stable `message_id` (and, for an event, `event_id`) can identify an identical
or already-seen message for deduplication. Identity does **not** establish
which message is newer, and an opaque ID must never be compared or interpreted
as a timestamp or sequence. An identical message is idempotent; the same
identity with conflicting content is a diagnostic conflict and is
unreconciled.

To establish order for an entity or stream, the source must provide a
comparable per-source monotonic `revision` or `sequence`. If it does not, an
approved timestamp policy may use a documented domain timestamp such as
`occurred_at`, `observed_at`, or `generated_at`, including its precision,
tie-breaker, and clock assumptions. `received_at` is not a chronological
ordering key. Without a comparable revision/sequence or an approved timestamp
policy, retain the observation for diagnostics and mark it
`unknown`/`unreconciled`; do not apply it to displayed status, schedule,
countdown, or freshness. A delayed non-terminal message must not reopen an
accepted terminal state. These rules apply equally to retained messages,
reconnect delivery, and persistence replay.

### Reconnect and freshness policy

During an active event sequence, after reconnect a device re-authenticates as
required, re-subscribes, obtains a fresh launch snapshot over HTTP, and reconciles all
messages using the same ordering rules. Connection success alone does not make
retained data current. Until synchronization and per-data-class freshness
checks pass, the device reports `STALE` or `UNKNOWN` and does not present
last-known status, countdown, telemetry, or trajectory as current.
Outside the event sequence, MQTT remains intentionally disconnected and HTTP
heartbeats continue; do not treat that disconnect as device unavailability.

Freshness is assessed separately for schedule, status, simulated telemetry,
trajectory, and device connectivity. A value is `current` only within its
agreed threshold; otherwise it is `stale` or `unknown`. Thresholds, clock
source, retry/backoff, retained-message expiry, and maximum offline display
age are TBD. MQTT cannot promise recovery of every missed message, so recovery
depends on snapshot synchronization and persistence, not on delivery guarantees.

Malformed, unsupported, oversized, unauthorized, or semantically invalid
messages are rejected without changing accepted state and are recorded in safe
operational diagnostics. Diagnostics must not contain credentials or payload
secrets.

## Security

The broker requires authenticated clients and Dynamic Security topic ACLs.
Currently, enrolled devices can subscribe to and receive all
`launch/status/#` messages, and publishing is denied by default. The publisher
can publish under `launch/status/#`; ingestion can subscribe to and receive
those messages. This shared device read scope is intentional for the current
contract and is not a per-device topic restriction. Any future narrower scope
must be designed together with topic ownership and firmware subscriptions.
Device and service credentials must be provisioned and rotated securely and
never placed in examples, logs, or payloads.

For untrusted networks, use MQTT over WebSockets with TLS (`wss`) and verified
server certificates (or an equivalently protected MQTT/TCP path). The current
repository configuration and sample firmware do not establish that end-to-end
property. Client identity, certificate provisioning, ACL granularity, broker
exposure, rate limits, payload limits, and incident/credential rotation
procedures remain to be decided.

## Open decisions before implementation

- Ratify the topic hierarchy, normalized status/event vocabulary, terminal-state
  and provider mapping rules.
- Choose exact field types, timestamp precision, size limits, JSON validation,
  major/minor compatibility, and whether event identity is separate from
  `message_id`.
- Select QoS, retained-message expiry, session behavior, and whether broker
  persistence is required for each deployment.
- Define source revision/sequence semantics and conflict handling when a
  provider supplies neither.
- Set freshness thresholds, clock requirements, retry/backoff, and snapshot
  synchronization details.
- Define simulation cadence, units, trajectory coordinate/reference system,
  phase gating, and retention; preserve the mandatory `simulated` marker.
- Confirm HTTP/MQTT responsibilities, device authorization, ACLs, TLS/CA
  provisioning, credential rotation, and operational metrics.

Until these decisions are approved and implemented, this document describes a
proposed target only. It must not be used as evidence that the target contract
has been accepted or that the current firmware/backend implements it.