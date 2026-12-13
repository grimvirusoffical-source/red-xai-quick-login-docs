# Containers

Every Red-SecretsXAI artifact is one of a handful of containers. Each has a clear job, a version, and a defined place in the stack.

```mermaid
flowchart LR
  subgraph SF["Sealed file: .Red_SecretXAI"]
    direction LR
    O[RSXO outer layer<br/>optional] --> C[RSXC<br/>band + caps] --> S[RSX3 stream] --> A[RSXA archive<br/>or raw data]
  end
  K[KXAI keymap] -. unlocks .-> S
```

## KXAI: the keymap

**Holds:** your 256-bit master key (the KEK), sealed with ChaCha20-Poly1305 under a wrapping key derived from your password with Argon2id.

**Also carries:** the Argon2id cost parameters and salt, and an authenticated **generation counter** that goes up with every write, so a keymap restored from an old copy is detected.

**Versions:** v1 to v3 are portable; **v4** is hardware-bound, mixing a machine token into the wrapping key to tie the keymap to its machine.

**Lives in:** a `.red-xai-port` folder (port mode), or inside the sealed file itself (password mode).

## RSX3: the authenticated stream

**Holds:** your data, cut into 64 KiB chunks, each sealed with ChaCha20-Poly1305.

**Key ideas:**

- A fresh random salt per file feeds HKDF, which derives the file's own keys from the master key.
- Every chunk carries a counter and a final-chunk flag in its nonce, so chunks cannot be reordered, dropped, duplicated or extended.
- The header and the caller's **associated data** are authenticated; a file opens only with exactly the context it was sealed with.
- Readers verify the final chunk and a clean end of input before reporting success.

**Version:** RSX3 v2. Earlier blob formats RSX1 (password-only, PBKDF2) and RSX2 (password plus a server-held key) remain readable for migration.

## RSXC: the capability container

**Holds:** one RSX3 blob whose plaintext is padded to a **size band**, plus a small header naming the version, the band and the capability bits.

**Bands:** ten of them, from 383 B to 67,128,447 B total. A blob's size reveals only its band.

**Capabilities:** padded, stream v2, outer layer. The header is authenticated, so relabelling a band, clearing a capability or splicing blobs across bands is rejected, and a reader can require a capability up front.

## RSXA: the archive

**Holds:** a stream of entries, each with a type (file, folder, symlink or raw device data), a path relative to the archive root, permissions, size and modification time, followed by the entry's contents.

**Key ideas:**

- All metadata sits inside the RSX3 ciphertext; an archive reveals nothing about its tree.
- Contents are compressed with LZ before sealing; already-compressed types are stored as they are.
- Archives are bound to their role through associated data, so an archive cannot be passed off as a plain file or the other way round.
- Extraction is safe by default: no absolute paths, no `..`, no unsafe links, no setuid bits, no overwrites.

**Version:** v1.

## RSXO: the outer layer

**Holds:** a whole sealed blob, run through a keyed ARX-Feistel permutation so every output byte depends on every input byte, including the inner header. Authentication stays with the AEAD inside. Its presence is announced by the outer-layer capability.

**Version:** v1.

## RSXD: the decoy container

**Holds:** a random salt and a fixed number of equal slots. Each password opens one slot; every other slot is random. There is no header, and the total size is exactly one band. See [Decoy layout](decoy.md).

## RSXS: key cards

**Holds:** one Shamir share of the master key plus the information needed to combine shares and verify the result. See [Key cards](keycards.md).

## Ratchet blobs

**Holds:** a message index, a nonce, the ciphertext and its tag. The index ties each blob to one step of the ratchet chain; blobs open in order.

## RXAI: the easy-API container

**Holds:** a small wrapper with flags (password mode, text), the embedded keymap in password mode, the original file name, and the RSX3 blob. Text tokens are this container in Base64 with the `RXAI2.` prefix.

## How containers nest

```mermaid
flowchart TB
  F[Folder] --> RSXA
  RSXA --> RSX3
  RSX3 --> RSXC
  RSXC --> RSXO
  RSXO --> PNG[Red-X PNG]
  T[Text] --> RXAI
  RXAI --> TOK[RXAI2. token]
  M[Several payloads] --> RSXD
  RSXD --> PNG
  RSXD -. a payload may be .-> RSXD
```
