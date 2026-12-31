#!/usr/bin/env bash
# Installs the DEB on this Ubuntu and the RPM in a Fedora container, and checks
# that the program starts, that its files are in place, and that every package
# it recommends exists there. The release workflow runs it on test builds.
#   packaging/linux/check-packages.sh DIST_FOLDER
set -euo pipefail

if [ "${1:-}" = --inside ]; then
  # Runs where the package is installed.
  actilo version
  actilo doctor > /tmp/doctor.txt || true
  grep -q "Desktop driver mock-sandbox is ready" /tmp/doctor.txt || { cat /tmp/doctor.txt; exit 1; }
  for f in /usr/share/applications/io.github.actilo.desktop /usr/share/doc/actilo/LICENSE \
    /usr/share/icons/hicolor/256x256/apps/actilo.png /usr/share/icons/hicolor/512x512/apps/actilo.png; do
    test -s "$f" || { echo "missing: $f"; exit 1; }
  done
  desktop-file-validate /usr/share/applications/io.github.actilo.desktop
  exit
fi

DIST="$(cd "${1:?usage: check-packages.sh DIST_FOLDER}" && pwd)"
HERE="$(cd "$(dirname "$0")" && pwd)"
one() { # one PATTERN: the only file that matches
  local files=("$DIST"/$1)
  [ "${#files[@]}" = 1 ] && [ -f "${files[0]}" ] || { echo "want one $1, got: ${files[*]}" >&2; exit 1; }
  echo "${files[0]}"
}
DEB="$(one '*_amd64.deb')" RPM="$(one '*_amd64.rpm')"
one '*_arm64.deb' > /dev/null
one '*_arm64.rpm' > /dev/null

echo "== DEB on $(. /etc/os-release && echo "$PRETTY_NAME")"
dpkg-deb --info "$DEB" | grep -E '^ (Package|Version|Architecture|Recommends|Installed-Size)'
sudo apt-get update -q > /dev/null
sudo apt-get install -yq --no-install-recommends desktop-file-utils "$DEB" > /dev/null
env -u DISPLAY -u WAYLAND_DISPLAY bash "$0" --inside
for name in $(dpkg-deb -f "$DEB" Recommends | tr ',|' '\n\n' | awk '{print $1}'); do
  [ -n "$(apt-cache policy "$name" | sed -n 's/^  Candidate: //p' | grep -v '(none)')" ] || { echo "not in Ubuntu: $name"; exit 1; }
  echo "in Ubuntu: $name"
done

echo "== RPM on Fedora"
docker run --rm -v "$RPM:/actilo.rpm:ro" -v "$HERE/check-packages.sh:/check.sh:ro" fedora:latest bash -euc '
  . /etc/os-release; echo "$PRETTY_NAME"
  rpm -qp --recommends /actilo.rpm > /recommends
  dnf install -yq --setopt=install_weak_deps=False desktop-file-utils /actilo.rpm > /dev/null
  bash /check.sh --inside
  while read -r name _; do
    [ -n "$(dnf repoquery -q --whatprovides "$name")" ] || { echo "not in Fedora: $name"; exit 1; }
    echo "in Fedora: $name"
  done < /recommends'
echo "both packages install and start"
