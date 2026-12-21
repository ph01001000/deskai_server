#pragma once
#include <Arduino.h>
#include <freertos/FreeRTOS.h>
#include <freertos/semphr.h>
#include <freertos/task.h>
#include <string.h>
#include "protocol.h"

// Set to 0 to go back to Wi-Fi / UDP without deleting code.
#define USE_USB_TRANSPORT 1

// If CRC errors persist at 921600 on your CP2102/cable, try 576000 (matches --baud 576000).
#define USB_BRIDGE_BAUD   921600
#define USB_SYNC_0        0xA5
#define USB_SYNC_1        0x5A
#define USB_PROTO_MAGIC   0xAE05
#define USB_MAX_PAYLOAD   1024

#if USE_USB_TRANSPORT

static SemaphoreHandle_t usbTxMutex = nullptr;

// CRC-16/CCITT-FALSE (poly 0x1021, init 0xFFFF) — matches Python binascii.crc_hqx(data, 0xFFFF).
static inline uint16_t usbCrc16(const uint8_t* data, size_t len) {
    uint16_t crc = 0xFFFF;
    for (size_t i = 0; i < len; i++) {
        crc ^= static_cast<uint16_t>(data[i]) << 8;
        for (int b = 0; b < 8; b++) {
            crc = (crc & 0x8000) ? static_cast<uint16_t>((crc << 1) ^ 0x1021)
                                 : static_cast<uint16_t>(crc << 1);
        }
    }
    return crc;
}

static inline void usbTransportInit() {
    Serial.setRxBufferSize(32768);
    Serial.setTxBufferSize(8192);
    Serial.setTimeout(2);
    Serial.begin(USB_BRIDGE_BAUD);
    if (!usbTxMutex) {
        usbTxMutex = xSemaphoreCreateMutex();
    }
}

static inline void usbWriteAll(const uint8_t* data, size_t len) {
    size_t sent = 0;
    while (sent < len) {
        size_t w = Serial.write(data + sent, len - sent);
        if (w == 0) {
            vTaskDelay(1);
            continue;
        }
        sent += w;
    }
}

static inline int usbSendPacket(const void* pkt, size_t len) {
    if (!usbTxMutex || !pkt || len == 0) return -1;
    if (xSemaphoreTake(usbTxMutex, portMAX_DELAY) != pdTRUE) return -1;

    const uint8_t* bytes = static_cast<const uint8_t*>(pkt);
    const uint16_t crc = usbCrc16(bytes, len);
    const uint8_t sync[2] = {USB_SYNC_0, USB_SYNC_1};
    const uint8_t tail[2] = {
        static_cast<uint8_t>(crc & 0xFF),
        static_cast<uint8_t>((crc >> 8) & 0xFF)
    };

    usbWriteAll(sync, 2);
    usbWriteAll(bytes, len);
    usbWriteAll(tail, 2);

    xSemaphoreGive(usbTxMutex);
    return static_cast<int>(len);
}

// Call from the single RX task. Returns validated packet length (> 0) or 0 on timeout.
static inline int usbRecvPacket(void* outBuf, size_t maxLen, uint32_t timeoutMs = 200) {
    if (!outBuf || maxLen < sizeof(PacketHeader)) return 0;

    enum State { WAIT_A5, WAIT_5A, READ_HDR, READ_BODY, READ_CRC };
    static State state = WAIT_A5;
    static size_t pos = 0;
    static size_t need = 0;
    static uint8_t crcBuf[2];
    static size_t crcPos = 0;

    static uint8_t chunk[512];
    static size_t chunkPos = 0;
    static size_t chunkLen = 0;

    uint8_t* out = static_cast<uint8_t*>(outBuf);
    uint32_t start = millis();

    while (true) {
        if (chunkPos >= chunkLen) {
            int avail = Serial.available();
            if (avail > 0) {
                size_t toRead = (static_cast<size_t>(avail) > sizeof(chunk))
                                    ? sizeof(chunk)
                                    : static_cast<size_t>(avail);
                chunkLen = Serial.readBytes(chunk, toRead);
                chunkPos = 0;
            }
        }

        while (chunkPos < chunkLen) {
            uint8_t b = chunk[chunkPos++];

            switch (state) {
                case WAIT_A5:
                    if (b == USB_SYNC_0) state = WAIT_5A;
                    break;

                case WAIT_5A:
                    if (b == USB_SYNC_1) {
                        state = READ_HDR;
                        pos = 0;
                    } else if (b != USB_SYNC_0) {
                        state = WAIT_A5;
                    }
                    break;

                case READ_HDR:
                    out[pos++] = b;
                    if (pos == sizeof(PacketHeader)) {
                        PacketHeader hdr;
                        memcpy(&hdr, out, sizeof(hdr));
                        if (hdr.magic != USB_PROTO_MAGIC ||
                            hdr.length > USB_MAX_PAYLOAD ||
                            hdr.type < 1 || hdr.type > 5 ||
                            (sizeof(PacketHeader) + hdr.length) > maxLen) {
                            state = (b == USB_SYNC_0) ? WAIT_5A : WAIT_A5;
                        } else if (hdr.length == 0) {
                            need = sizeof(PacketHeader);
                            crcPos = 0;
                            state = READ_CRC;
                        } else {
                            need = sizeof(PacketHeader) + hdr.length;
                            state = READ_BODY;
                        }
                    }
                    break;

                case READ_BODY:
                    out[pos++] = b;
                    if (pos == need) {
                        crcPos = 0;
                        state = READ_CRC;
                    }
                    break;

                case READ_CRC:
                    crcBuf[crcPos++] = b;
                    if (crcPos == 2) {
                        uint16_t gotCrc = static_cast<uint16_t>(crcBuf[0]) |
                                          (static_cast<uint16_t>(crcBuf[1]) << 8);
                        uint16_t calcCrc = usbCrc16(out, need);
                        state = WAIT_A5;
                        if (gotCrc == calcCrc) {
                            return static_cast<int>(need);
                        }
                    }
                    break;
            }
        }

        if (static_cast<uint32_t>(millis() - start) >= timeoutMs) {
            return 0;
        }
        vTaskDelay(pdMS_TO_TICKS(1));
    }
}

#endif
