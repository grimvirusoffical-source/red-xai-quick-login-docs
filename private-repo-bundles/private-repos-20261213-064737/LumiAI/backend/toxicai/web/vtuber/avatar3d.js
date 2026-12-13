// Shared 3D avatar for LumiAI Reviews: the circular face bubble (upper body / full body) and the full-page looks
// viewer. VRM (three-vrm) or rigged Tripo GLB. Idle blink + breath, expressions, simple lip flap while she talks.
// Feet are pinned to the floor every frame (lowest foot/toe bone, else a robust vertex percentile - never a stray
// vertex at the origin), and the camera aims at her chest/face instead of the empty space under her.
import * as THREE from "three";
import { GLTFLoader } from "three/addons/loaders/GLTFLoader.js";
import { VRMLoaderPlugin, VRMUtils } from "@pixiv/three-vrm";
import { attachViewport, animateBackground } from "./viewport.js";
import { createMotion, HAND_POSES, MOOD_MOTION } from "./motion.js";

export const EXPRESSIONS = ["happy", "angry", "sad", "relaxed", "surprised", "fun"];
const FOOT_BONES = ["leftToes", "rightToes", "leftFoot", "rightFoot"];

export function robustFloor(root, pct = 0.004) {
  // lowest Y of the mesh ignoring outliers: take the pct-quantile of world-space vertex heights
  const ys = [];
  const v = new THREE.Vector3();
  root.updateMatrixWorld(true);
  root.traverse(o => {
    if (!o.isMesh || !o.geometry || !o.geometry.attributes.position) return;
    const pos = o.geometry.attributes.position, step = Math.max(1, Math.floor(pos.count / 4000));
    for (let i = 0; i < pos.count; i += step) { v.fromBufferAttribute(pos, i).applyMatrix4(o.matrixWorld); ys.push(v.y); }
  });
  if (!ys.length) return 0;
  ys.sort((a, b) => a - b);
  return ys[Math.floor(ys.length * pct)];
}

export function createAvatar(canvas, opts = {}) {   // canvas is replaced by cleanup()
  const o = Object.assign({ framing: "upper", interactive: false, bubble: false, viewport: null, controlsParent: null }, opts);
  let renderer, scene, camera, key, rim, pivot, floor = null, ro = null;
  function build() {
    renderer = new THREE.WebGLRenderer({ canvas, alpha: true, antialias: true, preserveDrawingBuffer: true });
    renderer.setPixelRatio(Math.min(2, window.devicePixelRatio || 1));
    renderer.setClearColor(0x000000, 0);
    renderer.outputColorSpace = THREE.SRGBColorSpace;
    scene = new THREE.Scene();
    camera = new THREE.PerspectiveCamera(o.bubble ? 24 : 30, 1, 0.03, 400);   // far: zoomed way out + backgrounds never clip
    key = new THREE.DirectionalLight(0xffffff, Math.PI * 0.9); key.position.set(0.7, 1.8, 2.2);
    rim = new THREE.DirectionalLight(0xb070ff, 1.2); rim.position.set(-1.5, 1.4, -1.8);
    scene.add(key, rim, new THREE.AmbientLight(0xffffff, 0.65));
    pivot = new THREE.Group(); pivot.name = "lumi-pivot"; scene.add(pivot);
    floor = null;
    if (o.interactive) {
      floor = new THREE.Mesh(new THREE.CircleGeometry(0.9, 48), new THREE.MeshBasicMaterial({ color: 0x2a1236, transparent: true, opacity: 0.55 }));
      floor.rotation.x = -Math.PI / 2; floor.name = "lumi-floor"; scene.add(floor);
    }
    if (ro) ro.disconnect();
    ro = new ResizeObserver(size); ro.observe(canvas); size();
  }
  const st = { vrm: null, root: null, mixer: null, height: 1.5, yaw: 0, pitch: 0.05, zoom: 1, panX: 0, panY: 0, blinkT: 2, blink: 0,
    expr: "neutral", exprW: 0, target: 0, talkUntil: 0, t: 0, footBones: [], spine: [], floorY: 0, kind: "full",
    url: null, clips: [], action: null, animOn: false, rest: false, loop: true, speed: 1, props: [] };

  function size() {
    const w = canvas.clientWidth || canvas.width, h = canvas.clientHeight || canvas.height;
    renderer.setSize(w, h, false); camera.aspect = w / Math.max(1, h); camera.updateProjectionMatrix();
  }
  build();

  const _hw = new THREE.Vector3();
  function placeCamera() {
    // aim at her actual head bone every frame (face + chest for the bubble, chest for full body) - never the floor
    let headY = st.height * 0.92;
    if (st.head) { st.head.getWorldPosition(_hw); headY = _hw.y; }
    const upper = o.framing === "upper" || st.kind === "upper";
    const vis = upper ? 0.62 : headY * 1.25;                    // metres of her visible vertically
    const ty = upper ? headY - 0.12 : headY * 0.56;
    const fov = THREE.MathUtils.degToRad(camera.fov);
    const dist = (vis / 2) / Math.tan(fov / 2) / st.zoom;
    const yaw = st.yaw, pitch = st.pitch;
    // pan offsets move the camera target (never the model) so her feet stay pinned to the floor
    const tx = Math.cos(yaw) * st.panX, tz = -Math.sin(yaw) * st.panX, tyy = ty + st.panY;
    camera.position.set(tx + Math.sin(yaw) * Math.cos(pitch) * dist, tyy + Math.sin(pitch) * dist, tz + Math.cos(yaw) * Math.cos(pitch) * dist);
    camera.lookAt(tx, tyy, tz); st.dist = dist; st.tgt = [tx, tyy, tz];
  }

  function pinFeet() {
    let minY = Infinity;
    const w = new THREE.Vector3();
    if (st.footBones.length) {
      st.root.updateMatrixWorld(true);
      st.footBones.forEach(b => { b.getWorldPosition(w); minY = Math.min(minY, w.y); });
      const ankle = st.height * 0.035;                 // bones sit above the sole
      pivot.position.y -= (minY - ankle);
    } else if (st.kind !== "upper") {
      pivot.position.y = -st.floorY;
    }
  }

  // Rest-pose correction: rotate each upper arm so it hangs down (slightly out) instead of a T/A-pose.
  // Done in world space from the bone -> child direction, so it works whatever the rig's bone axes are.
  function armsDownFix(root) {
    root.updateMatrixWorld(true);
    const out = [], down = new THREE.Vector3(), a = new THREE.Vector3(), b = new THREE.Vector3();
    const qW = new THREE.Quaternion(), qP = new THREE.Quaternion(), qd = new THREE.Quaternion();
    root.traverse(x => {
      if (!x.isBone || !/(upper.?arm|arm.?upper|^(mixamorig:?)?(left|right)arm$|^[lr][_.]?arm$|_arm_?[lr]?$)/i.test(x.name) || /fore|lower|hand|twist/i.test(x.name)) return;
      const kids = x.children.filter(c => c.isBone);
      const child = kids.find(c => /fore|lower|elbow/i.test(c.name)) || kids.filter(c => !/twist/i.test(c.name))[0] || kids[0];
      if (!child) return;
      x.getWorldPosition(a); child.getWorldPosition(b);
      const dir = b.clone().sub(a); if (dir.length() < 1e-6) return; dir.normalize();
      const hz = Math.hypot(dir.x, dir.z);
      if (hz < 0.5) return;                                  // already hanging (not a T/A-pose arm)
      // down, a little outward along the arm's horizontal direction (works whichever way the model faces)
      down.set(dir.x / hz * 0.22, -1, dir.z / hz * 0.22).normalize();
      qd.setFromUnitVectors(dir, down);                       // world-space delta
      x.getWorldQuaternion(qW); (x.parent ? x.parent.getWorldQuaternion(qP) : qP.identity());
      const q0 = x.quaternion.clone();
      const qc = qP.clone().invert().multiply(qd).multiply(qW);
      out.push({ bone: x, q0, qc });
    });
    return out;
  }
  function applyArmFix() {
    if (!st.armFix || !st.armFix.length) return;
    for (const f of st.armFix) f.bone.quaternion.copy(st.rest ? f.q0 : f.qc);
  }

  async function load(url, kind = "full") {
    const gltf = await new GLTFLoader().register(p => new VRMLoaderPlugin(p)).loadAsync(url);
    if (st.root) { stopAnim(); pivot.remove(st.root); disposeTree(st.root); st.root = null; st.vrm = null; }
    if (st.mixer) { st.mixer.stopAllAction(); st.mixer = null; }
    st.kind = kind; st.url = url; st.rest = false;
    const vrm = gltf.userData.vrm || null;
    const root = vrm ? vrm.scene : gltf.scene;
    if (vrm) {
      VRMUtils.removeUnnecessaryVertices(gltf.scene);
      if (vrm.meta && vrm.meta.metaVersion === "0") VRMUtils.rotateVRM0(vrm);
      const h = vrm.humanoid, n = b => h.getNormalizedBoneNode(b);
      [["leftUpperArm", -1.2], ["rightUpperArm", 1.2]].forEach(([b, z]) => { const x = n(b); if (x) x.rotation.z = z; });
      st.footBones = FOOT_BONES.map(b => h.getRawBoneNode(b)).filter(Boolean);
      st.spine = ["spine", "chest", "neck", "head"].map(n);
    } else {
      st.footBones = []; st.spine = [];
      root.traverse(x => {
        if (!x.isBone) return;
        if (/(toe|foot|ankle)/i.test(x.name)) st.footBones.push(x);
        if (/(spine|chest|neck|head)$/i.test(x.name) || /^(spine|chest|neck|head)/i.test(x.name)) st.spine.push(x);
      });
    }
    st.mixer = new THREE.AnimationMixer(root);
    st.modelClips = gltf.animations || [];
    st.armFix = vrm ? [] : armsDownFix(root);               // rigged GLB/FBX in T/A-pose: idle with arms relaxed
    st.motion = createMotion(root, { vrm, armFix: st.armFix });   // mocap + mood motion + finger poses (rest captured now)
    st.motion.loadLibrary().catch(() => {});
    root.traverse(x => { x.frustumCulled = false; });
    pivot.position.set(0, 0, 0); pivot.add(root);
    root.updateMatrixWorld(true);
    // height: head bone if we have one, else robust bbox
    let head = vrm ? vrm.humanoid.getRawBoneNode("head") : null;
    if (!head) root.traverse(x => { if (!head && x.isBone && /head/i.test(x.name)) head = x; });
    st.floorY = robustFloor(root);
    const top = robustFloor(root, 0.996);
    if (head) { const w = new THREE.Vector3(); head.getWorldPosition(w); st.height = Math.max(0.3, (w.y - st.floorY) * 1.08); }
    else st.height = Math.max(0.3, top - st.floorY);
    // centre horizontally
    const box = new THREE.Box3().setFromObject(root), c = box.getCenter(new THREE.Vector3());
    root.position.x -= c.x; root.position.z -= c.z;
    st.root = root; st.vrm = vrm; st.head = head;
    if (vrm && vrm.lookAt) vrm.lookAt.target = camera;          // eyes follow the camera = she looks at the viewer (incl. a locked view)
    st.clips = [...st.modelClips.map(c => ({ name: c.name || "clip", source: "model", clip: c })),
                ...builtinClips().map(c => ({ name: c.name, source: "lumi", clip: c }))];
    if (!vrm && st.modelClips.length) { const idle = st.modelClips.find(a => /idle/i.test(a.name)) || st.modelClips[0]; play(idle.name || "clip"); }
    pinFeet(); placeCamera();
    reattachProps();
    return { height: st.height, vrm: !!vrm, footBones: st.footBones.length };
  }

  function setExpression(name, w = 0.8) { st.expr = name; st.target = name === "neutral" ? 0 : w; }
  function talk(seconds) { st.talkUntil = performance.now() + seconds * 1000; if (st.motion) st.motion.talk(seconds); }
  function setFraming(f) { o.framing = f; placeCamera(); }

  let last = performance.now();
  function tick(now) {
    const dt = Math.min(0.05, (now - last) / 1000); last = now; st.t += dt;
    if (st.root) {
      const br = Math.sin(st.t * 1.6);                                 // breath ~15/min
      const proc = !st.animOn && !st.rest;          // procedural idle only when no clip / rest pose is showing
      const mo = st.motion && !st.rest ? st.motion : null;
      if (!st.animOn && !(mo && mo.playing)) applyArmFix();   // idle: arms down (T-pose button shows the raw rest pose)
      if (st.mixer && st.animOn) st.mixer.update(dt * st.speed);
      if (mo && !st.animOn) mo.update(dt * st.speed);
      if (st.vrm) {
        const [spine, chest, neck, head] = st.spine;
        if (proc && spine) spine.rotation.x = 0.012 * br;
        if (proc && chest) chest.rotation.x = 0.02 * br;
        if (proc && head) { head.rotation.y = Math.sin(st.t * 0.31) * 0.06; head.rotation.x = Math.sin(st.t * 0.23) * 0.03; }
        const em = st.vrm.expressionManager;
        if (em) {
          st.blinkT -= dt;
          if (st.blinkT <= 0 && st.blink <= 0) { st.blink = 0.13; st.blinkT = 1.4 + Math.random() * 4; }
          let b = 0; if (st.blink > 0) { st.blink -= dt; b = Math.sin(Math.max(0, st.blink) / 0.13 * Math.PI); }
          st.exprW += (st.target - st.exprW) * Math.min(1, dt * 6);
          EXPRESSIONS.forEach(e => em.setValue(e, e === st.expr ? st.exprW : 0));
          em.setValue("blink", b);
          const talking = performance.now() < st.talkUntil;
          em.setValue("aa", talking ? 0.25 + 0.35 * Math.abs(Math.sin(st.t * 13)) : 0);
        }
        st.vrm.update(dt);
      } else {
        if (proc) st.spine.forEach((b, i) => { b.rotation.x = (b.userData.rx0 ??= b.rotation.x) + 0.01 * br / (i + 1); });
      }
      if (!st.rest) pinFeet();
    }
    placeCamera();
    if (!Number.isFinite(camera.position.x + camera.position.y + camera.position.z)) { rig.reset(); placeCamera(); }
    if (vp) animateBackground(vp.background, st.t);
    if (!st.paused) renderer.render(scene, camera);
    requestAnimationFrame(tick);
  }
  requestAnimationFrame(tick);

  // rotate / pan / zoom + persisted camera and 3D background (per viewport, e.g. "looks"; bubble = "bubble")
  const rig = {
    rotate(dx, dy) { st.yaw -= dx * 0.01; st.pitch = Math.max(-0.4, Math.min(0.9, st.pitch + dy * 0.005)); },
    pan(dx, dy) { const k = (st.dist || 2) * 0.0016; st.panX -= dx * k; st.panY = Math.max(-2, Math.min(2, st.panY + dy * k)); },
    zoom(f) { st.zoom = Math.max(0.1, Math.min(6, st.zoom * f)); },   // 0.1 = ~4x further out than before
    reset() { st.yaw = 0; st.pitch = 0.05; st.zoom = 1; st.panX = 0; st.panY = 0; },
    get() { return { yaw: st.yaw, pitch: st.pitch, zoom: st.zoom, target: [st.panX, st.panY, 0], model_yaw: 0,
      world_position: camera.position.toArray(), world_target: st.tgt || [0, 1, 0], distance: st.dist || 2 }; },
    // global lock from Looks: same angle + direction + zoom; the bubble keeps its own circle framing (no pan) so her face stays centred
    setLocked(c) { ["yaw", "pitch", "zoom"].forEach(k => { if (typeof c[k] === "number") st[k] = c[k]; });
      if (o.bubble) { st.panX = 0; st.panY = 0; st.zoom = Math.max(0.6, Math.min(2.5, st.zoom)); }
      else if (c.target) { st.panX = c.target[0]; st.panY = c.target[1]; } },
    focus() {                                                   // frame her bounding box, centred (keeps yaw/pitch)
      if (!st.root) return false;
      const box = finiteBox(st.root); if (!box) return false;
      const c = box.getCenter(new THREE.Vector3()), sz = box.getSize(new THREE.Vector3());
      let headY = st.height * 0.92; if (st.head) { st.head.getWorldPosition(_hw); headY = _hw.y; }
      const upper = o.framing === "upper" || st.kind === "upper";
      const vis = upper ? 0.62 : headY * 1.25, ty = upper ? headY - 0.12 : headY * 0.56;
      const need = Math.max(sz.y, sz.x / Math.max(0.3, camera.aspect)) * 1.12;
      st.zoom = Math.max(0.1, Math.min(6, vis / Math.max(0.05, need)));
      st.panX = c.x; st.panY = Math.max(-2, Math.min(2, c.y - ty));
      return true;
    },
    set(c) { ["yaw", "pitch", "zoom"].forEach(k => { if (typeof c[k] === "number") st[k] = c[k]; }); if (c.target) { st.panX = c.target[0]; st.panY = c.target[1]; } },
  };
  if (o.bubble && !o.viewport) o.viewport = "bubble";
  const vp = o.viewport ? attachViewport({ name: o.viewport, canvas, scene, renderer, rig, interactive: o.interactive,
    controlsParent: o.controlsParent, controlsStyle: "left:12px;right:12px;bottom:10px", background: o.background ?? !o.bubble, persist: o.persistViewport ?? true, lockSource: o.viewport === "looks" }) : null;

  async function stills(post) {
    // one PNG per expression for the MP4 composer's face bubble
    const out = {};
    for (const e of ["neutral", ...EXPRESSIONS]) {
      setExpression(e, 1); st.exprW = e === "neutral" ? 0 : 1;
      if (st.vrm && st.vrm.expressionManager) { EXPRESSIONS.forEach(x => st.vrm.expressionManager.setValue(x, x === e ? 1 : 0)); st.vrm.update(0); }
      renderer.render(scene, camera);
      out[e] = await new Promise(r => canvas.toBlob(r, "image/png"));
      if (post && out[e]) { const fd = new FormData(); fd.append("image", out[e], e + ".png"); await fetch(`/api/vtuber/review/avatar?expression=${e}`, { method: "POST", body: fd }).catch(() => {}); }
    }
    setExpression("neutral");
    return out;
  }

  // ---------------- helpers: disposal, safe bbox ----------------
  function disposeTree(root) {
    root.traverse(x => {
      if (x.geometry) x.geometry.dispose();
      const ms = x.material ? (Array.isArray(x.material) ? x.material : [x.material]) : [];
      ms.forEach(m => { for (const k in m) { const v = m[k]; if (v && v.isTexture) v.dispose(); } m.dispose(); });
      if (x.skeleton && x.skeleton.boneTexture) x.skeleton.boneTexture.dispose();
    });
  }
  function finiteBox(root) {
    const box = new THREE.Box3(), v = new THREE.Vector3(); root.updateMatrixWorld(true);
    root.traverse(m => {
      if (!m.isMesh || !m.geometry || !m.geometry.attributes.position || m.userData.prop) return;
      const p = m.geometry.attributes.position, step = Math.max(1, Math.floor(p.count / 3000));
      for (let i = 0; i < p.count; i += step) { v.fromBufferAttribute(p, i); if (m.isSkinnedMesh) m.applyBoneTransform(i, v); v.applyMatrix4(m.matrixWorld); if (Number.isFinite(v.x + v.y + v.z)) box.expandByPoint(v); }
    });
    return box.isEmpty() ? null : box;
  }

  // ---------------- animation player ----------------
  function boneOf(name) {
    if (st.vrm) return st.vrm.humanoid.getNormalizedBoneNode(name);
    const rx = { hips: /hips?$|pelvis/i, spine: /spine1?$|^spine/i, chest: /chest|spine2/i, neck: /neck/i, head: /head$/i,
      leftUpperArm: /(left|l_|_l$|\.l$|^l).*(upperarm|arm$)|leftarm$/i, rightUpperArm: /(right|r_|_r$|\.r$|^r).*(upperarm|arm$)|rightarm$/i,
      leftLowerArm: /(left|l_|^l).*(forearm|lowerarm)/i, rightLowerArm: /(right|r_|^r).*(forearm|lowerarm)/i }[name];
    let hit = null; if (st.root && rx) st.root.traverse(x => { if (!hit && x.isBone && rx.test(x.name)) hit = x; });
    return hit;
  }
  function qTrack(bone, times, eulers) {
    if (!bone) return null;
    const base = st.vrm ? new THREE.Quaternion() : bone.quaternion.clone(), q = new THREE.Quaternion(), out = [];
    eulers.forEach(e => { q.setFromEuler(new THREE.Euler(e[0], e[1], e[2])); const r = base.clone().multiply(q); out.push(r.x, r.y, r.z, r.w); });
    return new THREE.QuaternionKeyframeTrack(bone.uuid + ".quaternion", times, out);
  }
  function clip(name, dur, spec) {
    const tracks = Object.entries(spec).map(([b, [t, e]]) => qTrack(boneOf(b), t, e)).filter(Boolean);
    return tracks.length ? new THREE.AnimationClip(name, dur, tracks) : null;
  }
  function builtinClips() {
    const A = st.vrm ? 1.2 : 0;                 // VRM arms rest in T-pose; Lumi's idle lowers them
    const T = [0, 1, 2, 3, 4];
    return [
      clip("Lumi: idle breathe", 4, { spine: [T, T.map(i => [0.015 * Math.sin(i * Math.PI / 2), 0, 0])], chest: [T, T.map(i => [0.025 * Math.sin(i * Math.PI / 2), 0, 0])],
        leftUpperArm: [[0, 4], [[0, 0, -A], [0, 0, -A]]], rightUpperArm: [[0, 4], [[0, 0, A], [0, 0, A]]] }),
      clip("Lumi: wave", 2, { leftUpperArm: [[0, 2], [[0, 0, -A], [0, 0, -A]]], rightUpperArm: [[0, 0.3, 1.7, 2], [[0, 0, A], [0, 0, -0.9], [0, 0, -0.9], [0, 0, A]]],
        rightLowerArm: [[0, 0.3, 0.6, 0.9, 1.2, 1.5, 1.8, 2], [[0, 0, 0], [0, 0, -0.6], [0, 0, -0.2], [0, 0, -0.6], [0, 0, -0.2], [0, 0, -0.6], [0, 0, 0], [0, 0, 0]]] }),
      clip("Lumi: nod", 1.2, { head: [[0, 0.3, 0.6, 0.9, 1.2], [[0, 0, 0], [0.25, 0, 0], [0, 0, 0], [0.2, 0, 0], [0, 0, 0]]],
        leftUpperArm: [[0, 1.2], [[0, 0, -A], [0, 0, -A]]], rightUpperArm: [[0, 1.2], [[0, 0, A], [0, 0, A]]] }),
      clip("Lumi: look around", 4, { head: [T, [[0, 0, 0], [0, 0.5, 0], [0, 0, 0], [0, -0.5, 0], [0, 0, 0]]], neck: [T, [[0, 0, 0], [0, 0.15, 0], [0, 0, 0], [0, -0.15, 0], [0, 0, 0]]],
        leftUpperArm: [[0, 4], [[0, 0, -A], [0, 0, -A]]], rightUpperArm: [[0, 4], [[0, 0, A], [0, 0, A]]] }),
      clip("Lumi: dance sway", 2, { hips: [[0, 0.5, 1, 1.5, 2], [[0, 0, 0], [0, 0, 0.08], [0, 0, 0], [0, 0, -0.08], [0, 0, 0]]],
        spine: [[0, 0.5, 1, 1.5, 2], [[0, 0, 0], [0, 0, -0.1], [0, 0, 0], [0, 0, 0.1], [0, 0, 0]]],
        leftUpperArm: [[0, 0.5, 1, 1.5, 2], [[0, 0, -A], [0, 0, -A + 0.5], [0, 0, -A], [0, 0, -A + 0.5], [0, 0, -A]]],
        rightUpperArm: [[0, 0.5, 1, 1.5, 2], [[0, 0, A], [0, 0, A - 0.5], [0, 0, A], [0, 0, A - 0.5], [0, 0, A]]] }),
    ].filter(Boolean);
  }
  function stopAnim() { if (st.mixer) st.mixer.stopAllAction(); st.action = null; st.animOn = false; if (st.motion && st.motion.playing) st.motion.stop(); }
  function play(name) {
    const mc = st.motion && st.motion.library.find(c => "🎥 " + c.name === name || c.id === name);
    if (mc) { stopAnim(); st.rest = false; st.current = "🎥 " + mc.name; st.motion.loop = st.loop; st.motion.playId(mc.id); return true; }
    const c = st.clips.find(x => x.name === name); if (!c || !st.mixer) return false;
    stopAnim(); st.rest = false;
    const a = st.mixer.clipAction(c.clip); a.setLoop(st.loop ? THREE.LoopRepeat : THREE.LoopOnce, Infinity); a.clampWhenFinished = true;
    a.reset().play(); st.action = a; st.animOn = true; st.current = name; return true;
  }
  function restPose() {
    stopAnim(); st.rest = true; st.current = null;
    if (st.vrm) st.vrm.humanoid.resetNormalizedPose();
    else st.root && st.root.traverse(x => { if (x.isSkinnedMesh && x.skeleton) x.skeleton.pose(); });
  }
  const anim = {
    list: () => [...st.clips.map(c => ({ name: c.name, source: c.source, duration: c.clip.duration })),
      ...((st.motion && st.motion.library) || []).map(c => ({ name: "🎥 " + c.name, source: "mocap", duration: c.frames / c.fps, tags: c.tags, mood: c.mood }))],
    /** mood-driven motion: picks a mocap clip + speed/posture/gesture rate/hand pose for her mood */
    mood: m => st.motion ? st.motion.setMood(m) : null,
    hand: (pose, side) => st.motion ? st.motion.handPose(pose, side) : false,
    handPoses: Object.keys(HAND_POSES), moods: Object.keys(MOOD_MOTION),
    get fingers() { return st.motion ? { has: st.motion.hasFingers, bones: Object.fromEntries(["left", "right"].map(s => [s, Object.fromEntries(Object.entries(st.motion.fingers[s]).map(([f, c]) => [f, c.filter(Boolean).length]))])) } : null; },
    play, rest: restPose, stop() { stopAnim(); st.current = null; },
    pause(on) { if (st.action) st.action.paused = on === undefined ? !st.action.paused : !!on; },
    setLoop(on) { st.loop = !!on; if (st.action) st.action.setLoop(on ? THREE.LoopRepeat : THREE.LoopOnce, Infinity); },
    setSpeed(x) { st.speed = Math.max(0.05, Math.min(4, +x || 1)); },
    seek(t) { if (!st.action) return; st.action.time = Math.max(0, Math.min(st.action.getClip().duration, t)); st.mixer.update(0); },
    get state() { const a = st.action, mo = st.motion; if (mo && mo.playing) return { current: st.current, rest: false, playing: true, paused: false, time: mo.t, duration: mo.clip ? mo.clip.frames / mo.clip.fps : 0, loop: st.loop, speed: st.speed, mood: mo.mood, source: "mocap" };
      return { current: st.current || null, rest: st.rest, playing: !!a && !a.paused && a.isRunning(),
      paused: !!a && a.paused, time: a ? a.time : 0, duration: a ? a.getClip().duration : 0, loop: st.loop, speed: st.speed }; },
  };

  // ---------------- props: smart placement, bone attachment ----------------
  const _v = new THREE.Vector3();
  function bodyBox() { return (st.root && finiteBox(st.root)) || new THREE.Box3(new THREE.Vector3(-0.3, 0, -0.15), new THREE.Vector3(0.3, st.height, 0.15)); }
  function handBone(side) {
    const n = side === "left" ? "leftHand" : "rightHand";
    if (st.vrm) return st.vrm.humanoid.getRawBoneNode(n);
    const rx = side === "left" ? /(left|l_|_l$|\.l$|^l).*hand$|lefthand$/i : /(right|r_|_r$|\.r$|^r).*hand$|righthand$/i;
    let hit = null; st.root && st.root.traverse(x => { if (!hit && x.isBone && rx.test(x.name)) hit = x; }); return hit;
  }
  function slotBone(slot, side) { return slot === "held" ? handBone(side) : (slot === "head" || slot === "face") ? st.head : null; }
  function objHeight(obj) { obj.updateMatrixWorld(true); const b = new THREE.Box3().setFromObject(obj); return b.isEmpty() ? 1 : Math.max(1e-4, b.getSize(_v).y); }
  // apply one prop's saved state (position/rotation/scale are in its parent's space; parent = bone or scene)
  function applyItem(it) {
    const obj = it.obj; if (!obj) return;
    const bone = it.slot === "held" || it.slot === "head" || it.slot === "face" ? slotBone(it.slot, it.side) : null;
    const parent = bone || scene;
    if (obj.parent !== parent) parent.add(obj);
    obj.position.fromArray(it.position || [0, 0, 0]); obj.rotation.set(...(it.rotation || [0, 0, 0]));
    obj.scale.setScalar(it.scale || 1); obj.updateMatrixWorld(true);
  }
  // first placement: real-world size relative to her height (she's ~1.6 m), logical position for the slot
  function smartPlace(it, meta) {
    const obj = it.obj, bb = bodyBox(), h = Math.max(0.3, bb.max.y - bb.min.y), k = h / 1.6;
    obj.position.set(0, 0, 0); obj.rotation.set(0, 0, 0); obj.scale.setScalar(1); scene.add(obj);
    const want = (it.height_m || meta.height_m || 0.5) * k, s = want / objHeight(obj);
    it.scale = s; it.rotation = [0, 0, 0];
    placeSlot(it, it.slot || meta.slot || "beside", it.side || "right");
  }
  function placeSlot(it, slot, side) {
    const obj = it.obj, bb = bodyBox(), w = bb.max.x - bb.min.x, h = bb.max.y - bb.min.y;
    it.slot = slot; it.side = side;
    obj.scale.setScalar(it.scale || 1);
    const bone = slotBone(slot, side);
    if (bone && (slot === "held" || slot === "head" || slot === "face")) {
      // world target -> bone-local position; scale compensates the bone's world scale
      bone.updateMatrixWorld(true);
      const bp = bone.getWorldPosition(new THREE.Vector3()), bs = bone.getWorldScale(new THREE.Vector3()).x || 1;
      const lift = slot === "head" ? h * 0.06 : 0, fwd = slot === "face" ? h * 0.06 : slot === "held" ? h * 0.02 : 0;
      const tgt = new THREE.Vector3(bp.x, bp.y + lift, bp.z + fwd);
      it.position = bone.worldToLocal(tgt.clone()).toArray(); it.scale = (it.scale || 1) / bs;
      it.bone = bone.name;
    } else {
      const sx = side === "left" ? -1 : 1, oh = objHeight(obj);
      const pos = { floor: [sx * (w * 0.5 + 0.25), 0, 0.25], beside: [sx * (w * 0.5 + 0.35), 0, 0], front: [0, 0, 0.6],
        behind: [0, 0, -0.6], background: [0, 0, -4], back_worn: [0, h * 0.55, -0.12] }[slot] || [sx * (w * 0.5 + 0.35), 0, 0];
      if (slot === "back_worn") pos[1] -= oh / 2;
      it.position = pos; it.bone = null;
    }
    applyItem(it);
    if (!(slot === "held" || slot === "head" || slot === "face" || slot === "back_worn")) {   // rest its base on the floor
      obj.updateMatrixWorld(true); const b = new THREE.Box3().setFromObject(obj);
      if (!b.isEmpty()) { obj.position.y -= b.min.y; it.position = obj.position.toArray(); }
    }
  }
  function reattachProps() { st.props.forEach(applyItem); }
  async function loadProp(it) {
    const g = await new GLTFLoader().loadAsync(`/api/vtuber/props/${it.prop}/model`);
    const obj = g.scene; obj.name = "prop:" + it.prop; obj.traverse(x => { x.userData.prop = true; x.frustumCulled = false; });
    it.obj = obj; return obj;
  }
  const props = {
    get items() { return st.props; },
    async add(meta) {                                   // meta from POST /api/vtuber/props
      const it = { prop: meta.id, uid: Math.random().toString(36).slice(2, 10), name: meta.name, height_m: meta.height_m, slot: meta.slot };
      await loadProp(it); smartPlace(it, meta); st.props.push(it); return it;
    },
    async restore(items) {
      st.props.forEach(p => { if (p.obj) { p.obj.removeFromParent(); disposeTree(p.obj); } }); st.props = [];
      for (const s of items || []) { const it = { ...s }; try { await loadProp(it); applyItem(it); st.props.push(it); } catch (e) { console.warn("prop", e); } }
    },
    serialize: () => st.props.map(({ obj, height_m, ...rest }) => rest),
    remove(it) { it.obj && (it.obj.removeFromParent(), disposeTree(it.obj)); st.props = st.props.filter(p => p !== it); },
    // one action from /api/vtuber/scene/command
    apply(it, a) {
      const obj = it.obj; if (!obj) return;
      if (a.op === "scale") { it.scale = a.absolute ? (it.scale || 1) * a.factor / (it.userScale || 1) : (it.scale || 1) * a.factor; if (a.absolute) it.userScale = a.factor; }
      else if (a.op === "size") { const cur = objHeight(obj); it.scale = (it.scale || 1) * (a.height_m * (bodyBox().getSize(_v).y / 1.6)) / cur; }
      else if (a.op === "rotate") { const r = it.rotation || [0, 0, 0], i = { x: 0, y: 1, z: 2 }[a.axis] ?? 1; r[i] += THREE.MathUtils.degToRad(a.deg || 90); it.rotation = r; }
      else if (a.op === "move") {
        const i = { x: 0, y: 1, z: 2 }[a.axis] ?? 0;
        if (obj.parent && obj.parent !== scene) {            // attached: move in world metres, convert to bone space
          const wp = obj.getWorldPosition(new THREE.Vector3()); wp.setComponent(i, wp.getComponent(i) + a.metres);
          it.position = obj.parent.worldToLocal(wp).toArray();
        } else { const p = it.position || [0, 0, 0]; p[i] += a.metres; it.position = p; }
      }
      else if (a.op === "attach" || a.op === "place") {
        const sc = it.scale || 1, ws = obj.getWorldScale(new THREE.Vector3()).x || sc;
        it.scale = ws; obj.removeFromParent(); scene.add(obj); obj.scale.setScalar(ws);
        placeSlot(it, a.slot, a.side || it.side || "right"); return;
      }
      else if (a.op === "reset") { const meta = { height_m: it.height_m, slot: it.slot }; smartPlace(it, meta); return; }
      applyItem(it);
    },
  };

  // ---------------- clean up workspace: rebuild GL + scene, reload the model from disk ----------------
  async function cleanup(step = () => {}) {
    const url = st.url, kind = st.kind, saved = props.serialize(), cam = rig.get(), expr = st.expr;
    st.paused = true;
    step("Stopping animations and detaching props", 10);
    stopAnim();
    st.props.forEach(p => { if (p.obj) { p.obj.removeFromParent(); disposeTree(p.obj); } }); st.props = [];
    step("Freeing GPU memory (geometry, textures, shaders)", 25);
    scene.traverse(x => { if (x !== scene) {} }); disposeTree(scene);
    try { renderer.renderLists.dispose(); renderer.dispose(); renderer.forceContextLoss(); } catch (e) {}
    step("Rebuilding renderer, scene, lights and camera", 45);
    const fresh = canvas.cloneNode(false); canvas.replaceWith(fresh); canvas = fresh;
    st.root = null; st.vrm = null; st.head = null; st.mixer = null; st.clips = []; st.rest = false;
    build();
    if (vp && vp.rebind) vp.rebind({ canvas, scene, renderer });
    st.paused = false;
    step("Reloading the model from disk", 60);
    if (url) await load(url + (url.includes("?") ? "&" : "?") + "fresh=" + Date.now(), kind);
    st.url = url;
    step("Restoring props, camera and lock", 90);
    await props.restore(saved);
    if (!(vp && vp.locked)) rig.set(cam);
    setExpression(expr === "neutral" ? "neutral" : expr);
    return { info: renderer.info.memory };
  }

  // evil mode: red eyes (eye/iris materials glow red) + red rim light; off restores the originals
  let evilLight = null; const evilMats = new Map();
  function setEvil(on) {
    if (on && !evilLight) { evilLight = new THREE.PointLight(0xff1030, 3.0, 6); evilLight.position.set(0, 1.6, -0.8); scene.add(evilLight); }
    if (evilLight) evilLight.visible = !!on;
    if (!st.root) return;
    st.root.traverse(o => {
      if (!o.isMesh) return;
      for (const m of [].concat(o.material || [])) {
        if (!/eye|iris|pupil/i.test((m.name || "") + " " + (o.name || "")) || !m.emissive) continue;
        if (!evilMats.has(m)) evilMats.set(m, { c: m.emissive.clone(), i: m.emissiveIntensity });
        const o0 = evilMats.get(m);
        if (on) { m.emissive.setRGB(1, 0.05, 0.1); m.emissiveIntensity = 1.6; } else { m.emissive.copy(o0.c); m.emissiveIntensity = o0.i; }
      }
    });
  }
  return { load, setExpression, setEvil, talk, setFraming, stills, state: st, rig, viewport: vp, anim, props, cleanup,
    focus: () => vp && vp.handlers.focus ? vp.handlers.focus() : rig.focus(),
    get scene() { return scene; }, get renderer() { return renderer; }, get canvas() { return canvas; },
    get yaw() { return st.yaw; }, set yaw(v) { st.yaw = v; } };
}

export function lookUrl(look) { return look.file.startsWith("ui/") || look.file.startsWith("api/") ? "/" + look.file : look.file; }
