# 📡 Tally Server Pro - ATEM Emulator

Tally Server Pro is a professional-grade, multi-protocol tally server designed for broadcast environments. Built on **Go + Wails v2 + Microsoft WebView2**, it delivers instant native startup, 60–120 FPS GPU-accelerated UI, sub-millisecond UDP/TCP/WebSocket signaling, and full compatibility with DIY ESP8266/ESP32 Tally Lights (UDP 9910) and mobile browsers.

[![Version](https://img.shields.io/badge/Status-v2.0.0--Native-green?style=for-the-badge)](https://github.com/paulofernando1/ATEMTallyServer/releases/download/v2.0.0/TallyServerPro.exe)
![Engine](https://img.shields.io/badge/Engine-Go%20%2B%20WebView2-00ADD8?style=for-the-badge)
![Broadcasting](https://img.shields.io/badge/Protocol-UDP%20%2F%20WS%20%2F%20OBS5%20%2F%20TSL%20%2F%20OSC-orange?style=for-the-badge)
[![Wiki](https://img.shields.io/badge/Docs-Wiki%20Manual-blue?style=for-the-badge)](https://github.com/paulofernando1/ATEMTallyServer/wiki)

[Windows v2.0.0 Direct Download (`TallyServerPro.exe`)](https://github.com/paulofernando1/ATEMTallyServer/releases/download/v2.0.0/TallyServerPro.exe) ·
[Linux amd64 (`tar.gz`)](https://github.com/paulofernando1/ATEMTallyServer/releases/download/v2.0.0/TallyServerPro-v2.0.0-linux-amd64.tar.gz) ·
[macOS Universal (`.app.zip`)](https://github.com/paulofernando1/ATEMTallyServer/releases/download/v2.0.0/TallyServerPro-v2.0.0-macos-universal.zip)

[Firmware BIN OTA Direct Download for ESP8266 With 2 RGB LEDs](https://github.com/paulofernando1/ATEMTallyServer/releases/download/v1.0.1/ESP8266.I2C.Display.BIN.Firmware.v1.0.1.zip)

---

## 📖 How to Use

### 1. Initial Setup & Automatic v1 → v2 Config Migration
1. Run `TallyServerPro.exe` (Windows 10/11 with WebView2 Runtime).
2. **Automatic Config Importer:** If a legacy v1 `config.json` is present next to the executable, v2.0 automatically saves an exact backup in `config.v1.backup.json`, normalizes ports/options, and writes an atomic `schema_version: 2` configuration.
3. In the left selector dropdown, choose **`ATEM Tally Server`**, verify the **UDP SYS Port** (Default: `9910`), and click **"Start Server"**. The top **Status** bar and module badge turn green (`● Online`).
4. **Proprietary Frameless Window, Resizable Splitters & Verified Shutdown:** Drag the custom titlebar, drag internal dividers between the sidebar, Tally table, and client panels (double-click any divider to reset; sizes persist in `config.json`), switch **Dark / Light / System** themes (with live Windows DWM border/corner syncing), and click **✕** to trigger `ShutdownAll`, which closes all active UDP/TCP/WebSocket/Serial ports cleanly and saves configuration atomically before exiting.

### 2. Switcher Integrations (ATEM / vMix / OBS / Roland)
- **Blackmagic ATEM (Hardware Input):** Select **`ATEM Switcher (Input)`**, enter the switcher IP, and click **"Connect ATEM"** (UDP `9910`).
- **vMix:** Select **`vMix Integration`**, enter the vMix IP and TCP port (`8099`), and click **"Connect vMix"**.
- **OBS Studio (WebSocket 5.x):** Select **`OBS Integration`**, enter the IP, port (`4455`), password, and **OBS Cam Type** (`Auto`, `Scenes`, or `Video Sources`). Ensure WebSocket Server is enabled in OBS (*Tools → WebSocket Server Settings*).
- **Roland Video Switcher:** Select **`Roland Switcher (Input)`**, enter the IP and TCP port (`8023`), and click **"Connect Roland"**.
- The **Tally Control Panel** automatically syncs `Program` (Red), `Preview` (Green), `Attention` (Blue), and manual **LED Auxiliar** (`R` / `G` / `B`) overrides in real time.

### 3. Tally Lights & Remote Displays (I2C) Management
- **Hardware Tallies (100% Firmware Compatible):** Existing ESP8266/ESP32 units running the ATEM Tally Light firmware work out of the box—no firmware reflash required. Set the unit's "Switcher IP" to your computer's LAN IP (shown in the top bar pill; click to copy).
- **Diagnostics & OTA Updates:** Open **⚙️ Settings → Tally Management**, select a connected unit IP, click **Update Info** for signal/battery/firmware diagnostics, or click **🚀 Firmware Update** to open the device's OTA page.
- **Remote Displays (I2C):** Enable **Remote Displays** in Settings to display the inline control panel under the sidebar selector (`OFF`, `Show IP`, `Tally Name`, `WiFi`, `SYS Info`, or custom `Message` up to 24 ASCII chars).

### 4. Web Tally (Mobile / Tablet — Native WebSocket)
1. In the **`ATEM Tally Server`** card, enter a **Web Port** (Default: `8080`) and click **"Start Web Tally"**.
2. Click **📱 QR Code** in the titlebar and scan with your smartphone, or open `http://<YOUR_COMPUTER_IP>:8080`.
3. **100% Offline Native WebSocket:** Served directly from Go (`net/http` + WebSocket `/ws`) with zero external CDN or Socket.IO overhead—ideal for closed studio LANs.
4. **Mobile Features:** Real-time `CAM X • Scene` badge, automatic **Screen Wake Lock**, **Fullscreen** button, **FORCE RE-SYNC**, and remote camera reassignment from the desktop **Web Tally Clients** panel.

---

## 5. LED Pins Defined on Default ESP Firmware

**ESP32:**

- **LED1 (Main Tally)**
  1. RED = PIN 32
  2. GREEN = PIN 33
  3. BLUE = PIN 25
- **LED2 (LED Auxiliar)**
  1. RED = PIN 26
  2. GREEN = PIN 27
  3. BLUE = PIN 14

**ESP8266:**

- **LED1 (Main Tally)**
  1. RED = PIN 16
  2. GREEN = PIN 5
  3. BLUE = PIN 0
- **LED2 (LED Auxiliar)**
  1. RED = PIN 2
  2. GREEN = PIN 13
  3. BLUE = PIN 15

## 6. I2C Display Pins Defined on Default ESP Firmware
**ESP32 / ESP8266 / NodeMCU**

- OLED SCL = PIN 12
- OLED SDA = PIN 14

---

## 7. USB Serial & Hardware Relays (Output)

The **USB Serial & Relays** output module ([internal/protocols/serial_tally.go](internal/protocols/serial_tally.go)) drives wired studio tally lights, Arduino serial shields, GPI interfaces, and USB relay boards (LCUS-1, LCUS-2, and 4/8-channel CH340/FTDI modules) directly over a local COM port using pure Go `go.bug.st/serial` (`115200 bps`, `8N1`, `timeout=500ms`, thread-safe via `sync.Mutex`).

### Architecture & Data Flow

```mermaid
flowchart LR
    Inputs["Mixers / Manual UI (ATEM, OBS, vMix, Roland)"] --> Hub["App.broadcastAllTally() (app.go)"]
    Hub -->|"TallyItem slice (Index, Label, Prog, Prev, Att)"| Driver["SerialTallyDriver (COM @ 115200 bps)"]
    Driver -->|"Protocol: Arduino"| Arduino["Arduino ASCII Frame: TALLY:v0,v1,...\\n (Up to 41 cams)"]
    Driver -->|"Protocol: USB_Relay"| LCUS["LCUS 4-Byte Hex: 0xA0 CH ST CHK (Channels 1..8)"]
    Arduino --> GPIO["Arduino Digital Pins / LEDs / Solid-State Relays"]
    LCUS --> Relays["USB Relay Coils (Active when Program or Preview)"]
```

### Runtime Sequence

```mermaid
sequenceDiagram
    participant UI as WebView2 UI + App (app.go)
    participant Drv as SerialTallyDriver (serial_tally.go)
    participant HW as Serial COM Device

    UI->>Drv: ListSerialPorts() (Rescan 🔄)
    UI->>Drv: NewSerialTallyDriver(port, 115200, protocol) + Start()
    Drv->>HW: Open COM port (115200 8N1)
    UI->>UI: broadcastAllTally() -> Immediate initial sync
    loop On every Tally / Scene Change
        UI->>Drv: SendTallyStates(activeItems)
        alt Protocol == "Arduino"
            Drv->>HW: "TALLY:v0,v1,v2,...\n" (ASCII bitmask)
        else Protocol == "USB_Relay"
            Drv->>HW: 0xA0 [CH 1..8] [0x01|0x00] [CHK] (4 bytes/ch)
        end
    end
    UI->>Drv: Stop(ctx) on disable / verified ShutdownAll()
    Drv->>HW: Close COM port
```

### UI Configuration
1. In the left sidebar dropdown, select **`USB Serial & Relays (Output)`**.
2. Click **🔄** (`RefreshSerialPorts`) if the USB adapter was plugged in after launch, then pick the target **COM Port**.
3. Choose the **Protocol** (`Arduino` or `USB_Relay`).
4. Click **Enable USB Serial** (`ToggleSerial`) to open the port and immediately transmit the current tally snapshot (`broadcastAllTally`). *(Optional: enable **Auto Enable USB Serial** in Settings to reconnect automatically on startup.)*

### Protocol 1: `Arduino` (ASCII Serial — up to 41 Cameras)
Emits one newline-terminated ASCII line per update at `115200 bps`:
```text
TALLY:<v0>,<v1>,<v2>,...\n
```
Each integer value is a bitmask computed from `(Prog, Prev)`:

| Value | Binary | State |
| :---: | :---: | :--- |
| `0` | `00` | Off (Idle) |
| `1` | `01` | Program (`RED` / On-Air) |
| `2` | `10` | Preview (`GREEN`) |
| `3` | `11` | Program + Preview active simultaneously |

**Minimal Arduino Receiver Example (`115200 bps`):**
```cpp
// Reads "TALLY:v0,v1,v2,...\n" and drives Cam 1 Program (pin 2) & Preview (pin 3)
void setup() {
  Serial.begin(115200);
  pinMode(2, OUTPUT); // Cam 1 Program
  pinMode(3, OUTPUT); // Cam 1 Preview
}

void loop() {
  if (!Serial.available()) return;
  String line = Serial.readStringUntil('\n');
  if (!line.startsWith("TALLY:")) return;
  int cam1Flag = line.substring(6).toInt(); // First camera value before first comma
  digitalWrite(2, (cam1Flag & 1) ? HIGH : LOW);
  digitalWrite(3, (cam1Flag & 2) ? HIGH : LOW);
}
```

### Protocol 2: `USB_Relay` (LCUS Binary Hex — Channels 1 to 8)
Built for **LCUS-1**, **LCUS-2**, and 4/8-channel CH340/FTDI USB relay boards. Only the first 8 cameras (`items[:8]`) are mapped to physical relay channels `1..8`, and a relay turns **ON** whenever that camera is in **Program OR Preview** (`it.Prog || it.Prev`).

Each channel command is a 4-byte frame `[0xA0, channel, state, checksum]`, where:
- `0xA0`: Start header byte
- `channel`: `0x01` .. `0x08` (`cam_index + 1`)
- `state`: `0x01` (ON) or `0x00` (OFF)
- `checksum`: `(0xA0 + channel + state) & 0xFF`

| Channel | Action | Hex Frame |
| :---: | :---: | :--- |
| `1` | ON | `A0 01 01 A2` |
| `1` | OFF | `A0 01 00 A1` |
| `2` | ON | `A0 02 01 A3` |
| `2` | OFF | `A0 02 00 A2` |

> **Baud Rate Note:** `SerialTallyDriver` initializes ports at `115200 bps` by default. Most CH340 Arduino shields use `115200 bps`; if your specific LCUS relay hardware only accepts `9600 bps`, adjust the baud rate passed to `NewSerialTallyDriver` in [app.go](app.go).

---

## 🛠️ Technical Details

| Service | Port | Protocol | Usage |
| :--- | :--- | :--- | :--- |
| **ATEM Tally Server** | `9910` | UDP | Main tally communication for DIY ESP8266/ESP32 lights (Binary Protocol) |
| **ATEM Switcher Client** | `9910` | UDP | Input connector for Blackmagic ATEM hardware switchers |
| **Hollyland / TSL UMD** | `8900` | UDP | Universal TSL 3.1 output (18-byte NFKD ASCII frames) for Hollyland & Monitors |
| **Web UI** | `8080` | TCP | Mobile tally clients (Go `net/http` + native WebSocket `/ws`) |
| **vMix API** | `8099` | TCP | Input state subscription & keepalive (`SUBSCRIBE TALLY`, up to 41 inputs) |
| **OBS WS** | `4455` | TCP | Native Go OBS WebSocket 5.x client (SHA-256 auth, events + fallback poll) |
| **Roland Switcher** | `8023` | TCP | Hardware tally polling (`QPL` / `QST` / `QPG` / `QPV` / `TLY`) |
| **OSC Universal Bridge** | `9000` / `8000` | UDP | Bidirectional OSC 1.1 tally output and incoming triggers |
| **USB Serial & Relays** | `COM` (`115200 bps`) | Serial | Arduino ASCII (`TALLY:...`) and LCUS USB Relay (`0xA0`) output |

## 🔥 Key Features (v2.0.0)
- **Native Go + WebView2 Architecture:** Pure Go (`CGO_ENABLED=0`) backend with GPU-accelerated frameless Windows UI (~13 MB single `.exe`, zero Python extraction delay).
- **Proprietary Windows Window Chrome:** Custom draggable titlebar, Windows 11 rounded corners, Aero Snap, and live DWM Dark/Light border & caption theming.
- **High Capacity & 100% Firmware Compatibility:** Up to 41 simultaneous Tally lights (hardware or web) using the exact UDP 9910 `TlIn` / `Clnt` / Remote Display I2C protocol expected by ESP8266/ESP32 units.
- **Native WebSocket Mobile Tally:** Zero-CDN offline mobile client with Screen Wake Lock and Fullscreen support.
- **LED Auxiliar (RGB):** Independent R/G/B auxiliary LED control (`0x04`/`0x08`/`0x10` + `0x40` override bit) per camera row.
- **Automatic v1 → v2 Config Importer:** Migrates legacy v1 `config.json` automatically with `config.v1.backup.json` safety backup and atomic writes.
- **Verified Clean Shutdown:** Concurrent teardown checks that all 9 UDP/TCP/WebSocket/Serial services report stopped and release their ports before exit.

## 📦 Building & Multi-Platform Releases (GitHub Actions)

### Local Windows Build
1. Install **Go 1.24+** (tested on Go 1.27.5, `CGO_ENABLED=0` — no C compiler required).
2. Ensure **Microsoft Edge WebView2 Runtime** is installed (built into Windows 11 and modern Windows 10).
3. Run the isolated build & test script (executes `go-winres`, `go test -v -count=1 ./...`, and `go build` in `%TEMP%`):
   ```powershell
   powershell -ExecutionPolicy Bypass -File build.ps1
   ```

### Linux & macOS Native Builds / Automated Versioning
- **Linux (`ubuntu-24.04`):** requires `libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config` (`CGO_ENABLED=1`, build tag `webkit2_41`). Config is saved in `~/.config/TallyServerPro/config.json`.
- **macOS (`macos-latest` Universal `arm64` + `amd64`):** built with Xcode CLT (`CGO_ENABLED=1`), `TitleBarHiddenInset()` native traffic lights, and `lipo` universal `.app` bundle. Config is saved in `~/Library/Application Support/TallyServerPro/config.json`.
- **GitHub Actions Workflows:**
  - `.github/workflows/ci.yml`: runs tests and compiles Windows, Linux, and macOS Universal binaries on every push/PR to `main`.
  - `.github/workflows/release.yml`: pushing any version tag (e.g. `git tag v2.0.0 && git push origin v2.0.0`) or triggering manually via *Run workflow* builds all 3 platforms, generates `SHA256SUMS.txt`, and publishes a GitHub Release automatically.
  *(Legacy Python v1 source files remain in the repository root for historical reference.)*

## Pending Features (Next Release)
- **Neopixels Tests**
- **Other Compatible Hardware Switchers Tests**
- **Raspberry Pi Integrated ISO Firmware**

---
Based on ATEM libraries for Arduino by [SKAARHOJ](https://www.skaarhoj.com/), available at Git repo: [SKAARHOJ-Open-Engineering](https://github.com/kasperskaarhoj/SKAARHOJ-Open-Engineering)

Ideas and some code based on: [ATEM_Wireless_Tally_Light](https://github.com/kalinchuk/ATEM_Wireless_Tally_Light) and [ATEM_tally_light_with_ESP8266](https://github.com/AronHetLam/ATEM_tally_light_with_ESP8266)

*Developed by Paulo Fernando de M. E. - Gandget S&P*
*Developed for professional live production workflows.*
