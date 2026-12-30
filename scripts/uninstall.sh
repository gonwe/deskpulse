#!/usr/bin/env bash
set -euo pipefail

systemctl --user disable --now deskpulse.service 2>/dev/null || true
rm -f "${HOME}/.config/systemd/user/deskpulse.service"
systemctl --user daemon-reload || true
rm -f "${HOME}/.local/bin/deskpulse"
rm -f "${HOME}/.local/share/applications/deskpulse.desktop"

if command -v kpackagetool6 >/dev/null 2>&1; then
  kpackagetool6 --type Plasma/Applet --remove io.github.deskpulse.plasmoid 2>/dev/null || true
fi

echo "DeskPulse uninstalled (user config at ~/.config/deskpulse was preserved)."
