# shellcheck shell=bash
# Shared functions for the scripts in this directory. Source it; do not run it.
set -euo pipefail

run_marker=.name14-qa

note() { printf 'qa: %s\n' "$*" >&2; }

die() {
	note "error: $*"
	exit 1
}

# wait_for SECONDS WHAT COMMAND... polls until COMMAND succeeds and fails at the deadline.
wait_for() {
	local deadline=$((SECONDS + $1)) what=$2
	shift 2
	until "$@"; do
		((SECONDS < deadline)) || die "timed out waiting for $what"
		sleep 0.2
	done
}

# refuse_real_home PATH fails when the absolute PATH is, or lies under, a directory holding real data.
refuse_real_home() {
	local dir=$1 real
	[[ $dir == /* ]] || die "$1 is not an absolute path"
	while [[ $dir != / ]]; do
		for real in "$HOME/.dori-dock" "$HOME/.dori" "$HOME/Library/Application Support/name14"; do
			if [[ $dir == "$real" || $dir -ef $real ]]; then
				die "$1 is inside $real, which holds real data"
			fi
		done
		dir=$(dirname "$dir")
	done
}

require_env() {
	[[ -n ${RUN_TMP:-} && -f ${RUN_TMP:-}/$run_marker ]] || die "run 'source scripts/qa/env.sh' first"
	[[ ${DORI_DOCK_HOME:-} == "$RUN_TMP/dd" && ${NAME14_HOME:-} == "$RUN_TMP/n14" ]] ||
		die "DORI_DOCK_HOME and NAME14_HOME must be the ones env.sh set"
	refuse_real_home "$(cd "$DORI_DOCK_HOME" && pwd -P)"
	refuse_real_home "$(cd "$NAME14_HOME" && pwd -P)"
}

gone() { ! kill -0 "$1" 2>/dev/null; }

# recorded_pid NAME TEXT prints the PID in NAME.pid if that process is alive and its command line contains TEXT.
# The command line check keeps a recycled PID from being mistaken for ours.
recorded_pid() {
	local pid
	[[ -f $RUN_TMP/$1.pid ]] || return 1
	pid=$(<"$RUN_TMP/$1.pid")
	[[ $(ps -ww -o command= -p "$pid" 2>/dev/null) == *"$2"* ]] || return 1
	printf '%s\n' "$pid"
}

server_pid() { recorded_pid "$1" "$RUN_TMP/bin/$1"; }

listeners() { lsof -nP -iTCP:"$1" -sTCP:LISTEN 2>/dev/null; }
