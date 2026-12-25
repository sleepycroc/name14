#!/usr/bin/env bash
# Starts name14-fakepush and name14d if they are not running. Arguments after -- go to name14d.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

if (($# > 0)); then
	[[ $1 == -- ]] || die "usage: up.sh [-- NAME14D_ARGS...]"
	shift
fi
require_env
umask 077

require_free_port() {
	local owner
	if owner=$(listeners "$1"); then
		printf '%s\n' "$owner" >&2
		die "port $1 is in use; stop that process or set $2 before sourcing env.sh"
	fi
}

start() {
	local name=$1
	shift
	nohup "$RUN_TMP/bin/$name" "$@" >>"$RUN_TMP/$name.log" 2>&1 </dev/null &
	printf '%s\n' "$!" >"$RUN_TMP/$name.pid"
}

require_alive() {
	server_pid "$1" >/dev/null && return
	tail -n 5 "$RUN_TMP/$1.log" >&2
	die "$1 exited; see $RUN_TMP/$1.log"
}

fakepush_ready() {
	require_alive name14-fakepush
	listeners "$NAME14_FAKEPUSH_PORT" >/dev/null
}

daemon_ready() {
	require_alive name14d
	"$RUN_TMP/bin/name14" status >/dev/null 2>&1
}

# Throwaway keys: fakepush checks no signatures, but the daemon refuses a push.json without valid keys.
write_push_config() {
	local url=https://127.0.0.1:$NAME14_FAKEPUSH_PORT
	openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$NAME14_HOME/apns.p8" 2>/dev/null
	openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$RUN_TMP/fcm.pem" 2>/dev/null
	jq -n --rawfile key "$RUN_TMP/fcm.pem" --arg url "$url" '{
		client_email: "push@name14-qa.iam.gserviceaccount.com", private_key_id: "qa",
		private_key: $key, token_uri: "\($url)/token"
	}' >"$NAME14_HOME/service-account.json"
	jq -n --arg url "$url" '{
		apns: {
			keyPath: "apns.p8", keyId: "QAKEY00001", teamId: "QATEAM0001",
			topic: "com.sleepycroc.name14", environment: "sandbox", baseURL: $url
		},
		fcm: {
			serviceAccountPath: "service-account.json", projectId: "name14-qa",
			android: {apiKey: "qa-api-key", appId: "1:123456789012:android:abcdef0123456789", senderId: "123456789012"},
			baseURL: $url, tokenURL: "\($url)/token"
		}
	}' >"$NAME14_HOME/push.json"
}

if pid=$(server_pid name14-fakepush); then
	note "name14-fakepush is already running (PID $pid)"
else
	require_free_port "$NAME14_FAKEPUSH_PORT" NAME14_FAKEPUSH_PORT
	start name14-fakepush --addr "127.0.0.1:$NAME14_FAKEPUSH_PORT" \
		--record "$RUN_TMP/fakepush.jsonl" --cert-out "$RUN_TMP/fakepush.pem"
	wait_for 10 name14-fakepush fakepush_ready
	note "started name14-fakepush (PID $(server_pid name14-fakepush)), recording to $RUN_TMP/fakepush.jsonl"
fi

if pid=$(server_pid name14d); then
	(($# == 0)) || die "name14d is already running (PID $pid); run 'down.sh --daemon' before starting it with other options"
	note "name14d is already running (PID $pid)"
	exit
fi
require_free_port "$NAME14_PORT" NAME14_PORT
[[ -f $NAME14_HOME/push.json ]] || write_push_config

usage=$("$RUN_TMP/bin/name14" 2>&1 || true)
if [[ $usage == *install-adapter* ]]; then
	"$RUN_TMP/bin/name14" install-adapter dori-dock \
		--bin "$RUN_TMP/bin/name14-adapter-dori-dock" --dori-dock-home "$DORI_DOCK_HOME" >&2
else
	note "skipped the adapter manifest: this build has no 'name14 install-adapter'"
fi

export NAME14_DEV_PUSH_CA=$RUN_TMP/fakepush.pem
start name14d --home "$NAME14_HOME" --port "$NAME14_PORT" "$@"
wait_for 20 name14d daemon_ready
note "started name14d (PID $(server_pid name14d)); log $RUN_TMP/name14d.log"
listeners "$NAME14_PORT" >&2
