# Funcitonal requirements

### FR-001 — Launch discovery

The backend shall periodically retrieve upcoming launches from configured external providers.

### FR-002 — Launch information

The backend shall expose launch information through an HTTP API.

### FR-003 — Device synchronization

An ESP32 shall be able to request the next upcoming launch.

### FR-004 — Realtime communication

The system shall distribute launch status changes to connected devices.

### FR-005 — Countdown

The device shall calculate the countdown using the scheduled launch timestamp.
 
### FR-006 — Launch events

The device shall receive and display events such as HOLD, GO and ABORT.

### FR-006 — Display trajectory

The device shall display a simulated trajectory with a fixed calculated telemetry.