#!/usr/bin/env bash
# Plays the Dori lead for a test profile: replies through dori-dock, and writes the lane registry and
# reports in the format that dori-dock's DoriStateReader reads.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage() {
	cat >&2 <<'EOF'
usage: fake-dori.sh [--dori qa|qa2] COMMAND
  reply THREAD TEXT
  waiting THREAD
  done THREAD [TEXT]
  lane-report THREAD LANE_KEY milestone|blocker|question|halted|done TEXT
  evidence THREAD LANE_KEY URL_OR_PATH
EOF
	exit 64
}

dori=qa
if [[ ${1:-} == --dori ]]; then
	dori=${2:-}
	[[ $dori == qa || $dori == qa2 ]] || usage
	shift 2
fi
(($# >= 2)) || usage
command=$1
thread=${2#dock:}
shift 2
require_env
lanes=$RUN_TMP/dori/$dori/state/lanes

dock() { "$DORI_DOCK_BIN" "$@"; }

# Milliseconds matter: dori-dock links a thread to its most recently opened lane.
now() {
	jq -nr '(now * 1000 | floor) as $ms
		| "\($ms / 1000 | floor | strftime("%Y-%m-%dT%H:%M:%S")).\("00\($ms % 1000)"[-3:])Z"'
}

require_lane_key() {
	[[ $1 =~ ^[a-z0-9][a-z0-9._-]{1,60}$ ]] || die "invalid lane key '$1'"
}

# update_lane KEY [EVIDENCE] opens the lane if needed and records EVIDENCE as its claim.
update_lane() {
	local key=$1 evidence=${2:-} file=$lanes/$1.json owner
	if [[ -f $file ]]; then
		owner=$(jq -r .thread "$file")
		[[ $owner == "dock:$thread" ]] || die "lane $key belongs to $owner"
	fi
	{ if [[ -f $file ]]; then cat "$file"; else echo null; fi; } |
		jq --arg key "$key" --arg thread "dock:$thread" --arg at "$(now)" --arg evidence "$evidence" '
			. // {
				key: $key, title: "QA lane \($key)", thread: $thread, session: "qa-\($key)",
				openedAt: $at, closedAt: null, status: "working",
				history: [{at: $at, status: "working", note: "opened"}]
			}
			| if $evidence == "" then . else
				.claim = {evidence: $evidence} | .status = "done-claimed"
				| .history += [{at: $at, status: "done-claimed", note: "claimed"}]
			end' >"$file.new"
	mv "$file.new" "$file"
}

lane_report() {
	local key=$1 kind=$2 text=$3
	require_lane_key "$key"
	case $kind in
	milestone | blocker | question | halted | done) ;;
	*) usage ;;
	esac
	[[ $text == *[![:space:]]* ]] || die "the report text must not be empty"
	update_lane "$key"
	mkdir -p "$lanes/$key"
	jq -nc --arg key "$key" --arg at "$(now)" --arg kind "$kind" --arg text "$text" \
		'{key: $key, type: "report", at: $at, kind: $kind, text: $text}' >>"$lanes/$key/reports.jsonl"
}

linked_lane() {
	dock api threads --dori "$dori" | jq -r --arg id "$thread" '.threads[] | select(.id == $id) | .laneKey // empty'
}

case $command:$# in
reply:1)
	dock reply --dori "$dori" --thread "$thread" --text "$1"
	;;
waiting:0)
	# dori-dock takes the status of a linked thread from the last lane report, not from replies.
	lane=$(linked_lane)
	if [[ -n $lane ]]; then
		lane_report "$lane" question "Which option should I take?"
	else
		dock reply --dori "$dori" --thread "$thread" --text "Which option should I take?"
	fi
	;;
done:0 | done:1)
	lane=$(linked_lane)
	[[ -z $lane ]] || lane_report "$lane" "done" "Lane finished"
	dock "done" --dori "$dori" --thread "$thread" ${1:+--text "$1"}
	;;
lane-report:3)
	lane_report "$1" "$2" "$3"
	;;
evidence:2)
	require_lane_key "$1"
	[[ -n $2 ]] || die "the evidence must not be empty"
	update_lane "$1" "$2"
	;;
*) usage ;;
esac
