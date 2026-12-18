#pragma once

// Up to three Wi-Fi networks; leave unused entries as CHANGE_ME.
#define WIFI_NETWORKS { \
    { "CHANGE_ME", "CHANGE_ME" }, \
    { "CHANGE_ME", "CHANGE_ME" }, \
    { "CHANGE_ME", "CHANGE_ME" } \
}

const char* MQTT_URI = "wss://example.com/mqtt";

const char* MQTT_USER = "CHANGE_ME";
const char* MQTT_PASSWORD = "CHANGE_ME";

const char* MQTT_PUBLISH_TOPIC = "publish/topic";
const char* MQTT_SUBSCRIBE_TOPIC = "subscribe/topic";

// Provision a device-specific token and trusted CA certificates locally.
#define API_BASE_URL "https://example.ts.net"
#define API_DEVICE_TOKEN "CHANGE_ME"
#define API_DEVICE_ID "CHANGE_ME"
#define NTP_SERVER "pool.ntp.org"
#define CA_CERT ""

// Leave the URL empty to disable OTA. Increase the version for every release.
#define OTA_MANIFEST_URL ""
#define OTA_FIRMWARE_VERSION 1
// Set to 1 for the authenticated per-device OTA endpoints on this server.
#define OTA_AUTHENTICATED 0