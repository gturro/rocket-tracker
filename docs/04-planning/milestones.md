# Rocket Tracker implementation milestones

## Status convention

This plan is the execution order for the initial prototype. A milestone is
complete only when its completion checks have evidence in the repository or in
a repeatable test/run record. “Documented” means described as a target in the
current documentation; it does not mean implemented or verified.

The current documented status is:

- Product scope includes one launch-schedule provider, one ESP32/OLED, a
  self-managed deployment, a monitoring dashboard, basic launch history, and
  simulated telemetry and trajectory.
- MQTT-over-WebSockets, component boundaries, conceptual entities, state
  machines, and proposed message shapes are documented as target design.
- Provider selection, persistence retention, exact API/MQTT contracts,
  simulation model/cadence, security provisioning, and freshness/retry
  thresholds remain pending decisions.
- Repository evidence currently shows scaffolding and transport/reconnect
  examples, not a verified end-to-end implementation: ingestion is a stub,
  launch/device handlers return `501`, the publisher sends status-event JSON
  that firmware does not interpret,
  and no dashboard or simulator is evidenced.

The following milestones therefore track verified completion rather than
assuming that a documented target already works. Telemetry and trajectory are
always prototype simulation data: every payload, stored value, dashboard view,
and ESP32 display must carry `simulated: true` and a human-visible
**SIMULATED** label. They must never be represented as rocket or ground-station
measurements.

## Ordered milestones

### M1 — Product definition and release boundary

**Depends on:** None.

Confirm the users, primary end-to-end scenario, in-scope/out-of-scope
features, one-device prototype boundary, schedule-versus-actual semantics,
and the definition of a usable first release. Trace each in-scope capability
to a functional requirement and an acceptance check. Record assumptions and
open questions instead of inventing provider or operational thresholds.

**Complete when:**

- Scope, requirements, user stories, glossary, and acceptance criteria agree.
- The release boundary explicitly excludes direct rocket telemetry and
  commercial/public-user features.
- Scheduled time is distinct from actual launch time.
- Simulated telemetry/trajectory and their mandatory labeling are explicit.
- Every remaining unknown has an owner/decision point, including provider and
  freshness thresholds.

### M2 — Provider validation and selection decision

**Depends on:** M1.

Evaluate candidate launch-schedule providers against coverage, data quality and
schedule semantics, update/freshness behavior, availability, authentication,
rate limits, terms, and self-managed deployment constraints. Define the
provider-neutral normalization boundary and document the selected provider
only after validation.

**Complete when:**

- A repeatable evaluation record and a selected provider are recorded in
  ADR-002, or the milestone is explicitly blocked with the unresolved
  decision documented.
- Provider identity mapping, status mapping, schedule-window semantics,
  corrections, and source timestamps are specified.
- A provider smoke test proves authenticated/configured retrieval without
  committing credentials.
- Failure behavior retains the last valid schedule and exposes sync failure
  and freshness.
- No provider, threshold, or accuracy claim is treated as verified before the
  evidence exists.

### M3 — Architecture, data model, and interface contracts

**Depends on:** M1; provider-specific portions also depend on M2.

Ratify the component responsibilities and deployment topology, persistence and
retention approach, launch/device state rules, and versioned HTTP and MQTT
contracts. Define identity, timestamps, freshness, revisions/sequences,
deduplication, malformed-message handling, payload limits, and the
HTTP/MQTT-over-WebSockets boundary. Keep proposed choices visibly pending
until approved.

**Complete when:**

- API and MQTT contracts contain implementable schemas, examples, errors,
  topic/access rules, compatibility, QoS/retention, and reconnect/snapshot
  behavior.
- Persistence supports current launch state, basic history, sync outcomes,
  device status, and safe operational records.
- State transitions and schedule/actual timestamp rules have tests or
  executable contract fixtures.
- Simulation fields define identity, phase gating, units/model, cadence, and
  stale behavior, while retaining the mandatory simulation marker.
- Security decisions cover device/service identity, least-privilege ACLs,
  TLS or equivalent protected transport, secret handling, rotation, and
  payload/rate limits; unresolved thresholds remain explicitly pending.

### M4 — Vertical backend-to-simulated-client slice

**Depends on:** M2 and M3.

Implement the smallest complete slice using a provider fixture or adapter:
ingest and normalize one launch, persist it, serve the current snapshot over
HTTP, publish versioned status/event messages, and run a simulated client that
retrieves the snapshot, subscribes, reconciles duplicates/out-of-order data,
and displays state. Include a deterministic simulation source for clearly
labelled telemetry and trajectory.

**Complete when:**

- A clean local run exercises ingestion → persistence → HTTP → MQTT → client.
- Restart/reconnect obtains a snapshot and does not require every prior event.
- The client calculates countdown from a synchronized schedule timestamp, not
  per-second network messages, and marks stale/unknown data safely.
- The client retrieves rocket configuration and timed events, sends HTTP
  heartbeats independently of MQTT, connects at the first event, and
  disconnects after the final event before fetching the next launch.
- HOLD, GO, ABORT, schedule revision, duplicate, delayed, malformed, and
  unavailable-provider cases have automated checks.
- Simulated telemetry and trajectory are machine-labelled and visibly labelled
  in every client output; no real-data claim is made.

### M5 — ESP32/OLED integration

**Depends on:** M4.

Replace the simulated client presentation path with the ESP32 target while
retaining the same contracts. Implement HTTP snapshot synchronization,
MQTT-over-WebSockets authentication/subscription, local countdown, compact
status/event screens, simulated telemetry/trajectory screens, bounded parsing,
and safe reconnect/state recovery for the 0.96-inch OLED.

**Complete when:**

- The device retrieves and renders the next launch and schedule countdown.
- The device retrieves the matching rocket configuration, sends periodic HTTP
  heartbeats, and runs the first-event-to-final-event MQTT cycle.
- HOLD, GO, and ABORT plus stale/unknown/disconnected states are legible.
- Wi-Fi, MQTT, API, malformed/oversized payload, queue-full, clock, and
  reconnect cases are exercised; recovery needs no manual reconfiguration.
- Reconnect performs resynchronization and does not present retained or
  last-known data as current without freshness evidence.
- Telemetry and trajectory screens retain a prominent **SIMULATED** label.
- Memory, payload-size, and display constraints are measured for the target
  firmware/build, not inferred from scaffolding.

### M6 — Operational dashboard and deployment

**Depends on:** M4; M5 for device connectivity evidence.

Build the minimal self-managed dashboard and deployment wiring. Show backend
health, provider synchronization outcome and last successful sync, freshness,
connected/stale/disconnected devices, recent safe operational errors, and
simulation status. Do not turn the dashboard into a public launch product or
claim unavailable data is current.

**Complete when:**

- A local/private deployment starts the required services and has documented
  configuration and health checks.
- Dashboard values come from the same authoritative operational records as
  the API/device paths.
- Heartbeat-based device availability is distinct from MQTT connectivity; an
  intentional countdown-phase MQTT disconnect is not a device failure.
- Provider outage, backend restart, broker/proxy outage, device disconnect,
  stale data, and simulator failure are visible with safe diagnostics.
- Logs and dashboard data contain no credentials or payload secrets.
- The dashboard identifies simulated telemetry/trajectory as simulated
  wherever they are shown.

### M7 — Failure, security, and resilience verification

**Depends on:** M5 and M6.

Run deliberate fault injection and security checks across provider, backend,
database, broker, proxy, network, clock, device, and simulator boundaries.
Verify bounded retries/backoff, persistence recovery, event reconciliation,
freshness classification, safe degradation, and least-privilege access.

**Complete when:**

- The failure matrix has an observed result for every in-scope scenario,
  including duplicate/out-of-order events and unavailable clocks.
- Unauthorized API/MQTT access, cross-device topic access, invalid payloads,
  oversized payloads, credential leakage, TLS/certificate behavior, and
  secret rotation are tested or explicitly blocked with evidence.
- Recovery restores authoritative state without inventing launch times or
  converting simulated values into real telemetry.
- Any chosen freshness, retry, expiry, or latency threshold is documented
  with rationale and test evidence; undecided thresholds remain pending.

### M8 — Acceptance, release decision, and evidence

**Depends on:** M7.

Execute the acceptance suite against the deployed prototype, map results to
requirements and user stories, record known limitations, and decide whether
the initial release is complete. Update status statements to distinguish
verified behavior from remaining target work; do not close a milestone merely
because its documentation exists.

**Complete when:**

- All in-scope acceptance criteria pass for provider retrieval, persistence,
  HTTP, realtime status, countdown, ESP32 display, recovery, dashboard, and
  self-managed deployment.
- The end-to-end demonstration is repeatable from documented setup steps.
- Basic launch history and operational diagnostics survive the required
  restart/recovery checks.
- Simulated telemetry and trajectory are labelled in transport and device
  acceptance evidence, and wherever else they are retained or presented.
- Open provider, contract, security, and threshold decisions are either
  resolved with evidence or listed as explicit release blockers/limitations.
- The release report records what is verified, what is only documented, and
  what remains unknown.

## Dependency summary

`M1 → M2 → M3 → M4 → M5 → M6 → M7 → M8`.

M3 may begin its provider-neutral work after M1, but provider-specific
normalization cannot be completed until M2. M6 depends on the backend slice
and device status contract; M7 and M8 require the integrated paths rather than
scaffolding or placeholder messages.