# Feature tour

Red-SecretsXAI is a complete encryption toolkit: a from-scratch C++ core, five language SDKs, a command line and a one-of-a-kind visual carrier. This tour walks through everything it can do.

## The core: `librsx`

- **From-scratch C++ engine** behind a stable C ABI (2.11). Every SDK calls the same code, so a file sealed in Python opens in Java, C#, C++ or JavaScript.
- **Argon2id** password hardening (default t=3, 256 MiB, 4 lanes), multithreaded across lanes. Unlocks in **0.46 s** on an 8 vCPU box.
- **ChaCha20-Poly1305** authenticated encryption with an AVX2 8-block path picked at runtime: **1,705 MB/s** for ChaCha20 and **901 MB/s** for the full AEAD on an 8 vCPU box. The scalar reference path covers every other CPU, checked bit for bit against the fast path.
- **HKDF-SHA256** key separation: every chunk, slot, layer and purpose gets its own key.
- **RSX3 v2 streaming** in 64 KiB chunks. Each chunk is authenticated and carries a counter and a final-chunk flag, so tampering, truncation, reordering and trailing junk are all caught.
- **Crash-safe output.** Results go to a private temporary file and are renamed into place only after the last chunk verifies. Existing files are never overwritten by surprise.
- **Strict associated data.** Bind a file to context (a user ID, a path, a version) and it opens only with that exact context.
- **Memory hygiene.** Plaintext and key buffers are wiped on every error path.

## Your keys, your way

- **Password mode:** one password, one self-contained file. Nothing to set up.
- **Port mode:** your key lives in a `.red-xai-port` folder on an offline drive, protected by your password.
- **Keymap generations:** an authenticated counter that detects a rolled-back keymap. Writes are crash-atomic.
- **Hardware binding:** lock a keymap to one machine with TPM 2.0, macOS Keychain (this device only), Windows DPAPI or the TPM platform provider, or a protected `0600` token file. The API reports which provider was used and how strong it is.
- **Shamir key cards:** split your master key into *n* printable red-X cards; any *k* rebuild it and fewer reveal nothing. Combining checks an authenticated tag, so wrong, mixed or forged cards are rejected.
- **Backups and recovery:** verified keymap backups under their own password, restores that never count as a rollback, a classic port with a 256-bit recovery key, a read-only recovery session and the stand-alone `rsx-recover` decoder.
- **Tripwire:** optionally erase the keymap after repeated failed unlocks.
- **Password change** in place, with a fresh salt and nonce every time.

## Privacy features

- **Size bands:** payloads are padded into ten fixed bands from 383 B to 67,128,447 B, so the size of a sealed file reveals only its band.
- **Capability header:** the format version and capabilities are authenticated, so no reader can ever be silently downgraded. Ask for padding and it is guaranteed.
- **Decoy (duress) passwords:** one container, several passwords, each opening its own payload. The container has no header, is exactly one band long and every unused slot is random, so there is nothing to show how many payloads exist.
- **Nested containers:** a slot can hold another decoy container, layer within layer.
- **Outer layer:** an optional ARX-Feistel wrap diffuses the whole sealed blob, hiding even the inner header.
- **Forward-secure ratchet:** for a series of messages or images, each step derives a fresh key and wipes the last. Replays and skips are rejected.

## Archive mode

- **Folders, apps, projects:** whole trees with paths, permissions and timestamps, compressed before encryption (already-compressed types are stored as is).
- **Drives and disk images:** seal `/dev/sdb`, an `.img`, an `.iso` or a `.dd`; restore to an image file, or onto a device with a typed confirmation.
- **Zips, installers, executables:** any single file, any size, streamed.
- **Safe extraction:** absolute paths, `..` escapes and unsafe links are refused, setuid bits are dropped unless you opt in, and archive metadata lives inside the ciphertext.
- **Preview:** list every entry (type, mode, size, time) without writing a single file.
- **Progress and cancel:** live byte counts and instant, clean cancellation in every language.

## The red-X carrier

- **Micro-digit glyphs** carry the ciphertext as a field of tiny red-X digits.
- **Reed–Solomon error correction with interleaving** spreads every codeword across the image, so a scratch or an erased patch is healed automatically.
- **Confidence map:** the decoder scores every module and hands the weakest to the error corrector first, with a payload CRC on top.
- **Chaff and zero-mean ghost digits:** keyed decoy digits in every cell that the decoder cancels out exactly.
- **Skeleton marks and pilots** lock onto the grid; the decoder also searches rotations and rescales.
- **Multi-scale pyramid** and **operator glyphs** add texture that holds up at every zoom level.
- **Chromatic parity** check cells boost confidence in their neighbours.
- **Deterministic mode** for byte-identical renders when you need reproducible builds.
- **Re-render without decrypting:** give a carrier a new look, size or style with no password and no plaintext.
- **Fountain split and join:** spread one payload over several images and rebuild it even with an image missing.
- **Capacity calculator:** pick the smallest image for any payload, or ask how much a given image size can hold.
- **Damage recovery:** deskew, deblur and fill stages for tough scans.

## Developer experience

- **Five SDKs** with idiomatic names: `encrypt_file` / `encryptFile` / `EncryptFile`.
- **One file extension:** `.Red_SecretXAI`, plus one-line `RXAI2.` text tokens.
- **Typed errors** in every language (wrong password, not a Red-SecretsXAI file, output exists, and more).
- **CLI** for scripts and backups.
- **Open test vectors** for every primitive and format, run in C++, Python, C#, Java and JavaScript.
- **Apache-2.0** licensed by Red-XAI LLC.
