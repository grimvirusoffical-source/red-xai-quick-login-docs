# Tentari character pipeline

* `build_tentari.py`: headless Blender script that turns the pixiv VRM1 sample (VRM Public License 1.0, modification
  and redistribution allowed) into Tentari: porcelain skin, heterochromia (left eye black, right eye purple),
  black hair with purple tips plus Toga-style messy double buns and loose strands, a gothic black and purple outfit
  with a bat print, a choker, piercings (brow ring, nose stud, ear studs and hoops, painted snake bites), forearm
  and face tattoos, nails painted alternating black and purple, a stitched-shut mouth painted on the deforming
  lip/face UVs, and three footwear meshes (`Footwear_Boots`, `Footwear_Socks`, or neither for bare feet). She is
  scaled to about 1.50 m and keeps adult proportions. Every variant is fully clothed.
* `render_previews.mjs`: renders the PNG previews through the real `/vtuber` page (three.js + three-vrm) in headless
  Chrome (SwiftShader WebGL).

```
curl -LO https://raw.githubusercontent.com/vrm-c/vrm-specification/master/samples/VRM1_Constraint_Twist_Sample/vrm/VRM1_Constraint_Twist_Sample.vrm
blender -b --python scripts/character/build_tentari.py -- VRM1_Constraint_Twist_Sample.vrm backend/toxicai/web/vtuber/models/Tentari.vrm
node scripts/character/render_previews.mjs http://127.0.0.1:7860 dist/previews
```
