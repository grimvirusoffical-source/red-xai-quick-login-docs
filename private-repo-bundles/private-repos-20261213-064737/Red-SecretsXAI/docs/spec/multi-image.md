# Multi-image packages

One payload can travel as several red-X images. A **package** is a set of images that share a package identifier; each image carries one piece plus its index.

```mermaid
flowchart LR
  B[.Red_SecretXAI blob] --> K[Cut into k source pieces]
  K --> FC[Fountain coding → n pieces]
  FC --> I1[part_0000.png]
  FC --> I2[part_0001.png]
  FC --> I3[…]
  FC --> In[part_000n.png]
  I1 & I2 & In --> J[Join any sufficient subset]
  J --> B2[Same blob, byte for byte]
```

## Schemes

| Scheme | Pieces | Rebuild with |
|---|---|---|
| **Split** | *n* = *k* | All *k* images |
| **Fountain** | *n* ≥ *k* | A subset of the *n* images: with 4-of-6, any five |

## What each piece carries

- The **package identifier**, so pieces from different packages are never mixed.
- The **scheme**, *k*, the piece **index** and the piece size.
- The total payload length.
- A checksum over the piece.

Each piece is then rendered as a complete red-X carrier with its own error correction, so every image in a package also heals local damage on its own.

## Joining

The joiner reads every image it is given, groups pieces by package identifier, checks each piece, and solves for the source pieces: directly for split packages, by peeling the fountain code for fountain packages. The result is the original blob, which then goes through the normal [decode pipeline](decode.md) crypto stages.

## Files on disk

Packages are written as `part_0000.png`, `part_0001.png` and so on in one folder (the stem is configurable). The joiner accepts a folder or a list of files in any order.
