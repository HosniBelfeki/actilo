#!/usr/bin/env bash
# Starts a real GNOME desktop without a screen and lets Actilo control it.
#   test/gnome/run.sh OUTPUT_FOLDER
# Needs the packages listed in .github/workflows/gnome.yml. It uses a home and
# a runtime folder of its own, so it does not touch the settings of the user.
set -euo pipefail

if [ "${ACTILO_GNOME_INSIDE:-}" != 1 ]; then
  OUT="$(mkdir -p "${1:?usage: run.sh OUTPUT_FOLDER}" && cd "$1" && pwd)"
  ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
  WORK="$(mktemp -d)"
  trap 'fusermount3 -uq "$WORK/run/doc" || true; rm -rf "$WORK"' EXIT
  (cd "$ROOT" && go test -c -o "$WORK/driver.test" ./internal/driver)
  mkdir -m 700 "$WORK/home" "$WORK/run"
  env -u DISPLAY -u WAYLAND_DISPLAY -u DBUS_SESSION_BUS_ADDRESS \
    HOME="$WORK/home" XDG_RUNTIME_DIR="$WORK/run" XDG_CONFIG_HOME="$WORK/home/.config" \
    XDG_CURRENT_DESKTOP=GNOME XDG_SESSION_TYPE=wayland WAYLAND_DISPLAY=wayland-0 \
    LIBGL_ALWAYS_SOFTWARE=1 GDK_BACKEND=wayland NO_AT_BRIDGE=0 \
    ACTILO_HOME="$WORK/home/.actilo" ACTILO_GNOME_INSIDE=1 OUT="$OUT" ROOT="$ROOT" WORK="$WORK" \
    dbus-run-session -- bash "$ROOT/test/gnome/run.sh"
  exit
fi

PIDS=()
start() { # start NAME COMMAND...
  local name="$1"; shift
  "$@" > "$OUT/$name.log" 2>&1 &
  PIDS+=($!)
}
trap 'kill "${PIDS[@]}" 2>/dev/null || true' EXIT
until_true() { # until_true SECONDS WHAT COMMAND...
  local end=$((SECONDS + $1)) what="$2"; shift 2
  until "$@" > /dev/null 2>&1; do
    [ $SECONDS -lt $end ] || { echo "no $what in time"; tail -n 30 "$OUT"/*.log; exit 1; }
    sleep 0.3
  done
}

gsettings set org.gnome.shell welcome-dialog-last-shown-version 999
gsettings set org.gnome.desktop.session idle-delay 0
gsettings set org.gnome.desktop.interface toolkit-accessibility true
gsettings set org.gnome.desktop.interface enable-animations false
dbus-update-activation-environment --all

start mutter dbus-monitor --session "path_namespace='/org/gnome/Mutter/RemoteDesktop'" "path_namespace='/org/gnome/Mutter/ScreenCast'" "interface='org.freedesktop.impl.portal.RemoteDesktop'"
start pipewire pipewire
start wireplumber wireplumber
start shell gnome-shell --wayland --headless --virtual-monitor 1280x800 --wayland-display wayland-0
gnome-shell --version
until_true 40 "desktop" test -S "$XDG_RUNTIME_DIR/wayland-0"
until_true 40 "GNOME Shell" grep -q "GNOME Shell started" "$OUT/shell.log"

export ACTILO_TEST_EVENTS="$OUT/events.txt" ACTILO_TEST_DIALOGS="$OUT/dialogs.txt"
: > "$ACTILO_TEST_EVENTS"; : > "$ACTILO_TEST_DIALOGS"
start window python3 "$ROOT/test/gnome/window.py" "$ACTILO_TEST_EVENTS"
start allow python3 "$ROOT/test/gnome/allow.py" "$ACTILO_TEST_DIALOGS"
sleep 3
# GNOME starts with its overview, where no window has the keyboard. It opens at
# some point during the start, so close it until it stays closed.
overview() {
  gdbus call --session --dest org.gnome.Shell --object-path /org/gnome/Shell \
    --method "org.freedesktop.DBus.Properties.$1" org.gnome.Shell OverviewActive "${@:2}"
}
closed() { overview Set "<false>" && sleep 1.5 && overview Get | grep -q false; }
until_true 20 "closed overview" closed

cd "$ROOT/internal/driver"
ACTILO_TEST_WAYLAND="$OUT" "$WORK/driver.test" -test.run '^TestWaylandOnARealDesktop$' -test.v -test.timeout 150s
