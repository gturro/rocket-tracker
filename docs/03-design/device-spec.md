# ESP32 Device Specification

## Status and scope

This specification separates verified firmware behavior from target prototype
behavior. A **current** statement is supported by the inspected ESP32 firmware or
configuration described by this repository. A **target** statement is required
by the functional or non-functional requirements but is not evidence that the
firmware implements it.

The initial physical device is one ESP32 with an SSD1306 128 x 64 OLED. Target
behavior includes retrieving launch schedule information over HTTP, receiving
launch status and clearly identified simulated telemetry/trajectory updates,
calculating a countdown, and recovering safely after communication failures.
These target responsibilities are not all implemented by the current firmware.

## Current implementation

### Transport and subscription

- The ESP32 connects to the configured MQTT broker through the MQTT-over-
  WebSocket transport. `MQTT_URI` is set in firmware configuration and is used
  by ESP-MQTT. The repository example/configuration expects a reverse-proxy
  WebSocket path such as `ws://192.168.1.144:80/mqtt`, with the proxy forwarding
  `/mqtt` to Mosquitto's WebSocket listener rather than to its raw MQTT listener.
- The MQTT client is initialized with a generated `ESP32-` client ID and the
  configured MQTT credentials. Firmware logs serial diagnostic results, but
  credentials and their values are configuration secrets and must not be
  published in logs or documentation.
- After `MQTT_EVENT_CONNECTED`, the firmware requests a subscription to the
  configured `MQTT_SUBSCRIBE_TOPIC` at QoS 0.
- ESP-MQTT provides the MQTT client and automatic reconnect behavior; the
  firmware also checks whether a client exists and manages connection setup.
- Wi-Fi connection attempts and MQTT client initialization attempts are retried
  from the firmware loop on five-second intervals. These are implementation
  intervals, not approved availability or latency targets.
- The MQTT session uses a 15-second keepalive and the ESP-IDF MQTT buffer size
  is configured as 512 bytes in the inspected source.

### Security

- An unencrypted `ws://` transport is only appropriate on a trusted network.
- For an untrusted network, the target configuration is a `wss://` MQTT URI,
  TLS on the reverse proxy, a trusted CA certificate provisioned to the device,
  and certificate verification of the proxy. The inspected firmware does not
  establish that end-to-end TLS property on its own.
- The backend/device messaging identity and authorization model, credential
  rotation, exception handling, and trusted-network boundary remain open. The
  existing sample configuration must not be interpreted as a validated
  least-privilege or end-to-end authenticated deployment.
- Wi-Fi and MQTT credentials are supplied through local firmware configuration
  and must not be committed to source control or exposed in normal application
  logs.

### Received MQTT data

- MQTT event data is assembled by the MQTT callback. The first data fragment
  establishes the total payload size and the callback rejects the complete
  payload if it is larger than 512 bytes.
- Valid payload fragments are accumulated and placed into a queue of four
  `MqttMessage` entries. The queue is an implementation resource limit, not an
  approved throughput or capacity target.
- If the queue is full, the incoming message is dropped and logged over serial.
  Oversized messages are rejected and logged. Invalid fragments are rejected and
  logged.
- The loop consumes queued text, logs it over serial, wraps it to the OLED text
  width, and appends it to a rolling in-memory display buffer.
- The OLED shows the latest six available lines in a 48-pixel message area. It
  has a 16-pixel status bar containing `MQTT:OK` or `MQTT:--` and `WiFi:OK` or
  `WiFi:--`. These values indicate the firmware's local connection state only.
- The rolling display buffer holds 32 wrapped lines. It does not add a freshness,
  source, age, or simulated-data classification to received text.
- The firmware does not subscribe to or parse a separate telemetry or trajectory
  topic and does not implement an application message schema.

### HTTP

The inspected firmware does not perform an HTTP launch-information request.
Its launch retrieval, HTTP retry, response parsing, and HTTP API error handling
do not exist in the current source. HTTP retrieval of the next launch remains
a target responsibility.

## Target countdown behavior

FR-005 requires the device to calculate the countdown from the scheduled launch
timestamp. NFR-CLOCK-001 additionally requires a synchronized clock and a clear
indication when countdown accuracy cannot be assured.

Target behavior:

- Retrieve the next launch or a launch snapshot through the implemented HTTP API
  only after the API contract and device behavior are specified.
- Retrieve rocket configuration, including rocket type, countdown details, and
  the ordered timed event sequence, and associate it with the upcoming launch.
- During the countdown, keep MQTT disconnected until the first configured event
  begins; continue periodic HTTP heartbeats independently.
- Use the launch's scheduled launch timestamp and a device clock synchronized
  through an approved time source. A countdown shall not depend on receiving a
  periodic MQTT message.
- Keep schedule information distinct from any actual launch time. A provider
  schedule may change and shall not be presented as a confirmed launch time.
- When the device clock is unsynchronized or synchronization age is unknown,
  show an unavailable or uncertain-clock state rather than a misleading precise
  countdown.
- Reconcile a new schedule snapshot or clock correction with local countdown
  state. A superseded schedule or materially corrected clock shall not continue
  as the displayed current countdown.
- Repeated, duplicate, delayed, or out-of-order launch status messages shall not
  be enough to confirm a launch event. The event identity, ordering policy, and
  reconciliation rules remain to be defined.

No countdown update interval, countdown accuracy, clock synchronization age,
clock source, or permitted clock error is fixed by the project. These values
shall be TBD until agreed and recorded.

## Target HTTP retrieval and launch snapshot

The ESP32 shall retrieve launch information from the HTTP launch API as part of
startup and communication recovery. The exact endpoint, response schema,
authentication, caching behavior, timeout, and error format are not yet
approved. This specification therefore does not invent a request or payload
contract.

The retrieved snapshot is intended to establish launch identity and the latest
known scheduled launch timestamp. The device shall retain source/generation
timestamps sufficient to determine age, and it shall display availability,
freshness, and synchronization state according to the future approved contract.
Provider, status, and simulated-data freshness rules may differ and shall be
specified separately.

The target HTTP snapshot must not be conflated with realtime status. A launch
status update shall be reconciled with the snapshot using an agreed identity,
version, and timestamp/order policy that does not yet exist.

## Target device cycle and heartbeat

1. Pull the upcoming launch through the API. Its `rocket_configuration` is
   selected by rocket type, or null when no match exists. Resolve its ordered
   offsets against the scheduled liftoff time only when that time is known.
   The configuration and next-launch requests may be repeated as needed.
2. Display the time until launch using a synchronized clock. Keep MQTT
   intentionally disconnected before the first event.
3. When the first configured event begins, connect to MQTT and subscribe for
   the launch's live updates. Keep the connection during the event sequence as
   needed, including launch; do not infer actual events from planned times.
4. On the final launch event, disconnect MQTT, request the next upcoming launch
   through the API, select the matching rocket configuration, and repeat.
5. Send periodic HTTP heartbeats in every phase, including while MQTT is
   intentionally disconnected. A heartbeat reports API reachability, not
   necessarily MQTT connectivity or launch-data freshness.

The current firmware sends heartbeats every five minutes. Offline thresholds,
configuration refresh policy, event-time representation, and how the first/final
event is confirmed are TBD. If the event schedule, clock, or final-event signal
is unavailable or ambiguous, indicate uncertainty and resynchronize rather than
inventing event times or silently advancing. If no next launch is available,
show that state and retry according to the policy to be specified.

## Freshness and staleness

The current firmware has no launch snapshot, timestamp parsing, data-age check,
or stale-state presentation. It displays text only and provides no evidence that
received text is current.

Target behavior:

- Launch schedules, launch status, and simulated telemetry/trajectory shall remain
  distinguishable data types.
- Each applicable data type shall carry enough source or generation time
  information to establish its age.
- Data whose freshness age cannot be established shall be shown as unknown or
  unavailable, not current.
- Data that exceeds an agreed freshness limit shall be shown as stale.
- Old data may be retained for display or recovery only when it is clearly marked
  stale or unavailable and is not represented as the current state.
- Freshness limits and stale-transition delays are TBD; this document does not
  set numerical thresholds.

The existing `MQTT:OK` or `WiFi:OK` status is a transport indicator. It does not
prove that launch schedule, status, or simulated data is fresh.

## Target launch status and realtime events

The firmware subscribes to the configured `MQTT_SUBSCRIBE_TOPIC` at QoS 0.
The only verified application behavior is display of bounded text from that
topic. The backend publisher uses `launch/status/{launch_id}`; receiving
those messages requires a matching subscription or wildcard.

The project requirement calls for launch events such as HOLD, GO, and ABORT, but
no status payload schema or event ordering contract is currently implemented or
approved. The firmware must not infer an event from arbitrary text.

Before launch status parsing is implemented, a future contract shall define:

- topic hierarchy and whether status, telemetry, and trajectory use separate topics;
- payload fields and schema version;
- event identity, launch identity, generation/event time, and sequence/version;
- retained-message policy;
- QoS and duplicate/out-of-order handling;
- reconnect and replay reconciliation;
- malformed and oversized payload behavior.

Until those decisions exist, the configured text subscription should not be
described as a completed launch-event protocol.

## Clearly labeled simulated telemetry and trajectory

Telemetry and trajectory are explicitly selected as **simulated** for this
prototype; they are not real rocket or ground-station measurements. ADR-004
requires every displayed or distributed value to retain an unambiguous
simulated label.

The current firmware has no telemetry or trajectory implementation. It must not
display received payload text as telemetry or trajectory until such data is
parsed and labeled.

Before target implementation:

- The payload contract and presentation format shall include an explicit
  simulated designation for both telemetry and trajectory.
- The device shall render the simulated label alongside the values and shall
  retain it through wrap, reconnect, replay, and retained-message handling.
- A stopped, invalid, stale, or unknown simulated stream shall be marked
  unavailable or stale, not rendered as live measurement.
- Simulation cadence, units, fields, model, and topics remain undecided.
- Numeric telemetry or trajectory values shall not be invented in this
  specification.

## Display behavior

### Current

The OLED is initialized only after I2C setup succeeds. If OLED initialization
fails, firmware execution stops in a serial diagnostic loop.

The status bar reports local MQTT and Wi-Fi state. The message area wraps
incoming text to 21-character lines and shows the latest six lines. A full
32-line rolling buffer discards its oldest line before adding a new one.
Display refresh occurs when connection state changes or a valid queued message
arrives.

### Target

The OLED presentation shall distinguish:

- local Wi-Fi and messaging/transport status;
- launch schedule and scheduled time;
- launch status;
- countdown and clock-synchronization state;
- simulated telemetry and trajectory, both explicitly labeled;
- stale, unknown, unavailable, and disconnected states.

The exact OLED layout, line allocation, wording, and priority for simultaneous
states are TBD and shall not be inferred from the current 21-character text
layout. Any launch countdown shall remain clearly distinct from schedule
information and actual launch-time confirmation.

## Recovery behavior

### Current

- Wi-Fi reconnection is attempted at the firmware retry interval.
- If the MQTT client was not initialized, MQTT startup is retried after Wi-Fi
  is available.
- ESP-MQTT reconnect behavior is configured in the client.
- On MQTT reconnect, the firmware subscription is re-requested through the
  MQTT connected event.
- Local connection indicators are updated and display refresh is triggered.
- MQTT payload text is queued for display. A full queue drops messages.
- No launch HTTP snapshot retrieval, launch-state cache reconciliation,
  timestamp freshness check, or clock resynchronization is implemented.
- No retained application state or replay is proven by the MQTT subscribe call
  alone. QoS 0 is used for the current subscription.

### Target

After a Wi-Fi, broker, proxy, backend, or HTTP interruption, the ESP32 shall:

1. continue or resume connection attempts without manual reconfiguration;
2. restore Wi-Fi and retrieve or resynchronize rocket configuration and the
   latest available launch snapshot over HTTP;
3. if the event sequence is active, restore MQTT and re-request required
   subscriptions; otherwise keep MQTT disconnected and resume heartbeats;
4. reconcile realtime status and schedule changes without confirming stale or
   out-of-order events;
5. mark unavailable or stale launch, status, clock, and simulated data instead
   of presenting it as current;
6. resume normal local countdown and presentation only after the schedule and
   clock state can be determined.

Recovery shall not depend on replay of every MQTT message, and it shall not
present last-known data as current. A "preserve usable last-known data" policy
may retain data only with a stale/unavailable marker and only within policy that
is still to be approved. Maximum recovery delay, backoff, snapshot retry timing,
and stale transition timing are TBD.

## Operational boundaries

- The MQTT topic and proxy path are current implementation details, not a
  substitute for an approved application protocol.
- The 512-byte payload limit, four-entry queue, 32-line buffer, five-second
  reconnect loop, 15-second keepalive, and six-visible-line OLED layout are
  measured implementation limits or behavior. They are not reliability,
  throughput, or freshness targets.
- The HTTP endpoints, launch snapshot schema, status/event schema, clock source,
  and simulated telemetry/trajectory contracts remain to be specified.
- NFR and acceptance thresholds remain TBD until they are agreed and recorded.
