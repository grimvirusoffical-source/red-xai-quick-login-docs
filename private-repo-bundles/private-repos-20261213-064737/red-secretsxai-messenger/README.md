# Red-SecretsXAI Messenger (iOS)

This is a native SwiftUI app plus an iMessage extension. It wraps the Red-SecretsXAI core (`librsx`, C ABI `rsx.h`) and does not change it.

- **Lite (per-message keys):** ratchet-sealed text. It works as an iMessage bubble or as an SMS text link, and it runs inside the Messages drawer.
- **Full QR:** a pair-keymap RXAI container drawn as a red-X QR PNG by the unmodified Python encoder, running in the app. It's sent as an iMessage image.
- **Read RedXAI QR:** an 8-second, capture-aware reveal. It refuses or hides on recording, mirroring, screenshot, backgrounding or leaving the screen, and goes idle afterwards.
- **Pairing:** a passphrase-locked invite (AirDrop, file or QR) plus an 8-digit safety code. Keys live in the Keychain, which needs a passcode and Face ID.

## Files and folders (rsx only)
Any file or folder can be sent: photos, videos, audio, documents, whole folders.
- **Packaging and encryption:** rsx's own streaming folder archive, `rsx_encrypt_folder` / `rsx_decrypt_folder` (RSXA v1 inside RSX3 v2, block-streamed file to file, with LZ that rsx skips for already-compressed types). A single file is sealed as a one-item folder so its name survives. There is no other archive or crypto code. JF's CLI and SDK `decrypt_folder` open these files.
- **Carriers** (picked by size, with a manual override):
  - **Red-X QR image(s):** one image up to ~16 KB sealed. Bigger payloads use JF's `fountain_encode` multi-image set (scheme 1, ~25% repair, so any k of n images rebuild it). Auto mode uses QR up to 4 images; QR can be forced up to 64 images.
  - **One `.Red_SecretXAI` file:** used for anything larger. This is the quick option for videos.
- **Receiving:** open from the Share sheet or Quick Look ("Red-SecretsXAI"), Files, Photos, or paste. Files are decrypted to a temp folder. Preview goes through the Read RedXAI QR reveal (capture checks, short reveal, a clip's own length up to 3 minutes). Save or Share is a separate step. Temp files are deleted when the screen closes.
- **Memory:** sealing and opening files always happens in the app; the Messages drawer hands off. Archives stream, so file size isn't limited by memory. QR sets are bounded (64 images x 16 KB).

## Layout
| Path | What |
|---|---|
| `Packages/RSXKit` | Swift wrapper over the rsx C ABI, plus messenger framing. It's an SPM package for box/CI tests; `project.yml` builds the same sources as `RSXKit.framework` |
| `App/` | Container app: pairing, Full QR composer, Read RedXAI QR, link handling, `EmbeddedPythonQREncoder` |
| `MessagesExtension/` | iMessage drawer: Lite send/read, Full hand-off, Send QR, Read RedXAI QR |
| `Shared/` | Config, App Group stores, Keychain vault, capture monitor, secure canvas, reveal view |
| `Native/PyHost` | C host for the embedded interpreter (app only) |
| `Native/ios-overrides/hw_ios_stub.cpp` | Our stand-in for rsx's IOKit-only `hw_macos.cpp`, which isn't built for iOS |
| `Python/bridge/rsx_qr_bridge.py` | Calls `redsecretsxai._image.encode_image` (unmodified) |
| `Config/` | Info.plists, entitlements, ExportOptions |
| `Portal/` | `rs.red-xai.com` static page and the apple-app-site-association file |

## Build (Mac with Xcode 26+, Apple silicon)
```sh
export RSX_SRC=/path/to/red-secretsxai      # private rsx checkout (never committed here)
Scripts/sync-rsx.sh                         # byte-identical copy + sha256 check
Scripts/build-rsx-xcframework.sh            # Vendor/RSXCore.xcframework (device + simulator)
Scripts/fetch-python.sh                     # Vendor/python: Python.xcframework + numpy/Pillow iOS wheels (pinned sha256)
xcodegen generate                           # optional; RedSecretsXAI.xcodeproj is checked in
open RedSecretsXAI.xcodeproj                # scheme RedSecretsXAI
```

The simulator is arm64 only, because the iOS wheels are arm64.

## TestFlight
1. In App Store Connect (web), create the app `com.redxai.secretsxai` under team NZPU8H843J.
2. Create an API key with the App Manager role.
3. Run `ASC_KEY_ID=… ASC_ISSUER_ID=… ASC_KEY_PATH=…/AuthKey_….p8 Scripts/testflight.sh`.
4. In TestFlight, answer export compliance: the app uses non-exempt encryption (its own custom crypto). Then add an external group, turn on its public link, and put that link in `Portal/index.html`.

## Tests (box / Linux or macOS)
`Scripts/test-box.sh` runs the RSXKit tests (18) and the PyHost embedding round trip.
