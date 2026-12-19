#!/bin/sh
# Run bouncebox as a LaunchAgent (starts at login, restarts if it dies).
#
#   scripts/launchd.sh install     build, install the plist, (re)start
#   scripts/launchd.sh uninstall   stop and remove the plist and binary
#   scripts/launchd.sh status      launchd's view plus the end of the log
#
# Install again after changing the code: it rebuilds and restarts. State,
# config and catalog in ~/Library/Application Support/bouncebox are kept.
set -eu

label=local.bouncebox
domain="gui/$(id -u)"
support="$HOME/Library/Application Support/bouncebox"
bin="$support/bin/bouncebox"
plist="$HOME/Library/LaunchAgents/$label.plist"
log="$HOME/Library/Logs/bouncebox.log"
repo=$(cd "$(dirname "$0")/.." && pwd)

loaded() { launchctl print "$domain/$label" >/dev/null 2>&1; }

stop() {
	loaded || return 0
	launchctl bootout "$domain/$label" 2>/dev/null || true
	# bootout returns before the job is gone; bootstrap fails until it is.
	i=0
	while loaded; do
		i=$((i + 1))
		[ $i -le 50 ] || { echo "launchd still has $label after 10s" >&2; exit 1; }
		sleep 0.2
	done
}

case "${1:-}" in
install)
	if [ ! -f "$support/config.yaml" ]; then
		echo "no config at $support/config.yaml: copy config.example.yaml there and edit it" >&2
		exit 1
	fi
	mkdir -p "$support/bin" "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
	# Build next to the target and rename, so a running daemon is never left
	# with a half-written binary. The path stays fixed because macOS privacy
	# grants (if any are ever needed) are tied to it.
	(cd "$repo" && go build -o "$bin.new" .)
	mv "$bin.new" "$bin"
	stop
	sed -e "s|__BIN__|$bin|" -e "s|__LOG__|$log|" "$repo/scripts/$label.plist" >"$plist"
	plutil -lint -s "$plist"
	launchctl bootstrap "$domain" "$plist"
	echo "installed $label; logging to $log"
	echo "follow it with: tail -f ~/Library/Logs/bouncebox.log"
	;;
uninstall)
	stop
	rm -f "$plist" "$bin"
	echo "removed $label (state, config, catalog and log kept)"
	;;
status)
	if loaded; then
		launchctl print "$domain/$label" | grep -E '^	(state|pid|last exit code|runs) ='
	else
		echo "$label is not loaded"
	fi
	[ -f "$log" ] && { echo "--- $log"; tail -n 20 "$log"; }
	;;
*)
	echo "usage: $0 install|uninstall|status" >&2
	exit 2
	;;
esac
