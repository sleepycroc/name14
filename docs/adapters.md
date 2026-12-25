# Adapters

An adapter connects one program on the Mac to the phone. The program needs no name14 code:
the adapter uses the program's own command line or API.

> The daemon does not run adapters yet, and `name14-adapter-dori-dock` is a stub.
> This page is the contract they are built against.

The schemas in [`proto/v1`](../proto/v1) and the samples in [`proto/fixtures`](../proto/fixtures) are
authoritative; [the wire contract](../proto/README.md) explains them.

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
- Repeating a `threads.send` with the same `idempotencyKey` must not send twice.
- Mac file paths must never reach the phone: import each file as a blob, and keep only the name of a
  missing one.

## Manifest

The daemon finds adapters through JSON files in `adapters/` in its home:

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
The answer is a blob or an error (`adapter-host-response`):

```json
{"id":"a1","method":"blobs.importPath","params":{"path":"/tmp/example/report.pdf"}}
```

Each side numbers its own requests, and answers may arrive in any order.
A line with `method` is a request, a line with `event` is an event, and anything else is an answer.

The daemon integration will change this leg of the contract: `threads.send` will carry
`attachmentPaths` (files the daemon wrote out for you) instead of blob hashes in `attachments`,
and `threads.list` will accept a `status` filter. Check the schema before you build on it.

## Adding another tool

1. Write a program that reads requests from stdin and writes answers and events to stdout, in any language.
2. Implement the five methods on top of the tool's public interface. Do not read its private storage.
3. Validate what you send against the schemas, using the fixtures as test input.
4. Add a manifest with a new `id` to the daemon's `adapters/` directory.
