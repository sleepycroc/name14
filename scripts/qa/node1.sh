#!/usr/bin/env bash
# Runs name14-devclient on the tailnet machine node1, which is not on the Mac's LAN.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
node=${QA_NODE:-node1}

usage() {
	cat >&2 <<'EOF'
usage: node1.sh COMMAND
  ping               tailscale ping -c 3 from this Mac
  run ARGS...        run name14-devclient ARGS on node1, copying it there first if needed; stdin is forwarded
  put FILE           copy FILE into that directory and print its path there, for send --attach
  cleanup            delete the directory on node1
EOF
	exit 64
}

remote() { ssh -o BatchMode=yes -o ConnectTimeout=15 "$node" "$@"; }

ping_node() {
	local output
	# tailscale ping exits non-zero when it has no direct path, even though the relay answered.
	output=$(tailscale ping -c 3 "$node" 2>&1 || true)
	printf '%s\n' "$output"
	[[ $output == *pong* ]] || die "$node did not answer"
}

# The recorded path goes into remote commands, including rm -rf, so it must be exactly what mktemp produces.
remote_dir() {
	local dir
	dir=$(<"$RUN_TMP/node1.dir")
	[[ $dir =~ ^/tmp/name14-qa\.[A-Za-z0-9]{10}$ ]] || die "unexpected remote directory '$dir'"
	printf '%s\n' "$dir"
}

prepare() {
	local dir
	[[ ! -f $RUN_TMP/node1.dir ]] || return 0
	(cd "$repo_root" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
		go build -trimpath -o "$RUN_TMP/bin/name14-devclient-linux-amd64" ./daemon/cmd/name14-devclient)
	remote mktemp -d /tmp/name14-qa.XXXXXXXXXX </dev/null >"$RUN_TMP/node1.dir.new"
	mv "$RUN_TMP/node1.dir.new" "$RUN_TMP/node1.dir"
	dir=$(remote_dir)
	scp -q -o BatchMode=yes -o ConnectTimeout=15 \
		"$RUN_TMP/bin/name14-devclient-linux-amd64" "$node:$dir/name14-devclient"
	note "copied name14-devclient to $node:$dir"
}

run() {
	local dir args
	prepare
	dir=$(remote_dir)
	printf -v args ' %q' "$@"
	remote "NAME14_DEV=1 NAME14_HOME=$dir $dir/name14-devclient$args"
}

put() {
	local dir name
	[[ -f $1 ]] || die "$1 is not a file"
	prepare
	dir=$(remote_dir)
	name=$(basename "$1")
	scp -q -o BatchMode=yes -o ConnectTimeout=15 "$1" "$node:$dir/$name"
	printf '%s\n' "$dir/$name"
}

cleanup() {
	local dir
	[[ -f $RUN_TMP/node1.dir ]] || return 0
	dir=$(remote_dir)
	remote "rm -rf $dir && test ! -e $dir"
	rm "$RUN_TMP/node1.dir"
	note "deleted $node:$dir"
}

(($# >= 1)) || usage
require_env
command=$1
shift
case $command in
ping) ping_node ;;
run)
	(($# >= 1)) || usage
	run "$@"
	;;
put)
	(($# == 1)) || usage
	put "$1"
	;;
cleanup) cleanup ;;
*) usage ;;
esac
