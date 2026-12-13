"""Tentari v2: Tripo-generated high-detail mesh -> VRM 1.0. Headless:

  blender -b --python scripts/character/build_tentari_v2.py -- <tripo_dir> <out.vrm>

Inputs from <tripo_dir> (made by scripts/character/tripo_generate.py):
  rig_model.glb        barefoot character, auto-rigged by Tripo animate_rig (biped)
  boots_pbr_model.glb  knee-high platform boots (pair)        -> Footwear_Boots
  socks_pbr_model.glb  knee-high striped socks (pair)         -> Footwear_Socks (skin parts removed, shrink-wrapped)
Steps: orient (+Z forward in glTF / -Y in Blender), scale to 1.50 m, re-seat hips, rename to J_Bip bones and map to
VRM humanoid, synthesize face shape keys (blink via skin eyelid patches, aa/ih/ou/ee/oh by deforming the mouth area,
happy/angry/sad/relaxed/surprised + custom 'fun' by brow/mouth/cheek deformation), fit footwear and skin it to the legs."""
import math
import sys

import addon_utils
import bmesh
import bpy
import numpy as np
from mathutils import Matrix, Vector
from mathutils.bvhtree import BVHTree
from mathutils.kdtree import KDTree

argv = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
SRC = argv[0] if argv else "/workspace/vrmwork/tripo"
OUT = argv[1] if len(argv) > 1 else "/workspace/vrmwork/Tentari_v2.vrm"
HEIGHT = 1.50

bpy.ops.wm.read_factory_settings(use_empty=True)
addon_utils.enable("VRM_Addon_for_Blender-release", default_set=True)
bpy.ops.import_scene.gltf(filepath=f"{SRC}/rig_model.glb")
for o in list(bpy.data.objects):
    if o.type == "MESH" and o.name.startswith("Icosphere"):
        bpy.data.objects.remove(o)
ARM = next(o for o in bpy.data.objects if o.type == "ARMATURE")
BODY = next(o for o in bpy.data.objects if o.type == "MESH")
BODY.name = BODY.data.name = "Body"

# ---------------------------------------------------------------- orient + scale (character faces +X in Tripo output)
mesh_top = max((BODY.matrix_world @ v.co).z for v in BODY.data.vertices)
mesh_bot = min((BODY.matrix_world @ v.co).z for v in BODY.data.vertices)
s = HEIGHT / (mesh_top - mesh_bot)
for o in (ARM, BODY):
    o.select_set(True)
bpy.context.view_layer.objects.active = ARM
ARM.matrix_world = Matrix.Translation((0, 0, -mesh_bot * s)) @ Matrix.Rotation(-math.pi / 2, 4, "Z") @ Matrix.Scale(s, 4) @ ARM.matrix_world
bpy.ops.object.transform_apply(location=True, rotation=True, scale=True)
BODY.select_set(True)
bpy.context.view_layer.objects.active = BODY
bpy.ops.object.transform_apply(location=True, rotation=True, scale=True)
print("V2 scale", round(s, 4))

# bake Tripo's imported pose into the rest pose (its bind pose differs from the pose the file is displayed in)
for mname in [m.name for m in BODY.modifiers if m.type == "ARMATURE"]:
    bpy.context.view_layer.objects.active = BODY
    bpy.ops.object.modifier_apply(modifier=mname)
bpy.context.view_layer.objects.active = ARM
bpy.ops.object.mode_set(mode="POSE")
bpy.ops.pose.select_all(action="SELECT")
bpy.ops.pose.armature_apply(selected=False)
bpy.ops.object.mode_set(mode="OBJECT")
BODY.parent = ARM
BODY.modifiers.new("Armature", "ARMATURE").object = ARM

# ---------------------------------------------------------------- bones: classify by geometry, rename, re-seat hips
bones = ARM.data.bones
W = lambda b: (b.head_local.copy(), b.tail_local.copy())
side = lambda b: "L" if b.head_local.x + b.tail_local.x > 0 else "R"    # facing -Y: +X is the character's left
ren = {"tripo::Root": "J_Bip_C_Hips", "tripo::Spine_0": "J_Bip_C_Spine", "tripo::Spine_1": "J_Bip_C_Chest",
       "tripo::Spine_2": "J_Bip_C_UpperChest", "tripo::Head_0": "J_Bip_C_Neck", "tripo::Head_1": "J_Bip_C_Head"}
for b in bones:
    n = b.name
    if "_Limb_" in n:
        k = int(n[-1])
        sd = side(b)
        if n.startswith("tripo::1_"):
            ren[n] = {0: "Shoulder", 1: "UpperArm", 2: "LowerArm", 3: "Hand", 4: "Index1", 5: "Index2", 6: "Index3"}[k]
        else:
            ren[n] = {0: "LowerLeg", 1: "Foot", 2: "ToeBase"}[k]
        ren[n] = f"J_Bip_{sd}_{ren[n]}"
    elif b.parent and b.parent.name == "tripo::Root" and n.startswith("bone_") and any(c.name.startswith("tripo::0_") for c in b.children):
        ren[n] = f"J_Bip_{side(b)}_UpperLeg"
for b in bones:                                           # thumbs: the bone_ chain under each hand
    if b.name.startswith("bone_") and b.parent and b.parent.name.endswith("_Limb_3"):
        sd = side(b)
        ren[b.name] = f"J_Bip_{sd}_Thumb1"
        c = b.children[0] if b.children else None
        if c:
            ren[c.name] = f"J_Bip_{sd}_Thumb2"
            if c.children:
                ren[c.children[0].name] = f"J_Bip_{sd}_Thumb3"
for b in bones:
    if b.name.startswith("bone_") and b.name not in ren:
        ren[b.name] = f"J_Sec_Extra_{b.name}"                # e.g. skirt/back helper bones
for old, new in ren.items():
    bones[old].name = new                                 # vertex groups follow bone renames
bpy.context.view_layer.objects.active = ARM
bpy.ops.object.mode_set(mode="EDIT")
eb = ARM.data.edit_bones
ul, ur = eb["J_Bip_L_UpperLeg"], eb["J_Bip_R_UpperLeg"]
hz = (ul.head.z + ur.head.z) / 2
hips = eb["J_Bip_C_Hips"]
hips.head = Vector((0, (ul.head.y + ur.head.y) / 2, hz - 0.02))
hips.tail = Vector((0, hips.head.y, eb["J_Bip_C_Spine"].head.z))
for e in eb:                                              # VRM likes bones without roll weirdness; keep tails sane
    if e.length < 1e-4:
        e.tail = e.head + Vector((0, 0, 0.01))
bpy.ops.object.mode_set(mode="OBJECT")
print("V2 bones", sorted(n for n in [b.name for b in bones] if n.startswith("J_Bip")))

ext = ARM.data.vrm_addon_extension
ext.spec_version = "1.0"
hb = ext.vrm1.humanoid.human_bones
ext.vrm1.humanoid.pose = "restPositionPose"          # do not let the exporter auto-T-pose (it moves the legs)
MAP = {"hips": "C_Hips", "spine": "C_Spine", "chest": "C_Chest", "upper_chest": "C_UpperChest", "neck": "C_Neck", "head": "C_Head"}
for sd, nm in (("L", "left"), ("R", "right")):
    MAP.update({f"{nm}_shoulder": f"{sd}_Shoulder", f"{nm}_upper_arm": f"{sd}_UpperArm", f"{nm}_lower_arm": f"{sd}_LowerArm",
                f"{nm}_hand": f"{sd}_Hand", f"{nm}_upper_leg": f"{sd}_UpperLeg", f"{nm}_lower_leg": f"{sd}_LowerLeg",
                f"{nm}_foot": f"{sd}_Foot", f"{nm}_toes": f"{sd}_ToeBase", f"{nm}_thumb_metacarpal": f"{sd}_Thumb1",
                f"{nm}_thumb_proximal": f"{sd}_Thumb2", f"{nm}_thumb_distal": f"{sd}_Thumb3",
                f"{nm}_index_proximal": f"{sd}_Index1", f"{nm}_index_intermediate": f"{sd}_Index2", f"{nm}_index_distal": f"{sd}_Index3"})
for prop, bn in MAP.items():
    if f"J_Bip_{bn}" in bones:
        getattr(hb, prop).node.bone_name = f"J_Bip_{bn}"

# ---------------------------------------------------------------- texture sampling helpers
mat = BODY.data.materials[0]
tex = next(n.image for n in mat.node_tree.nodes if n.type == "TEX_IMAGE" and n.image and "base" in (n.label + n.name + n.image.name).lower()) \
    if any(n.type == "TEX_IMAGE" for n in mat.node_tree.nodes) else None
if tex is None or True:
    bsdf = next(n for n in mat.node_tree.nodes if n.type == "BSDF_PRINCIPLED")
    link = bsdf.inputs["Base Color"].links[0]
    tex = link.from_node.image
TW, TH = tex.size
PIX = np.array(tex.pixels[:], dtype=np.float32).reshape(TH, TW, 4)
me = BODY.data
uvl = me.uv_layers.active.data
vuv = np.zeros((len(me.vertices), 2))
for p in me.polygons:
    for li in p.loop_indices:
        vuv[me.loops[li].vertex_index] = uvl[li].uv
def col(uv):
    x = int(min(TW - 1, max(0, uv[0] * TW)))
    y = int(min(TH - 1, max(0, uv[1] * TH)))
    return PIX[y, x, :3]
CO = np.array([v.co[:] for v in me.vertices])
VC = np.array([col(u) for u in vuv])

# ---------------------------------------------------------------- face landmarks
head = ARM.data.bones["J_Bip_C_Head"].head_local
neck = ARM.data.bones["J_Bip_C_Neck"].head_local
top = CO[:, 2].max()
face = (CO[:, 2] > neck.z) & (CO[:, 1] < head.y - 0.02) & (np.abs(CO[:, 0]) < 0.07)
r, g, b = VC[:, 0], VC[:, 1], VC[:, 2]
purple = face & (b > 0.35) & (r > 0.15) & (g < 0.25) & (b > g * 2.2)
# frontmost band only (iris paint sits on the face surface)
cand = np.where(purple)[0]
eyes_c = None
if len(cand):
    pts = CO[cand]
    # largest purple cluster on one side, in the upper face
    zc = np.median(pts[:, 2])
    sel = pts[(np.abs(pts[:, 2] - zc) < 0.02)]
    side_pts = sel[sel[:, 0] < 0] if (sel[:, 0] < 0).sum() >= (sel[:, 0] > 0).sum() else sel[sel[:, 0] > 0]
    eyes_c = side_pts.mean(0)
if eyes_c is None:
    eyes_c = np.array([-0.03, head.y - 0.08, head.z + 0.06])
EZ = float(eyes_c[2])
EX = abs(float(eyes_c[0]))
front_bvh = BVHTree.FromObject(BODY, bpy.context.evaluated_depsgraph_get())
def hit(x, z):
    loc, n, i, d = front_bvh.ray_cast(Vector((x, -2.0, z)), Vector((0, 1, 0)))
    return loc
eyeL, eyeR = hit(EX, EZ), hit(-EX, EZ)
chin_z = neck.z + 0.25 * (EZ - neck.z)
# mouth: darkest stitched/plum texels below the eyes near the centre line
mz_cand = face & (CO[:, 2] < EZ - 0.025) & (CO[:, 2] > chin_z) & (np.abs(CO[:, 0]) < 0.022)
lum = VC.sum(1)
mi = np.where(mz_cand)[0]
MZ = float(CO[mi[np.argsort(lum[mi])[:max(5, len(mi) // 12)]], 2].mean()) if len(mi) else EZ - 0.045
mouth = hit(0, MZ)
print("V2 landmarks eyes", tuple(round(c, 3) for c in eyeL or (0, 0, 0)), "mouth z", round(MZ, 3), "neck", round(neck.z, 3), "top", round(top, 3))
EY = float(eyeL.y) if eyeL else head.y - 0.08
MY = float(mouth.y) if mouth else EY
MW = EX * 0.62                                            # mouth half-width (anime: ~ 0.6 eye spacing)

# ---------------------------------------------------------------- face fix: no cheek scars, clean stitched mouth, white skin
# Tripo painted (and sculpted) "Glasgow smile" scars across the cheeks. We (1) smooth the sculpted lumps out of the
# lower-face geometry, (2) repaint the lower face in UV space with clean skin and a small stitched-shut mouth,
# (3) flatten the normal map there, and (4) shift every skin texel to a porcelain white tone.
import os as _os
NRM_IMG = ORM_IMG = None
for _n in mat.node_tree.nodes:
    if _n.type == "NORMAL_MAP" and _n.inputs["Color"].links:
        NRM_IMG = _n.inputs["Color"].links[0].from_node.image
    if _n.type == "SEPARATE_COLOR" and _n.inputs[0].links:
        ORM_IMG = _n.inputs[0].links[0].from_node.image
FACE_HW = max(EX * 2.3, 0.06)
def lower_face(p):
    """Region holding the scars + old mouth: below the lower lashes, above the chin, front of the head."""
    x, y, z = p
    ax = abs(x)
    top = EZ - 0.016 if ax < EX * 1.25 else (EZ - 0.008 if ax < EX * 1.7 else EZ + 0.002)
    nose = ax < 0.014 and z > MZ + 0.011
    return (chin_z - 0.014 < z < top) and ax < FACE_HW and y < head.y - 0.005 and not nose
def edge_w(p):
    """0 at the region border -> 1 inside, so smoothing fades out instead of leaving a shelf."""
    x, y, z = p
    ax = abs(x)
    top = EZ - 0.016 if ax < EX * 1.25 else (EZ - 0.008 if ax < EX * 1.7 else EZ + 0.002)
    d = min(top - z, z - (chin_z - 0.014), FACE_HW - ax)
    if ax < 0.022 and z > MZ + 0.006:
        d = min(d, max(0.0, ax - 0.014) + max(0.0, (MZ + 0.011) - z))
    return max(0.0, min(1.0, d / 0.008))

# (1) geometry: Laplacian smoothing of the lower face; coincident (UV-seam) vertices move together
_bm = bmesh.new()
_bm.from_mesh(me)
_bm.verts.ensure_lookup_table()
_reg = [v.index for v in _bm.verts if lower_face(v.co)]
_kd = KDTree(len(_bm.verts))
for v in _bm.verts:
    _kd.insert(v.co, v.index)
_kd.balance()
_grp = {}
for i in _reg:
    _grp[i] = [j for (_, j, _) in _kd.find_range(_bm.verts[i].co, 1e-6)]
_nb = {i: set() for i in _reg}
for i in _reg:
    for j in _grp[i]:
        for e in _bm.verts[j].link_edges:
            _nb[i].add(e.other_vert(_bm.verts[j]).index)
_pos = {i: _bm.verts[i].co.copy() for v in _reg for i in _grp[v] + list(_nb[v])}
_ew = {i: edge_w(_bm.verts[i].co) for i in _reg}
for _it in range(60):
    new = {}
    for i in _reg:
        ns = [_pos.get(j, _bm.verts[j].co) for j in _nb[i]]
        if ns:
            avg = sum(ns, Vector()) / len(ns)
            # keep the overall face surface: smooth tangentially, only a little along the view axis
            d = avg - _pos[i]
            new[i] = _pos[i] + Vector((d.x * 0.5, d.y * 0.4, d.z * 0.5)) * _ew[i]
    for i, p in new.items():
        for j in _grp[i]:
            _pos[j] = p
for i in _reg:
    for j in _grp[i]:
        _bm.verts[j].co = _pos[j]
_bm.to_mesh(me)
_bm.free()
me.update()
CO = np.array([v.co[:] for v in me.vertices])
print("V2 face smooth verts", len(_reg))

# skin tone from the nose bridge / upper cheeks (clean in Tripo's paint)
_sk = face & (np.abs(CO[:, 0]) < 0.016) & (CO[:, 2] > MZ + 0.012) & (CO[:, 2] < EZ - 0.006)
SKIN = np.median(VC[_sk], 0) if _sk.sum() > 5 else np.array([0.85, 0.7, 0.6])
WHITE = np.array([0.95, 0.925, 0.945])                     # porcelain, a hair cool/pink
print("V2 skin tone", np.round(SKIN, 3))

# (4) whiten all skin texels (chroma close to the sampled tone), keep the painted shading
def _chroma(a):
    s = a.sum(-1, keepdims=True) + 1e-4
    return a / s
_c = _chroma(PIX[..., :3])
_cs = _chroma(SKIN[None, None, :])
_lum = PIX[..., :3].mean(-1)
_d = np.abs(_c - _cs).sum(-1)
_w = np.clip(1.0 - (_d - 0.045) / 0.06, 0, 1) * np.clip((_lum - 0.18) / 0.15, 0, 1)
_shade = np.clip(_lum / max(1e-3, SKIN.mean()), 0.0, 1.15) ** 0.7
_white = WHITE[None, None, :] * _shade[..., None]
PIX[..., :3] = PIX[..., :3] * (1 - _w[..., None]) + _white * _w[..., None]
print("V2 whitened texels", int((_w > 0.5).sum()))

# (2) repaint the lower face in UV space: flat skin + soft blush + small stitched-shut mouth
NPX = np.array(NRM_IMG.pixels[:], dtype=np.float32).reshape(NRM_IMG.size[1], NRM_IMG.size[0], 4) if NRM_IMG else None
def face_paint(x, z):
    """-> rgb, line mask for (x, z) points on the face."""
    rgb = np.repeat(WHITE[None, :], len(x), 0)
    for sx in (EX * 1.15, -EX * 1.15):                    # faint blush
        bl = np.exp(-(((x - sx) / 0.011) ** 2 + ((z - (EZ - 0.022)) / 0.007) ** 2)) * 0.22
        rgb = rgb * (1 - bl[:, None]) + np.array([0.96, 0.66, 0.74])[None, :] * bl[:, None]
    mw = MW * 0.7
    curve = MZ + 0.0035 * (x / mw) ** 2 - 0.001          # slight smile curve
    inside = np.abs(x) < mw
    taper = np.clip(1 - (np.abs(x) / mw) ** 6, 0, 1)
    line = inside & (np.abs(z - curve) < 0.00075 * (0.4 + 0.6 * taper))
    st = np.zeros(len(x), bool)
    n = 7
    for k in range(n):                                     # cross stitches over the seam
        sx = (k - (n - 1) / 2) / ((n - 1) / 2) * mw * 0.86
        cz = MZ + 0.0035 * (sx / mw) ** 2 - 0.001
        u, v = x - sx, z - cz
        a = np.abs(u * 0.8 + v * 0.6) < 0.00042
        b = np.abs(u * 0.8 - v * 0.6) < 0.00042
        st |= (a | b) & (np.abs(v) < 0.0036) & (np.abs(u) < 0.0028)
    ink = line | st
    rgb[line] = (0.30, 0.10, 0.26)
    rgb[st] = (0.10, 0.05, 0.12)
    return rgb, ink
me.calc_loop_triangles()
_uvl = me.uv_layers.active.data
_painted = 0
for tri in me.loop_triangles:
    vs = tri.vertices
    if not all(lower_face(CO[i]) for i in vs):
        continue
    uv = np.array([_uvl[li].uv[:] for li in tri.loops]) * np.array([TW, TH])
    P = CO[list(vs)]
    x0, y0 = np.floor(uv.min(0)).astype(int)
    x1, y1 = np.ceil(uv.max(0)).astype(int)
    if x1 - x0 > 200 or y1 - y0 > 200:
        continue
    gx, gy = np.meshgrid(np.arange(x0, x1 + 1), np.arange(y0, y1 + 1))
    q = np.stack([gx.ravel() + 0.5, gy.ravel() + 0.5], 1)
    a, b, c = uv
    den = (b[1] - c[1]) * (a[0] - c[0]) + (c[0] - b[0]) * (a[1] - c[1])
    if abs(den) < 1e-9:
        continue
    l1 = ((b[1] - c[1]) * (q[:, 0] - c[0]) + (c[0] - b[0]) * (q[:, 1] - c[1])) / den
    l2 = ((c[1] - a[1]) * (q[:, 0] - c[0]) + (a[0] - c[0]) * (q[:, 1] - c[1])) / den
    l3 = 1 - l1 - l2
    m_ = (l1 >= -0.02) & (l2 >= -0.02) & (l3 >= -0.02)
    if not m_.any():
        continue
    L = np.stack([l1, l2, l3], 1)[m_]
    pts = L @ P
    rgb, ink = face_paint(pts[:, 0], pts[:, 2])
    xs = np.clip(q[m_, 0].astype(int), 0, TW - 1)
    ys = np.clip(q[m_, 1].astype(int), 0, TH - 1)
    PIX[ys, xs, :3] = rgb
    if NPX is not None:
        ny = (ys * NRM_IMG.size[1] // TH).clip(0, NRM_IMG.size[1] - 1)
        nx = (xs * NRM_IMG.size[0] // TW).clip(0, NRM_IMG.size[0] - 1)
        NPX[ny, nx, :3] = (0.5, 0.5, 1.0)
    _painted += int(m_.sum())
tex.pixels.foreach_set(PIX.ravel())
tex.update()
if NPX is not None:
    NRM_IMG.pixels.foreach_set(NPX.ravel())
    NRM_IMG.update()
VC = np.array([col(u) for u in vuv])
print("V2 face repaint texels", _painted)
# less plastic: raise roughness floor, no metal on skin/cloth (Tripo ORM is very glossy)
if ORM_IMG is not None:
    OPX = np.array(ORM_IMG.pixels[:], dtype=np.float32).reshape(ORM_IMG.size[1], ORM_IMG.size[0], 4)
    OPX[..., 1] = np.maximum(OPX[..., 1], 0.62)
    OPX[..., 2] = OPX[..., 2] * 0.3
    ORM_IMG.pixels.foreach_set(OPX.ravel())
    ORM_IMG.update()
# keep the files manageable: 4K -> 2K textures
for _im in {tex, NRM_IMG, ORM_IMG} - {None}:
    if _im.size[0] > 2048:
        _im.scale(2048, 2048)
for _im in {tex, NRM_IMG, ORM_IMG} - {None}:
    _im.pack()
TOON = _os.environ.get("TENTARI_TOON") == "1"

# ---------------------------------------------------------------- face shape keys
BODY.shape_key_add(name="Basis")
def key(name, fn):
    k = BODY.shape_key_add(name=name, from_mix=False)
    for i, v in enumerate(me.vertices):
        p = v.co
        if p.y > head.y + 0.01 or p.z < chin_z - 0.02 or p.z > EZ + 0.06:
            continue
        d = fn(p)
        if d is not None:
            k.data[i].co = p + d
    return k
def g(x, s):
    return math.exp(-(x / s) ** 2)
def front(p):
    return 1.0 if p.y < MY + 0.03 else 0.0
def jaw(p, amt):
    if p.z > MZ + 0.002 or abs(p.x) > MW * 2.2:
        return None
    w = g(p.x / (MW * 1.6), 1) * min(1.0, (MZ + 0.002 - p.z) / 0.006) * front(p)
    return Vector((0, 0, -amt * w))
key("aa", lambda p: jaw(p, 0.0075))
key("oh", lambda p: (jaw(p, 0.0055) or Vector()) + Vector((-p.x * 0.18, -0.0015, 0)) * g(p.z - MZ, 0.012) * g(p.x / MW, 1.3) * front(p))
key("ou", lambda p: (jaw(p, 0.003) or Vector()) + Vector((-p.x * 0.28, -0.0025, 0)) * g(p.z - MZ, 0.01) * g(p.x / MW, 1.3) * front(p))
key("ee", lambda p: (jaw(p, 0.0025) or Vector()) + Vector((p.x * 0.16, 0, 0.0008)) * g(p.z - MZ, 0.01) * g(p.x / MW, 1.4) * front(p))
key("ih", lambda p: (jaw(p, 0.0035) or Vector()) + Vector((p.x * 0.10, 0, 0)) * g(p.z - MZ, 0.01) * g(p.x / MW, 1.4) * front(p))
def corners(p, dz):
    return Vector((0, 0, dz)) * g(abs(p.x) - MW, 0.008) * g(p.z - MZ, 0.008) * front(p)
def brows(p, inner_dz, outer_dz):
    bz = EZ + 0.022
    w = g(p.z - bz, 0.01) * g(abs(p.x) - EX, 0.025) * front(p)
    t = min(1.0, abs(p.x) / (EX * 1.8))
    return Vector((0, 0, (inner_dz * (1 - t) + outer_dz * t) * w))
def cheeks(p, dz):
    return Vector((0, 0, dz)) * g(p.z - (EZ - 0.018), 0.008) * g(abs(p.x) - EX, 0.015) * front(p)
key("happy", lambda p: corners(p, 0.0028) + cheeks(p, 0.0016) + brows(p, 0.0012, 0.0008))
key("angry", lambda p: brows(p, -0.0035, 0.0012) + corners(p, -0.0015))
key("sad", lambda p: brows(p, 0.0032, -0.0008) + corners(p, -0.0025))
key("relaxed", lambda p: corners(p, 0.0012) + brows(p, 0.0006, 0.0))
key("surprised", lambda p: brows(p, 0.0045, 0.0040) + (jaw(p, 0.004) or Vector()))
key("fun", lambda p: corners(p, 0.0022) * (1.4 if p.x < 0 else 0.6) + brows(p, 0.002, 0.0015) + cheeks(p, 0.0012))

# blink: eyelid patches (copies of the eye area, textured with plain skin) folded up under the brow at rest
cheek_uv = None
loc, n, fi, d = front_bvh.ray_cast(Vector((EX * 1.25, -2, EZ - 0.03)), Vector((0, 1, 0)))
if fi is not None:
    cheek_uv = vuv[me.polygons[fi].vertices[0]]
for kn in ("blink", "blinkLeft", "blinkRight"):
    BODY.shape_key_add(name=kn, from_mix=False)
bm = bmesh.new()
bm.from_mesh(me)
skl = bm.verts.layers.shape
print("V2 layers", [l.name for l in skl.values()])
bm.verts.ensure_lookup_table()
uvb = bm.loops.layers.uv.active
lids = {}
RX, RZ = EX * 0.62, 0.0125
for sd, ex in (("L", EX), ("R", -EX)):
    fs = [f for f in bm.faces if all(((v.co.x - ex) / RX) ** 2 + ((v.co.z - EZ) / RZ) ** 2 < 1.15 and v.co.y < EY + 0.012 for v in f.verts)]
    if not fs:
        continue
    res = bmesh.ops.duplicate(bm, geom=fs)
    nv = [e for e in res["geom"] if isinstance(e, bmesh.types.BMVert)]
    nf = [e for e in res["geom"] if isinstance(e, bmesh.types.BMFace)]
    for f in nf:
        for l in f.loops:
            l[uvb].uv = cheek_uv if cheek_uv is not None else l[uvb].uv
    lids[sd] = (nv, ex)
bm.normal_update()
bm.verts.index_update()
bm.verts.ensure_lookup_table()
keys = {k: skl.get(k) for k in [kb.name for kb in BODY.data.shape_keys.key_blocks] + ["blink", "blinkLeft", "blinkRight"]}
for sd, (nv, ex) in lids.items():
    for v in nv:
        closed = v.co + v.normal * 0.0009 + Vector((0, -0.0006, 0))
        dx = (v.co.x - ex) / RX
        lidtop = EZ + RZ * math.sqrt(max(0.0, 1 - min(1.0, dx * dx)))
        folded = Vector((v.co.x, v.co.y + 0.003, lidtop + 0.0005))   # tucked behind the upper lid line
        for kn, layer in keys.items():
            if layer is None:
                continue
            on = kn == "blink" or (kn == "blinkLeft" and sd == "L") or (kn == "blinkRight" and sd == "R")
            v[layer] = closed if on else folded
        v.co = folded
bm.to_mesh(me)
bm.free()
print("V2 shape keys", [k.name for k in BODY.data.shape_keys.key_blocks], "lids", {k: len(v[0]) for k, v in lids.items()})

ex1 = ext.vrm1.expressions
for preset, kn in (("aa", "aa"), ("ih", "ih"), ("ou", "ou"), ("ee", "ee"), ("oh", "oh"), ("blink", "blink"),
                   ("blink_left", "blinkLeft"), ("blink_right", "blinkRight"), ("happy", "happy"), ("angry", "angry"),
                   ("sad", "sad"), ("relaxed", "relaxed"), ("surprised", "surprised")):
    e = getattr(ex1.preset, preset)
    bnd = e.morph_target_binds.add()
    bnd.node.mesh_object_name = BODY.name
    bnd.index = kn
    bnd.weight = 1.0
cf = ex1.custom.add()
cf.custom_name = "fun"
bnd = cf.morph_target_binds.add()
bnd.node.mesh_object_name = BODY.name
bnd.index = "fun"
bnd.weight = 1.0
ext.vrm1.look_at.type = "expression"

# footwear helpers: 'feetHide' collapses the bare feet into the ankles and slims the shins (worn under boots);
# 'feetTuck' slims feet/shins a little so the shrink-wrapped socks never z-fight. vtuber.js drives them per footwear.
def mesh_leg_axes():
    """Leg axes from the mesh itself (Tripo's auto-rig bones sit a little off the legs): per 1 cm slice between
    ankle and knee, split the two legs at the widest x gap and fit a line x,y = f(z) to each leg's centroids."""
    knee_z = min(ARM.data.bones[f"J_Bip_{sd}_LowerLeg"].head_local.z for sd in "LR")
    co = np.array([v.co[:] for v in me.vertices])
    pts = {"L": [], "R": []}
    for z in np.arange(0.075, 0.17, 0.008):                # below the lowest skirt hem
        sl = co[(np.abs(co[:, 2] - z) < 0.004) & (np.abs(co[:, 0]) < 0.16)]
        if len(sl) < 10:
            continue
        c0, c1 = sl[:, 0].min(), sl[:, 0].max()                  # 1-D 2-means on x (the legs may touch)
        for _ in range(15):
            cut = (c0 + c1) / 2
            c0, c1 = sl[sl[:, 0] <= cut, 0].mean(), sl[sl[:, 0] > cut, 0].mean()
        for sd, m in (("L", sl[:, 0] > cut), ("R", sl[:, 0] <= cut)):
            if m.sum() > 3:
                pts[sd].append((z, *sl[m, :2].mean(0)))
    axes = {}
    for sd, pp in pts.items():
        pp = np.array(pp)
        fx = np.polyfit(pp[:, 0], pp[:, 1], 1)
        fy = np.polyfit(pp[:, 0], pp[:, 2], 1)
        axes[sd] = (fx, fy)
    print("V2 leg axes", {k: [round(float(np.polyval(v[0], z)), 3) for z in (0.07, 0.2)] for k, v in axes.items()})
    return axes, knee_z


LEG_AXES, KNEE_Z = mesh_leg_axes()
FOOT_Z = 0.07


def leg_axis(sd, z):
    fx, fy = LEG_AXES[sd]
    z = max(z, FOOT_Z)
    return Vector((np.polyval(fx, z), np.polyval(fy, z), z))


def leg_side(p):
    a, b = leg_axis("L", p.z), leg_axis("R", p.z)
    return "L" if (p.x - a.x) ** 2 + (p.y - a.y) ** 2 < (p.x - b.x) ** 2 + (p.y - b.y) ** 2 else "R"


def tuck_key(name, collapse):
    k = BODY.shape_key_add(name=name, from_mix=False)
    for i, v in enumerate(me.vertices):
        p = v.co
        if p.z > KNEE_Z * 0.97:
            continue
        ax = leg_axis(leg_side(p), p.z)
        if (p.x - ax.x) ** 2 + (p.y - ax.y) ** 2 > (0.19 if p.z < FOOT_Z else 0.07) ** 2:
            continue                                      # skirt etc.
        if collapse and p.z < FOOT_Z:
            k.data[i].co = Vector((ax.x, ax.y, FOOT_Z + 0.01)) + (p - Vector((ax.x, ax.y, FOOT_Z))) * 0.2
        else:
            f = 0.86 if collapse else 0.95
            k.data[i].co = Vector((ax.x, ax.y, p.z)) + (p - Vector((ax.x, ax.y, p.z))) * f


tuck_key("feetHide", True)
tuck_key("feetTuck", False)
for nm in ("feetHide", "feetTuck"):
    cx_ = ex1.custom.add()
    cx_.custom_name = nm
    bd = cx_.morph_target_binds.add()
    bd.node.mesh_object_name = BODY.name
    bd.index = nm
    bd.weight = 1.0


# ---------------------------------------------------------------- footwear: import, split pair, orient, fit, skin
def import_mesh(path, name):
    before = set(bpy.data.objects)
    bpy.ops.import_scene.gltf(filepath=path)
    new = [o for o in bpy.data.objects if o not in before]
    ms = [o for o in new if o.type == "MESH"]
    for o in new:
        if o.type != "MESH":
            bpy.data.objects.remove(o)
    ob = ms[0]
    bpy.ops.object.select_all(action="DESELECT")
    ob.select_set(True)
    bpy.context.view_layer.objects.active = ob
    ob.parent = None
    bpy.ops.object.transform_apply(location=True, rotation=True, scale=True)
    ob.name = ob.data.name = name
    return ob


def drop_skin(ob):
    """Remove the mannequin-leg faces Tripo put inside the socks (bright, low-saturation texels)."""
    m = ob.data.materials[0]
    bsdf = next(n for n in m.node_tree.nodes if n.type == "BSDF_PRINCIPLED")
    im = bsdf.inputs["Base Color"].links[0].from_node.image
    w_, h_ = im.size
    px = np.array(im.pixels[:], dtype=np.float32).reshape(h_, w_, 4)
    bm = bmesh.new()
    bm.from_mesh(ob.data)
    uv = bm.loops.layers.uv.active
    kill = []
    for f in bm.faces:
        c = np.mean([px[int(min(h_ - 1, l[uv].uv.y * h_)), int(min(w_ - 1, l[uv].uv.x * w_)), :3] for l in f.loops], 0)
        if c.min() > 0.45 and c.max() - c.min() < 0.35 and c[0] >= c[2]:
            kill.append(f)
    bmesh.ops.delete(bm, geom=kill, context="FACES")
    bmesh.ops.delete(bm, geom=[v for v in bm.verts if not v.link_faces], context="VERTS")
    bm.to_mesh(ob.data)
    bm.free()
    return len(kill)


def split_pair(ob):
    """Split a pair into two objects: 2-means on vertex xy, then every loose part goes to its majority cluster."""
    co = np.array([v.co[:] for v in ob.data.vertices])[:, :2]
    c = co - co.mean(0)
    ax = np.linalg.svd(c, full_matrices=False)[2][0]
    proj = c @ ax
    cent = np.array([co[proj.argmin()], co[proj.argmax()]])
    for _ in range(20):
        lab = (np.linalg.norm(co - cent[1], axis=1) < np.linalg.norm(co - cent[0], axis=1)).astype(int)
        cent = np.array([co[lab == k].mean(0) for k in (0, 1)])
    bm = bmesh.new()
    bm.from_mesh(ob.data)
    bm.verts.ensure_lookup_table()
    part = {}
    seen = set()
    for v0 in bm.verts:
        if v0.index in seen:
            continue
        stack, comp = [v0], []
        seen.add(v0.index)
        while stack:
            v = stack.pop()
            comp.append(v.index)
            for e in v.link_edges:
                o = e.other_vert(v)
                if o.index not in seen:
                    seen.add(o.index)
                    stack.append(o)
        k = int(round(lab[comp].mean()))
        for i in comp:
            part[i] = k
    bm.free()
    outs = []
    for k in (0, 1):
        o2 = ob.copy()
        o2.data = ob.data.copy()
        bpy.context.scene.collection.objects.link(o2)
        bm = bmesh.new()
        bm.from_mesh(o2.data)
        bmesh.ops.delete(bm, geom=[v for v in bm.verts if part[v.index] != k], context="VERTS")
        bm.to_mesh(o2.data)
        bm.free()
        outs.append(o2)
    bpy.data.objects.remove(ob)
    return outs


def toe_dir(ob):
    co = np.array([v.co[:] for v in ob.data.vertices])
    z0, z1 = co[:, 2].min(), co[:, 2].max()
    low = co[co[:, 2] < z0 + 0.12 * (z1 - z0)]
    upp = co[co[:, 2] > z0 + 0.7 * (z1 - z0)]
    d = low[:, :2].mean(0) - upp[:, :2].mean(0)
    return math.atan2(d[1], d[0])


BODY_KD = KDTree(len(me.vertices))
for i, v in enumerate(me.vertices):
    BODY_KD.insert(v.co, i)
BODY_KD.balance()


def fit_to_leg(ob, sd, top_frac, grow=1.08):
    foot = ARM.data.bones[f"J_Bip_{sd}_Foot"].head_local
    knee = ARM.data.bones[f"J_Bip_{sd}_LowerLeg"].head_local
    # rotate so the toe points -Y (forward)
    ang = toe_dir(ob)
    co = np.array([v.co[:] for v in ob.data.vertices])
    c = Vector(co.mean(0))
    R = Matrix.Translation(c) @ Matrix.Rotation(-math.pi / 2 - ang, 4, "Z") @ Matrix.Translation(-c)
    ob.data.transform(R)
    co = np.array([v.co[:] for v in ob.data.vertices])
    # target: bottom at floor, top at top_frac of knee height; xy footprint >= the bare foot's footprint * grow
    legv = np.array([v.co[:] for v in me.vertices if v.co.z < KNEE_Z * top_frac and leg_side(v.co) == sd
                     and (v.co - leg_axis(sd, v.co.z)).xy.length < (0.19 if v.co.z < FOOT_Z else 0.07)])
    footv = legv[legv[:, 2] < FOOT_Z]
    sz = (KNEE_Z * top_frac) / np.ptp(co[:, 2])
    sx = max(sz * 0.72, np.ptp(footv[:, 0]) * grow / np.ptp(co[:, 0]))
    sy = max(sz * 0.80, np.ptp(footv[:, 1]) * grow / np.ptp(co[:, 1]))
    S = Matrix.Diagonal((sx, sy, sz, 1))
    ob.data.transform(Matrix.Translation(-Vector((co[:, 0].mean(), co[:, 1].mean(), co[:, 2].min()))))
    ob.data.transform(S)
    co = np.array([v.co[:] for v in ob.data.vertices])
    tgt = Vector(((footv[:, 0].min() + footv[:, 0].max()) / 2, (footv[:, 1].min() + footv[:, 1].max()) / 2, -0.002))
    ob.data.transform(Matrix.Translation(tgt - Vector(((co[:, 0].min() + co[:, 0].max()) / 2, (co[:, 1].min() + co[:, 1].max()) / 2, 0))))


def leg_proxy(sd):
    knee = ARM.data.bones[f"J_Bip_{sd}_LowerLeg"].head_local
    px = BODY.copy()
    px.data = BODY.data.copy()
    bpy.context.scene.collection.objects.link(px)
    px.shape_key_clear() if px.data.shape_keys else None
    px.modifiers.clear()
    bm = bmesh.new()
    bm.from_mesh(px.data)
    bmesh.ops.delete(bm, geom=[v for v in bm.verts if v.co.z > knee.z * 1.08 or (v.co.x > 0) != (sd == "L")], context="VERTS")
    bm.to_mesh(px.data)
    bm.free()
    return px


def shrink_to_body(ob, offset, sd):
    px = leg_proxy(sd)
    m = ob.modifiers.new("sw", "SHRINKWRAP")
    m.target = px
    m.wrap_method = "NEAREST_SURFACEPOINT"
    m.offset = offset
    bpy.context.view_layer.objects.active = ob
    bpy.ops.object.modifier_apply(modifier="sw")
    bpy.data.objects.remove(px)


def skin_like_body(ob):
    """Weights from the nearest body vertex; leg/foot bones only."""
    gname = {gg.index: gg.name for gg in BODY.vertex_groups}
    ob.vertex_groups.clear()
    groups = {}
    for v in ob.data.vertices:
        _, j, _ = BODY_KD.find(v.co)
        for gg in me.vertices[j].groups:
            n = gname[gg.group]
            if gg.weight < 1e-3:
                continue
            if n not in groups:
                groups[n] = ob.vertex_groups.new(name=n)
            groups[n].add([v.index], gg.weight, "REPLACE")
    ob.parent = ARM
    ob.modifiers.new("Armature", "ARMATURE").object = ARM


def footwear(path, name, top_frac, shrink=None, skin=False):
    ob = import_mesh(path, name)
    if skin:
        print("V2", name, "skin faces removed", drop_skin(ob))
    parts = split_pair(ob)
    out = []
    for p, sd in zip(parts, ("L", "R")):                   # a boot/sock is symmetric enough to go on either leg
        fit_to_leg(p, sd, top_frac)
        if shrink is not None:
            shrink_to_body(p, shrink, sd)
        out.append(p)
    bpy.ops.object.select_all(action="DESELECT")
    for p in out:
        p.select_set(True)
    bpy.context.view_layer.objects.active = out[0]
    bpy.ops.object.join()
    ob = bpy.context.view_layer.objects.active
    ob.name = ob.data.name = name
    skin_like_body(ob)
    return ob


boots = footwear(f"{SRC}/boots_pbr_model.glb", "Footwear_Boots", 0.98)


def socks_from_body():
    """Knee-high socks built from the leg surface itself (the Tripo sock mesh came with mannequin legs and could not
    be shrink-wrapped cleanly): black rib knit, two purple stripes under a purple cuff, purple toe/heel band."""
    from PIL import Image as _I
    H_, W_ = 1024, 256
    a = np.zeros((H_, W_, 4), np.uint8)
    a[..., 3] = 255
    yy, xx = np.mgrid[0:H_, 0:W_]
    v = 1 - yy / H_
    a[..., :3] = (18, 15, 24)
    a[(np.sin(xx / W_ * 2 * np.pi * 48) > 0.6), :3] = (26, 22, 34)          # rib knit
    for lo, hi in ((0.93, 1.0), (0.85, 0.88), (0.79, 0.81)):
        a[(v > lo) & (v < hi), :3] = (122, 44, 196)
    a[v < 0.035, :3] = (122, 44, 196)
    img = bpy.data.images.new("Tentari_v2_Socks", W_, H_)
    img.pixels = (np.flipud(a).astype(np.float32) / 255).ravel()
    img.pack()
    m = bpy.data.materials.new("Tentari_v2_Socks")
    m.use_nodes = True
    bs = m.node_tree.nodes["Principled BSDF"]
    tn = m.node_tree.nodes.new("ShaderNodeTexImage")
    tn.image = img
    m.node_tree.links.new(tn.outputs["Color"], bs.inputs["Base Color"])
    bs.inputs["Roughness"].default_value = 0.85
    ob = BODY.copy()
    ob.data = BODY.data.copy()
    bpy.context.scene.collection.objects.link(ob)
    ob.shape_key_clear()
    ob.modifiers.clear()
    ob.name = ob.data.name = "Footwear_Socks"
    bm = bmesh.new()
    bm.from_mesh(ob.data)
    axes = {}
    for sd in ("L", "R"):
        axes[sd] = (ARM.data.bones[f"J_Bip_{sd}_Foot"].head_local, ARM.data.bones[f"J_Bip_{sd}_LowerLeg"].head_local)
    top = min(k.z for _, k in axes.values()) * 1.02
    top = KNEE_Z * 1.02
    def inside(p):
        ax = leg_axis(leg_side(p), p.z)
        return p.z < top and ((p.x - ax.x) ** 2 + (p.y - ax.y) ** 2) ** 0.5 < (0.19 if p.z < FOOT_Z else 0.065)
    bmesh.ops.delete(bm, geom=[f for f in bm.faces if not all(inside(v.co) for v in f.verts)], context="FACES")
    bmesh.ops.delete(bm, geom=[v for v in bm.verts if not v.link_faces], context="VERTS")
    bm.normal_update()
    for v in bm.verts:                                     # push outward from the leg axis (Tripo normals can flip)
        ax = leg_axis(leg_side(v.co), v.co.z)
        n = v.normal.copy()
        rad = v.co - Vector((ax.x, ax.y, min(v.co.z, FOOT_Z * 0.5)))
        if n.dot(rad) < 0:
            n = -n
        v.co += n * 0.0025
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    uv = bm.loops.layers.uv.active
    for f in bm.faces:
        for l in f.loops:
            p = l.vert.co
            ax = leg_axis(leg_side(p), p.z)
            l[uv].uv = ((math.atan2(p.x - ax.x, p.y - ax.y) / (2 * math.pi)) % 1.0, max(0.0, min(1.0, p.z / top)))
    bm.to_mesh(ob.data)
    bm.free()
    ob.data.materials.clear()
    ob.data.materials.append(m)
    return ob


socks = socks_from_body()
print("V2 footwear", len(boots.data.vertices), len(socks.data.vertices))

# ---------------------------------------------------------------- spring bones: side tails (hair) + skirt chains
# Tripo's biped rig has no secondary bones, so hair and skirt verts are reweighted onto new J_Sec chains.
def _dominant_groups():
    names = {vg.index: vg.name for vg in BODY.vertex_groups}
    dom = []
    for v in me.vertices:
        best = max(v.groups, key=lambda g: g.weight, default=None)
        dom.append(names.get(best.group, "") if best else "")
    return dom
DOM = _dominant_groups()
CO = np.array([v.co[:] for v in me.vertices])
H_C = np.array(head[:])
_hd = np.linalg.norm((CO - (H_C + np.array([0, 0, 0.11]))) * np.array([1, 1, 0.85]), axis=1)
_head_dom = np.array([d in ("J_Bip_C_Head", "J_Bip_C_Neck") for d in DOM])
TAILS = {}
for sd, sgn in (("L", 1), ("R", -1)):
    m_ = _head_dom & (CO[:, 0] * sgn > 0.105) & (CO[:, 2] > neck.z + 0.05) & (_hd > 0.13)
    idx = np.where(m_)[0]
    if len(idx) < 50:
        continue
    pts = CO[idx]
    # the tail grows out of the head: root = point nearest the head centre, axis = PCA of the cluster
    c = pts.mean(0)
    u = np.linalg.svd(pts - c, full_matrices=False)[2][0]
    root = pts[np.argmin(_hd[idx])]
    if np.dot(c - root, u) < 0:
        u = -u
    t = (pts - root) @ u
    TAILS[sd] = (idx, root, u, float(t.max()))
print("V2 hair tails", {k: (len(v[0]), round(v[3], 3)) for k, v in TAILS.items()})

hipz = ARM.data.bones["J_Bip_C_Hips"].head_local.z
WAIST = hipz + 0.10
_lower = np.array([d in ("J_Bip_C_Hips", "J_Bip_C_Spine", "J_Bip_L_UpperLeg", "J_Bip_R_UpperLeg",
                         "J_Bip_L_LowerLeg", "J_Bip_R_LowerLeg") for d in DOM])
def _leg_dist(p):
    sd = "L" if p[0] > 0 else "R"
    ax = leg_axis(sd, p[2])
    return math.hypot(p[0] - ax.x, p[1] - ax.y)
skirt_c = [i for i in np.where(_lower & (CO[:, 2] < WAIST) & (CO[:, 2] > 0.35))[0]
           if _leg_dist(CO[i]) > 0.085 or CO[i][2] > hipz - 0.02]
skirt_c = np.array(skirt_c, int)
HEM = float(CO[skirt_c, 2].min()) if len(skirt_c) else hipz - 0.3
print("V2 skirt verts", len(skirt_c), "waist", round(WAIST, 3), "hem", round(HEM, 3))

bpy.context.view_layer.objects.active = ARM
bpy.ops.object.mode_set(mode="EDIT")
eb = ARM.data.edit_bones
CHAINS = {}
for sd, (idx, root, u, L) in TAILS.items():
    parent, chain = eb["J_Bip_C_Head"], []
    for k in range(3):
        b = eb.new(f"J_Sec_Hair_{sd}_{k}")
        b.head = Vector(root + u * L * k / 3)
        b.tail = Vector(root + u * L * (k + 1) / 3)
        b.parent, b.use_connect = parent, k > 0
        parent = b
        chain.append(b.name)
    CHAINS[f"hair_{sd}"] = chain
NS = 8
for i in range(NS):
    a = 2 * math.pi * i / NS
    rx, ry = math.sin(a), -math.cos(a)
    ring = CO[skirt_c] if len(skirt_c) else np.zeros((1, 3))
    def rad(z):
        sel = ring[np.abs(ring[:, 2] - z) < 0.02]
        return float(np.percentile(np.hypot(sel[:, 0], sel[:, 1]), 80)) if len(sel) > 10 else 0.15
    parent, chain = eb["J_Bip_C_Hips"], []
    zs = (WAIST, WAIST - (WAIST - HEM) * 0.45, HEM)
    for s in range(2):
        b = eb.new(f"J_Sec_Skirt{i:02d}_{s}")
        r0, r1 = rad(zs[s]) * 0.9, rad(zs[s + 1]) * 0.95
        b.head = Vector((rx * r0, ry * r0, zs[s]))
        b.tail = Vector((rx * r1, ry * r1, zs[s + 1]))
        b.parent, b.use_connect = parent, s > 0
        parent = b
        chain.append(b.name)
    CHAINS[f"skirt{i}"] = chain
bpy.ops.object.mode_set(mode="OBJECT")

def _vg(name):
    return BODY.vertex_groups.get(name) or BODY.vertex_groups.new(name=name)
def _reassign(vi, weights):
    for g in list(me.vertices[vi].groups):
        BODY.vertex_groups[g.group].remove([vi])
    for n, w in weights.items():
        if w > 1e-4:
            _vg(n).add([vi], w, "REPLACE")
for sd, (idx, root, u, L) in TAILS.items():
    ch = CHAINS[f"hair_{sd}"]
    for vi in idx:
        t = float(np.dot(CO[vi] - root, u)) / max(L, 1e-4)
        if t < 0.12:
            continue                                       # roots stay on the head
        f = min(2.999, max(0.0, t * 3 - 0.5))
        k = int(f)
        w1 = f - k
        wh = max(0.0, 1 - (t - 0.12) / 0.15)
        ws = {"J_Bip_C_Head": wh}
        ws[ch[k]] = (1 - w1) * (1 - wh)
        if k + 1 < 3:
            ws[ch[k + 1]] = w1 * (1 - wh)
        _reassign(int(vi), ws)
for vi in skirt_c:
    p = CO[vi]
    t = max(0.0, min(1.0, (WAIST - p[2]) / max(1e-3, WAIST - HEM)))
    a = (math.atan2(p[0], -p[1]) / (2 * math.pi)) % 1.0 * NS
    i0, f = int(a) % NS, a - int(a)
    seg = 0 if t < 0.45 else 1
    wh = max(0.0, 1 - t * 3.5)
    ws = {"J_Bip_C_Hips": wh}
    for ci, cw in ((i0, 1 - f), ((i0 + 1) % NS, f)):
        ws[CHAINS[f"skirt{ci}"][seg]] = ws.get(CHAINS[f"skirt{ci}"][seg], 0) + cw * (1 - wh)
    _reassign(int(vi), ws)

sb = ext.spring_bone1
def _collider(bone, r, off=(0, 0, 0)):
    c = sb.add_collider(bpy.context, ARM)
    c.node.bone_name = bone
    c.shape.sphere.radius = r
    try:
        c.shape.sphere.offset = off
    except Exception:
        pass
    g = sb.add_collider_group()
    g.vrm_name = bone
    g.add_collider().collider_uuid = c.uuid
    return g
CG_HEAD = _collider("J_Bip_C_Head", 0.11, (0, 0, 0.1))
CG_BODY = [_collider("J_Bip_C_Hips", 0.13), _collider("J_Bip_L_UpperLeg", 0.085, (0, 0, -0.12)),
           _collider("J_Bip_R_UpperLeg", 0.085, (0, 0, -0.12)), _collider("J_Bip_C_UpperChest", 0.12)]
for name, ch in CHAINS.items():
    sp = sb.add_spring()
    sp.vrm_name = name
    hair = name.startswith("hair")
    for b in ch:
        j = sp.add_joint()
        j.node.bone_name = b
        j.stiffness, j.gravity_power, j.drag_force, j.hit_radius = ((0.9, 0.35, 0.4, 0.02) if hair else (1.6, 0.3, 0.55, 0.02))
    for g in ([CG_HEAD] + CG_BODY[3:] if hair else CG_BODY[:3]):
        sp.add_collider_group().collider_group_uuid = g.uuid
print("V2 springs", {k: len(v) for k, v in CHAINS.items()})

# ---------------------------------------------------------------- toon variant (MToon) when TENTARI_TOON=1
if TOON:
    for m in {s.material for o in bpy.data.objects if o.type == "MESH" for s in o.material_slots if s.material}:
        b = next((n for n in m.node_tree.nodes if n.type == "BSDF_PRINCIPLED"), None)
        img = b.inputs["Base Color"].links[0].from_node.image if b and b.inputs["Base Color"].links else None
        ext_m = m.vrm_addon_extension.mtoon1
        ext_m.enabled = True
        if img:
            ext_m.pbr_metallic_roughness.base_color_texture.index.source = img
        mt = ext_m.extensions.vrmc_materials_mtoon
        if img:
            mt.shade_multiply_texture.index.source = img
        try:
            ext_m.emissive_factor = (0.0, 0.0, 0.0)            # Blender emission defaults would wash everything out
            ext_m.pbr_metallic_roughness.base_color_factor = (1.0, 1.0, 1.0, 1.0)
        except Exception as e:
            print("V2 toon warn", e)
        mt.shade_color_factor = (0.72, 0.64, 0.82)
        mt.shading_toony_factor = 0.92
        mt.shading_shift_factor = -0.1
        mt.parametric_rim_color_factor = (0.16, 0.05, 0.22)
        mt.parametric_rim_fresnel_power_factor = 5.0
        mt.parametric_rim_lift_factor = 0.05                   # addon default lifts rim colour over the whole body
        mt.rim_lighting_mix_factor = 0.5
        mt.outline_width_mode = "worldCoordinates"
        mt.outline_width_factor = 0.0012
        mt.outline_color_factor = (0.07, 0.02, 0.10)
        ext_m.double_sided = True
    print("V2 toon materials", [m.name for m in bpy.data.materials if m.vrm_addon_extension.mtoon1.enabled])

# ---------------------------------------------------------------- meta + export
meta = ext.vrm1.meta
meta.vrm_name = "Tentari v2 (toon)" if TOON else "Tentari v2"
meta.version = "2.0"
meta.authors.clear()
meta.authors.add().value = "grim (Tentari OC)"
meta.authors.add().value = "mesh: generated with Tripo AI (tripo3d.ai)"
meta.copyright_information = "Tentari (c) grim. Mesh/texture generated with Tripo AI under the account owner's Tripo terms."
meta.allow_excessively_sexual_usage = False
meta.allow_excessively_violent_usage = False
bpy.ops.object.select_all(action="DESELECT")
_co = np.array([v.co[:] for v in me.vertices])
_sl = _co[np.abs(_co[:, 2] - 0.15) < 0.01]
print("V2 dbg slice", np.round(np.sort(_sl[:, 0])[::max(1, len(_sl) // 12)], 3), "mods", [m.type for m in BODY.modifiers],
      "pose", ARM.data.pose_position)
print("V2 export", bpy.ops.export_scene.vrm(filepath=OUT))
