# Component Architecture

This document describes the current implementation separately from the target
design. It reflects the initial prototype scope in
[`docs/00-overview/scope.md`](../00-overview/scope.md).

**Status labels**

- **Implemented** — supported by the current source or deployment configuration.
- **Partial** — some of the component exists, but its intended responsibility is
  not end-to-end implemented.
- **Proposed — not implemented** — part of the selected target design, not a
  claim about working software.

## Component map

```mermaid
flowchart LR
    Provider[External launch provider]
    Ingestion[Provider ingestion<br/>Proposed — not implemented]
    Store[Launch data storage<br/>Partial]
    API[HTTP API<br/>Partial]
    Generator[Simulated telemetry and trajectory generator<br/>Proposed — not implemented]
    Proxy[Nginx proxy<br/>Implemented]
    Broker[Mosquitto MQTT broker<br/>Implemented]
    Dashboard[Operations dashboard<br/>Proposed — not implemented]
    Device[ESP32 + OLED<br/>Partial]

    Provider --> Ingestion --> Store
    Store --> API
    API --> Proxy
    Proxy --> Dashboard
    Generator --> Broker
    Broker --> Proxy
    Proxy --> Device
    API -->|configurations and upcoming launch| Device
    Device -->|periodic heartbeat| API
```

The arrows show intended flows, not proof that each integration is working.
In particular, provider ingestion, persistent storage access, simulated-data
generation, and the dashboard are not implemented end to end.

## Components and ownership

| Component | Status | Responsibility and ownership | Interactions |
| --- | --- | --- | --- |
| Launch provider | External dependency | Owns the source schedule and its accuracy, availability, and update cadence. | Supplies schedule data to the planned ingestion component. |
| Provider ingestion | **Proposed — not implemented** | Fetches data from the selected provider, validates and maps it to the project launch model, and reports synchronization outcome/freshness. It should not be treated as the owner of canonical stored records. | Planned flow: provider → ingestion → launch storage. `backend/cmd/ingestion/main.go` currently blocks without fetching or processing data. |
| Launch data storage | **Partial** | SQLite migrations and repositories provide launch, event, status observation, configuration, device heartbeat, and provider-sync storage. | The API and ingestion have not yet been wired to this persistence layer; reconciliation, freshness, and retention remain open. |
| HTTP API | **Partial** | Owns HTTP health and read access to launch/device resources; should not own provider synchronization or realtime message delivery. | Go server listens on `:8080`. `/health` returns `{"status":"ok"}`. `/api/v1/devices`, `/api/v1/devices/{id}`, `/api/v1/launches`, and `/api/v1/launches/{id}` are registered but currently return HTTP 501. Nginx is configured to proxy `/api/`. |
| Simulated telemetry and trajectory generator | **Proposed — not implemented; selected for the prototype** | Generates prototype telemetry and trajectory data. Both must be visibly and machine-readably labeled **simulated** so they cannot be confused with measurements from a rocket or ground station. Detailed historical telemetry persistence is outside the initial scope. | Planned publisher to MQTT for connected consumers. Payload shape, generation model, cadence, and topics remain to be specified; no generator exists in the inspected source. |
| MQTT broker | **Implemented** | Mosquitto provides broker transport; it is not the owner or source of launch truth. | Compose configures MQTT on `1883` and the WebSocket listener on `9001`; broker persistence is enabled. The publisher sends status events from the SQLite outbox to per-launch topics. |
| HTTP/WebSocket proxy | **Implemented** | Nginx is the edge proxy for HTTP API and MQTT-over-WebSocket traffic; it does not implement API or broker business logic. | `/api/` is proxied to the Go service and `/mqtt` is proxied to Mosquitto's WebSocket listener. See the path-rewrite caveat under [known integration gaps](#known-integration-gaps). |
| Operations dashboard | **Proposed — not implemented** | Provides operational visibility for backend health, provider synchronization, connected-device status, and recent errors. It is for administration, not the primary launch display. | Intended to consume service status/API information. No dashboard frontend or dashboard service is present in the inspected project files. |
| ESP32 device | **Partial** | Owns local OLED presentation and recovery of its Wi-Fi/MQTT connection. It is a display client, not a telemetry source or launch-data authority. | Firmware connects to MQTT over WebSockets, subscribes to its configured topic, and displays incoming text. A matching per-launch topic or wildcard is needed to receive publisher events. It shows Wi-Fi/MQTT connection indicators and retries connections. The firmware does not interpret the status-event JSON. |

## Intended data flows

1. **Launch schedules (target):** provider → ingestion → launch storage → HTTP
   API → ESP32 and dashboard. The provider remains authoritative for the
   schedule; the project owns its normalized stored copy and should expose its
   freshness/synchronization state.
2. **Realtime launch events (partial):** ingestion commits provider status
   events to the outbox; the publisher delivers them to MQTT. The ESP32 can
   display matching messages as text, but does not interpret their JSON.
   The proposed versioned contract is not implemented.
3. **Simulated telemetry and trajectory (target):** the selected generator
   creates each data stream, explicitly marks it simulated, and publishes it
   through MQTT for display/monitoring consumers. The generator and consumer
   handling are not implemented. Do not persist detailed telemetry by default
   in this prototype; the scope excludes detailed historical telemetry storage.
4. **Operations (target):** the dashboard summarizes service health,
   synchronization freshness, HTTP heartbeat-based device availability,
   MQTT phase/connectivity, and recent errors. Intentional MQTT disconnection
   during countdown is normal. The
   dashboard and the status feeds it would require remain proposed.

The device connects to MQTT at the first configured event and disconnects after
the final event, then requests the next upcoming launch. It continues periodic
HTTP heartbeats before, during, and after the MQTT phase.

## Failure and degraded operation

| Failure | Current behavior or target handling |
| --- | --- |
| Provider is unavailable or returns unusable data | Ingestion currently does not run. Target behavior: report a failed/stale sync and retain the last successfully stored launch data rather than presenting a failed refresh as current. |
| Storage is unavailable | Repository operations report database errors, but API/ingestion recovery behavior is not established. Target behavior: preserve accessible prior data and make availability visible to API consumers and operations monitoring. |
| HTTP service is unavailable | Nginx/API requests fail. The ESP32 firmware currently has no HTTP launch-data client or HTTP retry path. `/health` currently reports handler liveness only; it does not establish provider or storage health. |
| MQTT broker or WebSocket path is unavailable | Backend and device connection attempts can fail. The Go MQTT client enables reconnect; ESP32 firmware retries Wi-Fi/MQTT connection and displays disconnected indicators. Broker persistence is enabled, but client session, replay, and end-to-end reconciliation behavior is not established by the current application. |
| MQTT payload is too large or device queue is full | Firmware rejects messages over 512 bytes and logs when its four-message queue is full; the affected message is dropped. Keep proposed telemetry/trajectory messages within a device-appropriate limit or define fragmentation/alternative delivery before implementation. |
| Dashboard is unavailable | No dashboard exists yet. Once implemented, it should be treated as monitoring only; loss of the dashboard must not stop ingestion, storage, API, or device message delivery. |
| Simulated data could be mistaken for real telemetry | No generator exists yet. Target design requires an explicit simulated marker in both the payload contract and human-facing presentation, including trajectory output. |

## Known integration gaps

- The Nginx `/api/` location uses a trailing-slash `proxy_pass`, which strips
  the `/api/` prefix before forwarding. The Go router registers paths under
  `/api/v1`; these paths therefore need proxy/route alignment before the
  externally proxied API can be assumed to work.
- The publisher emits structured status events on per-launch topics, but the
  firmware only displays text. Freshness, reconciliation, and delivery for
  simulated telemetry and trajectory remain open.
- The HTTP API's device and launch resource handlers are placeholders returning
  501, and the migration has no corresponding application-level storage code
  in the inspected source.
