# Red-SecretsXAI Messenger: Phase 1 research and plan

Owner: JF (Red-XAI LLC). Status: research and plan only. Nothing is built, and JF's Mac was not touched.
Written Dec 9, 2026 (America/New_York). Revised the same day for JF's t344u additions (Full includes the barcode; "Read RedXAI QR" timed viewer).

Hard rules this plan keeps:
- rsx is never edited or reimplemented. It is only wrapped or bridged. Where a faithful wrap is impossible, this plan says so and lists options (section 2.4). No silent ports.
- Native only (Swift/SwiftUI plus the repo's own C++ core). No web wrapper.
- No public mention of Grok, AI or bots in the app, its copy, the portal page or the listing.
- No secrets or keys appear in this document or in logs. Examples use dummy values.

---

## Phase 2 status (Dec 9, 2026). This section overrides anything older below

**Naming: QR.** JF calls the Full image a QR code. rsx has no QR-code library (no qrcode, segno or zxing). The only image carrier is the red-X micro-digit PNG, and JF's own docs call it QR-style:
- `Red-SecretsXAI-Docs/docs/Home.md:5`: "(sometimes called QR-style conversion in product talk). There is no separate QR-code command."
- `Red-SecretsXAI-Docs/docs/Red-X-PNG.md:7`: "People sometimes call this step QR-style conversion... There is no `qr` command and no separate QR library"
- `Red-SecretsXAI-Docs/docs/FAQ.md:7`: "Where is the QR-code command? There isn't one. The delivery step is a red-X PNG"
- The encoder is `red-secretsxai/redsecretsxai/_image.py::encode_image` (Python). The decoder is `core/include/rsx_image_exp.h::rsxi_decode_image` (C++). The only "qr" matches in rsx are ChaCha quarter-round functions (`_image.py:109`, `core/src/cipher/chacha20.cpp`, `rsx_crypto.py`, `chaff.py`, `look.py`).

So the red-X PNG is the Full carrier, and the UI calls it "QR" and "Read RedXAI QR". Older wording below that says "barcode" means this same red-X PNG.

**Decisions taken**
- **D1: embedded Python.** BeeWare Python-Apple-support 3.14-b15 (Python 3.14.11), numpy 2.5.2.post1 iOS wheels (BeeWare channel) and Pillow 13.0.0 iOS wheels (PyPI). Both ship, so no fallback was needed. JF's `encode_image` runs unmodified inside the app only. The Messages extension never loads Python.
- **Install: TestFlight public link.** That link is also the Red Secrets Portal link (`rs.red-xai.com` → TestFlight).
- **rsx untouched.** `Scripts/sync-rsx.sh` copies it byte-for-byte (sha256 verified). IOKit `hw_macos.cpp` is left out of the iOS build and replaced by our own `Native/ios-overrides/hw_ios_stub.cpp` (no keychain hardware binding on iOS: returns -1).
- **Lite is labelled "per-message keys",** not forward secrecy.

**Recommended core changes for JF (not made; his call)**
1. Guard `core/src/util/hw_macos.cpp` with `#if TARGET_OS_IPHONE` (or exclude it from CMake on iOS), so the stub is no longer needed.
2. Ratchet state export/import in the C ABI. Today the app re-derives position from the master + an index (`advance(to:)`). A real export would let it persist a chain without keeping the master in the Keychain.

**Built and tested on the box (Linux)**
- 18/18 RSXKit tests. They cover: the wrapper, pairing, Lite, Full containers interoperating with JF's Python SDK in both directions, a red-X QR made by JF's Python encoder and read by the C++ decoder, and the reveal state machine.
- The PyHost C embedding test: init with isolated config, JF's encoder, then librsx decode. The round trip is byte-exact.

Not compiled yet: the iOS UI sources (`App/`, `MessagesExtension/`, `Shared/`). They need Xcode on a Mac.

**Blocked**
- JF's Mac "XLR1 Mac" is offline. The other machines are iPhones.
- There's no App Store Connect API key on the box. The only one known is a GitHub secret in the public Red-XAIHost-8612 repo, which can't be used without putting rsx in a public repo.
- App record creation is web-only.

See README.md for the build steps.

## Files and folders: what rsx supports (Dec 9, 2026)
- **Single file:** `rsx_encrypt_file` / `rsx_decrypt_file` (`core/include/rsx.h:283-286`), a whole-file RSX3 stream with atomic rename and cancel. It carries no file name. The Python SDK adds a name+size header in memory (`redsecretsxai/_librsx.py:1348` `_pack_file_payload`, `:1747` `encrypt_file` reads the whole file).
- **Folders:** `rsx_encrypt_folder` / `rsx_decrypt_folder` / `rsx_archive_preview` (`rsx.h:247-256`, `core/src/archive/archive.cpp`: "RSXA v1 streaming archive inside RSX3 v2, safe extraction"). It does block streaming (`archive.cpp:154-177`) with optional LZ (`RSX_ARCH_COMPRESS`, `rsx.h:228`) and refuses unsafe paths. **The messenger uses this for everything,** single files included, so names survive and big files stream.
- **Streaming / chunking:** `rsx_stream_encrypt_open` / `write` / `read` / `final` (`rsx.h:159-166`, `core/src/format/stream.cpp`, RSX3 v2 chunked). The archive is built on it.
- **Multi-image:** `redsecretsxai/fountain_encode.py` (`pack` / `unpack`, RXFC v2 chunks with a SHA-256 package digest, scheme 0 split or scheme 1 LT fountain; `encode_chunks` / `decode_and_reassemble` / `write_package` / `read_package`). Documented in `Red-SecretsXAI-Docs/docs/Red-X-PNG.md:84-107` (`split` / `join`). It's Python only, so it runs in the app's embedded Python. The messenger calls `pack` plus `encode_image` one image at a time (not `encode_chunks`, which keeps every PNG in memory). Each PNG is decoded with librsx `rsxi_decode_image`, then reassembled with `unpack`.
- **Image capacity measured on the box:** 4 KB → 1.6 MB PNG, 32 KB → 12 MB PNG (2000 px), 128 KB → 47 MB PNG. The encoder writes stored (uncompressed) deflate, so the per-image payload is set to 16 KB (~6 MB PNG).

## 0. One-paragraph summary

rsx is a from-scratch C++17 crypto core (`librsx`, frozen C ABI v2.13, Argon2id + ChaCha20-Poly1305 + HKDF-SHA256, Apache-2.0) with SDKs for Python, C++, C#, Java, JS and a thin Swift package. The "barcode" is not a QR code. It is the **red-X PNG**, a keyed micro-digit carrier image with Reed-Solomon error correction. The reference encoder is Python only (numpy + Pillow). The C++ core has a frozen decoder and render primitives, but no end-to-end C++ encoder yet. So an iPhone app can wrap `librsx` and the C++ image decoder faithfully today. It cannot make the red-X PNG on-device without either getting a C++ encoder from the image engineer or approving a port (decision D1). iOS cannot merge into Messages. The honest design is a container app plus an iMessage extension plus an https "Red Secrets Portal" link. Lite is the forward-secure ratchet, Full is the RXAI/RSX3 container delivered as a red-X PNG image, and a timed "Read RedXAI QR" viewer reveals results briefly with capture checks.

---

## 1. What rsx actually is (per the repo)

### 1.1 Sources read
- Public docs repo `grimvirusoffical-source/Red-SecretsXAI-Docs`, cloned to `/workspace/Red-SecretsXAI-Docs` (README, SECURITY, all 19 `docs/*.md`, site/ HTML mirror). It is documentation only. The README says the implementation repo is private.
- `/workspace/red-secretsxai/` (the private implementation checkout, read-only): `README.md`, `SPEC.md`, `NOTICE`, `LICENSE`, `natives/PLATFORMS.md`, `sdk/README.md`, `sdk/swift/*`, `core/include/rsx.h`, `core/include/rsx_image_exp.h`, `core/CMakeLists.txt`, `core/src/**` (6.7k lines), `docs/spec/*`, `redxai/_easy.py`, `redsecretsxai/_image.py`, `packages/cpp/include/redxai/encrypt.hpp`.
- Two read-only experiments, written to /tmp only: a Python round-trip, and a decode through the C++ `librsx_image` (section 1.5).

### 1.2 Visibility and licensing
- Implementation repo: private. The public docs repo says reading it grants no source access. Source-checkout and build instructions need "separately authorized source access". JF owns it, so the app build uses the private checkout directly (a git submodule or a vendored copy that never goes public). **Do not copy rsx source into any public repo.**
- License: Apache-2.0, Copyright 2026 Red-XAI LLC. `NOTICE` reserves the Red-SecretsXAI / Red-XAI / `.Red_SecretXAI` / red-X logo trademarks. JF is the owner, so using them is fine. The app must still carry the NOTICE and LICENSE text in its credits screen if it ever ships beyond JF's own devices.
- Public packages: PyPI `red-xai-encrypt` is public (0.3.0 on PyPI, docs say 0.3.1). The npm package was not found in the registry. The wheel is Linux x86_64 only, so it is no use for iOS.
- Status: pre-audit (public SECURITY.md and docs). Do not market this as audited or "unbreakable".

### 1.3 Language, runtime, APIs
- Core: C++17, no third-party crypto, behind a frozen C ABI (`core/include/rsx.h`, ABI 2.13). Argon2id, ChaCha20-Poly1305, HKDF-SHA256, BLAKE2b, SHA-256/512, Ed25519, HOTP/TOTP, Shamir and PHC strings are all in-tree.
- SDKs are thin bindings over the same C ABI: Python (`redxai`, `redsecretsxai`), C++ (`<redxai/encrypt.hpp>`), C#, Java 21 (FFM), JS (N-API and WASM), and Swift.
- **Swift SDK (`sdk/swift`)** is a SwiftPM package with a C target `CRsx` (a copy of `rsx.h`) and a Swift target `RedXAI`. It currently binds only the 2.13 primitives (Ed25519, SHA-512, SHA-1, HOTP/TOTP, PHC). It does **not** yet wrap sessions, RSX3, ratchet, bands or the easy API. It is still useful because `CRsx` already exposes the whole C ABI to Swift.
- Platform binaries: prebuilt for Linux x86_64/aarch64 and Windows x86_64 only. **There is no macOS or iOS build.** `natives/PLATFORMS.md` lists darwin as MISSING, and the notes say the Apple code paths were never compiled.
- Key facts that shape the design:
  - Argon2id default is **256 MiB, t=3, p=4**, hard-coded in the shipping build (env overrides exist only in test builds). Opening a session or keymap costs that much memory every time.
  - `rsx_session` needs a keymap file path (KXAI). In-memory sealing exists: `rsx_seal3`/`rsx_open3` (RSX3), `rsx_sealc`/`rsx_openc` (RSXC bands).
  - `rsx_ratchet_*` needs only a 32-byte master and 16-byte salt. It does not use Argon2.
  - The "easy API" container (RXAI v2) and the `RXAI2.` text token are implemented per SDK, not in the core. The spec is documented in `redxai/_easy.py` and mirrored in `encrypt.hpp`.

### 1.4 Modes (how rsx holds keys) and its feature set
| Item | What it is |
|---|---|
| **Password mode** | The sealed output embeds an ephemeral Argon2id-wrapped KXAI keymap. The file plus the password is all you need. One Argon2id per seal and per open. |
| **Port mode** | Keymap lives in `.red-xai-port/session.kxai`, apart from the data. The sealed output carries no keymap. This is smaller and faster per message after the session is open. |
| RSX3 | Authenticated 64 KiB-chunk stream, ChaCha20-Poly1305, wire version byte 4. |
| RSXC | Capability container with 10 size bands (383 B to about 64 MiB total). It hides length. |
| RSXO | Optional outer ARX-Feistel layer. |
| RSXA | Archive for folders. Not needed here. |
| RSXD | Decoy (duress) slots. Not needed here. |
| RSXS | Shamir key cards. |
| Ratchet | Forward-secure message series (`RSXR2` blobs): 1 version byte + 12 nonce + 8 masked index + ciphertext + 16 tag = **37 bytes overhead**. |
| Hardware binding | KXAI v4 binds a keymap to one machine. Not usable for a keymap that two phones must share. |

### 1.5 The "QR": red-X PNG
- The docs are explicit: there is **no QR command and no QR library**. The product's barcode is the **red-X PNG**, a lossless PNG of keyed micro-digit glyph art. It carries opaque ciphertext with Reed-Solomon (255,223) interleaved ECC, pilots, chaff and a public header strip. It never sees a password or plaintext.
- Reference encoder `redsecretsxai/_image.py::encode_image` (Python, numpy + Pillow, about 1,300 lines plus helper modules). `decode_image` and `decode_robust` (damage recovery) are also Python.
- C++ side (`core/include/rsx_image_exp.h`, experimental, not in the frozen v2 ABI): Reed-Solomon, keyed layout, PNG read/write (padded writer), renderer primitives (`rsxi_tile`, `rsxi_blur`, `rsxi_gloss`, `rsxi_glyph_atlas`, `rsxi_chaff_layout`, ...), and **`rsxi_decode_image` (frozen v2.2 reference decode path)**. There is **no `rsxi_encode_image`**. The header comment in `_image.py` says "the C++ port tracks this file".
- **Verified here:** a 19-character message sealed in password mode gave a 348-byte RXAI container, `encode_image` made a 260x260 px PNG of about 203 KB, and the C++ `rsxi_decode_image` (from `core/build-goport/librsx_image.so`) returned bytes identical to the Python `decode_image`. So an on-device C++ decode is realistic. On-device encode is the gap.
- Sizes measured with the repo's `capacity.plan`: 348 B -> 260x260 px, 1,000 B -> 390 px, 4,000 B -> 725 px square. PNGs are padded to a fixed per-band IDAT ceiling, so even a tiny message is roughly 200 KB. It is a lossless, deliberately noisy image, so it will not compress further.
- Doc rule: the carrier must travel lossless. "A JPEG, a messenger recompress, or a photo of the screen is not a supported carrier." This drives the SMS/MMS and iMessage handling below.
- Related documented pieces we can reuse: `split`/`join` (fountain-coded multi-PNG sets, scheme 1 tolerates a missing piece), `rerender`, and `capacity.plan`.

### 1.6 What the docs do NOT give us (gaps to be honest about)
1. No macOS/iOS `librsx`. It must be built for arm64 iOS and the simulator. The core has never been compiled on Apple (see 2.3 for expected problems).
2. No on-device red-X PNG encoder (C++ or Swift).
3. The Swift package binds primitives only. Session, ratchet, seal/open, bands and RXAI container code must be added as a Swift **wrapper over `rsx.h`** (thin binding, no algorithm code).
4. The ratchet API cannot export its internal state. Only the index is readable. See 2.2 for the effect on forward secrecy.

---

## 2. How Lite, Full and QR map to rsx

JF's t344u change: **Full now includes the barcode modes**, so Full sends the physical red-X image. The standalone "Barcode" level is folded into Full as its default delivery. The composer shows two levels. Lite is quick text. Full always sends the red-X PNG.

| Level | rsx feature chain | Delivered as | Notes |
|---|---|---|---|
| **Lite** | Paired master + salt -> `rsx_ratchet_create` -> `rsx_ratchet_seal` (RSXR2 blob). UTF-8 text. Two chains per pair (A->B and B->A, different random salts, same master). | iMessage: `MSMessage` whose URL carries the blob. SMS fallback: plain text `RXR1.<base64url>` plus portal link. | Smallest overhead (37 B). No Argon2, so it runs in the extension. Forward-secrecy caveat below. |
| **Full** (default carrier: **Barcode PNG**) | Paired session (port-mode keymap) -> RXAI v2 container (header, flag text, name "text") -> `rsx_seal3` with the container header as AAD (same layout as the SDK easy API) -> `encode_image` -> red-X PNG. | Image attachment via `MSConversation.insertAttachment`, so the actual barcode picture is sent. | Matches the docs' "full-security delivery path". Python, JS, C# and others can open the same file with `decrypt_file` (Python reads the PNG directly), which is a useful test oracle. |
| Full, carrier option: **Split barcode set** | Same, then fountain `split` (k-of-n PNGs). | Several images attached. | For long messages or attachments. Tolerates a missing piece with scheme 1. Needs the split code in the encoder gap (D1). |
| Full, carrier option: **Text token** | Same container, no image step. `RXAI2.` + base64. | Plain text. | Only as an explicit SMS fallback toggle. It is not the barcode, so the UI labels it "Full (text)" so JF always knows what was sent. |
| Optional hardening (spike first) | `rsx_sealc` size band + `rsx_outer_wrap` (RSXO) before the image step. | Same PNG. | Hides message length and mangles the header. Do not enable until the spike confirms the other SDKs and `decode_image` still open it. |

### 2.1 Pairing (shared key)
rsx sessions are symmetric. Both phones must hold the same keymap, so "pairing" means moving a keymap safely:
1. Phone A creates a port-mode keymap (`session.kxai`), 256-bit KEK sealed by a pairing passphrase using Argon2id. This runs in the container app.
2. A also generates the ratchet master (32 random bytes via `rsx_random`) and two salts (16 B each).
3. A exports a **pairing bundle**: `rsx_keymap_backup` (Argon2id-wrapped, safe to transmit) plus the master/salts sealed with `rsx_seal3` under the session. Delivery is AirDrop or the Files share sheet in person. If it travels by iMessage it goes as a red-X PNG via the Full pipeline. **The passphrase goes by voice or another channel, never in the same thread.**
4. Phone B imports with the passphrase, then both show an 8-digit **safety code** (SHA-256 / HKDF over the bundle via rsx primitives, shown as digits) to compare by voice. This catches a swapped bundle.
5. Do not hardware-bind this keymap (KXAI v4). It must be portable between two phones.
6. Use `rsx_session_open_pinned` with a pin file in the App Group so a rolled-back keymap is detected.

### 2.2 Honest crypto caveats to tell JF
- **Ratchet forward secrecy is weakened on a phone.** Because the API cannot export or import the tip, the app has to persist the master and fast-forward to the current index on each launch. Anyone who obtains the stored master can derive past message keys. True forward secrecy needs an export/import for ratchet state in the core, a request for the core owner. Until then say "per-message keys", not "forward secure".
- **The ratchet is strictly in order** (`RSX_E_FORMAT` for a skipped or replayed blob). iMessage can reorder or drop. Plan: on `RSX_E_FORMAT` the receiver rebuilds a fresh ratchet from the master and tries a bounded window of steps (default 256). That recovers out-of-order and late messages without touching rsx internals. Message loss never blocks the chat, but the cost grows with the window.
- **Pre-audit.** Same as the repo says.

### 2.3 Building librsx for iOS (wrap, do not port)
- Plan: compile the existing `core/src/**` C++ sources (plus the image decoder sources) with the Apple toolchain into **one static XCFramework** (`ios-arm64` and `ios-arm64-simulator`). No source changes to algorithm code. Use CMake with `-DCMAKE_SYSTEM_NAME=iOS`, or an Xcode target that lists the files.
- Known compile risks, found by reading the code:
  - `core/src/util/hw_macos.cpp` includes `<IOKit/IOKitLib.h>`. IOKit is not in the public iOS SDK, so it will not compile for iOS. The file is marked "compiles only on Apple, UNTEST". iOS needs a `TARGET_OS_IPHONE` guard (for example skip `platform_uuid_label`). That is a **packaging guard, not an algorithm change**, but it is still an edit to JF's core, so **ask the core owner to add it** instead of patching locally.
  - `rsx_image` CMake uses a Linux linker version script, so the image sources must be built directly into the XCFramework, not through that target.
  - ChaCha20 SIMD is x86-only and guarded, so arm64 uses the scalar reference. This is slower, fine for messages.
  - Image PNG writer wants system zlib. iOS ships libz, so link `-lz`.
  - `mlock`/`madvise` paths are Linux/POSIX, harmless on Darwin.
- Add the Swift wrapper `RedXAI` (SwiftPM, depends on `CRsx`): session, `seal3/open3`, `sealc/openc`, ratchet, RXAI container pack/unpack (a Swift transcription of the container *layout* in the docs, byte-checked against the shared vectors in `vectors/` and the Python easy API), and the image decoder binding. This is wrapper code only.

### 2.4 The one thing that cannot be wrapped: on-device red-X encode
- Fact: encode lives only in Python. There is no C/C++ entry point. The honest options:
  - **A (recommended)** Ask the image engineer for a C++ `rsxi_encode_image`, which the notes call the "v0.4 image layer". We link it unchanged. Phase 2 ships Lite and Full-as-text-token first, and flips Full to the barcode when it lands.
  - **B** JF approves a **bit-exact port of the orchestration** of `_image.encode_image` into C++, built on the existing `rsxi_*` primitives. The encoder has a `deterministic=True` mode, so equality can be tested byte-for-byte against Python on the vectors. It is still a port, so it needs JF's explicit yes and the image engineer's review.
  - **C** Embed CPython + numpy + Pillow (BeeWare-style iOS builds) in the **container app only**, then call `redsecretsxai._image.encode_image` unchanged. This is faithful and needs no port, but it adds roughly tens of MB, and it cannot run inside the Messages extension (memory). Composing happens in the app and returns via the App Group.
  - **D** Encode off-device. The image layer only touches ciphertext, so this is crypto-safe, but it needs a network service. **Not recommended** (native-only, availability, trust surface).
- Decode on-device needs no port: `rsxi_decode_image` is a frozen reference decoder and was byte-identical to Python in the test above. `decode_robust` (damaged images) is Python only, so do not promise recovery from photos or scratches on-device.

---

## 3. Architecture

### 3.1 Targets (Xcode project `RedSecretsXAI.xcodeproj`, SwiftUI, Swift 6 mode)
| Target | Type | Role |
|---|---|---|
| `RedSecretsXAI` | iOS App | Onboarding, pairing, key vault UI, contacts, settings, composer fallback, "Read RedXAI QR" viewer (same component as the extension), Open-in / universal-link handler. Does Argon2-heavy work. |
| `RedSecretsMessages` | **Messages Extension** (`MSMessagesAppViewController` hosting SwiftUI) | Drawer button. Compact view: Lite compose, Full compose, Read. Expanded view: full compose and the viewer. |
| `RSXCore` | static XCFramework | `librsx` + image decoder built from the private repo (section 2.3). |
| `RedXAI` | Swift package (local) | Swift wrapper over `CRsx` (+ image decoder, + encoder when available). No algorithm code. |
| `RSXShared` | Swift package/framework | Shared models, Keychain/App Group access, message framing, `RevealSession` (section 5), UI components. |
| `RedSecretsXAITests` | tests | Vector tests: all shared `vectors/*.json` (rsx1/2/3, abi213), ratchet series, RXAI container byte-compat with Python, red-X decode compat, reveal state-machine tests. |

### 3.2 Identifiers (proposed, to confirm in step 1 of the phase 2 plan)
- Apple Developer Team ID: `NZPU8H843J`.
- Container bundle ID: `com.redxai.secretsxai`
- Messages extension: `com.redxai.secretsxai.messages` (must be prefixed by the container ID).
- App Group (files, pin files, inbox): `group.com.redxai.secretsxai`
- Keychain access group: `NZPU8H843J.com.redxai.secretsxai.shared`
- Associated domain: `applinks:rs.red-xai.com` (container app only)
- Document type (exported UTI): `com.redxai.secretxai` for `.Red_SecretXAI`. Reuse the repo's `assoc/` UTI snippet as a starting point. Also accept `public.png` through Open-in.
- Deployment target: **iOS 17** (needed for `sceneCaptureState`; see section 5). JF's iPhone model and iOS version were not in memory, so confirm. Xcode 27.x supports deployment targets from iOS 15.

### 3.3 File layout
```
red-secretsxai-messenger/
  PLAN.md                         (this file)
  RedSecretsXAI.xcodeproj
  App/                            container app (SwiftUI)
    RedSecretsXAIApp.swift
    Onboarding/ Pairing/ Contacts/ Settings/ Reader/
  MessagesExtension/
    MessagesViewController.swift  MSMessagesAppViewController, presentation styles
    ComposeLiteView.swift  ComposeFullView.swift  ReadBarcodeView.swift
  Shared/
    Models/ Framing/ (MSMessage URL + SMS token framing, no crypto)
    Keystore/ (Keychain + App Group storage)
    Reveal/ (RevealSession, CaptureMonitor, SecureCanvas)
  Packages/
    RedXAI/                       Swift wrapper over CRsx (no algorithm code)
  Vendor/
    rsx-core/                     git submodule of the PRIVATE repo, read-only. Never published.
    RSXCore.xcframework           built output, gitignored
  Scripts/
    build-rsx-xcframework.sh
  Tests/ Vectors/
  Portal/
    apple-app-site-association    served at https://rs.red-xai.com/.well-known/ (no secrets)
    index.html                    plain landing page, no mention of AI or bots
```
The Xcode project goes in a **private** repo. The public `red-xai-vortex` repo is not touched, and rsx stays out of any public repo.

### 3.4 Where the work runs (memory is the constraint)
- Messages extensions have a much lower memory limit than apps. Apple does not publish a number (third-party sources say about 100 MB). Argon2id here wants **256 MiB**. So **opening a session in the extension is expected to be killed by the system**, and measuring this is spike S1.
- Design that works either way:
  - **Lite runs fully in the extension.** Ratchet needs no Argon2. The master lives in the Keychain (access group, `WhenUnlockedThisDeviceOnly`, biometric access control).
  - **Full** needs a session (Argon2id). Order of preference, decided after S1:
    1. If S1 shows the extension survives, run it there.
    2. Otherwise, the extension hands the plaintext (already typed by the user) to the container app through a short-lived protected App Group file plus a deep link (`extensionContext.open`, which must be tested, since Apple limits this API by extension type). The app seals, builds the PNG, writes it to the App Group, then the user returns to Messages and taps Send on the pre-staged attachment. It is clumsy, which is why D2 exists.
    3. A "mobile Argon2 profile" is the clean fix, but that is a change to rsx parameters. It is **JF's decision and the core owner's change**. I will not do it.

### 3.5 Message format and limits
- **iMessage text:** large (tens of KB). Not the limiting factor.
- **MSMessage URL** (Lite in iMessage): hard limit **5,000 characters**. After base64url (x4/3) and the framing prefix, that is about **3.3 KB of raw blob**. With 37 B ratchet overhead, **Lite text is capped around 3,000 bytes UTF-8**. The UI shows a counter, longer text is chunked into several messages, and the ratchet window above covers order.
- **Bubble UI:** `MSMessageTemplateLayout` with a neutral caption ("Red-SecretsXAI - Lite, tap to read"). The caption and subcaption must **never contain plaintext**. The bubble image is a generic red-X art tile, not data.
- **Lite SMS fallback:** `RXR1.` + base64url as plain text. One SMS is 160 GSM-7 chars, so a short note fits about 85 bytes of blob after the prefix. Anything longer becomes a concatenated SMS (about 153 chars each), and the UI warns. A portal link is appended on its own line.
- **Full image attachment:** `MSConversation.insertAttachment(_:withAlternateFilename:)`. Sizes: about 200 KB for tiny messages, 390 px square (about 456 KB raw RGB) at 1 KB, 725 px (1.6 MB raw) at 4 KB. iMessage handles this. **Unverified and must be tested on device:** that iMessage delivers the PNG byte-for-byte (not re-encoded), and that Photos keeps PNG on save. If either fails the decode breaks, so S3 checks this first. Send as a file attachment if images get recompressed.
- **SMS/MMS:** MMS carriers recompress images and cap size at about 1 MB, which breaks the carrier. **Full barcode is iMessage-only.** On a green-bubble thread the app refuses Full-barcode and offers Lite SMS (text) or "Full (text)" token, clearly labelled.
- **Receiving a barcode image:** an extension **cannot read attachments from the Messages thread**. Only MSMessage URL data is readable. So the receiver does one of: (a) tap and hold the image -> Copy, then "Read RedXAI QR" -> Paste (iOS shows the paste prompt), (b) Save to Photos/Files and pick it with `PHPicker` (no photo-library permission is needed for the picker; request the original representation, not a `UIImage`, to avoid re-encoding), or (c) Share -> Open in Red-SecretsXAI (container app). All three feed the same reader.

### 3.6 "Red Secrets Portal" link
- iOS auto-links `https://`. Custom schemes (`redsecrets://`) are not reliably tappable in SMS, so use a **universal link on a red-xai.com subdomain**, `https://rs.red-xai.com/p/...`. The subdomain needs a DNS record and a hosted `apple-app-site-association` file. **Do not touch the apex MX records. Do not use or link the Kamatera host. Host on Vultr or Pages.**
- Universal links open the **container app**, not the extension (extensions cannot be targeted by a link). The app shows "Open Messages to continue" and uses the clipboard/App Group hand-off. Keep a `redsecrets://` scheme only as an in-app fallback.
- The link carries **no secrets**: only a kind (`pair`, `read`, `install`) and a random invite id. Anything private goes in the URL **fragment** (`#...`), which is never sent to the server or to link-preview fetchers. The pairing passphrase is never in a link.
- Non-installed fallback page: a plain landing page with the TestFlight link and no other content.
- JF's "text me with a red secrets portal button": the extension's message is an `MSMessage` bubble with a button-style caption. Sent to a non-iMessage recipient it degrades to the portal link.

### 3.7 Storage and keys
- Keychain: ratchet master, pairing passphrase, per-contact state. `kSecAttrAccessibleWhenUnlockedThisDeviceOnly`, no iCloud sync, `SecAccessControl` with `.userPresence` or `.biometryCurrentSet`, and the shared access group. Face ID needs `NSFaceIDUsageDescription` in both targets.
- App Group container: the keymap file (data protection `.complete`), the pin file, and a staging area for hand-offs. All staged files are deleted after use, and plaintext is never written to disk.
- Wipe: plaintext buffers go through `rsx_wipe` right after use. Swift `String`/`UIImage` copies cannot be reliably zeroed (see section 5.4).
- No iCloud backup for any of these (`isExcludedFromBackup`), and no analytics SDKs.

---

## 4. Build and signing on JF's M1 Mac (to verify in phase 2, no Mac access in phase 1)
- Known (memory, Oct 21): MacBook Air M1 (MacBookAir10,1), 16 GB RAM, macOS **27.0.1**, **Command Line Tools only**, with a Developer ID signing certificate. Team ID `NZPU8H843J`.
- **Full Xcode is required** (an iOS app, a Messages extension, the simulator and signing do not work with CLT alone). Apple's published table (checked today) shows Xcode **27.2** stable (and 27.3 beta) needs macOS Tahoe 26.6 or later, so macOS 27.0.1 qualifies. Xcode **26.6** also works. App Store/TestFlight uploads have required Xcode 26+ and an iOS 26-family SDK since Apr 28, 2026. Recommendation: **Xcode 27.2**.
- Install: App Store or developer.apple.com download. It is a large download (on the order of 10+ GB plus the iOS platform/simulator runtime), so check free disk first. The Apple ID sign-in is JF's own, typed by him. I never handle it.
- The existing **Developer ID** certificate is for macOS apps outside the store. It is not used for iOS. iOS needs **Apple Development** (run on device) and **Apple Distribution** (TestFlight/ad hoc) certificates plus provisioning profiles. Xcode "Automatically manage signing" with Team `NZPU8H843J` creates these. This needs an active **paid** Apple Developer Program membership. A Team ID suggests one, but status was not verified.
- Capabilities to add: App Groups, Keychain Sharing, Associated Domains (container), and Data Protection. The Messages extension and container both need the same group and keychain group.
- Getting it onto JF's iPhone:
  - **Development install** (USB or Wi-Fi from Xcode, **Developer Mode** enabled on the phone) is the fastest path for phase 2 testing. Profiles last 1 year for a paid account and limited to registered devices.
  - **TestFlight** is the path for anything past JF's own phone. Internal testers (App Store Connect users, up to 100) need no review. External testers need Beta App Review and an export-compliance answer.
  - **Ad hoc**: needs each tester's device UDID registered (100 devices per year per device class). Works for a couple of people, not for strangers.
- **Export compliance:** the app uses non-standard, custom cryptography. TestFlight/App Store Connect will ask. Set `ITSAppUsesNonExemptEncryption` accordingly and expect a self-classification/annual report obligation. This needs JF's legal judgement, not mine.
- Texting needs both people on iPhones with the app installed and paired. Android is not supported.

---

## 5. "Read RedXAI QR": timed, capture-aware viewer

Applies to the **Full barcode path first**, and also to Lite reveals if JF wants them. The viewer is one shared component (`Shared/Reveal`) used from the extension and the container app. The viewer **decrypts only after checks pass**, shows for a short time, then goes quiet.

### 5.1 State machine (`RevealSession`)
```
idle ──tap "Read RedXAI QR"──▶ preflight ──ok──▶ decrypting ──ok──▶ revealing(timer)
  ▲                                    │fail             │fail               │ any trigger below
  └──────────── teardown ◀─────────────┴─────────────────┴───────────────────┘
```
- **idle:** nothing is observing, no timers exist, no decrypted bytes exist, no decryption work is queued. The user must tap again. This is required behaviour: "once it goes off the screen it stops checking till you do it again".
- **preflight:** register the capture observers, read the capture state once. If captured: refuse with a short message ("Screen is being recorded or mirrored. Stop it and try again."). No decrypt.
- **decrypting:** open the image (decode via the C++ decoder, then `rsx_open3`) only now. Re-check capture state **immediately before the first frame** and again after decrypt. If it changed, abort and wipe.
- **revealing:** show for a short timer (default **8 s**, user setting 5-30 s, visible countdown ring). Content sits in a view that hides on any trigger. When the timer ends the same teardown runs.
- **teardown (single path for every exit):** invalidate the timer, remove **all** observers (capture trait, screenshot, lifecycle), blank and remove the content view, `rsx_wipe` every buffer we own, release image data, return to idle. A unit test asserts that after teardown there are zero active observers/timers/tasks.

### 5.2 Triggers that hide immediately (all enabled only while preflight/decrypting/revealing)
| Signal | API | Action |
|---|---|---|
| Recording, mirroring, AirPlay, screen share | **iOS 17+:** `UITraitCollection.sceneCaptureState == .active`, observed with `registerForTraitChanges([UITraitSceneCaptureState.self])`. **iOS 11-16 fallback:** `UIScreen.isCaptured` + `UIScreen.capturedDidChangeNotification`. Apple marks `isCaptured` deprecated and points to `sceneCaptureState`, so use the trait with the fallback. | Refuse before reveal. If it turns on mid-reveal: blank at once and tear down. |
| Screenshot | `UIApplication.userDidTakeScreenshotNotification` | Fires **after** the screenshot is saved. Blank immediately, tear down, show "A screenshot was taken. Delete it from Photos." See 5.4. |
| App backgrounds | `UIApplication.willResignActiveNotification`, `didEnterBackgroundNotification`, `UISceneDelegate.sceneWillResignActive` | Blank before the app-switcher snapshot, then teardown. |
| View leaves screen | `viewWillDisappear`, `.onDisappear`, window set to nil | Teardown. |
| Messages extension lifecycle | `willResignActive(with:)`, `didResignActive(with:)`, `willTransition(to:)` when presentation goes `.expanded` -> `.compact`, `didReceiveMemoryWarning`, `viewDidDisappear` | Teardown. Extension lifecycle is not the same as an app's, so test each. |
| Device locks / Control Center / notification shade | `protectedDataWillBecomeUnavailable`, `willResignActive` | Teardown. |
| Timer | `Task`/`DispatchSourceTimer` | Teardown. |

### 5.3 Rendering hardening (defence in depth, never the primary control)
- **Secure-field canvas:** render the content inside the hidden layer a secure `UITextField` uses (`isSecureTextEntry = true`). iOS blanks that layer in screenshots and screen recordings. Known caveats: it relies on a view hierarchy that Apple does not document, so it can change between iOS releases. It has not been verified inside a Messages extension. And it does **not** stop a second camera. Gate it behind a feature flag with a per-release device test (S4). Do not rely on it alone. The capture checks above still run.
- Disable selection, drag, copy, share, Live Text and screenshot-to-markup entry points on the content view. No pasteboard writes. Excluded from accessibility export. No view hierarchy snapshots (Apple's `snapshotView` is not used).
- App-switcher privacy: a cover view is installed on `willResignActive`, before iOS takes its snapshot.
- Do not cache: no `UIImage` caches, no `NSCache`, no disk temp files, no thumbnails, no state restoration of the revealed content, and the reveal view model is not `Codable`.
- Keep the plaintext/image as the shortest-lived value possible (decode into a buffer we own, wrap with `CGDataProvider`, and wipe on teardown).
- No logging of content, keys, sizes tied to content, or screenshots timing anywhere in OSLog or crash reports.

### 5.4 Honest limits (what iOS can and cannot guarantee)
- **A second camera cannot be stopped or detected.** A person can photograph the screen with another phone or camera. Nothing in iOS sees that. The timed reveal and blanking reduce exposure, nothing more.
- **Screenshots cannot be prevented.** iOS has no public equivalent of Android's `FLAG_SECURE`. `userDidTakeScreenshotNotification` only arrives after the image exists in Photos. We hide, warn the reader, and offer a note about deleting it. The secure-field canvas may make the screenshot blank, but that is an undocumented trick and may fail.
- **Capture detection has a small race.** `isCaptured`/`sceneCaptureState` can flip a moment after capture starts. Preflight, a re-check just before the first frame, and a very short blank arming frame shrink the window but do not close it.
- **Detection is not complete coverage.** It covers system screen recording, mirroring, AirPlay and screen sharing that goes through ReplayKit. It says nothing about hardware capture (HDMI adapters on devices that report differently), a jailbroken or instrumented device, an accessibility or MDM tool, or malware with debug rights. Behaviour of **iPhone Mirroring** from a Mac and **SharePlay/FaceTime screen sharing** was not verified, so test them (S4).
- **Capture state does not tell you who is watching.** A user can turn off recording a second later and screenshot.
- **The red-X PNG ciphertext itself is saved in Photos or on disk** by design. The reveal viewer protects the decrypted view, not the sealed image. The sealed image is safe without the key, not without the key being stolen.
- **Memory is best effort.** Swift strings, `UIImage` and decoded bitmaps can leave copies that cannot be zeroed. `rsx_wipe` only clears the buffers we hand it.
- **A screenshot-notification "tattle" to the sender cannot be automatic.** An iMessage extension cannot send without the user tapping Send. We could pre-compose a Lite notice for the reader to send, only on their tap.
- None of this makes a compromised phone safe. This feature raises the bar against casual capture. The UI copy must say so plainly, with no "uncopyable" or "100% secure" claims.

---

## 6. Risks and open decisions for JF (3 choices)

**D1. How do we make the barcode picture on the phone?**
- (a) Wait for the C++ red-X encoder from the image engineer, and ship Lite plus Full-as-text first. *(recommended, no port)*
- (b) OK a bit-exact C++ port of the Python encoder for iOS, checked against Python byte-for-byte. It is a port of your image layer, so it needs your yes.
- (c) Embed Python in the app only, so it works now but the app gets much bigger and the barcode is made in the app, not the Messages drawer.

**D2. Argon2 memory on the phone (256 MiB vs the Messages drawer's much smaller limit).**
- (a) Keep rsx exactly as is, and when the drawer cannot run Full, do the Full sealing and reading inside the main app. *(default, no rsx change)*
- (b) Ask the core owner for a lower-memory "phone profile" for Argon2id, so Full works in the drawer. This changes an rsx setting, so it is your call.
I will measure the real limit first (spike S1), then ask you only if (a) turns out too clumsy.

**D3. Who installs it, and how?**
- (a) Just your own iPhone(s) by cable (fastest, no review).
- (b) TestFlight internal, so a few people you add to your Apple account can install it. *(recommended once it works)*
- (c) Ad hoc to specific devices only, if the people you text are few and you can get their device IDs.
Whatever you pick, both people need the app and need to pair. Also decide if non-iPhone contacts matter: they cannot be supported.

Other items I will take as defaults unless you object: bundle IDs in 3.2, `rs.red-xai.com` for the portal link, iOS 17 minimum, 8-second reveal.

---

## 7. Phase 2 build plan (step by step)

**Step 0, confirm the starting point (30 min, needs JF at the Mac for the Apple sign-in):**
0.1 Confirm full Xcode is absent or present (`xcode-select -p`, `xcodebuild -version`), free disk, JF's iPhone model/iOS version, paid Developer Program status, and JF's answers to D1-D3.
0.2 Install Xcode 27.2 (JF signs in himself). Add the iOS platform. Enable Developer Mode on the phone.
0.3 Create the private repo and the Xcode project skeleton (3.1). Register identifiers, App Group and Keychain group under Team `NZPU8H843J`.

**Step 1, build librsx for iOS (wrap only).**
1.1 Submodule/vendor the private repo read-only at a pinned commit.
1.2 `Scripts/build-rsx-xcframework.sh`: CMake iOS toolchain (arm64 device + arm64 simulator), compile `core/src/**` and the image decoder files, link zlib, and package an XCFramework.
1.3 Ask the core owner for the `TARGET_OS_IPHONE` guard around the IOKit use in `hw_macos.cpp` (see 2.3). Until it lands, exclude that file in a local build **without editing the original**, only if the symbols link. Otherwise block and ask.
1.4 Run the core's own test executables for arm64 simulator (`test_primitives`, `test_stream`, `test_rsx3_attacks`, `test_abi_freeze`) and the shared `vectors/*.json` runners.

**Step 2, Swift wrapper `RedXAI`.**
2.1 Extend the existing `sdk/swift` approach to sessions, `seal3/open3`, `sealc/openc`, ratchet, outer wrap, safe error mapping, and `rsx_wipe` helpers. Thin calls only.
2.2 RXAI v2 container pack/unpack and the `RXAI2.` armor, byte-compatible with `_easy.py`. Tests: open Python-made containers in Swift and the reverse.
2.3 Image decode binding (`rsxi_decode_image`). Tests: Python-encoded PNGs decode byte-identical (as the experiment already showed on Linux).
2.4 Encoder binding when D1 is resolved (C++ symbol, or the approved port, or embedded Python).

**Step 3, spikes that decide the design (do these before UI work).**
- **S1:** open an Argon2id session (256 MiB) inside a Messages extension on a real iPhone and record whether it is killed and the actual memory ceiling.
- **S2:** `extensionContext.open(url)` from the Messages extension to the container app works or not (for the D2 hand-off).
- **S3:** send a red-X PNG with `insertAttachment` between two iPhones, then save to Photos, pick with PHPicker (original representation), and decode. Confirm byte-identical delivery, and what happens on SMS/MMS.
- **S4:** capture behaviour: `sceneCaptureState` on screen recording, AirPlay, mirroring, FaceTime/SharePlay share and iPhone Mirroring, inside the extension and the app. Plus the secure-field canvas in an extension and on the OS versions available.

**Step 4, pairing and storage.**
4.1 Create keymap, ratchet master and salts (`rsx_random`). Export the pairing bundle (`rsx_keymap_backup` + sealed pairing payload). Import, safety code, and gen-pin file.
4.2 Keychain/App Group stores with biometric gate and the unlock flow (Argon2 in the app).
4.3 Tests: wrong passphrase, tampered bundle, pairing swap detection, rollback detection, ratchet resume by fast-forward.

**Step 5, Lite in the Messages extension.**
5.1 Compose, seal with ratchet, MSMessage bubble with neutral caption, URL framing and the 5,000-character guard. SMS fallback token plus portal link.
5.2 Receive: parse MSMessage URL, ratchet-open with the bounded catch-up window, show through the viewer.
5.3 Tests: order, loss, replay, size limit, bubble never shows plaintext.

**Step 6, Full barcode.**
6.1 Compose to RXAI container, `seal3`, image encode (per D1), `insertAttachment`. Show size, a "this is iMessage only" notice, and the "Full (text)" fallback label.
6.2 Receive via Paste, PHPicker or Open-in, then image decode, `open3`, then the viewer.
6.3 Optional hardening (`sealc` band, `outer_wrap`) only after S-checks against the other SDKs.
6.4 Split-set carrier if D1 includes the split code.

**Step 7, "Read RedXAI QR" viewer.**
7.1 `RevealSession` state machine, `CaptureMonitor` (trait + fallback), lifecycle hooks, `SecureCanvas`, cover view, wipe. Unit tests for the machine (teardown leaves zero observers/timers, no decrypt while captured, re-check before first frame).
7.2 UI: tap to read, countdown ring, the refusal text, the screenshot warning. No claims beyond section 5.4.
7.3 Device tests on a real phone: start recording before and during a reveal, mirror to a Mac/TV, background mid-reveal, lock, rotate, collapse the drawer, take a screenshot, memory warning. Each must blank and tear down.

**Step 8, Portal link.**
8.1 DNS record for `rs.red-xai.com` (not the apex MX, not Kamatera), `apple-app-site-association` file, landing page. Associated Domains entitlement. Universal link routing (pair, read, install).
8.2 Test links in iMessage and SMS, including link preview, and confirm no secret in the path or query.

**Step 9, hardening and release.**
9.1 No logging of content, no analytics. Check app copy for any mention of AI, bots or Grok.
9.2 Static checks: no plaintext to disk, no Keychain sync, backups excluded.
9.3 Export-compliance answers (JF decides), privacy manifest, credits with NOTICE and LICENSE.
9.4 TestFlight internal build (D3), a two-phone test script, then a report to JF with what was and was not verified.

**Done means:** two paired iPhones can exchange Lite text and Full barcode images through the Messages drawer, the portal link opens the app, the viewer refuses and blanks under recording/screenshot/background as in 5.2, Python can open the Full PNG, and all rsx vectors pass on the iOS build.

---

## 8. Facts verified vs not verified
Verified in this phase: repo contents and APIs (read); Swift package scope; the Python round-trip (token 470 chars, container 348 B, PNG 260x260 about 203 KB); C++ decoder output equals Python's on that PNG; capacity numbers; PyPI visibility; Apple docs on `sceneCaptureState`, `isCaptured` (deprecation noted), the MSMessage 5,000-character URL limit, Xcode 27.x requirements.
Not verified (marked as spikes or assumptions): the Messages extension memory ceiling (third-party figure about 100 MB); iMessage PNG byte-fidelity; `extensionContext.open` from the extension; secure-field canvas inside an extension; iPhone Mirroring / FaceTime share behaviour; JF's current Xcode/disk state and Developer Program status; iPhone model and iOS version; whether banded/outer containers interoperate with the other SDKs' openers.
