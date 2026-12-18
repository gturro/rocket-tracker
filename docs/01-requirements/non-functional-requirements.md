# Non-Functional Requirements

## 1. Status and scope

This document defines target requirements for the initial Rocket Tracker
prototype described in [Project Scope](../00-overview/scope.md). These are
specifications, not claims about delivered or measured system performance.
Every numeric performance threshold not already fixed by project scope is
marked **TBD**; it must be agreed before it can be treated as an acceptance
target.

The initial system is a self-hosted prototype for one physical ESP32, with
future multi-device support kept possible. Launch schedules depend on one
external provider. Telemetry and trajectory are simulated, are not sourced
from a rocket or ground station, and must be clearly identified as simulated
wherever displayed or distributed.

## 2. Target requirements

### Reliability and recovery

| ID | Target requirement | Verification and target |
| --- | --- | --- |
| NFR-REL-001 | After a temporary Wi-Fi, backend, or messaging interruption, the device shall attempt to reconnect and resynchronize with the latest available launch information and status. MQTT reconnection is required only during the active event sequence; an intentional idle disconnect is not a failure. It shall distinguish unavailable and stale information from current information. | Interrupt and restore each dependency in idle and active phases; observe device and service state, recovery, and resynchronized data. Maximum recovery time and test duration: **TBD**. |
| NFR-REL-002 | If the launch-schedule provider or another required service is unavailable, the system shall expose the unavailable/degraded state and shall not present old data as current or imply that missing history has been recovered. | Make the dependency unavailable and inspect API, device, and monitoring outputs. Maximum time to indicate degradation and retained-data policy: **TBD**. |
| NFR-REL-003 | Repeated delivery or reconnection shall not cause the device to present an unavailable status as a confirmed launch event. | Replay duplicate, delayed, and out-of-order status messages and inspect the resulting state. Ordering/reconciliation policy and acceptance cases: **TBD**. |

### Freshness and simulated data

| ID | Target requirement | Verification and target |
| --- | --- | --- |
| NFR-FRESH-001 | Launch schedules, status updates, and simulated telemetry/trajectory shall be distinguishable by data type and have an observable source or generation time sufficient to determine their age. | Inspect API and message contracts and compare displayed age/state with test timestamps. Required timestamp fields and maximum acceptable age for each data type: **TBD**. |
| NFR-FRESH-002 | When data exceeds its agreed freshness limit, or its age cannot be established, the API, dashboard, and device shall indicate stale or unknown state rather than present it as current. | Inject old, missing-timestamp, and current samples; verify all applicable surfaces. Freshness limits and stale-state transition delay: **TBD**. |
| NFR-SIM-001 | Every displayed or distributed prototype telemetry and trajectory value shall be explicitly labeled as simulated; wording or presentation shall not imply live rocket or ground-station measurement. | Review payloads, device screens, dashboard, and any retained presentation; verify simulated data remains labeled after reconnect and replay. No numeric threshold. |

### Latency

| ID | Target requirement | Verification and target |
| --- | --- | --- |
| NFR-LAT-001 | The system shall measure and meet an agreed end-to-end delay for a launch status update from backend publication to device presentation. | Timestamp publication and receipt/display under a documented workload; report percentile distribution and dropped/late messages. Maximum p95/p99 delay, workload, and observation period: **TBD**. |
| NFR-LAT-002 | The HTTP launch-information response shall meet an agreed response-time target under the initial deployment workload. | Measure server-side request duration and client-observed duration for successful and error responses; report percentile distribution and workload. Maximum p95/p99 response time and workload: **TBD**. |

### Security

| ID | Target requirement | Verification and target |
| --- | --- | --- |
| NFR-SEC-001 | Credentials and other secrets shall not be committed to source control or exposed in normal application logs. | Review repository/configuration handling and logs; run the agreed secret-detection check. Tool, scope, and release gate: **TBD**. |
| NFR-SEC-002 | Connections crossing an untrusted network shall use TLS with peer-certificate verification. Unencrypted MQTT/WebSocket transport shall be limited to a trusted network. | Inspect deployment and device configuration; verify an untrusted-network connection rejects invalid or untrusted certificates and that plaintext is not enabled there. Trust boundary and certificate provisioning/rotation policy: **TBD**. |
| NFR-SEC-003 | Backend services and devices shall use authenticated, least-privilege access to messaging and other protected interfaces; unauthenticated or unauthorized access shall be rejected. | Attempt connections and operations with missing, invalid, and insufficient credentials; verify rejection and permitted operations. Device identity, authorization model, credential rotation, and exception handling: **TBD**. |
| NFR-SEC-004 | The self-hosted deployment shall expose only the network interfaces and services needed for the prototype. | Review deployment configuration and scan the deployed host from the defined network boundary. Required exposure list, scan method, and release criteria: **TBD**. |

### Resource use and capacity

| ID | Target requirement | Verification and target |
| --- | --- | --- |
| NFR-RES-001 | Firmware shall operate within the selected ESP32's available RAM and flash, including peak use while connected and processing the maximum supported message. | Record firmware size from the build output/map; measure free heap and minimum free heap during a documented worst-case run and message test. RAM/flash budgets, safety reserve, and test duration: **TBD**. |
| NFR-RES-002 | Backend and required self-hosted services shall operate within an agreed resource budget for the initial deployment and device count. | Measure peak and steady-state CPU, memory, and storage during a documented workload, including provider unavailability and reconnect activity. Workload, device count, budgets, and observation period: **TBD**. |

### Countdown and clock

| ID | Target requirement | Verification and target |
| --- | --- | --- |
| NFR-CLOCK-001 | The countdown shall be derived from the scheduled launch timestamp and a synchronized clock, not from counting received periodic messages. It shall identify when clock synchronization is unavailable or countdown accuracy cannot be assured. | Compare the displayed countdown with a trusted reference clock before, during, and after a network interruption; test missing/failed time synchronization. Permitted countdown error, synchronization age, and test duration: **TBD**. |
| NFR-CLOCK-002 | The device shall account for schedule changes and clock resynchronization without continuing to present a superseded countdown as current. | Change the scheduled timestamp and induce clock correction; verify the displayed countdown and its state. Maximum update delay and permitted transient error: **TBD**. |

## 3. Current behavior (repository snapshot)

The following describes behavior visible in the repository at the time this
document was reviewed. It is not a verified service-level baseline or evidence
that any target above is met.

- Firmware retries Wi-Fi connection attempts and MQTT client initialization on
  five-second intervals. The display has Wi-Fi and MQTT connection indicators.
- The firmware subscribes to its configured `MQTT_SUBSCRIBE_TOPIC` at QoS 0, accepts MQTT payloads up
  to 512 bytes, and queues up to four messages for display. A full queue drops
  the incoming message; oversized messages are rejected. These implementation
  limits are not approved capacity or reliability targets.
- The firmware currently displays received message text; the inspected code
  does not implement a scheduled-launch countdown, clock synchronization, or
  simulated telemetry/trajectory labeling.
- The publisher retries outbox events on MQTT failures. This is not evidence
  of production-like status-update latency or recovery.
- The device configuration supports an MQTT URI and credentials. Existing
  device documentation describes unencrypted `ws://` as suitable only on a
  trusted network and recommends TLS with a trusted CA for other networks.
  Secure deployment and certificate verification have not been established
  here as a measured, end-to-end property.
- No agreed performance, freshness, resource, or countdown-accuracy thresholds
  are currently recorded in this requirements document.

## 4. Open decisions

Before these requirements can be used as quantitative acceptance criteria,
agree and record:

- Recovery time, recovery test duration, degraded-state indication delay, and
  launch-data retention behavior.
- Heartbeat interval, retry behavior, receipt-based device offline threshold,
  and how the dashboard presents an intentionally disconnected MQTT session.
- Freshness limits and stale-state transition rules separately for provider
  schedules, launch status, and simulated telemetry/trajectory.
- End-to-end status and HTTP latency thresholds, percentiles, workload, and
  observation period.
- Device identity and authorization design, trusted-network boundary,
  certificate provisioning/rotation, secret scanning, and deployment exposure
  review criteria.
- ESP32 RAM/flash budgets and reserve; backend resource budgets, initial
  workload, and supported device count for capacity tests.
- Time source, maximum clock-sync age, countdown error tolerance, and behavior
  when the clock is unsynchronized or a schedule changes.
- The exact wording/presentation and persistence rules for the simulated-data
  label across messages, screens, dashboard views, and any retained records.
