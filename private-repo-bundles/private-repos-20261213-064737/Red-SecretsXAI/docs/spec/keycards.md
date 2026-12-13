# Key cards

Key cards turn your master key into printable red-X images. Any *k* of the *n* cards rebuild the key; fewer than *k* reveal nothing about it.

```mermaid
flowchart LR
  KM[Keymap] --> MK[Master key, 256 bits]
  MK --> SH[Shamir split<br/>threshold k, n shares]
  SH --> C1[Card 1 of n]
  SH --> C2[Card 2 of n]
  SH --> Cn[Card n of n]
  C1 & C2 & Cn --> CO[Combine any k]
  CO --> V{Authenticated check}
  V -->|ok| NK[New keymap under a new password]
  V -->|fail| E[RSX_E_AUTH]
```

## What a card holds

Each card is an **RSXS** share rendered with the red-X carrier. A share carries:

- the share **index**, the threshold *k* and the total *n*;
- the share value itself, the same length as the secret;
- a **set identifier** and an **authenticated check** over the secret, so shares from different sets and wrong or forged shares are rejected when combined.

Card files are named `red-x-keycard-<i>-of-<n>-k<k>.png`.

## Splitting

Splitting reads the master key from an unlocked keymap and applies Shamir secret sharing with constant-time arithmetic and fresh randomness for every split.

## Combining

Combining takes any *k* distinct shares, rebuilds the key, checks the authenticated tag and, on success, writes a fresh keymap under the new password you choose. The restored keymap gets a new generation number, so it is never mistaken for a rollback.

| Result | Meaning |
|---|---|
| `RSX_OK` | Key rebuilt and keymap written |
| `RSX_E_RANGE` | Fewer than *k* distinct shares |
| `RSX_E_FORMAT` | Shares from different sets, or a damaged share header |
| `RSX_E_AUTH` | Wrong or forged shares; nothing is written |

## Tips

- Store cards in separate places, and give them to different people if you like.
- A card is an image: keep the PNG file, or print it and scan it back as PNG.
