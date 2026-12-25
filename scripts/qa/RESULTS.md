# Simulator scenario results

Run on 2026-12-26 on an iPhone 17e simulator (iOS 26.5) and the `tenchain_pixel` Android emulator, one device at a time.
dori-dock was built from `23fc9e5`. S1-S6, S9 and the Android half of S7 ran on name14 `7834c2e`; the rest ran on
`efed66b`. Two exceptions: the fresh iOS install in S4 was `efed66b`, and Android was still on `7834c2e` when it was
revoked in S8.

A second run on the same day, on name14 `d30a3a4`, added the Android paste-link pairing (S1), the change of Macs (S8, S10)
and the file names. It used two daemons with separate homes, A as the old Mac and B as the new one.

A third run, on name14 `9c1f235`, tapped an encrypted push on the iPhone with the app closed (S10).

The evidence files are `.omo/evidence/remote-bridge/task-13-<name>` in the main checkout and are not in Git.

| Scenario | Result | Evidence | Proven | Owner check |
|---|---|---|---|---|
| S1 Pairing | PASS | `S1-*` | Both phones paired by link, iOS for 30 days and Android until disconnected. On Android the app's paste button filled the empty field with the exact link (`S1-android-paste-*`). `name14 devices` and both phones listed both. Android used the tailnet address. | Scan the QR code with a real camera |
| S2 Sending | PASS | `S2-*` | From each phone: a new thread, a reply, a voice message, an image and a PDF. dori-dock showed them with source `voice` and the files. | Speak into a real microphone: the speech text was injected |
| S3 Thread list | PASS | `S3-*` | Lists, statuses, search and both profiles matched dori-dock. A reply, lane report, file and evidence link opened. | None |
| S4 Unpaired | PASS | `S4-*` | A fresh install showed only pairing. Every route answered 401 without a token, and so did an unregistered key. The LAN address refused the connection, and there is no funnel. | None |
| S5 Another network | PASS | `S5-*` | `node1`, on another LAN, paired, listed and opened threads, sent a file, downloaded it with the same SHA-256 and received a live event. | Use a phone on mobile data |
| S6 Persistence | PASS | `S6-*` | After a force-quit both apps opened the list without pairing. After a daemon restart both reconnected and showed a new event. | None |
| S7 Retention | PASS | `S7-*` | At +721h the 30-day iPhone returned to pairing and said why. At +8760h the Android phone still worked. | None |
| S8 Revoking | PASS | `S8-*`, `S8b-*` | Android showed pairing within 0.5 s of `name14 devices revoke`, and iOS kept working. The iPhone then disconnected itself and left the list. Each phone also erased its pairing while A was stopped and paired with B; once A was back and the app was opened, A dropped the phone by itself. | None |
| S9 Durable files | PASS | `S9-*` | With the app cache empty and dori-dock's attachments moved away, sent files and a Dori file that was never opened before still opened. | None |
| S10 Push | PASS | `S10-*`, `S10b-*`, `S10c-*` | A finished thread sent APNs and FCM requests to fakepush. With the app closed, each phone showed "Dori 작업 완료", and tapping it opened the thread. After the change of Macs, A's push to the old registration showed nothing on Android and never the thread title on iOS, while B's push showed its title on both. On iOS the daemon's exact encrypted push, with no thread in clear text, started the closed app on tap and opened its thread, not the newer one. With a wrong pairing value the same push opened only the list. | Real delivery, see below |

## Limits

- **S2:** the image sent from iOS was a stock photo, not the prepared test image, so only the PDF was compared with its
  original on iOS. On Android both files were.
- **S5:** the first attempt stopped when SSH to `node1` timed out, before name14 was involved. The second passed. The path was
  a relay (DERP) the first time and direct the second.
- **S8:** the `401 revoked` answers were read with `name14-devclient`, because the phone's token cannot be taken out of its keystore.
- **S8, S10, change of Macs:** without a Firebase project Android gets no FCM token, so QA put a stand-in into both registries.
  The iPhone registered its own simulator tokens.
- **S10 on iOS, push from an old pairing:** without Apple's notification filtering entitlement iOS cannot hide it completely. It
  shows one silent entry without content, "다른 연결에서 온 알림을 숨겼어요." If the notification extension gives no answer, iOS
  shows only "Dori 작업 완료", with sound. `simctl push` skips the extension, so the committed filter ran in a helper app on
  the phone with its real pairing and key, and the content it returned was pushed. APNs through the extension is not proven.
- **S10:** the payloads recorded by fakepush were delivered with `simctl push` and an `adb` broadcast. The FCM token was synthetic.
  A real FCM token and delivery to a closed app need the owner's Firebase project. Real APNs needs the owner's Apple
  Developer membership, available from 2027-10-25.

## Found on the way

None of these failed a scenario. The first two are fixed in `d30a3a4` and were checked again on both phones (`files-*`).

- A photo lost its name: `20.png` from Android, `image_picker_<id>.jpg` from iOS. It now arrives as `사진_<date>_<time>.png`.
- The file viewer's title started with the SHA-256. It now shows the file name.
- Once a file was gone from the Mac, the message text also showed its name, such as `0-20.png`, next to the file that still
  opened. `d30a3a4` has a fix with tests; it was not checked on a phone again.

## Tooling notes

- On Xcode 27.3 `simctl pbcopy` left the simulator's clipboard empty, so iOS text was typed by a temporary entry point and a UI test.
- Device Hub, which replaces Simulator.app, seems to boot the simulator it shows again after a shutdown. Quit it first.
- iOS keeps the keychain when an app is uninstalled, so a reinstalled app can still hold the pairing of an earlier run.
- The iOS build with Firebase could not fetch its Swift packages until it ran with `GIT_CONFIG_GLOBAL=/dev/null`.
  The rewrite of GitHub links to SSH in the global Git config is the likely cause.
