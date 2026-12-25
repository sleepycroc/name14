#!/usr/bin/env bash
# Stops what this run started and prints a cleanup receipt. Exits non-zero if anything is left.
#   down.sh            servers, simulators, emulator and the directory on node1
#   down.sh --daemon   name14d only, to restart it
#   down.sh --purge    everything, then deletes RUN_TMP
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

qa_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
mode=${1:-}
[[ $# -le 1 && ($mode == "" || $mode == --daemon || $mode == --purge) ]] || die "usage: down.sh [--daemon | --purge]"
require_env

failed=0
receipt() { printf '%-5s %s\n' "$1" "$2"; }
fail() {
	receipt FAIL "$1"
	failed=1
}

descendants() {
	local child
	for child in $(pgrep -P "$1" || true); do
		printf '%s\n' "$child"
		descendants "$child"
	done
}

stop_server() {
	local name=$1 port=$2 pid children child
	if [[ ! -f $RUN_TMP/$name.pid ]]; then
		receipt skip "$name was not started"
		return
	fi
	if pid=$(server_pid "$name"); then
		children=$(descendants "$pid")
		kill "$pid"
		if ! (wait_for 10 "$name to stop" gone "$pid"); then
			fail "$name ignored SIGTERM; sent SIGKILL"
			kill -9 "$pid"
			wait_for 5 "$name to die" gone "$pid"
		fi
		receipt ok "$name PID $pid is gone (kill -0 fails)"
		for child in $children; do
			if (wait_for 5 "child $child of $name" gone "$child"); then
				receipt ok "$name child PID $child is gone"
			else
				fail "$name child PID $child is still running"
			fi
		done
	else
		receipt ok "$name had already exited"
	fi
	if listeners "$port"; then
		fail "port $port is still in use"
	else
		receipt ok "port $port is free"
	fi
	rm -f "$RUN_TMP/$name.pid"
}

stop_server name14d "$NAME14_PORT"
if [[ $mode != --daemon ]]; then
	stop_server name14-fakepush "$NAME14_FAKEPUSH_PORT"
	if "$qa_dir/sim.sh" stop-started; then
		receipt ok "no simulator or emulator started by this run is left"
	else
		fail "a simulator or emulator could not be stopped"
	fi
	if "$qa_dir/node1.sh" cleanup; then
		receipt ok "no directory from this run is left on node1"
	else
		fail "the directory on node1 could not be removed"
	fi
fi

if [[ $mode == --purge ]]; then
	if ((failed)); then
		receipt skip "kept $RUN_TMP because of the failures above"
	else
		rm -rf "$RUN_TMP"
		[[ ! -e $RUN_TMP ]] || die "could not delete $RUN_TMP"
		receipt ok "deleted $RUN_TMP"
	fi
fi
exit "$failed"
