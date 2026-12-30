#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN_DIR="${HOME}/.local/bin"
UNIT_DIR="${HOME}/.config/systemd/user"
APP_DIR="${HOME}/.local/share/applications"

echo "==> Building DeskPulse Go daemon..."
mkdir -p "$BIN_DIR" "$UNIT_DIR" "$APP_DIR"
(cd "$ROOT/daemon" && go build -o "$BIN_DIR/deskpulse" ./cmd/deskpulse)

echo "==> Installing desktop entry..."
sed "s|%h|${HOME}|g" "$ROOT/scripts/deskpulse.desktop" > "$APP_DIR/deskpulse.desktop"

echo "==> Installing systemd user service..."
cp "$ROOT/scripts/deskpulse.service" "$UNIT_DIR/deskpulse.service"
systemctl --user daemon-reload
systemctl --user enable --now deskpulse.service

if command -v kpackagetool6 >/dev/null 2>&1; then
  echo "==> Installing KDE Plasma 6 Plasmoid..."
  if kpackagetool6 --type Plasma/Applet --show io.github.deskpulse.plasmoid >/dev/null 2>&1; then
    kpackagetool6 --type Plasma/Applet --upgrade "$ROOT/kde-plasmoid"
  else
    kpackagetool6 --type Plasma/Applet --install "$ROOT/kde-plasmoid"
  fi
else
  echo "==> kpackagetool6 not found; skipping KDE Plasmoid install."
fi

echo ""
echo "DeskPulse installed successfully!"
echo "  System tray:  Look for the DeskPulse icon in your system tray"
echo "  Settings UI:  deskpulse settings (or open DeskPulse from app menu)"
echo "  Check status: deskpulse status"
echo "  Wake phone:   deskpulse launch"
echo "  Set city:     deskpulse city 成都"
