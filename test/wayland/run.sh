#!/usr/bin/env bash
# Starts a real desktop without a screen and lets Actilo control it.
#   test/wayland/run.sh gnome|kde OUTPUT_FOLDER
# It uses a home and a runtime folder of its own, so it does not touch the
# settings of the user. The packages for GNOME are in .github/workflows/gnome.yml.
# KDE needs kwin-wayland, kwin-common, qt6-wayland and xdg-desktop-portal-kde in
# place of the GNOME ones, and a graphics card, because KWin does not share a
# screen that it draws without one. A virtual card will do: sudo modprobe vgem.
set -euo pipefail

if [ "${ACTILO_TEST_INSIDE:-}" != 1 ]; then
  case "${1:-}" in
    gnome) session=(XDG_CURRENT_DESKTOP=GNOME) ;;
    # Without KDE_SESSION_VERSION, because Qt would look for the Plasma theme and
    # crash where only KWin is installed. Qt apps must not call the portal: the
    # first would start it before there is a screen, without screen control.
    kde) session=(XDG_CURRENT_DESKTOP=KDE QT_NO_XDG_DESKTOP_PORTAL=1 KWIN_WAYLAND_NO_PERMISSION_CHECKS=1 QT_QUICK_BACKEND=software) ;;
    *) echo "usage: run.sh gnome|kde OUTPUT_FOLDER"; exit 2 ;;
  esac
  OUT="$(mkdir -p "${2:?usage: run.sh gnome|kde OUTPUT_FOLDER}" && cd "$2" && pwd)"
  ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
  WORK="$(mktemp -d)"
  trap 'fusermount3 -uq "$WORK/run/doc" || true; rm -rf "$WORK" 2>/dev/null || true' EXIT
  (cd "$ROOT" && go test -c -o "$WORK/driver.test" ./internal/driver)
  mkdir -m 700 "$WORK/home" "$WORK/run"
  env -u DISPLAY -u WAYLAND_DISPLAY -u DBUS_SESSION_BUS_ADDRESS \
    HOME="$WORK/home" XDG_RUNTIME_DIR="$WORK/run" XDG_CONFIG_HOME="$WORK/home/.config" \
    "${session[@]}" XDG_SESSION_TYPE=wayland WAYLAND_DISPLAY=wayland-0 \
    LIBGL_ALWAYS_SOFTWARE=1 GDK_BACKEND=wayland NO_AT_BRIDGE=0 QT_LINUX_ACCESSIBILITY_ALWAYS_ON=1 QT_FORCE_STDERR_LOGGING=1 QT_LOGGING_RULES="xdp-kde*.debug=true;kwin_screencast*.debug=true;kwin_fakeinput*.debug=true" \
    ACTILO_HOME="$WORK/home/.actilo" ACTILO_TEST_INSIDE=1 OUT="$OUT" ROOT="$ROOT" WORK="$WORK" \
    dbus-run-session -- bash "$ROOT/test/wayland/run.sh" "$1"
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

dbus-update-activation-environment --all
# Older versions of GNOME keep this switch off, and then apps show no controls.
gsettings set org.gnome.desktop.interface toolkit-accessibility true || true
start bus dbus-monitor --session "path_namespace='/org/gnome/Mutter/RemoteDesktop'" "path_namespace='/org/gnome/Mutter/ScreenCast'" \
  "interface='org.freedesktop.impl.portal.RemoteDesktop'" "interface='org.freedesktop.impl.portal.Clipboard'"
start pipewire pipewire
start wireplumber wireplumber

if [ "$1" = gnome ]; then
  gsettings set org.gnome.shell welcome-dialog-last-shown-version 999
  gsettings set org.gnome.desktop.session idle-delay 0
  gsettings set org.gnome.desktop.interface enable-animations false
  gnome-shell --version
  start shell gnome-shell --wayland --headless --virtual-monitor 1280x800 --wayland-display wayland-0
  until_true 40 "GNOME Shell" grep -q "GNOME Shell started" "$OUT/shell.log"
else
  QT_QPA_PLATFORM=offscreen kwin_wayland --version
  # KWin draws with the graphics card by default, and there may be none here.
  start shell env -u WAYLAND_DISPLAY \
    kwin_wayland --virtual --width 1280 --height 800 --socket wayland-0 --no-lockscreen
fi
until_true 40 "desktop" test -S "$XDG_RUNTIME_DIR/wayland-0"

export ACTILO_TEST_EVENTS="$OUT/events.txt" ACTILO_TEST_DIALOGS="$OUT/dialogs.txt"
: > "$ACTILO_TEST_EVENTS"; : > "$ACTILO_TEST_DIALOGS"
start window python3 "$ROOT/test/wayland/window.py" "$ACTILO_TEST_EVENTS"
start allow python3 "$ROOT/test/wayland/allow.py" "$ACTILO_TEST_DIALOGS"
sleep 3
# GNOME starts with its overview, where no window has the keyboard. It opens at
# some point during the start, so close it until it stays closed.
overview() {
  gdbus call --session --dest org.gnome.Shell --object-path /org/gnome/Shell \
    --method "org.freedesktop.DBus.Properties.$1" org.gnome.Shell OverviewActive "${@:2}"
}
closed() { overview Set "<false>" && sleep 1.5 && overview Get | grep -q false; }
[ "$1" = kde ] || until_true 20 "closed overview" closed

cd "$ROOT/internal/driver"
ACTILO_TEST_WAYLAND="$OUT" "$WORK/driver.test" -test.run '^TestWaylandOnARealDesktop$' -test.v -test.timeout 150s
