# State machines (target design)

This document defines the target state model for the initial Rocket Tracker
prototype. It is a design specification, not a description of behavior
currently implemented in the repository. The launch schedule provider has not
been selected, so the states and transitions below are provider-neutral. They
are illustrative target transitions, not claims about any provider's actual
status vocabulary, ordering, or guarantees.

The design keeps two lifecycles separate:

1. the lifecycle of a launch and its schedule/status data; and
2. the communication lifecycle of each device.

A device connection state must not be used as a launch state, and a launch
state must not be inferred solely from whether a device is connected.

## 1. Common event and ordering rules

Every launch or device update should carry, where applicable:

- a stable `launch_id` or `device_id`;
- a normalized event/state value and its source/provider identity;
- a source timestamp (`occurred_at`) and an ingestion timestamp
  (`received_at`);
- a monotonic source sequence, revision, or equivalent version when the
  source supplies one; and
- an explicit indication of whether the value is current, stale, or unknown.

The server is the authority for normalized launch state. A device is a
consumer and must not promote a local observation into a confirmed launch
event. A message's arrival time is not its event time.

### Duplicate and out-of-order updates

For a given entity, first use the provider event identifier (when present) as
a **deduplication identity**, not as an ordering key. A repeated identity is
idempotent and produces no additional notification; distinct opaque
identifiers do not establish which event is newer. After identity checking,
apply an update only when its ordering key is comparable to the last accepted
key, using this order:

1. a monotonic sequence or revision from the same source and comparable
   ordering scope; or
2. `occurred_at` only under an explicitly approved policy that guarantees
   timestamps from that source/scope are comparable.

`received_at` is for diagnostics and must never establish event order. An
older or already-seen update is retained in operational diagnostics, but must
not roll back displayed state, countdown, or freshness. If sequence/revision
values are absent or not comparable, and no approved comparable-source
timestamp policy applies, preserve the last accepted state and mark the new
observation `unknown`/`unreconciled` rather than guessing. A terminal state
must not be reopened by a delayed non-terminal update.

These rules apply across reconnect replay as well as normal delivery. They
also apply to retained MQTT messages and to updates reloaded from persistence.

## 2. Launch lifecycle

The launch lifecycle describes the normalized state of one launch. The
following states are target states; the final set and names remain subject to
the selected provider and product decisions.

| State | Meaning and safe presentation |
| --- | --- |
| `UNKNOWN` | No trustworthy normalized state exists, or an update cannot be reconciled. Do not present a confirmed event or a reliable countdown. |
| `SCHEDULED` | A provider-supplied planned launch exists. The scheduled time is explicitly schedule information, not proof of an actual launch. |
| `HOLD` | A normalized hold/delay condition is known. Keep the schedule and status distinct; do not imply that launch has occurred. |
| `GO` | A normalized go/ready indication is known. This is not an actual launch timestamp. |
| `ABORTED` | The launch is cancelled/aborted according to an accepted authoritative update. Treat as terminal unless a later, explicitly versioned provider correction establishes a new launch record. |
| `LAUNCHED` | An accepted indication says the launch occurred. Display `launched_at` only when supplied or derived by an approved policy; never substitute message arrival time. |
| `COMPLETED` | The launch lifecycle is complete when an accepted terminal completion indication exists. This state is optional until the provider contract requires it. |

Target transition examples (not confirmed provider mappings):

```mermaid
stateDiagram-v2
    [*] --> UNKNOWN
    UNKNOWN --> SCHEDULED: accepted schedule
    SCHEDULED --> HOLD: accepted hold
    SCHEDULED --> GO: accepted go
    SCHEDULED --> ABORTED: accepted abort
    HOLD --> SCHEDULED: accepted revised schedule
    HOLD --> GO: accepted go
    HOLD --> ABORTED: accepted abort
    GO --> LAUNCHED: accepted launch event
    GO --> ABORTED: accepted abort
    LAUNCHED --> COMPLETED: accepted completion
    SCHEDULED --> UNKNOWN: state cannot be reconciled
    HOLD --> UNKNOWN: state cannot be reconciled
    GO --> UNKNOWN: state cannot be reconciled
```

`UNKNOWN` is a safe result for missing, contradictory, or too-old data; it is
not evidence that the launch is cancelled or has launched. A freshness timeout
may mark an otherwise known state as stale in the presentation and monitoring
model without inventing a new launch event. The API and device should expose
the stale/unknown condition alongside the last accepted state as appropriate,
never silently presenting old information as current.

### Schedule and timestamp corrections

Schedule changes are revisions to schedule data, not launch events. When an
accepted update changes `window_start`, replace the prior schedule, retain the
old value in the audit/history record, and recompute the countdown from the
selected countdown timestamp and the synchronized clock. A later-arriving
older schedule must not restore the superseded countdown.

The field and precedence used to select the countdown timestamp (including
whether `window_start` alone or another approved launch-time field may be
used) are **pending policy decisions**. Until that policy is approved, the
system must not imply that an arbitrary provider timestamp is the countdown
target.

If a source corrects an event timestamp, accept the correction only with a
newer revision/event identity and retain both the prior and corrected values
with their source and ingestion times. Do not infer an actual launch time from
the correction's receipt time. If the correction arrives without enough
ordering information, keep the last accepted value and surface the conflict
as unknown/unreconciled.

Provider-specific status mappings, precedence rules, terminal-state policy,
timestamp semantics, and correction authority remain **pending** until a
provider is chosen. No mapping from a provider's raw value to the illustrative
states above is confirmed here.

## 3. Device cycle and communication state

The device cycle is separate from launch state and MQTT transport state.
`COUNTDOWN` deliberately does not maintain an MQTT connection; this is normal,
not a device failure. HTTP heartbeats continue in every phase.

```mermaid
stateDiagram-v2
    [*] --> SYNCING: boot
    SYNCING --> COUNTDOWN: configuration and upcoming launch available
    SYNCING --> WAITING: no launch or usable schedule
    WAITING --> SYNCING: retry or schedule refresh
    COUNTDOWN --> ACTIVE: first configured event begins; connect MQTT
    ACTIVE --> SYNCING: final event; disconnect MQTT and request next launch
    COUNTDOWN --> SYNCING: schedule or configuration requires refresh
```

In `ACTIVE`, the device uses MQTT for live updates through launch and
reconnects/resubscribes if the transport fails. It resynchronizes the launch
snapshot and reconciles updates; connection or a retained message alone does
not prove currentness. Outside `ACTIVE`, recover HTTP connectivity and
heartbeat delivery without opening MQTT merely because it is disconnected.

Each phase may be degraded by an unavailable API, clock, event schedule, or
active MQTT transport. Show stale/unknown information and retry rather than
inventing event times or reporting confirmed events. If the device starts or
reconnects during an event sequence, it must resynchronize enough state to
determine the appropriate phase; the exact event confirmation and recovery
policy is pending. A missing or ambiguous final-event signal must not silently
advance the cycle.

Backend monitoring separately tracks the server receipt time of the latest
HTTP heartbeat and MQTT transport status. The current firmware sends heartbeats
every five minutes; the offline threshold remains TBD. An intentionally closed
MQTT session during `COUNTDOWN` does not imply that a device with a recent
heartbeat is offline.

## 4. Simulated telemetry and trajectory

Telemetry and trajectory are selected prototype simulations, not provider
facts, rocket measurements, or ground-station observations. Every generated,
distributed, retained, and displayed value must carry a machine-readable
simulation marker and a human-visible **SIMULATED** label. This label remains
required after reconnect, replay, stale display, and dashboard inspection.

Simulation updates have their own generation timestamp and sequence/revision.
They must be associated with a launch only when that association is known.
Duplicate and out-of-order simulation samples are handled by the common
ordering rules. Missing or stale samples produce `unknown`/`stale` simulated
data, never a fallback that looks like live telemetry. The simulation
generator's cadence, payload contract, and launch-phase gating remain target
design decisions to be specified before implementation.

## 5. Safe fallback and observability

Unknown, stale, rejected, duplicate, out-of-order, and timestamp-corrected
updates should be observable in backend/device diagnostics with entity,
source, revision/sequence, and reason where available. Diagnostics must not
expose credentials or other secrets.

The implementation and tests should cover duplicate delivery, delayed
delivery, reconnect replay, missing timestamps, clock correction, schedule
revision, and conflicting terminal updates. Freshness limits, retry/backoff
values, exact wire fields, and provider policy remain **TBD** until the
corresponding contracts are agreed.
