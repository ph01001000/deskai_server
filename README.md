# DeskAI

## Demo

[![DeskAI Demo](https://img.youtube.com/vi/ghQzQYN0vA4/maxresdefault.jpg)](https://youtu.be/ghQzQYN0vA4)

*Click to watch the demo on YouTube.*

---

# INTRODUCTION

This server acts as a middleware between clients (an ESP32 over Wi-Fi or USB serial, a laptop simulator, or anything that speaks the packet format) and AI models for STT, LLM, and TTS.

- It receives UDP datagrams from the client on port `8000` (directly over LAN/Wi-Fi, or relayed locally via `usb_bridge.py`).
- Stores incoming audio in a pooled buffer and reads audio bytes in place.
- Filters out silence using RMS energy detection with a rolling pre-roll buffer to keep word onsets from getting clipped.
- Wraps the speech in a 44-byte WAV header and sends it to the STT provider.
- Sends the transcribed text to Gemini, which runs a function-calling agent loop (server vitals, music playback, speaker volume, allowlisted `systemctl` actions, and optional ESP32-C3 smart-home control) before returning a spoken-style response and a mood tag.
- Strips the mood tag, sends clean text to TTS, and sends the mood + caption text to the client OLED.
- Streams generated speech audio back to the client over UDP (or USB bridge).
- Streams local MP3/FLAC tracks decoded in real-time via `ffmpeg` when asked for music or a specific vibe.

### Status
- [x] Packed binary UDP protocol (C + Go)
- [x] Framed USB serial transport + Python UDP bridge (`921600` baud + CRC-16) for zero-Wi-Fi operation
- [x] Go UDP server with buffer reuse (`sync.Pool`) and RMS silence detection
- [x] VAD pre-roll buffer to prevent chopped speech onsets
- [x] Swappable STT / TTS providers (Gemini, Groq/OpenAI cloud, or local `whisper.cpp` + Piper)
- [x] Gemini function-calling agent loop with single-file tool registry (`tools.go`) and multi-tool chaining
- [x] Optional ESP32-C3 smart-home HTTP node (2-channel 5V relay for light/fan + SG90 door servo)
- [x] Dynamic I2S sample rate switching over the air (16k / 22.05k / 24k / 44.1k)
- [x] Laptop mic simulator (`cmd/mockmic`)
- [x] ESP32 I2S mic/speaker firmware (INMP441 + MAX98357A + 0.96" SSD1306 OLED)
- [x] Sharp 3D procedural eye engine with live telemetry and curiosity scaling
- [x] Networked MP3/FLAC music streaming (real-time ffmpeg decode + vibe-matching)
- [x] Hardware push-to-talk & music kill switch (built-in BOOT button on GPIO 0)

---

# REQUIREMENTS
- Go (1.22+)
- `ffmpeg` (required for real-time music streaming)
- `GEMINI_API_KEY` (the server will prompt for this on first run if missing)
- Python 3 + `pyserial` (required for USB serial mode; on Arch: `sudo pacman -S python-pyserial`)
- `arecord` and `aplay` (optional, for recording test audio and hearing replies locally on Linux)
- For ESP32: `arduino-cli` (or Arduino IDE) with the `esp32:esp32` core and libraries:
  - `Adafruit GFX Library`
  - `Adafruit SSD1306`
  - *(Note: No external RoboEyes library needed; procedural eye rendering is built into the sketch. The optional ESP32-C3 smart-home node uses only built-in ESP32 core libraries.)*

---

# USAGE

1. Start the server:
   ```bash
   cd server
   go run .
   ```
   *If running for the first time without a `.env` file, the server will prompt you to paste your Gemini API key and generate `.env` automatically.*

2. To use the music player, drop songs or categorized artist folders into `server/music/`:
   ```text
   server/music/
   ├── Metallica/
   │   └── Enter_Sandman.flac
   ├── Linkin_Park/
   │   └── In_The_End.mp3
   └── lofi_chill.mp3
   ```

### TESTING WITHOUT HARDWARE
3. Record a 3-second `.wav` file inside `server/`:
   ```bash
   arecord -f S16_LE -r 16000 -c 1 -d 3 test_prompt.wav
   ```

4. In a second terminal inside `server/`, run the simulator to send the file:
   ```bash
   go run ./cmd/mockmic
   ```

5. Play the generated response audio:
   ```bash
   aplay -t raw -r 24000 -f S16_LE -c 1 /tmp/reply.wav
   ```

### RUNNING ON ESP32

DeskAI supports two transport modes controlled by `#define USE_USB_TRANSPORT` in `firmware/usb_transport.h`. The Go server requires **no changes** between modes.

#### Option A: USB Serial Mode (Recommended on isolated networks / hotspots)
Skips Wi-Fi completely and bridges `/dev/ttyUSB0` directly to `127.0.0.1:8000` with CRC-16 error checking.

1. Confirm `#define USE_USB_TRANSPORT 1` in `firmware/usb_transport.h`.
2. Compile and flash:
   ```bash
   arduino-cli compile -u -p /dev/ttyUSB0 --fqbn esp32:esp32:esp32 firmware
   ```
3. With `go run .` running in Terminal 1, start the USB bridge in Terminal 2:
   ```bash
   python3 usb_bridge.py
   ```
   *(Optional flags: `--port /dev/ttyUSB0`, `--baud 921600`, `--server 127.0.0.1:8000`, `--tts-pace-ms 12`. If a USB-UART chip/cable drops frames at `921600`, lower `USB_BRIDGE_BAUD` in `firmware/usb_transport.h` to `576000` and pass `--baud 576000`.)*
4. Wait for the startup chirp, then talk to it.

#### Option B: Wi-Fi / UDP Mode
1. Set `#define USE_USB_TRANSPORT 0` in `firmware/usb_transport.h`.
2. Edit `firmware/secrets.h` (gitignored) with your 2.4 GHz Wi-Fi and server local LAN IP:
   ```cpp
   #pragma once
   #define WIFI_SSID "your-2.4ghz-wifi"
   #define WIFI_PASS "your-wifi-password"
   #define SERVER_IP "your-laptop/server-lan-ip"
   ```
3. Make sure your firewall allows UDP port `8000` (e.g. on Arch with `nftables`: `sudo nft insert rule inet filter input udp dport 8000 accept`) and that your router/hotspot does not enforce client-to-client isolation.
4. Compile and flash:
   ```bash
   arduino-cli compile -u -p /dev/ttyUSB0 --fqbn esp32:esp32:esp32 firmware
   ```
5. Wait for the startup chirp, then talk to it.

### SMART-HOME NODE (ESP32-C3, OPTIONAL)

The server can talk to an optional ESP32-C3 SuperMini node over LAN HTTP (`GET /status` and `GET /control?device=<light|fan|door|all>&action=<on|off|open|close|toggle>`). Smart-home tools are disabled by default and register automatically only when `SMARTHOME_URL` is set, so users without this board do not need to edit any code.

1. Create `smart_home_http_firm/secrets.h` (gitignored) with your 2.4 GHz Wi-Fi credentials:
   ```cpp
   #pragma once
   #define WIFI_SSID "your-2.4ghz-wifi"
   #define WIFI_PASS "your-wifi-password"
   ```
   *(On Linux/macOS, you can reuse the main ESP32 credentials with `ln -s ../firmware/secrets.h smart_home_http_firm/secrets.h`.)*
2. Compile and flash with USB CDC enabled:
   ```bash
   arduino-cli compile -u -p /dev/ttyACM0 --fqbn esp32:esp32:esp32c3:CDCOnBoot=cdc smart_home_http_firm
   ```
3. Open the serial monitor (`arduino-cli monitor -p /dev/ttyACM0 -c baudrate=115200`) and grab the printed IP (or use `http://smarthome.local` if mDNS is configured).
4. Export `SMARTHOME_URL` before starting the server:
   ```bash
   export SMARTHOME_URL="[http://192.168.1.42](http://192.168.1.42)"
   cd server && go run .
   ```

---

# HOW IT WORKS

```text
Wi-Fi Mode: ESP32 -> UDP (1033B) -------------------> Go sync.Pool + VAD -> STT -> Gemini Agent -> TTS / ffmpeg -> UDP
USB Mode:   ESP32 -> UART (921600 + CRC16) -> usb_bridge.py -> UDP (127.0.0.1:8000) -> Go Server -> usb_bridge.py -> ESP32
                                                                                          |
                                                                                          +--> Tool Calls (ESP32-C3 HTTP, systemctl, music, vitals)
```

### 1. Packet Format (9-Byte Header + Payload)
Every packet starts with a 9-byte little-endian header followed by up to `512` signed 16-bit PCM samples (`1024` bytes = `32 ms` of audio at `16 kHz`):

| Bytes | Field | Type | Description |
| :--- | :--- | :--- | :--- |
| `0..3` | `Seq` | `uint32` | Packet sequence number |
| `4..5` | `Magic` | `uint16` | Fixed protocol ID (`0xAE05`) |
| `6..7` | `Length` | `uint16` | Payload byte length (`0..1024`) |
| `8` | `MsgType` | `uint8` | `1` = Mic, `2` = TTS/Audio, `3` = Stop/Interrupt, `4` = Status/UI, `5` = Audio Config |
| `9..1032` | `Payload` | `int16[]` | Raw PCM audio bytes (or status/config bytes) |

- **`MsgType == 4` (Status/UI):**
  - `payload[0]` = state (`0` = Listening, `1` = Thinking, `2` = Speaking, `3` = Idle)
  - `payload[1]` = mood (`0` = Normal, `1` = Annoyed, `2` = Happy, `3` = Laugh, `4` = Angry, `5` = Sad, `6` = Cool, `7` = Music)
  - `payload[2:]` = text caption shown on the OLED (up to `1022` bytes)

- **`MsgType == 5` (Audio Config):**
  - `payload[0..3]` = `uint32` target sample rate (`16000`, `22050`, `24000`, `44100`). Sent before audio streams so the ESP32 can reconfigure its I2S hardware clock without restarting.

Total max packet size is `1033` bytes, staying well below the standard `1472`-byte IPv4 UDP payload limit to avoid Wi-Fi packet fragmentation. The struct uses `__attribute__((packed))` and `static_assert` to prevent compiler padding.

#### USB Serial Framing (`USE_USB_TRANSPORT 1`)
When running over UART0 (`921600` baud, 8N1), each binary packet is wrapped to preserve framing and reject corrupted bytes cleanly instead of playing byte-shifted PCM static:

```text
[0xA5 0x5A (2B Sync)] + [PacketHeader + Payload (9..1033B)] + [CRC-16/CCITT-FALSE (2B LE)]
```

- Uses a `32 KB` RX ring buffer and `8 KB` TX buffer on the ESP32 with a FreeRTOS TX mutex across tasks.
- `usb_bridge.py` strips framing, verifies CRC-16, tracks sequence gaps/CRC errors, paces downlink TTS bursts (`--tts-pace-ms 12`) to avoid UART overruns, and forwards raw datagrams to `127.0.0.1:8000`.
- All `Serial.print*` debug logs are compiled out in USB mode so ASCII text never collides with binary audio frames.

### 2. Server Design
- **Buffer reuse (`sync.Pool`):** Packets are read into reused `1500`-byte buffers. `DecodePacket` slices the audio payload in place without allocating new memory per frame.
- **VAD Pre-roll:** Audio volume is tracked via RMS. While idle, the server retains a rolling 4-packet history (~128 ms) so the opening syllable of a sentence isn't clipped when speech crosses the threshold.
- **Agent Loop & Tool Registry (`gemini.go`, `tools.go`):** All Gemini tools live in a single plugin-style registry (server vitals, volume control, allowlisted `systemctl` actions, music streaming, and optional smart-home control). Gemini runs over an IPv4-only HTTP client with minimal thinking tokens for tool routing and can chain multiple actions in one turn (for example, closing the door, flipping the light, and starting a track from a single prompt).
- **Smart-Home Fast-Path & HTTP Client:** Simple single-device switch phrases bypass Gemini locally when `control_smart_home` is registered. Non-keep-alive requests (`DisableKeepAlives: true`) paired with `WiFi.setSleep(false)` and `Connection: close` on the ESP32-C3 keep local hardware calls around 11-19ms.
- **Smart DJ / Music Streaming:** `GetAvailableTracks` recursively scans `server/music/` (including artist/genre subdirectories). Gemini picks a matching track via tool call and `StreamMP3` feeds real-time chunks via `ffmpeg -re` over UDP.
- **Push-to-Talk / Hardware Interrupt:** If the client sends `MsgTypeStop` (via the BOOT button), active music or speech is terminated immediately on the server, and the mic is opened for voice commands without waiting for silence timeouts.

### 3. ESP32 Firmware Design
- **Dual-core FreeRTOS split:** Core 0 handles transport I/O (`MicTask`, `NetRxTask`) and OLED rendering (`OledTask`). Core 1 is dedicated to I2S playback (`AmpTask`) to keep speaker output jitter-free.
- **Switchable Transport Layer:** Compile-time toggle (`USE_USB_TRANSPORT`) switches cleanly between Wi-Fi/lwIP UDP sockets and framed UART0 serial without touching the audio or UI tasks.
- **Dynamic Sample Rate Switching:** Supports run-time I2S clock reconfiguration via `setAmpSampleRate()`.
- **Jitter Buffer & Sequence Gating:** Packets enter a `32 KB` FreeRTOS ring buffer. `NetRxTask` validates packet sequence numbers, dropping stale or out-of-order packets.
- **Echo Suppression:** `MicTask` mutes recording while audio is actively playing through the speaker, plus a cooldown period.
- **Hardware Push-to-Talk:** Pressing the built-in `BOOT` button (GPIO 0) flushes the local ring buffer immediately and notifies the server to stop playback and open the mic.
- **OLED UI (128x64 SSD1306):**
  - Top HUD with live signal/link bars and telemetry tags (`[SYS//OK]`, `[REC//AUD]`, etc.).
  - Sharp 28x20 square-style eyes with 2px corner radius.
  - 9-cardinal direction idle glancing with +8px outer-eye stretch (curiosity scaling).
  - Procedural spectrum visualizer during listening, gyro telemetry during thinking, and text captions while speaking.
  - Auto-dimming on deep idle to protect against OLED burn-in.

---

# HARDWARE WIRING

### DeskAI Node (ESP32-WROOM)

| Module | Pins | Power |
| :--- | :--- | :--- |
| **INMP441** (I2S Mic) | `SCK=33`, `WS=32`, `SD=35`, `L/R=GND` | `3.3V` |
| **MAX98357A** (I2S Amp) | `BCLK=26`, `LRC=25`, `DIN=27` | `5V / VIN` |
| **SSD1306** (0.96" I2C OLED) | `SDA=21`, `SCL=22` | `3.3V` |
| **BOOT Button** (Push-to-Talk / Stop) | `GPIO 0` (Built onto dev board) | Internal Pull-Up |

### Smart-Home Node (ESP32-C3 SuperMini, Optional)

| Module | Pins | Power |
| :--- | :--- | :--- |
| **Relay IN1** (K1 - Light, Active-LOW) | `GPIO 3` | Relay `VCC` -> ESP32 `5V`, `GND` -> Common GND |
| **Relay IN2** (K2 - 5V Fan, Active-LOW) | `GPIO 4` | Relay `VCC` -> ESP32 `5V`, `GND` -> Common GND |
| **SG90 Servo** (Door Latch) | `GPIO 5` (50 Hz PWM) | Separate 4xAA + 1000uF cap load rail |

*(The LED, fan, and servo run off the separate 4xAA + 1000uF load rail with a shared common `GND` to the ESP32-C3, kept isolated from the ESP32 `5V` pin.)*

---

# PROJECT STRUCTURE

```text
deskai/
├── .gitignore
├── README.md
├── usb_bridge.py                      # CRC-16 framed USB-serial <-> localhost UDP bridge
├── firmware/
│   ├── firmware.ino                   # ESP32 FreeRTOS audio + transport + procedural OLED firmware
│   ├── protocol.h                     # Packed C structs matching Go wire format
│   ├── usb_transport.h                # Compile-time USB serial transport (921600 baud + CRC-16)
│   └── secrets.h                      # Local Wi-Fi & server IP (gitignored)
├── smart_home_http_firm/              # Optional ESP32-C3 smart-home HTTP node
│   ├── smart_home_http_firm.ino       # Relay (light/fan) + SG90 servo HTTP server
│   └── secrets.h                      # Local Wi-Fi credentials (gitignored or symlinked)
└── server/
    ├── .env.example
    ├── config.go                      # First-run interactive .env setup wizard
    ├── go.mod
    ├── main.go                        # UDP loop, sync.Pool, VAD, aiWorker, streamMusic, PTT
    ├── music/                         # Audio library for streaming (.mp3, .flac, etc.)
    ├── protocol/protocol.go           # Binary packet encode/decode + message constants
    ├── audio/wav.go                   # RMS calculator and 44-byte WAV header builder
    ├── ai/
    │   ├── provider.go                # STTProvider / TTSProvider interfaces & factory
    │   ├── pipeline.go                # Speech -> Gemini agent -> TTS pipeline
    │   ├── gemini.go                  # Gemini function-calling agent loop + local smart-home fast-path
    │   ├── tools.go                   # Single-file tool registry (vitals, music, volume, systemctl, smart home)
    │   ├── music.go                   # Recursive audio scanner + real-time ffmpeg streamer
    │   ├── stt_gemini.go              # Gemini STT
    │   ├── stt_whisper.go             # Whisper HTTP client (local whisper.cpp & cloud)
    │   ├── tts_gemini.go              # Gemini TTS
    │   ├── tts_cloud.go               # Cloud TTS HTTP client
    │   └── tts_piper.go               # Local Piper subprocess TTS
    └── cmd/mockmic/main.go            # Local WAV-over-UDP client simulator
```