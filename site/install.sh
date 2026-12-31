#!/bin/sh
# Installs the latest Actilo on Linux and macOS:
#   curl -fsSL https://actilo.github.io/install.sh | sh
#
# It downloads the package from the GitHub release and compares its SHA-256
# with the one GitHub publishes. On Linux, your package manager installs it and
# asks for your password.
set -eu

fail() { echo "actilo: $*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

main() {
	have curl || fail "curl is needed"
	os=$(uname -s)
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "there is no package for this processor ($(uname -m))" ;;
	esac
	case $os in
	Darwin) end=-macOS-universal.dmg ;;
	Linux)
		if have apt-get; then
			end=_$arch.deb
		elif have dnf || have zypper; then
			end=_$arch.rpm
		else
			fail "no apt, dnf or zypper here. See https://github.com/HosniBelfeki/actilo#quick-start"
		fi
		;;
	*) fail "use install.ps1 on Windows" ;;
	esac

	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 1' INT TERM
	curl -fsSL -H 'User-Agent: Actilo-install' -o "$tmp/release.json" \
		https://api.github.com/repos/HosniBelfeki/actilo/releases/latest ||
		fail "GitHub did not answer. Try again in a few minutes"

	# One field per line, so the checksum and the address that follow a name
	# belong to that file.
	tr ',{}' '\n\n\n' <"$tmp/release.json" | sed -n \
		-e 's/^[[:space:]]*"name": *"\([^"]*\)".*/name \1/p' \
		-e 's/^[[:space:]]*"digest": *"\([^"]*\)".*/digest \1/p' \
		-e 's/^[[:space:]]*"browser_download_url": *"\([^"]*\)".*/browser_download_url \1/p' >"$tmp/fields"
	found=$(awk -v end="$end" '
		$1 == "name" { on = (length($2) > length(end) && substr($2, length($2) - length(end) + 1) == end); if (on) name = $2 }
		on && $1 == "digest" { sum = $2 }
		on && $1 == "browser_download_url" { url = $2 }
		END { if (name && sum && url) print name, sum, url }' "$tmp/fields")
	[ -n "$found" ] || fail "the latest release has no package ending in $end"
	# shellcheck disable=SC2086
	set -- $found
	name=$1 sum=${2#sha256:} url=$3
	case $url in https://github.com/HosniBelfeki/actilo/releases/download/*) ;; *) fail "unexpected address: $url" ;; esac

	echo "Downloading $name"
	curl -fL --progress-bar -o "$tmp/$name" "$url"
	if have sha256sum; then got=$(sha256sum "$tmp/$name"); else got=$(shasum -a 256 "$tmp/$name"); fi
	[ "${got%% *}" = "$sum" ] || fail "the download does not match its checksum, so it was not installed"

	case $end in
	*.dmg) install_mac "$tmp/$name" ;;
	*.deb)
		chmod 755 "$tmp" # apt reads the file as its own user
		as_root apt-get install -y "$tmp/$name"
		;;
	*.rpm)
		if have dnf; then
			as_root dnf install -y "$tmp/$name"
		else
			as_root zypper --non-interactive install --allow-unsigned-rpm "$tmp/$name"
		fi
		;;
	esac

	echo
	echo "Actilo is installed. Start it with: actilo pilot"
	echo "Use it from Claude Code: actilo connect claude-code"
}

as_root() {
	if [ "$(id -u)" = 0 ]; then "$@"; else
		have sudo || fail "sudo is needed to install the package"
		sudo "$@"
	fi
}

install_mac() {
	apps=/Applications
	[ -w "$apps" ] || { apps=$HOME/Applications && mkdir -p "$apps"; }
	mkdir "$tmp/disk"
	hdiutil attach -quiet -nobrowse -readonly -mountpoint "$tmp/disk" "$1"
	if ! { rm -rf "$apps/Actilo.app" && cp -R "$tmp/disk/Actilo.app" "$apps/"; }; then
		hdiutil detach -quiet "$tmp/disk" || true
		fail "could not copy Actilo to $apps"
	fi
	hdiutil detach -quiet "$tmp/disk"
	bin=$HOME/.local/bin
	mkdir -p "$bin"
	ln -sf "$apps/Actilo.app/Contents/MacOS/actilo" "$bin/actilo"
	case :$PATH: in *":$bin:"*) ;; *) echo "Add $bin to your PATH to use actilo in the terminal." ;; esac
}

main
