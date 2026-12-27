import * as THREE from 'three';
import { formatInteractionDescription } from './interactions3d.js';

export const DEPTH_PLANE_META = {
  extreme_foreground: { label: 'Close-Up', fullLabel: 'Extreme Foreground (Close-Up)', short: 'CLOSE', dist: 10, color: '#38bdf8', border: '#0284c7' },
  foreground: { label: 'Foreground', fullLabel: 'Foreground (Near Camera)', short: 'FG', dist: 25, color: '#60a5fa', border: '#2563eb' },
  midground: { label: 'Midground', fullLabel: 'Midground (Standard)', short: 'MID', dist: 50, color: '#a78bfa', border: '#7c3aed' },
  background: { label: 'Background', fullLabel: 'Background (Farther)', short: 'BG', dist: 75, color: '#94a3b8', border: '#475569' },
  far_background: { label: 'Far Background', fullLabel: 'Far Background (Horizon)', short: 'FAR BG', dist: 92, color: '#64748b', border: '#334155' },
};

export function depthPlaneFromDistance(dist) {
  const d = Math.max(0, Math.min(100, Number(dist)));
  if (d <= 15) return 'extreme_foreground';
  if (d <= 35) return 'foreground';
  if (d <= 65) return 'midground';
  if (d <= 85) return 'background';
  return 'far_background';
}

export function classifyCameraAngle(elevationDeg) {
  if (elevationDeg >= 58) return "Bird's-Eye Overhead";
  if (elevationDeg >= 16) return 'High Angle';
  if (elevationDeg <= -40) return "Worm's-Eye Extreme Low";
  if (elevationDeg <= -12) return 'Low Angle';
  return 'Eye-Level';
}

export function computeCameraCinematography(camera, controls, rollDeg = 0, preset = '') {
  const pos = camera.position.clone();
  const target = controls ? controls.target.clone() : new THREE.Vector3(0, 0.9, 0);
  const delta = new THREE.Vector3().subVectors(pos, target);
  const horiz = Math.sqrt(delta.x * delta.x + delta.z * delta.z);
  const elevationDeg = Math.round(THREE.MathUtils.radToDeg(Math.atan2(delta.y, Math.max(0.001, horiz))));
  const focalLengthMm = Math.round(camera.getFocalLength());
  const fov = Math.round(camera.fov * 10) / 10;

  return {
    position: { x: Number(pos.x.toFixed(3)), y: Number(pos.y.toFixed(3)), z: Number(pos.z.toFixed(3)) },
    target: { x: Number(target.x.toFixed(3)), y: Number(target.y.toFixed(3)), z: Number(target.z.toFixed(3)) },
    fov,
    focalLengthMm,
    elevationDeg,
    rollDeg: Math.round(rollDeg || 0),
    angleLabel: classifyCameraAngle(elevationDeg),
    preset: preset || '',
  };
}

function computeCameraRelativeFacing(rigRoot, camera) {
  rigRoot.updateMatrixWorld(true);
  const worldPos = new THREE.Vector3();
  const worldQuat = new THREE.Quaternion();
  rigRoot.getWorldPosition(worldPos);
  rigRoot.getWorldQuaternion(worldQuat);

  // Character local forward is +Z
  const forward = new THREE.Vector3(0, 0, 1).applyQuaternion(worldQuat);
  forward.y = 0;
  if (forward.lengthSq() < 1e-6) return 'front';
  forward.normalize();

  // Vector from character to camera
  const toCam = new THREE.Vector3().subVectors(camera.position, worldPos);
  toCam.y = 0;
  if (toCam.lengthSq() < 1e-6) return 'front';
  toCam.normalize();

  const dot = THREE.MathUtils.clamp(forward.dot(toCam), -1, 1);
  // Camera right vector projected to XZ plane
  const camRight = new THREE.Vector3(1, 0, 0).applyQuaternion(camera.quaternion);
  camRight.y = 0;
  if (camRight.lengthSq() < 1e-6) camRight.set(1, 0, 0);
  camRight.normalize();
  const sideDot = forward.dot(camRight); // >0 means facing viewer's RIGHT, <0 means facing viewer's LEFT

  if (dot >= 0.80) return 'front';
  if (dot <= -0.75) return 'back';
  if (Math.abs(dot) <= 0.35) return sideDot >= 0 ? 'right' : 'left';
  if (dot < -0.35) return sideDot >= 0 ? 'back_three_quarter_right' : 'back_three_quarter_left';
  return sideDot >= 0 ? 'three_quarter_right' : 'three_quarter_left';
}

export function buildCharacterRelativeRelations(elements, canvasW = 1024) {
  const chars = (Array.isArray(elements) ? elements : []).filter(
    (el) => el && el.type === 'character' && el.pos3d && typeof el.pos3d.x === 'number' && el.rot3d && typeof el.rot3d.y === 'number'
  );
  if (chars.length < 2) return [];

  const getName = (el) => el.name || (el.skeletonType === 'quadruped' || el.subtype === 'quadruped' ? 'Quadruped' : 'Person');
  const pairKeys = new Set();
  const pairs = [];

  if (chars.length <= 6) {
    for (let i = 0; i < chars.length; i += 1) {
      for (let j = i + 1; j < chars.length; j += 1) {
        pairs.push([i, j]);
      }
    }
  } else {
    for (let i = 0; i < chars.length; i += 1) {
      const neighbors = [];
      for (let j = 0; j < chars.length; j += 1) {
        if (i === j) continue;
        const dx = (chars[j].pos3d.x || 0) - (chars[i].pos3d.x || 0);
        const dz = (chars[j].pos3d.z || 0) - (chars[i].pos3d.z || 0);
        neighbors.push({ j, d: Math.hypot(dx, dz) });
      }
      neighbors.sort((a, b) => a.d - b.d);
      neighbors.slice(0, 2).forEach(({ j }) => {
        const lo = Math.min(i, j);
        const hi = Math.max(i, j);
        const key = `${lo}:${hi}`;
        if (!pairKeys.has(key)) {
          pairKeys.add(key);
          pairs.push([lo, hi]);
        }
      });
    }
  }

  return pairs.map(([i, j]) => {
    const elA = chars[i];
    const elB = chars[j];
    const nameA = getName(elA);
    const nameB = getName(elB);
    const yawA = Number(elA.rot3d.y) || 0;
    const yawB = Number(elB.rot3d.y) || 0;
    const fwdA = { x: Math.sin(yawA), z: Math.cos(yawA) };
    const fwdB = { x: Math.sin(yawB), z: Math.cos(yawB) };
    const headingDot = fwdA.x * fwdB.x + fwdA.z * fwdB.z;

    const dx = (Number(elB.pos3d.x) || 0) - (Number(elA.pos3d.x) || 0);
    const dz = (Number(elB.pos3d.z) || 0) - (Number(elA.pos3d.z) || 0);
    const dist = Math.hypot(dx, dz);

    let relation;
    let distClause;
    if (dist < 0.05) {
      if (headingDot >= 0.65) relation = `[${nameA}] and [${nameB}] are facing the same direction`;
      else if (headingDot <= -0.65) relation = `[${nameA}] and [${nameB}] are facing opposite directions`;
      else relation = `[${nameA}] and [${nameB}] are angled differently`;
      distClause = 'same position / overlapping';
    } else {
      const dirX = dx / dist;
      const dirZ = dz / dist;
      const dotA = fwdA.x * dirX + fwdA.z * dirZ;
      const dotB = fwdB.x * (-dirX) + fwdB.z * (-dirZ);

      if (dotA >= 0.65 && dotB >= 0.65) {
        relation = `[${nameA}] and [${nameB}] are facing each other (face-to-face)`;
      } else if (dotA <= -0.65 && dotB <= -0.65) {
        relation = `[${nameA}] and [${nameB}] are back-to-back (facing away from each other)`;
      } else if (dotA >= 0.65 && dotB <= -0.65) {
        relation = `[${nameA}] is facing [${nameB}]'s back ([${nameB}] has their back turned away from [${nameA}])`;
      } else if (dotB >= 0.65 && dotA <= -0.65) {
        relation = `[${nameB}] is facing [${nameA}]'s back ([${nameA}] has their back turned away from [${nameB}])`;
      } else if (dotA >= 0.65) {
        relation = `[${nameA}] is facing [${nameB}]'s side ([${nameB}] is turned sideways relative to [${nameA}])`;
      } else if (dotB >= 0.65) {
        relation = `[${nameB}] is facing [${nameA}]'s side ([${nameA}] is turned sideways relative to [${nameB}])`;
      } else if (dotA <= -0.65) {
        relation = `[${nameA}] has their back turned to [${nameB}], while [${nameB}] is turned sideways relative to [${nameA}]`;
      } else if (dotB <= -0.65) {
        relation = `[${nameB}] has their back turned to [${nameA}], while [${nameA}] is turned sideways relative to [${nameB}]`;
      } else if (headingDot >= 0.65) {
        relation = `[${nameA}] and [${nameB}] are side-by-side facing the same direction`;
      } else if (headingDot <= -0.65) {
        relation = `[${nameA}] and [${nameB}] are side-by-side facing opposite directions`;
      } else {
        relation = `[${nameA}] and [${nameB}] are positioned side-by-side angled differently`;
      }

      const proximity = dist <= 1.1 ? 'close proximity' : (dist <= 2.4 ? 'conversational distance' : 'separated');
      distClause = `${dist.toFixed(1)}m apart (${proximity})`;
    }

    let orderClause = '';
    const xA = Number(elA.x ?? 0);
    const xB = Number(elB.x ?? 0);
    if (Math.abs(xA - xB) >= canvasW * 0.06) {
      const leftName = xA < xB ? nameA : nameB;
      const rightName = xA < xB ? nameB : nameA;
      orderClause = `; [${leftName}] on viewer's left, [${rightName}] on viewer's right`;
    }

    return `- ${relation}; ${distClause}${orderClause}.`;
  });
}

export function projectElementsForManifest(elements, nodeMap, camera, canvasW, canvasH) {
  camera.updateMatrixWorld(true);
  const tmp = new THREE.Vector3();

  elements.forEach((el) => {
    const node = nodeMap.get(el.id);
    if (!node) return;
    if (node.getCenterWorldPosition) {
      node.getCenterWorldPosition(tmp);
    } else {
      node.root.getWorldPosition(tmp);
    }

    const distMeters = camera.position.distanceTo(tmp);
    // Map realistic staging distance [1.6m .. 12m] -> [0 .. 100]
    const normDist = Math.round(Math.max(0, Math.min(100, ((distMeters - 1.6) / 10.4) * 100)));
    el.cameraDistance = normDist;
    el.depthPlane = depthPlaneFromDistance(normDist);

    const projected = tmp.clone().project(camera);
    const sx = (projected.x * 0.5 + 0.5) * canvasW;
    const sy = (-projected.y * 0.5 + 0.5) * canvasH;
    el.x = Math.round(Math.max(-200, Math.min(canvasW + 200, sx)));
    el.y = Math.round(Math.max(-200, Math.min(canvasH + 200, sy)));

    if (el.type === 'character') {
      el.facing = computeCameraRelativeFacing(node.root, camera);
    }
  });
}

export function buildLocalManifestText(state, cameraMeta, directorHint = '') {
  const subjects = [];
  const props = [];
  const lights = [];
  const notes = [];
  const featureLines = [];
  const charFeaturesMap = {};

  state.elements.forEach((el) => {
    if (el.type === 'prop' && (el.markerRole === 'character_feature' || el.subtype === 'marker')) {
      const targetChar = state.elements.find((x) => x.id === el.targetCharacterId && x.type === 'character');
      const charName = targetChar ? (targetChar.name || 'Character') : 'Subject';
      const bp = el.targetBodyPart || 'Targeted Body Area';
      const desc = (el.description && el.description.trim()) || el.label || 'distinctive detail';
      const feat = `[${bp}]: ${desc}`;
      if (targetChar) {
        if (!charFeaturesMap[targetChar.id]) charFeaturesMap[targetChar.id] = [];
        charFeaturesMap[targetChar.id].push(feat);
      }
      featureLines.push(`- [${charName}] -> ${feat}`);
    }
  });

  const sorted = [...state.elements].sort((a, b) => (a.cameraDistance ?? 50) - (b.cameraDistance ?? 50));
  const w = state.width || 1024;

  sorted.forEach((el) => {
    const hNorm = (el.x || w / 2) / w;
    let hPos = 'Center';
    if (hNorm < 0.35) hPos = 'Left';
    else if (hNorm > 0.65) hPos = 'Right';

    const dist = typeof el.cameraDistance === 'number' ? el.cameraDistance : 50;
    const planeKey = el.depthPlane || depthPlaneFromDistance(dist);
    const planeMeta = DEPTH_PLANE_META[planeKey] || DEPTH_PLANE_META.midground;
    const loc = `${planeMeta.label}-${hPos}`;

    if (el.type === 'character') {
      const facingMap = {
        front: 'FACING DIRECTLY TOWARD CAMERA (front view, chest and face visible)',
        back: 'FACING AWAY FROM CAMERA / BACK TO VIEWER (rear view)',
        left: "SIDE PROFILE FACING VIEWER'S LEFT (chest pointing left, back toward right)",
        right: "SIDE PROFILE FACING VIEWER'S RIGHT (chest pointing right, back toward left)",
        three_quarter_left: "FRONT THREE-QUARTER VIEW ANGLED LEFT (front/chest mostly visible)",
        three_quarter_right: "FRONT THREE-QUARTER VIEW ANGLED RIGHT (front/chest mostly visible)",
        back_three_quarter_left: "BACK THREE-QUARTER VIEW ANGLED AWAY LEFT (back/rear mostly visible)",
        back_three_quarter_right: "BACK THREE-QUARTER VIEW ANGLED AWAY RIGHT (back/rear mostly visible)",
      };
      const facingDesc = facingMap[el.facing] || facingMap.front;
      const isQuad = el.skeletonType === 'quadruped' || el.subtype === 'quadruped';
      const specs = [];
      if (isQuad && el.species) specs.push(`Species: ${el.species}`);
      if (!isQuad && el.gender) specs.push(`Figure: ${el.gender}`);
      if (!isQuad && el.stature) specs.push(`Stature: ${el.stature}`);
      if (el.age) specs.push(`Age: ${el.age}`);
      if (el.physicalHeight) specs.push(`Height: ${el.physicalHeight}`);
      if (el.physique) specs.push(`Build: ${el.physique}`);
      if (el.anatomy) specs.push(`Anatomy: ${el.anatomy}`);
      if (el.expression) specs.push(`Expression: ${el.expression}`);
      if (el.hair) specs.push(`Hair: ${el.hair}`);
      if (el.clothing) specs.push(`Clothing: ${el.clothing}`);
      if (el.details) specs.push(`Details: ${el.details}`);
      if (charFeaturesMap[el.id]) charFeaturesMap[el.id].forEach((f) => specs.push(`Feature ${f}`));
      if (el.lookingAtId) {
        const partMap = {
          head: 'face/head',
          torso: 'torso',
          hips: 'hips',
          hands: 'hands',
          l_hand: 'left hand',
          r_hand: 'right hand',
          legs: 'legs',
          feet: 'feet',
        };
        const modeSuffix = (el.gazeMode || 'eyes_only') === 'eyes_only' ? ' (eyes only, head independent)' : ' (head + eyes)';
        if (el.lookingAtId === '__camera__') {
          specs.push(`Gaze: Looking directly at camera${modeSuffix}`);
        } else {
          const target = state.elements.find((x) => x.id === el.lookingAtId);
          if (target) {
            const tName = target.name || target.specificType || target.label || 'target';
            const partText = target.type === 'character' ? `'s ${partMap[el.lookingAtPart || 'head'] || 'face/head'}` : '';
            specs.push(`Gaze: Looking directly at [${tName}]${partText}${modeSuffix}`);
          }
        }
      } else if (el.eyeGaze && (Math.abs(el.eyeGaze.x || 0) >= 5 || Math.abs(el.eyeGaze.y || 0) >= 5)) {
        const dirs = [];
        if (el.eyeGaze.x >= 5) dirs.push('left');
        else if (el.eyeGaze.x <= -5) dirs.push('right');
        if (el.eyeGaze.y >= 5) dirs.push('down');
        else if (el.eyeGaze.y <= -5) dirs.push('up');
        specs.push(`Gaze: Eyes glancing ${dirs.join(' and ')} (head independent)`);
      }
      const poseStr = el.poseName ? ` in ${el.poseName} stance` : '';
      const specText = specs.length ? `\n    ${specs.join('\n    ')}` : '';
      subjects.push(`- [${el.name || (isQuad ? 'Quadruped' : 'Person')}] in ${loc}: ${facingDesc}${poseStr} [dist=${dist}/100]${specText}`);
    } else if (el.type === 'prop') {
      if (el.markerRole === 'character_feature' || el.subtype === 'marker') return;
      const name = (el.specificType && el.specificType.trim()) || (el.label && el.label.trim()) || el.subtype || 'Prop';
      const desc = el.description && el.description.trim() ? ` (${el.description.trim()})` : '';
      props.push(`- [${name}${desc}] in ${loc} [dist=${dist}/100]`);
    } else if (el.type === 'light') {
      lights.push(`- Directional Light (${el.color || '#fde68a'}) at ${loc}`);
    } else if (el.type === 'note' && el.text) {
      notes.push(`- Directive: "${el.text}"`);
    }
  });

  const camParts = [];
  if (cameraMeta) {
    camParts.push(`${cameraMeta.angleLabel} (${cameraMeta.elevationDeg}°)`);
    camParts.push(`${cameraMeta.focalLengthMm}mm lens (${cameraMeta.fov}° FOV)`);
    if (Math.abs(cameraMeta.rollDeg || 0) >= 1.5) {
      camParts.push(`Dutch tilt ${cameraMeta.rollDeg}°`);
    }
  }

  let out = `[3D SPATIAL COMPOSITION MANIFEST]\nAspect Ratio: ${state.aspectRatio}\n`;
  if (camParts.length) out += `Camera: ${camParts.join(' · ')}\n`;
  if (state.environment && state.environment.trim()) {
    const t = state.environmentType && state.environmentType !== 'any' ? `[${state.environmentType.toUpperCase()}] ` : '';
    out += `Setting: ${t}${state.environment.trim()}\n`;
  }
  if (state.timeOfDay && state.timeOfDay.trim()) {
    out += `Time & Atmosphere: ${state.timeOfDay.trim()}\n`;
  }
  out += '\n';
  if (!state.elements.length) {
    out += 'Staged Elements: Empty 3D scene. Add a Person, Quadruped, or Prop to compose your shot.\n';
  }
  if (subjects.length) out += `Subjects (Front-to-Back):\n${subjects.join('\n')}\n\n`;
  const relLines = buildCharacterRelativeRelations(state.elements, w);
  if (relLines.length) out += `Character Relative Orientations & Spatial Relationships:\n${relLines.join('\n')}\n\n`;
  if (Array.isArray(state.interactions) && state.interactions.length > 0) {
    const intLines = state.interactions
      .map((att) => `- ${formatInteractionDescription(att, state.elements)}${att.status === 'stretched' ? ' [out of reach]' : ''}`)
      .filter(Boolean);
    if (intLines.length) out += `Interactions & Attachments:\n${intLines.join('\n')}\n\n`;
  }
  if (featureLines.length) out += `Targeted Body Features:\n${featureLines.join('\n')}\n\n`;
  if (props.length) out += `Props & Environment:\n${props.join('\n')}\n\n`;
  if (lights.length) out += `Lights:\n${lights.join('\n')}\n\n`;
  if (notes.length) out += `Notes:\n${notes.join('\n')}\n\n`;
  if (directorHint && directorHint.trim()) out += `Director Directives:\n${directorHint.trim()}\n`;
  return out.trim();
}
