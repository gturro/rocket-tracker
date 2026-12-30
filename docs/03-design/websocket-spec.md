# WebSocket Transport Specification

## Purpose and boundary

This document describes the WebSocket transport boundary and its reverse-proxy
routing. It does **not** define a second, application-level WebSocket API.
The current device path carries MQTT packets over WebSockets; MQTT remains the
messaging protocol. A standalone WebSocket API would be a separate interface
requiring an explicit requirement, route, protocol, and authorization design.
Neither the inspected proxy configuration nor project scope establishes such
an API.

MQTT topics, payload meaning, delivery semantics, and application behavior
belong in the [MQTT specification](mqtt-spec.md), not in this transport
document. Where those semantics are not yet specified, this document does not
invent them.

This specification distinguishes observed **current** configuration and
firmware behavior from **target** requirements that still need implementation
or deployment validation.

## Current MQTT-over-WebSockets path

The configured device transport is MQTT over WebSockets, not a WebSocket JSON
or REST-like API:

1. The firmware configures ESP-MQTT with `MQTT_URI` and MQTT credentials. The
   example URI documented by the device specification is
   `ws://192.168.1.144:80/mqtt`; the actual local URI and credentials are
   configuration values and are not reproduced here.
2. Nginx listens on port 80. Its `/mqtt` location forwards to
   `mqtt:9001` using HTTP/1.1 and passes the WebSocket `Upgrade` and
   `Connection` headers. The proxy does not specify a replacement URI, so the
   `/mqtt` request path is forwarded to the upstream.
3. Mosquitto listens on port 9001 with `protocol websockets`. This is distinct
   from its raw MQTT listener on port 1883.
4. After the HTTP WebSocket upgrade is established, the client and broker
   exchange MQTT protocol packets through that WebSocket connection. MQTT
   `CONNECT` authentication is broker-side; it is not an independent
   application login endpoint at Nginx.

The current Nginx configuration also routes `/api/` to the backend over HTTP,
but does not configure a WebSocket upgrade for that route. It has no separate
WebSocket API route. The proxy and Mosquitto configuration establish the
intended route, not proof of a successful end-to-end device connection.

The current proxy listens on plain HTTP port 80, and the documented device
scheme is plain `ws://`. This is suitable only on a trusted, access-controlled
network: WebSocket traffic, including MQTT credentials and message contents,
is not protected in transit by TLS on this path. Do not expose this listener
to an untrusted network as-is.

## Handshake and routing requirements

### Current configuration

The intended handshake is an HTTP/1.1 WebSocket upgrade for the `/mqtt` path,
proxied to Mosquitto's WebSocket listener. Nginx forwards the upgrade headers
and uses long read and send timeouts for the upgraded connection. The client
then uses MQTT over the established WebSocket; MQTT topic subscriptions and
publish/subscribe behavior are not HTTP routes.

The two listeners must not be confused: `/mqtt` targets port 9001
(`protocol websockets`), while port 1883 is configured for raw MQTT and is not
the WebSocket upstream. The current `/api/` HTTP route is separate and does
not imply a WebSocket API.

### Target behavior

- Preserve a clearly defined MQTT-over-WebSockets endpoint if this transport
  remains the selected device transport. Keep the proxy upstream pointed at
  the broker's WebSocket listener, not its raw MQTT listener.
- Ensure that deployment routing accepts WebSocket upgrades only on the
  intended MQTT route and does not accidentally rewrite or divert MQTT paths.
- Validate the actual client URI, HTTP upgrade, MQTT connection, and
  subscription behavior together in an end-to-end test.
- If a standalone WebSocket API is later required, specify it separately,
  including its purpose, URL, message contract, lifecycle, authentication,
  authorization, and relationship to MQTT. Do not treat `/mqtt` as that API.

## Disconnect and reconnect

### Current firmware behavior

- ESP-MQTT is configured with automatic reconnect and a 15-second MQTT
  keepalive. The firmware also retries Wi-Fi connection and MQTT client
  initialization on five-second loop intervals; these are implementation
  intervals, not availability or recovery targets.
- On `MQTT_EVENT_DISCONNECTED`, firmware updates its local connection state.
  ESP-MQTT is responsible for reconnecting an already-started client.
- On each `MQTT_EVENT_CONNECTED`, firmware requests the configured
  `MQTT_SUBSCRIBE_TOPIC` subscription again at QoS 0.
- The OLED's MQTT indicator reports local connection state only. It does not
  establish that messages are fresh, that a subscription was granted, or that
  application data is current.
- A reconnect or resubscribe does not by itself guarantee delivery or replay
  of missed messages. The Mosquitto configuration enables persistence, but
  message/session replay behavior is not established by that setting or by the
  firmware subscription request alone.

### Target behavior

During the active launch event sequence, the client shall recover the
WebSocket/MQTT connection after transport loss without manual reconfiguration,
and restore the subscriptions required by the approved MQTT contract after
reconnect. During countdown it keeps MQTT intentionally disconnected.
Application-level duplicate handling,
replay, ordering, freshness, and state reconciliation are defined by the MQTT
specification and related application requirements, not by WebSocket itself.
Recovery/backoff limits and service-level targets remain to be agreed; the
current firmware intervals must not be presented as approved targets.

## Security and authorization

### Current configuration

- The Nginx listener is plain HTTP and has no TLS configuration in the
  inspected server block.
- Mosquitto 2.0.22 is configured with `allow_anonymous false` and the Dynamic
  Security plugin. The plugin state is generated locally; the API-management
  client configures default-deny access and least-privilege roles. The
  management identity is also able to connect through `/mqtt`, so its secret
  must remain restricted to the API.
- Enrolled devices can read all `launch/status/#` topics and cannot publish by
  default. Publisher and ingestion identities have separate roles. This is a
  shared read scope, not per-device topic isolation.
- The inspected firmware supplies MQTT username/password values through local
  configuration. This documents the mechanism only; it does not validate
  credential strength, provisioning, or authorization scope.

### Target for untrusted networks

Use `wss://` for client-to-proxy connections outside a trusted network. Nginx
must terminate TLS with a valid certificate for the hostname clients use.
Firmware must be provisioned with an appropriate trust anchor and validate the
certificate chain and hostname; certificate validation must not be disabled.
TLS protects the client-to-proxy hop. If traffic from Nginx to Mosquitto crosses
an untrusted network, that upstream hop also needs an approved protected
transport; TLS termination at Nginx alone does not encrypt it.

Authorize MQTT clients at the broker with distinct identities and
least-privilege topic access appropriate to their roles. Dynamic Security
updates are retried until confirmed; keep its JSON state and backups protected.
Define credential rotation and revocation without placing secrets in source
control, URLs, or routine logs. Network access to both proxy and broker
listeners should be restricted to intended clients and services. A future
standalone WebSocket API would need its own explicit authentication and
authorization design; MQTT broker credentials do not automatically define
authorization for another service.

## MQTT contract boundary and open validation

The current firmware maintains an MQTT connection; this is not the target
device cycle. The target opens MQTT over WebSockets at the first configured
launch event and closes it after the final event. HTTP heartbeats continue
independently, including while MQTT is intentionally disconnected.

This document does not set MQTT topic or payload schemas, QoS, retained-message
policy, ordering, or application message semantics. Refer to
[MQTT specification](mqtt-spec.md) for those decisions; any still-unapproved
items remain open rather than being inferred from the WebSocket transport.
In particular, the configured text subscription and the backend's
`launch/status` test publications do not by themselves establish a completed
launch-event protocol.

Before treating the target transport as validated, test the deployed client
and proxy with the selected WebSocket scheme, route, TLS trust configuration
where applicable, broker authentication and topic authorization, connection
loss/reconnect, and resubscription. Record results separately from the
configuration described here.