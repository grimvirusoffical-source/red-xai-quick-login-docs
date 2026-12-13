# How it works

This page follows your data from the moment you call `encrypt_*` to the moment a red-X PNG lands on disk, and all the way back. For the format concepts, see the [specification](spec/index.md).

## The big picture

```mermaid
flowchart TB
  subgraph Input
    T[Text] --- F[File] --- D[Folder / app] --- V[Drive / disk image]
  end
  Input --> AR[Archive layer<br/>RSXA entries + compression]
  AR --> PAD[Size band padding<br/>RSXC capability header]
  PAD --> AEAD[RSX3 v2 stream<br/>ChaCha20-Poly1305, 64 KiB chunks]
  AEAD --> OUT[Optional RSXO outer layer]
  OUT --> BLOB[.Red_SecretXAI blob]
  BLOB --> ECC[Reed–Solomon + interleaving]
  ECC --> FC[Optional fountain split]
  FC --> VIS[Red-X carrier<br/>glyphs · chaff · pilots · pyramid · chroma]
  VIS --> PNG[PNG]
  PW[Password] --> KDF[Argon2id] --> KM[Keymap KEK<br/>KXAI · optional hardware binding]
  KM --> AEAD
```

Two independent layers do two jobs. The **crypto layer** (`librsx`) turns your data into an authenticated ciphertext blob. The **carrier layer** turns that opaque blob into a red-X image and back. The carrier never sees a password or a plaintext byte.

## 1. Keys

```mermaid
flowchart LR
  P[Password] --> A[Argon2id<br/>t=3 · 256 MiB · 4 lanes]
  S[Random salt] --> A
  H[Hardware token<br/>optional] --> HK[HKDF]
  A --> HK
  HK --> WK[Wrapping key]
  WK --> KM[Keymap KXAI<br/>ChaCha20-Poly1305]
  KM --> KEK[Master key KEK]
  KEK --> FK[Per-file keys via HKDF]
```

- **Argon2id** stretches your password with a random salt. Its lanes run in parallel threads, so the default cost unlocks in about half a second on an 8 vCPU machine.
- The result unwraps the **keymap** (KXAI), a small file holding your 256-bit master key, sealed with ChaCha20-Poly1305. The header is authenticated, including an increasing **generation counter** that detects a keymap restored from an old copy.
- With **hardware binding**, a 32-byte token sealed by the TPM, Keychain or DPAPI is mixed in through HKDF, tying the keymap to that machine.
- In **password mode**, the keymap is created on the fly and travels inside the sealed file. In **port mode**, it stays in your `.red-xai-port` folder.
- Each file gets its own keys, derived with **HKDF-SHA256** from the master key and a fresh random salt.

## 2. The RSX3 stream

```mermaid
sequenceDiagram
  participant App
  participant Core as librsx
  participant Disk
  App->>Core: encrypt(session, input)
  Core->>Core: fresh salt → HKDF → chunk keys
  loop every 64 KiB
    Core->>Core: ChaCha20-Poly1305(chunk, counter, final flag)
    Core->>Disk: append to private .partial file
  end
  Core->>Disk: fsync + atomic rename
  Core-->>App: RSX_OK
```

- Data is cut into **64 KiB chunks**. Each chunk is sealed with its own nonce, a counter and a final-chunk flag, under keys derived just for this file.
- The header, including your **associated data**, is authenticated. Pass context such as a user ID and the file opens only with that exact context.
- Decryption checks every chunk before releasing it, checks that the final chunk is really last and that nothing follows it, and only then renames the result into place. A cancelled or failed run leaves nothing behind.

## 3. Size bands and the capability header

```mermaid
flowchart LR
  D[Data] --> L[Length prefix + data + zero padding]
  L --> B{Band 0–9}
  B --> R[RSX3 seal]
  C[Capability header<br/>version · band · caps] --> R
  R --> X[RSXC blob, exactly one band total]
```

Ten bands span 383 B to 67,128,447 B. Data is padded to the smallest band that fits, so every sealed blob in a band has the same size. The version, the band and the capability bits (padded, stream v2, outer layer) are authenticated, and a reader can require a capability, so a padded file can never be passed off as an unpadded one.

## 4. Archives

```mermaid
flowchart LR
  F[Folder / app / drive] --> W[Walk entries<br/>path · type · mode · size · mtime]
  W --> Z[LZ compression<br/>skipped for compressed types]
  Z --> S[RSX3 stream]
  S --> A[RSXA archive]
  A -.preview.-> P[Entry list, nothing written]
  A --> X[Safe extraction]
```

- **Folders** become a stream of entries. Paths, permissions and timestamps are stored inside the ciphertext, never in the clear.
- **Drives** are read as raw images, so a whole USB stick or partition becomes one archive.
- **Safe extraction** refuses absolute paths, `..` escapes, unsafe symlinks and setuid bits by default. Writing onto a block device needs a flag plus the typed device path.
- **Preview** decrypts the entry list only, writing nothing.
- **Progress** reports bytes as they stream; **cancel** is checked on every chunk.

## 5. Decoys, nesting and the outer layer

```mermaid
flowchart TB
  subgraph RSXD["RSXD container: exactly one band long"]
    SALT[Random salt]
    S0[Slot 0<br/>random]
    S1[Slot 1<br/>payload for password A]
    S2[Slot 2<br/>random]
    S3[Slot 3<br/>payload for password B]
  end
  PA[Password A] --> K1[Keyed slot choice] --> S1
  PB[Password B] --> K2[Keyed slot choice] --> S3
```

- Each password derives its own key and slot index. Its payload is sealed with a slot-specific key; every other slot is filled with random bytes.
- There is no magic number and no header, and the total is exactly one band long, so the container looks the same however many passwords it holds.
- A payload can itself be a decoy container (**nesting**).
- The **outer layer** (RSXO) applies a keyed ARX-Feistel permutation over a whole sealed blob, diffusing every byte, including the inner header. Authentication stays with the AEAD underneath.

## 6. The ratchet

```mermaid
flowchart LR
  K0[K0 = master] -->|HKDF step 0| K1 -->|HKDF step 1| K2 -->|HKDF step 2| K3
  K0 -.-> M0[message key 0, wiped after use]
  K1 -.-> M1[message key 1]
  K2 -.-> M2[message key 2]
```

Every message in a series moves the ratchet forward one step. Old keys are wiped, so a key taken today cannot open yesterday's messages. Messages carry their index and open in order; a replay or a skip is rejected.

## 7. Shamir key cards

Your 256-bit master key is split with Shamir secret sharing into *n* shares with threshold *k*. Each share is printed as a red-X **key card**. Any *k* cards rebuild the key and a fresh keymap under a new password; combining verifies an authenticated check, so a wrong or forged card is caught immediately.

## 8. The red-X carrier

```mermaid
flowchart TB
  B[Ciphertext blob] --> RS[Reed–Solomon codewords]
  RS --> IL[Interleave across the image]
  IL --> FT{Fountain split?}
  FT -->|yes| N[n image payloads]
  FT -->|no| ONE[one payload]
  N --> G
  ONE --> G[Glyph modules<br/>micro-digits at keyed levels]
  G --> CH[Chaff + ghost digits]
  CH --> SK[Skeleton marks + pilots]
  SK --> PY[Pyramid · operators · chromatic parity]
  PY --> PNG[Lossless PNG]
```

- **Error correction:** the blob is protected by Reed–Solomon codes and interleaved, so a damaged patch touches only a little of each codeword.
- **Glyphs:** each module stores a few bits as a micro red-X digit at a keyed level, placed by a keyed layout.
- **Chaff and ghost digits:** every cell also gets keyed decoy digits with zero mean, which the decoder subtracts exactly.
- **Pilots and skeleton marks** let the decoder find the grid, fit brightness and correct alignment.
- **Pyramid, operators and chromatic parity** add texture at several scales and colour check cells that raise decode confidence.
- **Fountain coding** spreads a payload over several images with spares, so one can go missing.

### Decoding

```mermaid
flowchart LR
  P[PNG] --> L[Locate border + header]
  L --> A[Fine-align on pilots]
  A --> S[Subtract carrier + sample modules]
  S --> C[Confidence map]
  C --> E[Reed–Solomon erasure ladder]
  E --> CRC[Payload CRC]
  CRC --> B[Ciphertext blob]
  L -.no header.-> R[Try rotations and rescales]
  R --> L
```

The decoder finds the header, aligns on the pilots, removes the known carrier texture, scores each module and runs Reed–Solomon with the least confident modules marked as erasures first. A CRC over the payload confirms the result before the blob goes to the crypto layer, which then authenticates every byte.

### Re-rendering and capacity

Because the carrier is independent of the crypto, `rerender` decodes the blob and re-encodes it with new settings: no password, no decryption. The capacity planner computes the smallest square image for any payload; the verified range covers every band from 383 B to 67,128,447 B.

## Engineering safeguards

- Constant-time comparisons for tags and keys.
- Wiping of every plaintext and key buffer on error paths.
- Limits on blob size and chunk counts, checked on both sides.
- A shipping library with no environment-variable hooks.
- Sanitizer builds, fuzzing and differential tests between the fast and reference paths.
- Open test vectors for every primitive and format.
