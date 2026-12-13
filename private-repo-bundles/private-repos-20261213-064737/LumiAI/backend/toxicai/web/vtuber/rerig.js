// "Upload model to re-rig": load GLB/GLTF/VRM/FBX/OBJ in the browser and prepare it for Tripo's humanoid rigger:
//  - bake any existing skin/pose to a static mesh (Tripo re-rigs static meshes; old bones are dropped)
//  - drop lines/points/empty/hidden meshes, morph targets and old skin attributes
//  - upright (a model lying along Z is stood up), optional 90/180° turn so she faces +Z
//  - scale to 1.7 m, centre on X/Z, feet on y = 0
//  - merge meshes that share a material, decimate if the whole thing is over the triangle budget
//  - export one GLB (+ a preview PNG from the viewer) and post it to /api/vtuber/library/rerig
import * as THREE from "three";
import { GLTFLoader } from "three/addons/loaders/GLTFLoader.js";
import { FBXLoader } from "three/addons/loaders/FBXLoader.js";
import { OBJLoader } from "three/addons/loaders/OBJLoader.js";
import { GLTFExporter } from "three/addons/exporters/GLTFExporter.js";
import { SimplifyModifier } from "three/addons/modifiers/SimplifyModifier.js";
import * as BGU from "three/addons/utils/BufferGeometryUtils.js";

export const ACCEPT = ".glb,.gltf,.vrm,.fbx,.obj";
export const TRI_BUDGET = 200000;
const TARGET_H = 1.7;

export async function loadAny(file) {
  const ext = (file.name.split(".").pop() || "").toLowerCase();
  const url = URL.createObjectURL(file);
  try {
    if (ext === "glb" || ext === "gltf" || ext === "vrm") { const g = await new GLTFLoader().loadAsync(url); return g.scene; }
    if (ext === "fbx") return await new FBXLoader().loadAsync(url);
    if (ext === "obj") return await new OBJLoader().loadAsync(url);
    throw new Error("use GLB, GLTF, VRM, FBX or OBJ");
  } finally { URL.revokeObjectURL(url); }
}

function stdMaterial(m) {
  if (!m) return new THREE.MeshStandardMaterial({ color: 0xcccccc });
  if (m.isMeshStandardMaterial || m.isMeshBasicMaterial) return m;
  const s = new THREE.MeshStandardMaterial({ color: m.color ? m.color.clone() : 0xcccccc, map: m.map || null,
    transparent: !!m.transparent, opacity: m.opacity ?? 1, side: m.side ?? THREE.FrontSide, alphaTest: m.alphaTest || 0 });
  s.name = m.name; return s;
}

// world-space static copy of every visible triangle mesh (skin baked at its current pose)
function bake(root) {
  root.updateMatrixWorld(true);
  const parts = [], v = new THREE.Vector3();
  const stats = { meshes: 0, skinned: 0, dropped: 0 };
  root.traverse(o => {
    if (!o.isMesh || !o.geometry || !o.geometry.attributes.position) { if (o.isLine || o.isPoints) stats.dropped++; return; }
    if (!o.visible) { stats.dropped++; return; }
    let g = o.geometry.clone();
    for (const k of Object.keys(g.attributes)) if (!["position", "normal", "uv", "color"].includes(k)) g.deleteAttribute(k);
    g.morphAttributes = {};
    const pos = g.attributes.position;
    if (o.isSkinnedMesh) {
      stats.skinned++;
      o.skeleton && o.skeleton.update();
      for (let i = 0; i < pos.count; i++) { v.fromBufferAttribute(o.geometry.attributes.position, i); o.applyBoneTransform(i, v); v.applyMatrix4(o.matrixWorld); pos.setXYZ(i, v.x, v.y, v.z); }
    } else g.applyMatrix4(o.matrixWorld);
    let bad = false;
    for (let i = 0; i < pos.array.length; i++) if (!Number.isFinite(pos.array[i])) { bad = true; break; }
    if (bad || pos.count < 3) { stats.dropped++; return; }
    g.computeVertexNormals();
    const mats = Array.isArray(o.material) ? o.material : [o.material];
    if (Array.isArray(o.material) && g.groups.length) {
      const ni = g.index ? g.toNonIndexed() : g;                       // split multi-material meshes per group
      g.groups.forEach(gr => {
        const sub = new THREE.BufferGeometry();
        for (const [k, a] of Object.entries(ni.attributes)) {
          const end = Math.min(a.count, gr.start + (Number.isFinite(gr.count) ? gr.count : a.count));
          sub.setAttribute(k, new THREE.BufferAttribute(a.array.slice(gr.start * a.itemSize, end * a.itemSize), a.itemSize, a.normalized));
        }
        if (sub.attributes.position && sub.attributes.position.count >= 3) parts.push({ g: sub, mat: stdMaterial(mats[gr.materialIndex]) });
      });
    } else parts.push({ g, mat: stdMaterial(mats[0]) });
    stats.meshes++;
  });
  return { parts, stats };
}

export function prepare(root, { turn = 0 } = {}) {
  const { parts, stats } = bake(root);
  if (!parts.length) throw new Error("no usable mesh in that file");
  const out = new THREE.Group(); out.name = "rerig";
  // merge per material (only when attribute sets match)
  const byMat = new Map();
  for (const p of parts) { const k = p.mat.uuid; if (!byMat.has(k)) byMat.set(k, []); byMat.get(k).push(p); }
  for (const [, list] of byMat) {
    const geos = list.map(p => { const g = p.g; g.clearGroups(); return g.index ? g.toNonIndexed() : g; });
    const keys = JSON.stringify(Object.keys(geos[0].attributes).sort());
    const same = geos.every(g => JSON.stringify(Object.keys(g.attributes).sort()) === keys);
    const merged = same && geos.length > 1 ? BGU.mergeGeometries(geos, false) : null;
    (merged ? [merged] : geos).forEach(g => out.add(new THREE.Mesh(g, list[0].mat)));
  }
  // orientation: stand up a model lying along Z; then optional turn so she faces +Z
  let box = new THREE.Box3().setFromObject(out), size = box.getSize(new THREE.Vector3());
  if (size.z > size.y * 1.2 && size.z >= size.x) out.rotation.x = -Math.PI / 2;
  else if (size.x > size.y * 1.6) out.rotation.z = Math.PI / 2;        // lying sideways (T-pose span is ~= height, so 1.6x)
  out.rotation.y = THREE.MathUtils.degToRad(turn || 0);
  out.updateMatrixWorld(true);
  box = new THREE.Box3().setFromObject(out); size = box.getSize(new THREE.Vector3());
  const k = TARGET_H / Math.max(1e-6, size.y);
  out.scale.setScalar(k); out.updateMatrixWorld(true);
  box = new THREE.Box3().setFromObject(out);
  const c = box.getCenter(new THREE.Vector3());
  out.position.set(-c.x, -box.min.y, -c.z); out.updateMatrixWorld(true);
  // bake the transform into the vertices so the exported GLB is clean (identity nodes)
  const final = new THREE.Group(); final.name = "LumiRerig";
  out.children.forEach(m => { const g = m.geometry.clone(); g.applyMatrix4(m.matrixWorld); const n = new THREE.Mesh(g, m.material); n.name = m.material.name || "mesh"; final.add(n); });
  let tris = 0; final.traverse(o => { if (o.isMesh) tris += (o.geometry.index ? o.geometry.index.count : o.geometry.attributes.position.count) / 3; });
  stats.trisBefore = Math.round(tris);
  if (tris > TRI_BUDGET) {                                                 // decimate the heavy meshes proportionally
    const mod = new SimplifyModifier(), ratio = TRI_BUDGET / tris;
    final.children.forEach(m => {
      const n = m.geometry.attributes.position.count; if (n < 3000) return;
      try { const g = mod.modify(BGU.mergeVertices(m.geometry.deleteAttribute("normal") || m.geometry), Math.floor(n * (1 - ratio))); g.computeVertexNormals(); m.geometry.dispose(); m.geometry = g; } catch (e) { console.warn("decimate", e); }
    });
    tris = 0; final.traverse(o => { if (o.isMesh) tris += (o.geometry.index ? o.geometry.index.count : o.geometry.attributes.position.count) / 3; });
  }
  stats.tris = Math.round(tris); stats.parts = final.children.length; stats.height = TARGET_H;
  return { object: final, stats };
}

export async function toGLB(obj) {
  const buf = await new GLTFExporter().parseAsync(obj, { binary: true, onlyVisible: true });
  return new Blob([buf], { type: "model/gltf-binary" });
}
