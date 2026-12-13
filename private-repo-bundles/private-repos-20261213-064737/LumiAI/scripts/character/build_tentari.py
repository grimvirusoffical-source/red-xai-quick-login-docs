"""Build Tentari (LumiAI VTuber OC) from the pixiv VRM1_Constraint_Twist_Sample base (VRM Public License 1.0:
modification + redistribution allowed). Headless:

  blender -b --python scripts/character/build_tentari.py -- <base.vrm> <out.vrm>

Needs the VRM Add-on for Blender and Pillow inside Blender's Python. Everything is procedural and deterministic
(seeded): skin/clothes/hair/eye recolors, Toga-style messy double buns + loose strands, stitched-mouth texture painted
onto the face/lip UVs (so the stitches move with the aa/ih/ou/ee/oh blendshapes), piercings, tattoos, painted nails,
gothic choker, and three footwear meshes (Footwear_Boots / Footwear_Socks / none = barefoot) toggled at runtime."""
import math
import random
import sys

import addon_utils
import bmesh
import bpy
import numpy as np
from mathutils import Vector
from mathutils.bvhtree import BVHTree
from PIL import Image, ImageDraw, ImageFilter

argv = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
BASE = argv[0] if argv else "/workspace/vrmwork/twist.vrm"
OUT = argv[1] if len(argv) > 1 else "/workspace/vrmwork/Tentari.vrm"
SCALE = 0.94                      # 1.60 m base -> ~1.50 m: short and petite, adult proportions kept
PURPLE = (128, 40, 190)
PURPLE_HI = (170, 80, 230)
BLACK = (14, 12, 18)
THREAD = (22, 16, 28)
SILVER = (205, 205, 215)
rng = random.Random(23)

bpy.ops.wm.read_factory_settings(use_empty=True)
addon_utils.enable("VRM_Addon_for_Blender-release", default_set=True)
bpy.ops.import_scene.vrm(filepath=BASE)
ARM = next(o for o in bpy.data.objects if o.type == "ARMATURE")
BODY, FACE, HAIR = bpy.data.objects["Body"], bpy.data.objects["Face"], bpy.data.objects["Hair"]

# ------------------------------------------------------------------ 0. mature face: mesh tweak applied to every shape key
def smoothstep(x):
    x = max(0.0, min(1.0, x))
    return x * x * (3 - 2 * x)


def mature_face():
    """Narrower, slightly lifted (cat-eye) eyes, a narrower defined jaw, raised cheekbones and a longer chin.
    The same per-vertex transform (weights from the basis) is applied to every shape key, so blink/visemes stay right.
    Vertices near the face mesh border get no change, so the face never separates from the head/neck."""
    from mathutils.kdtree import KDTree
    me = FACE.data
    mw = FACE.matrix_world
    basis = [mw @ v.co for v in me.vertices]
    bm = bmesh.new()
    bm.from_mesh(me)
    border = [v.index for v in bm.verts if v.is_boundary]
    bm.free()
    kd = KDTree(len(border))
    for i, vi in enumerate(border):
        kd.insert(basis[vi], i)
    kd.balance()
    mats = [m.name for m in me.materials]
    eye_v = {"L": [], "R": []}
    for p in me.polygons:
        if mats[p.material_index] == "EyeIris_00_EYE":
            c = mw @ p.center
            eye_v["L" if c.x > 0 else "R"].append(c)
    eyes = {k: sum(v, Vector()) / len(v) for k, v in eye_v.items() if v}
    ops = []                                            # per vertex: (eye_center, s_eye, tilt, jaw, cheek, chin)
    for i, p in enumerate(basis):
        _, _, dist = kd.find(p)
        keep = smoothstep(dist / 0.012)
        we, ec = 0.0, None
        for c in eyes.values():
            d = ((p.x - c.x) / 0.036) ** 2 + ((p.z - c.z) / 0.026) ** 2
            if d < 1:
                we, ec = (1 - d) ** 1.5, c
        front = smoothstep((-p.y - 0.02) / 0.04)
        jaw = smoothstep((1.418 - p.z) / 0.04) * front * keep
        cheek = math.exp(-(((abs(p.x) - 0.060) / 0.014) ** 2 + ((p.z - 1.418) / 0.012) ** 2)) * front * keep
        chin = smoothstep((1.378 - p.z) / 0.02) * math.exp(-(p.x / 0.02) ** 2) * front * keep
        ops.append((ec, we * keep, jaw, cheek, chin))

    def f(i, p):
        ec, we, jaw, cheek, chin = ops[i]
        q = p.copy()
        if ec is not None and we > 0:
            q.z = ec.z + (q.z - ec.z) * (1 - 0.22 * we)                     # narrower eyes
            q.z += 0.0022 * we * (abs(q.x) - abs(ec.x)) / 0.036               # lift outer corners
        q.x *= 1 - 0.075 * jaw                                                # narrower, more defined jaw
        q.x += math.copysign(0.0022 * cheek, q.x)                              # cheekbones out
        q.y -= 0.0012 * cheek
        q.z -= 0.0025 * chin                                                   # slightly longer chin
        return q

    inv = mw.inverted()
    if me.shape_keys:
        for kb in me.shape_keys.key_blocks:
            for i, d in enumerate(kb.data):
                d.co = inv @ f(i, mw @ d.co)
    for i, v in enumerate(me.vertices):
        v.co = inv @ f(i, basis[i])
    print("TENTARI mature face eyes", {k: tuple(round(x, 3) for x in v) for k, v in eyes.items()})


mature_face()


# ------------------------------------------------------------------ image helpers
IMGS = {}
ORIG_W = {}


def pil(name):
    if name not in IMGS:
        im = bpy.data.images[name]
        w, h = im.size
        a = np.empty(w * h * 4, np.float32)
        im.pixels.foreach_get(a)
        IMGS[name] = Image.fromarray((a.reshape(h, w, 4)[::-1] * 255 + 0.5).astype(np.uint8), "RGBA")
        ORIG_W[name] = w
    return IMGS[name]


def upscale(name, k):
    """Higher-res texture (UVs are normalised, so they stay valid). Paint radii are given in original-size px."""
    img = pil(name)
    IMGS[name] = img.resize((img.size[0] * k, img.size[1] * k), Image.LANCZOS)


def flush():
    for name, img in IMGS.items():
        im = bpy.data.images[name]
        if tuple(im.size) != img.size:
            im.scale(*img.size)
        a = (np.asarray(img.convert("RGBA"), np.float32)[::-1] / 255.0).ravel()
        im.pixels.foreach_set(a)
        im.pack()


def new_image(name, img):
    im = bpy.data.images.new(name, img.size[0], img.size[1], alpha=True)
    IMGS[name] = img.convert("RGBA")
    ORIG_W[name] = img.size[0]
    return im


MAT_IMG = {"Face_00_SKIN": "Face_00", "FaceMouth_00_FACE": "FaceMouth_00", "Body_00_SKIN": "Body_00",
           "Tops_01_CLOTH": "Tops_01", "Bottoms_01_CLOTH": "Bottoms_01", "Shoes_01_CLOTH": "Shoes_01"}


class Surface:
    """Ray-cast onto a mesh (rest pose, world space) and map hits to (material, uv)."""

    def __init__(self, obj, mats=None):
        me = obj.data
        me.calc_loop_triangles()
        mw = obj.matrix_world
        self.obj, self.me = obj, me
        tris = [t for t in me.loop_triangles if mats is None or me.materials[t.material_index].name in mats]
        self.tris = tris
        verts = [mw @ v.co for v in me.vertices]
        self.verts = verts
        self.bvh = BVHTree.FromPolygons(verts, [tuple(t.vertices) for t in tris])
        self.uv = me.uv_layers.active.data

    def _uv(self, i, p):
        t = self.tris[i]
        a, b, c = (self.verts[v] for v in t.vertices)
        v0, v1, v2 = b - a, c - a, p - a
        d00, d01, d11, d20, d21 = v0.dot(v0), v0.dot(v1), v1.dot(v1), v2.dot(v0), v2.dot(v1)
        den = d00 * d11 - d01 * d01 or 1e-12
        w1 = (d11 * d20 - d01 * d21) / den
        w2 = (d00 * d21 - d01 * d20) / den
        w0 = 1 - w1 - w2
        uv = (self.uv[t.loops[0]].uv * w0 + self.uv[t.loops[1]].uv * w1 + self.uv[t.loops[2]].uv * w2)
        return self.me.materials[t.material_index].name, (uv.x, uv.y)

    def ray(self, origin, direction, dist=1.0):
        loc, nrm, i, d = self.bvh.ray_cast(Vector(origin), Vector(direction).normalized(), dist)
        if loc is None:
            return None
        m, uv = self._uv(i, loc)
        return {"loc": loc, "normal": nrm, "mat": m, "uv": uv}

    def nearest(self, p):
        loc, nrm, i, d = self.bvh.find_nearest(Vector(p))
        m, uv = self._uv(i, loc)
        return {"loc": loc, "normal": nrm, "mat": m, "uv": uv}


def px(img, uv):
    return uv[0] * img.size[0], (1 - uv[1]) * img.size[1]


def dot(hit, color, radius_px):
    if not hit or hit["mat"] not in MAT_IMG:
        return
    name = MAT_IMG[hit["mat"]]
    img = pil(name)
    x, y = px(img, hit["uv"])
    radius_px = radius_px * img.size[0] / ORIG_W.get(name, img.size[0])
    ImageDraw.Draw(img).ellipse([x - radius_px, y - radius_px, x + radius_px, y + radius_px], fill=color + (255,))


def stroke(surf, pts, direction, color, radius_px, samples=24, back=0.5):
    """Paint a 3D polyline onto the surface by casting rays along `direction` from points slightly in front."""
    d = Vector(direction).normalized()
    for (p0, p1) in zip(pts, pts[1:]):
        p0, p1 = Vector(p0), Vector(p1)
        for k in range(samples + 1):
            p = p0.lerp(p1, k / samples)
            dot(surf.ray(p - d * back, d, back * 2), color, radius_px)


# ------------------------------------------------------------------ 1. recolors
def recolor(name, fn):
    img = pil(name)
    a = np.asarray(img, np.float32)
    rgb, alpha = a[..., :3], a[..., 3:]
    IMGS[name] = Image.fromarray(np.concatenate([np.clip(fn(rgb), 0, 255), alpha], -1).astype(np.uint8), "RGBA")


def luma(rgb):
    return (rgb[..., 0:1] * 0.299 + rgb[..., 1:2] * 0.587 + rgb[..., 2:3] * 0.114)


def pale_skin(rgb):
    """Porcelain white skin with a faint cool tint; keeps the painted shading/blush structure."""
    l = luma(rgb)
    skinish = (rgb[..., 0:1] > rgb[..., 2:3] + 8) & (l > 120)
    pale = np.concatenate([l * 0.55 + 118, l * 0.55 + 114, l * 0.55 + 122], -1)
    return np.where(skinish, pale * 0.85 + rgb * 0.15, rgb)


upscale("Face_00", 2)
upscale("FaceMouth_00", 2)
recolor("Face_00", pale_skin)
recolor("Body_00", pale_skin)
recolor("FaceBrow_00", lambda rgb: rgb * 0.15)                               # black brows
recolor("HairBack_00", lambda rgb: luma(rgb) * 0.12 + np.array([6, 4, 10]))  # black scalp
recolor("FaceMouth_00", lambda rgb: rgb * np.array([0.62, 0.5, 0.66]))       # muted, slightly purple lips/mouth


def goth_cloth(rgb):
    l = luma(rgb) / 255.0
    return np.concatenate([l * 34 + 6, l * 28 + 5, l * 40 + 9], -1)          # black fabric, shading preserved


recolor("Tops_01", goth_cloth)
recolor("Bottoms_01", lambda rgb: goth_cloth(rgb) * 0.9)

def trim_boundaries(obj, mat, width_px, color=PURPLE):
    """Purple trim along the open borders (hem, sleeves, collar) of a material's faces, drawn in UV space."""
    bm = bmesh.new()
    bm.from_mesh(obj.data)
    uvl = bm.loops.layers.uv.active
    mi = [m.name for m in obj.data.materials].index(mat)
    img = pil(MAT_IMG[mat])
    d = ImageDraw.Draw(img)
    for e in bm.edges:
        fs = [f for f in e.link_faces if f.material_index == mi]
        if len(fs) != 1:
            continue
        if all(abs((obj.matrix_world @ v.co).x) < 0.002 for v in e.verts):
            continue                                          # centre-line mesh seam, not a real hem
        f = fs[0]
        uv = {l.vert.index: l[uvl].uv for l in f.loops}
        a, b = (px(img, uv[v.index]) for v in e.verts)
        d.line([a, b], fill=color + (255,), width=width_px)
    bm.free()


# shoes -> black gothic shoes with purple laces and a dark sole
recolor("Shoes_01", lambda rgb: np.where(luma(rgb) > 150, np.array([40, 34, 48]) + (luma(rgb) - 150) * 0.15,
                                         rgb * 0.35 + np.array([4, 2, 8])))
trim_boundaries(BODY, "Tops_01_CLOTH", 22)
trim_boundaries(BODY, "Bottoms_01_CLOTH", 10)
trim_boundaries(BODY, "Shoes_01_CLOTH", 6)


# ------------------------------------------------------------------ 2. eyes: heterochromia (left black, right purple), hi-res
def paint_iris(a, cx, cy, rx, ry, pal, seed):
    H, W = a.shape[:2]
    r_ = np.random.default_rng(seed)
    yy, xx = np.mgrid[max(0, int(cy - ry) - 3):min(H, int(cy + ry) + 4), max(0, int(cx - rx) - 3):min(W, int(cx + rx) + 4)]
    dx, dy = (xx - cx) / max(rx, 1), (yy - cy) / max(ry, 1)
    r = np.sqrt(dx * dx + dy * dy)
    ang = np.arctan2(dy, dx)
    fib = np.interp(ang, np.linspace(-np.pi, np.pi, 181), r_.random(181))           # radial fibres
    fib = 0.75 + 0.5 * (0.6 * fib + 0.4 * np.interp(ang * 3 % (2 * np.pi) - np.pi, np.linspace(-np.pi, np.pi, 91), r_.random(91)))
    g = np.clip((dy + 1) / 2, 0, 1)[..., None] ** 1.4                                 # lighter towards the bottom
    col = (np.array(pal["mid"]) * (1 - g) + np.array(pal["low"]) * g) * fib[..., None]
    col = col * (1 - 0.45 * np.clip((r - 0.55) / 0.3, 0, 1))[..., None]               # darker towards the rim
    collar = np.exp(-((r - 0.48) / 0.05) ** 2)[..., None]                              # collarette ring
    col = col * (1 - 0.35 * collar) + np.array(pal["low"]) * 0.35 * collar
    col = np.where((r > 0.86)[..., None], np.array(pal["rim"]), col)                  # limbal ring
    pupil = np.clip((0.36 - r) / 0.03, 0, 1)[..., None]
    col = col * (1 - pupil) + np.array(pal["pupil"]) * pupil
    shade = np.clip((-dy - 0.2) / 0.8, 0, 1)[..., None] * 0.55                         # upper-lid shadow (depth)
    col = col * (1 - shade)
    for (hx, hy, hr, hs) in ((-0.36, -0.40, 0.20, 1.0), (0.34, 0.36, 0.09, 0.9), (0.05, 0.55, 0.30, 0.18)):
        h = np.clip(1 - np.sqrt((dx - hx) ** 2 + (dy - hy) ** 2) / hr, 0, 1)[..., None]
        h = np.clip(h * 3, 0, 1) * hs
        col = col * (1 - h) + np.array([252, 248, 255]) * h
    inside = r <= 1.0
    a[yy[inside], xx[inside], :3] = np.clip(col[inside], 0, 255).astype(np.uint8)
    a[yy[inside], xx[inside], 3] = 255


def heterochromia():
    me = FACE.data
    uvl = me.uv_layers.active.data
    mi = [m.name for m in me.materials].index("EyeIris_00_EYE")
    boxes = {"L": [], "R": []}
    for p in me.polygons:
        if p.material_index != mi:
            continue
        side = "L" if p.center.x > 0 else "R"          # +X is the character's left in VRM/Blender
        for li in p.loop_indices:
            if side == "L":
                uvl[li].uv.x -= 0.5                     # give the left eye its own (previously unused) iris area
            boxes[side].append(tuple(uvl[li].uv))
    upscale("EyeIris_00", 2)
    img = pil("EyeIris_00")
    W, H = img.size
    a = np.asarray(img).copy()
    pal = {"L": dict(rim=(2, 2, 4), mid=(30, 28, 38), low=(78, 70, 92), pupil=(0, 0, 0)),
           "R": dict(rim=(30, 6, 50), mid=(118, 40, 182), low=(205, 132, 252), pupil=(18, 3, 30))}
    for k, (side, uvs) in enumerate(boxes.items()):
        us, vs = [u for u, _ in uvs], [v for _, v in uvs]
        x0, x1 = min(us) * W, max(us) * W
        y0, y1 = (1 - max(vs)) * H, (1 - min(vs)) * H
        paint_iris(a, (x0 + x1) / 2, (y0 + y1) / 2, (x1 - x0) / 2, (y1 - y0) / 2, pal[side], 23 + k)
    IMGS["EyeIris_00"] = Image.fromarray(a, "RGBA")


heterochromia()
recolor("FaceEyeline_00", lambda rgb: rgb * 0.05)          # black lash line


# ------------------------------------------------------------------ 3. face details painted on the deforming face UVs
FACE_S = Surface(FACE, {"Face_00_SKIN", "FaceMouth_00_FACE"})
SKIN_S = Surface(FACE, {"Face_00_SKIN"})
BODY_S = Surface(BODY, {"Body_00_SKIN"})
TOPS_S = Surface(BODY, {"Tops_01_CLOTH"})
FWD = (0, 1, 0)                                   # the avatar faces -Y, so "into the face" is +Y


class Soft:
    """Soft (blurred, alpha-blended) paint layer for makeup."""

    def __init__(self):
        self.layers = {}

    def dot(self, hit, color, r, alpha):
        if not hit or hit["mat"] not in MAT_IMG:
            return
        name = MAT_IMG[hit["mat"]]
        img = pil(name)
        L = self.layers.setdefault(name, Image.new("RGBA", img.size, (0, 0, 0, 0)))
        x, y = px(img, hit["uv"])
        r = r * img.size[0] / ORIG_W[name]
        ImageDraw.Draw(L).ellipse([x - r, y - r, x + r, y + r], fill=color + (int(alpha),))

    def apply(self, blur):
        for name, L in self.layers.items():
            k = blur * pil(name).size[0] / ORIG_W[name]
            IMGS[name] = Image.alpha_composite(pil(name), L.filter(ImageFilter.GaussianBlur(k)))
        self.layers = {}


EYES = {}
for p in FACE.data.polygons:
    if FACE.data.materials[p.material_index].name == "EyeIris_00_EYE":
        c = FACE.matrix_world @ p.center
        EYES.setdefault("L" if c.x > 0 else "R", []).append(c)
EYES = {k: sum(v, Vector()) / len(v) for k, v in EYES.items()}

# mouth line: darkest texel down the centre column
MZ, best = 1.389, None
for k in range(60):
    z = 1.376 + k * 0.0005
    h = SKIN_S.ray((0, -0.5, z), FWD)
    if h:
        img = pil(MAT_IMG[h["mat"]])
        x, y = px(img, h["uv"])
        lum = sum(img.getpixel((int(min(x, img.size[0] - 1)), int(min(y, img.size[1] - 1))))[:3])
        if best is None or lum < best[0]:
            best = (lum, z)
if best:
    MZ = best[1]
print("TENTARI mouth seam z", MZ)

# makeup: smoky purple-black eyeshadow, winged liner, lower smudge, contour under cheekbones, dark plum lipstick
soft = Soft()
for side, c in EYES.items():                       # smoky lid shadow hugging the lash line
    sx = 1 if side == "L" else -1
    for i in range(-18, 19):
        for j in range(0, 6):
            x = c.x + i * 0.0019
            lid = c.z + 0.0105 + 0.0035 * (1 - (i / 18) ** 2) + sx * i * 0.00012
            a = 200 * (1 - j / 6) * (1 - 0.6 * (abs(i) / 18) ** 4)
            soft.dot(SKIN_S.ray((x, -0.5, lid + j * 0.0011), FWD), (52, 16, 72), 4.0, a)
soft.apply(3.2)
soft = Soft()
for i in range(-22, 23):                           # lipstick, lip-shaped around the seam
    x = i * 0.001
    hh = 0.0047 * max(0.0, 1 - (x / 0.0225) ** 2) ** 0.6
    for zz in np.linspace(MZ - hh * 1.05, MZ + hh * 0.9, 9):
        soft.dot(SKIN_S.ray((x, -0.5, float(zz)), FWD), (72, 14, 58), 2.4, 235)
soft.apply(1.6)
for side, c in EYES.items():                       # crisp winged liner on top
    sx = 1 if side == "L" else -1
    stroke(SKIN_S, [(c.x + sx * 0.024, 0, c.z + 0.007), (c.x + sx * 0.036, 0, c.z + 0.0125)], FWD, (6, 4, 8), 2.2)
    stroke(SKIN_S, [(c.x + sx * 0.024, 0, c.z + 0.004), (c.x + sx * 0.036, 0, c.z + 0.0125)], FWD, (6, 4, 8), 1.4)

# stitched-shut mouth with depth: puckered holes, a drop shadow under each thread, the thread, and a highlight.
STITCH_SURFS = [SKIN_S, Surface(FACE, {"FaceMouth_00_FACE"})]
stitches = []
for i in range(7):
    x = -0.018 + i * 0.006
    h = 0.0072 - abs(x) * 0.1
    stitches.append(((x - 0.0024, MZ + h), (x + 0.0024, MZ - h)))
    stitches.append(((x + 0.0024, MZ + h), (x - 0.0024, MZ - h)))
soft = Soft()
for (a, b) in stitches:
    for (x, z) in (a, b):
        soft.dot(SKIN_S.ray((x, -0.5, z), FWD), (150, 60, 90), 2.6, 160)       # irritated skin around holes
soft.apply(1.2)
for surf in STITCH_SURFS:
    stroke(surf, [(-0.022, 0, MZ - 0.0004), (0.022, 0, MZ - 0.0004)], FWD, (8, 4, 8), 2.2, samples=90)
    stroke(surf, [(-0.022, 0, MZ), (0.022, 0, MZ)], FWD, THREAD, 1.6, samples=90)
    for (a, b) in stitches:
        stroke(surf, [(a[0], 0, a[1] - 0.0005), (b[0], 0, b[1] - 0.0005)], FWD, (6, 3, 6), 2.6, samples=36)
        stroke(surf, [(a[0], 0, a[1]), (b[0], 0, b[1])], FWD, (38, 26, 44), 2.0, samples=36)
        stroke(surf, [(a[0], 0, a[1] + 0.00025), (b[0], 0, b[1] + 0.00025)], FWD, (120, 100, 132), 0.6, samples=36)
    for (a, b) in stitches:
        for (x, z) in (a, b):
            dot(surf.ray((x, -0.5, z), FWD), (40, 8, 20), 1.5)

# face tattoo: small inverted-teardrop cross with two stars under the right eye
INK = (30, 24, 38)
c = EYES.get("R", Vector((-0.04, 0, 1.444)))
fx, fz = c.x + 0.002, c.z - 0.024
stroke(SKIN_S, [(fx, 0, fz + 0.006), (fx, 0, fz - 0.006)], FWD, INK, 1.5)
stroke(SKIN_S, [(fx - 0.0028, 0, fz + 0.0025), (fx + 0.0028, 0, fz + 0.0025)], FWD, INK, 1.5)
for (ox, oz, r) in ((-0.007, -0.002, 1.8), (-0.004, -0.008, 1.2)):
    dot(SKIN_S.ray((fx + ox, -0.5, fz + oz), FWD), PURPLE, r)


# ------------------------------------------------------------------ 4. nails (alternating black / purple)
def paint_ellipse(surf, center, normal, axis, length, width, color, n=14):
    normal, axis = Vector(normal).normalized(), Vector(axis).normalized()
    lat = normal.cross(axis).normalized()
    c = Vector(center)
    for i in range(-n, n + 1):
        for j in range(-n, n + 1):
            a, b = i / n, j / n
            if a * a + b * b > 1:
                continue
            p = c + axis * (a * length / 2) + lat * (b * width / 2)
            hit = surf.ray(p + normal * 0.03, -normal, 0.06)
            shade = color if not (a < -0.2 and -0.5 < b < 0.0) else tuple(min(255, v + 70) for v in color)
            dot(hit, shade, 1.3)


NAIL = [BLACK, PURPLE]
bones = ARM.data.bones
for side in ("L", "R"):
    for k, f in enumerate(("Thumb", "Index", "Middle", "Ring", "Little")):
        b = bones.get(f"J_Bip_{side}_{f}3")
        if not b:
            continue
        head, tail = ARM.matrix_world @ b.head_local, ARM.matrix_world @ b.tail_local
        axis = (tail - head).normalized()
        tip = tail - axis * 0.0045
        size = 0.0052 if f != "Little" else 0.0038
        paint_ellipse(BODY_S, tip, (0, 0, 1), axis, size * 1.15, size * 0.85, NAIL[k % 2])
for side, sx in ():                                   # painted toenails replaced by modeled toes + nail plates (10c)
    toe = ARM.matrix_world @ bones[f"J_Bip_{side}_ToeBase"].tail_local
    for k, (ox, oy, sz) in enumerate(((-0.020, 0.000, 0.0085), (-0.009, 0.004, 0.0055), (0.000, 0.007, 0.005),
                                     (0.008, 0.011, 0.0045), (0.016, 0.016, 0.004))):
        c = Vector((toe.x + sx * ox * 1.1, -0.127 + oy, 0.04))
        h = BODY_S.ray(c + Vector((0, 0, 0.08)), (0, 0, -1), 0.2)
        if h:
            paint_ellipse(BODY_S, h["loc"], (0, 0, 1), (0, -1, 0), sz * 1.5, sz * 1.3, NAIL[k % 2])


# ------------------------------------------------------------------ 5. tattoo sleeves (cylindrical projection, hi-res)
def tattoo_design(kind, w=900, h=420):
    im = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    d = ImageDraw.Draw(im)
    ink, ink2 = INK + (255,), (60, 50, 70, 255)
    if kind == "vines":                                  # thorny vines, roses, spider web band
        for ph in (0.0, math.pi):
            pts = [(x, h * 0.55 + math.sin(x / w * 6 * math.pi + ph) * h * 0.3) for x in range(0, w, 2)]
            d.line(pts, fill=ink, width=6)
            for x, y in pts[::14]:
                d.polygon([(x, y - 3), (x + 12, y - 18), (x + 5, y)], fill=ink)
        for (cx, cy) in ((w * 0.18, h * 0.5), (w * 0.52, h * 0.62), (w * 0.84, h * 0.45)):
            for k, (r, c) in enumerate(((34, INK), (27, PURPLE), (19, INK), (13, PURPLE_HI), (6, INK))):
                d.ellipse([cx - r, cy - r, cx + r, cy + r], fill=c + (255,))
            for k in range(5):                           # petals
                a = k * 2 * math.pi / 5
                d.arc([cx - 30 + 8 * math.cos(a), cy - 30 + 8 * math.sin(a), cx + 30 + 8 * math.cos(a),
                       cy + 30 + 8 * math.sin(a)], math.degrees(a), math.degrees(a) + 120, fill=ink, width=3)
        for k in range(9):                               # web band along the top
            x = k * w / 8
            d.line([(x, 0), (x + w / 16, h * 0.16)], fill=ink2, width=2)
        for j in range(1, 4):
            d.line([(x, h * 0.05 * j) for x in range(0, w, 6)], fill=ink2, width=2)
    else:                                                # bats, moons, stars, ornamental bands
        d.rectangle([0, 0, w, 10], fill=ink)
        d.rectangle([0, h - 10, w, h], fill=ink)
        for x in range(0, w, 24):
            d.polygon([(x, 10), (x + 12, 26), (x + 24, 10)], fill=ink)
            d.polygon([(x, h - 10), (x + 12, h - 26), (x + 24, h - 10)], fill=ink)
        for k in range(6):
            cx, cy = w * (0.08 + 0.17 * k), h * (0.38 + 0.25 * (k % 2))
            s = 1.3
            d.polygon([(cx - 26 * s, cy - 7 * s), (cx - 12 * s, cy - 2 * s), (cx - 5 * s, cy - 12 * s), (cx, cy - 5 * s),
                       (cx + 5 * s, cy - 12 * s), (cx + 12 * s, cy - 2 * s), (cx + 26 * s, cy - 7 * s),
                       (cx + 17 * s, cy + 7 * s), (cx + 8 * s, cy + 3 * s), (cx, cy + 8 * s), (cx - 8 * s, cy + 3 * s),
                       (cx - 17 * s, cy + 7 * s)], fill=ink)
        for (mx, my) in ((w * 0.3, h * 0.2), (w * 0.75, h * 0.72)):
            d.ellipse([mx, my, mx + 60, my + 60], fill=PURPLE + (255,))
            d.ellipse([mx + 18, my - 6, mx + 78, my + 54], fill=(0, 0, 0, 0))
        for k in range(16):
            x, y = rng.uniform(30, w - 30), rng.uniform(40, h - 40)
            d.regular_polygon((x, y, rng.uniform(5, 9)), 4, rotation=45, fill=PURPLE_HI + (255,))
    return im


def tattoo_cyl(surf, a, b, design, start_deg, span_deg, t0=0.0, t1=1.0, radius=0.12, step=1):
    a, b = Vector(a), Vector(b)
    axis = (b - a).normalized()
    up = Vector((0, 0, 1))
    up = (up - axis * up.dot(axis)).normalized()
    side = axis.cross(up).normalized()
    W, H = design.size
    for j in range(0, H, step):
        for i in range(0, W, step):
            c = design.getpixel((i, j))
            if c[3] < 128:
                continue
            ang = math.radians(start_deg + span_deg * i / W)
            p = a.lerp(b, t0 + (t1 - t0) * j / H)
            o = p + (up * math.cos(ang) + side * math.sin(ang)) * radius
            dot(surf.ray(o, p - o, radius * 1.5), c[:3], 0.9)


upscale("Body_00", 2)
for side, kind in (("L", "vines"), ("R", "bats")):
    sh = ARM.matrix_world @ bones[f"J_Bip_{side}_UpperArm"].head_local
    el = ARM.matrix_world @ bones[f"J_Bip_{side}_LowerArm"].head_local
    wr = ARM.matrix_world @ bones[f"J_Bip_{side}_Hand"].head_local
    tattoo_cyl(BODY_S, sh, el, tattoo_design(kind), -180, 360, 0.45, 1.0)       # below the sleeve to the elbow
    tattoo_cyl(BODY_S, el, wr, tattoo_design(kind), -180, 360, 0.0, 0.62)       # forearm (wrist is under the warmer)


# ------------------------------------------------------------------ 6. accessory material (atlas)
def make_atlas():
    S = 256
    im = Image.new("RGBA", (S, S), (0, 0, 0, 255))
    a = np.zeros((S, S, 4), np.uint8)
    a[..., 3] = 255
    yy, xx = np.mgrid[0:S // 2, 0:S // 2]
    g = (xx + yy) / S
    a[:S // 2, :S // 2, :3] = (np.array(SILVER) * (0.65 + 0.35 * np.cos(g * 9)[..., None])).clip(0, 255)  # silver
    a[:S // 2, S // 2:, :3] = (np.array([22, 18, 28]) + 14 * np.sin(g * 30)[..., None]).clip(0, 255)        # leather
    a[S // 2:, :S // 2, :3] = PURPLE                                                                           # purple
    a[S // 2:, S // 2:, :3] = (32, 26, 40)                                                                     # dark
    return Image.fromarray(a, "RGBA")


def clone_material(src, name, image):
    m = bpy.data.materials[src].copy()
    m.name = name
    try:
        ext = m.vrm_addon_extension.mtoon1
        ext.pbr_metallic_roughness.base_color_texture.index.source = image
        mt = ext.extensions.vrmc_materials_mtoon
        mt.shade_multiply_texture.index.source = image
        ext.normal_texture.index.source = None
        ext.double_sided = True
    except Exception as e:
        print("TENTARI material warn", name, e)
    return m


ATLAS = new_image("Tentari_Accessories", make_atlas())
ACC = clone_material("Shoes_01_CLOTH", "Tentari_Accessories", ATLAS)
REGION = {"silver": (0.25, 0.75), "leather": (0.75, 0.75), "purple": (0.25, 0.25), "dark": (0.75, 0.25)}


def new_obj(name, bm, mat, groups, uv_fn):
    """bm -> mesh object parented to the armature; groups: {vertex_index: [(bone, w)]} or a single bone name."""
    me = bpy.data.meshes.new(name)
    uvname = HAIR.data.uv_layers.active.name
    uvl = bm.loops.layers.uv.get(uvname) or bm.loops.layers.uv.new(uvname)
    for f in bm.faces:
        for l in f.loops:
            l[uvl].uv = uv_fn(l.vert, f)
    bm.to_mesh(me)
    bm.free()
    me.materials.append(mat)
    ob = bpy.data.objects.new(name, me)
    bpy.context.scene.collection.objects.link(ob)
    ob.parent = ARM
    bone = groups
    vg = ob.vertex_groups.new(name=bone)
    vg.add(list(range(len(me.vertices))), 1.0, "REPLACE")
    mod = ob.modifiers.new("Armature", "ARMATURE")
    mod.object = ARM
    return ob


def region_uv(name, jitter=0.2):
    cu, cv = REGION[name]
    return lambda v, f: (cu + (rng.random() - 0.5) * jitter, cv + (rng.random() - 0.5) * jitter)


def torus_bm(center, major, minor, axis, segs=18, msegs=6):
    bm = bmesh.new()
    axis = Vector(axis).normalized()
    t1 = axis.orthogonal().normalized()
    t2 = axis.cross(t1)
    rings = []
    for i in range(segs):
        a = 2 * math.pi * i / segs
        dirv = t1 * math.cos(a) + t2 * math.sin(a)
        ring = []
        for j in range(msegs):
            b = 2 * math.pi * j / msegs
            ring.append(bm.verts.new(Vector(center) + dirv * (major + minor * math.cos(b)) + axis * minor * math.sin(b)))
        rings.append(ring)
    for i in range(segs):
        for j in range(msegs):
            r0, r1 = rings[i], rings[(i + 1) % segs]
            bm.faces.new((r0[j], r1[j], r1[(j + 1) % msegs], r0[(j + 1) % msegs]))
    return bm


def sphere_bm(center, r, subdiv=2):
    bm = bmesh.new()
    bmesh.ops.create_icosphere(bm, subdivisions=subdiv, radius=r)
    bmesh.ops.translate(bm, verts=bm.verts, vec=Vector(center))
    return bm


def merge(*bms):
    out = bmesh.new()
    for b in bms:
        me = bpy.data.meshes.new("tmp")
        b.to_mesh(me)
        out.from_mesh(me)
        bpy.data.meshes.remove(me)
        b.free()
    return out


# ------------------------------------------------------------------ 7. piercings (modeled, head-weighted)
pieces = []
for sx, x in ((1, 0.062),):                               # eyebrow ring through the outer brow
    brow = FACE_S.ray((x, -0.5, 1.487), FWD)
    if brow:
        pieces.append(torus_bm(brow["loc"] + Vector((0, -0.0016, 0)), 0.0052, 0.0011, (1, 0, 0), 20, 8))
        pieces.append(sphere_bm(brow["loc"] + Vector((0, -0.0016, 0.0052)), 0.0016))
nose = None
for z in np.linspace(1.42, 1.40, 21):
    h = FACE_S.ray((-0.0055, -0.5, float(z)), FWD)
    if h and (nose is None or h["loc"].y < nose.y):
        nose = h["loc"]
if nose:
    pieces.append(sphere_bm(nose + Vector((0, 0.0004, 0)), 0.0016))
for sx in (1, -1):                                        # ear: helix studs + hoops
    for k, z in enumerate((1.470, 1.458, 1.446, 1.432)):
        h = None
        for y in np.linspace(-0.01, 0.04, 11):
            hh = FACE_S.ray((sx * 0.3, float(y), z), (-sx, 0, 0), 0.4) or BODY_S.ray((sx * 0.3, float(y), z), (-sx, 0, 0), 0.4)
            if hh and (h is None or abs(hh["loc"].x) > abs(h["loc"].x)):
                h = hh
        if not h:
            continue
        if k in (0, 2):
            pieces.append(sphere_bm(h["loc"] + Vector((sx * 0.001, 0, 0)), 0.0019))
        if k in (1, 3):
            pieces.append(torus_bm(h["loc"] + Vector((sx * 0.0012, 0, -0.006 if k == 3 else -0.003)),
                                   0.0072 if k == 3 else 0.0048, 0.0011, (1, 0, 0), 22, 8))
if pieces:
    new_obj("Tentari_Piercings", merge(*pieces), ACC, "J_Bip_C_Head", region_uv("silver"))


# ------------------------------------------------------------------ 8. gothic choker (default outfit)
def choker():
    zc, half, n = 1.351, 0.0065, 40
    neck = ARM.matrix_world @ bones["J_Bip_C_Neck"].head_local
    cen = Vector((0, neck.y, zc))
    bm = bmesh.new()
    rows = []
    for z in (zc - half, zc + half):
        ring = []
        for i in range(n):
            a = 2 * math.pi * i / n
            d = Vector((math.sin(a), -math.cos(a), 0))
            c = Vector((cen.x, cen.y, z))
            h = BODY_S.ray(c + d * 0.15, -d, 0.15)
            r = ((h["loc"] - c).length if h else 0.045) + 0.0022
            ring.append(bm.verts.new(c + d * r))
        rows.append(ring)
    for i in range(n):
        j = (i + 1) % n
        bm.faces.new((rows[0][i], rows[0][j], rows[1][j], rows[1][i]))
    front_y = min(v.co.y for v in rows[0])
    me = bpy.data.meshes.new("tmp")
    bm.to_mesh(me)
    band = bmesh.new()
    band.from_mesh(me)
    bpy.data.meshes.remove(me)
    bm.free()
    ring = torus_bm((0, front_y - 0.0015, zc - half - 0.004), 0.0045, 0.001, (0, 1, 0))
    gem = sphere_bm((0, front_y - 0.002, zc - half - 0.0115), 0.0032)
    ob = new_obj("Tentari_Choker", merge(band, ring, gem), ACC, "J_Bip_C_Neck",
                 lambda v, f: (REGION["leather"] if abs(v.co.z - zc) <= half + 1e-4 and v.co.y > front_y - 0.001
                               else REGION["silver"] if v.co.z > zc - half - 0.0085 else REGION["purple"]))
    return ob


choker()


# ------------------------------------------------------------------ 9. hair: black with purple tips, Toga-style buns
CUT_Z = 1.27                                  # long back hair cut to a messy shoulder-length


def hair_texture(W=1024, H=2048):
    """Rows = tip-ness t (0 root .. 1 tip); columns = strands. Black roots -> strong purple tips, with dark gaps
    between strand clumps, fine hair lines, an anime highlight band and bright violet ends."""
    r_ = np.random.default_rng(7)
    cols = np.convolve(r_.random(W + 8), np.ones(9) / 9, "valid")[:W]
    fine = r_.random(W)
    clump = 0.55 + 0.45 * np.abs(np.sin(np.arange(W) / W * math.pi * 22 + np.cumsum(r_.normal(0, 0.05, W))))
    t = np.linspace(0, 1, H)[:, None]
    strand = (clump * (0.8 + 0.2 * fine))[None, :, None]
    base = (np.array([10, 8, 14]) + cols[None, :, None] * 26) * strand
    ring = np.exp(-((t - 0.17) / 0.025) ** 2)[..., None] * 46 * strand
    mix = np.clip((t - 0.74) / 0.22, 0, 1)[..., None] ** 1.4         # mostly black: purple only on the last ~quarter
    purple = (np.array([118, 34, 184]) * (0.7 + 0.45 * cols[None, :, None]) * strand
              + np.clip((t - 0.82) / 0.18, 0, 1)[..., None] * np.array([70, 40, 70]))
    rgb = np.clip(base * (1 - mix) + purple * mix + ring, 0, 255).astype(np.uint8)
    return Image.fromarray(np.concatenate([rgb, np.full((H, W, 1), 255, np.uint8)], -1), "RGBA")


def hair_rework():
    me = HAIR.data
    bm = bmesh.new()
    bm.from_mesh(me)
    mw = HAIR.matrix_world
    bmesh.ops.delete(bm, geom=[v for v in bm.verts if (mw @ v.co).z < CUT_Z], context="VERTS")
    uvl = bm.loops.layers.uv.active
    seen = set()
    for f0 in bm.faces:
        if f0.index in seen:
            continue
        isl, stack = [], [f0]
        seen.add(f0.index)
        while stack:
            f = stack.pop()
            isl.append(f)
            for e in f.edges:
                for g in e.link_faces:
                    if g.index not in seen:
                        seen.add(g.index)
                        stack.append(g)
        zs = [(mw @ l.vert.co).z for f in isl for l in f.loops]
        zmax, zmin = max(zs), min(zs)
        for f in isl:
            for l in f.loops:
                t = (zmax - (mw @ l.vert.co).z) / max(zmax - zmin, 1e-4)
                l[uvl].uv = (l[uvl].uv.x % 1.0, 1.0 - min(0.999, max(0.001, t)))
    bm.to_mesh(me)
    bm.free()
    w, h = bpy.data.images["Hair_00"].size
    IMGS["Hair_00"] = hair_texture(w * 2, h * 2)
    ORIG_W["Hair_00"] = w
    IMGS["Hair_00_nml"] = Image.new("RGBA", tuple(bpy.data.images["Hair_00_nml"].size), (128, 128, 255, 255))
    IMGS["Hair_00_spe"] = Image.new("RGBA", tuple(bpy.data.images["Hair_00_spe"].size), (40, 40, 40, 255))


def strand_bm(points, r0, sides=5, flat=1.6):
    """Tapered tube along points; vertex attribute t stored in .co order (root..tip) for UVs."""
    bm = bmesh.new()
    rings = []
    n = len(points)
    for i, p in enumerate(points):
        p = Vector(p)
        d = (Vector(points[min(i + 1, n - 1)]) - Vector(points[max(i - 1, 0)])).normalized()
        t1 = d.orthogonal().normalized()
        t2 = d.cross(t1)
        r = r0 * (1 - i / (n - 1)) ** 0.8 + 0.0004
        rings.append([bm.verts.new(p + (t1 * math.cos(2 * math.pi * k / sides) * flat +
                                        t2 * math.sin(2 * math.pi * k / sides)) * r) for k in range(sides)])
    for i in range(n - 1):
        for k in range(sides):
            a, b = rings[i], rings[i + 1]
            bm.faces.new((a[k], a[(k + 1) % sides], b[(k + 1) % sides], b[k]))
    return bm


def bun_bm(center, radius):
    bm = sphere_bm(center, radius, 3)
    c = Vector(center)
    for v in bm.verts:                                       # lumpy, messy bun surface
        d = v.co - c
        n = math.sin(d.x * 160 + 1.3) * math.cos(d.y * 140) * math.sin(d.z * 170 + 0.7)
        v.co = c + d * (1 + 0.2 * n + rng.uniform(-0.05, 0.05))
    return bm


HAIR_T = {}


def add_hair_extras():
    bms, tmap = [], []
    head = ARM.matrix_world @ bones["J_Bip_C_Head"].head_local
    for sx in (1, -1):
        c = Vector((sx * 0.072, head.y + 0.03, 1.578))
        bms.append(bun_bm(c, 0.048))
        tmap.append(("bun", c, 0.048))
        for k in range(30):                                   # spiky loose ends sticking out of each bun
            th, ph = rng.uniform(0, 2 * math.pi), rng.uniform(-0.6, 1.1)
            d = Vector((math.cos(th) * math.cos(ph), math.sin(th) * math.cos(ph), math.sin(ph)))
            if d.x * sx < -0.3:
                d.x = -d.x
            L = rng.uniform(0.035, 0.085)
            base = c + d * 0.04
            pts = [base + d * (L * i / 6) + Vector((0, 0, -0.25 * L * (i / 6) ** 2)) for i in range(7)]
            bms.append(strand_bm(pts, 0.009))
            tmap.append(("strand", None, None))
    # UVs: strands root->tip along their rings (vertex creation order), buns mostly black with purple outer flecks
    out = bmesh.new()
    uvname = HAIR.data.uv_layers.active.name
    for b, (kind, c, r) in zip(bms, tmap):
        nv = len(b.verts)
        uvl = b.loops.layers.uv.new(uvname)
        b.verts.index_update()
        for f in b.faces:
            for l in f.loops:
                if kind == "bun":
                    t = 0.18 + 0.75 * max(0.0, ((l.vert.co - c).length / r) - 1.05) * 6
                else:
                    t = l.vert.index / max(nv - 1, 1)
                l[uvl].uv = (rng.random(), 1.0 - min(0.999, max(0.001, t)))
        me = bpy.data.meshes.new("tmp")
        b.to_mesh(me)
        out.from_mesh(me)
        bpy.data.meshes.remove(me)
        b.free()
    me = bpy.data.meshes.new("Tentari_HairExtra")
    out.to_mesh(me)
    out.free()
    me.materials.append(bpy.data.materials["Hair_00_HAIR"])
    ob = bpy.data.objects.new("Tentari_HairExtra", me)
    bpy.context.scene.collection.objects.link(ob)
    ob.parent = ARM
    ob.vertex_groups.new(name="J_Bip_C_Head").add(list(range(len(me.vertices))), 1.0, "REPLACE")
    ob.modifiers.new("Armature", "ARMATURE").object = ARM
    bpy.ops.object.select_all(action="DESELECT")
    ob.select_set(True)
    HAIR.select_set(True)
    bpy.context.view_layer.objects.active = HAIR
    bpy.ops.object.join()


hair_rework()
add_hair_extras()


# ------------------------------------------------------------------ 10. outfit: corset, straps, skirt, arm warmers, boots
def dup_faces(src, name, keep, push, mat=None, uv_fn=None):
    """Copy of `src` keeping faces where keep(face_world_verts, material_name) is True, inflated `push` m along
    normals. Vertex groups (skin weights) are preserved so it deforms with the body."""
    ob = src.copy()
    ob.data = src.data.copy()
    ob.name = ob.data.name = name
    bpy.context.scene.collection.objects.link(ob)
    if ob.data.shape_keys:
        ob.shape_key_clear()
    bm = bmesh.new()
    bm.from_mesh(ob.data)
    mw = ob.matrix_world
    names = [m.name for m in ob.data.materials]
    kill = [f for f in bm.faces if not keep([mw @ v.co for v in f.verts], names[f.material_index])]
    bmesh.ops.delete(bm, geom=kill, context="FACES")
    bmesh.ops.delete(bm, geom=[v for v in bm.verts if not v.link_faces], context="VERTS")
    bm.normal_update()
    for v in bm.verts:
        v.co += v.normal * push
    if uv_fn:
        uvl = bm.loops.layers.uv.active
        for f in bm.faces:
            uvs = [uv_fn(mw @ l.vert.co, f) for l in f.loops]
            if max(u for u, _ in uvs) - min(u for u, _ in uvs) > 0.5:      # face straddles the wrap seam (back):
                uvs = [(u + 1.0 if u < 0.5 else u, v) for u, v in uvs]     # unwrap it instead of squashing the atlas
            for l, uv in zip(f.loops, uvs):
                l[uvl].uv = uv
    bm.to_mesh(ob.data)
    bm.free()
    if mat:
        ob.data.materials.clear()
        ob.data.materials.append(mat)
    return ob


def join(objs, name):
    objs = [o for o in objs if o]
    bpy.ops.object.select_all(action="DESELECT")
    for o in objs:
        o.select_set(True)
    bpy.context.view_layer.objects.active = objs[0]
    if len(objs) > 1:
        bpy.ops.object.join()
    ob = bpy.context.view_layer.objects.active
    ob.name = ob.data.name = name
    return ob


def weighted_obj(name, bm, mat, weight_fn, uv_fn):
    """Like new_obj but with per-vertex weights: weight_fn(world_co) -> {bone: w}."""
    ob = new_obj(name, bm, mat, "J_Bip_C_Hips", uv_fn)
    ob.vertex_groups.clear()
    groups = {}
    for v in ob.data.vertices:
        for bone, w in weight_fn(ob.matrix_world @ v.co).items():
            if w <= 0:
                continue
            if bone not in groups:
                groups[bone] = ob.vertex_groups.new(name=bone)
            groups[bone].add([v.index], w, "REPLACE")
    return ob


def fabric_texture(kind, W=512, H=512):
    """Procedural fabric atlases. corset: u = around the torso (front = 0.5), v = height.
    skirt: left half black tier, right half purple under-tier; v = top..hem; lace scallops at the hem.
    warmer: stripes + lace edge."""
    a = np.zeros((H, W, 4), np.uint8)
    a[..., 3] = 255
    yy, xx = np.mgrid[0:H, 0:W]
    u, v = xx / W, 1 - yy / H                                        # blender uv convention (v up)
    noise = (np.sin(xx * 0.9) * np.sin(yy * 0.7) * 6).astype(np.float32)
    if kind == "corset":
        base = np.array([20, 16, 26], np.float32) + noise[..., None]
        a[..., :3] = base
        for k in range(12):                                          # boning channels
            bx = (k + 0.5) / 12
            m = np.abs(u - bx) < 0.006
            a[m, :3] = (70, 30, 100)
        front = np.abs(u - 0.5) < 0.045                              # lacing panel
        a[front, :3] = (12, 10, 16)
        for k in range(9):                                           # criss-cross lacing + eyelets
            v0, v1 = 0.06 + k * 0.1, 0.16 + k * 0.1
            for t in np.linspace(0, 1, 120):
                for (ua, ub) in ((0.465, 0.535), (0.535, 0.465)):
                    uu, vv = ua + (ub - ua) * t, v0 + (v1 - v0) * t
                    cx, cy = int(uu * W), int((1 - vv) * H)
                    a[max(0, cy - 2):cy + 2, max(0, cx - 2):cx + 2, :3] = PURPLE_HI
            for ue in (0.465, 0.535):
                cx, cy = int(ue * W), int((1 - v0) * H)
                a[max(0, cy - 4):cy + 4, max(0, cx - 4):cx + 4, :3] = SILVER
        edge = (v < 0.04) | (v > 0.96)
        a[edge, :3] = PURPLE
    elif kind == "skirt":
        left = u < 0.5
        a[..., :3] = np.where(left[..., None], np.array([18, 14, 24]) + noise[..., None] * 0.6,
                              np.array(PURPLE) * 0.85 + noise[..., None])
        uu = (u % 0.5) / 0.5
        scallop = 0.06 + 0.03 * np.abs(np.sin(uu * 24 * np.pi))       # lace scallop edge at the hem (v small)
        lace = (v < scallop) & (v > scallop - 0.05)
        holes = lace & ((np.sin(xx * 0.8) * np.sin(yy * 0.8)) > 0.3)
        a[lace & left, :3] = PURPLE
        a[lace & ~left, :3] = (20, 14, 26)
        a[holes, :3] = (8, 6, 10)
        a[(v < scallop - 0.05), 3] = 255
        pleat = (np.abs(np.sin(uu * 16 * np.pi)) < 0.06)[..., None]   # pleat shadows
        a[..., :3] = np.where(pleat, a[..., :3] * 0.6, a[..., :3]).astype(np.uint8)
        a[(v > 0.94) & left, :3] = PURPLE                              # waistband piping
    elif kind == "warmer":
        a[..., :3] = (16, 13, 20)
        for k in range(6):
            a[(np.abs(v - (0.2 + k * 0.12)) < 0.018), :3] = PURPLE
        sc = 0.9 + 0.05 * np.abs(np.sin(u * 10 * np.pi))
        a[(v > sc), :3] = PURPLE_HI
    return Image.fromarray(a, "RGBA")


CORSET_Z = (0.995, 1.19)
corset_mat = clone_material("Tops_01_CLOTH", "Tentari_Corset", new_image("Tentari_Corset", fabric_texture("corset")))
cen = Vector((0, 0.0, 1.1))
corset = dup_faces(BODY, "Tentari_Corset",
                   lambda vs, m: m == "Tops_01_CLOTH" and all(CORSET_Z[0] < v.z < CORSET_Z[1] and abs(v.x) < 0.2 for v in vs),
                   0.0065, corset_mat,
                   lambda p, f: (math.atan2(p.x - cen.x, -(p.y - cen.y)) / (2 * math.pi) + 0.5,
                                 (p.z - CORSET_Z[0]) / (CORSET_Z[1] - CORSET_Z[0])))


def strip_bm(path, width, normal_fn, thick=0.0):
    bm = bmesh.new()
    rows = []
    for i, p in enumerate(path):
        p = Vector(p)
        d = (Vector(path[min(i + 1, len(path) - 1)]) - Vector(path[max(i - 1, 0)])).normalized()
        n = normal_fn(p)
        s = d.cross(n).normalized()
        rows.append((bm.verts.new(p - s * width / 2 + n * thick), bm.verts.new(p + s * width / 2 + n * thick)))
    for (a, b), (c, d) in zip(rows, rows[1:]):
        bm.faces.new((a, b, d, c))
    return bm


def surface_path(surf, pts, center, offset, start=0.4):
    out = []
    for p in pts:
        p = Vector(p)
        d = (p - center)
        d.normalize()
        h = surf.ray(center + d * start, -d, start * 1.5)
        if h:
            out.append(h["loc"] + d * offset)
    return out


# shoulder straps (front corset edge -> over the shoulder -> back), each with a silver buckle
straps, buckles = [], []
for sx in (1, -1):
    c = Vector((sx * 0.075, 0.0, 1.20))
    pts = [Vector((sx * 0.075, -math.cos(t) * 0.3, 1.20 + math.sin(t) * 0.3)) for t in np.linspace(0.05, math.pi - 0.05, 26)]
    path = surface_path(TOPS_S, pts, c, 0.0075)
    if len(path) > 4:
        straps.append(strip_bm(path, 0.02, lambda p, c=c: (p - c).normalized()))
        b = path[4]
        buckles.append(torus_bm(b + (b - c).normalized() * 0.002, 0.009, 0.0016, (b - c).normalized(), 4, 4))
# two buckled belts across the corset front
for z in (1.045, 1.135):
    c = Vector((0, 0.0, z))
    pts = [Vector((math.sin(t) * 0.3, -math.cos(t) * 0.3, z)) for t in np.linspace(-1.2, 1.2, 30)]
    path = surface_path(TOPS_S, pts, c, 0.0105)
    if len(path) > 4:
        straps.append(strip_bm(path, 0.016, lambda p, c=c: (p - c).normalized()))
        b = path[len(path) // 2 + 4]
        buckles.append(torus_bm(b + (b - c).normalized() * 0.002, 0.0095, 0.0017, (b - c).normalized(), 4, 4))
strap_ob = new_obj("Tentari_Straps", merge(*straps), ACC, "J_Bip_C_Chest", region_uv("leather", 0.1)) if straps else None
buckle_ob = new_obj("Tentari_Buckles", merge(*buckles), ACC, "J_Bip_C_Chest", region_uv("silver")) if buckles else None
corset = join([corset, strap_ob, buckle_ob], "Tentari_Corset")

# lace on the blouse: beaded purple lace along hem / sleeve ends (texture), blouse body gets a damask pattern
tops = pil("Tops_01")
ta = np.asarray(tops).astype(np.float32)
yy, xx = np.mgrid[0:tops.size[1], 0:tops.size[0]]
damask = ((np.sin(xx * 0.35) * np.sin(yy * 0.35) + 0.6 * np.sin((xx + yy) * 0.18)) > 1.25)[..., None]
ta[..., :3] = np.where(damask, ta[..., :3] + np.array([10, 4, 16]), ta[..., :3])
IMGS["Tops_01"] = Image.fromarray(ta.clip(0, 255).astype(np.uint8), "RGBA")


# layered skirt (two tiers, ruffled lace hem), weighted hips -> thighs
def skirt_bm(z_top, z_bot, flare, ruffle, tier, n=64, rows=14):
    bm = bmesh.new()
    rings = []
    hips = ARM.matrix_world @ bones["J_Bip_C_Hips"].head_local
    c0 = Vector((0, hips.y, z_top))
    waist = []
    for i in range(n):
        a = 2 * math.pi * i / n
        d = Vector((math.sin(a), -math.cos(a), 0))
        h = SKIRT_S.ray(c0 + d * 0.4, -d, 0.5) if not waist_cache else None
        waist.append(waist_cache[i] if waist_cache else ((h["loc"] - c0).length if h else 0.13))
    if not waist_cache:
        waist_cache.extend(waist)
    for r in range(rows + 1):
        t = r / rows
        z = z_top + (z_bot - z_top) * t
        ring = []
        for i in range(n):
            a = 2 * math.pi * i / n
            d = Vector((math.sin(a), -math.cos(a), 0))
            rad = waist[i] + 0.012 + flare * t ** 0.85
            rad *= 1 + ruffle * t ** 3 * math.sin(a * 18 + tier)
            ring.append(bm.verts.new(Vector((0, hips.y, z)) + d * rad))
        rings.append(ring)
    for r in range(rows):
        for i in range(n):
            j = (i + 1) % n
            bm.faces.new((rings[r][i], rings[r][j], rings[r + 1][j], rings[r + 1][i]))
    return bm


waist_cache = []
SKIRT_S = Surface(BODY, {"Bottoms_01_CLOTH", "Body_00_SKIN", "Tops_01_CLOTH"})
skirt_mat = clone_material("Bottoms_01_CLOTH", "Tentari_Skirt", new_image("Tentari_Skirt", fabric_texture("skirt")))


def skirt_weights(p):
    t = max(0.0, min(1.0, (1.0 - p.z) / 0.34))
    leg = 0.55 * t * min(1.0, abs(p.x) / 0.06)
    side = "L" if p.x > 0 else "R"
    return {"J_Bip_C_Hips": 1 - leg, f"J_Bip_{side}_UpperLeg": leg}


def skirt_uv(z_top, z_bot, half):
    def fn(v, f):
        p = v.co
        ang = math.atan2(p.x, -p.y) / (2 * math.pi) + 0.5
        return (half * 0.5 + ang * 0.5 * 0.999, 1 - min(0.999, max(0.001, (z_top - p.z) / (z_top - z_bot))))
    return fn


under = weighted_obj("Skirt_Under", skirt_bm(1.0, 0.615, 0.13, 0.05, 1.0), skirt_mat, skirt_weights, skirt_uv(1.0, 0.615, 1))
over = weighted_obj("Skirt_Over", skirt_bm(1.005, 0.655, 0.125, 0.04, 0.0), skirt_mat, skirt_weights, skirt_uv(1.005, 0.655, 0))
skirt = join([over, under], "Bottom_Skirt")

# arm warmers: lower forearm to the back of the hand, lace edge at the top
warm_mat = clone_material("Bottoms_01_CLOTH", "Tentari_Warmers", new_image("Tentari_Warmers", fabric_texture("warmer")))
warmers = []
for side in ("L", "R"):
    el = ARM.matrix_world @ bones[f"J_Bip_{side}_LowerArm"].head_local
    wr = ARM.matrix_world @ bones[f"J_Bip_{side}_Hand"].head_local
    ax = wr - el
    L2 = ax.length_squared
    knuckle = 0.055

    def keep(vs, m, el=el, ax=ax, L2=L2):
        if m != "Body_00_SKIN":
            return False
        ts = [(v - el).dot(ax) / L2 for v in vs]
        return all(0.6 < t < 1.0 + knuckle / ax.length for t in ts) and all(abs(v.z - el.z) < 0.08 for v in vs)

    def uv(p, f, el=el, ax=ax, L2=L2):
        t = (p - el).dot(ax) / L2
        return (0.5 + 0.5 * math.atan2(p.y - el.y, p.z - el.z) / math.pi, 1 - min(0.999, max(0.001, (t - 0.6) / 0.6)))
    warmers.append(dup_faces(BODY, f"Warmer_{side}", keep, 0.003, warm_mat, uv))
join(warmers, "Tentari_ArmWarmers")

# socks variant (thigh-high, purple bands)
def socks_texture():
    H = 512
    a = np.zeros((H, 64, 4), np.uint8)
    a[..., :3] = (16, 13, 20)
    a[..., 3] = 255
    for lo, hi in ((0.05, 0.075), (0.11, 0.125), (0.155, 0.165)):
        a[int(lo * H):int(hi * H), :, :3] = PURPLE
    return Image.fromarray(a, "RGBA")


SOCK_TOP = 0.66
SOCKS = clone_material("Bottoms_01_CLOTH", "Tentari_Socks", new_image("Tentari_Socks", socks_texture()))
dup_faces(BODY, "Footwear_Socks",
          lambda vs, m: m == "Body_00_SKIN" and all(v.z < SOCK_TOP and abs(v.x) < 0.2 for v in vs), 0.0022, SOCKS,
          lambda p, f: (0.5, min(0.999, max(0.001, p.z / SOCK_TOP))))


# platform boots: leather upper (inflated foot + shin), chunky platform sole, modeled criss-cross laces with eyelets,
# three buckled straps per boot. The old sneaker faces are removed from the body.
def hull2d(pts):
    pts = sorted(set(pts))
    if len(pts) < 3:
        return pts
    def cross(o, a, b):
        return (a[0] - o[0]) * (b[1] - o[1]) - (a[1] - o[1]) * (b[0] - o[0])
    lo, up = [], []
    for p in pts:
        while len(lo) >= 2 and cross(lo[-2], lo[-1], p) <= 0:
            lo.pop()
        lo.append(p)
    for p in reversed(pts):
        while len(up) >= 2 and cross(up[-2], up[-1], p) <= 0:
            up.pop()
        up.append(p)
    return lo[:-1] + up[:-1]


def tube_bm(a, b, r, sides=6):
    a, b = Vector(a), Vector(b)
    d = (b - a).normalized()
    t1 = d.orthogonal().normalized()
    t2 = d.cross(t1)
    bm = bmesh.new()
    ra = [bm.verts.new(a + (t1 * math.cos(2 * math.pi * k / sides) + t2 * math.sin(2 * math.pi * k / sides)) * r) for k in range(sides)]
    rb = [bm.verts.new(b + (t1 * math.cos(2 * math.pi * k / sides) + t2 * math.sin(2 * math.pi * k / sides)) * r) for k in range(sides)]
    for k in range(sides):
        bm.faces.new((ra[k], ra[(k + 1) % sides], rb[(k + 1) % sides], rb[k]))
    return bm


BOOT_TOP = 0.40
upper = dup_faces(BODY, "Boot_Upper",
                  lambda vs, m: m == "Body_00_SKIN" and all(v.z < BOOT_TOP and abs(v.x) < 0.2 for v in vs), 0.0075, ACC,
                  lambda p, f: REGION["leather"] if p.z < BOOT_TOP - 0.012 else REGION["purple"])
skin_verts = [BODY.matrix_world @ v.co for v in BODY.data.vertices]
boot_parts = [upper]
for side, sx in (("L", 1), ("R", -1)):
    foot = [(round(v.x, 4), round(v.y, 4)) for v in skin_verts if v.z < 0.03 and v.x * sx > 0.02 and abs(v.x) < 0.2]
    hull = hull2d(foot)
    if len(hull) < 3:
        continue
    cx = sum(p[0] for p in hull) / len(hull)
    cy = sum(p[1] for p in hull) / len(hull)
    ring = [(cx + (x - cx) * 1.18 + (0.004 if x > cx else -0.004), cy + (y - cy) * 1.12) for x, y in hull]
    bm = bmesh.new()
    levels = (-0.0, 0.016, 0.022, 0.045)                       # chunky platform with a purple stripe band
    rings = [[bm.verts.new((x, y, z)) for x, y in ring] for z in levels]
    for a_, b_ in zip(rings, rings[1:]):
        for i in range(len(ring)):
            j = (i + 1) % len(ring)
            bm.faces.new((a_[i], a_[j], b_[j], b_[i]))
    bm.faces.new(list(reversed(rings[0])))
    bm.faces.new(rings[-1])
    sole = new_obj(f"Sole_{side}", bm, ACC, f"J_Bip_{side}_Foot",
                   lambda v, f: REGION["purple"] if 0.015 < v.co.z < 0.023 else REGION["dark"])
    boot_parts.append(sole)
    # laces + eyelets on the shin front, buckled straps around the shaft
    leg = ARM.matrix_world @ bones[f"J_Bip_{side}_LowerLeg"].head_local
    up_s = Surface(upper, None)
    eyelets = {}
    for k, z in enumerate(np.linspace(0.085, BOOT_TOP - 0.03, 9)):
        for s2 in (-1, 1):
            h = up_s.ray((leg.x + s2 * 0.013, -0.5, float(z)), FWD)
            if h:
                eyelets[(k, s2)] = h["loc"] + Vector((0, -0.0015, 0))
    laces, rings_ = [], []
    for k in range(8):
        for s2 in (-1, 1):
            a_, b_ = eyelets.get((k, s2)), eyelets.get((k + 1, -s2))
            if a_ and b_:
                laces.append(tube_bm(a_ + Vector((0, -0.0015, 0)), b_ + Vector((0, -0.0015, 0)), 0.0015))
    for p in eyelets.values():
        rings_.append(torus_bm(p, 0.0026, 0.0008, (0, 1, 0), 10, 5))
    lower = f"J_Bip_{side}_LowerLeg"
    if laces:
        boot_parts.append(new_obj(f"Laces_{side}", merge(*laces), ACC, lower, region_uv("purple", 0.05)))
    for z in (0.17, 0.25, 0.33):
        c = Vector((leg.x, leg.y, z))
        pts = [Vector((leg.x + math.sin(t) * 0.3, leg.y - math.cos(t) * 0.3, z)) for t in np.linspace(0, 2 * math.pi, 33)]
        path = surface_path(up_s, pts, c, 0.003, start=0.058)   # start inside the gap so it never hits the other leg
        if len(path) > 8:
            boot_parts.append(new_obj(f"Strap_{side}_{z}", strip_bm(path, 0.013, lambda p, c=c: (p - c).normalized()),
                                      ACC, lower, region_uv("leather", 0.1)))
            out = Vector((sx, 0, 0))
            hb = up_s.ray(c + out * 0.3, -out, 0.4)
            if hb:
                rings_.append(torus_bm(hb["loc"] + out * 0.005, 0.0085, 0.0018, out, 4, 4))
    if rings_:
        boot_parts.append(new_obj(f"Hardware_{side}", merge(*rings_), ACC, lower, region_uv("silver")))
boots = join(boot_parts, "Footwear_Boots")

# drop the old sneaker faces from the body
bm = bmesh.new()
bm.from_mesh(BODY.data)
si = [m.name for m in BODY.data.materials].index("Shoes_01_CLOTH")
bmesh.ops.delete(bm, geom=[f for f in bm.faces if f.material_index == si], context="FACES")
bmesh.ops.delete(bm, geom=[v for v in bm.verts if not v.link_faces], context="VERTS")
bm.to_mesh(BODY.data)
bm.free()
print("TENTARI outfit", corset.name, skirt.name, boots.name)


# ------------------------------------------------------------------ 10c. detail round 3: face-following lashes, separate
# toes, card hair strands with physics, lace collar + sleeve frills, arm-warmer cuff physics
from mathutils.kdtree import KDTree


def join_follow(ob, target, mats=None, k=6):
    """Join `ob` into `target` (a shape-keyed mesh). Each key moves the new verts by the mean delta of the k nearest
    target verts (optionally only verts of faces using `mats`), so the part follows blinks/visemes."""
    me = target.data
    names = [m.name for m in me.materials]
    allowed = set(range(len(me.vertices)))
    if mats:
        allowed = {v for p in me.polygons if names[p.material_index] in mats for v in p.vertices}
    basis = me.shape_keys.key_blocks[0]
    kd = KDTree(len(allowed))
    for i in allowed:
        kd.insert(basis.data[i].co, i)
    kd.balance()
    n0 = len(me.vertices)
    bpy.ops.object.select_all(action="DESELECT")
    ob.select_set(True)
    target.select_set(True)
    bpy.context.view_layer.objects.active = target
    bpy.ops.object.join()
    keys = target.data.shape_keys.key_blocks
    near = {i: [j for _, j, _ in kd.find_n(keys[0].data[i].co, k)] for i in range(n0, len(target.data.vertices))}
    for kb in keys[1:]:
        for i, js in near.items():
            kb.data[i].co = keys[0].data[i].co + sum((kb.data[j].co - keys[0].data[j].co for j in js), Vector()) / len(js)


def lashes():
    """Upper lash meshes: tapered flat cards along each upper lid, longer and flicked out at the outer corner
    (winged goth lashes) plus a few lower lashes; they ride the lid through blinks."""
    fs = Surface(FACE, {"Face_00_SKIN", "FaceEyeline_00_FACE"})
    parts = []
    for side, c in EYES.items():
        sx = 1 if side == "L" else -1
        for k in range(15):
            a = k / 14                                     # 0 inner .. 1 outer corner
            x = c.x + sx * (-0.016 + 0.034 * a)
            z = c.z + 0.0036 * math.sin(math.pi * (0.15 + 0.75 * a)) - 0.0036
            h = fs.ray((x, -0.5, z), FWD) or fs.nearest((x, c.y - 0.03, z))
            L = 0.0035 + 0.0055 * a ** 1.6
            d = Vector((sx * (0.15 + 1.1 * a), -0.35, 0.8)).normalized()
            p0 = h["loc"] + Vector((0, -0.0006, 0))
            pts = [p0 + d * (L * i / 4) + Vector((sx * 0.0012 * a, 0, -0.0008)) * (i / 4) ** 2 for i in range(5)]
            parts.append(strand_bm(pts, 0.0006, sides=3))
        for k in range(0):                                 # (lower lashes dropped: read as stubble)
            a = 0.45 + 0.5 * k / 5
            x = c.x + sx * (-0.016 + 0.034 * a)
            h = fs.ray((x, -0.5, c.z - 0.0085), FWD) or fs.nearest((x, c.y - 0.03, c.z - 0.0085))
            if h:
                d = Vector((sx * 0.4, -0.5, -0.75)).normalized()
                parts.append(strand_bm([h["loc"] + Vector((0, -0.0005, 0)) + d * 0.0022 * i for i in range(3)], 0.0004, sides=3))
    if parts:
        ob = new_obj("Lashes", merge(*parts), ACC, "J_Bip_C_Head", region_uv("dark", 0.05))
        join_follow(ob, FACE, {"Face_00_SKIN", "FaceEyeline_00_FACE"}, 4)
    print("TENTARI lashes", len(parts))


TOES = {}


def separate_toes():
    """Five modeled toes per foot (rounded capsules with a knuckle bulge), the body's mitten-like toe box pulled back
    under them. Each toe carries its own nail plate (see nail_plates). Toes live in Feet_Toes (barefoot only)."""
    mw = BODY.matrix_world
    bones_ = ARM.data.bones
    surf = Surface(BODY, {"Body_00_SKIN"})
    toes = []
    bm = bmesh.new()
    bm.from_mesh(BODY.data)
    sk = list(bm.verts.layers.shape.values())
    for side, sx in (("L", 1), ("R", -1)):
        tb = bones_.get(f"J_Bip_{side}_ToeBase")
        if not tb:
            continue
        t = ARM.matrix_world @ tb.head_local
        # front of the foot: most forward (min y) skin point near the toe line
        front = min((mw @ v.co).y for v in bm.verts if abs((mw @ v.co).x - t.x) < 0.03 and (mw @ v.co).z < 0.05)
        cut = front + 0.020                                  # pull the toe box back to here
        skin = [mw @ v.co for v in bm.verts if abs((mw @ v.co).x - t.x) < 0.05 and (mw @ v.co).z < 0.06]
        print("TENTARI toe dbg", side, tuple(round(c, 4) for c in t), round(front, 4), len(skin),
              round(min(c.y for c in skin), 4), round(max(c.y for c in skin), 4), round(min(c.z for c in skin), 4), round(max(c.z for c in skin), 4), len(sk))
        for v in bm.verts:
            p = mw @ v.co
            if abs(p.x - t.x) < 0.05 and p.z < 0.06 and p.y < cut:
                dy = cut - p.y
                v.co.y += dy * 0.9
                v.co.z -= dy * 0.15 * max(0.0, (p.z - 0.01) / 0.05)
                for layer in sk:
                    v[layer].y += dy * 0.9
        floor = min(c.z for c in skin if c.y < front + 0.03)   # the bare-foot sole sits above z=0 on this base
        spec = ((0.021, 0.0100, 0.026, 0.0150), (0.0055, 0.0074, 0.022, 0.0105), (-0.0055, 0.0068, 0.020, 0.0098),
                (-0.0155, 0.0063, 0.017, 0.0090), (-0.0240, 0.0058, 0.014, 0.0082))
        for i, (off, r, L, wd) in enumerate(spec):
            x = t.x - sx * off                              # big toe on the medial (inner) side
            y0 = cut + 0.004
            yt = front + 0.002 + i * 0.0032                  # toes get shorter towards the little toe
            cz = floor + r * 0.8
            tb_ = bmesh.new()
            bmesh.ops.create_uvsphere(tb_, u_segments=14, v_segments=10, radius=1.0)
            mid = (y0 + yt) / 2
            half = (y0 - yt) / 2
            for v in tb_.verts:
                c = v.co.copy()
                yy = mid - c.y * half                        # c.y in -1..1 along the toe (+1 = tip side)
                bulge = 1.0 + 0.12 * math.exp(-((c.y + 0.1) / 0.35) ** 2)   # knuckle
                zz = cz + c.z * r * (0.75 if c.z > 0 else 0.55) * bulge
                zz += 0.0018 * max(0.0, c.y) ** 2 * (-1)     # tip dips slightly toward the floor
                v.co = Vector((x + c.x * wd / 2 * bulge, yy, max(floor - 0.001, zz)))
            toes.append((tb_, tb.name, side, i, Vector((x, yt + 0.0035, cz + r * 0.72))))
    bm.to_mesh(BODY.data)
    bm.free()
    near = Surface(BODY, {"Body_00_SKIN"})
    t0 = ARM.matrix_world @ bones_["J_Bip_L_ToeBase"].head_local
    SKIN_UV = near.nearest(Vector((t0.x, t0.y, t0.z + 0.01)))["uv"]   # a clean skin texel on top of the foot
    objs = []
    for tb_, bone, side, i, tip in toes:
        uv = SKIN_UV
        ob = new_obj(f"Toe_{side}{i}", tb_, BODY.data.materials["Body_00_SKIN"], bone, lambda v, f, uv=uv: uv)
        objs.append(ob)
        TOES[(side, i)] = tip
    if objs:
        join(objs, "Feet_Toes")
    print("TENTARI modeled toes", len(objs))


def copy_weights(ob, src=BODY):
    """Skin weights of each vertex = those of the nearest source vertex (world space)."""
    smw = src.matrix_world
    kd = KDTree(len(src.data.vertices))
    for v in src.data.vertices:
        kd.insert(smw @ v.co, v.index)
    kd.balance()
    gname = {g.index: g.name for g in src.vertex_groups}
    ob.vertex_groups.clear()
    groups = {}
    for v in ob.data.vertices:
        _, j, _ = kd.find(ob.matrix_world @ v.co)
        for g in src.data.vertices[j].groups:
            if g.weight < 1e-3:
                continue
            n = gname[g.group]
            if n not in groups:
                groups[n] = ob.vertex_groups.new(name=n)
            groups[n].add([v.index], g.weight, "REPLACE")


def boundary_loops(obj, mat, pred):
    """Open border loops (world-space point lists) of faces using `mat` whose verts satisfy pred."""
    mw = obj.matrix_world
    bm = bmesh.new()
    bm.from_mesh(obj.data)
    mi = [m.name for m in obj.data.materials].index(mat)
    edges = []
    for e in bm.edges:
        fs = [f for f in e.link_faces if f.material_index == mi]
        if len(fs) == 1 and all(pred(mw @ v.co) for v in e.verts):
            edges.append((e.verts[0].index, e.verts[1].index))
    co = {v.index: mw @ v.co for v in bm.verts}
    bm.free()
    adj = {}
    for a, b in edges:
        adj.setdefault(a, []).append(b)
        adj.setdefault(b, []).append(a)
    loops, seen = [], set()
    for s in adj:
        if s in seen:
            continue
        loop, cur, prev = [s], s, None
        seen.add(s)
        while True:
            nxt = [n for n in adj[cur] if n != prev and n not in seen]
            if not nxt:
                break
            prev, cur = cur, nxt[0]
            seen.add(cur)
            loop.append(cur)
        if len(loop) > 6:
            loops.append([co[i] for i in loop])
    return loops


def frill_bm(loop, out_fn, width, waves, closed=True, layers=2):
    """Two-layer ruffled lace frill along a loop: the outer edge waves in and out and is scalloped."""
    bm = bmesh.new()
    pts = loop + ([loop[0]] if closed else [])
    n = len(pts)
    acc = [0.0]
    for a, b in zip(pts, pts[1:]):
        acc.append(acc[-1] + (b - a).length)
    tot = acc[-1] or 1
    rows_all = []
    for layer in range(layers):
        w = width * (1.0 if layer == 0 else 0.62)
        rows = []
        for i, p in enumerate(pts):
            s = acc[i] / tot
            o = out_fn(p)
            ruf = math.sin(s * waves * 2 * math.pi)
            sc = 0.82 + 0.18 * abs(math.sin(s * waves * 4 * math.pi))
            inner = p + o * 0.0015 * (layer + 1)
            outer = p + o * (w * sc) + Vector((0, 0, 0)) + o.cross(Vector((0, 0, 1))).cross(o).normalized() * 0 \
                + (p - p) + Vector((0, 0, 1)).cross(o).normalized().cross(o) * 0
            outer += (o.cross((pts[min(i + 1, n - 1)] - pts[max(i - 1, 0)]).normalized())) * ruf * w * 0.35
            outer += o * 0.002 * layer
            rows.append((bm.verts.new(inner), bm.verts.new(outer)))
        for (a, b), (c, d) in zip(rows, rows[1:]):
            bm.faces.new((a, b, d, c))
        rows_all.append(rows)
    return bm


def ring_on(surf, center, axis, radius_guess, offset, n=48):
    """Closed ring of surface points around `axis` through `center` (rays cast inward), lifted `offset` off it."""
    axis = Vector(axis).normalized()
    u = axis.orthogonal().normalized()
    w = axis.cross(u)
    pts = []
    for k in range(n):
        th = 2 * math.pi * k / n
        o = u * math.cos(th) + w * math.sin(th)
        h = surf.ray(center + o * radius_guess * 3, -o, radius_guess * 3)
        if h:
            pts.append(h["loc"] + o * offset)
    return pts


def lace_collar_and_sleeves():
    """Ruffled two-layer lace collar at the blouse neckline and lace frills at both sleeve ends."""
    tops = Surface(BODY, {"Tops_01_CLOTH"})
    neck = ARM.matrix_world @ ARM.data.bones["J_Bip_C_Neck"].head_local
    parts = []
    c = Vector((0, neck.y, 1.300))
    ring = ring_on(tops, c, (0, 0, 1), 0.06, 0.004)
    if len(ring) > 30:
        def out(p, c=c):
            r = Vector((p.x - c.x, p.y - c.y, 0)).normalized()
            return (r * 0.5 + Vector((0, 0, -0.5))).normalized()
        ob = new_obj("Collar", frill_bm(ring, out, 0.034, 18), ACC, "J_Bip_C_UpperChest", region_uv("purple", 0.08))
        copy_weights(ob)
        parts.append(ob)
    for side, sx in (("L", 1), ("R", -1)):
        ua = ARM.matrix_world @ ARM.data.bones[f"J_Bip_{side}_UpperArm"].head_local
        cs = Vector((sx * 0.255, ua.y, ua.z - 0.005))
        ring = ring_on(tops, cs, (1, 0, 0), 0.05, 0.003)
        if len(ring) > 30:
            def out(p, cs=cs, sx=sx):
                r = p - cs
                r.x = 0
                return (r.normalized() * 0.55 + Vector((sx, 0, 0)) * 0.85).normalized()
            ob = new_obj(f"Sleeve_{side}", frill_bm(ring, out, 0.028, 10), ACC, f"J_Bip_{side}_UpperArm", region_uv("dark", 0.08))
            copy_weights(ob)
            parts.append(ob)
    if parts:
        join(parts, "Tentari_LaceCollarSleeves")
    print("TENTARI lace parts", len(parts))


def add_bones(specs):
    """specs: [(names, points, parent_bone)] -> bone chains created in one edit session."""
    bpy.context.view_layer.objects.active = ARM
    bpy.ops.object.mode_set(mode="EDIT")
    eb = ARM.data.edit_bones
    inv = ARM.matrix_world.inverted()
    for names, pts, parent in specs:
        par = eb[parent]
        for i, nm in enumerate(names):
            b = eb.new(nm)
            b.head, b.tail = inv @ Vector(pts[i]), inv @ Vector(pts[i + 1])
            b.parent, b.use_connect = par, i > 0
            par = b
    bpy.ops.object.mode_set(mode="OBJECT")


def add_spring(name, chain, cg_names, stiff, grav, drag, radius):
    sb = ARM.data.vrm_addon_extension.spring_bone1
    sp = sb.add_spring()
    sp.vrm_name = name
    for b in chain:
        j = sp.add_joint()
        j.node.bone_name = b
        j.stiffness, j.gravity_power, j.drag_force, j.hit_radius = stiff, grav, drag, radius
    for cg in sb.collider_groups:
        if cg.vrm_name in cg_names:
            sp.add_collider_group().collider_group_uuid = cg.uuid


def hair_cards():
    """Layered flat strand cards (face framing, side and back layers) each on its own 3-bone spring chain."""
    head = ARM.matrix_world @ ARM.data.bones["J_Bip_C_Head"].head_local
    specs, cards = [], []
    lay = []
    for sx in (1, -1):
        for (x, y, z, ex, ez, r) in ((0.083, -0.050, 1.525, 0.012, 1.355, 0.0075), (0.070, -0.062, 1.540, 0.008, 1.40, 0.006),
                                     (0.100, 0.020, 1.505, 0.024, 1.31, 0.009), (0.080, 0.080, 1.48, 0.020, 1.27, 0.010),
                                     (0.096, -0.012, 1.515, 0.020, 1.33, 0.009), (0.090, 0.050, 1.50, 0.026, 1.30, 0.010),
                                     (0.060, -0.075, 1.555, 0.010, 1.43, 0.006), (0.105, 0.045, 1.52, 0.030, 1.285, 0.011)):
            lay.append((sx, x, y, z, ex, ez, r))
    for k, x in enumerate(np.linspace(-0.07, 0.07, 6)):          # back under-layer
        lay.append((1 if x >= 0 else -1, abs(x), 0.095, 1.50, 0.006 + 0.004 * k % 3 * 0.001, 1.25 - 0.01 * (k % 2), 0.013))
    for n, (sx, x, y, z, ex, ez, r) in enumerate(lay):
        a = Vector((sx * x, y, z))
        pts = [a + Vector((sx * ex * math.sin(i / 8 * 2.2) + sx * 0.004 * math.sin(i * 1.7 + n),
                           (-0.004 if y < 0.09 else 0.006) * i / 8, (ez - z) * i / 8)) for i in range(9)]
        names = [f"J_Sec_HairCard{n:02d}_{s}" for s in range(3)]
        specs.append((names, [pts[0], pts[3], pts[6], pts[8]], "J_Bip_C_Head"))
        cards.append((strand_bm(pts, r, sides=4, flat=3.2), names))
    add_bones(specs)
    out = bmesh.new()
    uvname = HAIR.data.uv_layers.active.name
    vweights = []
    for b, names in cards:
        nv = len(b.verts)
        uvl = b.loops.layers.uv.new(uvname)
        b.verts.index_update()
        u0 = rng.random()
        for f in b.faces:
            for l in f.loops:
                t = (l.vert.index // 4) / 8
                l[uvl].uv = ((u0 + 0.05 * (l.vert.index % 4)) % 1, 1.0 - min(0.999, max(0.001, t)))
        for v in b.verts:
            s = (v.index // 4) / 8 * 3
            i0 = min(2, int(s))
            f = s - i0
            w = {names[i0]: 1 - f}
            if i0 + 1 < 3:
                w[names[i0 + 1]] = f
            if v.index // 4 == 0:
                w = {"J_Bip_C_Head": 1.0}
            vweights.append(w)
        me = bpy.data.meshes.new("tmp")
        b.to_mesh(me)
        out.from_mesh(me)
        bpy.data.meshes.remove(me)
        b.free()
    me = bpy.data.meshes.new("Tentari_HairCards")
    out.to_mesh(me)
    out.free()
    me.materials.append(bpy.data.materials["Hair_00_HAIR"])
    ob = bpy.data.objects.new("Tentari_HairCards", me)
    bpy.context.scene.collection.objects.link(ob)
    ob.parent = ARM
    groups = {}
    for i, w in enumerate(vweights):
        for bn, wt in w.items():
            if bn not in groups:
                groups[bn] = ob.vertex_groups.new(name=bn)
            groups[bn].add([i], wt, "REPLACE")
    ob.modifiers.new("Armature", "ARMATURE").object = ARM
    for names, _, _ in specs:
        add_spring("HairCard", names, ("Head", "Neck", "UpperChest", "LeftUpperArm", "RightUpperArm"), 0.9, 0.25, 0.4, 0.008)
    print("TENTARI hair cards", len(cards))


def warmer_cuffs():
    """Ruffled lace cuff at the top of each arm warmer on four 2-joint spring chains (they flutter with the arm)."""
    specs, objs = [], []
    for side, sx in (("L", 1), ("R", -1)):
        el = ARM.matrix_world @ ARM.data.bones[f"J_Bip_{side}_LowerArm"].head_local
        wr = ARM.matrix_world @ ARM.data.bones[f"J_Bip_{side}_Hand"].head_local
        ax = (wr - el)
        c = el + ax * 0.6
        axn = ax.normalized()
        u = axn.orthogonal().normalized()
        w = axn.cross(u)
        ring = []
        for k in range(40):
            th = 2 * math.pi * k / 40
            o = u * math.cos(th) + w * math.sin(th)
            h = BODY_S2.ray(c + o * 0.1, -o, 0.2)
            ring.append((h["loc"] if h else c + o * 0.025) + o * 0.004)
        def out(p, c=c, axn=axn):
            r = p - c
            r -= axn * r.dot(axn)
            return (r.normalized() * 0.5 - axn * 0.85).normalized()
        ob = new_obj(f"Cuff_{side}", frill_bm(ring, out, 0.022, 7), ACC, f"J_Bip_{side}_LowerArm", region_uv("purple", 0.08))
        names_all = []
        for q in range(4):
            th = 2 * math.pi * q / 4
            o = u * math.cos(th) + w * math.sin(th)
            p0 = c + o * 0.03
            names = [f"J_Sec_{side}_Cuff{q}_0", f"J_Sec_{side}_Cuff{q}_1"]
            specs.append((names, [p0, p0 - axn * 0.012 + o * 0.006, p0 - axn * 0.024 + o * 0.012], f"J_Bip_{side}_LowerArm"))
            names_all.append((th, names))
        ob.vertex_groups.clear()
        objs.append((ob, c, u, w, axn, names_all, side))
    add_bones(specs)
    for ob, c, u, w, axn, names_all, side in objs:
        gs = {}
        for v in ob.data.vertices:
            p = ob.matrix_world @ v.co
            r = p - c
            along = -r.dot(axn)
            th = math.atan2(r.dot(w), r.dot(u)) % (2 * math.pi)
            q = int(round(th / (math.pi / 2))) % 4
            t = max(0.0, min(1.0, along / 0.02))
            for bn, wt in ((f"J_Bip_{side}_LowerArm", 1 - t), (names_all[q][1][0], t * 0.5), (names_all[q][1][1], t * 0.5)):
                if wt > 1e-3:
                    if bn not in gs:
                        gs[bn] = ob.vertex_groups.new(name=bn)
                    gs[bn].add([v.index], wt, "REPLACE")
        for _, names in names_all:
            add_spring("ArmWarmerCuff", names, (), 1.2, 0.2, 0.5, 0.004)
    arm = bpy.data.objects.get("Tentari_ArmWarmers")
    join([arm] + [o[0] for o in objs] if arm else [o[0] for o in objs], "Tentari_ArmWarmers")
    print("TENTARI warmer cuffs", len(objs))




def add_fun_expression():
    """Custom VRM expression 'fun': playful smirk with a half-wink (VRM 1.0 has no 'fun' preset)."""
    ex = ARM.data.vrm_addon_extension.vrm1.expressions
    e = ex.custom.add()
    e.custom_name = "fun"
    for key, w in (("Fcl_MTH_Fun", 0.85), ("Fcl_BRW_Fun", 1.0), ("Fcl_EYE_Joy_R", 0.75), ("Fcl_EYE_Fun", 0.25)):
        kb = next((k.name for k in FACE.data.shape_keys.key_blocks if k.name.endswith(key)), None)
        if kb:
            b = e.morph_target_binds.add()
            b.node.mesh_object_name = FACE.name
            b.index = kb
            b.weight = w


# ------------------------------------------------------------------ 10b. pro pass: jaw-following lip rings, nail plates,
# skirt cloth spring bones, tuned MToon rim light + outlines
def lip_rings_on_face():
    """Lip rings joined into the Face mesh; every expression/viseme key moves them with the nearest lower-lip vertex,
    so they follow the lip when the mouth opens (the base rig has no jaw bone)."""
    from mathutils.kdtree import KDTree
    rings = []
    for sx in (1, -1):
        h = FACE_S.ray((sx * 0.0135, -0.5, MZ - 0.0055), FWD)
        if h:
            rings.append(torus_bm(h["loc"] + Vector((0, 0.0012, -0.0012)), 0.0034, 0.0008, (1, 0, 0), 20, 8))
    if not rings:
        return
    ob = new_obj("LipRings", merge(*rings), ACC, "J_Bip_C_Head", region_uv("silver"))
    n0 = len(FACE.data.vertices)
    kd = KDTree(n0)
    basis = FACE.data.shape_keys.key_blocks[0]
    for i, v in enumerate(basis.data):
        kd.insert(v.co, i)
    kd.balance()
    bpy.ops.object.select_all(action="DESELECT")
    ob.select_set(True)
    FACE.select_set(True)
    bpy.context.view_layer.objects.active = FACE
    bpy.ops.object.join()
    keys = FACE.data.shape_keys.key_blocks
    near = {}
    for i in range(n0, len(FACE.data.vertices)):
        co = keys[0].data[i].co
        near[i] = [j for _, j, _ in kd.find_n(co, 6)]
    for kb in keys[1:]:
        for i, js in near.items():
            d = sum((kb.data[j].co - keys[0].data[j].co for j in js), Vector()) / len(js)
            kb.data[i].co = keys[0].data[i].co + d
    print("TENTARI lip rings follow", len(keys) - 1, "keys")


def nail_plates():
    """Modeled nail plates on every fingertip (alternating black/purple) and on the toes (barefoot only)."""
    BODY_S = Surface(BODY, {"Body_00_SKIN"})          # fresh: the sneaker faces were deleted from the body
    mw = ARM.matrix_world
    bones = ARM.data.bones
    parts = {"dark": [], "purple": []}
    k = 0
    for side, sx in (("L", 1), ("R", -1)):
        for fing in ("Thumb", "Index", "Middle", "Ring", "Little"):
            b = bones.get(f"J_Bip_{side}_{fing}3")
            if not b:
                continue
            head, tail = mw @ b.head_local, mw @ b.tail_local
            d = (tail - head).normalized()
            up = Vector((0, 0, 1)) if fing != "Thumb" else Vector((0, -0.6, 0.8)).normalized()
            tip = tail - d * 0.0045
            h = BODY_S.ray(tip + up * 0.05, -up, 0.1)
            if not h:
                continue
            bm = bmesh.new()
            bmesh.ops.create_uvsphere(bm, u_segments=12, v_segments=6, radius=1.0)
            side_ax = d.cross(up).normalized()
            L, W, T = (0.0050, 0.0042, 0.0009) if fing != "Little" else (0.0040, 0.0034, 0.0008)
            for v in bm.verts:
                c = v.co.copy()
                v.co = h["loc"] + up * 0.0004 + d * (c.x * L) + side_ax * (c.y * W) + up * (c.z * T)
            key = "dark" if k % 2 == 0 else "purple"
            parts[key].append((bm, b.name))
            k += 1
    objs = []
    for key, lst in parts.items():
        for n, (bm, bone) in enumerate(lst):
            objs.append(new_obj(f"Nail_{key}_{n}", bm, ACC, bone, region_uv(key, 0.05)))
    # toenails: one plate on top of each modeled toe, near the tip, alternating black/purple
    toes = []
    for (side, i), tip in TOES.items():
        bm = bmesh.new()
        bmesh.ops.create_uvsphere(bm, u_segments=12, v_segments=6, radius=1.0)
        r = 0.0046 if i == 0 else 0.0031 - 0.0002 * i
        for v in bm.verts:
            c = v.co.copy()
            v.co = tip + Vector((c.x * r, c.y * r * 1.15 + 0.0012, c.z * 0.0007 + 0.0002))
        tbn = f"J_Bip_{side}_ToeBase"
        toes.append(new_obj(f"Toe_{side}{i}", bm, ACC, tbn, region_uv("dark" if i % 2 == 0 else "purple", 0.05)))
    j1 = join(objs, "Tentari_Fingernails") if objs else None
    j2 = join(toes, "Feet_Toenails") if toes else None
    print("TENTARI nails", len(objs), len(toes))
    return j1, j2


def skirt_spring_bones(n=8):
    """Eight 2-joint cloth chains around the hips; skirt vertices are reweighted onto them by angle and height."""
    bpy.context.view_layer.objects.active = ARM
    bpy.ops.object.mode_set(mode="EDIT")
    eb = ARM.data.edit_bones
    hips = eb["J_Bip_C_Hips"]
    inv = ARM.matrix_world.inverted()
    zt, zb = 1.0, 0.70
    names = []
    for i in range(n):
        a = 2 * math.pi * i / n
        rx, ry = math.sin(a), -math.cos(a)
        chain, parent = [], hips
        for s, (z0, z1, r0, r1) in enumerate(((zt, 0.86, 0.13, 0.17), (0.86, zb, 0.17, 0.21))):
            b = eb.new(f"J_Sec_Skirt{i:02d}_{s}")
            b.head = inv @ Vector((rx * r0, ry * r0 * 0.8, z0))
            b.tail = inv @ Vector((rx * r1, ry * r1 * 0.8, z1))
            b.parent = parent
            b.use_connect = s > 0
            parent = b
            chain.append(b.name)
        names.append(chain)
    bpy.ops.object.mode_set(mode="OBJECT")
    sk = bpy.data.objects["Bottom_Skirt"]
    for vg in list(sk.vertex_groups):
        sk.vertex_groups.remove(vg)
    groups = {"J_Bip_C_Hips": sk.vertex_groups.new(name="J_Bip_C_Hips")}
    for ch in names:
        for b in ch:
            groups[b] = sk.vertex_groups.new(name=b)
    mwi = sk.matrix_world
    for v in sk.data.vertices:
        p = mwi @ v.co
        t = max(0.0, min(1.0, (zt - p.z) / (zt - zb)))
        a = (math.atan2(p.x, -p.y) / (2 * math.pi)) % 1.0 * n
        i0, f = int(a) % n, a - int(a)
        seg = 0 if t < 0.5 else 1
        wh = max(0.0, 1 - t * 3)
        rest = 1 - wh
        groups["J_Bip_C_Hips"].add([v.index], wh, "REPLACE")
        for ci, cw in ((i0, 1 - f), ((i0 + 1) % n, f)):
            if cw * rest > 1e-4:
                groups[names[ci][seg]].add([v.index], cw * rest, "ADD")
    sb = ARM.data.vrm_addon_extension.spring_bone1
    cgs = [cg for cg in sb.collider_groups if cg.vrm_name in ("LeftUpperLeg", "RightUpperLeg", "Spine")]
    for ch in names:
        sp = sb.add_spring()
        sp.vrm_name = "Skirt"
        for b in ch + [ch[-1]]:
            pass
        for b in ch:
            j = sp.add_joint()
            j.node.bone_name = b
            j.stiffness, j.gravity_power, j.drag_force, j.hit_radius = 1.6, 0.3, 0.55, 0.02
        for cg in cgs:
            sp.add_collider_group().collider_group_uuid = cg.uuid
    print("TENTARI skirt springs", len(names), "colliders", len(cgs))


def tune_mtoon():
    """Pro-VTuber look: thin dark-plum outlines on everything but eyes/face decals, soft purple rim light."""
    for m in bpy.data.materials:
        try:
            mt = m.vrm_addon_extension.mtoon1.extensions.vrmc_materials_mtoon
        except Exception:
            continue
        nm = m.name
        decal = any(s in nm for s in ("EYE", "FaceMouth", "Eyeline", "Brow"))
        try:
            mt.parametric_rim_color_factor = (0.34, 0.12, 0.48)
            mt.parametric_rim_fresnel_power_factor = 4.0
            mt.parametric_rim_lift_factor = 0.05
            mt.rim_lighting_mix_factor = 0.6
            if not decal:
                mt.outline_width_mode = "worldCoordinates"
                mt.outline_width_factor = 0.0011 if "Face" in nm or "SKIN" in nm else 0.0014
                mt.outline_color_factor = (0.07, 0.02, 0.10)
                mt.outline_lighting_mix_factor = 0.4
        except Exception as e:
            print("TENTARI mtoon warn", nm, e)


lip_rings_on_face()
lashes()
BODY_S2 = Surface(BODY, {"Body_00_SKIN"})
lace_collar_and_sleeves()
warmer_cuffs()
separate_toes()
nail_plates()
skirt_spring_bones()
hair_cards()
tune_mtoon()
add_fun_expression()


# ------------------------------------------------------------------ 11. write textures, petite scale, meta, export
flush()
for o in bpy.context.view_layer.objects:
    o.select_set(o.type in ("ARMATURE", "MESH"))
bpy.context.view_layer.objects.active = ARM
ARM.scale = (SCALE, SCALE, SCALE)
bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
try:
    meta = ARM.data.vrm_addon_extension.vrm1.meta
    meta.vrm_name = "Tentari"
    meta.version = "0.3.0"
    meta.authors.clear()
    meta.authors.add().value = "grim (Tentari OC)"
    meta.authors.add().value = "base model: pixiv Inc. (VRM1_Constraint_Twist_Sample)"
    meta.copyright_information = ("Tentari (c) grim. Derived from VRM1_Constraint_Twist_Sample (c) 2022 pixiv Inc., "
                                  "VRM Public License 1.0 (modification and redistribution allowed).")
    meta.license_url = "https://vrm.dev/licenses/1.0/"
    meta.allow_excessively_sexual_usage = False
except Exception as e:
    print("TENTARI meta warn", e)
bpy.ops.object.select_all(action="DESELECT")
print("TENTARI export", bpy.ops.export_scene.vrm(filepath=OUT))
