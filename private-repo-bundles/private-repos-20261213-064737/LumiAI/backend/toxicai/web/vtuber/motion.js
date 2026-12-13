// Lumi's motion layer for rigged GLB/VRM avatars:
//  - humanoid bone map (Tripo L_Upperarm…, Mixamo LeftArm…, VRM normalized bones), incl. fingers
//  - mocap clips (CMU, world-space retarget: target = F·Δ·F⁻¹·restWorld, local = parentWorld⁻¹·target), crossfades
//  - mood-driven selection: clip tags, playback speed, posture (lean/head tilt), talking-gesture rate synced to speech
//  - finger poses (relaxed, fist, point, peace, wave) with per-joint curl blending
import * as THREE from "three";

export const HUMANOID = ["hips", "spine", "chest", "upperChest", "neck", "head",
  "leftShoulder", "leftUpperArm", "leftLowerArm", "leftHand", "rightShoulder", "rightUpperArm", "rightLowerArm", "rightHand",
  "leftUpperLeg", "leftLowerLeg", "leftFoot", "rightUpperLeg", "rightLowerLeg", "rightFoot"];
const RX = {
  hips: /^(hip|hips|pelvis|mixamorig:?hips)$/i, spine: /^(waist|spine|mixamorig:?spine)$/i, chest: /^(spine0?1|chest|mixamorig:?spine1)$/i,
  upperChest: /^(spine0?2|upperchest|mixamorig:?spine2)$/i, neck: /^(neck|necktwist0?1|mixamorig:?neck)$/i, head: /^(head|mixamorig:?head)$/i,
  leftShoulder: /^(l_clavicle|leftshoulder|mixamorig:?leftshoulder|shoulder\.l)$/i, rightShoulder: /^(r_clavicle|rightshoulder|mixamorig:?rightshoulder|shoulder\.r)$/i,
  leftUpperArm: /^(l_upperarm|leftarm|leftupperarm|mixamorig:?leftarm|upper_arm\.l)$/i, rightUpperArm: /^(r_upperarm|rightarm|rightupperarm|mixamorig:?rightarm|upper_arm\.r)$/i,
  leftLowerArm: /^(l_forearm|leftforearm|leftlowerarm|mixamorig:?leftforearm|forearm\.l)$/i, rightLowerArm: /^(r_forearm|rightforearm|rightlowerarm|mixamorig:?rightforearm|forearm\.r)$/i,
  leftHand: /^(l_hand|lefthand|mixamorig:?lefthand|hand\.l)$/i, rightHand: /^(r_hand|righthand|mixamorig:?righthand|hand\.r)$/i,
  leftUpperLeg: /^(l_thigh|leftupleg|leftupperleg|mixamorig:?leftupleg|thigh\.l)$/i, rightUpperLeg: /^(r_thigh|rightupleg|rightupperleg|mixamorig:?rightupleg|thigh\.r)$/i,
  leftLowerLeg: /^(l_calf|leftleg|leftlowerleg|mixamorig:?leftleg|shin\.l)$/i, rightLowerLeg: /^(r_calf|rightleg|rightlowerleg|mixamorig:?rightleg|shin\.r)$/i,
  leftFoot: /^(l_foot|leftfoot|mixamorig:?leftfoot|foot\.l)$/i, rightFoot: /^(r_foot|rightfoot|mixamorig:?rightfoot|foot\.r)$/i,
};
const FINGERS = ["Thumb", "Index", "Middle", "Ring", "Little"];
// finger bones: our finger-rig names (L_Index1), Mixamo (LeftHandIndex1), VRM (leftIndexProximal) - pinky = Little
function fingerRx(side, f, j) {
  const S = side === "left" ? "L" : "R", Side = side === "left" ? "Left" : "Right", alt = f === "Little" ? "(Little|Pinky)" : f;
  const vrmJ = f === "Thumb" ? ["Metacarpal", "Proximal", "Distal"][j - 1] : ["Proximal", "Intermediate", "Distal"][j - 1];
  return new RegExp(`^(${S}_${alt}${j}|(mixamorig:?)?${Side}Hand${alt}${j}|${side}${alt}${vrmJ})$`, "i");
}

// hand poses: per finger [proximal, middle, distal] curl in radians (+ thumb), spread per finger
export const HAND_POSES = {
  relaxed: { Thumb: [0.2, 0.25, 0.2], Index: [0.25, 0.3, 0.2], Middle: [0.3, 0.35, 0.25], Ring: [0.35, 0.4, 0.3], Little: [0.4, 0.45, 0.35] },
  fist: { Thumb: [0.6, 0.7, 0.6], Index: [1.45, 1.6, 1.1], Middle: [1.5, 1.6, 1.1], Ring: [1.5, 1.6, 1.1], Little: [1.5, 1.6, 1.1] },
  point: { Thumb: [0.6, 0.7, 0.6], Index: [0.02, 0.02, 0.02], Middle: [1.5, 1.6, 1.1], Ring: [1.5, 1.6, 1.1], Little: [1.5, 1.6, 1.1] },
  peace: { Thumb: [0.6, 0.7, 0.6], Index: [0.02, 0.02, 0.02], Middle: [0.02, 0.02, 0.02], Ring: [1.5, 1.6, 1.1], Little: [1.5, 1.6, 1.1], spread: { Index: -0.22, Middle: 0.22 } },
  wave: { Thumb: [0.05, 0.05, 0.05], Index: [0.05, 0.05, 0.03], Middle: [0.05, 0.05, 0.03], Ring: [0.06, 0.06, 0.04], Little: [0.08, 0.08, 0.05], spread: { Index: -0.12, Ring: 0.1, Little: 0.2 } },
};

// her moods (mood.py) + chat expressions -> motion moods
const MOOD_ALIAS = { giddy: "excited", mischievous: "playful", curious: "thinking", eerie: "thinking", sulky: "sad", irritated: "angry",
  sleepy: "bored", fun: "playful", relaxed: "neutral", neutral: "neutral", happy: "happy", sad: "sad", angry: "angry", surprised: "surprised",
  excited: "excited", bored: "bored", thinking: "thinking", playful: "playful", flirty: "playful" };
export const MOOD_MOTION = {   // clip tags (preference order), speed, talking gestures per second, lean (+fwd), head tilt, hand pose
  happy:     { tags: ["happy", "greet", "wave", "dance"], speed: 1.05, gesture: 0.9, lean: 0.03, tilt: 0.06, hand: "relaxed", energy: 0.8 },
  excited:   { tags: ["jump", "cheer", "dance", "happy"], speed: 1.2, gesture: 1.5, lean: 0.05, tilt: 0.04, hand: "wave", energy: 1.0 },
  sad:       { tags: ["sad"], speed: 0.8, gesture: 0.3, lean: 0.12, tilt: -0.1, hand: "relaxed", energy: 0.3 },
  angry:     { tags: ["angry"], speed: 1.1, gesture: 1.2, lean: 0.08, tilt: -0.04, hand: "fist", energy: 0.9 },
  bored:     { tags: ["stretch", "idle", "shrug"], speed: 0.75, gesture: 0.25, lean: -0.04, tilt: 0.1, hand: "relaxed", energy: 0.2 },
  thinking:  { tags: ["think", "talk", "idle"], speed: 0.9, gesture: 0.5, lean: 0.02, tilt: 0.12, hand: "point", energy: 0.4 },
  playful:   { tags: ["playful", "laugh", "dance", "wave"], speed: 1.1, gesture: 1.1, lean: 0.0, tilt: 0.14, hand: "peace", energy: 0.8 },
  surprised: { tags: ["surprise"], speed: 1.15, gesture: 0.6, lean: -0.08, tilt: 0.0, hand: "wave", energy: 0.9 },
  neutral:   { tags: ["idle", "talk"], speed: 1.0, gesture: 0.6, lean: 0.0, tilt: 0.03, hand: "relaxed", energy: 0.5 },
};
export const moodOf = m => MOOD_ALIAS[String(m || "").toLowerCase()] || "neutral";

export function createMotion(root, { vrm = null, armFix = [] } = {}) {
  const bones = {}, rest = {}, fingers = { left: {}, right: {} };
  const qa = new THREE.Quaternion(), qb = new THREE.Quaternion(), qc = new THREE.Quaternion(), v1 = new THREE.Vector3(), v2 = new THREE.Vector3();
  if (vrm) HUMANOID.forEach(h => { const b = vrm.humanoid.getNormalizedBoneNode(h); if (b) bones[h] = b; });
  else root.traverse(x => { if (!x.isBone) return; for (const h of HUMANOID) if (!bones[h] && RX[h].test(x.name)) bones[h] = x; });
  root.traverse(x => {
    if (!x.isBone) return;
    for (const side of ["left", "right"]) for (const f of FINGERS) for (let j = 1; j <= 3; j++) if (fingerRx(side, f, j).test(x.name)) (fingers[side][f] ||= [])[j - 1] = x;
  });
  if (vrm) for (const side of ["left", "right"]) for (const f of FINGERS) {
    const names = f === "Thumb" ? ["Metacarpal", "Proximal", "Distal"] : ["Proximal", "Intermediate", "Distal"];
    names.forEach((n, j) => { const b = vrm.humanoid.getNormalizedBoneNode(side + f + n); if (b) (fingers[side][f] ||= [])[j] = b; });
  }
  root.updateMatrixWorld(true);
  const depth = b => { let d = 0; for (let p = b.parent; p; p = p.parent) d++; return d; };
  const order = Object.keys(bones).sort((a, b) => depth(bones[a]) - depth(bones[b]));
  for (const h of order) rest[h] = { local: bones[h].quaternion.clone(), world: bones[h].getWorldQuaternion(new THREE.Quaternion()) };
  // facing: canonical clips face +Z with left = +X  ->  F maps that frame onto the model's
  let F = new THREE.Quaternion();
  if (bones.leftUpperArm && bones.rightUpperArm) {
    const l = bones.leftUpperArm.getWorldPosition(new THREE.Vector3()).sub(bones.rightUpperArm.getWorldPosition(new THREE.Vector3()));
    l.y = 0; if (l.lengthSq() > 1e-8) { l.normalize(); F.setFromUnitVectors(new THREE.Vector3(1, 0, 0), l); }
  }
  const Finv = F.clone().invert();
  // finger rest + curl axes (world: finger direction × down, so + curls toward the palm in a palms-down T-pose)
  const fingerRest = new Map();
  for (const side of ["left", "right"]) for (const [f, chain] of Object.entries(fingers[side])) chain.forEach((b, j) => {
    if (!b) return;
    const next = chain[j + 1] || b.children.find(c => c.isBone);
    const p = b.getWorldPosition(new THREE.Vector3());
    const dir = next ? next.getWorldPosition(new THREE.Vector3()).sub(p) : (j ? p.clone().sub(chain[j - 1].getWorldPosition(new THREE.Vector3())) : new THREE.Vector3(side === "left" ? 1 : -1, 0, 0));
    dir.normalize();
    let axis = new THREE.Vector3().crossVectors(dir, new THREE.Vector3(0, -1, 0));
    if (f === "Thumb") axis = new THREE.Vector3().crossVectors(dir, new THREE.Vector3(0, -1, 0)).add(dir.clone().multiplyScalar(0.3));
    if (axis.lengthSq() < 1e-6) axis.set(0, 0, 1);
    axis.normalize();
    const spreadAxis = new THREE.Vector3(0, 1, 0);
    const wq = b.getWorldQuaternion(new THREE.Quaternion()).invert();
    fingerRest.set(b, { q0: b.quaternion.clone(), axis: axis.applyQuaternion(wq), spread: spreadAxis.applyQuaternion(b.getWorldQuaternion(new THREE.Quaternion()).invert()), cur: 0, sp: 0 });
  });
  const hasFingers = fingerRest.size > 0;

  const M = { clip: null, t: 0, speed: 1, w: 1, fade: 0.6, prev: null, mood: "neutral", moodCfg: MOOD_MOTION.neutral,
    hand: { left: "relaxed", right: "relaxed" }, talkUntil: 0, nextGesture: 0, gesture: null, playing: false, library: [], loop: true,
    bones, fingers, hasFingers, F };

  function sample(clip, h, t) {
    const tr = clip.rot[h]; if (!tr || !tr.length) return null;
    const x = (t * clip.fps) % clip.frames, i = Math.floor(x), k = x - i, a = tr[i], b = tr[(i + 1) % tr.length];
    qa.set(a[0], a[1], a[2], a[3]); qb.set(b[0], b[1], b[2], b[3]);
    return qc.slerpQuaternions(qa, qb, k);
  }
  function snapshot() { const s = {}; for (const h of order) s[h] = bones[h].quaternion.clone(); return s; }
  function play(clip, { fade = 0.6, speed } = {}) {
    M.prev = M.playing ? snapshot() : null; M.clip = clip; M.t = 0; M.w = M.prev ? 0 : 1; M.fade = fade; M.playing = true;
    if (speed) M.speed = speed;
    for (const f of armFix) f.bone.quaternion.copy(f.q0);          // mocap drives the arms from the true rest pose
  }
  function stop() { M.playing = false; M.clip = null; for (const h of order) bones[h].quaternion.copy(rest[h].local); }
  const dW = new THREE.Quaternion(), tgt = new THREE.Quaternion(), pw = new THREE.Quaternion();
  function applyClip(dt) {
    const c = M.clip; if (!c) return;
    M.t += dt * M.speed * (M.moodCfg.speed || 1);
    if (!M.loop && M.t * c.fps >= c.frames - 1) { M.t = (c.frames - 1) / c.fps; }
    M.w = Math.min(1, M.w + dt / Math.max(0.05, M.fade));
    for (const h of order) {
      const b = bones[h], d = sample(c, h, M.t);
      if (!d) continue;
      dW.copy(F).multiply(d).multiply(Finv);                   // canonical -> model facing
      tgt.copy(dW).multiply(rest[h].world);
      if (b.parent) b.parent.getWorldQuaternion(pw); else pw.identity();
      const local = pw.invert().multiply(tgt);
      if (M.prev && M.w < 1) b.quaternion.slerpQuaternions(M.prev[h] || rest[h].local, local, M.w); else b.quaternion.copy(local);
      b.updateMatrixWorld(true);
    }
  }
  // additive: posture by mood + talking gestures (beats on the arms, synced to her speech window)
  const ax = new THREE.Vector3(), qd = new THREE.Quaternion();
  function addWorld(b, axis, angle) {
    if (!b) return;
    b.getWorldQuaternion(qa); qd.setFromAxisAngle(axis, angle);
    const target = qd.multiply(qa);
    if (b.parent) b.parent.getWorldQuaternion(pw); else pw.identity();
    b.quaternion.copy(pw.invert().multiply(target)); b.updateMatrixWorld(true);
  }
  function posture(t) {
    const m = M.moodCfg, side = new THREE.Vector3(1, 0, 0).applyQuaternion(F), fwd = new THREE.Vector3(0, 0, 1).applyQuaternion(F);
    addWorld(bones.chest || bones.spine, side, m.lean || 0);
    addWorld(bones.head, fwd, (m.tilt || 0) * Math.sin(t * 0.4));
  }
  function gestures(now, dt) {
    const m = M.moodCfg, talking = now < M.talkUntil;
    if (talking && !M.gesture && now > M.nextGesture) {
      const arm = Math.random() < 0.5 ? "right" : "left";
      M.gesture = { arm, t: 0, dur: 0.5 + Math.random() * 0.5, amp: 0.25 + 0.35 * (m.energy || 0.5) };
      M.nextGesture = now + 1000 / Math.max(0.1, m.gesture) * (0.6 + Math.random() * 0.8);
    }
    const g = M.gesture; if (!g) return;
    g.t += dt; const k = Math.sin(Math.min(1, g.t / g.dur) * Math.PI);
    const fwd = new THREE.Vector3(0, 0, 1).applyQuaternion(F), side = new THREE.Vector3(g.arm === "left" ? 1 : -1, 0, 0).applyQuaternion(F);
    ax.crossVectors(new THREE.Vector3(0, 1, 0), fwd).normalize();
    addWorld(bones[g.arm + "UpperArm"], side.clone().cross(new THREE.Vector3(0, 1, 0)).normalize(), -g.amp * 0.6 * k);   // lift forward
    addWorld(bones[g.arm + "LowerArm"], side.clone().cross(new THREE.Vector3(0, 1, 0)).normalize(), -g.amp * 0.9 * k);   // bend elbow
    if (g.t >= g.dur) M.gesture = null;
  }
  function fingersUpdate(dt) {
    if (!hasFingers) return;
    const k = Math.min(1, dt * 10);                                   // curl blending (≈100 ms)
    for (const side of ["left", "right"]) {
      const pose = HAND_POSES[M.hand[side]] || HAND_POSES.relaxed;
      for (const [f, chain] of Object.entries(fingers[side])) chain.forEach((b, j) => {
        const r = b && fingerRest.get(b); if (!r) return;
        r.cur += (((pose[f] || [0, 0, 0])[j] || 0) - r.cur) * k;
        r.sp += ((j === 0 ? ((pose.spread || {})[f] || 0) * (side === "left" ? 1 : -1) : 0) - r.sp) * k;
        qa.setFromAxisAngle(r.axis, r.cur); qb.setFromAxisAngle(r.spread, r.sp);
        b.quaternion.copy(r.q0).multiply(qb).multiply(qa);
      });
    }
  }
  function pick(tags) {
    for (const tag of tags) {
      const hits = M.library.filter(c => c.tags.includes(tag) && c.mood.includes(M.mood));
      const any = hits.length ? hits : M.library.filter(c => c.tags.includes(tag));
      if (any.length) return any[Math.floor(Math.random() * any.length)];
    }
    return null;
  }
  const cache = new Map();
  async function loadClip(id) {
    if (!cache.has(id)) cache.set(id, fetch(`/api/vtuber/motions/${encodeURIComponent(id)}`).then(r => r.ok ? r.json() : null));
    return cache.get(id);
  }
  return Object.assign(M, {
    play, stop, loadClip, pick,
    async loadLibrary() { try { const r = await fetch("/api/vtuber/motions"); M.library = r.ok ? (await r.json()).clips || [] : []; } catch { M.library = []; } return M.library; },
    async playId(id, opts) { const c = await loadClip(id); if (c) play(c, opts); return !!c; },
    /** mood from her brain/chat ("giddy", "happy", …): picks a matching clip, speed, posture, gestures, hand pose */
    async setMood(mood, { auto = true } = {}) {
      const m = moodOf(mood); if (m === M.mood && M.playing) return m;
      M.mood = m; M.moodCfg = MOOD_MOTION[m]; M.hand.left = M.hand.right = M.moodCfg.hand;
      if (auto && M.library.length) { const c = pick(M.moodCfg.tags); if (c) await M.playId(c.id, { fade: 0.8 }); }
      return m;
    },
    talk(seconds) { M.talkUntil = performance.now() + seconds * 1000; },
    handPose(name, side) { if (!HAND_POSES[name]) return false; if (!side || side === "left") M.hand.left = name; if (!side || side === "right") M.hand.right = name; return true; },
    update(dt, now = performance.now()) {
      if (M.playing) applyClip(dt);
      if (M.playing || M.talkUntil > now) { posture(now / 1000); gestures(now, dt); }
      fingersUpdate(dt);
    },
  });
}
