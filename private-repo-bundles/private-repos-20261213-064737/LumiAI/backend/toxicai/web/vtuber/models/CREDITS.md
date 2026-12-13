# Tentari.vrm

Tentari is grim's original character (adult woman, 23). This model is a programmatic modification of
**VRM1_Constraint_Twist_Sample** (c) 2022 pixiv Inc., from https://github.com/vrm-c/vrm-specification/tree/master/samples,
licensed under the **VRM Public License 1.0** (https://vrm.dev/licenses/1.0/). Its meta allows modification and
redistribution (`allowModificationRedistribution`) and commercial use; credit is not required, but given here anyway.

Rebuild: `blender -b --python scripts/character/build_tentari.py -- <VRM1_Constraint_Twist_Sample.vrm> <out.vrm>`
(Blender 4.2 + VRM Add-on for Blender 4.10.x + Pillow in Blender's Python).

## Tentari_v2.vrm
- Mesh, texture and auto-rig generated with Tripo AI (tripo3d.ai, text_to_model v3.1-20260211 + animate_rig v2.5-20260210)
  on grim's account; usage follows that account's Tripo terms. Boots mesh: Tripo text_to_model. Socks, face expression
  shape keys, eyelids, VRM conversion: scripts/character/build_tentari_v2.py. Character design: Tentari (c) grim.
