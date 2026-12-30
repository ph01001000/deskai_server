#include <Arduino.h>
#include <WiFi.h>
#include <WebServer.h>
#include <ESPmDNS.h>
#include "secrets.h"

const char* MDNS_HOST = "smarthome";

const int PIN_LIGHT = 3;  // Relay IN1 -> K1 (Red LED)
const int PIN_FAN   = 4;  // Relay IN2 -> K2 (ADDA 5V Fan)
const int PIN_SERVO = 5;  // SG90 Micro Servo

// HW-383 relay board is Active-LOW (LOW = ON, HIGH = OFF)
const int RELAY_ON  = LOW;
const int RELAY_OFF = HIGH;

const int SERVO_FREQ      = 50;
const int SERVO_RES       = 12;
const int SERVO_CH        = 0;
const int DOOR_CLOSED_DEG = 0;
const int DOOR_OPEN_DEG   = 90;

bool lightOn    = false;
bool fanOn      = false;
bool doorOpen   = false;
int  servoAngle = DOOR_CLOSED_DEG;

bool servoActive = false;
unsigned long servoMoveStart = 0;

WebServer server(80);

void writeServoDuty(uint32_t duty) {
#if defined(ESP_ARDUINO_VERSION_MAJOR) && ESP_ARDUINO_VERSION_MAJOR >= 3
  ledcWrite(PIN_SERVO, duty);
#else
  ledcWrite(SERVO_CH, duty);
#endif
}

void setServoAngle(int angle) {
  angle = constrain(angle, 0, 180);
  servoAngle = angle;
  doorOpen = (angle >= 45);

  uint32_t pulseUs = map(angle, 0, 180, 500, 2400);
  uint32_t duty = (pulseUs * 4096UL) / 20000UL;
  writeServoDuty(duty);

  servoActive = true;
  servoMoveStart = millis();
}

void setLight(bool on) {
  lightOn = on;
  digitalWrite(PIN_LIGHT, on ? RELAY_ON : RELAY_OFF);
  Serial.printf("[LIGHT] %s\n", on ? "ON" : "OFF");
}

void setFan(bool on) {
  fanOn = on;
  digitalWrite(PIN_FAN, on ? RELAY_ON : RELAY_OFF);
  Serial.printf("[FAN]   %s\n", on ? "ON" : "OFF");
}

void setDoor(bool open) {
  setServoAngle(open ? DOOR_OPEN_DEG : DOOR_CLOSED_DEG);
  Serial.printf("[DOOR]  %s (%d deg)\n", open ? "OPEN" : "CLOSED", servoAngle);
}

String stateJSON() {
  String s = "{";
  s += "\"light\":\"" + String(lightOn ? "on" : "off") + "\",";
  s += "\"fan\":\"" + String(fanOn ? "on" : "off") + "\",";
  s += "\"door\":\"" + String(doorOpen ? "open" : "closed") + "\",";
  s += "\"servo_angle\":" + String(servoAngle) + ",";
  s += "\"ip\":\"" + WiFi.localIP().toString() + "\"";
  s += "}";
  return s;
}

void sendJSON(int code, const String& body) {
  server.sendHeader("Connection", "close");
  server.send(code, "application/json", body);
}

void handleStatus() {
  sendJSON(200, stateJSON());
}

void handleControl() {
  if (!server.hasArg("device") || !server.hasArg("action")) {
    sendJSON(400, "{\"error\":\"missing device or action param\"}");
    return;
  }

  String device = server.arg("device");
  String action = server.arg("action");
  device.toLowerCase();
  action.toLowerCase();

  bool valid = true;

  if (device == "light") {
    if (action == "on") setLight(true);
    else if (action == "off") setLight(false);
    else if (action == "toggle") setLight(!lightOn);
    else valid = false;
  } else if (device == "fan") {
    if (action == "on") setFan(true);
    else if (action == "off") setFan(false);
    else if (action == "toggle") setFan(!fanOn);
    else valid = false;
  } else if (device == "door" || device == "servo") {
    if (action == "open" || action == "on") setDoor(true);
    else if (action == "close" || action == "off") setDoor(false);
    else if (action == "toggle") setDoor(!doorOpen);
    else valid = false;
  } else if (device == "all") {
    if (action == "on" || action == "open") {
      setLight(true);
      setFan(true);
      setDoor(true);
    } else if (action == "off" || action == "close") {
      setLight(false);
      setFan(false);
      setDoor(false);
    } else {
      valid = false;
    }
  } else {
    valid = false;
  }

  if (!valid) {
    sendJSON(400, "{\"error\":\"invalid device or action\"}");
    return;
  }

  sendJSON(200, stateJSON());
}

void connectWiFi() {
  WiFi.mode(WIFI_STA);
  WiFi.setAutoReconnect(true);
  WiFi.begin(WIFI_SSID, WIFI_PASS);
  WiFi.setSleep(false);
  WiFi.setTxPower(WIFI_POWER_11dBm);

  Serial.printf("Connecting to %s", WIFI_SSID);
  int tries = 0;
  while (WiFi.status() != WL_CONNECTED && tries < 40) {
    delay(500);
    Serial.print(".");
    tries++;
  }
  Serial.println();

  if (WiFi.status() == WL_CONNECTED) {
    WiFi.setSleep(false);
    Serial.printf("[WIFI] Connected! IP: %s | RSSI: %d dBm\n",
                  WiFi.localIP().toString().c_str(), WiFi.RSSI());
    if (MDNS.begin(MDNS_HOST)) {
      Serial.printf("[MDNS] Ready at http://%s.local\n", MDNS_HOST);
    }
  } else {
    Serial.println("[WIFI] Failed to connect. Check 2.4 GHz SSID/password.");
  }
}

void setup() {
  digitalWrite(PIN_LIGHT, RELAY_OFF);
  digitalWrite(PIN_FAN,   RELAY_OFF);
  pinMode(PIN_LIGHT, OUTPUT);
  pinMode(PIN_FAN,   OUTPUT);

#if defined(ESP_ARDUINO_VERSION_MAJOR) && ESP_ARDUINO_VERSION_MAJOR >= 3
  ledcAttach(PIN_SERVO, SERVO_FREQ, SERVO_RES);
#else
  ledcSetup(SERVO_CH, SERVO_FREQ, SERVO_RES);
  ledcAttachPin(PIN_SERVO, SERVO_CH);
#endif
  writeServoDuty(0);

  Serial.begin(115200);
  delay(1500);

  connectWiFi();

  server.on("/status", HTTP_GET, handleStatus);
  server.on("/control", HTTP_ANY, handleControl);
  server.begin();
  Serial.println("[HTTP] Server started on port 80");
  Serial.println("Serial keys: l (light), f (fan), o (open), c (close), i (IP/RSSI)");
}

void loop() {
  server.handleClient();

  if (servoActive && millis() - servoMoveStart >= 650) {
    writeServoDuty(0);
    servoActive = false;
  }

  if (Serial.available()) {
    char cmd = tolower(Serial.read());
    switch (cmd) {
      case 'l': setLight(!lightOn); break;
      case 'f': setFan(!fanOn); break;
      case 'o': setDoor(true); break;
      case 'c': setDoor(false); break;
      case 'i':
        Serial.printf("[WIFI] IP: %s | RSSI: %d dBm\n",
                      WiFi.localIP().toString().c_str(), WiFi.RSSI());
        break;
      default: break;
    }
  }
}