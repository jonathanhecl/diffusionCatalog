import { getGenderDefaultColor, getDefaultHeightCmForElement } from './mannequin.js';
import { AGE_GROUP_LABELS, inferAgeGroup } from './presets-ui.js';
import { resolvePose3DByName, posePresetToPose3D } from './poses3d.js';
import { computeCameraCinematography, projectElementsForManifest } from './projection.js';

const FACING_TO_YAW = {
  front: 0,
  three_quarter_left: -Math.PI / 5,
  three_quarter_right: Math.PI / 5,
  left: -Math.PI / 2,
  right: Math.PI / 2,
  back_three_quarter_left: -Math.PI * 0.75,
  back_three_quarter_right: Math.PI * 0.75,
  back: Math.PI,
};

function isQuadEl(el) {
  const sub = (el.subtype || '').toLowerCase();
  return el.skeletonType === 'quadruped' || ['quadruped', 'dog', 'horse', 'cat'].includes(sub);
}

export function normalizeLegacyElement(el, idx = 0, canvasW = 1024) {
  const out = { ...el };
  if (!out.id) out.id = `el_${Date.now()}_${idx}`;
  out.type = (out.type || 'prop').toLowerCase();

  if (out.type === 'character' || out.type === 'silhouette') {
    out.type = 'character';
    if (isQuadEl(out)) {
      out.subtype = 'quadruped';
      out.skeletonType = 'quadruped';
      if (!out.species) {
        out.species = ['dog', 'horse', 'cat'].includes((el.subtype || '').toLowerCase()) ? el.subtype.toLowerCase() : 'dog';
      }
      if (!out.name) out.name = out.species.charAt(0).toUpperCase() + out.species.slice(1);
    } else {
      out.subtype = 'person';
      out.skeletonType = 'biped';
      const rawSub = (el.subtype || '').toLowerCase();
      if (!out.gender) out.gender = rawSub === 'female' ? 'female' : (rawSub === 'male' ? 'male' : 'male');
      if (!out.stature) out.stature = rawSub === 'child' ? 'child' : 'average';
      if (!out.ageGroup) out.ageGroup = inferAgeGroup(out);
      if (!out.age) out.age = AGE_GROUP_LABELS[out.ageGroup] || 'adult';
      if (!out.name) out.name = `Person ${idx + 1}`;
    }
    if (!out.physicalHeight) out.physicalHeight = `${getDefaultHeightCmForElement(out)} cm`;
    if (!out.color) out.color = getGenderDefaultColor(out);
    if (!out.gazeMode) out.gazeMode = 'eyes_only';
    if (!out.lookingAtPart) out.lookingAtPart = 'head';
    if (out.posePolicy !== 'fixed' && out.posePolicy !== 'adaptive') out.posePolicy = 'adaptive';
    if (!out.pose3d) {
      const preset = resolvePose3DByName(out.poseName, out.skeletonType === 'quadruped');
      out.pose3d = posePresetToPose3D(preset);
      if (!out.poseName) {
        out.poseName = out.skeletonType === 'quadruped' ? 'Quadruped: Standing Alert' : 'Standing Idle';
      }
    }
    if (!out.basePoseName && out.poseName) out.basePoseName = out.poseName;
  } else if (out.type === 'prop') {
    const sub = (out.subtype || 'object').toLowerCase();
    const valid = ['vehicle', 'architecture', 'furniture', 'nature', 'object', 'marker'];
    if (!valid.includes(sub)) {
      if (['sofa', 'chair', 'table', 'bed', 'desk', 'bench', 'couch', 'throne'].includes(sub)) {
        out.subtype = 'furniture';
        if (!out.specificType) out.specificType = sub;
      } else if (['car', 'truck', 'carriage', 'stagecoach', 'boat'].includes(sub)) {
        out.subtype = 'vehicle';
        if (!out.specificType) out.specificType = sub;
      } else if (['door', 'doorway', 'window', 'stairs', 'ladder', 'archway', 'pillar'].includes(sub)) {
        out.subtype = 'architecture';
        if (!out.specificType) out.specificType = sub;
      } else if (['tree', 'rock', 'boulder', 'bush'].includes(sub)) {
        out.subtype = 'nature';
        if (!out.specificType) out.specificType = sub;
      } else {
        out.subtype = 'object';
        if (!out.specificType && sub !== 'circle' && sub !== 'generic') out.specificType = sub;
      }
    }
    if (out.subtype === 'marker' || out.markerRole === 'character_feature') {
      out.markerRole = 'character_feature';
    } else if (!out.markerRole) {
      out.markerRole = 'environment';
    }
  } else if (out.type === 'light') {
    if (!out.color) out.color = '#fde68a';
  } else if (out.type === 'note') {
    if (!out.text) out.text = out.label || 'Directive Note';
  }

  // Hydrate 3D position/rotation/scale if missing (legacy 2D or Image-to-Scene payload)
  if (!out.pos3d || typeof out.pos3d.x !== 'number') {
    const w = canvasW || 1024;
    const centerX = (typeof out.x === 'number' ? out.x : w / 2) + (out.width ? out.width * 0.15 : 0);
    const xNorm = Math.max(0, Math.min(1, centerX / w));
    const worldX = (xNorm - 0.5) * 4.6;
    const dist = typeof out.cameraDistance === 'number' ? out.cameraDistance : 50;
    const worldZ = 1.6 - (dist / 100) * 5.2;
    const worldY = out.type === 'light' ? 3.1 : (out.type === 'note' ? 2.25 : 0);
    out.pos3d = {
      x: Number(worldX.toFixed(3)),
      y: worldY,
      z: Number(worldZ.toFixed(3)),
    };
  }
  if (!out.rot3d || typeof out.rot3d.y !== 'number') {
    const yaw = out.facing && FACING_TO_YAW[out.facing] !== undefined ? FACING_TO_YAW[out.facing] : 0;
    out.rot3d = { x: 0, y: yaw, z: 0 };
  }
  if (!out.scale3d || typeof out.scale3d.x !== 'number') {
    const s = typeof out.scale === 'number' && out.scale > 0.2 ? Math.min(4.0, out.scale) : 1.0;
    out.scale3d = { x: s, y: s, z: s };
  }
  if (typeof out.scale !== 'number' || out.scale <= 0) {
    out.scale = out.scale3d.x || 1.0;
  }

  return out;
}

export function hydrateSceneTo3D(rawScene) {
  if (!rawScene || typeof rawScene !== 'object') {
    return {
      aspectRatio: '4:3',
      width: 1024,
      height: 768,
      studioTheme: 'light',
      translucent: false,
      environmentType: 'any',
      environment: '',
      timeOfDay: '',
      directorNote: '',
      camera3d: null,
      elements: [],
    };
  }

  const canvasW = rawScene.canvasWidth || 1024;
  const canvasH = rawScene.canvasHeight || 768;
  const rawEls = Array.isArray(rawScene.elements) ? rawScene.elements : [];

  const elements = rawEls
    .filter((e) => e && typeof e === 'object' && e.type !== 'camera')
    .map((e, i) => normalizeLegacyElement(e, i, canvasW));

  const validIds = new Set(elements.map((e) => e.id));
  const interactions = Array.isArray(rawScene.interactions)
    ? rawScene.interactions.filter((a) => a && validIds.has(a.sourceId) && validIds.has(a.targetId))
    : [];

  return {
    aspectRatio: rawScene.aspectRatio || '4:3',
    width: canvasW,
    height: canvasH,
    studioTheme: rawScene.studioTheme || 'light',
    translucent: Boolean(rawScene.translucent),
    environmentType: rawScene.environmentType || 'any',
    environment: rawScene.environment || '',
    timeOfDay: rawScene.timeOfDay || '',
    directorNote: rawScene.directorNote || '',
    camera3d: rawScene.camera3d || null,
    elements,
    interactions,
  };
}

export function serializeScene3D(state, engine, directorNote = '') {
  const cameraMeta = computeCameraCinematography(
    engine.camera,
    engine.controls,
    engine.cameraRollDeg,
    engine.activeCameraPreset
  );

  // Sync live transforms & poses from Three.js nodes back onto element DTOs
  state.elements.forEach((el) => {
    const node = engine.nodeMap.get(el.id);
    if (!node) return;
    const p = node.root.position;
    const r = node.root.rotation;
    const s = node.root.scale;
    el.pos3d = { x: Number(p.x.toFixed(4)), y: Number(p.y.toFixed(4)), z: Number(p.z.toFixed(4)) };
    el.rot3d = { x: Number(r.x.toFixed(4)), y: Number(r.y.toFixed(4)), z: Number(r.z.toFixed(4)) };
    el.scale3d = { x: Number(s.x.toFixed(4)), y: Number(s.y.toFixed(4)), z: Number(s.z.toFixed(4)) };
    el.scale = el.scale3d.x;
    if (el.type === 'character' && node.getPose3D) {
      el.pose3d = node.getPose3D();
    }
  });

  projectElementsForManifest(state.elements, engine.nodeMap, engine.camera, state.width, state.height);

  return {
    sceneVersion: 2,
    aspectRatio: state.aspectRatio,
    canvasWidth: state.width,
    canvasHeight: state.height,
    studioTheme: state.studioTheme,
    translucent: Boolean(state.translucent),
    camera3d: cameraMeta,
    environmentType: state.environmentType || 'any',
    environment: state.environment || '',
    timeOfDay: state.timeOfDay || '',
    directorNote: directorNote || '',
    elements: state.elements.map((el) => ({ ...el })),
    interactions: Array.isArray(state.interactions) ? state.interactions.map((a) => ({ ...a })) : [],
  };
}
