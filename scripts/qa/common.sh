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

# resolve PATH prints where the absolute PATH really leads. It follows every link, even a dangling one, and
# accepts parts that do not exist yet, so a path can be checked before anything is written there.
resolve() {
	local rest=$1 path='' part links=0
	[[ $rest == /* ]] || die "'$1' is not an absolute path"
	while [[ -n $rest ]]; do
		part=${rest%%/*}
		if [[ $rest == */* ]]; then rest=${rest#*/}; else rest=''; fi
		case $part in
		'' | .) continue ;;
		..)
			path=${path%/*}
			continue
			;;
		esac
		if [[ -L $path/$part ]]; then
			((++links <= 40)) || die "too many links in $1"
			part=$(readlink "$path/$part") || die "cannot read the link $path/$part"
			rest=$part${rest:+/$rest}
			if [[ $part == /* ]]; then path=''; fi
		else
			path=$path/$part
		fi
	done
	printf '%s\n' "${path:-/}"
}

# refuse_real_home PATH fails when PATH is, or leads into, a directory holding real data.
refuse_real_home() {
	local dir home real
	dir=$(resolve "$1") || exit 1
	home=$(resolve "$HOME") || exit 1
	while [[ $dir != / ]]; do
		for real in "$home"/.dori* "$home/Library/Application Support/name14"; do
			# -ef also catches another spelling of the same directory, such as a different case.
			if [[ $dir == "$home"/.dori* || $dir == "$real" || $dir -ef $real ]]; then
				die "$1 leads into $dir, which holds real data"
			fi
		done
		dir=$(dirname "$dir")
	done
}

# What setup.sh creates, relative to RUN_TMP. The guard checks these lists, so a new directory or file belongs here.
setup_dirs=(dd n14 bin dori/qa/state/lanes dori/qa2/state/lanes)
setup_files=("$run_marker" dd/settings.json dori/qa/config.json dori/qa2/config.json)
# What the programs create later in places that a reused run could have replaced with a link.
program_paths=(dd/qa/attachments dd/qa2/attachments n14/adapters n14/blobs n14/outbox n14/tls n14/push.json)

# check_write RUN PATH prints where writing to PATH really ends up, and fails unless that is inside the run directory
# RUN and in no real home. Every destination goes through here before anything is written.
check_write() {
	local path
	refuse_real_home "$2"
	path=$(resolve "$2") || exit 1
	[[ $path == "$1"/* ]] || die "$2 leads to $path, outside RUN_TMP"
	printf '%s\n' "$path"
}

# check_links RUN DIR... applies check_write to every link in the directories, and to those in the directories they
# lead to: a harmless link to another place in the run can hide one that leaves it.
check_links() {
	local run=$1 dir link links target seen=$'\n'
	shift
	while (($#)); do
		dir=$(check_write "$run" "$1") || exit 1
		shift
		[[ -d $dir && $seen != *$'\n'"$dir"$'\n'* ]] || continue
		seen+=$dir$'\n'
		links=$(find "$dir" -type l) || die "cannot search $dir"
		while IFS= read -r link; do
			[[ -n $link ]] || continue
			target=$(check_write "$run" "$link") || exit 1
			set -- "$@" "$target"
		done <<<"$links"
	done
}

# guard_run_dir RUN checks every place the harness writes to, without writing. RUN must be a resolved path.
guard_run_dir() {
	local run=$1 path links paths state
	local configs=("$run/dori/qa/config.json" "$run/dori/qa2/config.json")
	local dirs=("$run/dd" "$run/n14" "$run/dori" "$run/bin")
	refuse_real_home "$run"

	for path in "${setup_dirs[@]}" "${setup_files[@]}" "${program_paths[@]}"; do
		check_write "$run" "$run/$path" >/dev/null
	done
	links=$(find "$run" -maxdepth 1 -type l) || die "cannot search $run"
	while IFS= read -r path; do
		[[ -z $path ]] || check_write "$run" "$path" >/dev/null
	done <<<"$links"

	if [[ -e $run/dd/settings.json ]]; then
		paths=$(jq -er '.profiles[].workingDirectory' "$run/dd/settings.json") || die "a profile has no workingDirectory"
		while IFS= read -r path; do dirs+=("$path"); done <<<"$paths"
		paths=$(jq -er '.profiles[].configPath' "$run/dd/settings.json") || die "a profile has no configPath"
		while IFS= read -r path; do
			check_write "$run" "$path" >/dev/null
			configs+=("$path")
		done <<<"$paths"
	fi
	for path in "${configs[@]}" "$run/dd/settings.json"; do
		[[ -e $path ]] || continue
		# A hard link has no target to resolve, but writing to it changes the other file too.
		[[ $(stat -L -f %l "$path") == 1 ]] || die "$path is a hard link to another file"
	done
	for path in "${configs[@]}"; do
		[[ -e $path ]] || continue
		state=$(jq -er .stateDir "$path") || die "cannot read stateDir in $path"
		check_write "$run" "$state/lanes" >/dev/null
		dirs+=("$state")
	done
	check_links "$run" "${dirs[@]}"
}

require_env() {
	[[ -n ${RUN_TMP:-} && -f ${RUN_TMP:-}/$run_marker ]] || die "run 'source scripts/qa/env.sh' first"
	[[ ${DORI_DOCK_HOME:-} == "$RUN_TMP/dd" && ${NAME14_HOME:-} == "$RUN_TMP/n14" ]] ||
		die "DORI_DOCK_HOME and NAME14_HOME must be the ones env.sh set"
	local run
	run=$(resolve "$RUN_TMP") || exit 1
	guard_run_dir "$run"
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
