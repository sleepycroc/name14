# Wire contract (v1)

JSON Schemas (draft 2020-12) for everything a phone and the Mac exchange, with golden samples.

- `v1/<name>.schema.json` describes one body. `v1/common.schema.json` holds the shared types.
- `fixtures/<name>.json` or `fixtures/<name>.<variant>.json` is a sample of schema `<name>`.
  `daemon/proto_test.go` validates every fixture and requires at least one per schema.
- v1 only grows. Clients must ignore fields and event types they do not know.
- Fields that can be empty are sent as `null`, never left out. Only request fields marked optional may be omitted.

## Transport

- Base URL: `https://<host>:7414/v1`. TLS 1.3 with a self-signed certificate that the phone pins by fingerprint.
- Every route except `POST /v1/pair` and `POST /v1/session` needs `Authorization: Bearer <session token>`,
  including the WebSocket handshake.
- Timestamps are RFC 3339. Binary values are padded standard base64. Hashes and fingerprints are lowercase hex SHA-256.

| Route | Request | Success |
|---|---|---|
| `POST /v1/pair` | `pair-request` | 200 `pair-response` |
| `POST /v1/session` | `session-request` | 200 `session-response` |
| `GET /v1/devices` | - | 200 `devices-response` |
| `DELETE /v1/devices/{id}` (`self` allowed) | - | 204 |
| `POST /v1/push-token` | `push-token-request` | 204 |
| `GET /v1/push-config` | - | 200 `push-config-response` |
| `GET /v1/apps` | - | 200 `apps-response` |
| `POST /v1/apps/{app}/call` | `app-call-request` | 200, the method's result |
| `PUT /v1/blobs` | raw bytes, `Content-Type`, URL-encoded `X-Name14-Filename` | 200 `blob` |
| `GET /v1/blobs/{sha256}` | optional `Range` | 200 or 206, raw bytes |
| `GET /v1/events?since=<seq>` | WebSocket | `event` text frames |

## Errors

Every error body is `{"error":"<code>"}` (`error` schema) and carries no further detail.

| Code | Status | Meaning |
|---|---|---|
| `unauthorized` | 401 | Missing or invalid credentials, or an invalid pairing |
| `revoked` | 401 | The device was disconnected; sent only after its signature verified |
| `expired` | 401 | The retention period ended; sent only after its signature verified |
| `bad_request` | 400, 413 | Malformed input, or a file over the size limit (413) |
| `not_found` | 404 | Unknown app, device or file |
| `app_error` | 502 | The app's adapter failed |

## Session signature

The device signs these exact UTF-8 bytes with its Ed25519 key, with no trailing newline:

```text
"name14-session-v1\n" + deviceId + "\n" + timestamp + "\n" + nonce + "\n" + certFingerprint
```

`timestamp` and `nonce` (base64 of 16 random bytes) are the strings sent in the request.
`certFingerprint` is the SHA-256 of the Mac's TLS certificate DER. It is not sent; the Mac uses its own.
`fixtures/session-signature.json` is a fixed test vector. Its key is public: never use it for a real device.

## Events

The envelope is `{seq, type, app, space, payload}`.

| Type | `app`, `space` | `payload` | Meaning |
|---|---|---|---|
| `thread.changed` | set | `{thread}` | A thread changed |
| `thread.done` | set | `{thread}` | A thread's work finished |
| `devices.changed` | `null` | `{}` | Fetch `/v1/devices` again |
| `revoked` | `null` | `{}` | This device was disconnected; close code 4401 follows |
| `resync` | `null` | `{}` | `since` is older than the retained log; fetch everything again |

`seq` increases with every logged event, and a client reconnects with `since` set to the last one it handled.
`revoked` and `resync` are not logged: they carry the newest logged `seq`, or 0 for an empty log.

## chat@1

| Method | Params | Result |
|---|---|---|
| `spaces.list` | `chat-spaces-list-params` | `chat-spaces-list-result` |
| `threads.list` | `chat-threads-list-params` | `chat-threads-list-result` |
| `threads.get` | `chat-threads-get-params` | `chat-threads-get-result` |
| `threads.send` | `chat-threads-send-params` | `chat-threads-send-result` |
| `threads.markSeen` | `chat-threads-mark-seen-params` | `chat-threads-mark-seen-result` |

- A space is a dori-dock profile. `selected` marks the one selected on the Mac.
- Thread `status` is `working`, `waiting` or `done`. `title` is `null` until Dori names the thread.
- Message `role` is `owner`, `dori`, `lane` or `system`.
- A message's content is its `segments`: `text`, `file` (a blob) or `missing_file` (a file that no longer exists).
- `evidence` entries are `url`, `file` (a blob) or `text`.
- Mac file paths never appear: files are blobs, and a missing file keeps only its name.
- `threads.send` needs non-blank `text` or at least one attachment (the SHA-256 of an uploaded blob).
  Omitting `thread` starts a new one. Repeating an `idempotencyKey` never sends twice.

## Push notifications

- iOS receives `push-apns-payload`.
- Android receives `push-fcm-data` as a data-only message with high priority and no `notification` block.
  The app shows the notification itself.
