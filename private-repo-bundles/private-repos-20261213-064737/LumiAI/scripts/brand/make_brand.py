"""Regenerate LumiAI Reviews brand art: square app cover (LumiAI / Reviews / Walk the product) and the X banner
(same lockup left, Lumi AI right). Usage: python scripts/brand/make_brand.py"""
from pathlib import Path
from PIL import Image, ImageDraw, ImageFilter, ImageFont

ROOT = Path(__file__).resolve().parents[2]
SRC = ROOT / "dist" / "previews"
OUT = ROOT / "backend" / "toxicai" / "web" / "brand"
G = Path("/usr/share/fonts/truetype/sand-box/google")


def font(size, bold=True):
    for p in [G / "Barlow Condensed" / "BarlowCondensed-Bold.ttf", Path("/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf")]:
        if p.exists():
            return ImageFont.truetype(str(p), size)
    return ImageFont.load_default()


def bg(w, h):
    im = Image.new("RGB", (w, h), (10, 6, 14))
    glow = Image.new("RGB", (w, h), (0, 0, 0))
    d = ImageDraw.Draw(glow)
    d.ellipse([w * 0.45, -h * 0.3, w * 1.25, h * 1.1], fill=(110, 30, 170))
    d.ellipse([-w * 0.3, h * 0.55, w * 0.45, h * 1.5], fill=(150, 20, 90))
    im = Image.blend(im, glow.filter(ImageFilter.GaussianBlur(min(w, h) * 0.18)), 0.55)
    d = ImageDraw.Draw(im)
    for y in range(0, h, 6):                                   # faint scanlines
        d.line([(0, y), (w, y)], fill=(18, 10, 24))
    return im


def tentari(target_h):
    im = Image.open(SRC / "Tentari_v2toon_front.png").convert("RGBA")
    im = im.crop(im.getbbox())
    return im.resize((int(im.width * target_h / im.height), target_h), Image.LANCZOS)


def glow_paste(base, im, xy, color=(190, 80, 255)):
    a = im.split()[-1].filter(ImageFilter.GaussianBlur(18))
    halo = Image.new("RGBA", im.size, color + (0,))
    halo.putalpha(a.point(lambda v: int(v * 0.8)))
    base.alpha_composite(halo, xy)
    base.alpha_composite(im, xy)


def lockup(d, x, y, scale):
    d.text((x, y), "LumiAI", font=font(int(150 * scale)), fill=(244, 230, 255))
    d.text((x + int(6 * scale), y + int(150 * scale)), "REVIEWS", font=font(int(96 * scale)), fill=(196, 92, 255))
    d.rectangle([x + int(8 * scale), y + int(268 * scale), x + int(330 * scale), y + int(274 * scale)], fill=(255, 79, 168))
    d.text((x + int(8 * scale), y + int(290 * scale)), "Walk the product", font=font(int(48 * scale)), fill=(230, 210, 240))


def cover(size=1200):
    im = bg(size, size).convert("RGBA")
    t = tentari(int(size * 0.92))
    glow_paste(im, t, (size - t.width + int(size * 0.04), size - t.height))
    d = ImageDraw.Draw(im)
    lockup(d, int(size * 0.06), int(size * 0.08), size / 1200)
    d.text((int(size * 0.065), size - int(size * 0.09)), "AI reviews of sites, apps & products",
           font=font(int(size * 0.034)), fill=(180, 160, 200))
    return im.convert("RGB")


def banner(w=1500, h=500):
    im = bg(w, h).convert("RGBA")
    t = tentari(int(h * 1.55))
    t = t.crop((0, 0, t.width, int(h * 1.0)))                  # head-to-waist on the right
    glow_paste(im, t, (w - t.width - 60, 0))
    d = ImageDraw.Draw(im)
    lockup(d, 70, 70, 0.95)
    return im.convert("RGB")


if __name__ == "__main__":
    OUT.mkdir(parents=True, exist_ok=True)
    cover().save(OUT / "lumiai_reviews_cover.png")
    banner().save(OUT / "lumiai_reviews_x_banner.png")
    print("wrote", OUT)
