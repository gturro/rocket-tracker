# Test strategy and requirements traceability

## Status and scope

This is the verification plan for the initial prototype described in
[Project Scope](../00-overview/scope.md). It covers one self-hosted backend,
one external launch-schedule provider, one physical ESP32 with OLED, the
monitoring dashboard, persistence, MQTT-over-WebSockets, and the HTTP
interface. Telemetry and trajectory are **simulated prototype data**, not
rocket or ground-station measurements.

The entries below define verification to be performed; they do not claim that
the tests, implementation, provider, or contracts already exist. A test is
accepted only when its referenced design contract is approved and its
thresholds are agreed. **TBD** criteria are blocked pending agreement and
must not be silently replaced by implementation limits.

## Verification levels

- **Unit** — deterministic tests of parsing, normalization, state transitions,
  ordering/deduplication, freshness, persistence, countdown, labeling, and
  error handling.
- **Contract** — schema, topic, HTTP, authentication, timestamp, version,
  payload-size, and simulated-data marker checks between producers and
  consumers. Proposed MQTT and HTTP contracts remain unapproved until
  ratified.
- **Integration** — backend, provider adapter, persistence, broker, HTTP,
  dashboard, and device interactions, including restart and reconnect.
- **Simulated device/clock** — a device harness with controlled Wi-Fi,
  broker/API, messages, timestamps, clock corrections, and **labeled
  simulated telemetry/trajectory**. It is not evidence of physical hardware
  behavior.
- **Physical acceptance** — the ESP32/OLED, real network, broker, backend,
  provider, and dashboard under agreed operating conditions. Physical results
  supersede simulation only for the behaviors they exercise.

Fault injection is required at every applicable level: provider errors and
malformed responses, API/broker refusal, dropped/duplicated/delayed/reordered
messages, oversized/invalid payloads, persistence and process restart, clock
loss/jump, Wi-Fi loss, power cycle, full queues/storage, invalid credentials,
certificate failures, and dashboard dependency failures. Record injected
fault, expected safe state, observed state, evidence, and recovery time.

## Functional requirements traceability

| Requirement | Unit / contract verification | Integration / simulated device or clock | Physical acceptance |
| --- | --- | --- | --- |
| FR-001 Launch discovery | Provider adapter contract; normalization, pagination/rate/error mapping units | Stub provider success, empty, malformed, timeout, rate limit, and changed schedule; persistence check | Run against the selected provider and confirm one-provider scope |
| FR-002 Launch information | HTTP schema/status/error contract; serialization units | API with current, stale, unavailable, and persisted launch data | Request from the ESP32 and inspect the deployed API response |
| FR-003 Device synchronization | Snapshot request/response contract and identity units | Simulated device startup/reconnect requests next launch and reconciles revision | Physical ESP32 requests and displays the next launch |
| FR-004 Realtime communication | MQTT topic/envelope contract; publish and authorization units | Broker integration with status changes, disconnect, reconnect, duplicate and delayed delivery | Observe status delivery to the physical device |
| FR-005 Countdown | Timestamp/time-zone and countdown units, including schedule revision | Controlled clock before/after interruption and resynchronization; compare to reference clock | Observe scheduled countdown on OLED with an agreed clock source |
| FR-006 Launch events | Event vocabulary, ordering, terminal-state, and deduplication units | Inject HOLD, GO, ABORT, malformed, duplicate, delayed, and out-of-order events | Confirm each event is rendered safely on the OLED |
| FR-007 Simulated telemetry and trajectory | Payload contract requires machine-readable `simulated: true` and source/generation time; rendering requires a human-visible **SIMULATED** label | **Simulated** telemetry/trajectory generator and device harness; replay, stale, unknown, reconnect, and fault-injected streams must retain labels and never look live. Check the dashboard only if it displays these streams. | Physical OLED displays both streams with **SIMULATED**; no real-flight claim |
| FR-008 Schedule presentation | Model/UI units distinguish planned schedule timestamps from `launched_at` | Schedule change and event-time correction through API, MQTT, persistence, and simulated device | Inspect OLED/dashboard wording and values |
| FR-009 Single schedule provider | Configuration/provider-selection contract; adapter units reject unintended providers | Verify only the selected provider is called and failures expose degraded state | Confirm deployed configuration and provider behavior |
| FR-010 Launch data persistence | Repository units for upcoming/status/history/operational records and restart semantics | Write, restart, reload, and reconcile records; inject storage failure | Restart deployed backend and verify retained data without claiming freshness |
| FR-011 Provider synchronization failure | Error-state and retention units | Inject provider timeout/invalid response; verify last data is marked stale/unavailable and dashboard shows failure | Observe dashboard and API after provider outage |
| FR-012 Device communication recovery | Reconnect/state-machine and stale-data units | Fault-inject Wi-Fi, backend, broker, HTTP, and power interruption; restore and resynchronize | Physically interrupt/restore network and power; verify no stale data is shown current |
| FR-013 Monitoring dashboard | Health/error/status aggregation and presentation units | Integrate backend, provider, device, persistence, and injected faults; verify dashboard signals | Inspect deployed dashboard for all required indicators |
| FR-014 Device connection status | Device identity/HTTP heartbeat/state contract and transition units | Distinguish recent heartbeat with MQTT intentionally idle from heartbeat expiry and active MQTT failure | Verify both heartbeat availability and MQTT state on the dashboard |
| FR-015 Operational information | Structured diagnostic/redaction units | Exercise sync, communication, ordering, freshness, and storage faults; verify searchable safe records | Review deployed diagnostics and troubleshooting information |
| FR-016 Rocket configuration | Configuration schema, rocket-type matching, ordered event timing and countdown units | Pull configuration and upcoming launch, resolve event timings, reject missing or ambiguous data | Verify matching rocket configuration and event schedule on the ESP32 |
| FR-017 Launch event communication cycle | Controlled-clock state-machine tests for first/final event boundaries | Verify no MQTT during countdown, connect at first event, updates during launch, disconnect after final event and request next launch | Observe the full device cycle and repeat for the next launch |
| FR-018 Device heartbeat | HTTP heartbeat contract and server receipt-time units | Observe periodic heartbeats in countdown and active phases; inject API failure and expiry | Confirm dashboard availability while MQTT is intentionally idle |

## Non-functional requirements traceability

| Requirement | Verification method and fault injection | Acceptance gate |
| --- | --- | --- |
| NFR-REL-001 | Integration and simulated device/clock: interrupt Wi-Fi, backend, and messaging; restore; verify retry, resync, stale/unavailable distinction | Recovery time and test duration **TBD — BLOCKED** |
| NFR-REL-002 | Contract/integration: make provider/service unavailable; inspect API, device, dashboard, retained data and history | Degradation indication delay and retention policy **TBD — BLOCKED** |
| NFR-REL-003 | Unit/contract plus simulated device: replay duplicate, delayed, and out-of-order updates, including terminal states | Ordering/reconciliation policy and cases **TBD — BLOCKED** |
| NFR-FRESH-001 | Contract and unit: verify data type, source/generation/receipt timestamps and age calculation for schedule, status, **simulated** telemetry, and **simulated** trajectory | Required fields and per-class maximum age **TBD — BLOCKED** |
| NFR-FRESH-002 | Unit/integration/simulated clock: inject old, missing-timestamp, and current samples across API, dashboard, and device | Freshness limits and stale-transition delay **TBD — BLOCKED** |
| NFR-SIM-001 | Contract, rendering, replay, and persistence checks: every distributed/displayed/retained telemetry and trajectory value has `simulated: true` and **SIMULATED** label; inject stale, malformed, and reconnect cases | No numeric threshold; approval is blocked until exact wording/persistence surfaces are agreed |
| NFR-LAT-001 | Integration/physical: timestamp backend publication and device presentation under documented workload; inject drops and reconnects; report p95/p99 | Maximum p95/p99, workload, and observation period **TBD — BLOCKED** |
| NFR-LAT-002 | Integration: measure successful/error HTTP server and client durations under documented workload; inject provider/API failures | Maximum p95/p99 and workload **TBD — BLOCKED** |
| NFR-SEC-001 | Repository/config review, log inspection, and agreed secret-detection check; inject invalid/missing configuration without logging secrets | Tool, scope, and release gate **TBD — BLOCKED** |
| NFR-SEC-002 | Contract/deployment and physical-network checks: invalid/untrusted certificate must fail; plaintext only on explicitly trusted network | Trust boundary and certificate provisioning/rotation **TBD — BLOCKED** |
| NFR-SEC-003 | Integration/security acceptance: missing, invalid, and insufficient credentials; verify topic/API authorization and safe diagnostics | Identity, ACL, rotation, and exception policy **TBD — BLOCKED** |
| NFR-SEC-004 | Deployment review and host scan from defined network boundary; inject/attempt unused interfaces | Exposure list, scan method, and release criteria **TBD — BLOCKED** |
| NFR-RES-001 | Physical/device stress: record firmware size/map, free/minimum heap during maximum message and reconnect/fault run | RAM/flash budgets, reserve, and duration **TBD — BLOCKED** |
| NFR-RES-002 | Integration load run with provider outage, reconnects, and target device count; measure CPU, memory, storage | Workload, device count, budgets, and period **TBD — BLOCKED** |
| NFR-CLOCK-001 | Simulated and physical clock: compare countdown with trusted reference before/during/after network loss and failed time sync | Clock source, sync age, permitted error, and duration **TBD — BLOCKED** |
| NFR-CLOCK-002 | Unit/integration/simulated clock: revise schedule and induce clock correction; verify no superseded countdown | Maximum update delay and transient error **TBD — BLOCKED** |

## Evidence and completion rules

Each executed case must identify requirement IDs, contract revision, software
and firmware versions, environment, injected faults, timestamps, raw
observations, and pass/fail decision. Mark simulated device, clock, telemetry,
and trajectory evidence explicitly as **SIMULATED**. Do not convert a passing
unit or contract check into physical acceptance. A requirement with a **TBD**
gate is **blocked**, not passed, until the decision is recorded in the
requirements/design contracts and the corresponding test is rerun.
