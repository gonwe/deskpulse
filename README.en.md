<div align="center">

# DeskPulse

**Turn an idle Android phone into a standalone Linux telemetry dashboard, PipeWire virtual mic/speaker, virtual webcam, desktop stream deck, and KDE notification mirror.**

[![CI](https://github.com/gonwe/deskpulse/actions/workflows/ci.yml/badge.svg)](https://github.com/gonwe/deskpulse/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/gonwe/deskpulse?include_prereleases&label=Release&color=f6ad62)](https://github.com/gonwe/deskpulse/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-62dfbf.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)](daemon/go.mod)
[![Android](https://img.shields.io/badge/Android-9.0%2B%20(API%2028)-3DDC84?logo=android&logoColor=white)](android/)
[![KDE Plasma 6](https://img.shields.io/badge/KDE-Plasma%206-1D99F3?logo=kde&logoColor=white)](kde-plasmoid/)

[简体中文](README.md) | English

<br>

<img src="docs/screenshots/page1-industrial.png" alt="DeskPulse Industrial HMI Overview" width="92%" />

</div>

---

## Highlights

- **Standalone Pure-Go Daemon**: Zero CGo, zero Electron/GTK, single binary with only one Go dependency (`godbus/dbus/v5`).
- **3 Swipeable Pages**:
  - **Page 1 (Overview)**: Clock + lunar date, vector weather + EU AQI, root storage, optional AI quota (Codex / Antigravity / custom JSON script), Top 9 CPU processes, CPU/GPU active core counts & sparklines.
  - **Page 2 (Deep Dive)**: Per-core CPU load bars, Top 8 RAM processes, GPU clocks/VRAM/fan + 6 thermal sensors, Disk I/O, RAM & Swap, network totals & TCP connections.
  - **Page 3 (Desktop Deck)**: D-Bus MPRIS media controls, PipeWire master volume, phone virtual camera toggle/lens switch, and 4 customizable desktop action macros.
- **4 Panel Skins × 3 Typography Sets**: Minimal, Industrial HMI, EVA NERV, and Matrix Terminal — bundled with SIL OFL 1.1 fonts.
- **Real-Time KDE / Freedesktop Notification Mirror**: Monitors `org.freedesktop.Notifications.Notify` over session D-Bus without replacing your desktop notification daemon. Pushes heads-up banners with countdown progress, unread badge, history drawer, gentle chime/haptic feedback, and KDE Do Not Disturb (`Inhibited`) awareness.
- **PipeWire Virtual Audio**: 48 kHz `DeskPulse_Phone_Mic` (far-field `VOICE_RECOGNITION` capture + configurable `0.5×–6.0×` soft-limited gain boost) and `DeskPulse_Phone_Speaker`.
- **Virtual Webcam**: 720P MJPEG camera stream (front/back switchable) previewable at `http://127.0.0.1:15955/api/cam.mjpg` and automatically piped into `v4l2loopback` (`/dev/videoX`) for Chrome, OBS, Zoom, etc.
- **KDE Plasma 6 Widget + Universal System Tray + Embedded Web UI**: Native `StatusNotifierItem` tray + embedded Web settings & live phone preview at `http://127.0.0.1:15955/`, plus a dedicated KDE Plasma 6 Plasmoid.
- **OLED Burn-in Protection**: Subtle 5-minute pixel shift, timed auto page rotation, 3 brightness themes, and scheduled night mode.

---

## Screenshots

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/page1-eva.png" alt="EVA NERV Skin" width="100%" /><br/>
      <sub><b>Page 1 · Overview (EVA NERV Skin)</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/page2-deepdive.png" alt="Deep Dive Page 2" width="100%" /><br/>
      <sub><b>Page 2 · Hardware Deep Dive</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/page3-deck.png" alt="Desktop Deck Page 3" width="100%" /><br/>
      <sub><b>Page 3 · Desktop Deck (MPRIS / Camera / Macros)</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/notification-banner.png" alt="KDE Notification Banner" width="100%" /><br/>
      <sub><b>Real-Time KDE Desktop Notification Banner</b></sub>
    </td>
  </tr>
</table>

---

## Quick Start

### One-Line Linux Installer

Tested on Ubuntu 22.04/24.04/26.04, Debian 12/13, deepin 23/25, UOS V25, Arch Linux / CachyOS / Manjaro, Fedora, and openSUSE Tumbleweed:

```bash
curl -fsSL https://raw.githubusercontent.com/gonwe/deskpulse/main/install.sh | bash
```

- Automatically installs runtime dependencies (`adb`, `pipewire`/`pw-cat`, `curl`, `unzip`; pass `--skip-deps` to skip).
- Installs the **KDE Plasma 6 Plasmoid** automatically when Plasma 6 is detected (and gracefully falls back to the universal `StatusNotifierItem` tray + embedded Web UI on GNOME, Plasma 5, Hyprland, and XFCE).
- Enables and starts the `systemd --user` service (`deskpulse.service`).

To uninstall (keeps `~/.config/deskpulse`):

```bash
curl -fsSL https://raw.githubusercontent.com/gonwe/deskpulse/main/install.sh | bash -s -- --uninstall
```

### Android Client

Install `deskpulse-android.apk` from [GitHub Releases](https://github.com/gonwe/deskpulse/releases) (or build from source with `cd android && gradle assembleDebug`):

```bash
adb install -r deskpulse-android.apk
deskpulse launch
```

USB devices auto-pair via `adb reverse` and auto-inject the 32-hex auth token. For direct LAN Wi-Fi without wireless ADB, tap the Wi-Fi icon on the phone and enter your host LAN IP + token shown in `deskpulse status`.

### Optional Virtual Webcam (`v4l2loopback`)

```bash
./scripts/setup-vcam.sh
```

---

## CLI Reference

```bash
deskpulse status                                  # Show connection status, LAN IPs & token
deskpulse settings                                # Open Web settings & live phone preview
deskpulse launch                                  # Wake and launch phone dashboard via ADB
deskpulse mode <auto|usb|wifi|off>                # Switch connection mode
deskpulse preset <minimal|industrial|eva|matrix>  # Apply one-click style preset
deskpulse skin <0|1|2|3>                          # Switch skin (0..3)
deskpulse font <0|1|2>                            # Switch font (0=Default, 1=EVA, 2=Industrial)
deskpulse light <0|1|2>                           # Switch theme (0=Standard, 1=Eye-care, 2=Night)
deskpulse page <0|1|2>                            # Switch dashboard page
deskpulse camera <on|off|front|back>              # Control virtual camera stream
deskpulse mic-gain <0.5..6.0>                     # Adjust soft-limited mic gain (default 2.5x)
deskpulse notify-test [title] [body]              # Push a test notification to the phone
deskpulse rotate <off | min sec>                  # Configure timed auto page rotation
deskpulse city <name>                             # Search city and update weather/AQI coordinates
deskpulse token [show|rotate]                     # Show or rotate 32-hex pairing token
deskpulse quit                                    # Gracefully stop daemon
```

---

## License

- Code: [MIT License](LICENSE)
- Bundled fonts: **SIL Open Font License 1.1** ([OFL.txt](android/app/src/main/assets/fonts/OFL.txt))
