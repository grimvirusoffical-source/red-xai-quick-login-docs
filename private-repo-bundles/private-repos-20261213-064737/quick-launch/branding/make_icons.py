#!/usr/bin/env python3
"""QuickLaunch robot icon: a little square cartoon robot, blue/purple/black.
Draws the same shapes as robot.svg with Pillow (4x supersampled) and writes every size the apps need.
Run from the repo root: python3 branding/make_icons.py"""
import os, struct, io
from PIL import Image, ImageDraw, ImageFilter

BLUE, PURPLE, INK, BG = (61, 110, 255), (139, 92, 246), (10, 8, 22), (7, 7, 13)
EYE, GLOW = (210, 255, 255), (64, 224, 255)

def lerp(a, b, t): return tuple(int(a[i] + (b[i] - a[i]) * t) for i in range(3))

def gradient(w, h, a, b):
    g = Image.new("RGB", (w, h))
    d = ImageDraw.Draw(g)
    for i in range(w + h):
        d.line([(i, 0), (0, i)], fill=lerp(a, b, i / (w + h)))
    return g

def draw(size, small=False):
    S = size * 4
    u = S / 64.0  # design grid is 64x64 (same as robot.svg)
    img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    # tile: black rounded square with a blue->purple rim
    rim = gradient(S, S, BLUE, PURPLE)
    m = Image.new("L", (S, S), 0); ImageDraw.Draw(m).rounded_rectangle((0, 0, S - 1, S - 1), radius=int(14 * u), fill=255)
    img.paste(rim, (0, 0), m)
    m2 = Image.new("L", (S, S), 0); ImageDraw.Draw(m2).rounded_rectangle((1.6 * u, 1.6 * u, S - 1.6 * u, S - 1.6 * u), radius=int(12.6 * u), fill=255)
    img.paste(Image.new("RGB", (S, S), BG), (0, 0), m2)
    ow = max(1, int((1.4 if not small else 1.8) * u))
    def box(x0, y0, x1, y1, r, fill, outline=INK, w=ow):
        d.rounded_rectangle((x0 * u, y0 * u, x1 * u, y1 * u), radius=r * u, fill=fill, outline=outline, width=w)
    # antenna
    d.line(((32 * u, 15 * u), (32 * u, 10 * u)), fill=INK, width=int(3.2 * u))
    d.line(((32 * u, 15 * u), (32 * u, 10 * u)), fill=PURPLE, width=int(1.6 * u))
    d.ellipse((28.6 * u, 5.2 * u, 35.4 * u, 12 * u), fill=PURPLE, outline=INK, width=ow)
    if not small:
        d.ellipse((30 * u, 6.4 * u, 31.8 * u, 8.2 * u), fill=(220, 200, 255))
    box(25.5, 12.4, 38.5, 17.4, 2, PURPLE)
    # ears
    box(7.5, 25, 15.5, 41, 2.4, BLUE)
    box(48.5, 25, 56.5, 41, 2.4, PURPLE)
    # feet
    box(18, 46, 28, 56, 2, BLUE)
    box(36, 46, 46, 56, 2, PURPLE)
    # head: gradient body
    head = gradient(S, S, (72, 120, 255), (150, 92, 250))
    hm = Image.new("L", (S, S), 0); ImageDraw.Draw(hm).rounded_rectangle((13 * u, 16 * u, 51 * u, 50 * u), radius=8 * u, fill=255)
    img.paste(head, (0, 0), hm)
    d.rounded_rectangle((13 * u, 16 * u, 51 * u, 50 * u), radius=8 * u, outline=INK, width=ow)
    # face screen
    face = gradient(S, S, (52, 84, 222), (110, 70, 226))
    fm = Image.new("L", (S, S), 0); ImageDraw.Draw(fm).rounded_rectangle((17 * u, 20 * u, 47 * u, 45.5 * u), radius=5.5 * u, fill=255)
    img.paste(face, (0, 0), fm)
    d.rounded_rectangle((17 * u, 20 * u, 47 * u, 45.5 * u), radius=5.5 * u, outline=INK, width=ow)
    # eyes with glow
    glow = Image.new("RGBA", (S, S), (0, 0, 0, 0)); gd = ImageDraw.Draw(glow)
    for cx in (25, 39):
        gd.ellipse(((cx - 5.6) * u, 25.6 * u, (cx + 5.6) * u, 36.8 * u), fill=GLOW + (150,))
    glow = glow.filter(ImageFilter.GaussianBlur(1.6 * u))
    img.alpha_composite(glow)
    for cx in (25, 39):
        d.ellipse(((cx - 4.6) * u, 26.6 * u, (cx + 4.6) * u, 35.8 * u), fill=INK)
        d.ellipse(((cx - 3.4) * u, 27.8 * u, (cx + 3.4) * u, 34.6 * u), fill=GLOW)
        d.ellipse(((cx - 2.2) * u, 29 * u, (cx + 2.2) * u, 33.4 * u), fill=EYE)
        if not small:
            d.ellipse(((cx - 2.6) * u, 28.4 * u, (cx - 0.8) * u, 30.2 * u), fill=(255, 255, 255))
    # smile
    if size >= 24:
        d.arc((27.4 * u, 34.6 * u, 36.6 * u, 41.4 * u), start=20, end=160, fill=INK, width=max(1, int(1.5 * u)))
    # shine on the head
    if not small:
        d.arc((15 * u, 18 * u, 27 * u, 30 * u), start=185, end=260, fill=(170, 200, 255), width=int(1.1 * u))
    return img.resize((size, size), Image.LANCZOS)

def ico(path, sizes):
    imgs = [draw(s, s <= 32) for s in sizes]
    datas = []
    for im in imgs:
        b = io.BytesIO(); im.save(b, "PNG"); datas.append(b.getvalue())
    off = 6 + 16 * len(imgs)
    out = struct.pack("<HHH", 0, 1, len(imgs))
    for s, data in zip(sizes, datas):
        out += struct.pack("<BBBBHHII", s % 256, s % 256, 0, 0, 1, 32, len(data), off)
        off += len(data)
    with open(path, "wb") as f:
        f.write(out + b"".join(datas))

def icns(path):
    # PNG-payload icns entries (macOS 10.7+)
    kinds = [("icp4", 16), ("icp5", 32), ("icp6", 64), ("ic07", 128), ("ic08", 256), ("ic09", 512), ("ic10", 1024), ("ic11", 32), ("ic12", 64), ("ic13", 256), ("ic14", 512)]
    body = b""
    for k, s in kinds:
        b = io.BytesIO(); draw(s, s <= 32).save(b, "PNG"); data = b.getvalue()
        body += k.encode() + struct.pack(">I", len(data) + 8) + data
    with open(path, "wb") as f:
        f.write(b"icns" + struct.pack(">I", len(body) + 8) + body)

if __name__ == "__main__":
    root = os.path.dirname(os.path.abspath(__file__))
    out = os.path.join(root, "out"); os.makedirs(out, exist_ok=True)
    for s in (16, 24, 32, 48, 64, 128, 256, 512, 1024):
        draw(s, s <= 32).save(os.path.join(out, "icon-%d.png" % s))
    ico(os.path.join(out, "icon.ico"), [16, 24, 32, 48, 64, 128, 256])
    icns(os.path.join(out, "icon.icns"))
    print("wrote", sorted(os.listdir(out)))
