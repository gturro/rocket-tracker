# Device MQTT connection

The ESP32 connects to the reverse proxy using MQTT over WebSockets. Set
`MQTT_URI` in [main.cpp](../../firmware/src/main.cpp) to the proxy's address and WebSocket
path, for example `ws://192.168.1.144:80/mqtt`. The proxy must forward that
path to Mosquitto's WebSocket listener, not its raw MQTT listener.

The device subscribes to `launch/status` after every MQTT connection and
displays received messages. It reconnects automatically and accepts messages
up to 512 bytes; larger messages and messages dropped when the display queue
is full are reported over serial.

The `ws://` connection is unencrypted and should only be used on a trusted
network. For other networks, configure TLS on the proxy and configure ESP-MQTT
with a `wss://` URI and a trusted CA certificate to verify the proxy.