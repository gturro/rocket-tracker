# System Context

## Purpose and status

This document describes the intended boundary of the initial Rocket Tracker system and distinguishes that target from the implementation currently present in the repository. It records no provider selection or other unaccepted architectural decision.

## Target system boundary

Rocket Tracker is responsible for retrieving launch schedules from one external provider, managing and distributing launch information, and generating clearly labeled simulated telemetry and trajectory data. It does not collect rocket telemetry or control rockets.

```mermaid
flowchart LR
    operator[System operator]
    provider[External launch-schedule provider<br/>one provider; selection pending]
    time[Local time service<br/>runtime/system clock<br/>synchronization source TBD]
    subgraph rt[Rocket Tracker system boundary]
        backend[Backend services<br/>schedule ingestion, launch data,<br/>status and device communication]
        store[(Launch information<br/>and basic history)]
        simulation[Simulation generator<br/>telemetry and trajectory<br/>marked simulated]
        messaging[Messaging infrastructure<br/>MQTT is used by current prototype;<br/>target deployment decision pending]
        dashboard[Monitoring dashboard<br/>health, provider sync,<br/>device status and errors]
        device[ESP32 firmware and device<br/>OLED display]
    end

    provider -->|launch schedules and details| backend
    backend -->|provider sync and service status| dashboard
    backend <--> store
    backend -->|launch status| messaging
    simulation -->|simulated telemetry and trajectory| messaging
    messaging -->|realtime updates| device
    backend -->|rocket configuration and next launch over HTTP| device
    device -->|periodic HTTP heartbeat| backend
    time -.->|time reference; exact synchronization TBD| backend
    time -.->|time reference; exact synchronization TBD| device
    operator -->|monitor| dashboard
```

### Actors and system participants

| Actor or dependency | Relationship to Rocket Tracker |
| --- | --- |
| External launch-schedule provider | Supplies launch schedules and related information. The initial system is scoped to one provider; selection and access requirements remain pending. |
| Local time service | Provides the local runtime/device time reference used where needed for time-based behavior. The synchronization source and mechanism are not specified here. |
| ESP32 device | An in-boundary Rocket Tracker component. It retrieves configuration and the next launch, displays the countdown, sends periodic HTTP heartbeats, and connects to MQTT for the event sequence only. |
| System operator | Uses the monitoring dashboard to inspect backend health, provider synchronization, connected-device status, and operational errors. |
| Messaging infrastructure | An in-boundary capability for realtime launch-status and simulated-data updates where used. MQTT is present in the prototype; broker topology/deployment is not asserted as an accepted target decision here. |

### Responsibility boundary

**Inside Rocket Tracker:** launch-schedule ingestion and processing; storage and retrieval of launch information and basic history; backend APIs and realtime distribution; firmware and OLED presentation; operational monitoring; and generation of simulated telemetry and trajectory data. The prototype's simulated data must be identified as simulated wherever presented.

**Outside Rocket Tracker:** the source and accuracy of provider-supplied launch schedules, local network/internet connectivity, and the local time service. No external telemetry provider is part of the target: telemetry and trajectory are generated simulations, not observations from rockets or ground stations.

The dashboard is an operational monitoring interface, not a public launch-monitoring website or a replacement for the embedded-device interface. The initial deployment is intended for local or privately managed infrastructure.

## Target behavior versus implementation observed

The target above describes intended scope, not a claim that those capabilities are complete. In the repository implementation inspected for this document:

- The Go server exposes `/health`; the launch and device API handlers currently return `501 Not Implemented`.
- Ingestion stores provider status events in an outbox; the publisher delivers
  them over MQTT. The firmware does not interpret the event JSON.
- The ESP32 firmware connects to Wi-Fi and MQTT over WebSocket and displays received messages. It does not currently retrieve launch schedules over HTTP or implement the target launch/countdown and simulated telemetry/trajectory presentation.
- No monitoring dashboard or integration with an external launch-schedule provider is currently implemented.
- A launch/event database migration exists, but the inspected application paths do not yet implement the target ingestion and persistence flow.

These are implementation observations only; they do not change the target responsibilities or establish additional accepted decisions.