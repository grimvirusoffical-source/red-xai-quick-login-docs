# Changelog

All notable changes to Red-SecretsXAI are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.3.1] - 2026-10-19

### Fixed
- **JavaScript:** `encryptFile` and `encryptText` no longer fail with a `readBigUInt64LE` error. Repeated folder and drive calls no longer fail with "Duplicate type name progress_cb".
- **Java:** `decryptDrive` no longer fails with a method-type mismatch. Cancel now stops folder and drive jobs. The bundled native library loads without setting `RSX_LIB`.
- **C++:** `encrypt.hpp` defines `RedXAIError`, so code that uses it compiles.
- **Python:** `encrypt_folder` and `encrypt_drive` with image output (and the CLI `--image` flag) no longer fail with `ExistsError`. Dotfiles such as `.env` decrypt as well as encrypt, and the names `.` and `..` are still refused. The command-line tool now ships in the wheel: run `redsecretsxai` or `python -m redsecretsxai`.
- **C#:** `DecryptText` raises `NotRedSecretException` for input that is not a Red-SecretXAI file, instead of `FormatException`.
- **API parity:** function names match across all five SDKs. Features that exist only in Python fail with a clear "Python SDK only" error elsewhere.
- **Archives and preview:** the core fixes for archive extraction and preview. Unsafe preview entries are reported as rejected (`RSX_PREVIEW_REJECTED`) and are never extracted.
- **Decoy passwords:** sealing with a decoy password is reliable. Decoy containers use a fixed 8 slots.
- **Recovery keys:** opening with a recovery key now runs a single native derivation (about 0.2 s, previously up to minutes). Repeated failed attempts are rate-limited (`RecoveryBackoff`).
- **Image layer:** decoding has a hard 3-second limit. Blurred images are recovered better. PNG sizes are padded so the file size does not reveal the exact payload length. Fountain-code input is bounds-checked.

### Security
- **Binding hardening:** every SDK rejects non-bytes input (for example an integer passed as data) and null buffers. It never passes a caller-supplied length larger than the buffer. Closing a session twice is safe. The C# binding is safe for concurrent use.
- **Atomic native install:** packaging and CI install native libraries with an atomic rename. A running process can no longer crash because its library was overwritten.
- **Hardware lock wording:** the Linux file and machine-id providers are described as binding a file to a machine without adding secrecy or copy protection. The SDKs and the CLI report this with `RSX_WARN_HW_WEAK` / `RSX_WARN_HW_BINDING_ONLY`. A missing memory-dump guard is reported with `RSX_WARN_NO_DUMP_GUARD`.
- **Error mapping:** `RSX_E_AUTH`, `RSX_E_FORMAT`, `RSX_E_EXISTS` and `RSX_E_RANGE` map to the same kinds of errors in every SDK and the CLI.

### Testing
- Tests use the documented key-derivation parameters and real components (no mocks or reduced iterations). Anything that cannot run on a platform is reported as NOT RUN rather than skipped.


### Added
- Public documentation set: rewritten `README.md`, `docs/` (getting started, per-language API references, how it works, security model).
- Legal files: `NOTICE`, `TERMS-OF-SERVICE.md`, `USER-AGREEMENT.md`; `CONTRIBUTING.md`, `SECURITY.md`, this changelog.

### Changed
- **License changed from MIT to Apache License 2.0**, copyright 2026 Red-XAI LLC.

### Planned (v0.3 roadmap, see `ROADMAP-v0.3.md`)
- Image layer: zero-mean signed micro-digit stencils with matched-filter decode, keyed chaff digits, adaptive amplitude, renderer/decoder moved into librsx, capacity calculator, binary ↔ image re-render without decrypting, spread-spectrum and multi-scale layers.
- Core: SIMD ChaCha20, threaded Argon2 lanes, atomic keymap generations, Shamir k-of-n key cards, size-band padding, minimal recovery decoder, opt-in hardware-bound KEK, duress/decoy containers.
- Testing: expanded damage, failure-injection and performance labs.

## [0.3.0] - [RELEASE DATE]

### Added
- **Beginner-easy packages** with the same four calls in every language (`encrypt_file`, `decrypt_file`, `encrypt_text`, `decrypt_text`): PyPI `red-xai-encrypt` (`import redxai`), npm `red-xai-encrypt`, NuGet `RedXAI.Encrypt`, Maven `com.redxai:red-xai-encrypt`, and a C++ CMake package (`<redxai/encrypt.hpp>`) with a vcpkg port.
- Self-contained **RXAI v1** container (per-output KXAI v2 keymap + RSX3 v2, filename bound as AAD) and `RXAI1.` text tokens.
- Clear error types in every language: WrongPassword, NotRedSecret, NativeLibrary.
- Bundled librsx binaries for Linux x86_64, Linux aarch64 and Windows x86_64.
- Tag-driven CI release workflow (see `docs/RELEASING.md`).

## [0.2.0] - 2026-10-19

### Added
- **librsx**, a from-scratch C++17 crypto core with a stable C ABI (v2.1): SHA-256, HMAC, HKDF, PBKDF2, BLAKE2b, **Argon2id** (default 256 MiB, t=3, p=4, with bounded parameters), ChaCha20, **ChaCha20-Poly1305** AEAD, constant-time compare, secure wipe, and OS RNG that fails closed.
- **RSX3 v2 streaming format** (ver byte 4): 64 KiB chunked AEAD, HKDF-separated header and chunk keys, counter + last-flag nonces, strict EOF, 3-byte chunk lengths, `.partial` + atomic rename.
- **KXAI v2 session keymap** (87 B) with fresh salt and nonce on every write; `change_password`.
- **Offline `.red-xai-port`** with a first-time setup dialog, a 256-bit recovery key, and an opt-in tripwire (default limit 10) that never removes `recovery.rsx`.
- Whole-file `rsx_encrypt_file` / `rsx_decrypt_file` with authenticated completion and cancellation (`RSX_E_CANCELLED`); parser limits (`RSX_E_LIMIT`).
- SDKs: Python (ctypes), C++17 header, C# (.NET 8 P/Invoke), Java 21 (FFM), JS (N-API). All pass the shared `vectors/*.json` suite. WASM build scaffolded, not yet tested.
- **Image layer v2** (numpy + Pillow + zlib): micro-digit glyphs, keyed layout from a public seed, pilots, Reed–Solomon RS(k+32,k) with interleaving, baked blur/gloss/noise, and self-verify on encode.
- Damage, failure-injection and performance labs; public diagnostic sample image.

### Changed
- RSX3 format v1 (ver byte 3) is now **rejected** (`RSX_E_FORMAT`). There is no downgrade path.
- Image v1 PNGs are not readable by image v2.
- RSX1/RSX2 (PBKDF2) are kept for **reading** legacy data.

### Fixed
- The tripwire no longer shreds `recovery.rsx`, and recovery unlock works without `keymap.rsx`.
- RSX3 rejects trailing bytes after the final chunk.
- Chunk length ambiguity (empty / N×64 KiB / 65535) is fixed by the 3-byte length field.
- Header and chunks no longer share a (key, nonce) space.

## [0.1.0] - 2026-10-19

### Added
- Initial pure-Python release: from-scratch SHA-256, HMAC, PBKDF2, ChaCha20, CRC32 and DEFLATE.
- RSX1 (password) and RSX2 (password + rotating server key) formats, plus `.Red_SecretXAI` file mode.
- Red-X PNG encoder/decoder (v1), icons and OS file associations.

[Unreleased]: https://github.com/grimvirusoffical-source/Red-SecretsXAI/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/grimvirusoffical-source/Red-SecretsXAI/releases/tag/v0.3.0
[0.2.0]: https://github.com/grimvirusoffical-source/Red-SecretsXAI/releases/tag/v0.2.0
[0.1.0]: https://github.com/grimvirusoffical-source/Red-SecretsXAI/releases/tag/v0.1.0
