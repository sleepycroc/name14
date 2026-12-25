#!/usr/bin/env bash
# Prepares RUN_TMP and prints the export lines that env.sh evaluates. Messages go to stderr.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)

created=
cleanup_failed_setup() {
	local status=$?
	if ((status != 0)) && [[ -n $created ]]; then rm -rf "$created"; fi
}
trap cleanup_failed_setup EXIT

# Nothing may be written above guard_run_dir except the new, empty directory.
run_tmp=${RUN_TMP:-}
for home in "DORI_DOCK_HOME=${DORI_DOCK_HOME:-}" "NAME14_HOME=${NAME14_HOME:-}"; do
	[[ -n ${home#*=} ]] || continue
	refuse_real_home "${home#*=}"
	case $home in
	"DORI_DOCK_HOME=$run_tmp/dd" | "NAME14_HOME=$run_tmp/n14") ;;
	*) die "$home does not belong to RUN_TMP; unset it" ;;
	esac
done
if [[ -n $run_tmp ]]; then
	refuse_real_home "$run_tmp"
fi
if [[ -n $run_tmp && -e $run_tmp ]]; then
	[[ -f $run_tmp/$run_marker ]] || die "RUN_TMP=$run_tmp was not created by this harness; unset it"
	run_tmp=$(resolve "$run_tmp")
else
	base=${TMPDIR:-/tmp}
	refuse_real_home "$base"
	created=$(mktemp -d "${base%/}/name14-qa.XXXXXX")
	run_tmp=$(resolve "$created")
fi
guard_run_dir "$run_tmp"
export RUN_TMP=$run_tmp DORI_DOCK_HOME=$run_tmp/dd NAME14_HOME=$run_tmp/n14

touch "$run_tmp/$run_marker"
mkdir -p "$run_tmp/dd" "$run_tmp/n14" "$run_tmp/bin"
chmod 700 "$run_tmp/n14"

for id in qa qa2; do
	mkdir -p "$run_tmp/dori/$id/state/lanes"
	if [[ ! -f $run_tmp/dori/$id/config.json ]]; then
		jq -n --arg dir "$run_tmp/dori/$id/state" '{stateDir: $dir}' >"$run_tmp/dori/$id/config.json"
	fi
done
if [[ ! -f $run_tmp/dd/settings.json ]]; then
	# The hotkey is Control-Option-Command-F12, so a test app never takes the owner's Option-Space.
	jq -n --arg dori "$run_tmp/dori" '
		def profile($id; $name): {
			id: $id, name: $name, workingDirectory: "\($dori)/\($id)",
			configPath: "\($dori)/\($id)/config.json", runtime: "hc", delivery: {type: "inboundFile"}
		};
		{
			profiles: [profile("qa"; "QA"), profile("qa2"; "QA 2")],
			selectedProfileId: "qa",
			hotkey: {keyCode: 111, modifiers: 6400},
			speechLocale: "ko-KR",
			voice: {speakReplies: false}
		}' >"$run_tmp/dd/settings.json"
fi

dock=${DORI_DOCK_BIN:-}
if [[ -z $dock ]]; then
	workspace=$(dirname "$(dirname "$(git -C "$repo_root" rev-parse --path-format=absolute --git-common-dir)")")
	for candidate in "$workspace/dori-dock-wt/72-json-api" "$workspace/dori-dock"; do
		if "$candidate/.build/debug/dori-dock" api version >/dev/null 2>&1; then
			dock=$candidate/.build/debug/dori-dock
			break
		fi
	done
	[[ -n $dock ]] || die "no dori-dock with the JSON API found; run 'swift build' in its checkout or set DORI_DOCK_BIN"
fi
"$dock" api version >/dev/null || die "$dock does not support 'dori-dock api'"

if server_pid name14d >/dev/null || server_pid name14-fakepush >/dev/null; then
	note "servers are running; keeping the binaries in $run_tmp/bin"
else
	"$repo_root/scripts/build.sh" "$run_tmp/bin" >&2
fi

print_export() { printf 'export %s=%q\n' "$1" "$2"; }
print_export RUN_TMP "$run_tmp"
print_export DORI_DOCK_HOME "$run_tmp/dd"
print_export DORI_DOCK_BIN "$dock"
print_export NAME14_HOME "$run_tmp/n14"
print_export NAME14_DEV 1
print_export NAME14_PORT "${NAME14_PORT:-7414}"
print_export NAME14_FAKEPUSH_PORT "${NAME14_FAKEPUSH_PORT:-7415}"

cat >&2 <<EOF
RUN_TMP               $run_tmp
DORI_DOCK_HOME        $run_tmp/dd (profiles qa, qa2)
DORI_DOCK_BIN         $dock
NAME14_HOME           $run_tmp/n14
binaries              $run_tmp/bin
name14d port          ${NAME14_PORT:-7414}
name14-fakepush port  ${NAME14_FAKEPUSH_PORT:-7415}
EOF
