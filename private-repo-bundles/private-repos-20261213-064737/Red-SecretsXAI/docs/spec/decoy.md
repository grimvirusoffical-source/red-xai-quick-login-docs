# Decoy layout

A decoy (duress) container holds several payloads behind several passwords in one blob. Each password opens its own payload, and nothing in the blob shows how many payloads exist.

```mermaid
flowchart TB
  subgraph Blob["RSXD blob: exactly one size band"]
    SALT[Random salt]
    S0[Slot 0]
    S1[Slot 1]
    S2[Slot 2]
    S3[Slot 3]
    REM[Remainder: random]
  end
  PW1[Password A] --> D1[Key A] --> S1
  PW2[Password B] --> D2[Key B] --> S3
  S0 -.- R[Unused slots: random bytes]
  S2 -.- R
```

## Structure

- A **random salt**, shared by all slots.
- A fixed number of **equal-size slots**, chosen at seal time.
- A **remainder** of random bytes, so the total is exactly one [size band](containers.md#rsxc-the-capability-container).

There is no identifier, version byte or header in the clear. Every part of the blob is either random or ciphertext, which looks random.

## Sealing

Each password independently picks its own slot and its own slot key, both derived from the password and the container's random salt through Argon2id and HKDF. Each payload is sealed with ChaCha20-Poly1305 in its slot, and every other slot and the remainder are filled with random bytes.

If two passwords land on the same slot, sealing reports `RSX_E_PARAM`; sealing again draws a new salt.

## Opening

Opening derives the slot and its key from the password, then authenticates that one slot. A correct password returns its payload; any other password fails authentication exactly like a wrong password would.

## Nesting

A slot's payload can itself be a decoy container. Each level has its own salt and passwords, so you can build layer within layer: an outer password reveals an inner container, which opens with its own password.

## Sizes

The total size is a function of the band and the slot count only (`duress_size(band, n_slots)`), never of the payloads, so every decoy container with the same settings has the same size.
