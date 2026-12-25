# Simulator QA harness

Runs name14 and dori-dock with throwaway data, and drives the simulators, the Android emulator and `node1`.
It never uses `~/.dori-dock`, any other `~/.dori*` or the installed name14 home. Before writing anything, every script
follows the links in its paths and refuses to run if one leads there or out of `RUN_TMP`.

Requires bash, jq, Go, Tailscale, Xcode, the Android SDK, JDK 17, and a dori-dock build with the JSON API.

## Start and stop

Run everything from the repository root, in one shell:

```sh
source scripts/qa/env.sh
scripts/qa/up.sh
export PATH="$RUN_TMP/bin:$PATH"
scripts/qa/down.sh --purge
```

| Command | Effect |
|---|---|
| `source scripts/qa/env.sh` | Creates `RUN_TMP`, or reuses the exported one, builds the programs and exports the variables below |
| `scripts/qa/up.sh` | Starts `name14-fakepush` and `name14d`, whichever is not running |
| `scripts/qa/up.sh -- --dev-retention-offset 168h1m` | The same, with extra `name14d` flags |
| `scripts/qa/down.sh --daemon` | Stops only `name14d`, to restart it |
| `scripts/qa/down.sh` | Stops everything this run started: servers, simulators, the emulator, the directory on `node1` |
| `scripts/qa/down.sh --purge` | The same, then deletes `RUN_TMP` |

`down.sh` prints a receipt and exits non-zero if anything is left. If a step fails, `--purge` keeps `RUN_TMP`.
`up.sh` writes the adapter manifest once `name14 install-adapter` exists, and says so when it skips it.

Set these before sourcing `env.sh` to change a default:

| Variable | Default |
|---|---|
| `DORI_DOCK_BIN` | the debug build in the `dori-dock-wt/72-json-api` or `dori-dock` checkout next to this repository |
| `NAME14_PORT`, `NAME14_FAKEPUSH_PORT` | 7414, 7415 |
| `QA_IOS_PRO`, `QA_IOS_17E` | UDIDs of the iPhone 17 Pro and iPhone 17e simulators |
| `QA_AVD`, `QA_EMULATOR_PORT` | `tenchain_pixel`, 5580 |
| `QA_NODE` | `node1` |

`env.sh` exports `RUN_TMP`, `DORI_DOCK_HOME`, `DORI_DOCK_BIN`, `NAME14_HOME`, `NAME14_DEV`, `NAME14_PORT` and
`NAME14_FAKEPUSH_PORT`. In `RUN_TMP`:

| Path | Contents |
|---|---|
| `dd/` | dori-dock home with the profiles `qa` and `qa2`, which deliver to `<profile>/inbound.log` |
| `dori/<profile>/` | Dori config and state that `fake-dori.sh` writes |
| `n14/` | name14 home, with a `push.json` that points to fakepush and uses throwaway keys |
| `fakepush.jsonl` | One line per push received |
| `name14d.log`, `name14-fakepush.log`, `emulator.log` | Logs |

## Pair and inspect

```sh
name14 pair --dev | tail -n 1 | name14-devclient pair
name14-devclient session
name14-devclient devices
name14 devices
name14 devices revoke dev_1234
"$DORI_DOCK_BIN" api threads --dori qa
"$DORI_DOCK_BIN" api messages --dori qa --thread "$thread"
```

A pairing link works for 10 minutes and grants access, so keep it out of evidence files.

## Play Dori

`fake-dori.sh` acts on the profile `qa`; put `--dori qa2` first for the other one. `$thread` is a thread ID.

```sh
scripts/qa/fake-dori.sh reply "$thread" "Which one?"
scripts/qa/fake-dori.sh waiting "$thread"
scripts/qa/fake-dori.sh done "$thread" "Finished"
scripts/qa/fake-dori.sh lane-report "$thread" qa-lane milestone "Tests pass"
scripts/qa/fake-dori.sh evidence "$thread" qa-lane https://example.com/pr/1
```

The report kinds are `milestone`, `blocker`, `question`, `halted` and `done`.
Once a thread has a lane, dori-dock takes its status from the last lane report, so a `reply` no longer makes it
`waiting`. `waiting` and `done` handle this by also writing a lane report.

## Simulators and emulator

`DEVICE` is `pro`, `17e` or a UDID.

```sh
scripts/qa/sim.sh ios boot pro
scripts/qa/sim.sh ios install pro mobile/build/ios/iphonesimulator/Runner.app
scripts/qa/sim.sh ios launch pro KEY=VALUE
scripts/qa/sim.sh ios screenshot pro /tmp/pro.png
scripts/qa/sim.sh ios terminate pro
scripts/qa/sim.sh ios push pro payload.json
scripts/qa/sim.sh ios shutdown pro

scripts/qa/sim.sh android start
scripts/qa/sim.sh android install mobile/build/app/outputs/flutter-apk/app-debug.apk
scripts/qa/sim.sh android grant-notifications
scripts/qa/sim.sh android launch
scripts/qa/sim.sh android screenshot /tmp/android.png
scripts/qa/sim.sh android kill
scripts/qa/sim.sh android force-stop
scripts/qa/sim.sh android root
scripts/qa/sim.sh android fcm data.json
scripts/qa/sim.sh android stop

scripts/qa/sim.sh stop-started
```

There is no iOS command to allow notifications: `simctl privacy` answers "Operation not permitted" for them.
Tap Allow in the app's own prompt; until then `ios push` succeeds but shows no banner.
`launch` passes `KEY=VALUE` pairs to the iOS app's environment. `android kill` stops the app only while it is in the
background. `android fcm` takes the `data` object of an FCM message and needs `android root` first.
The emulator runs without a window and does not save a snapshot.

Get the push payloads from what the daemon sent:

```sh
jq -c 'select(.provider == "apns") | .body' "$RUN_TMP/fakepush.jsonl" | tail -n 1 >"$RUN_TMP/apns.json"
jq -c 'select(.provider == "fcm") | .body.message.data // empty' "$RUN_TMP/fakepush.jsonl" | tail -n 1 >"$RUN_TMP/fcm.json"
```

## Another network

`node1` is on a different LAN and reaches the Mac only through Tailscale.

```sh
scripts/qa/node1.sh ping
name14 pair --dev | tail -n 1 | scripts/qa/node1.sh run pair
scripts/qa/node1.sh run session
scripts/qa/node1.sh run devices
scripts/qa/node1.sh cleanup
```

`run` and `put` copy `name14-devclient` to a temporary directory on `node1` the first time.
`ping` shows whether the path is direct or through a relay (DERP); both are outside the LAN.

## Chat and files

These run after `pair` and `session`, on the Mac as `name14-devclient` or on `node1` as `scripts/qa/node1.sh run`.
`--space` is a dori-dock profile ID. Each prints one JSON object, or one line per event, and a failure exits
non-zero with the HTTP status and error code.

| Command | Effect |
|---|---|
| `threads-list --space S [--query Q] [--status working\|waiting\|done]` | Lists threads; `--status` filters in the client |
| `threads-get --space S --thread T` | One thread with its messages |
| `send --space S [--thread T] --text TEXT [--attach PATH]... [--source text\|voice]` | Uploads each file, then sends with a new idempotency key |
| `blob-get --sha SHA --out PATH` | Downloads a file and keeps it only if its SHA-256 matches |
| `events [--since N] [--count K] [--timeout 60s]` | Prints K events (default 1) after sequence N, or fails at the timeout |

On `node1`, `PATH` is a file there. This is S5 after `node1.sh ping`, `pair` and `session`:

```sh
scripts/qa/node1.sh run devices
printf 'sent from node1\n' >"$RUN_TMP/note.txt"
note=$(scripts/qa/node1.sh put "$RUN_TMP/note.txt")
thread=$(scripts/qa/node1.sh run send --space qa --text "hello from node1" --attach "$note" | jq -r .threadId)
scripts/qa/node1.sh run threads-list --space qa
sha=$(scripts/qa/node1.sh run threads-get --space qa --thread "$thread" |
  jq -r 'first(.messages[].segments[] | select(.type == "file") | .blob.sha256)')
scripts/qa/node1.sh run blob-get --sha "$sha" --out "${note%/*}/downloaded"
scripts/qa/node1.sh run events --since 0 --count 1
```

## Scenarios

Save evidence as `.omo/evidence/remote-bridge/task-13-S<n>-*`, with a screenshot of each phone and the matching
`api messages` or `api threads` output. Run S6 and S8-S10 on an app installed with `sim.sh`, not with
`flutter test integration_test`, which may uninstall it. The commands below are in `scripts/qa/`.

- [ ] **S1 Pairing.** `sim.sh ios boot pro`, `sim.sh android start`, `name14 pair --dev` once for each phone.
      `name14 devices` lists both. On Android, record whether it used the tailnet address or `10.0.2.2`.
- [ ] **S2 Sending.** From each phone: text to a new and an existing thread, a voice message, an image and a PDF.
      `api messages` shows source `voice` and the file segments, `$DORI_DOCK_HOME/qa/inbound.log` has the `INBOUND` lines,
      and the dori-dock app started with this `DORI_DOCK_HOME` shows the same thread.
- [ ] **S3 Thread list.** Make threads with `fake-dori.sh waiting`, `done`, `lane-report` and `evidence`, and one in
      `--dori qa2`. The phones match `api threads`; search, switching profiles, and opening a reply, lane report, file
      and evidence link work.
- [ ] **S4 Unpaired.** `sim.sh ios boot 17e`, then `ios install` and `ios launch`: only the pairing screen shows.
      Every route answers 401 without a token
      (`curl -k "https://$(tailscale ip -4):$NAME14_PORT/v1/devices"`), and so does a session signed with an unregistered key.
- [ ] **S5 Another network.** `node1.sh ping`, then `node1.sh run` with `pair` and `session`, then the commands
      under Chat and files: send a message with an attachment, list threads, get one, download the blob, and receive
      an event over the WebSocket.
      On the Mac, `curl -k "https://$(ipconfig getifaddr en0):$NAME14_PORT/"` is refused and `tailscale funnel status`
      shows no funnel. If `node1` is unreachable, report a blocker, not a pass.
- [ ] **S6 Persistence.** `sim.sh ios terminate pro` and `sim.sh android force-stop`, then launch both: no pairing
      screen, and the list loads. `down.sh --daemon` and `up.sh`: both phones reconnect by themselves.
- [ ] **S7 Retention.** Pair one phone for 7 days and one until disconnected. `down.sh --daemon`, then
      `up.sh -- --dev-retention-offset 168h1m`: the first gets `expired` and shows the pairing screen.
      Repeat with `8760h`: the second still works.
- [ ] **S8 Revoking.** `name14 devices revoke <android-id>`: Android shows the pairing screen within 5 seconds and its
      calls get 401, while iOS keeps working. Disconnect iOS from its own devices screen: `name14 devices` no longer lists it.
- [ ] **S9 Durable files.** Open a sent file, and have Dori provide another that stays unopened. Clear the app's cache,
      move `$DORI_DOCK_HOME/qa/attachments` away, and open both on the phone.
- [ ] **S10 Push.** `fake-dori.sh done "$thread"` adds APNs and FCM records to `$RUN_TMP/fakepush.jsonl`. Extract the
      payloads as above. iOS: tap Allow in the app's prompt, `ios terminate`, `ios push`; the banner shows "Dori 작업 완료" and
      tapping it opens the thread. Android: `android grant-notifications`, `android root`, leave the app,
      `android kill`, `android fcm`. Record the exact error if Android refuses the broadcast.

Simulators cannot prove speech recognition with a real microphone. Say so in the report; the owner checks it on a phone.

## Check the scripts

`test-guards.sh` proves the refusals with a throwaway `HOME`. It starts no servers or devices.

```sh
shellcheck -x scripts/qa/*.sh
scripts/qa/test-guards.sh
```
