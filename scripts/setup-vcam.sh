#!/usr/bin/env bash
# Load v4l2loopback kernel module so DeskPulse phone camera appears as a native Linux webcam (/dev/videoX)
# usable in Chrome, Edge, OBS, Zoom, WeChat, etc.
set -euo pipefail

if ls /sys/class/video4linux/video*/name 2>/dev/null | xargs -r grep -qi 'deskpulse\|loopback'; then
  echo "Virtual webcam device already present:"
  for d in /sys/class/video4linux/video*; do
    echo "  /dev/$(basename "$d"): $(cat "$d/name" 2>/dev/null)"
  done
  exit 0
fi

echo "Loading v4l2loopback kernel module (requires sudo)..."
sudo modprobe v4l2loopback exclusive_caps=1 card_label="DeskPulse Camera"

for d in /sys/class/video4linux/video*; do
  echo "  /dev/$(basename "$d"): $(cat "$d/name" 2>/dev/null)"
done
echo "Done! Turn on Camera from DeskPulse on your phone to stream into this webcam."
