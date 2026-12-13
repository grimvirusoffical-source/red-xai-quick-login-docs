# Decode pipeline

Decoding is the exact inverse of the [encode pipeline](encode.md), with a check at every step. Nothing reaches your application until the crypto core has authenticated it.

```mermaid
flowchart TB
  N[Read PNG] --> L[Locate grid and header]
  L --> AL[Align on pilots and skeleton]
  AL --> SUB[Subtract chaff and carrier texture]
  SUB --> SM[Sample modules, map levels to bits]
  SM --> CM[Confidence map + chromatic parity]
  CM --> J[Fountain join]
  J --> RS[Reed–Solomon erasure ladder + payload checksum]
  RS --> OU[Remove outer layer]
  OU --> ST[Authenticate and decrypt each chunk]
  ST --> BA[Check band label and padding]
  BA --> AX[Safe extraction]
  AX --> P[Plaintext]
  L -. not found .-> GEO[Try rotations and rescales]
  GEO --> L
```

## Carrier stages

1. **Read the PNG** with size limits checked before any pixel buffer is allocated.
2. **Locate** the brand border and the carrier header, and check the header's error correction and checksum. If no header appears, the decoder tries the other rotations and a ladder of rescales.
3. **Align** on the keyed pilots and skeleton marks, keeping whichever alignment scores best.
4. **Subtract** the rebuilt chaff and carrier texture, then **sample** every module. Pixels outside a cropped image are marked missing.
5. **Calibrate** brightness from the pilots, cancel inter-symbol blur, and map levels back to bits.
6. **Score** every module in a confidence map; chromatic parity cells adjust their neighbours' scores.
7. **Join** a multi-image package from the fountain pieces you have.
8. **Correct** with Reed–Solomon in a ladder: plain decoding first, then with missing modules as erasures, then with the least-confident modules as erasures. A payload checksum rejects any miscorrection, and the ladder moves on.

The output of the carrier is the opaque `.Red_SecretXAI` blob, byte for byte.

## Crypto stages

1. **Identify** the container from its leading identifier (RSXO, RSXC, RSX3, or the easy-API RXAI wrapper). A decoy container has no identifier and is opened by trying the password's slot.
2. **Remove the outer layer** if present.
3. **Check the capability header:** a known version, known capabilities, a band label that matches the size and any capability the caller requires. Otherwise the reader stops with `RSX_E_FORMAT` or `RSX_E_DOWNGRADE`.
4. **Unlock the keymap:** Argon2id on your password (plus the hardware token for v4), then authenticate and unwrap the master key. The generation counter is compared against the recorded one, and a rollback is reported.
5. **Authenticate the stream** chunk by chunk: the header and associated data first, then every chunk's tag, counter and final flag, and finally a clean end of input. Decrypted output goes to a private temporary file.
6. **Check the padding:** the length must fit the band and the padding must be all zero.
7. **Extract safely:** archive entries are written only inside the destination, with unsafe paths, links and setuid bits refused by default, and no existing file replaced.
8. **Publish** the result by atomic rename. On any failure or cancellation, the temporary output is removed and the error code says why (see [Error codes](errors.md)).

## Re-rendering

Because the carrier stages end with the exact blob, a carrier can be decoded and re-encoded with new visual settings without touching the crypto stages at all: no password, no plaintext.
