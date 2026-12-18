# Glossary

This glossary defines terms used across the Rocket Tracker prototype. Unless
explicitly stated otherwise, a term describes a domain concept rather than a
required implementation.

## Domain terms

| Term | Definition |
| --- | --- |
| **Launch** | A planned rocket launch represented by its schedule, identity, status and available details. |
| **Launch provider** | An external source that supplies launch schedules or launch-related information. |
| **Launch schedule** | The latest known planned timing and details for a launch. A schedule may change or become unavailable. |
| **Launch status** | The current lifecycle condition reported for a launch, such as scheduled, on hold, go, aborted or launched. The final status set is defined by the status specification. |
| **Launch event** | A discrete status or information change associated with a launch, such as `HOLD`, `GO` or `ABORT`. |
| **Rocket configuration** | Rocket-type information and the associated countdown and ordered launch-event timing definitions used to plan a launch sequence. How event timing is represented remains to be decided. |
| **First / final launch event** | The boundaries of the configured event sequence. The first opens the MQTT update phase; the final ends that phase and starts the next-launch cycle. These events are not necessarily liftoff. |
| **Device heartbeat** | A periodic HTTP request reporting that a device can contact the API. It is independent of MQTT connection state and does not by itself prove launch data is current. |
| **Telemetry** | Measurements or flight values associated with a launch. In this prototype, telemetry is **simulated** and must not be presented as real flight data. |
| **Trajectory** | The path or position progression associated with a launch. In this prototype, trajectory data is **simulated** and must be clearly labeled as such. |
| **Device** | A connected ESP32 and its OLED display. |
| **Dashboard** | The administrative interface used to observe service health, provider synchronization and device connectivity. |

## Freshness and data quality

| Term | Definition |
| --- | --- |
| **Freshness** | An indication of how recently a value was produced or confirmed by its source. |
| **Fresh data** | Data received within the applicable, context-dependent freshness expectation. The prototype does not assume one universal threshold. |
| **Stale data** | Data whose age exceeds the applicable freshness expectation, or whose source can no longer be confirmed as current. Stale data may be retained for context but must not appear current. |
| **Last known value** | The most recent usable value retained after a newer value is unavailable. It is not proof that the underlying source is still current. |
| **Source time** | The time associated with producing or updating a value at its source. |
| **Received time** | The time the Rocket Tracker system received a value. The two times may differ because of transport or processing delay. |
| **Availability** | Whether a value or external source can currently be reached and used. Availability does not guarantee accuracy or freshness. |

## Time terms

| Term | Definition |
| --- | --- |
| **Timestamp** | A date and time attached to an event or value, including enough context to compare it consistently across components. |
| **Scheduled launch time** | The latest known planned time at which a launch is expected to occur. It may be revised by the provider. |
| **Countdown** | The locally calculated duration until the scheduled launch time. It is based on synchronized time and should indicate uncertainty when that basis is unavailable or stale. |
| **Event time** | The time at which an event is considered to have occurred, distinct from when it was received. |
| **Clock synchronization** | Establishing a device clock close enough to a shared time reference for countdowns and event timestamps. |
| **Clock drift** | The gradual difference that develops between a device clock and the shared time reference. |
| **Latency** | The elapsed time between a value or event being produced and being received or displayed. |

## Communication terms

| Term | Definition |
| --- | --- |
| **HTTP API** | A request/response interface through which a device or other client retrieves launch information. |
| **Realtime message** | An asynchronously delivered update intended to reduce the delay between a change and its presentation to connected devices. |
| **MQTT** | A publish/subscribe messaging protocol that may be used for realtime distribution. Topic, delivery and retention details belong in the messaging specification. |
| **Connection** | The active communication path between a client and a backend or messaging service. |
| **Reconnection** | The process of restoring a connection after interruption without assuming that missed messages were received. |
| **Synchronization** | Bringing a device's launch information and status into agreement with the latest usable backend state. |
| **Message ordering** | The relationship between the order messages are produced, sent and received; these orders may differ. |
| **Duplicate message** | A message delivered more than once. Consumers should avoid applying the same event repeatedly. |