
#include <WiFi.h>
#include <mqtt_client.h>
#include <esp_idf_version.h>
#include <Wire.h>
#include <Adafruit_GFX.h>
#include <Adafruit_SSD1306.h>
#include "config.h"

// =====================================================
// CONFIGURATION
// =====================================================

// OLED
#define SCREEN_WIDTH 128
#define SCREEN_HEIGHT 64
#define OLED_RESET -1
#define OLED_ADDRESS 0x3C

// ESP32 default I2C pins
#define OLED_SDA 21
#define OLED_SCL 22

Adafruit_SSD1306 display(
  SCREEN_WIDTH,
  SCREEN_HEIGHT,
  &Wire,
  OLED_RESET
);

// MQTT events run on a separate task; display updates are handled in loop().
const size_t MQTT_MAX_MESSAGE_SIZE = 512;
struct MqttMessage {
  char data[MQTT_MAX_MESSAGE_SIZE + 1];
  size_t length;
};

esp_mqtt_client_handle_t mqttClient = nullptr;
QueueHandle_t mqttMessages = nullptr;
portMUX_TYPE mqttStateLock = portMUX_INITIALIZER_UNLOCKED;
bool mqttConnected = false;

// =====================================================
// DISPLAY CONFIGURATION
// =====================================================

#define STATUS_BAR_HEIGHT 16

#define CHAR_WIDTH 6
#define LINE_HEIGHT 8

#define MAX_CHARS_PER_LINE 21
#define MAX_DISPLAY_LINES 6
#define MESSAGE_BUFFER_SIZE 32

char messageLines[MESSAGE_BUFFER_SIZE][MAX_CHARS_PER_LINE + 1];

int messageLineCount = 0;

bool displayNeedsUpdate = true;

// =====================================================
// CONNECTION TIMERS
// =====================================================

unsigned long lastWiFiAttempt = 0;
unsigned long lastMQTTAttempt = 0;

const unsigned long WIFI_RETRY_INTERVAL = 5000;
const unsigned long MQTT_RETRY_INTERVAL = 5000;

// =====================================================
// FUNCTION DECLARATIONS
// =====================================================

void setupDisplay();
void drawDisplay();
void drawStatusBar();
void drawMessages();

void addMessage(const String& message);
void addMessageLine(const String& line);

void connectWiFi();
void connectMQTT();
void maintainConnections();

void mqttEventHandler(void* handlerArgs, esp_event_base_t base,
                      int32_t eventId, void* eventData);
bool isMqttConnected();

// =====================================================
// OLED INITIALIZATION
// =====================================================

void setupDisplay() {

  Wire.begin(OLED_SDA, OLED_SCL);

  if (!display.begin(
        SSD1306_SWITCHCAPVCC,
        OLED_ADDRESS)) {

    Serial.println("OLED initialization failed!");

    while (true) {
      delay(1000);
    }
  }

  display.clearDisplay();
  display.setTextSize(1);
  display.setTextColor(SSD1306_WHITE);
  display.setTextWrap(false);

  display.setCursor(0, 0);
  display.println("ESP32 MQTT");
  display.println("Initializing...");

  display.display();

  delay(1000);

  drawDisplay();
}

// =====================================================
// OLED STATUS BAR
// First 16 pixels
// =====================================================

void drawStatusBar() {

  // Clear status bar
  display.fillRect(
    0, 0,
    SCREEN_WIDTH,
    STATUS_BAR_HEIGHT,
    SSD1306_BLACK
  );

  display.setTextSize(1);
  display.setTextColor(SSD1306_WHITE);

  // MQTT indicator
  display.setCursor(2, 4);

  if (isMqttConnected()) {
    display.print("MQTT:OK");
  } else {
    display.print("MQTT:--");
  }

  // WiFi indicator
  display.setCursor(80, 4);

  if (WiFi.status() == WL_CONNECTED) {
    display.print("WiFi:OK");
  } else {
    display.print("WiFi:--");
  }

  // Separator
  display.drawLine(
    0, STATUS_BAR_HEIGHT - 1,
    SCREEN_WIDTH - 1,
    STATUS_BAR_HEIGHT - 1,
    SSD1306_WHITE
  );
}

// =====================================================
// OLED MESSAGE AREA
// Remaining 48 pixels
// =====================================================

void drawMessages() {

  // Clear message area
  display.fillRect(
    0,
    STATUS_BAR_HEIGHT,
    SCREEN_WIDTH,
    SCREEN_HEIGHT - STATUS_BAR_HEIGHT,
    SSD1306_BLACK
  );

  display.setTextSize(1);
  display.setTextColor(SSD1306_WHITE);

  // Show the latest 6 lines
  int firstLine = 0;

  if (messageLineCount > MAX_DISPLAY_LINES) {
    firstLine = messageLineCount - MAX_DISPLAY_LINES;
  }

  int visibleLines = messageLineCount - firstLine;

  for (int i = 0; i < visibleLines; i++) {

    int lineIndex = firstLine + i;

    int y = STATUS_BAR_HEIGHT + (i * LINE_HEIGHT);

    display.setCursor(0, y);

    display.print(messageLines[lineIndex]);
  }
}

// =====================================================
// OLED FULL REFRESH
// =====================================================

void drawDisplay() {

  display.clearDisplay();

  drawStatusBar();
  drawMessages();

  display.display();

  displayNeedsUpdate = false;
}

// =====================================================
// MESSAGE BUFFER
// =====================================================

void addMessageLine(const String& line) {

  // Remove oldest line if buffer is full
  if (messageLineCount >= MESSAGE_BUFFER_SIZE) {

    for (int i = 1; i < MESSAGE_BUFFER_SIZE; i++) {
      strcpy(messageLines[i - 1], messageLines[i]);
    }

    messageLineCount--;
  }

  line.toCharArray(
    messageLines[messageLineCount],
    MAX_CHARS_PER_LINE + 1
  );

  messageLineCount++;

  displayNeedsUpdate = true;
}

// =====================================================
// MESSAGE WRAPPING
// =====================================================

void addMessage(const String& message) {

  if (message.length() == 0) {
    addMessageLine("");
    return;
  }

  int start = 0;

  while (start < message.length()) {

    String line = message.substring(
      start,
      start + MAX_CHARS_PER_LINE
    );

    // Prefer breaking at a space
    if (start + MAX_CHARS_PER_LINE < message.length()) {

      int lastSpace = line.lastIndexOf(' ');

      if (lastSpace > 0) {
        line = line.substring(0, lastSpace);
      }
    }

    addMessageLine(line);

    start += line.length();

    // Skip spaces between wrapped lines
    while (
      start < message.length() &&
      message.charAt(start) == ' '
    ) {
      start++;
    }
  }
}

// =====================================================
// MQTT EVENT HANDLER
// =====================================================

bool isMqttConnected() {
  portENTER_CRITICAL(&mqttStateLock);
  bool connected = mqttConnected;
  portEXIT_CRITICAL(&mqttStateLock);
  return connected;
}

void mqttEventHandler(void* handlerArgs, esp_event_base_t base,
                      int32_t eventId, void* eventData) {
  (void)handlerArgs;
  (void)base;
  auto* event = static_cast<esp_mqtt_event_handle_t>(eventData);
  static MqttMessage incoming;
  static size_t received = 0;
  static bool accepting = false;

  switch (eventId) {
    case MQTT_EVENT_CONNECTED:
      portENTER_CRITICAL(&mqttStateLock);
      mqttConnected = true;
      portEXIT_CRITICAL(&mqttStateLock);
      Serial.println("MQTT connected!");
      if (esp_mqtt_client_subscribe(event->client, MQTT_SUBSCRIBE_TOPIC, 0) < 0) {
        Serial.println("MQTT subscription request failed");
      }
      break;

    case MQTT_EVENT_DISCONNECTED:
      portENTER_CRITICAL(&mqttStateLock);
      mqttConnected = false;
      portEXIT_CRITICAL(&mqttStateLock);
      accepting = false;
      Serial.println("MQTT disconnected; reconnecting");
      break;

    case MQTT_EVENT_ERROR:
      if (event->error_handle) {
        Serial.printf("MQTT error: type=%d, broker=%d, transport=%d, socket=%d\n",
                      event->error_handle->error_type,
                      event->error_handle->connect_return_code,
                      event->error_handle->esp_tls_last_esp_err,
                      event->error_handle->esp_transport_sock_errno);
      } else {
        Serial.println("MQTT error");
      }
      break;

    case MQTT_EVENT_DATA:
      if (event->current_data_offset == 0) {
        received = 0;
        accepting = event->total_data_len >= 0 &&
                    static_cast<size_t>(event->total_data_len) <= MQTT_MAX_MESSAGE_SIZE;
        if (!accepting) {
          Serial.printf("MQTT message too large: %d bytes\n", event->total_data_len);
        } else {
          incoming.length = static_cast<size_t>(event->total_data_len);
          Serial.printf("Message received [%.*s]\n", event->topic_len, event->topic);
        }
      }
      if (!accepting) {
        break;
      }
      if (event->current_data_offset < 0 || event->data_len < 0 ||
          static_cast<size_t>(event->current_data_offset) != received ||
          static_cast<size_t>(event->data_len) > incoming.length - received) {
        Serial.println("Invalid MQTT message fragment");
        accepting = false;
        break;
      }
      if (event->data_len > 0) {
        memcpy(incoming.data + received, event->data, event->data_len);
      }
      received += event->data_len;
      if (received == incoming.length) {
        incoming.data[received] = '\0';
        if (xQueueSend(mqttMessages, &incoming, 0) != pdTRUE) {
          Serial.println("MQTT message queue full; message dropped");
        }
        accepting = false;
      }
      break;

    default:
      break;
  }
}

// =====================================================
// WIFI CONNECTION
// =====================================================

void connectWiFi() {

  if (WiFi.status() == WL_CONNECTED) {
    return;
  }

  Serial.println("Connecting to WiFi...");

  WiFi.mode(WIFI_STA);
  WiFi.begin(WIFI_SSID, WIFI_PASSWORD);

  lastWiFiAttempt = millis();
}

// =====================================================
// MQTT CONNECTION
// =====================================================

void connectMQTT() {

  if (WiFi.status() != WL_CONNECTED) {
    return;
  }

  if (mqttClient != nullptr) {
    return;
  }

  Serial.println("Starting MQTT over WebSocket...");

  String clientId = "ESP32-";

  clientId += String(
    (uint32_t)ESP.getEfuseMac(),
    HEX
  );

  esp_mqtt_client_config_t config = {};
#if ESP_IDF_VERSION_MAJOR >= 5
  config.broker.address.uri = MQTT_URI;
  config.credentials.client_id = clientId.c_str();
  config.credentials.username = MQTT_USER;
  config.credentials.authentication.password = MQTT_PASSWORD;
  config.session.keepalive = 15;
  config.network.reconnect_timeout_ms = MQTT_RETRY_INTERVAL;
  config.buffer.size = 512;
#else
  config.uri = MQTT_URI;
  config.client_id = clientId.c_str();
  config.username = MQTT_USER;
  config.password = MQTT_PASSWORD;
  config.keepalive = 15;
  config.reconnect_timeout_ms = MQTT_RETRY_INTERVAL;
  config.buffer_size = 512;
#endif

  mqttClient = esp_mqtt_client_init(&config);
  if (mqttClient == nullptr) {
    Serial.println("MQTT initialization failed");
  } else {
    esp_err_t error = esp_mqtt_client_register_event(
      mqttClient, MQTT_EVENT_ANY, mqttEventHandler, nullptr);
    if (error == ESP_OK) {
      error = esp_mqtt_client_start(mqttClient);
    }
    if (error != ESP_OK) {
      Serial.printf("MQTT startup failed: %s\n", esp_err_to_name(error));
      esp_mqtt_client_destroy(mqttClient);
      mqttClient = nullptr;
    }
  }

  lastMQTTAttempt = millis();
}

// =====================================================
// CONNECTION MANAGEMENT
// =====================================================

void maintainConnections() {

  unsigned long now = millis();

  // WiFi management
  if (WiFi.status() != WL_CONNECTED) {

    if (now - lastWiFiAttempt >= WIFI_RETRY_INTERVAL) {
      connectWiFi();
    }
  }

  // MQTT management
  else if (mqttClient == nullptr) {

    if (now - lastMQTTAttempt >= MQTT_RETRY_INTERVAL) {
      connectMQTT();
    }
  }
}

// =====================================================
// SETUP
// =====================================================

void setup() {

  Serial.begin(115200);

  setupDisplay();

  mqttMessages = xQueueCreate(4, sizeof(MqttMessage));
  if (mqttMessages == nullptr) {
    Serial.println("MQTT message queue allocation failed");
    while (true) {
      delay(1000);
    }
  }

  WiFi.mode(WIFI_STA);
  WiFi.begin(WIFI_SSID, WIFI_PASSWORD);

  lastWiFiAttempt = millis();

  Serial.println("ESP32 MQTT display initialized");
}

// =====================================================
// MAIN LOOP
// =====================================================

void loop() {

  maintainConnections();

  static bool previousMqttConnected = false;
  static bool previousWiFiConnected = false;
  bool currentMqttConnected = isMqttConnected();
  bool currentWiFiConnected = WiFi.status() == WL_CONNECTED;
  if (currentMqttConnected != previousMqttConnected) {
    previousMqttConnected = currentMqttConnected;
    displayNeedsUpdate = true;
    if (currentMqttConnected) {
      addMessage("MQTT connected");
    }
  }
  if (currentWiFiConnected != previousWiFiConnected) {
    previousWiFiConnected = currentWiFiConnected;
    displayNeedsUpdate = true;
  }

  MqttMessage incoming;
  while (xQueueReceive(mqttMessages, &incoming, 0) == pdTRUE) {
    String message;
    if (!message.reserve(incoming.length + 1)) {
      Serial.println("MQTT message allocation failed");
      continue;
    }
    for (size_t i = 0; i < incoming.length; i++) {
      message += incoming.data[i];
    }
    Serial.println(message);
    addMessage(message);
  }

  // Refresh OLED only when necessary
  if (displayNeedsUpdate) {
    drawDisplay();
  }
}
