import * as THREE from 'three';
import { RoundedBoxGeometry } from 'three/addons/geometries/RoundedBoxGeometry.js';

export const GENDER_COLORS = {
  male: '#4a90d9',        // Sky blue
  female: '#e05a7a',      // Rose-red
  androgynous: '#8b6cc1', // Clean violet
  quadruped: '#2d6a4f',   // Dark green
};

export function getGenderDefaultColor(el) {
  if (!el) return GENDER_COLORS.male;
  const isQuad = el.skeletonType === 'quadruped' || ['quadruped', 'dog', 'horse', 'cat'].includes((el.subtype || '').toLowerCase());
  if (isQuad) return GENDER_COLORS.quadruped;
  const g = (el.gender || 'androgynous').toLowerCase();
  if (g === 'male') return GENDER_COLORS.male;
  if (g === 'female') return GENDER_COLORS.female;
  return GENDER_COLORS.androgynous;
}

export function formatExpressionBubble(expressionStr) {
  const s = String(expressionStr || '').trim().toLowerCase();
  if (!s) return 'neutral';
  if (s.includes('laugh')) return 'laughing';
  if (s.includes('smirk')) return 'smirk';
  if (s.includes('wink')) return 'wink';
  if (s.includes('happy') || s.includes('smile') || s.includes('smiling') || s.includes('warm')) return 'happy';
  if (s.includes('serene') || s.includes('peaceful') || s.includes('calm')) return 'peaceful';
  if (s.includes('fierce') || s.includes('determined')) return 'fierce';
  if (s.includes('intense') || s.includes('focused')) return 'focused';
  if (s.includes('enraged') || s.includes('angry') || s.includes('scream')) return 'angry';
  if (s.includes('sinister') || s.includes('wicked') || s.includes('evil')) return 'sinister';
  if (s.includes('stoic') || s.includes('serious')) return 'serious';
  if (s.includes('melanchol') || s.includes('sad') || s.includes('sorrow') || s.includes('cry')) return 'sad';
  if (s.includes('shock') || s.includes('surpris')) return 'surprised';
  if (s.includes('exhaust') || s.includes('weary') || s.includes('tired') || s.includes('sleepy')) return 'tired';
  if (s.includes('nervous') || s.includes('anxious')) return 'anxious';
  if (s.includes('scared') || s.includes('fear') || s.includes('afraid')) return 'scared';
  if (s.includes('shy') || s.includes('blush')) return 'shy';
  if (s.includes('neutral')) return 'neutral';
  const short = s.split(/[,;]/)[0].trim();
  return short.length > 22 ? short.slice(0, 21) + '…' : short;
}

function getReadableTextColor(hex) {
  const c = new THREE.Color(hex);
  const lum = 0.2126 * c.r + 0.7152 * c.g + 0.0722 * c.b;
  return lum > 0.45 ? '#111827' : '#ffffff';
}

function drawRoundedPill(ctx, cx, y, width, height, radius, fillStyle, strokeStyle) {
  const x = cx - width / 2;
  ctx.beginPath();
  ctx.moveTo(x + radius, y);
  ctx.arcTo(x + width, y, x + width, y + height, radius);
  ctx.arcTo(x + width, y + height, x, y + height, radius);
  ctx.arcTo(x, y + height, x, y, radius);
  ctx.arcTo(x, y, x + width, y, radius);
  ctx.closePath();
  ctx.fillStyle = fillStyle;
  ctx.fill();
  if (strokeStyle) {
    ctx.strokeStyle = strokeStyle;
    ctx.lineWidth = 3;
    ctx.stroke();
  }
}

function createCharacterBubbleStack() {
  const canvas = document.createElement('canvas');
  canvas.width = 512;
  canvas.height = 176;
  const ctx = canvas.getContext('2d');
  const tex = new THREE.CanvasTexture(canvas);
  tex.colorSpace = THREE.SRGBColorSpace;
  tex.minFilter = THREE.LinearFilter;
  const mat = new THREE.SpriteMaterial({
    map: tex,
    transparent: true,
    depthTest: false,
    depthWrite: false,
  });
  const sprite = new THREE.Sprite(mat);
  sprite.name = 'characterBubbleStack';
  sprite.renderOrder = 30;
  sprite.scale.set(1.12, 1.12 * (canvas.height / canvas.width), 1);

  return {
    sprite,
    update(topLabel, subLabel, colorHex) {
      ctx.clearRect(0, 0, canvas.width, canvas.height);
      const topText = String(topLabel || 'Person').trim();
      const subText = String(subLabel || 'NEUTRAL').trim().toUpperCase();
      const cx = canvas.width / 2;
      const fillTop = colorHex || GENDER_COLORS.male;

      // Top pill (gender/character color with high-contrast text)
      ctx.font = '800 40px system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
      const topW = Math.min(488, Math.max(180, ctx.measureText(topText).width + 64));
      drawRoundedPill(ctx, cx, 14, topW, 68, 34, fillTop, 'rgba(15, 23, 42, 0.30)');
      ctx.fillStyle = getReadableTextColor(fillTop);
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText(topText, cx, 48);

      // Bottom pill (crisp solid white with uppercase dark bold text)
      ctx.font = '800 32px system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
      const subW = Math.min(460, Math.max(150, ctx.measureText(subText).width + 58));
      drawRoundedPill(ctx, cx, 94, subW, 58, 29, '#ffffff', 'rgba(15, 23, 42, 0.28)');
      ctx.fillStyle = '#111827';
      ctx.fillText(subText, cx, 123);

      tex.needsUpdate = true;
    },
    dispose() {
      tex.dispose();
      mat.dispose();
    },
  };
}

export const PASTEL_PALETTE = [
  '#4a90d9', // Male blue
  '#e05a7a', // Female rose-red
  '#2d6a4f', // Animal dark green
  '#8b6cc1', // Violet
  '#d99b38', // Ochre
  '#3b9c9c', // Teal
  '#d96b43', // Coral orange
  '#6b8e4e', // Olive green
];

export const BIPED_JOINT_NAMES = [
  'hips',
  'torso',
  'neck',
  'head',
  'l_shoulder',
  'l_elbow',
  'r_shoulder',
  'r_elbow',
  'l_hip',
  'l_knee',
  'l_ankle',
  'r_hip',
  'r_knee',
  'r_ankle',
];

export const QUADRUPED_JOINT_NAMES = [
  'body',
  'neck',
  'head',
  'tail_base',
  'fl_shoulder',
  'fl_elbow',
  'fr_shoulder',
  'fr_elbow',
  'bl_hip',
  'bl_knee',
  'br_hip',
  'br_knee',
];

export const BODY_PART_TO_JOINT_BIPED = {
  head: 'head',
  face: 'head',
  eye: 'head',
  eyes: 'head',
  hair: 'head',
  neck: 'neck',
  torso: 'torso',
  chest: 'torso',
  back: 'torso',
  shoulder: 'l_shoulder',
  'left shoulder': 'l_shoulder',
  'right shoulder': 'r_shoulder',
  'left arm': 'l_shoulder',
  'right arm': 'r_shoulder',
  'left elbow': 'l_elbow',
  'right elbow': 'r_elbow',
  'left hand': 'l_hand',
  'right hand': 'r_hand',
  hand: 'r_hand',
  hips: 'hips',
  pelvis: 'hips',
  waist: 'hips',
  'left leg': 'l_hip',
  'right leg': 'r_hip',
  'left thigh': 'l_hip',
  'right thigh': 'r_hip',
  'left knee': 'l_knee',
  'right knee': 'r_knee',
  'left foot': 'l_ankle',
  'right foot': 'r_ankle',
};

export const BODY_PART_TO_JOINT_QUAD = {
  head: 'head',
  face: 'head',
  snout: 'head',
  neck: 'neck',
  body: 'body',
  torso: 'body',
  back: 'body',
  tail: 'tail_base',
  'front left leg': 'fl_shoulder',
  'front right leg': 'fr_shoulder',
  'back left leg': 'bl_hip',
  'back right leg': 'br_hip',
};

export function parsePhysicalHeightMeters(heightStr, fallbackCm = 170) {
  if (!heightStr || typeof heightStr !== 'string') return fallbackCm / 100;
  const s = heightStr.trim().toLowerCase();
  const mMatch = s.match(/^([0-9]+(?:[.,][0-9]+)?)\s*(?:m|meter|meters|metro|metros)\b/);
  if (mMatch) {
    const val = parseFloat(mMatch[1].replace(',', '.'));
    if (!Number.isNaN(val) && val >= 0.05 && val <= 6.0) return val;
  }
  const cmMatch = s.match(/([0-9]+(?:[.,][0-9]+)?)\s*(?:cm|centimeter|centimeters|centimetros)?/);
  if (cmMatch) {
    const val = parseFloat(cmMatch[1].replace(',', '.'));
    if (!Number.isNaN(val) && val > 0) {
      if (val < 3.5) return Math.max(0.10, Math.min(5.0, val));
      return Math.max(0.10, Math.min(5.0, val / 100));
    }
  }
  return fallbackCm / 100;
}

export function getDefaultHeightCmForElement(el) {
  if (!el) return 170;
  if (el.skeletonType === 'quadruped' || el.subtype === 'quadruped') {
    const sp = (el.species || '').toLowerCase();
    if (sp.includes('horse') || sp.includes('equine')) return 165;
    if (sp.includes('cat') || sp.includes('kitten')) return 38;
    if (sp.includes('wolf')) return 85;
    if (sp.includes('bear')) return 130;
    if (sp.includes('stag') || sp.includes('deer')) return 145;
    if (sp.includes('lion') || sp.includes('tiger')) return 110;
    if (sp.includes('dragon')) return 260;
    return 75;
  }
  const st = (el.stature || '').toLowerCase();
  if (st === 'dwarf') return 115;
  if (st === 'child') return 120;
  if (st === 'short') return 155;
  if (st === 'tall') return 195;
  if (st === 'giant') return 235;
  return 170;
}

function getBipedProportions(gender, stature) {
  const g = (gender || 'androgynous').toLowerCase();
  const s = (stature || 'average').toLowerCase();

  let torsoW = 0.215;
  let torsoD = 0.108;
  let torsoH = 0.275;
  let headR = 0.102;
  let hipSpacing = 0.062;
  let limbW = 0.044;
  let armW = 0.041;
  let legRatio = 0.455;

  if (g === 'male') {
    torsoW = 0.232;
    torsoD = 0.114;
    hipSpacing = 0.066;
    limbW = 0.047;
    armW = 0.044;
    headR = 0.098;
  } else if (g === 'female') {
    torsoW = 0.198;
    torsoD = 0.102;
    hipSpacing = 0.060;
    limbW = 0.041;
    armW = 0.036;
    headR = 0.099;
  }

  if (s === 'child') {
    headR = 0.132;
    torsoH = 0.265;
    torsoW = 0.22;
    legRatio = 0.39;
    limbW = 0.052;
    armW = 0.046;
  } else if (s === 'dwarf') {
    headR = 0.128;
    torsoH = 0.305;
    torsoW = 0.27;
    torsoD = 0.14;
    legRatio = 0.35;
    limbW = 0.062;
    armW = 0.052;
  }

  const footH = 0.032;
  const footLen = 0.088;
  const neckH = 0.034;
  const neckR = 0.024;
  const legTotal = legRatio - footH;
  const thighLen = legTotal * 0.52;
  const shinLen = legTotal * 0.48;
  const upperArmLen = torsoH * 0.54;
  const forearmLen = torsoH * 0.52;
  const handH = 0.048;

  return {
    torsoW,
    torsoD,
    torsoH,
    headR,
    hipSpacing,
    limbW,
    armW,
    footH,
    footLen,
    neckH,
    neckR,
    thighLen,
    shinLen,
    upperArmLen,
    forearmLen,
    handH,
    hipsRestY: legRatio,
  };
}

function getQuadrupedProportions(species) {
  const sp = (species || 'dog').toLowerCase();
  if (sp.includes('horse') || sp.includes('equine')) {
    return {
      bodyL: 1.08, bodyH: 0.30, bodyW: 0.30,
      legUpper: 0.31, legLower: 0.30, legW: 0.072,
      neckL: 0.36, neckAngle: -0.65, headR: 0.135, snoutL: 0.17,
      earH: 0.09, tailL: 0.38,
    };
  }
  if (sp.includes('cat') || sp.includes('kitten')) {
    return {
      bodyL: 0.96, bodyH: 0.25, bodyW: 0.24,
      legUpper: 0.24, legLower: 0.22, legW: 0.068,
      neckL: 0.15, neckAngle: -0.45, headR: 0.17, snoutL: 0.08,
      earH: 0.10, tailL: 0.44,
    };
  }
  if (sp.includes('bear')) {
    return {
      bodyL: 1.05, bodyH: 0.40, bodyW: 0.42,
      legUpper: 0.26, legLower: 0.24, legW: 0.115,
      neckL: 0.14, neckAngle: -0.25, headR: 0.175, snoutL: 0.11,
      earH: 0.06, tailL: 0.12,
    };
  }
  if (sp.includes('dragon')) {
    return {
      bodyL: 1.15, bodyH: 0.34, bodyW: 0.34,
      legUpper: 0.28, legLower: 0.26, legW: 0.095,
      neckL: 0.38, neckAngle: -0.58, headR: 0.155, snoutL: 0.22,
      earH: 0.13, tailL: 0.62,
    };
  }
  // Default dog / wolf / stag / lion
  return {
    bodyL: 0.98, bodyH: 0.28, bodyW: 0.27,
    legUpper: 0.27, legLower: 0.25, legW: 0.075,
    neckL: 0.20, neckAngle: -0.48, headR: 0.155, snoutL: 0.12,
    earH: 0.095, tailL: 0.30,
  };
}

function createBodyMaterial(colorHex, translucent) {
  return new THREE.MeshStandardMaterial({
    color: new THREE.Color(colorHex),
    roughness: translucent ? 0.52 : 0.62,
    metalness: 0.02,
    transparent: Boolean(translucent),
    opacity: translucent ? 0.72 : 1.0,
    depthWrite: !translucent,
  });
}

function createEyeMaterial() {
  return new THREE.MeshStandardMaterial({
    color: 0x15151a,
    roughness: 0.35,
    metalness: 0.05,
    transparent: false,
    opacity: 1.0,
    depthWrite: true,
  });
}

function createScleraMaterial() {
  return new THREE.MeshStandardMaterial({
    color: 0xf8fafc,
    roughness: 0.42,
    metalness: 0.0,
    transparent: false,
    opacity: 1.0,
    depthWrite: true,
  });
}

function createSelectionRing(radius) {
  const geo = new THREE.RingGeometry(radius * 0.86, radius, 40);
  const mat = new THREE.MeshBasicMaterial({
    color: 0x38bdf8,
    side: THREE.DoubleSide,
    transparent: true,
    opacity: 0.85,
    depthWrite: false,
  });
  const mesh = new THREE.Mesh(geo, mat);
  mesh.rotation.x = -Math.PI / 2;
  mesh.position.y = 0.008;
  mesh.visible = false;
  mesh.renderOrder = 2;
  mesh.userData.isHelper = true;
  return mesh;
}

function createIKHandle(name, elementId, color) {
  const geo = new THREE.SphereGeometry(0.055, 16, 12);
  const mat = new THREE.MeshBasicMaterial({
    color,
    transparent: true,
    opacity: 0.82,
    depthTest: false,
  });
  const mesh = new THREE.Mesh(geo, mat);
  mesh.name = `ik_${name}`;
  mesh.renderOrder = 20;
  mesh.userData = {
    elementId,
    isIKHandle: true,
    ikName: name,
    isHelper: true,
  };
  return mesh;
}

function tagMesh(mesh, elementId, jointName, renderOrder = 1) {
  mesh.castShadow = true;
  mesh.receiveShadow = true;
  mesh.renderOrder = renderOrder;
  mesh.userData = {
    elementId,
    jointName,
    isMannequinPart: true,
  };
  return mesh;
}

export function createBipedRig(el, options = {}) {
  const elementId = el.id;
  const colorHex = el.color || getGenderDefaultColor(el);
  const translucent = Boolean(options.translucent);
  const heightM = parsePhysicalHeightMeters(el.physicalHeight, getDefaultHeightCmForElement(el));
  const p = getBipedProportions(el.gender, el.stature);

  const root = new THREE.Group();
  root.name = `rig_${elementId}`;
  root.userData = { elementId, elementType: 'character', skeletonType: 'biped' };

  const bodyMat = createBodyMaterial(colorHex, translucent);
  const eyeMat = createEyeMaterial();
  const scleraMat = createScleraMaterial();

  const scaleGroup = new THREE.Group();
  scaleGroup.name = 'heightScaleGroup';
  scaleGroup.scale.setScalar(heightM);
  root.add(scaleGroup);

  const joints = {};
  const anchors = {};
  const bodyMeshes = [];

  // Hips / pelvis pivot
  const hips = new THREE.Group();
  hips.name = 'hips';
  hips.position.set(0, p.hipsRestY, 0);
  scaleGroup.add(hips);
  joints.hips = hips;

  // Torso pivot (at bottom of torso box, just above hip joints)
  const torso = new THREE.Group();
  torso.name = 'torso';
  torso.position.set(0, 0.008, 0);
  hips.add(torso);
  joints.torso = torso;

  const torsoGeo = new RoundedBoxGeometry(p.torsoW, p.torsoH, p.torsoD, 4, 0.012);
  const torsoMesh = new THREE.Mesh(torsoGeo, bodyMat);
  torsoMesh.position.set(0, p.torsoH / 2, 0);
  tagMesh(torsoMesh, elementId, 'torso', 2);
  torso.add(torsoMesh);
  bodyMeshes.push(torsoMesh);

  // Neck
  const neck = new THREE.Group();
  neck.name = 'neck';
  neck.position.set(0, p.torsoH - 0.004, 0);
  torso.add(neck);
  joints.neck = neck;

  const neckGeo = new THREE.CylinderGeometry(p.neckR, p.neckR * 1.08, p.neckH + 0.014, 16);
  const neckMesh = new THREE.Mesh(neckGeo, bodyMat);
  neckMesh.position.set(0, p.neckH / 2, 0);
  tagMesh(neckMesh, elementId, 'neck', 2);
  neck.add(neckMesh);
  bodyMeshes.push(neckMesh);

  // Head
  const head = new THREE.Group();
  head.name = 'head';
  head.position.set(0, p.neckH + 0.004, 0);
  neck.add(head);
  joints.head = head;

  const headGeo = new THREE.SphereGeometry(p.headR, 28, 22);
  const headMesh = new THREE.Mesh(headGeo, bodyMat);
  headMesh.position.set(0, p.headR * 0.96, 0);
  tagMesh(headMesh, elementId, 'head', 3);
  head.add(headMesh);
  bodyMeshes.push(headMesh);

  // Stylized geometric nose pointing forward along +Z for unmistakable head orientation
  const noseGeo = new THREE.ConeGeometry(p.headR * 0.14, p.headR * 0.30, 12);
  noseGeo.rotateX(Math.PI / 2);
  const noseMesh = new THREE.Mesh(noseGeo, bodyMat);
  noseMesh.position.set(0, p.headR * 0.90, p.headR * 1.04);
  tagMesh(noseMesh, elementId, 'head', 4);
  head.add(noseMesh);
  bodyMeshes.push(noseMesh);

  // Static eyesPivot anchor on head front for gaze calculations & sightline
  const eyesPivot = new THREE.Group();
  eyesPivot.name = 'eyesPivot';
  eyesPivot.position.set(0, p.headR * 1.04, p.headR * 0.86);
  head.add(eyesPivot);

  const scleraR = p.headR * 0.215;
  const scleraGeo = new THREE.SphereGeometry(scleraR, 18, 14);
  const eyeGeo = new THREE.SphereGeometry(scleraR * 0.50, 14, 10);
  const eyeOffsetX = p.headR * 0.36;

  function buildBipedEye(offsetX) {
    const socket = new THREE.Mesh(scleraGeo, scleraMat);
    socket.position.set(offsetX, 0, 0);
    socket.renderOrder = 6;
    socket.userData = { elementId, jointName: 'head', isMannequinPart: true, isEye: true };
    eyesPivot.add(socket);

    const pupilPivot = new THREE.Group();
    pupilPivot.position.set(0, 0, 0);
    socket.add(pupilPivot);

    const pupil = new THREE.Mesh(eyeGeo, eyeMat);
    pupil.position.set(0, 0, scleraR * 0.92);
    pupil.scale.set(1.0, 1.0, 0.42);
    pupil.renderOrder = 7;
    pupil.userData = { elementId, jointName: 'head', isMannequinPart: true, isEye: true };
    pupilPivot.add(pupil);

    return pupilPivot;
  }

  const pupilPivotL = buildBipedEye(eyeOffsetX);
  const pupilPivotR = buildBipedEye(-eyeOffsetX);
  let eyeYaw = 0;
  let eyePitch = 0;

  anchors.head = new THREE.Object3D();
  anchors.head.position.set(0, p.headR * 0.98, 0);
  head.add(anchors.head);

  // Arms builder (in Three.js right-handed space facing +Z: Left = +X, Right = -X)
  function buildArm(side) {
    const sign = side === 'l' ? 1 : -1;
    const shoulder = new THREE.Group();
    shoulder.name = `${side}_shoulder`;
    shoulder.position.set(sign * (p.torsoW / 2 + p.armW * 0.42), p.torsoH - 0.022, 0);
    torso.add(shoulder);
    joints[`${side}_shoulder`] = shoulder;

    const upperGeo = new RoundedBoxGeometry(p.armW, p.upperArmLen + 0.014, p.armW, 3, 0.008);
    const upperMesh = new THREE.Mesh(upperGeo, bodyMat);
    upperMesh.position.set(0, -p.upperArmLen / 2, 0);
    tagMesh(upperMesh, elementId, `${side}_shoulder`, 1);
    shoulder.add(upperMesh);
    bodyMeshes.push(upperMesh);

    const elbow = new THREE.Group();
    elbow.name = `${side}_elbow`;
    elbow.position.set(0, -p.upperArmLen, 0);
    shoulder.add(elbow);
    joints[`${side}_elbow`] = elbow;

    const foreGeo = new RoundedBoxGeometry(p.armW * 0.92, p.forearmLen, p.armW * 0.92, 3, 0.008);
    const foreMesh = new THREE.Mesh(foreGeo, bodyMat);
    foreMesh.position.set(0, -p.forearmLen / 2, 0);
    tagMesh(foreMesh, elementId, `${side}_elbow`, 1);
    elbow.add(foreMesh);
    bodyMeshes.push(foreMesh);

    const handGeo = new RoundedBoxGeometry(p.armW * 0.88, p.handH, p.armW * 0.78, 2, 0.007);
    const handMesh = new THREE.Mesh(handGeo, bodyMat);
    handMesh.position.set(0, -p.forearmLen - p.handH * 0.35, 0);
    tagMesh(handMesh, elementId, `${side}_elbow`, 1);
    elbow.add(handMesh);
    bodyMeshes.push(handMesh);

    const effector = new THREE.Object3D();
    effector.name = `${side}_hand_effector`;
    effector.position.set(0, -p.forearmLen - p.handH * 0.25, 0);
    elbow.add(effector);
    anchors[`${side}_hand`] = effector;
  }

  buildArm('l');
  buildArm('r');

  // Legs builder (with clean overlapping knee cap for crisp 90-degree seated bends)
  function buildLeg(side) {
    const sign = side === 'l' ? 1 : -1;
    const hip = new THREE.Group();
    hip.name = `${side}_hip`;
    hip.position.set(sign * p.hipSpacing, 0.025, 0.01);
    hips.add(hip);
    joints[`${side}_hip`] = hip;

    const thighGeo = new RoundedBoxGeometry(p.limbW, p.thighLen + p.limbW * 0.45, p.limbW, 3, 0.008);
    const thighMesh = new THREE.Mesh(thighGeo, bodyMat);
    thighMesh.position.set(0, -p.thighLen * 0.48, 0);
    tagMesh(thighMesh, elementId, `${side}_hip`, 1);
    hip.add(thighMesh);
    bodyMeshes.push(thighMesh);

    const knee = new THREE.Group();
    knee.name = `${side}_knee`;
    knee.position.set(0, -p.thighLen, 0);
    hip.add(knee);
    joints[`${side}_knee`] = knee;

    const shinGeo = new RoundedBoxGeometry(p.limbW * 0.96, p.shinLen + p.limbW * 0.35, p.limbW * 0.96, 3, 0.008);
    const shinMesh = new THREE.Mesh(shinGeo, bodyMat);
    shinMesh.position.set(0, -p.shinLen * 0.50, 0);
    tagMesh(shinMesh, elementId, `${side}_knee`, 1);
    knee.add(shinMesh);
    bodyMeshes.push(shinMesh);

    const ankle = new THREE.Group();
    ankle.name = `${side}_ankle`;
    ankle.position.set(0, -p.shinLen, 0);
    knee.add(ankle);
    joints[`${side}_ankle`] = ankle;

    const footGeo = new RoundedBoxGeometry(p.limbW * 0.98, p.footH, p.footLen, 2, 0.006);
    const footMesh = new THREE.Mesh(footGeo, bodyMat);
    footMesh.position.set(0, -p.footH / 2 + 0.002, p.footLen * 0.24);
    tagMesh(footMesh, elementId, `${side}_ankle`, 1);
    ankle.add(footMesh);
    bodyMeshes.push(footMesh);

    const effector = new THREE.Object3D();
    effector.name = `${side}_foot_effector`;
    effector.position.set(0, 0, 0);
    ankle.add(effector);
    anchors[`${side}_foot`] = effector;
  }

  buildLeg('l');
  buildLeg('r');

  const selectionRing = createSelectionRing(0.32 * heightM);
  root.add(selectionRing);

  const bubbleStack = createCharacterBubbleStack();
  bubbleStack.update(el.name || 'Person A', formatExpressionBubble(el.expression), colorHex);
  root.add(bubbleStack.sprite);

  const ikChains = {
    l_hand: {
      rootJoint: joints.l_shoulder,
      midJoint: joints.l_elbow,
      endEffector: anchors.l_hand,
      upperLen: p.upperArmLen,
      lowerLen: p.forearmLen + p.handH * 0.25,
      poleLocal: new THREE.Vector3(0.4, -0.2, -1.0),
      color: 0x38bdf8,
    },
    r_hand: {
      rootJoint: joints.r_shoulder,
      midJoint: joints.r_elbow,
      endEffector: anchors.r_hand,
      upperLen: p.upperArmLen,
      lowerLen: p.forearmLen + p.handH * 0.25,
      poleLocal: new THREE.Vector3(-0.4, -0.2, -1.0),
      color: 0xfb923c,
    },
    l_foot: {
      rootJoint: joints.l_hip,
      midJoint: joints.l_knee,
      endEffector: anchors.l_foot,
      upperLen: p.thighLen,
      lowerLen: p.shinLen,
      poleLocal: new THREE.Vector3(0.15, 0.2, 1.0),
      color: 0x34d399,
    },
    r_foot: {
      rootJoint: joints.r_hip,
      midJoint: joints.r_knee,
      endEffector: anchors.r_foot,
      upperLen: p.thighLen,
      lowerLen: p.shinLen,
      poleLocal: new THREE.Vector3(-0.15, 0.2, 1.0),
      color: 0xa78bfa,
    },
  };

  const ikHandles = {};
  Object.entries(ikChains).forEach(([name, cfg]) => {
    ikHandles[name] = createIKHandle(name, elementId, cfg.color);
  });

  const rig = {
    elementId,
    skeletonType: 'biped',
    root,
    scaleGroup,
    hips,
    joints,
    anchors,
    eyesPivot,
    bubbleStack,
    proportions: p,
    heightM,
    colorHex,
    translucent,
    bodyMat,
    bodyMeshes,
    selectionRing,
    ikChains,
    ikHandles,
    restHipsY: p.hipsRestY,
    headAnchor: anchors.head,
    setColor(hex) {
      this.colorHex = hex;
      bodyMat.color.set(hex);
    },
    setEyeGaze(yawRad, pitchRad) {
      eyeYaw = THREE.MathUtils.clamp(yawRad || 0, -0.58, 0.58);
      eyePitch = THREE.MathUtils.clamp(pitchRad || 0, -0.44, 0.44);
      pupilPivotL.rotation.set(eyePitch, eyeYaw, 0);
      pupilPivotR.rotation.set(eyePitch, eyeYaw, 0);
    },
    getEyeGaze() {
      return { yaw: eyeYaw, pitch: eyePitch };
    },
    updateBubble(curEl) {
      const topName = (curEl && curEl.name) || el.name || 'Person';
      const subText = formatExpressionBubble(curEl ? curEl.expression : el.expression);
      const col = (curEl && curEl.color) || this.colorHex;
      bubbleStack.update(topName, subText, col);
      this.repositionBubble();
    },
    repositionBubble() {
      this.root.updateMatrixWorld(true);
      const box = new THREE.Box3();
      bodyMeshes.forEach((m) => box.expandByObject(m));
      const worldTopY = Number.isFinite(box.max.y) ? box.max.y : this.heightM;
      const localTopY = (worldTopY - this.root.position.y) / (this.root.scale.y || 1);
      const hScale = THREE.MathUtils.clamp(0.45 + (this.heightM || 1.7) * 0.38, 0.54, 1.25);
      const bubbleW = 1.08 * hScale;
      bubbleStack.sprite.scale.set(bubbleW, bubbleW * (176 / 512), 1);
      const headPad = Math.max(0.11, Math.min(0.26, (this.heightM || 1.7) * 0.16));
      bubbleStack.sprite.position.set(0, localTopY + headPad, 0);
    },
    setBubbleVisible(visible) {
      bubbleStack.sprite.visible = Boolean(visible);
    },
    getTargetPartWorldPosition(partKey = 'head', target = new THREE.Vector3()) {
      this.root.updateMatrixWorld(true);
      const a = new THREE.Vector3();
      const b = new THREE.Vector3();
      switch (partKey) {
        case 'torso': return torsoMesh.getWorldPosition(target);
        case 'hips': return hips.getWorldPosition(target);
        case 'l_hand': return anchors.l_hand.getWorldPosition(target);
        case 'r_hand': return anchors.r_hand.getWorldPosition(target);
        case 'hands':
          anchors.l_hand.getWorldPosition(a);
          anchors.r_hand.getWorldPosition(b);
          return target.addVectors(a, b).multiplyScalar(0.5);
        case 'legs':
          joints.l_knee.getWorldPosition(a);
          joints.r_knee.getWorldPosition(b);
          return target.addVectors(a, b).multiplyScalar(0.5);
        case 'feet':
          anchors.l_foot.getWorldPosition(a);
          anchors.r_foot.getWorldPosition(b);
          return target.addVectors(a, b).multiplyScalar(0.5);
        case 'head':
        default:
          return anchors.head.getWorldPosition(target);
      }
    },
    getAttachJoint(partKey) {
      switch (partKey) {
        case 'head': return joints.head;
        case 'neck': return joints.neck;
        case 'torso': return joints.torso;
        case 'hips': return joints.hips;
        case 'l_shoulder': return joints.l_shoulder;
        case 'r_shoulder': return joints.r_shoulder;
        case 'l_hand': return anchors.l_hand;
        case 'r_hand': return anchors.r_hand;
        case 'l_knee': return joints.l_knee;
        case 'r_knee': return joints.r_knee;
        case 'l_foot': return anchors.l_foot;
        case 'r_foot': return anchors.r_foot;
        default: return joints.torso;
      }
    },
    getPresetLocalOffset(partKey, spotKey = 'center') {
      if (partKey === 'head') {
        switch (spotKey) {
          case 'top': return { x: 0, y: p.headR * 1.98, z: 0 };
          case 'nose': return { x: 0, y: p.headR * 0.90, z: p.headR * 1.18 };
          case 'chin': return { x: 0, y: p.headR * 0.14, z: p.headR * 0.68 };
          case 'back': return { x: 0, y: p.headR * 0.98, z: -p.headR * 1.02 };
          case 'l_cheek': return { x: p.headR * 0.92, y: p.headR * 0.88, z: p.headR * 0.35 };
          case 'r_cheek': return { x: -p.headR * 0.92, y: p.headR * 0.88, z: p.headR * 0.35 };
          case 'center':
          default: return { x: 0, y: p.headR * 0.96, z: 0 };
        }
      }
      if (partKey === 'torso') {
        switch (spotKey) {
          case 'front': return { x: 0, y: p.torsoH * 0.58, z: p.torsoD * 0.54 };
          case 'back': return { x: 0, y: p.torsoH * 0.58, z: -p.torsoD * 0.54 };
          case 'l_shoulder': return { x: p.torsoW * 0.52, y: p.torsoH * 0.96, z: 0 };
          case 'r_shoulder': return { x: -p.torsoW * 0.52, y: p.torsoH * 0.96, z: 0 };
          case 'center':
          default: return { x: 0, y: p.torsoH * 0.50, z: 0 };
        }
      }
      if (partKey === 'hips') {
        switch (spotKey) {
          case 'front': return { x: 0, y: 0, z: p.torsoD * 0.52 };
          case 'back': return { x: 0, y: 0, z: -p.torsoD * 0.52 };
          default: return { x: 0, y: 0, z: 0 };
        }
      }
      return { x: 0, y: 0, z: 0 };
    },
    setTranslucent(enabled) {
      this.translucent = Boolean(enabled);
      bodyMat.transparent = this.translucent;
      bodyMat.opacity = this.translucent ? 0.72 : 1.0;
      bodyMat.depthWrite = !this.translucent;
      bodyMat.roughness = this.translucent ? 0.52 : 0.62;
      bodyMat.needsUpdate = true;
    },
    setSelected(selected) {
      selectionRing.visible = Boolean(selected);
      bodyMat.emissive.setHex(selected ? 0x1b2b34 : 0x000000);
      bodyMat.emissiveIntensity = selected ? 0.22 : 0;
    },
    setPhysicalHeight(heightStrOrCm) {
      const m = typeof heightStrOrCm === 'number'
        ? Math.max(0.25, Math.min(5.0, heightStrOrCm / 100))
        : parsePhysicalHeightMeters(heightStrOrCm, getDefaultHeightCmForElement(el));
      this.heightM = m;
      scaleGroup.scale.setScalar(m);
      selectionRing.scale.setScalar(m / heightM || 1);
    },
    snapToFloor() {
      this.root.updateMatrixWorld(true);
      const box = new THREE.Box3();
      bodyMeshes.forEach((m) => box.expandByObject(m));
      if (Number.isFinite(box.min.y)) {
        const dy = -box.min.y;
        this.hips.position.y += dy / (scaleGroup.scale.y * (this.root.scale.y || 1));
        this.root.updateMatrixWorld(true);
      }
    },
    getJointObject(name) {
      if (!name) return torso;
      if (this.joints[name]) return this.joints[name];
      if (this.anchors[name]) return this.anchors[name];
      const lower = String(name).toLowerCase().trim();
      const mapped = BODY_PART_TO_JOINT_BIPED[lower];
      if (mapped && this.joints[mapped]) return this.joints[mapped];
      if (mapped && this.anchors[mapped]) return this.anchors[mapped];
      return torso;
    },
    syncIKHandles() {
      this.root.updateMatrixWorld(true);
      const tmp = new THREE.Vector3();
      Object.entries(this.ikChains).forEach(([name, cfg]) => {
        cfg.endEffector.getWorldPosition(tmp);
        this.ikHandles[name].position.copy(tmp);
      });
    },
    getPose3D() {
      const out = {
        _hipsOffsetY: { x: 0, y: Number((hips.position.y - p.hipsRestY).toFixed(4)), z: 0 },
        _eyes: { x: Number(eyePitch.toFixed(4)), y: Number(eyeYaw.toFixed(4)), z: 0 },
      };
      BIPED_JOINT_NAMES.forEach((name) => {
        const j = joints[name];
        if (!j) return;
        out[name] = {
          x: Number(j.rotation.x.toFixed(4)),
          y: Number(j.rotation.y.toFixed(4)),
          z: Number(j.rotation.z.toFixed(4)),
        };
      });
      return out;
    },
    applyPose3D(pose3d) {
      hips.position.set(0, p.hipsRestY, 0);
      this.setEyeGaze(0, 0);
      BIPED_JOINT_NAMES.forEach((name) => {
        const j = joints[name];
        if (j) j.rotation.set(0, 0, 0);
      });
      if (!pose3d || typeof pose3d !== 'object') return;
      if (pose3d._hipsOffsetY && typeof pose3d._hipsOffsetY.y === 'number') {
        hips.position.y = p.hipsRestY + pose3d._hipsOffsetY.y;
      }
      if (pose3d._eyes) {
        this.setEyeGaze(pose3d._eyes.y || 0, pose3d._eyes.x || 0);
      }
      BIPED_JOINT_NAMES.forEach((name) => {
        const rot = pose3d[name];
        const j = joints[name];
        if (j && rot) {
          j.rotation.set(Number(rot.x) || 0, Number(rot.y) || 0, Number(rot.z) || 0);
        }
      });
      this.syncIKHandles();
      this.repositionBubble();
    },
    getHeadWorldPosition(target = new THREE.Vector3()) {
      this.root.updateMatrixWorld(true);
      return anchors.head.getWorldPosition(target);
    },
    getCenterWorldPosition(target = new THREE.Vector3()) {
      this.root.updateMatrixWorld(true);
      return torsoMesh.getWorldPosition(target);
    },
    dispose() {
      bodyMeshes.forEach((m) => m.geometry?.dispose());
      bodyMat.dispose();
      scleraMat.dispose();
      scleraGeo.dispose();
      eyeMat.dispose();
      eyeGeo.dispose();
      bubbleStack.dispose();
      selectionRing.geometry.dispose();
      selectionRing.material.dispose();
      Object.values(ikHandles).forEach((h) => {
        h.geometry.dispose();
        h.material.dispose();
      });
    },
  };

  rig.repositionBubble();
  return rig;
}

export function createQuadrupedRig(el, options = {}) {
  const elementId = el.id;
  const colorHex = el.color || GENDER_COLORS.quadruped;
  const translucent = Boolean(options.translucent);
  const heightM = parsePhysicalHeightMeters(el.physicalHeight, getDefaultHeightCmForElement(el));
  const p = getQuadrupedProportions(el.species);

  const root = new THREE.Group();
  root.name = `rig_${elementId}`;
  root.userData = { elementId, elementType: 'character', skeletonType: 'quadruped' };

  const bodyMat = createBodyMaterial(colorHex, translucent);
  const eyeMat = createEyeMaterial();
  const scleraMat = createScleraMaterial();

  const totalUnitHeight = p.legUpper + p.legLower + p.bodyH;
  const scaleFactor = heightM / totalUnitHeight;

  const scaleGroup = new THREE.Group();
  scaleGroup.scale.setScalar(scaleFactor);
  root.add(scaleGroup);

  const joints = {};
  const anchors = {};
  const bodyMeshes = [];

  const bodyY = p.legUpper + p.legLower + p.bodyH * 0.42;
  const body = new THREE.Group();
  body.name = 'body';
  body.position.set(0, bodyY, 0);
  scaleGroup.add(body);
  joints.body = body;

  const bodyGeo = new RoundedBoxGeometry(p.bodyW, p.bodyH, p.bodyL, 4, 0.032);
  const bodyMesh = new THREE.Mesh(bodyGeo, bodyMat);
  tagMesh(bodyMesh, elementId, 'body', 2);
  body.add(bodyMesh);
  bodyMeshes.push(bodyMesh);

  // Neck & Head facing +Z
  const neck = new THREE.Group();
  neck.name = 'neck';
  neck.position.set(0, p.bodyH * 0.30, p.bodyL * 0.42);
  neck.rotation.x = p.neckAngle;
  body.add(neck);
  joints.neck = neck;

  const neckGeo = new RoundedBoxGeometry(p.bodyW * 0.50, p.neckL, p.bodyW * 0.50, 3, 0.02);
  const neckMesh = new THREE.Mesh(neckGeo, bodyMat);
  neckMesh.position.set(0, p.neckL * 0.45, 0);
  tagMesh(neckMesh, elementId, 'neck', 2);
  neck.add(neckMesh);
  bodyMeshes.push(neckMesh);

  const head = new THREE.Group();
  head.name = 'head';
  head.position.set(0, p.neckL * 0.92, 0.02);
  head.rotation.x = -p.neckAngle;
  neck.add(head);
  joints.head = head;

  const headGeo = new THREE.SphereGeometry(p.headR, 24, 18);
  const headMesh = new THREE.Mesh(headGeo, bodyMat);
  headMesh.position.set(0, p.headR * 0.4, 0.04);
  tagMesh(headMesh, elementId, 'head', 3);
  head.add(headMesh);
  bodyMeshes.push(headMesh);

  const snoutGeo = new RoundedBoxGeometry(p.headR * 0.72, p.headR * 0.62, p.snoutL, 3, 0.018);
  const snoutMesh = new THREE.Mesh(snoutGeo, bodyMat);
  snoutMesh.position.set(0, p.headR * 0.25, p.headR * 0.8 + p.snoutL * 0.32);
  tagMesh(snoutMesh, elementId, 'head', 3);
  head.add(snoutMesh);
  bodyMeshes.push(snoutMesh);

  // Cute geometric ears
  const earGeo = new RoundedBoxGeometry(p.headR * 0.34, p.earH, p.headR * 0.22, 2, 0.01);
  [-1, 1].forEach((side) => {
    const ear = new THREE.Mesh(earGeo, bodyMat);
    ear.position.set(side * p.headR * 0.56, p.headR * 1.15, 0.0);
    ear.rotation.z = -side * 0.18;
    tagMesh(ear, elementId, 'head', 3);
    head.add(ear);
    bodyMeshes.push(ear);
  });

  // Static eyesPivot on quadruped head with white sclera eyeballs and moving black pupils
  const eyesPivot = new THREE.Group();
  eyesPivot.name = 'eyesPivot';
  eyesPivot.position.set(0, p.headR * 0.42, 0.04);
  head.add(eyesPivot);

  const scleraR = p.headR * 0.21;
  const scleraGeo = new THREE.SphereGeometry(scleraR, 16, 12);
  const eyeGeo = new THREE.SphereGeometry(scleraR * 0.50, 12, 10);

  function buildQuadEye(side) {
    const socket = new THREE.Mesh(scleraGeo, scleraMat);
    socket.position.set(side * p.headR * 0.44, p.headR * 0.14, p.headR * 0.78);
    socket.renderOrder = 6;
    socket.userData = { elementId, jointName: 'head', isMannequinPart: true, isEye: true };
    eyesPivot.add(socket);

    const pupilPivot = new THREE.Group();
    pupilPivot.position.set(0, 0, 0);
    socket.add(pupilPivot);

    const pupil = new THREE.Mesh(eyeGeo, eyeMat);
    pupil.position.set(0, 0, scleraR * 0.92);
    pupil.scale.set(1.0, 1.0, 0.42);
    pupil.renderOrder = 7;
    pupil.userData = { elementId, jointName: 'head', isMannequinPart: true, isEye: true };
    pupilPivot.add(pupil);

    return pupilPivot;
  }

  const pupilPivotL = buildQuadEye(1);
  const pupilPivotR = buildQuadEye(-1);
  let eyeYaw = 0;
  let eyePitch = 0;

  anchors.head = new THREE.Object3D();
  anchors.head.position.set(0, p.headR * 0.5, 0.06);
  head.add(anchors.head);

  // Tail
  const tailBase = new THREE.Group();
  tailBase.name = 'tail_base';
  tailBase.position.set(0, p.bodyH * 0.28, -p.bodyL * 0.48);
  tailBase.rotation.x = 0.75;
  body.add(tailBase);
  joints.tail_base = tailBase;

  const tailGeo = new RoundedBoxGeometry(p.legW * 0.68, p.tailL, p.legW * 0.68, 2, 0.012);
  const tailMesh = new THREE.Mesh(tailGeo, bodyMat);
  tailMesh.position.set(0, p.tailL * 0.48, 0);
  tagMesh(tailMesh, elementId, 'tail_base', 1);
  tailBase.add(tailMesh);
  bodyMeshes.push(tailMesh);

  function buildQuadLeg(nameUpper, nameLower, x, z) {
    const upper = new THREE.Group();
    upper.name = nameUpper;
    upper.position.set(x, -p.bodyH * 0.35, z);
    body.add(upper);
    joints[nameUpper] = upper;

    const uGeo = new RoundedBoxGeometry(p.legW, p.legUpper + 0.02, p.legW, 3, 0.012);
    const uMesh = new THREE.Mesh(uGeo, bodyMat);
    uMesh.position.set(0, -p.legUpper / 2, 0);
    tagMesh(uMesh, elementId, nameUpper, 1);
    upper.add(uMesh);
    bodyMeshes.push(uMesh);

    const lower = new THREE.Group();
    lower.name = nameLower;
    lower.position.set(0, -p.legUpper, 0);
    upper.add(lower);
    joints[nameLower] = lower;

    const lGeo = new RoundedBoxGeometry(p.legW * 0.88, p.legLower + 0.01, p.legW * 0.88, 3, 0.012);
    const lMesh = new THREE.Mesh(lGeo, bodyMat);
    lMesh.position.set(0, -p.legLower / 2, 0);
    tagMesh(lMesh, elementId, nameLower, 1);
    lower.add(lMesh);
    bodyMeshes.push(lMesh);
  }

  const lx = p.bodyW * 0.34;
  const fz = p.bodyL * 0.36;
  const bz = -p.bodyL * 0.36;
  buildQuadLeg('fl_shoulder', 'fl_elbow', lx, fz);
  buildQuadLeg('fr_shoulder', 'fr_elbow', -lx, fz);
  buildQuadLeg('bl_hip', 'bl_knee', lx, bz);
  buildQuadLeg('br_hip', 'br_knee', -lx, bz);

  const selectionRing = createSelectionRing(Math.max(0.45, p.bodyL * 0.56 * scaleFactor));
  root.add(selectionRing);

  const spLabel = (el.species || 'Dog').trim();
  const bubbleStack = createCharacterBubbleStack();
  bubbleStack.update(el.name || 'Quadruped A', spLabel.charAt(0).toUpperCase() + spLabel.slice(1), colorHex);
  root.add(bubbleStack.sprite);

  const quadRig = {
    elementId,
    skeletonType: 'quadruped',
    root,
    scaleGroup,
    hips: body,
    joints,
    anchors,
    eyesPivot,
    bubbleStack,
    proportions: p,
    heightM,
    colorHex,
    translucent,
    bodyMat,
    bodyMeshes,
    selectionRing,
    ikChains: {},
    ikHandles: {},
    restHipsY: bodyY,
    headAnchor: anchors.head,
    setColor(hex) {
      this.colorHex = hex;
      bodyMat.color.set(hex);
    },
    setEyeGaze(yawRad, pitchRad) {
      eyeYaw = THREE.MathUtils.clamp(yawRad || 0, -0.58, 0.58);
      eyePitch = THREE.MathUtils.clamp(pitchRad || 0, -0.44, 0.44);
      pupilPivotL.rotation.set(eyePitch, eyeYaw, 0);
      pupilPivotR.rotation.set(eyePitch, eyeYaw, 0);
    },
    getEyeGaze() {
      return { yaw: eyeYaw, pitch: eyePitch };
    },
    updateBubble(curEl) {
      const topName = (curEl && curEl.name) || el.name || 'Quadruped';
      const rawSp = ((curEl && curEl.species) || el.species || 'Dog').trim();
      const subText = rawSp.charAt(0).toUpperCase() + rawSp.slice(1);
      const col = (curEl && curEl.color) || this.colorHex;
      bubbleStack.update(topName, subText, col);
      this.repositionBubble();
    },
    repositionBubble() {
      this.root.updateMatrixWorld(true);
      const box = new THREE.Box3();
      bodyMeshes.forEach((m) => box.expandByObject(m));
      const worldTopY = Number.isFinite(box.max.y) ? box.max.y : this.heightM;
      const localTopY = (worldTopY - this.root.position.y) / (this.root.scale.y || 1);
      const hScale = THREE.MathUtils.clamp(0.45 + (this.heightM || 1.7) * 0.38, 0.54, 1.25);
      const bubbleW = 1.08 * hScale;
      bubbleStack.sprite.scale.set(bubbleW, bubbleW * (176 / 512), 1);
      const headPad = Math.max(0.11, Math.min(0.26, (this.heightM || 1.7) * 0.16));
      bubbleStack.sprite.position.set(0, localTopY + headPad, 0);
    },
    setBubbleVisible(visible) {
      bubbleStack.sprite.visible = Boolean(visible);
    },
    getTargetPartWorldPosition(partKey = 'head', target = new THREE.Vector3()) {
      this.root.updateMatrixWorld(true);
      if (partKey === 'torso' || partKey === 'body' || partKey === 'hips') {
        return bodyMesh.getWorldPosition(target);
      }
      return anchors.head.getWorldPosition(target);
    },
    getAttachJoint(partKey) {
      switch (partKey) {
        case 'head': return joints.head;
        case 'neck': return joints.neck;
        case 'tail': return joints.tail_base;
        case 'back':
        case 'torso':
        case 'body':
        case 'hips':
        default:
          return joints.body;
      }
    },
    getPresetLocalOffset(partKey, spotKey = 'center') {
      if (partKey === 'back' || partKey === 'torso' || partKey === 'body' || partKey === 'hips') {
        switch (spotKey) {
          case 'saddle':
          case 'top': return { x: 0, y: p.bodyH * 0.54, z: 0.04 };
          case 'neck': return { x: 0, y: p.bodyH * 0.48, z: p.bodyL * 0.36 };
          default: return { x: 0, y: 0, z: 0 };
        }
      }
      if (partKey === 'head') {
        switch (spotKey) {
          case 'top': return { x: 0, y: p.headR * 1.42, z: 0.04 };
          case 'nose':
          case 'snout': return { x: 0, y: p.headR * 0.25, z: p.headR * 0.82 + p.snoutL * 0.82 };
          default: return { x: 0, y: p.headR * 0.4, z: 0.04 };
        }
      }
      return { x: 0, y: 0, z: 0 };
    },
    setTranslucent(enabled) {
      this.translucent = Boolean(enabled);
      bodyMat.transparent = this.translucent;
      bodyMat.opacity = this.translucent ? 0.72 : 1.0;
      bodyMat.depthWrite = !this.translucent;
      bodyMat.needsUpdate = true;
    },
    setSelected(selected) {
      selectionRing.visible = Boolean(selected);
      bodyMat.emissive.setHex(selected ? 0x1b2b34 : 0x000000);
      bodyMat.emissiveIntensity = selected ? 0.22 : 0;
    },
    setPhysicalHeight(heightStrOrCm) {
      const m = typeof heightStrOrCm === 'number'
        ? Math.max(0.25, Math.min(5.0, heightStrOrCm / 100))
        : parsePhysicalHeightMeters(heightStrOrCm, getDefaultHeightCmForElement(el));
      this.heightM = m;
      scaleGroup.scale.setScalar(m / totalUnitHeight);
    },
    snapToFloor() {
      this.root.updateMatrixWorld(true);
      const box = new THREE.Box3();
      bodyMeshes.forEach((m) => box.expandByObject(m));
      if (Number.isFinite(box.min.y)) {
        body.position.y += -box.min.y / (scaleGroup.scale.y * (this.root.scale.y || 1));
        this.root.updateMatrixWorld(true);
      }
    },
    getJointObject(name) {
      if (!name) return body;
      if (this.joints[name]) return this.joints[name];
      const lower = String(name).toLowerCase().trim();
      const mapped = BODY_PART_TO_JOINT_QUAD[lower];
      if (mapped && this.joints[mapped]) return this.joints[mapped];
      return body;
    },
    syncIKHandles() {},
    getPose3D() {
      const out = {
        _hipsOffsetY: { x: 0, y: Number((body.position.y - bodyY).toFixed(4)), z: 0 },
        _eyes: { x: Number(eyePitch.toFixed(4)), y: Number(eyeYaw.toFixed(4)), z: 0 },
      };
      QUADRUPED_JOINT_NAMES.forEach((name) => {
        const j = joints[name];
        if (!j) return;
        out[name] = {
          x: Number(j.rotation.x.toFixed(4)),
          y: Number(j.rotation.y.toFixed(4)),
          z: Number(j.rotation.z.toFixed(4)),
        };
      });
      return out;
    },
    applyPose3D(pose3d) {
      body.position.y = bodyY;
      body.rotation.set(0, 0, 0);
      this.setEyeGaze(0, 0);
      neck.rotation.set(p.neckAngle, 0, 0);
      head.rotation.set(-p.neckAngle, 0, 0);
      tailBase.rotation.set(0.75, 0, 0);
      ['fl_shoulder', 'fl_elbow', 'fr_shoulder', 'fr_elbow', 'bl_hip', 'bl_knee', 'br_hip', 'br_knee'].forEach((k) => {
        joints[k]?.rotation.set(0, 0, 0);
      });
      if (!pose3d || typeof pose3d !== 'object') return;
      if (pose3d._hipsOffsetY && typeof pose3d._hipsOffsetY.y === 'number') {
        body.position.y = bodyY + pose3d._hipsOffsetY.y;
      }
      if (pose3d._eyes) {
        this.setEyeGaze(pose3d._eyes.y || 0, pose3d._eyes.x || 0);
      }
      QUADRUPED_JOINT_NAMES.forEach((name) => {
        const rot = pose3d[name];
        const j = joints[name];
        if (j && rot) {
          j.rotation.set(Number(rot.x) || 0, Number(rot.y) || 0, Number(rot.z) || 0);
        }
      });
    },
    getHeadWorldPosition(target = new THREE.Vector3()) {
      this.root.updateMatrixWorld(true);
      return anchors.head.getWorldPosition(target);
    },
    getCenterWorldPosition(target = new THREE.Vector3()) {
      this.root.updateMatrixWorld(true);
      return bodyMesh.getWorldPosition(target);
    },
    dispose() {
      bodyMeshes.forEach((m) => m.geometry?.dispose());
      bodyMat.dispose();
      scleraMat.dispose();
      scleraGeo.dispose();
      eyeMat.dispose();
      eyeGeo.dispose();
      bubbleStack.dispose();
      selectionRing.geometry.dispose();
      selectionRing.material.dispose();
    },
  };
  quadRig.repositionBubble();
  return quadRig;
}

export function createCharacterRig(el, options = {}) {
  const isQuad = el.skeletonType === 'quadruped' || ['quadruped', 'dog', 'horse', 'cat'].includes((el.subtype || '').toLowerCase());
  return isQuad ? createQuadrupedRig(el, options) : createBipedRig(el, options);
}
