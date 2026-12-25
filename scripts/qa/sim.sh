#!/usr/bin/env bash
# Drives the iOS simulators and the Android emulator. Devices it starts are recorded in RUN_TMP for down.sh.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

app_id=com.sleepycroc.name14
avd=${QA_AVD:-tenchain_pixel}
emulator_port=${QA_EMULATOR_PORT:-5580}
sdk=${ANDROID_HOME:-$HOME/Library/Android/sdk}
export JAVA_HOME=/opt/homebrew/opt/openjdk@17

usage() {
	cat >&2 <<'EOF'
usage: sim.sh ios COMMAND DEVICE [ARGS]      DEVICE is pro, 17e or a UDID
  boot | shutdown | terminate
  install APP_DIR | launch [KEY=VALUE...] | screenshot PNG | push PAYLOAD_JSON
usage: sim.sh android COMMAND [ARGS]
  start | stop | launch | force-stop | kill | root | grant-notifications
  install APK | screenshot PNG | fcm DATA_JSON
usage: sim.sh stop-started
EOF
	exit 64
}

udid() {
	case $1 in
	pro) echo "${QA_IOS_PRO:-C9D0C93A-A89F-4A3E-84B5-1D95C46DB9EB}" ;;
	17e) echo "${QA_IOS_17E:-26903628-CA9B-48F4-8858-D368D07B08FE}" ;;
	*) echo "$1" ;;
	esac
}

ios_state() {
	xcrun simctl list devices --json | jq -er --arg id "$1" '.devices[][] | select(.udid == $id) | .state' ||
		die "no simulator $1"
}

ios_shutdown() {
	if [[ $(ios_state "$1") != Shutdown ]]; then
		xcrun simctl shutdown "$1"
	fi
	rm -f "$RUN_TMP/ios-$1.started"
	note "simulator $1 is $(ios_state "$1")"
}

ios() {
	(($# >= 2)) || usage
	local command=$1 id pair
	id=$(udid "$2")
	shift 2
	case $command:$# in
	boot:0)
		if [[ $(ios_state "$id") == Shutdown ]]; then touch "$RUN_TMP/ios-$id.started"; fi
		xcrun simctl bootstatus "$id" -b >&2
		;;
	shutdown:0) ios_shutdown "$id" ;;
	terminate:0) xcrun simctl terminate "$id" "$app_id" ;;
	install:1) xcrun simctl install "$id" "$1" ;;
	launch:*)
		for pair in "$@"; do
			[[ $pair =~ ^[A-Za-z_][A-Za-z0-9_]*= ]] || die "expected KEY=VALUE, got '$pair'"
			# simctl passes SIMCTL_CHILD_ variables to the app without the prefix.
			export "SIMCTL_CHILD_$pair"
		done
		xcrun simctl launch "$id" "$app_id"
		;;
	screenshot:1) xcrun simctl io "$id" screenshot "$1" >&2 ;;
	push:1) xcrun simctl push "$id" "$app_id" "$1" ;;
	*) usage ;;
	esac
}

adb() { "$sdk/platform-tools/adb" -s "emulator-$emulator_port" "$@"; }

emulator_pid() { recorded_pid emulator "-avd $avd"; }

android_booted() {
	if ! emulator_pid >/dev/null; then
		tail -n 5 "$RUN_TMP/emulator.log" >&2
		die "the emulator exited; see $RUN_TMP/emulator.log"
	fi
	[[ $(adb shell getprop sys.boot_completed 2>/dev/null) == 1 ]]
}

android_start() {
	if emulator_pid >/dev/null; then
		note "the emulator is already running"
		return
	fi
	if listeners "$emulator_port" >&2; then
		die "port $emulator_port is in use; set QA_EMULATOR_PORT to another even port"
	fi
	nohup "$sdk/emulator/emulator" -avd "$avd" -port "$emulator_port" \
		-no-window -no-audio -no-boot-anim -no-snapshot-save >"$RUN_TMP/emulator.log" 2>&1 </dev/null &
	printf '%s\n' "$!" >"$RUN_TMP/emulator.pid"
	wait_for 300 "the emulator to boot" android_booted
	# The launcher draws only after the boot broadcasts; until then screenshots are blank.
	adb shell am wait-for-broadcast-idle >/dev/null
	note "emulator-$emulator_port has booted"
}

android_stop() {
	local pid
	if pid=$(emulator_pid); then
		if ! adb emu kill >&2; then
			note "the emulator console did not answer; sending SIGTERM"
			kill "$pid"
		fi
		wait_for 60 "the emulator to stop" gone "$pid"
		note "emulator PID $pid is gone"
	fi
	rm -f "$RUN_TMP/emulator.pid"
}

# Sends the data map of an FCM message the way Google Play services delivers it. Needs 'android root' first,
# because only privileged senders hold the C2DM permission.
android_fcm() {
	local extras
	extras=$(jq -er --arg id "qa-$(uuidgen)" '
		. + {"google.message_id": $id, "google.delivered_priority": "high", "google.original_priority": "high"}
		| to_entries | map("--es \(.key | @sh) \(.value | tostring | @sh)") | join(" ")' "$1")
	adb shell "am broadcast -a com.google.android.c2dm.intent.RECEIVE -p $app_id $extras"
}

android() {
	(($# >= 1)) || usage
	local command=$1
	shift
	case $command:$# in
	start:0) android_start ;;
	stop:0) android_stop ;;
	install:1) adb install -r "$1" ;;
	launch:0) adb shell am start -W -n "$app_id/.MainActivity" ;;
	force-stop:0) adb shell am force-stop "$app_id" ;;
	kill:0) adb shell am kill "$app_id" ;;
	grant-notifications:0) adb shell pm grant "$app_id" android.permission.POST_NOTIFICATIONS ;;
	screenshot:1) adb exec-out screencap -p >"$1" ;;
	root:0)
		adb root
		adb wait-for-device
		[[ $(adb shell id -u) == 0 ]] || die "adbd is not running as root"
		;;
	fcm:1) android_fcm "$1" ;;
	*) usage ;;
	esac
}

stop_started() {
	local record id
	for record in "$RUN_TMP"/ios-*.started; do
		[[ -e $record ]] || continue
		id=${record##*/ios-}
		ios_shutdown "${id%.started}"
	done
	android_stop
}

(($# >= 1)) || usage
require_env
target=$1
shift
case $target in
ios) ios "$@" ;;
android) android "$@" ;;
stop-started) stop_started ;;
*) usage ;;
esac
