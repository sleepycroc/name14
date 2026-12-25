# name14

Use desktop programs on your Mac from your phone. The first one is dori-dock.

A small daemon runs on the Mac and listens only inside your private Tailscale network.
An iPhone or Android phone pairs once, then reads and sends through it until you disconnect the phone
or the retention period you chose ends. Programs plug in through [adapters](docs/adapters.md),
so dori-dock contains no name14 code.

## Status

The bridge is built end to end:

- The Mac daemon pairs and authenticates phones, applies the retention period you chose, and lets you
  disconnect a phone from the Mac or from any paired phone.
- The dori-dock connector lists profiles and threads, reads and sends messages and marks threads as read.
- Shared files are kept by the daemon, so a file stays available after the original moves or is deleted.
- The daemon sends completion notifications through APNs and FCM once you add your credentials.
- The phone app has pairing, the thread list and thread view, a composer, voice conversation,
  attachments and notifications.

Not yet proven on real hardware: push on an iPhone and on an Android phone
(see [Push notifications](#push-notifications)).

## Requirements

- macOS.
- [Tailscale](https://tailscale.com) signed in on the Mac and on every phone, in the same tailnet.
  The daemon runs `/usr/local/bin/tailscale`; a copy that is only on your shell's `PATH` (for example
  under `/opt/homebrew`) is not visible to the LaunchAgent.
- dori-dock with its `dori-dock api` commands, new enough that `dori-dock api messages` accepts `--before`
  and reports `attachmentsDirectory`. With an older one, files from the Mac are not shared with the phone.
  Relative evidence opens on the phone once it also reports `workingDirectory`.
- To build: Go 1.27, Flutter 3.50.1, Xcode for iOS, and JDK 17 for Android.

## Install

Run in the repository root:

```sh
scripts/build.sh
build/name14 install --bin-dir build
```

`scripts/build.sh [outdir]` builds into `build/` unless you name another directory.

```text
name14 install --bin-dir DIR [--home DIR] [--launchagents-dir DIR] [--no-bootstrap]
name14 uninstall [--launchagents-dir DIR] [--no-bootstrap]
```

`install` copies `name14d` (required), `name14` and `name14-adapter-dori-dock` into the `bin` directory
of the daemon's home, writes `~/Library/LaunchAgents/com.sleepycroc.name14.plist`, and loads it with
`launchctl`. The daemon then starts at login and restarts if it exits. Run `install` again to upgrade.

The home is `--home`, else `$NAME14_HOME`, else `~/Library/Application Support/name14`.
If you choose another home, export `NAME14_HOME` so that `name14` finds the daemon.
The daemon's log is `logs/name14d.err.log` in the home.

`uninstall` stops the daemon and removes the plist. It keeps the home: binaries, paired devices and files.

### Upgrade

Update the Mac daemon before the phone app, because the newer app sends `attachmentNames` and a push key
when pairing. Build again and repeat `name14 install`, then install the new app.

A phone paired before notifications were tied to their pairing gets none after the app is updated.
Disconnect it and pair again.

### Connect dori-dock

`install` copies the adapter binary. Register it with the installed CLI, then restart the LaunchAgent
so the daemon reads the new manifest:

```sh
home="${NAME14_HOME:-$HOME/Library/Application Support/name14}"
"$home/bin/name14" install-adapter dori-dock
launchctl kickstart -k "gui/$(id -u)/com.sleepycroc.name14"
```

A paired client can now list apps with `GET /v1/apps` and send chat requests to
`POST /v1/apps/dori-dock/call`, starting with `{"method":"spaces.list","params":{}}`.
See the [adapter guide](docs/adapters.md) for `--bin`, `--dori-dock-home` and request examples.

## Pairing a phone

```sh
"$HOME/Library/Application Support/name14/bin/name14" pair
```

This prints a QR code and the same pairing link as text. The code works once and expires after 5 minutes.
Treat it as a password during that time.
In the phone app, scan the QR code or paste the link, then choose how long the phone stays connected:

- 7, 30 (the default) or 90 days without use, after which it is disconnected, or
- until you disconnect it yourself.

## Devices

```text
name14 pair [--dev] | devices [revoke <id-or-prefix>] | status
```

`name14 devices` lists paired phones with the last use, the retention and the expiry date.
`name14 devices revoke <id-or-prefix>` disconnects one at once.
A paired phone can also list devices and disconnect any of them, itself included, from the app's devices screen.

## Push notifications

You need your own Apple and Firebase credentials. Put them in `push.json` in the daemon's home.
The home is `$NAME14_HOME`, by default `~/Library/Application Support/name14`, so the file is
`$NAME14_HOME/push.json`. Relative key paths are resolved against that directory. Leave out a section to
disable that provider. Every field shown is required in a section you include, unknown fields are rejected,
and the daemon does not start with an invalid file.

```json
{
  "apns": {
    "keyPath": "AuthKey_XXXXXXXXXX.p8",
    "keyId": "XXXXXXXXXX",
    "teamId": "YYYYYYYYYY",
    "topic": "com.sleepycroc.name14",
    "environment": "sandbox"
  },
  "fcm": {
    "serviceAccountPath": "service-account.json",
    "projectId": "your-firebase-project",
    "android": {
      "apiKey": "...",
      "appId": "...",
      "senderId": "..."
    }
  }
}
```

- **iOS:** create an APNs authentication key (`.p8`) in your Apple developer account.
  `environment` is `sandbox` for development builds and `production` for distributed ones.
- **Android:** create a Firebase project with an Android app `com.sleepycroc.name14`, and download a
  service-account key. `android` holds that app's public client options; no `google-services.json` is needed.

Keep the key files readable only by you, and never commit them. The daemon reads them at startup, so
restart it after a change:

```sh
launchctl kickstart -k "gui/$(id -u)/com.sleepycroc.name14"
```

What works today:

- **Real iPhone push needs the paid Apple Developer Program.** The owner can join from 2027-10-25.
  Until then iOS push is proven on the simulator only, and the `apns` section is for later.
- **Real Android push needs a Firebase project**, which is free. It has not been run against real FCM yet.

## Security

The daemon listens only on the Mac's Tailscale IPv4 address and on `127.0.0.1`; there is no public entry.
The phone pins the Mac's TLS certificate from the pairing link and signs each session with its own key,
and every request is checked against the device registry. See [docs/security.md](docs/security.md).

## Layout

| Path | Contents |
|---|---|
| `daemon/` | Go module with the Mac daemon (`name14d`) and the terminal command (`name14`) |
| `adapters/dori-dock/` | Go module with the adapter that connects dori-dock |
| `mobile/` | Flutter app for iOS and Android |
| `proto/` | [Wire contract](proto/README.md): JSON Schemas and sample messages |
| `scripts/` | Build script and the [simulator QA harness](scripts/qa/README.md) |
| `docs/` | [Security](docs/security.md), [adapters](docs/adapters.md), [owner steps](docs/owner-steps.md), [git conventions](docs/contributing/git/) |

## Development

Run in `daemon/` and in `adapters/dori-dock/`:

```sh
go vet ./... && go test ./...
```

Run in `mobile/`:

```sh
flutter analyze && flutter test
JAVA_HOME=/opt/homebrew/opt/openjdk@17 flutter build apk --debug
flutter build ios --simulator --debug --no-codesign
```

The last command only checks that the app builds. To run it in the simulator, leave out `--no-codesign`:
without signing the app has no app group, cannot store the push key and does not register for notifications.

Regenerate the session signature test vector (in `daemon/`):

```sh
go test -run TestSessionSignatureFixtureVerifies . -update-fixtures
```

Lint the CI workflow (in the repository root):

```sh
actionlint .github/workflows/ci.yml
```

## QA

This exercises pairing and sessions on loopback with a throwaway home, without Tailscale or a phone.
In one terminal, in the repository root:

```sh
scripts/build.sh
export NAME14_HOME=/tmp/name14-qa NAME14_DEV=1
build/name14d --dev-loopback-only --port 17414
```

In a second one, once the daemon has logged `daemon.ready`:

```sh
export NAME14_HOME=/tmp/name14-qa NAME14_DEV=1
build/name14 status
build/name14 pair --dev | tail -n 1 | build/name14-devclient pair
build/name14-devclient session
build/name14-devclient devices
build/name14 devices
```

Stop the daemon afterwards.

`name14-fakepush` stands in for APNs and FCM and records every request. In a third terminal, in the repository
root, start it first:

```sh
build/name14-fakepush --addr 127.0.0.1:7415 --record /tmp/name14-pushes.jsonl --cert-out /tmp/name14-fakepush.pem
```

Write `/tmp/name14-qa/push.json` as in [Push notifications](#push-notifications), with the `baseURL` fields
(and `fcm.tokenURL`, at `<URL>/token`) set to the URL it prints. The key files must exist, but locally generated
keys are enough. Then restart the QA daemon so that it trusts the fake's certificate; it honors
`NAME14_DEV_PUSH_CA` only together with `NAME14_DEV=1`:

```sh
export NAME14_HOME=/tmp/name14-qa NAME14_DEV=1 NAME14_DEV_PUSH_CA=/tmp/name14-fakepush.pem
build/name14d --dev-loopback-only --port 17414
```

The daemon pushes when an adapter reports a finished thread, to the tokens that devices registered
(`POST /v1/dev/push-token` registers a [synthetic one](proto/README.md#development-only-routes)).
Delete `/tmp/name14-qa` when you are done.

## Owner steps

Installing on real phones, the Apple and Firebase accounts and a store release need you:
see [owner steps](docs/owner-steps.md).
