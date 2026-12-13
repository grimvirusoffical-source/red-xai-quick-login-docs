# Visual alphabet

The red-X carrier writes ciphertext in its own visual alphabet: a field of tiny red-X digits that reads as texture at normal size and as structure under the decoder. This chapter names the building blocks.

```mermaid
flowchart LR
  subgraph Canvas
    B[Brand border] --> H[Carrier header]
    H --> G[Grid of modules]
  end
  G --> D[Data glyphs]
  G --> P[Pilots]
  G --> S[Skeleton red-X marks]
  G --> C[Chaff and ghost digits]
  G --> X[Chromatic parity cells]
  G --> Y[Pyramid and operator texture]
```

## Modules

The canvas is a square grid of **modules**. The module size (in pixels) and the bits per module are carrier settings; the capacity planner picks the smallest grid that fits a payload. Each module is one of:

| Module | Role |
|---|---|
| **Data glyph** | Carries coded bits from the Reed–Solomon stream |
| **Pilot** | Known level, used to calibrate brightness and contrast |
| **Skeleton mark** | A red-X anchor stamped on top for alignment |
| **Header cell** | Part of the carrier header: version, flags, sizes and checksums |
| **Parity cell** | Chromatic parity of neighbouring levels (when enabled) |

## Digit glyphs

The alphabet's letters are **micro-digits**, the digits 0 to 9 drawn at a few pixels tall from a pre-rendered atlas, anti-aliased and softened so that at 100% they blend into the red-X pattern. A data glyph's **intensity level** carries its bits; the digit shape and the keyed base texture around it make every module look alike to the eye.

Levels are assigned so that the most likely misreading, a neighbouring level, costs the least, and error correction repairs it with ease.

## Operator glyphs

**Operators** are a second glyph family: eight operator symbols (plus, minus, times, divide, equals, dot, ring and x) at a few sizes and stroke weights, stamped as keyed texture in the colour channels. Together with the **multi-scale pyramid**, which repeats glyph structure at several sizes, they give the image consistent red-X detail at every zoom level. Neither carries data, and the decoder removes both.

## Chaff and ghost digits

Every cell gets keyed **chaff**: extra digits with zero mean over the cell, plus a keyed polarity. The decoder knows the key, rebuilds the chaff exactly and subtracts it before sampling, so it costs no capacity and no accuracy, while every cell on the canvas carries the same kind of digit texture.

## The border and the header

The **brand border** frames the grid and gives the decoder a fast first fix on position and scale. The **carrier header** tells the decoder the carrier version, which optional layers are on, the payload size and a payload checksum. It has its own error correction, independent of the payload.

## Keys in the carrier

The carrier derives a **visual key** to lay out pilots, chaff, polarity and texture. It is independent of your password: the carrier only ever handles ciphertext, and every byte it returns is authenticated by the crypto core afterwards.

## Optional layers

| Layer | Effect |
|---|---|
| Chaff | Zero-mean keyed digits in every cell (on by default) |
| Skeleton | Red-X anchor marks for alignment (on by default) |
| Procedural background | A keyed low-frequency wash that the decoder subtracts |
| Chromatic parity | Parity cells in the colour channels that steer confidence |
| Pyramid | Multi-scale glyph texture |
| Operators | Operator glyph texture |
| Deterministic | Byte-identical renders for the same blob |

## Capacity

The capacity planner maps a payload length to the smallest square grid for given module size and bits per module, including the Reed–Solomon overhead. Payloads from 383 B to 67,128,447 B (every size band) are verified.
