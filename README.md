# Rocket Tracker

Rocket Tracker is a prototype for following upcoming rocket launches on an
ESP32 device with an OLED display. A Go backend provides HTTP endpoints and
uses MQTT for status messages.

## Project components

- `backend/` — Go API, database, and MQTT services.
- `firmware/` — PlatformIO firmware for ESP32.
- `mosquitto/` — MQTT broker configuration.
- `docs/` — Project requirements, design, and architecture.

The project is under active development. Launch ingestion is not implemented
yet, and some API routes and MQTT messages are placeholders. Telemetry and
trajectory features are planned simulations, not live rocket data.

## Run with Docker Compose

You will need Docker and Docker Compose. Create a local `.env` file with the
MQTT settings `MQTT_BROKER`, `MQTT_USERNAME`, and `MQTT_PASSWORD`, then start
the services:

```sh
docker compose up --build
```

The API health check is available at [http://localhost:8080/health](http://localhost:8080/health).
The reverse proxy listens on port `80`.

## API

- `GET /health` — service health
- `GET /api/v1/launches/next` — next launch information
- `GET /api/v1/rocket-configurations` — rocket countdown configurations
- `POST /api/v1/devices/{device_id}/heartbeat` — device heartbeat

## Firmware

Install PlatformIO, copy `firmware/example/config.example.h` to
`firmware/secrets/config.h`, and set the Wi-Fi and MQTT values for your setup.
Build the firmware with:

```sh
pio run -d firmware
```
