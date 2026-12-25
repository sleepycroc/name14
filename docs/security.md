# Security

name14 lets a phone act on your Mac, so the daemon trusts nothing it has not paired.

## Threat model

| Threat | Defence | What remains |
|---|---|---|
| Someone on the internet or your local network | Listens only on the tailnet address and loopback | Depends on Tailscale and the macOS network stack |
| Another device in your tailnet | No data without a paired device key | It can reach the port and try to pair or sign in |
| Interception or an impostor server | TLS 1.3 with a certificate pinned at pairing | A pairing link you received from someone else pins their server |
| A leaked pairing code | Single use, 5 minutes, and only useful inside the tailnet | Whoever uses it first is paired; check `name14 devices` |
| A captured session request | Timestamp window and nonce replay check | - |
| A lost phone | Revoke it from the Mac or another phone; idle expiry | Data already on the phone stays until the app erases it |
| A program running as your macOS user | None | It can read the daemon's home and pair or revoke devices |

Every paired device has the same rights, including listing and revoking the others.
The daemon does not rate-limit requests; pairing codes and keys are too long to guess.

## Network

- `name14d` binds the Tailscale IPv4 address (checked to be in `100.64.0.0/10` and on a local interface)
  and `127.0.0.1`, port 7414. It never binds `0.0.0.0` or a LAN address, and does not start without
  a Tailscale address. `--dev-loopback-only` limits it to loopback.
- There is no public ingress: no Tailscale Funnel, tunnel or hosted relay.
- Push notifications are outgoing requests to Apple and Google. Their clear text is always `Dori 작업 완료`.
  The thread title and the thread they open are encrypted (AES-256-GCM) with a key only that phone and the Mac have.
  Those services see when a push is sent, its size and a random value per pairing.
  See [Push notifications](#push-notifications).

## Pinned TLS

On first start the daemon creates an ECDSA P-256 key and a self-signed certificate in `tls/identity.pem`.
The pairing link carries the SHA-256 fingerprint of the certificate, and the phone accepts no other.
Deleting that file changes the identity, and every phone has to pair again.

## Pairing

- `name14 pair` creates a code of 20 random bytes. Only its SHA-256 is stored.
- It is valid for 5 minutes and one device. Repeating the request with the same public key within that time
  returns the same device, so a lost response is harmless.
- The phone generates an Ed25519 key pair and sends the public key; the private key never leaves the phone.
- The phone also creates a push key and sends it over the pinned connection. The phone keeps it in
  its secure storage; on iOS the app shares it with its notification extension through the keychain.
- Every refusal is `401 {"error":"unauthorized"}` with no detail.

## Sessions and replay

- The phone signs its device ID, a timestamp, a 16-byte nonce and the certificate fingerprint
  ([exact bytes](../proto/README.md#session-signature)).
- The timestamp must be within 120 seconds of the Mac's clock, and not older than 120 seconds before the
  daemon started.
- A nonce is accepted once per device in 10 minutes, also across daemon restarts.
- The session token is 32 random bytes, valid for 15 minutes, and held by the daemon only in memory, as a hash.
- `revoked` and `expired` are told only to a caller that proves it holds the device key or a token.
- `POST /v1/pair` and `POST /v1/session` are the only routes that work without a token.

## Revocation

Every request and every event sent on a WebSocket checks the registry, not just the token.
Revoking a device, from the Mac, from a phone or by expiry, immediately rejects its tokens, closes its
WebSockets with code 4401, deletes its push tokens and push key and tells the other devices.
A revoked device cannot come back; it has to pair again as a new one.

When disconnecting fails because the Mac cannot be told, the app offers to erase the registration on the phone
only. If you choose that, it first queues a revoke: it keeps the old device ID, addresses, certificate fingerprint
and signing key in the phone's secure storage for this only. The phone then stays paired on the Mac until it can
tell it. It tries again when it starts, returns to the foreground or gets a network connection, and on a timer while
it is open, waiting 30 seconds at first and at most 5 minutes between tries. It deletes the entry once the Mac
confirms.

Until the Mac confirms, it may still send pushes. The erased phone can no longer decrypt them and does not show
them. On iOS a silent notice remains when the app is not open. If the app's notification extension fails to run or takes longer than
about 30 seconds, iOS shows the push as it was sent, which says only `Dori 작업 완료`.

Storage failures can leave no queued revoke, and then the phone never tells the Mac:

- If only queueing fails, the phone is erased and the pairing screen asks you to remove it on the Mac.
- If secure storage cannot be written at all, you may instead see only
  `연결은 해제됐지만 저장된 정보를 지우지 못했어요.` with a `다시 시도` button, which says nothing about the Mac.
  Retrying can finish the erase but does not queue the revoke.

Whenever a phone-only erase shows any error, and whenever a phone is lost or wiped, revoke it on the Mac:

```text
name14 devices
name14 devices revoke <id-or-prefix>
```

## Push notifications

- Each device gets a random pairing ID when it pairs, and every push to it carries that ID. The phone does not
  show a push for another pairing and ignores a tap on it.
- The phone creates an AES-256-GCM key for each pairing. The thread it is about, including its title, is
  encrypted with it. The visible alert is always `Dori 작업 완료` until the phone decrypts the content.
- A phone that paired without a key gets that alert with no thread title. For an Android phone of this kind,
  Google also sees the app, space and thread IDs and an event number, because older versions of the app show
  nothing without them. The thread title is never sent in clear.
- iOS has no way to drop a push without the notification-filtering entitlement, which Apple grants on request.
  While the app is not in the foreground, its extension turns a push from another pairing into one silent entry
  with no content of that push.

## Shared files

The daemon copies a file from the Mac for the phone only if the local dori-dock CLI reports it in the thread
the phone or the adapter's watch is reading, and it is either:

- reported there as dori-dock's own copy of an attachment (`managed`), or
- named by a reply from Dori or a lane, as a file or as evidence.

Text written by the owner never causes any other file to be copied, also when the text of a later reply repeats
the path; a reply that lists it as its evidence does share it. Inside dori-dock's attachments directory only
managed copies are shared, and a path there must still resolve inside it, so a symlink cannot lead out.
name14 takes all of this from `dori-dock api messages` and reads none of dori-dock's private files.

Evidence can name a file relative to the profile's working folder in dori-dock. Such a file is shared only if it
really is inside that folder: a path that leads out with `..` or through a link stays private, and the phone shows it
as text. A full path in evidence is shared wherever it is, except inside dori-dock's attachments directory.

These rules compare the real files and folders, not how a path is written. One folder can have several paths, such as
`/tmp` and `/private/tmp`.

`managed` means that dori-dock recorded the copy in its own store and that the file is inside the real attachments
directory. name14 trusts that store, including its attachment index: anyone who can write to it already runs as you
and can read your files, so writes to it are outside the threat model. An entry that leads outside the real
attachments directory is still refused.

A file the phone sends is copied to `outbox/` in the home as `<position>-<name>` for dori-dock to read. When
the daemon shows that message again, it removes those names (and their full outbox paths) from the text and
shows the files instead. It does so only for messages sent through the outbox, and only where the name stands
on its own; all other text is left as written.

## Retention

The phone chooses at pairing: disconnect after 7, 30 or 90 days without use, or never.
Use is a request, or an open WebSocket (recorded every 10 minutes). The daemon checks on each request and
sweeps every minute.

Revocation does not delete files or messages stored on the Mac.

## Files on the Mac

The daemon's home is `~/Library/Application Support/name14` unless configured otherwise.

| Path in the home | Mode | Contents |
|---|---|---|
| `.`, `tls/`, `bin/`, `logs/` | 0700 | Only your user can enter the home |
| `registry.db` | 0600 | Public keys, device names, code hashes, push tokens and keys, events |
| `tls/identity.pem` | 0600 | TLS private key and certificate |
| `admin.sock` | 0600 | The `name14` command's channel; no network access |
| `blobs/` | 0700 directories, 0600 files | Shared files, not encrypted, never deleted automatically |
| `outbox/` | 0700 directories, 0600 files | Copies of files sent from a phone, never deleted automatically |
| `bin/*` | 0755 | Installed programs |

`push.json` and the key files are yours to create; give them mode 0600.
Logs do not contain pairing codes or session tokens.

## Development switches

`NAME14_DEV=1` enables `POST /v1/dev/push-token` and the `--dev-retention-offset` flag, which shifts
only retention checks. `name14 pair --dev` adds loopback and emulator addresses to the link.
The LaunchAgent sets none of these.
