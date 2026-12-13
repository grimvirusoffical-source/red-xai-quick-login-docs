# Tentari v2 (Tripo) pipeline

1. `TRIPO_API_KEY=... python3 tripo_client.py base.json base` (text_to_model v3.1, detailed geometry + texture, PBR; barefoot)
2. rig: `{"type":"animate_rig","original_model_task_id":"<base task id>","model_version":"v2.5-20260210","rig_type":"biped","spec":"mixamo","out_format":"glb"}` -> `rig_model.glb`
3. `boots.json`, `socks.json` (footwear meshes; the sock mesh came with mannequin legs, so socks are now built from the leg surface instead)
4. `blender -b --python ../build_tentari_v2.py -- <dir with rig_model.glb, boots_pbr_model.glb> Tentari_v2.vrm`

The key is read from the environment and never printed. Generated assets fall under the account holder's Tripo terms.
