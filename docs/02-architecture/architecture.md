# Rocket Tracker Architecture

## Status and scope

This document describes a proposed target architecture for the prototype and records
the implementation evidence visible in the repository. A target statement is not a
claim that the corresponding feature is implemented.

The target system collects launch schedules from one external provider, persists
launch information, serves it to an ESP32 over HTTP, and distributes launch-status
updates plus simulated telemetry and trajectory over realtime messaging. Telemetry
and trajectory are simulated, must be identified as simulated wherever presented,
and must never be represented as measurements from a rocket or ground station.
The ESP32 presents the relevant information on its OLED. A small operational
dashboard is in scope for health, provider synchronization, device connectivity,
and recent operational errors.

The initial deployment is self-managed. The design should allow more devices later
without requiring a different architecture, but does not require multi-device
management features in the prototype.

## Component responsibilities

These are logical responsibilities, not a requirement to split the Go code into a
particular number of packages or processes.

| Component | Target responsibility | Current repository evidence |
| --- | --- | --- |
| Launch-schedule provider | Supply upcoming launch data; its availability and accuracy remain external dependencies. | OrbitalRadar is seeded as the current provider; live access depends on its credentials and availability. |
| Ingestion and normalization | Fetch provider data, validate and normalize it, then update persisted launch information and synchronization health. | Ingestion fetches daily snapshots and consumes status events into SQLite; live provider behavior has not been verified. |
| Launch data store | Keep current launch information and basic history available to API, event processing, and operations. | API and ingestion share SQLite for launches, outcomes and latest sync state. |
| Launch/status and simulation logic | Apply launch updates and produce clearly labeled simulated telemetry and trajectory during the appropriate launch phase. Keep simulated data distinct from provider-supplied launch facts. | No implemented simulator or launch-state processing was evident. |
| HTTP API | Provide request/response access to launch information and health; it is the natural path for snapshots and other queryable data. | The Go server exposes `/health` and routes under `/api/v1`; device and launch handlers currently return `501 Not Implemented`. |
| Realtime publisher and MQTT broker | Distribute status and, when available, simulated telemetry/trajectory updates to subscribed devices. | The publisher delivers provider status events from a SQLite outbox to Mosquitto. See the MQTT specification for the implemented event format and delivery limits. |
| Reverse proxy | Route HTTP API requests and relay MQTT-over-WebSocket connections to the broker. | Nginx has an API route and a WebSocket-upgrade route to the broker's WebSocket listener. |
| ESP32 device | Fetch launch information over HTTP, receive realtime updates, and render schedule, status, and clearly labeled simulated data on the OLED. | Firmware subscribes to its configured topic using MQTT over WebSockets through the proxy. A matching per-launch topic or wildcard is required to receive publisher events. Firmware queues incoming messages for display and tracks Wi-Fi/MQTT connection state. |
| Monitoring dashboard | Show service health, provider synchronization, device connectivity, and recent errors for operators. | No dashboard implementation was evident in the inspected repository. |

The Compose file currently defines separate API, ingestion, publisher, proxy, and
broker services. This is deployment scaffolding, not proof that each service
implements its target responsibility.

## Target event and request flow

1. The ingestion component periodically retrieves upcoming launches from the
   configured provider, validates and normalizes the response, and updates the
   launch store. Provider synchronization outcome and freshness should be visible
   to operations.
2. The HTTP API reads current launch data from the store and responds to device
   requests. The device can use the returned schedule/timestamps to calculate a
   countdown locally rather than requiring a per-second network update.
3. Launch-status changes and simulated telemetry/trajectory are passed to the
   realtime publisher. The publisher sends them through the broker to interested
   devices. Simulation data must retain an unambiguous simulated designation
   through processing and display.
4. The ESP32 pulls rocket configurations and the upcoming launch, then displays
   the countdown without a permanent MQTT connection. It connects at the first
   configured launch event, receives updates through the event sequence, and
   disconnects after the final event before requesting the next launch.
5. The ESP32 sends periodic HTTP heartbeats throughout the cycle. The dashboard
   distinguishes heartbeat-based device availability from MQTT connectivity,
   including intentional disconnects during countdown.

This flow is a target, not an implemented end-to-end pipeline. The publisher
delivers ingested status events as JSON, but the firmware displays text rather
than interpreting their status. No simulated telemetry/trajectory flow exists.

## HTTP and MQTT over WebSockets

HTTP and MQTT serve different purposes:

- **HTTP** is request/response, suited to retrieving a current launch snapshot,
  launch details, rocket configurations, heartbeat reports, and health. The device can make a request when it starts or
  reconnects and then calculate countdown time from timestamps. Exact endpoints,
  response schemas, caching, and error formats belong in the API specification
  and remain to be implemented.
- **MQTT** is publish/subscribe, suited to pushing launch-status changes and
  realtime simulated telemetry/trajectory to connected subscribers without
  polling. The current firmware uses MQTT over a WebSocket transport via the
  Nginx proxy. WebSockets carry MQTT frames through the proxy; this does not make
  the application messages a separate WebSocket JSON protocol. Mosquitto is
  configured with both MQTT/TCP and MQTT/WebSocket listeners.

The repository demonstrates the WebSocket path for firmware and TCP MQTT for
backend clients. Retaining those paths is a reasonable target consistent with the
current setup, but whether all clients should use one transport is not yet a
project decision. The implemented status-event topic and delivery behavior are
documented in the MQTT specification; the broader versioned contract,
authentication details, and telemetry update rate remain undecided.

## Failure handling

The following behaviors are target requirements. Exact retry schedules, timeouts,
staleness thresholds, and user-facing wording remain to be specified.

| Failure or condition | Target behavior |
| --- | --- |
| Provider is unavailable or returns invalid data | Keep the last valid schedule rather than replacing it with empty/invalid data; record synchronization failure and expose data freshness. Do not present stale information as current. |
| API, backend, broker, or proxy is unavailable | The device should preserve usable last-known schedule/status where practical, indicate loss of connectivity or stale data, and retry with bounded backoff. Recovery should refresh the snapshot and resubscribe during the active event sequence before treating realtime data as current. |
| Device Wi-Fi or MQTT/WebSocket connection drops | Firmware should recover Wi-Fi and HTTP heartbeats; it should reconnect MQTT and restore subscriptions only during the event sequence. An intentional countdown-phase MQTT disconnect is normal. Current retry mechanisms do not establish application recovery or freshness. |
| Backend process or device restarts | Restore current launch state from persistence or fetch a fresh HTTP snapshot; do not depend on receiving every prior event. |
| Duplicate, delayed, or out-of-order realtime event | Define and implement event identity/version and reconciliation before relying on ordering. Until that contract exists, the handling policy is undecided; do not assume exactly-once delivery. |
| MQTT message is malformed, oversized, or cannot be queued/displayed | Reject or safely ignore it, preserve the last valid display state, and surface an operational diagnostic where possible. Firmware currently bounds message size and uses a finite queue; it logs oversized/invalid fragments and queue drops. |
| Device clock is unavailable or inaccurate | Show countdown uncertainty or unavailable state rather than a misleading precise countdown; synchronize/correct time when possible. Countdown thresholds and clock source are undecided. |
| Simulator stops or produces invalid data | Stop or mark the simulated stream stale; never fall back to labeling it as real telemetry. |

The firmware currently displays Wi-Fi and MQTT connection indicators and retries
connection attempts. It also limits incoming message size and can drop messages if
its queue is full. These are implementation facts, not a complete recovery
strategy: stale-data behavior, launch-state restoration, event reconciliation, and
simulation failure handling remain target work.

## Decisions intentionally left open

This architecture establishes responsibilities and interaction patterns without
locking choices not specified by scope or proven in the implementation. In
particular, persistence retention, exact component boundaries,
provider selection, device identity/authorization, message schemas and topic
design, delivery guarantees, simulation model and cadence, dashboard technology,
and operational thresholds require later design decisions. Their contracts
should be documented in the relevant API, MQTT, data-model, and deployment
specifications before being treated as implementation requirements.
