# name14

Use desktop programs on your Mac from your phone. The first one is dori-dock.

A small daemon runs on the Mac and listens only inside your private Tailscale network.
An iPhone or Android phone pairs once, then reads and sends through it until you disconnect the phone
or the retention period you chose ends. Programs plug in through adapters, so dori-dock contains no name14 code.

The project is at the scaffold stage: the wire contract is defined, and the programs are stubs.

Git conventions: [docs/contributing/git](docs/contributing/git/)

## Layout

| Path | Contents |
|---|---|
| `daemon/` | Go module with the Mac daemon (`name14d`) and the terminal command (`name14`) |
| `adapters/dori-dock/` | Go module with the adapter that connects dori-dock |
| `mobile/` | Flutter app for iOS and Android |
| `proto/` | [Wire contract](proto/README.md): JSON Schemas and sample messages |

## Development

Requires Go 1.27, Flutter 3.50.1, JDK 17 for Android, and Xcode for iOS.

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

Regenerate the session signature test vector (in `daemon/`):

```sh
go test -run TestSessionSignatureFixtureVerifies . -update-fixtures
```

Lint the CI workflow (in the repository root):

```sh
actionlint .github/workflows/ci.yml
```
