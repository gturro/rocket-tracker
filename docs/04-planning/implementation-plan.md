# Implementation plan

## Plan point 22 — incremental end-to-end prototype

This plan turns the documented target into verifiable increments. It is a plan,
not evidence that the target is implemented. **Current** describes repository
evidence; **target** describes the work to be completed; **open** records a
decision that must not be silently assumed.

### Baseline and sequencing

**Current**

- The Go API exposes health and placeholder launch/device routes; launch and
  device handlers return `501 Not Implemented`.
- The ingestion command does not fetch or process provider data.
- SQLite migrations and repositories exist, but are not yet connected to the
  server or ingestion process. The Compose stack remains scaffolding.
- The publisher sends outbox status events to per-launch MQTT topics. Firmware
  subscribes to its configured topic and displays text, with transport reconnect and
  bounded message/queue handling.
- No simulator, trajectory flow, monitoring dashboard, or tested recovery
  workflow is evidenced.

**Target**

- One validated external schedule provider feeds normalized, persisted launch
  data.
- The draft HTTP and MQTT contracts are implemented only after their
  unresolved choices are approved.
- A simulated client proves the complete API/MQTT and display-facing behavior
  before hardware integration.
- The ESP32 then consumes the same contracts, with explicit freshness and
  recovery behavior.
- Integration, monitoring, recovery, and private deployment are verified as
  one operational prototype.

**Open before implementation:** provider identity and access terms; persistence
retention and deployment; exact API/MQTT schemas, topics, QoS, retention,
ordering, freshness thresholds, clock requirements, retry limits, simulation
cadence/units/trajectory reference system, device identity/ACLs, dashboard
technology, and private-deployment TLS/backup policy. Record decisions in the
relevant design/ADR documents before treating a proposed value as final.

### Increment 22.1 — validate the schedule provider first

**Depends on:** none.

1. Evaluate candidates against coverage, accuracy, update cadence, availability,
   authentication, rate limits, terms, and self-hosted operation.
2. Select one provider and record the choice and rejected alternatives.
3. Build a disposable contract probe using representative responses, including
   missing fields, schedule windows, provider status changes, rate limiting,
   invalid data, and outage responses.
4. Define the mapping to the conceptual launch and provider-sync model without
   treating schedule time as actual launch time.

**Verification:** repeatable probe fixtures pass validation; malformed and
outage cases produce safe failures; rate limits and credentials are handled
without secrets in logs or documentation.

**Deliverables:** selected-provider decision, provider mapping/fixtures,
validated access configuration, and a documented sync acceptance checklist.

### Increment 22.2 — implement the persistence and synchronization boundary

**Depends on:** 22.1.

1. Integrate the selected SQLite datastore and versioned migrations into the
   server and ingestion processes.
2. Implement repositories for current usable launches, basic events/outcomes,
   provider-sync attempts, freshness, devices, and safe operational records.
3. Implement bounded provider polling, validation, normalization, retry/backoff,
   and idempotent upsert behavior.
4. On failed or invalid refresh, retain the last valid schedule and record the
   failed/stale synchronization; never replace usable data with an empty
   failure.

**Verification:** restart persistence test; duplicate/upsert test; provider
success, partial, invalid, unavailable, and recovery fixtures; secret-safe
operational diagnostics; freshness is visible independently of schedule data.

**Deliverables:** running ingestion path, migrations/repositories, sync status
record, and tests proving last-known-data behavior.

### Increment 22.3 — implement and verify the target HTTP device interface

**Depends on:** 22.2 and approval of the draft API contract.

Implement `GET /api/v1/launches/next` as specified in
`docs/03-design/api-spec.yaml`, including `available`/`missing`, `current`/
`stale`/`unknown`, `evaluated_at`, launch schedule fields, and latest sync.
Return safe structured errors and align Nginx routing with the Go route; do not
claim the existing placeholder routes are complete.

Implement the approved rocket-configuration retrieval and HTTP device-heartbeat
interfaces as well. Configuration supplies the rocket type and ordered timed
events; the device associates it with the upcoming launch. Record heartbeat
receipt time independently of MQTT and use the approved monitoring policy.

**Verification:** contract tests cover current, stale last-known, missing,
unavailable, malformed request/response, and API restart cases. Verify that
consumers cannot mistake a schedule window, receipt time, stale value, or
`evaluated_at` for an actual launch time.

**Deliverables:** implemented endpoint, schema/contract tests, proxy-route
verification, and device snapshot client interface.

### Increment 22.4 — implement the versioned MQTT contract and simulator

**Depends on:** 22.2; contract decisions from 22.3 and the MQTT specification.

1. Replace placeholder text with validated versioned envelopes and approved
   topics for status, events, simulated telemetry, and simulated trajectory.
   Device heartbeat and snapshot synchronization use HTTP.
2. Implement identity, revision/sequence, deduplication, malformed/oversized
   rejection, and the chosen QoS/retained-message policy.
3. Build a deterministic simulated launch client before using an ESP32. It
   exercises snapshot retrieval, reconnect/resubscribe, delayed/duplicate/
   out-of-order messages, stale data, and broker/API failures.
4. Generate telemetry and trajectory only as prototype simulation. Every
   message and rendered value must carry machine-readable `simulated: true`,
   a simulation identity, source/generated time, freshness, and a human-visible
   **SIMULATED** label. Never imply rocket or ground-station measurements.

**Verification:** broker contract tests and replay/failure fixtures prove
ordering and reconciliation rules; simulated telemetry and trajectory are
distinguishable from provider schedule/status data; stale or unknown samples
are not rendered as current; payload and queue limits are respected.

**Deliverables:** approved MQTT contract, publisher/simulator, simulated-client
test harness, and labeled telemetry/trajectory fixtures.

### Increment 22.5 — integrate the ESP32 after simulated-client acceptance

**Depends on:** 22.3 and 22.4 passing their verification gates.

Implement the ESP32 configuration/next-launch pull, periodic HTTP heartbeat,
and structured MQTT consumer against the already-tested contracts. Keep MQTT
disconnected during countdown, connect at the first event, and disconnect after
the final event before requesting the next launch. Preserve local countdown semantics for planned
schedule times, show status/events, and display telemetry/trajectory only with
the **SIMULATED** label. During the active event sequence, on reconnect re-authenticate as required,
resubscribe, refresh the snapshot, reconcile ordering, and show stale/unknown
rather than presenting old data as current.

**Verification:** device/emulator tests for boot, snapshot, status changes,
simulated streams, malformed/oversized messages, queue pressure, Wi-Fi/MQTT
loss, API loss, clock uncertainty, reboot, and recovery. Hardware testing is
for transport/display behavior; it does not replace contract tests.

**Deliverables:** firmware integration, device test evidence, OLED display
acceptance evidence, and documented hardware limitations.

### Increment 22.6 — integrate operations monitoring

**Depends on:** 22.2–22.5.

Implement a private operations view/API for backend health, provider-sync
success/failure and freshness, heartbeat-based device availability, separately
reported MQTT status, broker/API
reachability, simulator state, and recent safe errors. Keep monitoring
read-only with respect to launch truth and do not expose credentials or payload
secrets.

**Verification:** dashboard checks use induced provider, datastore, API, broker,
proxy, simulator, and device failures; recovery changes are observable; stale
data and disconnected devices are clearly distinguished from healthy/current
state.

**Deliverables:** monitoring surface, health/error data contract, and an
operator test script with expected signals.

### Increment 22.7 — integration, recovery, and private deployment gate

**Depends on:** 22.6.

Run the complete Compose-based path: provider fixture or approved provider →
ingestion → persistence → API/proxy → simulator and MQTT broker → simulated
client → ESP32. Verify startup ordering/readiness, restart behavior, broker
reconnect, provider outage and recovery, datastore restore, and no-data/stale
states.

Prepare the private deployment with restricted host exposure, authenticated
least-privilege MQTT access, TLS or a trusted protected edge, protected runtime
secrets, health/readiness checks, restart policy, logs, backups, and a tested
restore procedure. Do not describe the current Compose stack as production
ready merely because it starts.

**Verification:** repeatable end-to-end smoke suite; failure-injection and
restore evidence; security check for secret/log leakage; deployment checklist
review; explicit confirmation that all telemetry and trajectory remains
simulated and labeled.

**Deliverables:** integration test report, recovery runbook, private deployment
configuration/runbook, backup/restore evidence, and a release decision listing
remaining open decisions and unimplemented scope.

## Completion rule

Point 22 is complete only when each dependency gate and deliverable above is
verified, the selected provider is documented, the simulated client passed
before ESP32 integration, and the end-to-end prototype distinguishes current
implementation evidence from target behavior and unresolved decisions.