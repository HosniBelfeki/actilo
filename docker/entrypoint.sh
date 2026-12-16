#!/usr/bin/env bash
set -euo pipefail

export DISPLAY="${DISPLAY:-:99}"
SCREEN_GEOMETRY="${ACTILO_SCREEN_GEOMETRY:-1280x720x24}"

if [ "${ACTILO_DRIVER:-auto}" = "x11" ] || [ "${ACTILO_DRIVER:-auto}" = "auto" ]; then
  Xvfb "$DISPLAY" -screen 0 "$SCREEN_GEOMETRY" -ac +extension RANDR >/tmp/xvfb.log 2>&1 &
  XVFB_PID=$!
  trap 'kill "$XVFB_PID" 2>/dev/null || true' EXIT

  # Wait briefly for Xvfb socket to become ready
  for _ in $(seq 1 30); do
    if xdpyinfo -display "$DISPLAY" >/dev/null 2>&1; then
      break
    fi
    sleep 0.1
  done

  openbox >/tmp/openbox.log 2>&1 &
  sleep 0.3

  # Launch a crisp lightweight app in the virtual desktop so X11 screenshots show live windows immediately
  if [ "${ACTILO_SANDBOX_DEMO_APP:-1}" = "1" ]; then
    xcalc >/tmp/xcalc.log 2>&1 &
    xterm -title "Actilo X11 Sandbox" -fa "DejaVu Sans Mono" -fs 11 -e "echo 'Actilo X11 Sandbox Ready on $DISPLAY'; exec bash" >/tmp/xterm.log 2>&1 &
  fi
fi

exec actilo "$@"
