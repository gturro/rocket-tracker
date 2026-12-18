# Functional Requirements

These are target requirements for the initial Rocket Tracker prototype, not claims about functionality implemented today. The prototype's telemetry and trajectory are simulated, must be clearly identified as simulated, and are not actual external flight data.

## Launch information

### FR-001 — Launch discovery

The backend shall periodically retrieve upcoming launches from configured external providers.

### FR-002 — Launch information

The backend shall expose launch information through an HTTP API.

### FR-003 — Device synchronization

An ESP32 shall be able to request the next upcoming launch.

### FR-004 — Realtime communication

The system shall distribute launch status changes to devices connected to MQTT during the launch event sequence.

### FR-005 — Countdown

The device shall calculate the countdown using the scheduled launch timestamp.

### FR-006 — Launch events

The device shall receive and display events such as HOLD, GO and ABORT.

### FR-007 — Simulated telemetry and trajectory

The backend shall distribute simulated telemetry and trajectory updates to the device during launch, and the device shall display both with a clear simulated-data label. The system shall not present this prototype data as actual external flight data.

### FR-008 — Launch schedule presentation

The system shall present a launch's scheduled time as schedule information, distinct from an actual launch time.

### FR-009 — Single schedule provider

The initial prototype shall retrieve launch schedule information from one selected external launch-schedule provider.

## Persistence and recovery

### FR-010 — Launch data persistence

The backend shall persist upcoming launch information, relevant launch status information, and basic historical launch records so they remain available after a backend restart.

### FR-011 — Provider synchronization failure

If a provider synchronization fails, the backend shall retain the most recently retrieved launch information and make the failed synchronization status visible on the monitoring dashboard.

### FR-012 — Device communication recovery

After a temporary communication interruption, the ESP32 shall resume synchronization with the backend when communication is restored without requiring manual reconfiguration. It shall reconnect to MQTT only if the launch event sequence is active. While current information is unavailable, the device shall not present the last received information as current.

## Monitoring and communication

### FR-013 — Monitoring dashboard

The system shall provide a monitoring dashboard that displays backend service health, external provider synchronization status, connected device status, and recent system errors.

### FR-014 — Device connection status

The system shall make device communication status available to the monitoring dashboard using periodic HTTP heartbeat observations, distinguishing heartbeat availability from the MQTT connection state.

### FR-015 — Operational information

The system shall retain and make available operational information needed to monitor and troubleshoot launch-data synchronization and device communication.

### FR-016 — Rocket configuration

The device shall retrieve rocket configuration through the HTTP API, including rocket type, countdown information, and an ordered sequence of launch events and their timings. It shall associate the configuration with the upcoming launch before using the event schedule.

### FR-017 — Launch event communication cycle

The device shall display the time until the upcoming launch without maintaining a permanent MQTT connection. When the first configured launch event begins, it shall connect to MQTT for live updates and remain connected during the event sequence as needed. After the final event, it shall disconnect MQTT, request the next upcoming launch, and repeat the cycle.

### FR-018 — Device heartbeat

The device shall periodically send a heartbeat to the HTTP API throughout the cycle, including when MQTT is intentionally disconnected. The backend shall record heartbeat receipt for device monitoring; the heartbeat interval and offline threshold remain to be agreed.
