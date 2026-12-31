# Data model

## Status and scope

This document defines the **target conceptual model** for the initial Rocket
Tracker prototype. It describes the information the system needs to preserve
and exchange, not a database schema, wire protocol, or provider-specific
mapping. “Required” means required for the concept to be useful; “optional”
means the value may be absent without making the record invalid. Exact field
types, serialization, validation limits, and topic names remain open design
decisions. SQLite is selected for initial application persistence.

The target model supports one selected external launch-schedule provider,
connected ESP32 devices, operational monitoring, and basic history. Telemetry
and trajectory are **simulated prototype data**, not actual flight or
ground-station data. They must remain explicitly labeled as simulated in
messages, displays, dashboards, and retained records.

The repository contains SQLite migrations, domain entities, repositories and
initial HTTP handlers. Ingestion and several policy decisions remain incomplete.
Entities in `backend/internal/domain/` represent application concepts
independently of SQL and HTTP; repository validation is implemented in
`backend/internal/repository/`.

## Conceptual entities

### Launch

A launch is the stable domain record for a planned rocket launch.

| Attribute | Meaning | Semantics |
| --- | --- | --- |
| `launch_id` | Rocket Tracker identity for the launch | Required; system-generated and immutable |
| `provider` | Source namespace that supplied the record | Required for provider-backed launches; opaque, not a selected provider |
| `provider_id` | Provider's identity for the launch | Required when provider-supplied; opaque and immutable within that provider |
| `rocket_type` | Rocket type ID used to retrieve the applicable rocket configuration | Required for new launches |
| `name` | Human-readable rocket/launch name | Required; may be revised |
| `mission_name` | Human-readable mission name | Required for launches persisted through the repository |
| `net` | Planned launch time | Required for new launches; distinct from window bounds and actual launch time |
| `status` | Latest known lifecycle state | One of `SCHEDULED`, `GO`, `HOLD`, `ABORT`, `SUCCEED` |
| `window_start`, `window_end` | Bounds of the latest known planned launch window | Optional independently; these are schedule times, not actual launch times |
| `created_at`, `updated_at` | System record creation and last modification times | Required system timestamps |

Provider plus provider ID is the natural external identity. A local
`launch_id` must not be reconstructed from a name or timestamp. Additional
provider fields may be retained only when their meaning is documented; the
model must not depend on an unapproved provider schema.

The next launch is the non-`SUCCEED`, non-`ABORT` launch with the earliest
known NET, including a past NET if its status is still non-terminal. Ties use
the local launch ID. Records without NET are not eligible; window start is not
substituted for NET.

### Device

A device represents an ESP32 installation and its OLED presentation endpoint.

| Attribute | Meaning | Semantics |
| --- | --- | --- |
| `device_id` | Stable Rocket Tracker identity | Required; immutable for the device's lifetime |
| `display_name` | Operator-friendly label | Optional |
| `connection_status` | Current communication state | Required when a status snapshot exists; distinguish connected, disconnected, unavailable, and stale |
| `last_seen_at` | Most recent observed communication time | Optional until first observation |
| `last_heartbeat_received_at` | Server receipt time of the latest valid HTTP heartbeat | Optional until the first heartbeat; distinct from MQTT connectivity |
| `created_at`, `updated_at` | System record timestamps | Required for a persisted device record |

Credentials, secrets, network addresses, and hardware-specific configuration
are operational concerns and are not part of this conceptual model.

### Pending remote device actions

A pending remote action is a one-row-per-device queue entry containing one or
more distinct supported actions: daytime `brightness` (0–255), `timezone` (IANA name and
POSIX rule), `timeFormat` (`12-hour` or `24-hour`), `dateFormat` (`DD/MM`,
`MM/DD`, or `YYYY-MM-DD`), `nightBrightness` (enabled flag, distinct local
`HH:MM` start/end times, and brightness 0–255), or `wifi` (SSID and password).
The SQLite row is durable state and is rehydrated into a
process-local in-memory cache at API startup. The heartbeat lookup checks only
that cache. The config endpoint consumes and returns one action at a time; the
cache entry and SQLite row remain until all actions have been consumed. Queuing
the same setting again replaces its pending value without dropping other settings.
Wi-Fi passwords are part of the persisted action payload, so
database files and backups must be access-controlled; this queue does not
encrypt payloads at rest.

New device registrations also create a durable initial configuration template.
It is a separate, repeatable read and is not a pending action. The template is
an assumption, not a report of current or successfully applied settings; it is
not updated when actions are queued. Existing devices are not backfilled.
Separately, a saved configuration combines the template (when available) and
the last queued value of each setting. Device lists return this partial or
complete snapshot as `assumed`, not confirmed device state. Wi-Fi passwords are
excluded, and the saved SSID is removed on device release.

### Rocket configuration and planned event sequence

A rocket configuration identifies a rocket type and supplies countdown
information and an ordered sequence of launch-event definitions, including
timings such as fuel loading and stage separation. The device associates the
configuration with the upcoming launch by rocket type. Configurations are not
bound to a launch ID. Event offsets, including fractions of a second, are
relative to the scheduled liftoff time, and are ordered chronologically.
A planned event is not evidence that it occurred; live updates remain separate
observations. Configuration version and final-event confirmation remain pending.
Until these are agreed, the device must not invent an event time or treat an
ambiguous or unavailable sequence as current.

### Provider synchronization

A synchronization record describes an attempt to obtain launch information from
the configured external source. It is not a launch and must not overwrite
valid launch data when an attempt fails.

| Attribute | Meaning | Semantics |
| --- | --- | --- |
| `sync_id` | Identity of the synchronization attempt or observation | Required |
| `source` | Opaque source identity | Required |
| `started_at`, `completed_at` | System times for the attempt | Required; completion may be absent while running |
| `status` | Success, failed, partial, or unavailable outcome | Required; vocabulary remains to be finalized |
| `received_at` | Time the usable response entered the system | Optional on failure |
| `error` | Safe operational explanation | Optional; must not contain credentials |
| `freshness` | Whether the resulting data is current, stale, or unknown | Required for an exposed synchronization snapshot |

The latest synchronization outcome and the age of the last successful result
should be available to monitoring and API consumers.

### Launch status snapshot

A status snapshot is the latest known state of a launch at a point in time. It
may be derived from provider information or an internal prototype event.

| Attribute | Meaning | Semantics |
| --- | --- | --- |
| `launch_id` | Related launch | Required |
| `status` | State represented by the snapshot | Required |
| `observed_at` | Time the state was considered true at its source or in the system | Required when known |
| `received_at` | Time Rocket Tracker received the state | Required for ingestion records |
| `source` | Provider, system, or simulation origin | Required; opaque |
| `freshness` | Current, stale, or unknown assessment | Required when presented as current state |
| `revision` or equivalent ordering value | Allows reconciliation of delayed or duplicate updates | Optional until an ordering policy is approved |

An actual launch time is distinct from a scheduled time and is optional unless
an authoritative source supplies it. Do not infer it from receipt time.

### Launch event

An event is an immutable, discrete occurrence associated with a launch, such as
`HOLD`, `GO`, or `ABORT`. Event values are conceptual labels, not a definition
of a transport payload.

| Attribute | Meaning | Semantics |
| --- | --- | --- |
| `event_id` | Rocket Tracker identity | Required and immutable |
| `launch_id` | Related launch | Required |
| `event_type` | Approved event category | Required |
| `occurred_at` | Time the event occurred or is asserted to have occurred | Required |
| `received_at` | Time the system received it | Required |
| `source` and source identity | Origin and deduplication context | Required when available; source identity optional only when none exists |
| `details` | Human-readable or structured supporting information | Optional |

Events should be immutable and deduplicated when a stable source identity is
available. They may update the launch's current status, but the current
snapshot and the historical event are separate concepts.

### Simulated telemetry sample

A simulated telemetry sample is a generated value used to exercise the
prototype display and realtime path. It is not a measurement.

| Attribute | Meaning | Semantics |
| --- | --- | --- |
| `sample_id` | Identity of this generated sample | Required |
| `launch_id` | Launch being simulated | Required |
| `simulation_id` | Identity of the simulation run/sequence | Required |
| `simulated` | Explicit marker that values are simulated | Required and must be true |
| `generated_at` | Simulation generation time | Required |
| `received_at` | System receipt time | Required when persisted or distributed |
| `values` | Named telemetry values and units | Optional as a group; each included value needs documented meaning and unit |
| `freshness` | Age/currentness of the sample | Required when displayed |

No field in this entity may imply rocket or ground-station provenance.
Detailed telemetry history is out of scope initially; samples may be transient
or retained only according to a later retention decision.

### Simulated trajectory sample

A simulated trajectory sample describes generated position or path progression
for a launch. It has the same identity, timing, source, freshness, and
`simulated = true` requirements as a telemetry sample. Its optional values
represent trajectory points or progression in a documented coordinate/reference
system when that system is later approved. This document intentionally does not
choose a coordinate schema or flight protocol.

### Operational record

An operational record captures service health, synchronization outcomes, device
connectivity changes, and recent errors needed by the dashboard and
troubleshooting. It requires a record identity, category, severity/status,
`occurred_at`, and `recorded_at`; contextual details are optional. It must not
contain secrets. Detailed log format and retention are implementation choices.

## Common identity and timestamp rules

- Every persisted entity has a stable local identity. External identities are
  retained separately and are never used as the sole local key.
- Identity values are opaque; consumers must not infer meaning from their
  representation.
- `occurred_at`/`observed_at`/`generated_at` describe source or domain time.
  `received_at` and `recorded_at` describe system processing time. They are
  not interchangeable.
- `created_at` and `updated_at` describe lifecycle changes to a stored record.
- Timestamps must include enough timezone/offset context for comparison.
  Unknown source time remains unknown; receipt time must not be substituted
  silently.
- A schedule timestamp is a plan. It must be labeled separately from an actual
  launch timestamp.

## Source and freshness

Each externally or internally produced value should carry an opaque source and
the applicable source/generated and receipt times. Freshness is assessed per
data class (schedule, status, simulated telemetry, trajectory, or device
connectivity), not by one universal threshold. A value is **current** only when
its source is available and its age is within the agreed threshold; otherwise
it is **stale** or **unknown**. Last-known values may be retained for context,
but APIs, devices, and dashboards must not present them as current.

## Relationships

- A **Launch** has zero or more status snapshots and events.
- A **Launch** identifies a rocket type and is associated with its applicable
  rocket configuration and planned event sequence.
- A **Launch** may have zero or more simulated telemetry and trajectory samples.
- A **Provider synchronization** can produce or refresh many launches and
  records the source/freshness context for that update.
- A **Device** receives launch snapshots, status events, and simulated samples;
  device connectivity observations belong to that device.
- **Operational records** may reference a launch, device, synchronization, or
  service, but such references are optional.

## Persistence and history

The target persistence behavior is:

1. Persist the latest usable launch and status state so it survives a backend
   restart.
2. Retain basic launch history, including prior relevant events/status changes
   and outcome information when available.
3. Retain synchronization outcomes and enough operational information to explain
   stale or unavailable data and device communication failures.
4. Preserve source, freshness, and simulation markers with any retained value.
5. Treat events and observations as append-only history where practical; derive
   current snapshots from the latest valid state rather than deleting history.
6. Do not require detailed historical telemetry or trajectory analytics for the
   initial prototype. Retention, archival, deletion, backup, and replay policies
   remain to be decided.

SQLite stores provider launch IDs directly as text, rocket mappings, current
launch status, event outcomes and the latest provider sync result. Ingestion
applies complete schedule snapshots and status transitions transactionally.
Provider vehicle names are resolved through provider-scoped rocket aliases to
canonical rocket records, which supply the rocket type for each launch. Each
ingested launch also retains the provider's vehicle name for display. Existing
launches without a retained name show the family name until their next
successful provider sync; a past variant cannot be recovered from the family.
The seed has one rocket record per broad family and type, including combinations
without aliases. Provider aliases preserve their existing type assignments;
variants with different types resolve to different records, even within the
same family. Family names and rocket IDs are not variant identifiers. The seed
is intended for a fresh database; the earlier consolidation migration does
not convert existing databases to these broader families. Ariane 62/64, H-IIA, and
Chang Zheng 3B/3C use the boosted template; Pegasus uses the air-launched
template. Sources: [ArianeGroup](https://www.ariane.group/transport-spatial/ariane-6/),
[JAXA](https://global.jaxa.jp/projects/rockets/h2a/),
[Long March 3B](https://en.wikipedia.org/wiki/Long_March_3B),
[Long March 3C](https://en.wikipedia.org/wiki/Long_March_3C), and
[Northrop Grumman](https://www.northropgrumman.com/what-we-do/space/launch-vehicles/pegasus).
Other classifications, including unaliased alternatives, are retained pending
review. Sharing a type alone does not make unrelated rockets the same family.
They are not a verified architecture classification: for example, the
[solid-fuel Long March 11](https://en.wikipedia.org/wiki/Long_March_11) currently
resolves to RT-001, the liquid template. Templates are illustrative. To find
families with multiple types:

```sql
SELECT name, group_concat(DISTINCT rocket_type) AS types
FROM rockets GROUP BY name HAVING count(DISTINCT rocket_type) > 1;
```

Unmatched names are retained per provider in `unmatched_vehicles`, with first
and last observation times. To find names still needing a mapping, query those
without a matching `(provider_id, alias)` in `rocket_aliases`; records remain
after a mapping is added as an observation history. Skipped launches are
retried when they next appear in a provider snapshot.
The most recently applied snapshot or event determines current status; no
source-time ordering or freshness policy is implemented. An event's source
timestamp is retained with its outcome. Repeated statuses are suppressed
against persisted launch state and outcome history, including after restart.

The seed includes a demonstration launch and generic rocket events and
trajectories. These are simulated prototype plans, not authoritative or
launch-specific flight timelines. Databases using the consolidated baseline
are upgraded on open; databases using the earlier migration set are not.

## Current implementation versus target

**Current repository evidence:** The API and ingestion share SQLite. Ingestion
fetches schedules and consumes status events, but live-provider access remains
dependent on credentials and external availability. Provider stream status
events are stored atomically with outbox entries for MQTT publication.
No live telemetry simulator or monitoring dashboard is implemented.

**Conceptual target:** the entities and rules above are proposals for the
design and requirements. They must not be read as claims that the current
backend stores or distributes every field. Provider selection, exact message/API
schema, event ordering, freshness thresholds,
simulation algorithm, and retention are intentionally unapproved.
