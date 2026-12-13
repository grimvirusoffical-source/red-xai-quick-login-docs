# Encode pipeline

Encoding turns plaintext into a sealed blob and, optionally, into one or more red-X PNGs. Each stage has one job and hands an opaque result to the next.

```mermaid
flowchart TB
  P[1 · Plaintext] --> A[2 · Archive and metadata]
  A --> B[3 · Size band padding]
  B --> S[4 · AEAD stream]
  S --> O[5 · Outer layer]
  O --> E[6 · Error correction and interleaving]
  E --> F[7 · Fountain split]
  F --> G[8 · Glyph modules]
  G --> C[9 · Chaff, ghost digits and pilots]
  C --> Y[10 · Pyramid and chromatic parity]
  Y --> N[11 · PNG]
  K[Password → Argon2id → keymap → master key] --> S
```

Stages 1 to 5 belong to the crypto core and produce the `.Red_SecretXAI` blob. Stages 6 to 11 belong to the carrier and are optional: a binary `.Red_SecretXAI` file is complete on its own.

## 1. Plaintext

The input is text, a file, a folder or app bundle, or a drive or disk image. Text and single files go straight to stage 3 (the easy API wraps them in a small RXAI container that records the file name and mode). Folders and drives go through stage 2.

## 2. Archive and metadata

Folders become an **RSXA** stream of entries. Each entry records its type, its path relative to the root, permissions, size and modification time, then its contents. Contents are compressed with LZ unless they are already compressed. Drives and disk images become a single raw entry read straight from the device or image. Progress is reported as bytes flow.

## 3. Size band padding

For blobs in the capability container (**RSXC**), the data is length-prefixed and zero-padded up to the smallest of ten bands, from 383 B to 67,128,447 B total. A capability header records the version, the band and the capability bits (padded, stream v2, outer layer).

## 4. AEAD stream

The keys come first. Your password and the keymap's salt go through Argon2id to produce the wrapping key, optionally mixed with a hardware token through HKDF; it unwraps the master key from the **KXAI** keymap. A fresh random salt per blob then feeds HKDF to derive that blob's own keys.

The data is then sealed as an **RSX3** stream: 64 KiB chunks, each encrypted with ChaCha20-Poly1305. Each chunk's nonce encodes its counter and whether it is the final chunk; the header and associated data are authenticated too. Output is written to a private temporary file and moved into place only once complete. Cancellation is checked on every chunk.

For a **decoy container** (RSXD), each password's payload is sealed into its own slot instead, and the remaining slots are filled with random bytes (see [Decoy layout](decoy.md)). For a **ratchet** series, each message is sealed under the ratchet's current message key, which is wiped right after.

## 5. Outer layer

Optionally, the whole sealed blob is passed through the **RSXO** keyed ARX-Feistel permutation, diffusing every byte including the inner header. The result is the `.Red_SecretXAI` blob.

## 6. Error correction and interleaving

The carrier treats the blob as opaque bytes. It splits them into Reed–Solomon codewords and interleaves the codewords across the whole image area, so local damage touches only a few symbols in any one codeword. A small header, protected by its own error correction and checksum, records the carrier version, its feature flags and a payload checksum.

## 7. Fountain split

For a multi-image package, the blob is first cut into *k* source pieces and expanded into *n* fountain-coded pieces, each carried by its own image with a package identifier and its index (see [Multi-image packages](multi-image.md)).

## 8. Glyph modules

The coded bits are mapped onto a grid of modules. Each module stores a few bits as a **micro-digit glyph** drawn at one of several keyed intensity levels, mapped so that a near-miss reading costs as little as possible. The layout of data, pilots and reserved cells is keyed, and the whole grid sits inside the red-X brand border (see [Visual alphabet](visual.md)).

## 9. Chaff, ghost digits and pilots

Every cell also receives keyed **chaff**: decoy digits with zero mean that the decoder can rebuild and subtract exactly. **Pilot** modules at known levels let the decoder calibrate brightness, and **skeleton** red-X marks give it anchor points for alignment.

## 10. Pyramid and chromatic parity

Optional texture layers: the **multi-scale pyramid** and **operator glyphs** add red-X structure at several zoom levels, and **chromatic parity** cells carry parity of neighbouring levels in the colour channels, which the decoder uses to raise or lower its confidence. A **deterministic** option derives all render randomness from the blob, giving byte-identical images.

## 11. PNG

The finished canvas is written as a lossless PNG. Before returning, the encoder decodes its own output to confirm the round trip.
