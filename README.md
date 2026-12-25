# name14

Use desktop programs on your Mac from your phone. The first one is dori-dock.

A small daemon runs on the Mac and listens only inside your private Tailscale network.
An iPhone or Android phone pairs once, then reads and sends through it until you disconnect the phone
or the retention period you chose ends. Programs plug in through [adapters](docs/adapters.md),
so dori-dock contains no name14 code.

## Status

The daemon pairs and authenticates devices, runs the dori-dock adapter, serves files and streams
thread events. It sends completion notifications when push credentials and device tokens are configured.
The phone screens are still pending. The phone instructions below describe the intended workflow.

## Requirements

- macOS.
- [Tailscale](https://tailscale.com) signed in on the Mac and on every phone, in the same tailnet.
  The daemon runs `/usr/local/bin/tailscale`; a copy that is only on your shell's `PATH` (for example
  under `/opt/homebrew`) is not visible to the LaunchAgent.
- dori-dock with its `dori-dock api` commands.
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
Relative key paths are resolved against that directory. Leave out a section to disable that provider.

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

Keep the key files readable only by you, and never commit them.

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
| `docs/` | [Security](docs/security.md), [adapters](docs/adapters.md), [git conventions](docs/contributing/git/) |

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

Stop the daemon and delete `/tmp/name14-qa` afterwards.

`name14-fakepush` stands in for APNs and FCM and records every request. Point the `baseURL` fields of
`push.json` (and `fcm.tokenURL`, at `<URL>/token`) at the URL it prints:

```sh
build/name14-fakepush --addr 127.0.0.1:7415 --record /tmp/name14-pushes.jsonl --cert-out /tmp/name14-fakepush.pem
```

## Owner steps

These need your accounts or your hardware:

1. Select your Apple development team in Xcode (open `mobile/ios/Runner.xcworkspace`).
2. Create the APNs key and the Firebase project, and write `push.json`.
3. Install the app on real phones, pair them, and check the microphone and notifications there.
4. Decide on store distribution (App Store, TestFlight, Google Play).
