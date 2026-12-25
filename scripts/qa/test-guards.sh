#!/usr/bin/env bash
# Proves that the harness refuses real homes before it writes anything. HOME is a throwaway directory with stand-ins
# for the real homes, and Go and dori-dock are stubs, so nothing real is read, built or changed.
set -euo pipefail

qa_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/name14-guards.XXXXXX")
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT

home=$tmp/home
name14_home="$home/Library/Application Support/name14"
failed=0

mkdir -p "$tmp/bin"
printf '#!/bin/sh\nexit 0\n' >"$tmp/bin/go"
cp "$tmp/bin/go" "$tmp/bin/dori-dock"
chmod +x "$tmp/bin/go" "$tmp/bin/dori-dock"

# run_as_user [NAME=VALUE...] COMMAND... runs COMMAND with the throwaway HOME and none of the caller's QA variables.
run_as_user() {
	env -u RUN_TMP -u DORI_DOCK_HOME -u NAME14_HOME HOME="$home" TMPDIR="$tmp/runs" \
		PATH="$tmp/bin:$PATH" DORI_DOCK_BIN="$tmp/bin/dori-dock" "$@"
}

# new_case makes fresh stand-ins for the real homes and a finished run directory in $run.
new_case() {
	rm -rf "$home" "$tmp/runs" "$tmp/elsewhere"
	mkdir -p "$home/.dori-dock/qa" "$home/.dori/state/lanes" "$home/.dori-work/state" "$name14_home" "$tmp/runs" "$tmp/elsewhere"
	chmod 755 "$name14_home"
	echo '{"profiles": []}' >"$home/.dori-dock/settings.json"
	echo '{"stateDir": "~/.dori/state"}' >"$home/.dori/config.json"
	echo '{"stateDir": "~/.dori-work/state"}' >"$home/.dori-work/config.json"
	run_as_user "$qa_dir/setup.sh" >/dev/null 2>"$tmp/output" || {
		cat "$tmp/output" >&2
		exit 1
	}
	run=$(echo "$tmp"/runs/name14-qa.*)
}

# Everything except access times: names, types, modes, link counts, sizes, change times and contents.
snapshot() {
	find "$home" "$tmp/runs" "$tmp/elsewhere" -exec stat -f '%N %HT %p %l %z %Fc %Y' {} +
	find "$home" "$tmp/runs" "$tmp/elsewhere" -type f -exec cksum {} +
}

# refuses WHAT MESSAGE [NAME=VALUE...] COMMAND... expects COMMAND to fail with MESSAGE and to change nothing.
refuses() {
	local what=$1 message=$2 before problem=
	shift 2
	before=$(snapshot)
	if run_as_user "$@" >"$tmp/output" 2>&1; then problem='it was accepted'; fi
	grep -qF -- "$message" "$tmp/output" || problem="${problem:-it failed without the message: $message}"
	[[ $(snapshot) == "$before" ]] || problem="${problem:+$problem, and }something was written"
	report "$what" "$problem"
}

accepts() {
	local what=$1 problem=
	shift
	run_as_user "$@" >"$tmp/output" 2>&1 || problem='it was refused'
	report "$what" "$problem"
}

report() {
	if [[ -z $2 ]]; then
		printf 'ok    %s\n' "$1"
	else
		printf 'FAIL  %s: %s\n' "$1" "$2"
		sed 's/^/      /' "$tmp/output"
		failed=1
	fi
}

# relink PATH TARGET replaces PATH in the run directory with a link.
relink() {
	rm -rf "${run:?}/$1"
	ln -s "$2" "$run/$1"
}

edit_json() { jq "$2" "$run/$1" >"$tmp/edited" && cp "$tmp/edited" "$run/$1"; }

real='which holds real data'
outside='outside RUN_TMP'
setup=$qa_dir/setup.sh

new_case
accepts 'a new run' "$setup"
new_case
accepts 'a reused run' RUN_TMP="$run" DORI_DOCK_HOME="$run/dd" NAME14_HOME="$run/n14" "$setup"
new_case
accepts 'a new run after the old one was purged' \
	RUN_TMP="$tmp/runs/purged" DORI_DOCK_HOME="$tmp/runs/purged/dd" NAME14_HOME="$tmp/runs/purged/n14" "$setup"

new_case
relink n14 "$name14_home"
refuses 'n14 linked to the name14 home' "$real" RUN_TMP="$run" "$setup"
new_case
relink dd "$home/.dori-dock"
refuses 'dd linked to the dori-dock home' "$real" RUN_TMP="$run" "$setup"
new_case
ln -s "$home/.dori-dock" "$tmp/elsewhere/hop"
relink dd ../../elsewhere/hop
refuses 'dd linked to it through a relative link and a second one' "$real" RUN_TMP="$run" "$setup"
new_case
relink dori "$home/.dori"
refuses 'dori linked to a Dori directory' "$real" RUN_TMP="$run" "$setup"
new_case
relink dori/qa "$home/.dori"
refuses 'dori/qa linked to a Dori directory' "$real" RUN_TMP="$run" "$setup"
new_case
relink dori/qa2/config.json "$home/.dori-work/config.json"
refuses 'a config.json linked to a Dori config' "$real" RUN_TMP="$run" "$setup"
new_case
relink dori/qa/config.json "$home/.dori/new.json"
refuses 'a config.json linked to a missing file in a Dori directory' "$real" RUN_TMP="$run" "$setup"
new_case
rm "$run/dori/qa/config.json"
ln "$home/.dori/config.json" "$run/dori/qa/config.json"
refuses 'a config.json hard-linked to a Dori config' 'is a hard link' RUN_TMP="$run" "$setup"
new_case
relink dori/qa/state "$home/.dori/state"
refuses 'a state directory linked to a Dori state directory' "$real" RUN_TMP="$run" "$setup"
new_case
edit_json dori/qa/config.json ".stateDir = \"$home/.dori/state\""
refuses 'a stateDir in a Dori directory' "$real" RUN_TMP="$run" "$setup"
new_case
edit_json dd/settings.json ".profiles[1].configPath = \"$home/.dori-work/config.json\""
refuses 'a profile whose configPath is a Dori config' "$real" RUN_TMP="$run" "$setup"
new_case
relink bin/name14d "$name14_home/name14d"
refuses 'a program linked into the name14 home' "$real" RUN_TMP="$run" "$setup"

# A link to another place in the run is allowed, so what lies behind it needs the same checks.
new_case
mkdir "$run/profile"
relink dori/qa ../profile
accepts 'dori/qa linked to a directory in the run' RUN_TMP="$run" "$setup"
new_case
mkdir "$run/profile"
relink dori/qa ../profile
ln -s "$home/.dori-work/state" "$run/profile/state"
refuses 'dori/qa linked in the run, with its state linked to a Dori state directory' "$real" RUN_TMP="$run" "$setup"
new_case
mkdir -p "$run/profile/state"
relink dori/qa2 ../profile
ln -s "$home/.dori/state/lanes" "$run/profile/state/lanes"
refuses 'dori/qa2 linked in the run, with its lanes linked to Dori lanes' "$real" RUN_TMP="$run" "$setup"
new_case
mkdir "$run/hop"
ln -s "$run/hop" "$run/profile"
relink dori/qa ../profile
ln -s "$home/.dori/new" "$run/hop/state"
refuses 'dori/qa linked twice in the run, with its state linked to a missing Dori directory' "$real" RUN_TMP="$run" "$setup"
new_case
relink dori/qa/state/lanes "$home/.dori/state/lanes"
refuses 'a lanes directory linked to Dori lanes' "$real" RUN_TMP="$run" "$setup"
new_case
mkdir "$run/state"
ln -s "$home/.dori/state/lanes" "$run/state/lanes"
edit_json dori/qa/config.json ".stateDir = \"$run/state\""
refuses 'a stateDir elsewhere in the run, with its lanes linked to Dori lanes' "$real" RUN_TMP="$run" "$setup"
new_case
mkdir "$run/profile"
ln -s "$run/profile" "$run/dd/qa"
ln -s "$home/.dori-dock/qa" "$run/profile/attachments"
refuses 'dd/qa linked in the run, with its attachments linked to the dori-dock home' "$real" RUN_TMP="$run" "$setup"
new_case
mkdir "$run/profile"
relink dori/qa ../profile
ln -s "$tmp/elsewhere" "$run/profile/state"
refuses 'dori/qa linked in the run, with its state linked out of it' "$outside" RUN_TMP="$run" "$setup"

new_case
relink dd "$tmp/elsewhere"
refuses 'dd linked out of the run' "$outside" RUN_TMP="$run" "$setup"
new_case
edit_json dori/qa/config.json ".stateDir = \"$tmp/elsewhere\""
refuses 'a stateDir out of the run' "$outside" RUN_TMP="$run" "$setup"
new_case
edit_json dd/settings.json ".profiles[0].configPath = \"$run/../../elsewhere/config.json\""
refuses 'a configPath that leaves the run with ..' "$outside" RUN_TMP="$run" "$setup"

new_case
touch "$home/.dori-dock/.name14-qa"
ln -s "$home/.dori-dock" "$tmp/elsewhere/run"
refuses 'RUN_TMP linked to the dori-dock home' "$real" RUN_TMP="$tmp/elsewhere/run" "$setup"
new_case
refuses 'RUN_TMP in a Dori directory that does not exist yet' "$real" RUN_TMP="$home/.dori-new/run" "$setup"
new_case
refuses 'TMPDIR in a Dori directory' "$real" TMPDIR="$home/.dori" "$setup"
new_case
refuses 'DORI_DOCK_HOME set to the dori-dock home' "$real" DORI_DOCK_HOME="$home/.dori-dock" "$setup"
new_case
refuses 'NAME14_HOME set to the name14 home' "$real" NAME14_HOME="$name14_home" "$setup"
new_case
refuses 'DORI_DOCK_HOME set to another directory' 'does not belong to RUN_TMP' \
	RUN_TMP="$run" DORI_DOCK_HOME="$tmp/elsewhere" "$setup"

# The other scripts check the same places each time they run.
new_case
relink dori/qa "$home/.dori"
refuses 'fake-dori.sh after dori/qa was linked to a Dori directory' "$real" \
	RUN_TMP="$run" DORI_DOCK_HOME="$run/dd" NAME14_HOME="$run/n14" "$qa_dir/fake-dori.sh" lane-report t qa-lane milestone text
new_case
relink n14 "$name14_home"
refuses 'up.sh after n14 was linked to the name14 home' "$real" \
	RUN_TMP="$run" DORI_DOCK_HOME="$run/dd" NAME14_HOME="$run/n14" "$qa_dir/up.sh"

exit "$failed"
