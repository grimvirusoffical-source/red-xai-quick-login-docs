#!/usr/bin/env python3
"""Draws the house banner ads (960x160, 6:1) into Portal/ads/img/ and the app asset catalog,
plus the Plus alternate app icons (Stealth, Gold) and their previews. Re-run after changing copy."""
import json, math, pathlib
from PIL import Image, ImageDraw, ImageFont, ImageFilter, ImageOps, ImageEnhance
ROOT = pathlib.Path(__file__).resolve().parent.parent
FONT = "/usr/share/fonts/truetype/sand-box/google/Inter/Inter-VariableFont_opsz,wght.ttf"
W, H = 960, 160

def font(size, weight):
    f = ImageFont.truetype(FONT, size)
    try: f.set_variation_by_axes([min(32, max(14, size)), weight])
    except Exception: pass
    return f

def rounded(im, r):
    m = Image.new("L", im.size, 0); ImageDraw.Draw(m).rounded_rectangle([0, 0, im.size[0] - 1, im.size[1] - 1], r, fill=255)
    out = Image.new("RGBA", im.size, (0, 0, 0, 0)); out.paste(im, (0, 0), m); return out

def virus_mark(size, c1, c2):
    s = size * 4; im = Image.new("RGBA", (s, s), (0, 0, 0, 0)); d = ImageDraw.Draw(im); k = s / 64; w = int(3 * k)
    d.ellipse([15 * k, 15 * k, 49 * k, 49 * k], outline=c1, width=w)
    for a in range(0, 360, 45):
        r = math.radians(a); x1, y1 = 32 + 19 * math.cos(r), 32 + 19 * math.sin(r); x2, y2 = 32 + 26 * math.cos(r), 32 + 26 * math.sin(r)
        d.line([x1 * k, y1 * k, x2 * k, y2 * k], fill=c2, width=w)
        cx, cy = 32 + 28.5 * math.cos(r), 32 + 28.5 * math.sin(r); d.ellipse([(cx - 2.5) * k, (cy - 2.5) * k, (cx + 2.5) * k, (cy + 2.5) * k], fill=c2)
    d.ellipse([27 * k, 27 * k, 37 * k, 37 * k], fill=c1)
    return im.resize((size, size), Image.LANCZOS)

def monogram(size, text, bg, fg):
    im = Image.new("RGBA", (size, size), bg); d = ImageDraw.Draw(im); f = font(int(size * 0.46), 800)
    b = d.textbbox((0, 0), text, font=f); d.text(((size - (b[2] - b[0])) / 2 - b[0], (size - (b[3] - b[1])) / 2 - b[1]), text, font=f, fill=fg)
    return im

def banner(name, icon, title, sub, cta, c_bg1, c_bg2, accent):
    im = Image.new("RGB", (W, H), c_bg1); px = im.load()
    for x in range(W):
        t = x / W; col = tuple(int(c_bg1[i] * (1 - t) + c_bg2[i] * t) for i in range(3))
        for y in range(H): px[x, y] = col
    im = im.convert("RGBA")
    glow = Image.new("L", (W, H), 0); ImageDraw.Draw(glow).ellipse([-60, -40, 240, 200], fill=60)
    glow = glow.filter(ImageFilter.GaussianBlur(45)); im = Image.composite(Image.new("RGBA", (W, H), accent + (255,)), im, glow)
    ic = rounded(icon.convert("RGBA").resize((116, 116), Image.LANCZOS), 26); im.alpha_composite(ic, (22, 22))
    d = ImageDraw.Draw(im)
    d.text((160, 34), title, font=font(42, 750), fill=(255, 255, 255))
    d.text((161, 90), sub, font=font(25, 450), fill=(255, 255, 255, 190))
    f = font(26, 700); b = d.textbbox((0, 0), cta, font=f); bw = b[2] - b[0] + 44
    x0 = W - bw - 26; d.rounded_rectangle([x0, 52, W - 26, 108], 28, fill=accent)
    lum = sum(accent) / 3; d.text((x0 + 22 - b[0], 80 - (b[3] - b[1]) / 2 - b[1]), cta, font=f, fill=(0, 0, 0) if lum > 140 else (255, 255, 255))
    return im.convert("RGB")

def write_asset(name, im, folder):
    d = folder / f"{name}.imageset"; d.mkdir(parents=True, exist_ok=True); im.save(d / f"{name}.png", optimize=True)
    (d / "Contents.json").write_text(json.dumps({"images": [{"idiom": "universal", "filename": f"{name}.png", "scale": "3x"}],
                                                "info": {"author": "xcode", "version": 1}}, indent=2))

def appicon(name, im, folder):
    d = folder / f"{name}.appiconset"; d.mkdir(parents=True, exist_ok=True); im.convert("RGB").save(d / "icon-1024.png", optimize=True)
    (d / "Contents.json").write_text(json.dumps({"images": [{"filename": "icon-1024.png", "idiom": "universal", "platform": "ios", "size": "1024x1024"}],
                                                "info": {"author": "xcode", "version": 1}}, indent=2))

if __name__ == "__main__":
    out = ROOT / "Portal/ads/img"; out.mkdir(parents=True, exist_ok=True)
    cat = ROOT / "App/Assets.xcassets"
    app_icon = Image.open(cat / "AppIcon.appiconset/icon-1024.png")
    ads = {
        "house-vortex": banner("house-vortex", Image.open(ROOT / "AppStore/house-ads-src/vortex.jpg"), "Red-XAI Vortex",
                               "Native desktop app for Windows, macOS and Linux", "Download", (14, 8, 24), (40, 10, 40), (190, 60, 255)),
        "house-portal": banner("house-portal", app_icon, "Red Secrets Portal", "Seal and open messages from any browser",
                               "Open", (18, 4, 6), (52, 6, 12), (220, 18, 30)),
        "house-infectednation": banner("house-infectednation", monogram(256, "IN", (12, 12, 12, 255), (255, 60, 170)), "InfectedNation",
                                       "Where independent artists get heard", "Join", (10, 10, 14), (36, 8, 30), (255, 60, 170)),
        "house-frequency": banner("house-frequency", Image.alpha_composite(Image.new("RGBA", (256, 256), (8, 10, 8, 255)),
                                  virus_mark(256, (166, 255, 0, 255), (57, 255, 20, 255))), "Infected Frequency",
                                  "GRIM-VIRUS 24/7 radio and community", "Listen", (6, 10, 6), (14, 30, 10), (110, 255, 30)),
    }
    for n, im in ads.items():
        im.save(out / f"{n}.png", optimize=True); write_asset(n, im, cat)
    # Plus alternate icons: Stealth (dark, desaturated) and Gold (warm tint)
    rgb = app_icon.convert("RGB"); r, gch, b = rgb.split()
    mask = r.point(lambda v: 255 if v > 110 else 0).filter(ImageFilter.GaussianBlur(1.2))   # the red X
    stealth = Image.composite(Image.new("RGB", rgb.size, (92, 92, 96)), Image.new("RGB", rgb.size, (6, 6, 7)), mask)
    grad = Image.linear_gradient("L").resize(rgb.size); gold_x = ImageOps.colorize(grad, black=(255, 222, 120), white=(196, 140, 40))
    gold = Image.composite(gold_x, ImageOps.colorize(grad, black=(30, 20, 6), white=(12, 8, 2)), mask)
    appicon("AppIconStealth", stealth, cat); appicon("AppIconGold", gold, cat)
    for n, im in {"IconPreviewClassic": app_icon, "IconPreviewStealth": stealth, "IconPreviewGold": gold}.items():
        write_asset(n, im.convert("RGB").resize((180, 180), Image.LANCZOS), cat)
    print("wrote", ", ".join(ads), "+ AppIconStealth, AppIconGold")
