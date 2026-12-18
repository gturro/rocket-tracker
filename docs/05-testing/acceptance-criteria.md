# Acceptance criteria

## 1. How to use this document

These criteria are the release gate for the initial Rocket Tracker prototype.
Each scenario is observable and traceable to a functional requirement (FR), a
non-functional requirement (NFR), a user story (US), or the project scope.

**Status terminology**

- **Existing check** means repository behavior or a documented configuration
  that can currently be observed. It is not a passing acceptance result.
- **Planned test** means the test must be implemented and executed before the
  criterion can pass.
- **Pending** means the requirement cannot pass until an explicitly TBD
  threshold, policy, or contract is agreed. No value in this document invents
  that threshold.
- A criterion passes only when the stated evidence is recorded. A missing,
  ambiguous, stale, or simulated value presented as live is a failure.

The HTTP and MQTT documents describe target contracts, not proof of delivery.
Until those contracts are implemented and approved, the corresponding planned
tests remain pending. Schedule timestamps are plans and must never be reported
as actual launch times. Prototype telemetry and trajectory are simulated and
must carry both a machine-readable marker and a human-visible label.

## 2. Current baseline (not acceptance evidence)

The repository currently provides a Compose development stack, a live `/health`
handler, MQTT transport/reconnect scaffolding, and firmware connection
indicators. The launch, device, ingestion, dashboard, countdown, persistence,
structured event, telemetry, and trajectory flows are incomplete or
placeholders. The publisher emits status-event JSON, but firmware does not
interpret it as status; this is not a completed application contract. These observations must not be
recorded as passes below.

## 3. Functional acceptance matrix

### Launch discovery and device experience

| ID | Traceability | Planned observable scenario and pass/fail evidence |
| --- | --- | --- |
| AC-FR-001 | FR-001, US-007 | Configure the selected single provider and run synchronization. **Pass:** an upcoming launch is retrieved, normalized, stored or updated, and the synchronization result and source time are recorded. **Fail:** no retrieval occurs, data is silently discarded, or a failed attempt is reported as successful. |
| AC-FR-002 | FR-002, US-001 | Request the target launch-information API for a known stored launch and for no available launch. **Pass:** the response follows the approved HTTP contract, identifies scheduled time as schedule information, includes applicable source/freshness state, and returns the defined no-launch outcome without an old launch presented as current. **Fail:** a placeholder/501 response, undocumented shape, or actual launch time inferred from schedule/receipt time. |
| AC-FR-003 | FR-003, US-001 | Start a simulated ESP32 client, request the next launch, then repeat when no upcoming launch exists. **Pass:** the device receives and displays the same next launch as the API, including its scheduled time, and displays an explicit no-launch state in the second case. **Fail:** the device cannot request the snapshot or shows a prior launch as current. |
| AC-FR-004 | FR-004, US-003 | Connect a device subscribed through the approved realtime transport; publish a valid launch status change. **Pass:** the connected device receives and displays the change as a status update under the approved message contract. **Fail:** a valid update is not delivered, is displayed as arbitrary text, or changes state without a valid message. |
| AC-FR-005 | FR-005, US-002 | Set a scheduled timestamp and a controlled synchronized device clock; advance the clock without delivering periodic countdown messages. **Pass:** the device calculates and updates the countdown from the scheduled timestamp and distinguishes it from status/event text. **Fail:** countdown depends on message cadence, uses receipt time, or continues as current when its clock is unsynchronized. |
| AC-FR-006 | FR-006, US-003 | Send valid `HOLD`, `GO`, and `ABORT` events, then send malformed or unsupported event data. **Pass:** each supported event is visibly displayed as an event; invalid input is rejected and does not create a confirmed event. **Fail:** events are indistinguishable from countdown text, arbitrary text creates an event, or unavailable status is shown as confirmed. |
| AC-FR-007 | FR-007, US-004 | Run the prototype simulation during a launch and inspect transport payloads, device presentation, and any other presentation or retained record of telemetry and trajectory. **Pass:** both streams carry `simulated: true` (or the approved equivalent), and every display shows a human-visible `SIMULATED` label; no surface attributes them to a rocket, ground station, or live provider. **Fail:** either marker is missing, false, stripped after reconnect/replay, or telemetry/trajectory is presented as live. Displaying these streams on the monitoring dashboard is not required. |
| AC-FR-008 | FR-008, US-001/002 | Provide a schedule window and, separately, an authoritative actual launch time when available. **Pass:** the device, API, history, and dashboard label the scheduled time as schedule information and show actual time only when supplied by an authoritative source. **Fail:** the two concepts are conflated or receipt time is presented as actual launch time. |
| AC-FR-009 | FR-009, scope | Inspect provider configuration and execute synchronization with the configured provider. **Pass:** exactly one selected external schedule provider is used for the initial prototype and its identity is observable in synchronization/source information. **Fail:** an unapproved second provider is required, silently substituted, or the source cannot be identified. |

### Persistence, failure, and recovery

| ID | Traceability | Planned observable scenario and pass/fail evidence |
| --- | --- | --- |
| AC-FR-010 | FR-010, scope, US-010 | Store an upcoming launch, status/event, and basic history; restart the backend; query the API and dashboard. **Pass:** the usable launch, relevant status, and basic historical records remain available with source/freshness context. **Fail:** restart loses them, reconstructs history without evidence, or presents unavailable data as current. |
| AC-FR-011 | FR-011, US-007 | Complete one successful provider sync, make the provider unavailable, and run another sync. **Pass:** the last usable launch information is retained, the failed/degraded sync and its safe operational reason are visible on the dashboard, and retained data is marked stale/unavailable rather than current. **Fail:** failed data overwrites good data, the failure is hidden, or old data is labeled current. |
| AC-FR-012 | FR-012, US-005/010 | Interrupt Wi-Fi, backend, and active-phase messaging independently; observe the device and restore each dependency. **Pass:** the device marks unavailable or stale data, restores HTTP and heartbeats, reconnects MQTT only if the event sequence is active, resynchronizes, and preserves simulation labels. **Fail:** manual reconfiguration is required, stale data is shown as current, or an intentional idle MQTT disconnect is treated as a failure. |

### Monitoring and operations

| ID | Traceability | Planned observable scenario and pass/fail evidence |
| --- | --- | --- |
| AC-FR-013 | FR-013, US-006/007/008/009 | Open the monitoring dashboard with healthy services, a failed provider sync, a disconnected device, and a recent error. **Pass:** backend health, provider synchronization state/freshness, device state, and recent errors are all visible and distinguishable by state. **Fail:** any required area is absent, a degraded state looks healthy, or dashboard output is treated as the device's launch interface. |
| AC-FR-014 | FR-014, US-008/012 | Observe a device sending HTTP heartbeats while MQTT is intentionally disconnected, then stop heartbeats and later restore them. **Pass:** the dashboard distinguishes heartbeat availability from MQTT connectivity and reflects loss/recovery using the agreed receipt-time policy. **Fail:** idle MQTT alone marks the device offline or an expired heartbeat is reported as current. Offline thresholds remain TBD. |
| AC-FR-015 | FR-015, US-009/010 | Exercise provider failure, API/backend failure, broker/device disconnect, and recovery. **Pass:** operational records retain safe timestamps, affected component/category, outcome or severity, and recovery information sufficient to troubleshoot; secrets are absent. **Fail:** there is no record, the record cannot identify the affected area, or missing history is implied to have been recovered. |
| AC-FR-016 | FR-016, US-011 | Retrieve rocket configurations and the upcoming launch. **Pass:** the device matches rocket type, countdown information, and ordered event timings to the launch; missing or ambiguous timing is not treated as current. **Fail:** the configuration or launch cannot be matched or a planned event is presented as confirmed. |
| AC-FR-017 | FR-017, US-011 | Advance a controlled clock across the first event, launch, and final event. **Pass:** MQTT remains closed during countdown, connects at the first event, supports updates during the sequence, closes after the final event, and the device requests the next launch and repeats. **Fail:** MQTT is kept open throughout countdown or the cycle advances without a valid final-event indication. Event confirmation policy remains TBD. |
| AC-FR-018 | FR-018, US-012 | Observe HTTP requests during countdown and the MQTT event phase, then inject heartbeat failure. **Pass:** heartbeats continue in both phases; the backend records receipt and the dashboard distinguishes heartbeat health from MQTT status. **Fail:** heartbeats depend on MQTT or failed delivery is reported as a successful heartbeat. Interval and timeout thresholds remain TBD. |

## 4. Prototype completion scenarios

These scenarios demonstrate the end-to-end completion definition in scope and
must be run in addition to the individual FR tests.

| ID | Planned scenario | Pass/fail evidence |
| --- | --- | --- |
| AC-PROT-001 | Start the self-hosted deployment with the selected provider stub, persistence, broker, dashboard, and simulated device. Retrieve a launch, request it over HTTP, synchronize the device, and display the schedule/countdown. | **Pass:** all target components start and the same launch identity and scheduled time can be traced provider → storage → API → device/dashboard. **Fail:** a component is a placeholder or the trace breaks. |
| AC-PROT-002 | Publish status events through the approved realtime contract and run the simulator for telemetry and trajectory. | **Pass:** `HOLD`, `GO`, and `ABORT` are displayed distinctly; telemetry and trajectory reach the device with machine-readable simulation markers and human-visible simulated labels. **Fail:** either device stream is absent, mislabeled, or treated as actual flight data. |
| AC-PROT-003 | Restart the backend after writing launch state, status, and basic history; then repeat device synchronization. | **Pass:** state/history survives and the device receives currentness information; no detailed historical telemetry is required. **Fail:** records disappear or retained values are presented without freshness. |
| AC-PROT-004 | Run provider failure, broker failure, device disconnect, and restoration in one deployment exercise. | **Pass:** each failure is visible, last-known values are not falsely current, and device/dashboard/service recovery is observable without manual reconfiguration. **Fail:** any failure is silent or recovery is asserted without evidence. |

## 5. Non-functional verification

Every row below is a **planned test**. A row marked pending cannot pass until
the stated TBD decision is recorded in the requirements/design baseline.

| ID | Planned verification and pass/fail observation | Status |
| --- | --- | --- |
| NFR-REL-001 | Interrupt Wi-Fi, backend, and messaging, restore them, and observe device/service state and resynchronized data. Verify disconnected/unavailable/stale/current distinctions. Record recovery time and test duration against the agreed target. | Pending: recovery-time and duration thresholds TBD |
| NFR-REL-002 | Disable the provider or required service. Verify API, device, and dashboard expose degraded/unavailable state, retain only permitted last-known data, and do not claim missing history was recovered. | Pending: degradation-indication delay and retention policy TBD |
| NFR-REL-003 | Replay duplicate, delayed, and out-of-order status messages, including reconnect delivery. Verify idempotence, ordering/reconciliation, and that unavailable status cannot become a confirmed event. | Pending: ordering policy and acceptance cases TBD |
| NFR-FRESH-001 | Inspect API/MQTT/device/dashboard payloads and displays for data type, source/generation time, receipt time where applicable, and observable age. Compare with controlled timestamps. | Pending: required timestamp fields and per-class age limits TBD |
| NFR-FRESH-002 | Inject current, old, and missing-timestamp schedule/status/simulation samples. Verify API, dashboard, and device show current only when justified; otherwise stale or unknown. | Pending: freshness limits and transition delay TBD |
| NFR-SIM-001 | Inspect every distributed, displayed, replayed, and retained telemetry/trajectory value. Verify `simulated: true` and a human-visible simulated label, including after reconnect. | Planned; no numeric threshold |
| NFR-LAT-001 | Timestamp backend status publication, device receipt, and presentation under the documented workload; report dropped/late messages and percentile distribution. | Pending: p95/p99, workload, and observation period TBD |
| NFR-LAT-002 | Measure server and client duration for successful and error HTTP launch-information responses under the initial workload; report percentile distribution. | Pending: p95/p99 and workload TBD |
| NFR-SEC-001 | Review source/configuration and normal logs, then run the agreed secret-detection check. Verify no credentials or secrets are committed or logged. | Pending: tool, scope, and release gate TBD |
| NFR-SEC-002 | From the defined untrusted boundary, attempt invalid/untrusted certificate connections and inspect transport configuration. Verify TLS peer validation and no plaintext MQTT/WebSocket exposure there. | Pending: trust boundary and certificate lifecycle TBD |
| NFR-SEC-003 | Attempt messaging/API operations with missing, invalid, and insufficient credentials. Verify rejection and least-privilege permitted operations. | Pending: identity, authorization, rotation, and exceptions TBD |
| NFR-SEC-004 | Review deployment exposure and scan the deployed host from the agreed network boundary. Verify only required interfaces/services are exposed. | Pending: exposure list, scan method, and release criteria TBD |
| NFR-RES-001 | Build firmware and record size/map; measure free and minimum free heap while connected and processing the maximum supported message. | Pending: RAM/flash budgets, reserve, and duration TBD |
| NFR-RES-002 | Measure backend/self-hosted service CPU, memory, and storage at steady state and peak during the documented workload, provider outage, and reconnect activity. | Pending: device count, workload, budgets, and duration TBD |
| NFR-CLOCK-001 | Compare countdown with a trusted clock before, during, and after network loss; test missing/failed time synchronization. Verify it is timestamp-derived and uncertainty is shown. | Pending: permitted error, sync age, and duration TBD |
| NFR-CLOCK-002 | Change the scheduled timestamp and induce clock correction. Verify the superseded countdown is not current and the new state is reflected. | Pending: maximum update delay and transient-error tolerance TBD |

## 6. Scope and deployment gate

The acceptance run must use one physical ESP32 (or an explicitly identified
simulated device for contract tests), a 0.96-inch OLED presentation, one
selected schedule provider, and locally or privately managed infrastructure.
Native mobile apps, public websites, user accounts, commercial-scale
high-availability, direct rocket/ground-station telemetry, and detailed
historical telemetry analytics are out of scope and must not be used as hidden
acceptance criteria.

Deployment passes only when the self-hosted stack can be started from its
documented configuration, the selected device can connect through the approved
transport, persistence survives a backend restart, and the failure/recovery
scenarios above produce observable operational evidence. Existing Compose
startup, `/health`, broker persistence, or reconnect settings alone do not
constitute this pass.

## 7. Test record

For each executed scenario record: criterion ID, build/configuration,
provider or simulator fixture, timestamps and clock source, observed payload or
screen/dashboard evidence, pass/fail result, and defect/reference. Record
planned tests separately from existing checks; do not convert a placeholder,
configuration setting, or proposed contract into a passing result.
