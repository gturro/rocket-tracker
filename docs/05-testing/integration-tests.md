# Integration-test target scenarios

## Status and test discipline

This is the integration-test plan for the target behavior in the functional and
non-functional requirements. It is not evidence that the target API, MQTT
topics, persistence, provider synchronizer, device snapshot client, dashboard,
or simulation pipeline is implemented. The current repository behavior is
described separately in the API, MQTT, and device specifications; tests for
the proposed contracts remain **blocked** until those contracts are approved
and implemented.

Each test records the fixture versions, UTC timestamps, source revisions or
sequences, message IDs, receipt times, and correlation IDs. Assertions use
source/event time rather than receipt time. No test may turn a proposed or
TBD value into an acceptance threshold. Where a requirement leaves a timeout,
freshness limit, retry policy, clock tolerance, payload limit, or latency
target **TBD**, the test is a scenario and evidence collector only, not a
pass/fail gate.

Unless stated otherwise, use one launch with an opaque `launch_id`, one
registered device, a controllable provider stub, a controllable MQTT broker,
and a controllable UTC clock. Seed persistence with a known schedule and
status revision, then clear it between scenarios.

## Scenarios

### IT-01 — Provider synchronization failure and recovery (FR-001, FR-009, FR-011, FR-013, NFR-REL-002)

**Setup:** Complete one successful provider sync and persist launch schedule,
status context, and its successful sync record. Make the provider return a
timeout or safe 5xx response.

**Stimulus:** Run the next scheduled synchronization, then restore the
provider and return a newer valid schedule.

**Observable assertions:**

- The failed attempt is recorded with a failed/unavailable outcome, source,
  start/completion context, and safe error text; credentials are absent.
- The last usable launch remains available for context, but API freshness is
  `stale` (or `unknown` when age cannot be established), never `current`.
- The monitoring dashboard shows provider degradation, the failed attempt, and
  the last successful sync; service and device health are not falsely changed
  to “launch aborted”.
- After recovery, the newer provider snapshot replaces the schedule, obtains
  its new source/revision context, and is exposed as current only under the
  approved freshness policy.

The indication delay, retry/backoff, and freshness thresholds are **TBD**;
do not assert invented numbers.

### IT-02 — Backend restart and persistence recovery (FR-010, FR-013, NFR-REL-001)

**Setup:** Persist a launch, status snapshot, historical sync/status records,
and device connection observation. Confirm the API and dashboard expose them.

**Stimulus:** Stop and restart the backend while the provider and broker are
available; then perform a normal provider sync and device synchronization.

**Observable assertions:**

- Persisted launch and relevant status/history survive restart without a new
  provider response.
- Startup reports service health and re-establishes provider/MQTT work without
  duplicating records or inventing a launch event.
- Until a fresh synchronization passes, API/device presentation preserves the
  last-known data only as stale or unknown; it is not current merely because
  the process restarted.
- The dashboard distinguishes restart/recovery from provider failure and shows
  recent errors and connected-device state.

Retention duration, restart recovery time, and availability thresholds are
**TBD** and remain blocked as quantitative gates.

### IT-03 — Duplicate and out-of-order status delivery (FR-004, FR-006, FR-012, NFR-REL-003)

**Setup:** Use accepted target status messages for one launch: revision 10
`HOLD`, revision 11 `GO`, and revision 12 `ABORTED`, with distinct message/event
IDs and source times. Configure the proposed status topic with its approved
QoS/retention policy; do not assume MQTT provides ordering or exactly-once
delivery.

**Stimulus:** Deliver revision 11 twice, then deliver revision 10 after 11,
deliver revision 12 twice, and finally deliver a delayed non-terminal revision
11 after 12. Repeat the sequence after reconnect/replay.

**Observable assertions:**

- The first accepted update changes state once; a duplicate is idempotent and
  does not create a second event, notification, or history transition.
- The older/out-of-order update cannot roll back status, countdown, schedule,
  or freshness; it is retained in safe diagnostics with its rejection reason.
- A delayed non-terminal update cannot reopen the accepted terminal state.
- Device and backend agree on the accepted state after reconciliation, while
  missing/contradictory ordering metadata is marked unknown/unreconciled
  rather than guessed.
- MQTT delivery evidence records duplicates/loss as transport behavior; the
  test relies on snapshot synchronization/persistence for recovery, not on
  replay of every MQTT message.

Exact ordering keys, terminal-state policy, and message schema are proposed
contracts; this scenario is blocked until approved.

### IT-04 — MQTT disconnect, reconnect, and resynchronization (FR-004, FR-012, FR-014, NFR-REL-001)

**Setup:** The configured event sequence is active; the device is authenticated,
subscribed, and synchronized with a current schedule/status. Capture its
connection, heartbeat, and data state.

**Stimulus:** Disconnect Wi-Fi, then broker/proxy, then backend independently.
While disconnected publish status/event messages using the approved delivery
semantics, restore dependencies, reconnect, and force the approved snapshot
sync flow.

**Observable assertions:**

- Device transitions through the approved disconnected/stale/syncing states
  and makes no manual-reconfiguration assumption.
- Connection success and a retained message do not by themselves make data
  current. Until synchronization and freshness checks pass, the device marks
  schedule/status/countdown/simulation stale or unknown and does not display
  them as current.
- Re-subscription/authentication and snapshot reconciliation occur after
  reconnect; duplicate or delayed messages follow IT-03 ordering rules.
- MQTT QoS 0 loss is tolerated, QoS 1 duplicates are tolerated, and non-retained
  event history is not treated as replayable. Retained status, if approved,
  remains last-known context only.
- Dashboard MQTT status reflects the active-phase disconnect and recovery;
  device availability is based separately on HTTP heartbeat receipt.

Reconnect timing, retry/backoff, offline display age, and retained-message
expiry are **TBD**.

### IT-05 — API unavailable then recovery (FR-002, FR-003, FR-012, NFR-REL-001, NFR-REL-002)

**Setup:** Device has a previously known launch snapshot. Make the API return
the specified 503 (and separately a safe 500); restore it with a newer valid
`/api/v1/launches/next` response.

**Stimulus:** Request at startup and during communication recovery, then retry
after API restoration.

**Observable assertions:**

- The client handles the documented error envelope without treating an error
  body as launch data or losing its device identity/configuration.
- API consumers expose unavailable/stale/unknown state and never present the
  cached snapshot as current.
- A successful response honors `availability`, `freshness`, `evaluated_at`,
  launch identity, schedule fields, and latest-sync status; `evaluated_at` is
  not used as an actual launch time.
- Recovery reconciles the snapshot with MQTT state by launch ID and approved
  revision/order rules, without relying on every missed MQTT message.

Authentication, timeout, retry, caching, and response-time thresholds are
**TBD**; those assertions remain blocked.

### IT-06 — Accepted schedule change (FR-005, FR-008, FR-012, NFR-CLOCK-002)

**Setup:** Current launch has an approved schedule timestamp and synchronized
device clock. Seed revision 20 with schedule A.

**Stimulus:** Provider/API and MQTT snapshot deliver newer revision 21 with
schedule B; then deliver delayed revision 20 and a duplicate revision 21.

**Observable assertions:**

- Schedule B replaces schedule A only once; the old schedule remains in
  history/audit context, and the countdown is recomputed from B.
- Schedule information remains distinct from an actual launch time; receipt or
  evaluation time is never substituted.
- Delayed A cannot restore the superseded countdown; duplicate B is
  idempotent.
- Device, API, and dashboard identify the same launch and schedule revision,
  with current/stale/unknown state determined independently of transport
  connectivity.

Provider mapping, schedule-window/“next” selection, and update-delay/error
thresholds are **TBD** and block final acceptance.

### IT-07 — Stale, unknown, and missing state (FR-011, FR-012, FR-013, FR-014, NFR-FRESH-001, NFR-FRESH-002)

**Setup:** Prepare current, old-with-known-source-time, missing-source-time,
and malformed/unsupported status, schedule, telemetry, and trajectory fixtures.

**Stimulus:** Inject each fixture through its proposed API/MQTT path, allow a
provider sync to fail, and reconnect with a retained last-known value.

**Observable assertions:**

- Currentness is evaluated separately for schedule, status, telemetry,
  trajectory, and device connectivity.
- Old data is marked stale; absent/insufficient age is unknown/unavailable;
  malformed or unsupported data is rejected without changing accepted state.
- API, device, and dashboard never render stale/unknown data as current and
  retain safe diagnostics for rejection and freshness decisions.
- A stale value may remain visible only with an explicit stale/unavailable
  label and must not become a confirmed event or reliable countdown.

Freshness limits and transition delays are **TBD**; no age is a pass/fail
boundary until approved.

### IT-08 — Clock unavailable or corrected (FR-005, FR-008, NFR-CLOCK-001, NFR-CLOCK-002)

**Setup:** Seed a schedule timestamp and a known synchronized UTC clock.
Provide a trusted reference clock and a controllable device clock.

**Stimulus:** Remove or invalidate time synchronization, advance through a
network interruption, then apply a clock correction and a newer schedule
revision.

**Observable assertions:**

- Countdown is derived from the scheduled timestamp and synchronized clock,
  not from counting MQTT messages.
- With unsynchronized/unknown clock age, device displays an explicit
  unavailable/uncertain-clock state rather than a precise current countdown.
- After correction, the device reconciles schedule and clock state and does
  not continue displaying a superseded countdown; no actual launch time is
  inferred.
- API/dashboard expose the relevant clock/data condition where their approved
  contracts include it.

Clock source, maximum sync age, permitted error, and correction/update timing
are **TBD**, so accuracy assertions are blocked.

### IT-09 — Simulation labeling and safety (FR-007, NFR-SIM-001)

**Setup:** Use approved target telemetry and trajectory samples with
`simulated: true`, simulation identity, source/generation time, and sequence.
Also prepare a missing/false simulation marker and stale sample.

**Stimulus:** Deliver valid samples, duplicate/out-of-order samples, retained
or replayed samples where applicable, then invalid and stale samples through
device, API/dashboard, and persistence paths.

**Observable assertions:**

- Every distributed, retained, persisted, and displayed value retains the
  machine-readable simulation marker and a human-visible **SIMULATED** label.
- Labeling survives reconnect, replay, stale display, and dashboard rendering;
  values never imply rocket or ground-station measurements.
- Duplicate/out-of-order samples do not regress the accepted stream.
- Missing/false marker, unknown age, or stale data is rejected or shown as
  unavailable/stale simulated data, never as live telemetry/trajectory.

Simulation cadence, numeric fields, units, retention, and phase gating are
**TBD**; tests must not fabricate them.

### IT-10 — Monitoring dashboard cross-service view (FR-013, FR-014, FR-015, NFR-REL-002, NFR-FRESH-002)

**Setup:** Run the provider, backend, broker, and one device through healthy
state; create a known sync error, device disconnect, stale launch, rejected
message, and recent recovery.

**Stimulus:** Apply the failures and recoveries in IT-01–IT-09.

**Observable assertions:**

- Dashboard shows backend health, provider synchronization outcome and source,
  connected/disconnected device status, freshness/degraded state, and recent
  safe operational errors.
- Dashboard does not claim a provider success from a retained schedule, a
  device connection from a stale device observation, or current data from
  transport connectivity alone.
- Errors identify entity/source/revision and reason where available without
  credentials or payload secrets.
- Recovery clears or updates only the affected condition and preserves
  historical evidence needed for troubleshooting.

Dashboard fields, retention, alert wording, and degradation/latency thresholds
are not fully specified; corresponding checks remain blocked until approved.
Availability from heartbeat receipt must be separate from MQTT status.

### IT-11 — Rocket configuration and launch event cycle (FR-016, FR-017)

**Setup:** Provide two upcoming launches with matching rocket configurations
and ordered timed events. Use a controllable clock, API and MQTT broker.

**Stimulus:** Retrieve configuration and the first launch; advance through the
countdown, first event, launch, and confirmed final event.

**Observable assertions:**

- The device matches the rocket type, resolves countdown and event timings,
  and displays the upcoming countdown without opening MQTT.
- At the first event it opens MQTT, receives live updates during the sequence,
  then closes MQTT after the final event and requests the next launch.
- The next launch and its matching configuration start a new countdown cycle.
- Missing configuration, an uncertain clock, or an ambiguous final event does
  not invent a time or silently advance. Exercise resynchronization after
  startup or interruption during an active sequence.

Timing representation, event confirmation and retry policy remain TBD.

### IT-12 — Heartbeats independent of MQTT (FR-014, FR-018)

**Setup:** Run the device, API and dashboard with an agreed heartbeat interval
and offline threshold; start during countdown with MQTT intentionally closed.

**Stimulus:** Observe heartbeats in countdown and active phases, interrupt and
restore the API, then let heartbeats expire.

**Observable assertions:**

- The API records receipt of each accepted heartbeat independently of MQTT;
  the dashboard shows device availability separately from MQTT state.
- Intentional MQTT disconnection does not mark a recently heartbeating
  device offline. Missed/failed heartbeat delivery is not reported as success.
- After the agreed expiry threshold the dashboard reports unavailable/stale;
  recovery follows an accepted heartbeat and does not imply fresh launch data.

The interval, retry behavior, threshold, and dashboard wording remain TBD.

## Coverage and exit criteria

Map every completed test to its FR/NFR IDs and attach broker/API/device logs
with UTC timestamps. A scenario passes only when its referenced contracts are
implemented and its non-TBD acceptance values are approved. Otherwise record
**blocked — contract/TBD**, not pass or fail. Do not claim coverage for the
current text-only `launch/status` sample as coverage of the proposed launch,
event, telemetry, trajectory, or recovery protocols.