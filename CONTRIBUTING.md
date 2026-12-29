# Contributing to ATEM Tally Server

Thank you for your interest in contributing! This document outlines how to get involved.

---

## Getting Started

### Prerequisites

- **Go 1.24+** (`CGO_ENABLED=0`, tested with Go 1.27)
- **Microsoft Edge WebView2 Runtime** (pre-installed on Windows 10/11)
- **Git**
- **Arduino IDE / CLI** (for personalized ESP8266/ESP32 hardware firmware only)

### Local Setup & Build

```powershell
git clone https://github.com/paulofernando1/ATEMTallyServer.git
cd ATEMTallyServer

# Run unit & integration tests
go test -v -count=1 ./...

# Build standalone Windows executable in an isolated %TEMP% workspace
powershell -ExecutionPolicy Bypass -File build.ps1
```

---

## Project Structure

```text
├── main.go                    # Entry point, Wails v2 frameless window & DWM setup
├── app.go                     # Wails controller, tally state, verified ShutdownAll()
├── app_shutdown_test.go       # Integration test verifying port release on shutdown
├── internal/
│   ├── config/                # Config v2 schema, atomic save, v1 -> v2 auto-importer
│   ├── protocols/             # Pure Go drivers (ATEM, OBS 5.x, vMix, Roland, TSL, OSC, Serial)
│   ├── webserver/             # Native HTTP + WebSocket (/ws) mobile Web Tally server
│   └── winutil/               # Windows DWM dark/light border & rounded corner helpers
├── frontend/                  # Embedded GPU-accelerated UI (index.html, style.css, app.js)
├── winres/                    # Windows icon, PerMonitorV2 manifest, and version info
├── ATEM_Tally_Light/          # ESP8266 / ESP32 hardware firmware
└── build.ps1                  # Isolated build & test script (outputs dist/TallyServerPro.exe)
```

---

## How to Contribute

### Reporting Bugs

Open an issue with:
- OS and Tally Server Pro version (e.g., `v2.0.0`)
- Steps to reproduce
- Expected vs actual behavior
- Switcher / device details and logs or screenshots if applicable

### Suggesting Features

Open an issue with the `enhancement` label describing:
- The use case
- How it fits the project scope (ATEM switcher tally signaling)

### Submitting Code

1. Fork the repository
2. Create a branch: `git checkout -b feature/your-feature-name`
3. Make your changes
4. Run `gofmt` and `go test -v -count=1 ./...`
5. Verify GUI + Web Tally client + clean shutdown via `build.ps1`
6. Commit with a clear message: `git commit -m "feat: describe your change"`
7. Push and open a Pull Request against `main`

---

## Code Guidelines

- Format all Go files with `gofmt` and keep `CGO_ENABLED=0` compatibility on Windows
- Keep protocol drivers isolated in `internal/protocols/`, HTTP/WS in `internal/webserver/`, and UI in `frontend/`
- Preserve binary UDP 9910 compatibility with `ATEM_Tally_Light/` firmware
- Ensure every new service implements `protocols.Service` (`Name`, `Stop`, `IsRunning`) and releases sockets/ports cleanly in `ShutdownAll()`
- Avoid hardcoded IPs or ports where configurable alternatives exist

---

## Commit Message Format

Use conventional commits where possible:

| Prefix | Use for |
|--------|---------|
| `feat:` | New feature |
| `fix:` | Bug fix |
| `docs:` | Documentation only |
| `refactor:` | Code restructure, no behavior change |
| `chore:` | Build, deps, tooling |

---

## Pull Request Checklist

- [ ] `go test -v -count=1 ./...` passes completely
- [ ] Tested on Windows 10/11 (primary target platform) via `dist/TallyServerPro.exe`
- [ ] No hardcoded IPs or ports introduced
- [ ] PR description explains the change and motivation

---

## License

By contributing, you agree your code will be licensed under the same license as this project.
