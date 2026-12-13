# The Red-SecretsXAI encoding language

Red-SecretsXAI is more than a file format: it is a small family of containers and a visual alphabet that fit together like the layers of a language. This specification explains each concept and each stage of the pipeline, so you can reason about what a sealed file is, how it is built and how it is read back.

## The layers at a glance

```mermaid
flowchart TB
  subgraph Content
    P[Plaintext: text · file · folder · app · drive]
  end
  subgraph Structure
    A[RSXA archive]
  end
  subgraph Privacy
    C[RSXC size band + capabilities]
    D[RSXD decoy slots]
  end
  subgraph Protection
    S[RSX3 authenticated stream]
    O[RSXO outer layer]
  end
  subgraph Keys
    K[KXAI keymap]
    R[Ratchet]
    X[RSXS key cards]
  end
  subgraph Carrier
    V[Red-X visual alphabet · ECC · fountain · PNG]
  end
  P --> A --> C --> S --> O --> V
  D --> V
  K --> S
  R --> S
  K --> X
```

| Layer | Name | Job |
|---|---|---|
| Keys | **KXAI** keymap | Holds the master key, wrapped by your password through Argon2id, optionally bound to hardware |
| Keys | **Ratchet** | Forward-secure key chain for a series of messages |
| Keys | **RSXS** key cards | Shamir shares of the master key, *k* of *n* |
| Structure | **RSXA** archive | Folders, apps and drives as a stream of entries |
| Privacy | **RSXC** capability container | Size-band padding and authenticated capability bits |
| Privacy | **RSXD** decoy container | Several passwords, several payloads, one random-looking blob |
| Protection | **RSX3** stream | ChaCha20-Poly1305 in authenticated 64 KiB chunks |
| Protection | **RSXO** outer layer | ARX-Feistel diffusion over a whole sealed blob |
| Carrier | **Red-X image** | Reed–Solomon, interleaving, fountain coding and the visual alphabet in a PNG |

## Chapters

1. [Containers](containers.md): what each container holds and how they nest.
2. [Encode pipeline](encode.md): from plaintext to PNG, stage by stage.
3. [Decode pipeline](decode.md): the exact inverse, with every check along the way.
4. [Visual alphabet](visual.md): micro-digit glyphs, operator glyphs and the carrier's building blocks.
5. [Multi-image packages](multi-image.md): splitting one payload across several images.
6. [Key cards](keycards.md): printable Shamir shares.
7. [Decoy layout](decoy.md): duress containers and nesting.
8. [Error codes](errors.md): every result code and what it means.

## Design principles

- **Authenticate first, release later.** No plaintext leaves the core until the data that produced it has been authenticated.
- **One opaque blob per carrier.** The image layer never interprets what it carries; it moves ciphertext.
- **Separate keys for separate jobs.** Every chunk, slot, layer and purpose gets its own key through HKDF-SHA256.
- **Explicit versions, no silent downgrades.** Every container states its version, and the capability header is authenticated so a reader can insist on the protections it expects.
- **Upgrades without breakage.** New versions are added alongside old ones: every keymap version keeps opening, and a reader refuses anything weaker than what it expects.
- **Never overwrite by surprise.** Outputs are written privately and moved into place only after full verification.

## Versioning and capabilities

Each container begins with an identifier and a version. The keymap has gone through four versions (v1–v3 portable, v4 hardware-bound); the stream is RSX3 v2; the capability container, archive, outer layer and key cards are each at v1. Capability bits announce optional protections (padding, stream v2, outer layer), and because they are authenticated, a reader can require them.

The core library reports its ABI version at run time (`rsx_abi_version`, currently 2.11). New features arrive as additive ABI minors.

## Test vectors

The `vectors/` folder holds JSON test vectors with positive and negative cases:

| File | Covers |
|---|---|
| `vectors/sha256.json`, `hmac_sha256.json`, `hkdf_sha256.json` | Hash and key derivation |
| `vectors/argon2id.json` | Password hashing |
| `vectors/chacha20_poly1305.json` | AEAD |
| `vectors/rsx1.json`, `rsx2.json`, `rsx3.json` | Sealed blob formats |
| `vectors/rsxc.json` | Capability container and size bands |

Runners in `sdk/` check them in Python, C++, C#, Java and JavaScript.
