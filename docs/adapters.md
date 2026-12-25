# Adapters

An adapter connects one program on the Mac to the phone. The program needs no name14 code:
the adapter uses the program's own command line or API.

The schemas in [`proto/v1`](../proto/v1) and the samples in [`proto/fixtures`](../proto/fixtures) are
authoritative; [the wire contract](../proto/README.md) explains them.

## Connect dori-dock

After [installing the Mac programs](../README.md#install), run the installed `name14` command:

```sh
home="${NAME14_HOME:-$HOME/Library/Application Support/name14}"
"$home/bin/name14" install-adapter dori-dock
```

This writes or replaces `adapters/dori-dock.json` in the daemon's home. The daemon reads manifests
at startup. Restart the LaunchAgent with `launchctl kickstart -k "gui/$(id -u)/com.sleepycroc.name14"`,
or restart `name14d` yourself if you run it in a terminal.

```text
name14 install-adapter dori-dock [--bin PATH] [--dori-dock-home PATH]
```

- `--bin` selects **`name14-adapter-dori-dock`**, not the `dori-dock` CLI. By default the command
  looks beside `name14`, then on `PATH`. Using the installed copy avoids a dependency on `build/`.
- `--dori-dock-home` sets `DORI_DOCK_HOME` for the adapter, for example to use a test profile.
- The adapter looks for `dori-dock` at `/Applications/dori-dock.app/Contents/Resources/bin/dori-dock`,
  then on `PATH`. To override both, set `DORI_DOCK_BIN` in the manifest's `env` before restarting.

## Call an app

Use `Authorization: Bearer <session token>` on both routes. `GET /v1/apps` lists the configured
apps, for example `[{"id":"dori-dock","contract":"chat@1"}]`.

Send `POST /v1/apps/dori-dock/call` with `Content-Type: application/json`:

```json
{"method":"spaces.list","params":{}}
```

HTTP 200 contains the method result directly, without a stdio request ID or `result` wrapper:

```json
{"spaces":[{"id":"work","name":"Work","selected":true}]}
```

Use the profile ID as `space` in `{"method":"threads.list","params":{"space":"work"}}`.
An unknown app returns `404 {"error":"not_found"}`. If the adapter stops or a call times out,
the daemon returns `502 {"error":"app_error"}`. It restarts a stopped adapter with a delay
that doubles from 1 second up to 30 seconds.

## The chat@1 contract

chat@1 is a list of conversations that the owner can read and write.

| Method | Purpose | Schemas |
|---|---|---|
| `spaces.list` | The separate accounts or profiles | `chat-spaces-list-params`, `-result` |
| `threads.list` | Threads of a space, optionally filtered | `chat-threads-list-params`, `-result` |
| `threads.get` | One thread and its messages | `chat-threads-get-params`, `-result` |
| `threads.send` | A message to a new or existing thread | `chat-threads-send-params`, `-result` |
| `threads.markSeen` | Mark a thread as read | `chat-threads-mark-seen-params`, `-result` |

- A thread is `working`, `waiting` or `done`.
- A message has a role (`owner`, `dori`, `lane`, `system`) and segments: `text`, `file` or `missing_file`.
- `threads.get` returns the latest messages and, with `before`, the page before an earlier one.
- Repeating a `threads.send` with the same `idempotencyKey` must not send twice.
- Mac file paths must never reach the phone: import each file as a blob, and keep only the name of a
  missing one.

## Manifest

The daemon finds adapters through JSON files in `adapters/` in its home, or the directory given
to `name14d --adapters-dir DIR`. Only install manifests you trust: their commands run as your user.

```json
{
  "id": "dori-dock",
  "contract": "chat@1",
  "command": ["/absolute/path/to/name14-adapter-dori-dock"],
  "env": {}
}
```

`id` is the app name in `/v1/apps/{app}/call`. `command` is the program and its arguments, and `env` adds
environment variables. The dori-dock adapter reads `DORI_DOCK_BIN` to find the `dori-dock` command,
and dori-dock reads `DORI_DOCK_HOME`.

## Stdio messages

The daemon starts the adapter and exchanges one JSON object per line: requests on the adapter's stdin,
everything from the adapter on its stdout. Keep logs on stderr.

A call and its answer (`adapter-rpc-request`, `adapter-rpc-response`):

```json
{"id":"h1","method":"spaces.list","params":{}}
{"id":"h1","result":{"spaces":[{"id":"work","name":"Work","selected":true}]}}
{"id":"h2","error":{"code":"not_found","message":"unknown thread"}}
```

The codes are `bad_request`, `not_found` and `app_error`. The phone receives only the code;
`message` is for the daemon's log.

An unsolicited event (`adapter-event`): send `ready` once you watch a space, then `thread.changed` and
`thread.done` with the thread. `thread.done` is what notifies the phone.

```json
{"event":"ready","space":"work","payload":{}}
```

To hand a file to the phone, ask the daemon to copy it into its store (`adapter-host-request`).
The answer is a blob or an error (`adapter-host-response`). Name either the `threads.get` call you are
answering (`callId`, its request `id`), or the `space` and `thread` when a watch found the file:

```json
{"id":"a1","method":"blobs.importPath","params":{"path":"/tmp/example/report.pdf","callId":"h3"}}
```

The daemon checks every path against the thread history that it reads itself from the dori-dock CLI
([rules](security.md#shared-files)). It has this check only for the manifest `id` `dori-dock`, so it refuses
`blobs.importPath` from any other adapter.

Each side numbers its own requests, and answers may arrive in any order.
A line with `method` is a request, a line with `event` is an event, and anything else is an answer.

On HTTP, upload files with `PUT /v1/blobs` and pass their SHA-256 hashes in `threads.send`'s
`attachments` array, with their names in the optional `attachmentNames` array, in the same order. On stdio,
the daemon replaces both with `attachmentPaths`, absolute paths to copies in its outbox, each named
`<position>-<name>`. The daemon remembers the message-to-blob mapping so a later
`threads.get` can still return a file after the original moves. Download it with `GET /v1/blobs/{sha256}`.
The stdio `threads.list` request also accepts `status` (`working`, `waiting` or `done`).

Each `ready` triggers a `threads.list` check for that space. The first snapshot is a baseline,
not a batch of notifications. Later snapshots and live `thread.done` events notify only for a
newer `finishedAt`. The daemon streams thread changes and completions on `/v1/events`.

## Adding another tool

1. Write a program that reads requests from stdin and writes answers and events to stdout, in any language.
2. Implement the five methods on top of the tool's public interface. Do not read its private storage.
3. Validate what you send against the schemas, using the fixtures as test input.
4. Add a manifest with a new `id` to the daemon's `adapters/` directory and restart the daemon.
   `install-adapter` writes only the dori-dock manifest, so write yours by hand.

Files sent from the phone reach any adapter through `attachmentPaths`. Sending a Mac file to the phone with
`blobs.importPath` needs a matching history check in the daemon first.
