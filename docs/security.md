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
  For an Android phone that paired without such a key, Google also sees the app, space and thread IDs and an event
  number, because older versions of the app show nothing without them. The thread title is never sent in clear.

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
  A phone that paired without one gets notifications without a thread title until it pairs again.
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

A phone that erases its registration while the Mac is unreachable stays paired on the Mac until it can tell it.
The app keeps the old device ID, addresses, certificate fingerprint and signing key in the phone's secure storage
for this only. It tries again when it starts, returns to the foreground or gets a network connection, and at least
every 5 minutes while it is open. It deletes the entry once the Mac confirms.

Until then that Mac may still send pushes. The phone can no longer decrypt them and does not show them. On iOS a
silent notice remains when the app is not open. If the app's notification extension fails to run or takes longer than
about 30 seconds, iOS shows the push as it was sent, which says only `Dori 작업 완료`.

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
| `bin/*` | 0755 | Installed programs |

`push.json` and the key files are yours to create; give them mode 0600.
Logs do not contain pairing codes or session tokens.

## Development switches

`NAME14_DEV=1` enables `POST /v1/dev/push-token` and the `--dev-retention-offset` flag, which shifts
only retention checks. `name14 pair --dev` adds loopback and emulator addresses to the link.
The LaunchAgent sets none of these.
