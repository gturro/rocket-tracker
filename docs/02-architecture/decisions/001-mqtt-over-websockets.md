# ADR-001: MQTT over WebSockets for device messaging

## Status

Proposed continuation of the current implementation; not yet formally ratified.

## Context

The prototype needs to distribute launch status and simulated telemetry and
trajectory updates to connected devices. The repository currently configures
Mosquitto listeners for MQTT and WebSockets, routes `/mqtt` through the Nginx
proxy to the WebSocket listener, and includes a firmware example using a
WebSocket MQTT URI. The backend MQTT client uses the MQTT library directly.

## Decision

Continue with MQTT as the publish/subscribe protocol and MQTT over WebSockets
as the device-facing transport, subject to validation in an end-to-end device
test. This records the current direction, not a claim that the complete
WebSocket path is already verified in deployment.

The selected target device cycle opens this connection at the first configured
launch event and closes it after the final event; it is not permanent.
Independent periodic device heartbeats use HTTP.

## Alternatives

- MQTT over TCP directly to the broker: keeps MQTT transport simple but may
  require a separate network path and port through deployment firewalls.
- WebSocket-only application messaging: avoids an MQTT broker but would need
  application-level pub/sub and delivery behavior.
- HTTP polling or Server-Sent Events: simpler request or one-way streaming
  models, but less suitable for bidirectional publish/subscribe messaging.

## Consequences

- Reuses the configured MQTT broker, topics, and publish/subscribe model.
- Requires a reachable broker and a proxy/network path that supports WebSocket
  upgrades.
- Devices and services must handle reconnects and define topic, QoS, and
  message-retention behavior.
- The repository configuration demonstrates the intended path, but production
  transport security and end-to-end device connectivity still need validation.
