import { Director3DEngine } from './engine.js';
import {
  PASTEL_PALETTE,
  GENDER_COLORS,
  getGenderDefaultColor,
  BIPED_JOINT_NAMES,
  QUADRUPED_JOINT_NAMES,
  getDefaultHeightCmForElement,
  parsePhysicalHeightMeters,
} from './mannequin.js';
import {
  BIPED_POSES_3D,
  QUADRUPED_POSES_3D,
  resolvePose3DByName,
  posePresetToPose3D,
  mirrorPose3D,
  clampJointEuler,
  normalizePoseCategory,
  createPose3DThumbnailSVG,
} from './poses3d.js';
import { hydrateSceneTo3D, serializeScene3D } from './compat.js';
import {
  DEPTH_PLANE_META,
  projectElementsForManifest,
  buildLocalManifestText,
} from './projection.js';
import { initPresetsUI, PROP_CATEGORY_META, STATURE_PRESETS, AGE_GROUP_LABELS, inferAgeGroup } from './presets-ui.js';
import {
  SOURCE_PARTS_BIPED,
  SOURCE_PARTS_QUAD,
  TARGET_PARTS_BY_KIND,
  SPOTS_BY_PART,
  classifyAttachmentKind,
  getTargetKindForElement,
  captureExactLocalOffset,
  formatInteractionDescription,
} from './interactions3d.js';

const ASPECT_DIMENSIONS = {
  '4:3': [1024, 768],
  '3:4': [768, 1024],
  '16:9': [1280, 720],
  '9:16': [720, 1280],
  '1:1': [1024, 1024],
  '21:9': [1344, 576],
};

function notify(msg, type = 'info') {
  if (typeof window.showToast === 'function') window.showToast(msg, type);
}

function isTypingInInput(target) {
  if (!target) return false;
  const tag = (target.tagName || '').toUpperCase();
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target.isContentEditable;
}

function initDirector3D() {
  const mountEl = document.getElementById('director3dMount');
  if (!mountEl) return;

  const initData = window.__DIRECTOR_INIT__ || {};
  const state = {
    compositionId: Number(initData.compositionId || 0),
    aspectRatio: '4:3',
    width: 1024,
    height: 768,
    studioTheme: 'light',
    translucent: false,
    environmentType: 'any',
    environment: '',
    timeOfDay: '',
    elements: [],
    interactions: [],
    selectedId: null,
    theaterMode: false,
  };

  let currentAbortController = null;
  let customPosesCache = [];

  const engine = new Director3DEngine(mountEl, {
    onSelect: (id, meta) => {
      state.selectedId = id;
      updateInspector();
      if (meta?.jointName) selectJointInUI(meta.jointName);
    },
    onSceneMutated: () => {
      syncTransformInputs();
      syncJointSlidersFromRig();
      syncHeadEyeSlidersFromRig();
      const el = getSelectedElement();
      if (el?.type === 'character') engine.nodeMap.get(el.id)?.repositionBubble?.();
      updateManifestPreview();
    },
    onTransformEnd: () => {
      syncStateFromEngine();
      renderActiveAttachments();
      updateManifestPreview();
    },
    onInteractionsSolved: () => {
      renderActiveAttachments();
    },
    onCameraChange: (camMeta) => {
      updateCameraHUD(camMeta);
      engine.updateAllGazeTargets();
      updateManifestPreview();
    },
  });

  function getSelectedElement() {
    if (!state.selectedId) return null;
    return state.elements.find((e) => e.id === state.selectedId) || null;
  }

  function syncStateFromEngine() {
    state.elements.forEach((el) => {
      const node = engine.nodeMap.get(el.id);
      if (!node) return;
      el.pos3d = {
        x: Number(node.root.position.x.toFixed(4)),
        y: Number(node.root.position.y.toFixed(4)),
        z: Number(node.root.position.z.toFixed(4)),
      };
      el.rot3d = {
        x: Number(node.root.rotation.x.toFixed(4)),
        y: Number(node.root.rotation.y.toFixed(4)),
        z: Number(node.root.rotation.z.toFixed(4)),
      };
      el.scale3d = {
        x: Number(node.root.scale.x.toFixed(4)),
        y: Number(node.root.scale.y.toFixed(4)),
        z: Number(node.root.scale.z.toFixed(4)),
      };
      el.scale = el.scale3d.x;
      if (el.type === 'character' && node.getPose3D) {
        el.pose3d = node.getPose3D();
      }
    });
  }

  function updateEmptyHint() {
    const hint = document.getElementById('emptyScene3dHint');
    if (hint) hint.style.display = state.elements.length === 0 ? 'flex' : 'none';
  }

  function updateEnvironmentHUD() {
    const badge = document.getElementById('canvasEnvironmentBadge');
    const txt = document.getElementById('canvasEnvText');
    if (!badge || !txt) return;
    const parts = [];
    if (state.environment?.trim()) parts.push(state.environment.trim());
    if (state.timeOfDay?.trim()) parts.push(state.timeOfDay.trim());
    if (parts.length) {
      txt.textContent = parts.join(' · ');
      badge.style.display = 'inline-flex';
    } else {
      badge.style.display = 'none';
    }
  }

  function updateCameraHUD(camMeta) {
    const hud = document.getElementById('cameraTelemetryPill');
    if (!hud || !camMeta) return;
    const rollStr = Math.abs(camMeta.rollDeg || 0) >= 1.5 ? ` · Tilt ${camMeta.rollDeg}°` : '';
    hud.textContent = `${camMeta.focalLengthMm}mm · ${camMeta.angleLabel} (${camMeta.elevationDeg}°)${rollStr}`;
  }

  function updateManifestPreview() {
    const viewer = document.getElementById('manifestViewer');
    if (!viewer) return;
    projectElementsForManifest(state.elements, engine.nodeMap, engine.camera, state.width, state.height);
    const camMeta = engine.getCameraMeta();
    const hint = document.getElementById('directorUserHint')?.value || '';
    viewer.textContent = buildLocalManifestText(state, camMeta, hint);

    // Update live computed depth/framing badge for selected element
    const el = getSelectedElement();
    const badge = document.getElementById('propFramingBadge');
    const distVal = document.getElementById('depthDistanceVal');
    if (el && badge) {
      const planeKey = el.depthPlane || 'midground';
      const meta = DEPTH_PLANE_META[planeKey] || DEPTH_PLANE_META.midground;
      badge.textContent = meta.label;
      badge.style.borderColor = meta.border;
      badge.style.color = meta.color;
    }
    if (el && distVal) {
      distVal.textContent = `${el.cameraDistance ?? 50}`;
    }
  }

  function setAspectRatio(ratio) {
    const dims = ASPECT_DIMENSIONS[ratio] || ASPECT_DIMENSIONS['4:3'];
    state.aspectRatio = ASPECT_DIMENSIONS[ratio] ? ratio : '4:3';
    state.width = dims[0];
    state.height = dims[1];
    mountEl.style.aspectRatio = `${dims[0]} / ${dims[1]}`;

    document.querySelectorAll('.aspect-btn').forEach((btn) => {
      const active = btn.getAttribute('data-ratio') === state.aspectRatio;
      btn.classList.toggle('active', active);
      btn.style.background = active ? 'var(--accent-primary)' : '';
      btn.style.color = active ? 'var(--accent-primary-text)' : '';
      btn.style.borderColor = active ? 'var(--accent-primary)' : '';
    });

    requestAnimationFrame(() => {
      engine.resize();
      updateManifestPreview();
    });
  }

  function isValidPose3D(obj) {
    if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return false;
    // Reject legacy 2D percentage-coordinate poses (values like x: 50, y: 28)
    for (const [k, val] of Object.entries(obj)) {
      if (k === '_hipsOffsetY') continue;
      if (!val || typeof val !== 'object') return false;
      if (Math.abs(val.x || 0) > 6.5 || Math.abs(val.y || 0) > 6.5 || Math.abs(val.z || 0) > 6.5) {
        return false;
      }
      if (val.z === undefined) return false;
    }
    return true;
  }

  // --- Pose Application & Shelves ---
  function applyPoseByName(poseName) {
    const el = getSelectedElement();
    if (!el || el.type !== 'character') {
      notify('Select a character first to apply a pose.', 'info');
      return false;
    }
    const isQuad = el.skeletonType === 'quadruped';
    const builtInDict = isQuad ? QUADRUPED_POSES_3D : BIPED_POSES_3D;
    let pose3d = null;
    // Prefer built-in 3D pose definitions over legacy 2D seeded DB poses with matching names
    if (!builtInDict[poseName]) {
      const customMatch = customPosesCache.find((p) => p.name === poseName);
      if (customMatch) {
        try {
          const parsed = JSON.parse(customMatch.pose_json);
          if (isValidPose3D(parsed)) pose3d = parsed;
        } catch (_) {}
      }
    }
    if (!pose3d) {
      const preset = resolvePose3DByName(poseName, isQuad);
      pose3d = posePresetToPose3D(preset);
    }

    el.poseName = poseName;
    el.pose3d = pose3d;
    el.basePoseName = poseName;
    el.basePose3d = JSON.parse(JSON.stringify(pose3d));
    el._wasAdapted = false;
    el._wasElevated = false;
    const node = engine.nodeMap.get(el.id);
    if (node) {
      node.applyPose3D(pose3d);
      const isAirborne = (pose3d?._hipsOffsetY?.y || 0) > 0.05 || poseName.toLowerCase().includes('hang');
      if (!isAirborne) node.snapToFloor?.();
      node.syncIKHandles?.();
      node.repositionBubble?.();
    }
    const poseInput = document.getElementById('charPoseInput');
    if (poseInput) poseInput.value = poseName;
    const sel = document.getElementById('posePresetSelect');
    if (sel) sel.value = poseName;
    engine.runInteractions({ allowPostureAdapt: true });
    syncJointSlidersFromRig();
    syncHeadEyeSlidersFromRig();
    updateManifestPreview();
    return true;
  }

  function populatePoseDropdownAndShelves() {
    const sel = document.getElementById('posePresetSelect');
    if (sel) {
      sel.innerHTML = '<option value="">-- Quick 3D Pose --</option>';
      if (customPosesCache.length > 0) {
        const cg = document.createElement('optgroup');
        cg.label = 'Saved Custom Poses';
        customPosesCache.forEach((p) => {
          const opt = document.createElement('option');
          opt.value = p.name;
          opt.textContent = p.name;
          cg.appendChild(opt);
        });
        sel.appendChild(cg);
      }
      const bg = document.createElement('optgroup');
      bg.label = 'Biped 3D Poses';
      Object.keys(BIPED_POSES_3D).forEach((name) => {
        const opt = document.createElement('option');
        opt.value = name;
        opt.textContent = name;
        bg.appendChild(opt);
      });
      sel.appendChild(bg);

      const qg = document.createElement('optgroup');
      qg.label = 'Quadruped 3D Poses';
      Object.keys(QUADRUPED_POSES_3D).forEach((name) => {
        const opt = document.createElement('option');
        opt.value = name;
        opt.textContent = name;
        qg.appendChild(opt);
      });
      sel.appendChild(qg);
    }

    const bipedGrid = document.getElementById('quickPoseGridFront');
    if (bipedGrid) {
      bipedGrid.innerHTML = '';
      Object.keys(BIPED_POSES_3D).forEach((name) => {
        const shortLabel = name
          .replace('Holding Hand (Left)', 'Hold Hand L')
          .replace('Holding Hand (Right)', 'Hold Hand R')
          .replace('Sitting Cross-Legged (Lotus)', 'Lotus Sit')
          .replace('Sitting Legs Forward', 'Legs Front')
          .replace('Sitting Relaxed', 'Sit Relaxed')
          .replace('Walking / Striding', 'Walk')
          .replace('Running / Sprint', 'Run')
          .replace('Crouching Action', 'Crouch')
          .replace('Reaching Dynamic', 'Reach Up')
          .replace('Hands Up (Surrender / Cheer)', 'Hands Up')
          .replace('Hands on Face (Shock)', 'Hands Face')
          .replace('Boxing Guard (Defense)', 'Boxing')
          .replace('Kneeling (Both Knees)', 'Kneel 2')
          .replace('Kneeling (One Knee)', 'Kneel 1')
          .replace('Kneeling on Heels', 'Kneel Heels')
          .replace('Sitting: Hugging Knees', 'Hug Knees')
          .replace('Sitting: Horseback Riding', 'Horseback')
          .replace('Lying on Side (Reclined)', 'Side Lie')
          .replace('Lying Prone (Stomach)', 'Prone Lie')
          .replace('Deep Squat (Gym)', 'Squat')
          .replace('Soccer Kick', 'Kick')
          .replace('Standing Embrace (Hug)', 'Hug')
          .replace('Handshake (Greeting)', 'Handshake')
          .replace('Waving Hello', 'Wave')
          .replace('Superhero Flight', 'Flight')
          .replace('Mid-Air Jump / Leap', 'Air Leap')
          .replace('Floating / Levitating', 'Levitate')
          .replace('Hero Landing', 'Hero Land')
          .replace('Combat Stance', 'Combat')
          .replace('Crawling / All Fours', 'Crawl')
          .replace('High Kick (Martial Arts)', 'High Kick')
          .replace('Hanging / Suspended', 'Hang')
          .replace('Victory (Chest Out)', 'Victory')
          .replace('Warrior II (Yoga Pose)', 'Warrior II')
          .replace('Defeated (Collapsed)', 'Defeated')
          .replace('Pointing Forward', 'Point')
          .replace(/\s*\([^)]*\)/g, '');
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'btn-ghost quick-pose-btn';
        btn.style.cssText = 'padding:4px 3px;font-size:9.5px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;';
        btn.title = name;
        btn.textContent = shortLabel;
        btn.addEventListener('click', () => applyPoseByName(name));
        bipedGrid.appendChild(btn);
      });
    }

    const quadGrid = document.getElementById('quickPoseGridQuadrupedFront');
    if (quadGrid) {
      quadGrid.innerHTML = '';
      Object.keys(QUADRUPED_POSES_3D).forEach((name) => {
        const shortLabel = name.replace('Quadruped: ', '');
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'btn-ghost quick-pose-btn';
        btn.style.cssText = 'padding:4px 4px;font-size:10px;color:#34d399;border-color:rgba(52,211,153,0.3);';
        btn.title = name;
        btn.textContent = shortLabel;
        btn.addEventListener('click', () => applyPoseByName(name));
        quadGrid.appendChild(btn);
      });
    }
  }

  // --- Add / Duplicate / Delete Elements ---
  function addElement(type, subtype) {
    const id = `el_${Date.now()}_${Math.floor(Math.random() * 1000)}`;
    const existingCount = state.elements.length;
    const charCount = state.elements.filter((e) => e.type === 'character').length;
    const staggerX = charCount === 0 ? 0 : (charCount % 2 === 1 ? 0.62 : -0.62) * Math.ceil(charCount / 2);

    let el = {
      id,
      type,
      subtype,
      pos3d: { x: 0, y: 0, z: 0 },
      rot3d: { x: 0, y: 0, z: 0 },
      scale3d: { x: 1, y: 1, z: 1 },
      scale: 1.0,
      layer: existingCount + 1,
    };

    if (type === 'character') {
      const isQuad = subtype === 'quadruped';
      if (isQuad) {
        const quadIdx = state.elements.filter((e) => e.type === 'character' && e.skeletonType === 'quadruped').length;
        const letter = String.fromCharCode(65 + (quadIdx % 26));
        el = {
          ...el,
          subtype: 'quadruped',
          skeletonType: 'quadruped',
          species: 'dog',
          name: `Quadruped ${letter}`,
          physicalHeight: '75 cm',
          color: GENDER_COLORS.quadruped,
          poseName: 'Quadruped: Standing Alert',
          posePolicy: 'adaptive',
          basePoseName: 'Quadruped: Standing Alert',
          pose3d: posePresetToPose3D(QUADRUPED_POSES_3D['Quadruped: Standing Alert']),
          basePose3d: posePresetToPose3D(QUADRUPED_POSES_3D['Quadruped: Standing Alert']),
          gazeMode: 'eyes_only',
          lookingAtPart: 'head',
          eyeGaze: { x: 0, y: 0, z: 0 },
          pos3d: { x: staggerX || 0.95, y: 0, z: 0.25 },
        };
      } else {
        const bipedIdx = state.elements.filter((e) => e.type === 'character' && e.skeletonType !== 'quadruped').length;
        const letter = String.fromCharCode(65 + (bipedIdx % 26));
        const gender = 'male';
        el = {
          ...el,
          subtype: 'person',
          skeletonType: 'biped',
          gender,
          ageGroup: 'adult',
          age: AGE_GROUP_LABELS.adult,
          stature: 'average',
          name: `Person ${letter}`,
          expression: '',
          physicalHeight: '170 cm',
          color: getGenderDefaultColor({ gender }),
          poseName: 'Standing Idle',
          posePolicy: 'adaptive',
          basePoseName: 'Standing Idle',
          pose3d: posePresetToPose3D(BIPED_POSES_3D['Standing Idle']),
          basePose3d: posePresetToPose3D(BIPED_POSES_3D['Standing Idle']),
          gazeMode: 'eyes_only',
          lookingAtPart: 'head',
          eyeGaze: { x: 0, y: 0, z: 0 },
          pos3d: { x: bipedIdx === 0 ? -0.34 : (bipedIdx === 1 ? 0.34 : staggerX), y: 0, z: 0 },
        };
      }
    } else if (type === 'prop') {
      const isMarker = subtype === 'marker';
      const meta = PROP_CATEGORY_META[subtype] || PROP_CATEGORY_META.object;
      const activeChar = state.elements.find((e) => e.id === state.selectedId && e.type === 'character')
        || state.elements.find((e) => e.type === 'character');
      el = {
        ...el,
        markerRole: isMarker ? 'character_feature' : 'environment',
        specificType: isMarker ? 'robotic arm' : (meta.examples[0] || ''),
        label: isMarker ? 'Feature' : meta.shortLabel,
        description: '',
        targetCharacterId: isMarker && activeChar ? activeChar.id : '',
        targetBodyPart: isMarker ? 'l_elbow' : '',
        pos3d: { x: isMarker ? 0 : (existingCount % 3 - 1) * 1.1, y: isMarker ? 1.2 : 0, z: isMarker ? 0 : -1.1 },
      };
    } else if (type === 'light') {
      el = {
        ...el,
        lightType: 'Directional Key Light',
        color: '#fde68a',
        pos3d: { x: 2.2, y: 3.1, z: 2.4 },
      };
    } else if (type === 'note') {
      el = {
        ...el,
        text: 'Director note here',
        pos3d: { x: 0, y: 2.25, z: 0 },
      };
    }

    state.elements.push(el);
    engine.syncElements(state.elements);
    updateEmptyHint();
    engine.selectElement(el.id);
    updateManifestPreview();
  }

  function deleteSelectedElement() {
    if (!state.selectedId) return;
    const deletedId = state.selectedId;
    const idx = state.elements.findIndex((e) => e.id === deletedId);
    if (idx === -1) return;
    const affectedIds = new Set();
    state.interactions.forEach((a) => {
      if (a.sourceId === deletedId) affectedIds.add(a.targetId);
      if (a.targetId === deletedId) affectedIds.add(a.sourceId);
    });
    state.elements.splice(idx, 1);
    state.interactions = state.interactions.filter((a) => a.sourceId !== deletedId && a.targetId !== deletedId);
    state.selectedId = null;
    engine.setInteractions(state.interactions);
    engine.syncElements(state.elements);
    affectedIds.forEach((entityId) => {
      const stillLinked = state.interactions.some((a) => a.sourceId === entityId || a.targetId === entityId);
      if (!stillLinked) {
        const ent = state.elements.find((x) => x.id === entityId);
        if (ent && ent.type === 'character' && (ent._wasAdapted || ent._wasElevated)) {
          engine.restoreCharacterBasePosture(ent);
        }
      }
    });
    updateEmptyHint();
    updateInspector();
    updateManifestPreview();
  }

  function duplicateSelectedElement() {
    const src = getSelectedElement();
    if (!src) return;
    syncStateFromEngine();
    const copy = JSON.parse(JSON.stringify(src));
    copy.id = `el_${Date.now()}_${Math.floor(Math.random() * 1000)}`;
    if (copy.name) copy.name += ' Copy';
    copy.pos3d = { x: (src.pos3d?.x || 0) + 0.65, y: src.pos3d?.y || 0, z: (src.pos3d?.z || 0) };
    if (copy.type === 'character') {
      const charIdx = state.elements.filter((e) => e.type === 'character').length;
      copy.color = PASTEL_PALETTE[charIdx % PASTEL_PALETTE.length];
    }
    state.elements.push(copy);
    engine.syncElements(state.elements);
    updateEmptyHint();
    engine.selectElement(copy.id);
    updateManifestPreview();
  }

  // --- Inspector UI Sync ---
  function populateJointSelector(el) {
    const sel = document.getElementById('fkJointSelect');
    if (!sel || !el || el.type !== 'character') return;
    const names = el.skeletonType === 'quadruped' ? QUADRUPED_JOINT_NAMES : BIPED_JOINT_NAMES;
    const prev = sel.value;
    sel.innerHTML = '';
    names.forEach((n) => {
      const opt = document.createElement('option');
      opt.value = n;
      opt.textContent = n.replace(/_/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
      sel.appendChild(opt);
    });
    if (names.includes(prev)) sel.value = prev;
    else sel.value = el.skeletonType === 'quadruped' ? 'head' : 'head';
  }

  function selectJointInUI(jointName) {
    const sel = document.getElementById('fkJointSelect');
    if (!sel) return;
    if (Array.from(sel.options).some((o) => o.value === jointName)) {
      sel.value = jointName;
      syncJointSlidersFromRig();
    }
  }

  function syncJointSlidersFromRig() {
    const el = getSelectedElement();
    const sel = document.getElementById('fkJointSelect');
    if (!el || el.type !== 'character' || !sel) return;
    const node = engine.nodeMap.get(el.id);
    const j = node?.joints?.[sel.value];
    if (!j) return;
    const toDeg = (rad) => Math.round((rad * 180) / Math.PI);
    const rx = document.getElementById('fkRotX');
    const ry = document.getElementById('fkRotY');
    const rz = document.getElementById('fkRotZ');
    const vx = document.getElementById('fkRotXVal');
    const vy = document.getElementById('fkRotYVal');
    const vz = document.getElementById('fkRotZVal');
    if (rx) rx.value = toDeg(j.rotation.x);
    if (ry) ry.value = toDeg(j.rotation.y);
    if (rz) rz.value = toDeg(j.rotation.z);
    if (vx) vx.textContent = `${toDeg(j.rotation.x)}°`;
    if (vy) vy.textContent = `${toDeg(j.rotation.y)}°`;
    if (vz) vz.textContent = `${toDeg(j.rotation.z)}°`;
  }

  function syncTransformInputs() {
    const el = getSelectedElement();
    if (!el) return;
    const node = engine.nodeMap.get(el.id);
    if (!node) return;
    const yawDeg = Math.round((node.root.rotation.y * 180) / Math.PI);
    const sc = Number(node.root.scale.x.toFixed(2));
    const rSlider = document.getElementById('propRotateSlider');
    const rVal = document.getElementById('propRotateVal');
    const sSlider = document.getElementById('propScaleSlider');
    const sVal = document.getElementById('propScaleVal');
    const posX = document.getElementById('propPosX');
    const posY = document.getElementById('propPosY');
    const posZ = document.getElementById('propPosZ');
    if (rSlider) rSlider.value = Math.max(-180, Math.min(180, ((yawDeg + 180) % 360 + 360) % 360 - 180));
    if (rVal) rVal.textContent = `${yawDeg}°`;
    if (sSlider) sSlider.value = sc;
    if (sVal) sVal.textContent = `${sc.toFixed(2)}x`;
    if (posX) posX.value = node.root.position.x.toFixed(2);
    if (posY) posY.value = node.root.position.y.toFixed(2);
    if (posZ) posZ.value = node.root.position.z.toFixed(2);
  }

  function syncHeadEyeSlidersFromRig() {
    const el = getSelectedElement();
    if (!el || el.type !== 'character') return;
    const node = engine.nodeMap.get(el.id);
    if (!node) return;
    const toDeg = (rad) => Math.round((rad * 180) / Math.PI);
    const head = node.joints?.head;
    if (head) {
      const hy = Math.max(-75, Math.min(75, toDeg(head.rotation.y)));
      const hp = Math.max(-40, Math.min(45, toDeg(head.rotation.x)));
      const hr = Math.max(-30, Math.min(30, toDeg(head.rotation.z)));
      const setS = (id, valId, v) => {
        const s = document.getElementById(id);
        const l = document.getElementById(valId);
        if (s) s.value = String(v);
        if (l) l.textContent = `${v}°`;
      };
      setS('headYawSlider', 'headYawVal', hy);
      setS('headPitchSlider', 'headPitchVal', hp);
      setS('headRollSlider', 'headRollVal', hr);
    }
    if (node.getEyeGaze) {
      const eg = node.getEyeGaze();
      const ey = Math.max(-35, Math.min(35, toDeg(eg.yaw)));
      const ep = Math.max(-25, Math.min(25, toDeg(eg.pitch)));
      const sY = document.getElementById('eyeYawSlider');
      const vY = document.getElementById('eyeYawVal');
      const sP = document.getElementById('eyePitchSlider');
      const vP = document.getElementById('eyePitchVal');
      if (sY) sY.value = String(ey);
      if (vY) vY.textContent = `${ey}°`;
      if (sP) sP.value = String(ep);
      if (vP) vP.textContent = `${ep}°`;
    }
  }

  function updateLookAtPartVisibility(el) {
    const wrap = document.getElementById('charLookingAtPartWrap');
    const sel = document.getElementById('charLookingAtPartSelect');
    if (!wrap || !el) return;
    if (!el.lookingAtId || el.lookingAtId === '__camera__') {
      wrap.style.display = 'none';
      return;
    }
    const target = state.elements.find((x) => x.id === el.lookingAtId);
    const isBipedTarget = target && target.type === 'character' && target.skeletonType !== 'quadruped';
    wrap.style.display = isBipedTarget ? 'flex' : 'none';
    if (sel) sel.value = el.lookingAtPart || 'head';
  }

  function updateInspector() {
    const el = getSelectedElement();
    const noSel = document.getElementById('noSelectionMsg');
    const controls = document.getElementById('selectionControls');
    const badge = document.getElementById('charSelectedBadge');
    const facingGrp = document.getElementById('facingControlGroup');
    const lookingGrp = document.getElementById('lookingAtControlGroup');
    const headEyeGrp = document.getElementById('headEyeControlGroup');
    const attachGrp = document.getElementById('attachControlGroup');
    const poseGrp = document.getElementById('poseControlGroup');
    const fkGrp = document.getElementById('fkJointControlGroup');
    const charPanel = document.getElementById('charCustomizationPanel');
    const propGrp = document.getElementById('propControlGroup');
    const noteGrp = document.getElementById('noteControlGroup');
    const colorRow = document.getElementById('elColorRow');
    const colorPicker = document.getElementById('elColorPicker');

    if (!el) {
      if (noSel) noSel.style.display = 'block';
      if (controls) controls.style.display = 'none';
      if (badge) badge.textContent = '';
      return;
    }

    if (noSel) noSel.style.display = 'none';
    if (controls) controls.style.display = 'flex';
    if (badge) badge.textContent = el.name || el.specificType || el.label || el.type;

    syncTransformInputs();
    if (colorRow && colorPicker) {
      const hasColor = el.type === 'character' || el.type === 'prop' || el.type === 'light';
      colorRow.style.display = hasColor ? 'flex' : 'none';
      if (hasColor) colorPicker.value = el.color || '#8fa89f';
    }

    const isChar = el.type === 'character';
    const isQuad = isChar && el.skeletonType === 'quadruped';
    if (facingGrp) facingGrp.style.display = isChar ? 'flex' : 'none';
    if (lookingGrp) lookingGrp.style.display = isChar ? 'flex' : 'none';
    if (headEyeGrp) headEyeGrp.style.display = isChar ? 'flex' : 'none';
    if (attachGrp) attachGrp.style.display = isChar ? 'flex' : 'none';
    if (poseGrp) poseGrp.style.display = isChar ? 'flex' : 'none';
    if (fkGrp) fkGrp.style.display = isChar ? 'flex' : 'none';
    if (charPanel) charPanel.style.display = isChar ? 'flex' : 'none';
    if (propGrp) propGrp.style.display = el.type === 'prop' ? 'flex' : 'none';
    if (noteGrp) noteGrp.style.display = el.type === 'note' ? 'flex' : 'none';

    if (isChar) {
      const personId = document.getElementById('personIdentityGroup');
      const quadId = document.getElementById('quadrupedSpeciesGroup');
      if (personId) personId.style.display = isQuad ? 'none' : 'flex';
      if (quadId) quadId.style.display = isQuad ? 'flex' : 'none';

      document.querySelectorAll('.char-gender-btn').forEach((b) => {
        b.classList.toggle('active', b.getAttribute('data-gender') === (el.gender || 'male'));
      });
      const activeAgeGroup = el.ageGroup || inferAgeGroup(el);
      document.querySelectorAll('.char-age-btn').forEach((b) => {
        b.classList.toggle('active', b.getAttribute('data-age-group') === activeAgeGroup);
      });
      document.querySelectorAll('.char-stature-btn').forEach((b) => {
        b.classList.toggle('active', b.getAttribute('data-stature') === (el.stature || 'average'));
      });
      const statSum = document.getElementById('charStatureSummary');
      if (statSum) statSum.textContent = STATURE_PRESETS[el.stature]?.label || el.stature || 'Average';

      const setVal = (id, v) => {
        const node = document.getElementById(id);
        if (node) node.value = v || '';
      };
      setVal('charSpeciesInput', el.species);
      setVal('charNameInput', el.name);
      setVal('charHeightInput', el.physicalHeight);
      syncHeightSlider(el);
      setVal('charPhysiqueInput', el.physique);
      setVal('charPoseInput', el.poseName);
      const poseSel = document.getElementById('posePresetSelect');
      if (poseSel) {
        poseSel.value = Array.from(poseSel.options).some((o) => o.value === el.poseName) ? el.poseName : '';
      }
      setVal('charAnatomyInput', el.anatomy);
      setVal('charExpressionInput', el.expression);
      setVal('charHairInput', el.hair);
      setVal('charClothingInput', el.clothing);
      setVal('charDetailsInput', el.details);

      const lookSel = document.getElementById('charLookingAtSelect');
      if (lookSel) {
        lookSel.innerHTML = '<option value="">-- Manual Eyes --</option><option value="__camera__">📷 Camera Lens</option>';
        state.elements.forEach((other) => {
          if (other.id === el.id || other.type === 'note') return;
          const opt = document.createElement('option');
          opt.value = other.id;
          opt.textContent = other.name || other.specificType || other.label || other.type;
          lookSel.appendChild(opt);
        });
        lookSel.value = el.lookingAtId || '';
      }
      document.querySelectorAll('.gaze-mode-btn').forEach((b) => {
        b.classList.toggle('active', b.getAttribute('data-gaze-mode') === (el.gazeMode || 'eyes_only'));
      });
      document.querySelectorAll('.pose-policy-btn').forEach((b) => {
        b.classList.toggle('active', b.getAttribute('data-pose-policy') === (el.posePolicy || 'adaptive'));
      });
      updateLookAtPartVisibility(el);
      populateAttachControls(el);
      renderActiveAttachments();
      populateJointSelector(el);
      syncJointSlidersFromRig();
      syncHeadEyeSlidersFromRig();
    } else if (el.type === 'prop') {
      const subSel = document.getElementById('propSubtypeSelect');
      const specIn = document.getElementById('propSpecificTypeInput');
      const descIn = document.getElementById('propDescInput');
      const lblIn = document.getElementById('propLabelInput');
      const roleSel = document.getElementById('propRoleSelect');
      const featCtrl = document.getElementById('propFeatureControls');
      const targetCharSel = document.getElementById('propTargetCharSelect');
      const bodyPartIn = document.getElementById('propBodyPartInput');

      if (subSel) subSel.value = el.subtype || 'object';
      if (specIn) specIn.value = el.specificType || '';
      if (descIn) descIn.value = el.description || '';
      if (lblIn) lblIn.value = el.label || '';
      if (roleSel) roleSel.value = el.markerRole || 'environment';
      if (featCtrl) featCtrl.style.display = el.markerRole === 'character_feature' ? 'flex' : 'none';
      if (targetCharSel) {
        targetCharSel.innerHTML = '<option value="">🎯 [Unattached]</option>';
        state.elements.filter((x) => x.type === 'character').forEach((ch) => {
          const opt = document.createElement('option');
          opt.value = ch.id;
          opt.textContent = ch.name || 'Character';
          targetCharSel.appendChild(opt);
        });
        targetCharSel.value = el.targetCharacterId || '';
      }
      if (bodyPartIn) bodyPartIn.value = el.targetBodyPart || '';

      const chipsEl = document.getElementById('propExampleChips');
      if (chipsEl) {
        chipsEl.innerHTML = '';
        const meta = PROP_CATEGORY_META[el.subtype] || PROP_CATEGORY_META.object;
        meta.examples.forEach((ex) => {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.className = 'director-chip-btn';
          btn.textContent = ex;
          btn.addEventListener('click', () => {
            el.specificType = ex;
            if (specIn) specIn.value = ex;
            engine.rebuildElementNode(el);
            updateManifestPreview();
          });
          chipsEl.appendChild(btn);
        });
      }
    } else if (el.type === 'note') {
      const noteIn = document.getElementById('noteTextInput');
      if (noteIn) noteIn.value = el.text || '';
    }

    updateManifestPreview();
  }

  // --- Wire Toolbar & Viewport 3D Controls ---
  document.querySelectorAll('.aspect-btn').forEach((btn) => {
    btn.addEventListener('click', () => setAspectRatio(btn.getAttribute('data-ratio')));
  });

  document.getElementById('btnToggleTheater')?.addEventListener('click', () => {
    state.theaterMode = !state.theaterMode;
    const grid = document.getElementById('directorWorkspaceGrid');
    const pal = document.getElementById('paletteSidebar');
    const insp = document.getElementById('elementPropertiesBar');
    if (grid) {
      grid.style.gridTemplateColumns = state.theaterMode ? 'minmax(0, 1fr)' : '';
    }
    if (pal) pal.style.display = state.theaterMode ? 'none' : 'flex';
    if (insp) insp.style.display = state.theaterMode ? 'none' : 'flex';
    requestAnimationFrame(() => engine.resize());
  });

  document.getElementById('btnNewScene')?.addEventListener('click', () => {
    state.compositionId = 0;
    state.elements = [];
    state.interactions = [];
    state.selectedId = null;
    state.environment = '';
    state.timeOfDay = '';
    engine.setInteractions([]);
    document.getElementById('sceneNameInput').value = 'Untitled 3D Scene';
    document.getElementById('sceneIdBadge').textContent = 'Unsaved Scene';
    document.getElementById('sceneEnvironmentInput').value = '';
    document.getElementById('sceneTimeOfDayInput').value = '';
    engine.syncElements(state.elements);
    engine.applyCameraPreset('front');
    updateEmptyHint();
    updateEnvironmentHUD();
    updateInspector();
    updateManifestPreview();
  });

  // Camera Presets & Lens controls
  document.querySelectorAll('.cam-preset-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const preset = btn.getAttribute('data-cam-preset');
      engine.applyCameraPreset(preset);
      document.querySelectorAll('.cam-preset-btn').forEach((b) => b.classList.toggle('active', b === btn));
    });
  });

  document.getElementById('btnFocusCamera')?.addEventListener('click', () => {
    engine.focusOnElement(state.selectedId);
  });

  document.getElementById('camLensSelect')?.addEventListener('change', (e) => {
    engine.setFocalLength(Number(e.target.value));
  });

  document.getElementById('camRollSlider')?.addEventListener('input', (e) => {
    const val = Number(e.target.value);
    engine.setCameraRoll(val);
    const lbl = document.getElementById('camRollVal');
    if (lbl) lbl.textContent = `${val}°`;
  });

  function syncModeButtons() {
    document.getElementById('btnModeObject')?.classList.toggle('active', engine.interactionMode === 'object');
    document.getElementById('btnModePose')?.classList.toggle('active', engine.interactionMode === 'pose');
    document.querySelectorAll('.gizmo-mode-btn').forEach((b) => {
      b.classList.toggle('active', b.getAttribute('data-gizmo') === engine.transformMode);
    });
  }

  document.getElementById('btnModeObject')?.addEventListener('click', () => {
    engine.setInteractionMode('object');
    syncModeButtons();
  });
  document.getElementById('btnModePose')?.addEventListener('click', () => {
    engine.setInteractionMode('pose');
    syncModeButtons();
  });
  document.querySelectorAll('.gizmo-mode-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      engine.setInteractionMode('object');
      engine.setTransformMode(btn.getAttribute('data-gizmo'));
      syncModeButtons();
    });
  });

  document.getElementById('btnToggleTranslucent')?.addEventListener('click', (e) => {
    state.translucent = !state.translucent;
    engine.setTranslucent(state.translucent);
    e.currentTarget.classList.toggle('active', state.translucent);
  });

  document.getElementById('btnToggleBubbles')?.addEventListener('click', (e) => {
    const next = !engine.showBubbles;
    engine.setShowBubbles(next);
    e.currentTarget.classList.toggle('active', next);
  });

  document.getElementById('btnToggleStudioTheme')?.addEventListener('click', (e) => {
    state.studioTheme = state.studioTheme === 'light' ? 'dark' : 'light';
    engine.setStudioTheme(state.studioTheme);
    e.currentTarget.textContent = state.studioTheme === 'light' ? '☀ Studio' : '🌙 Dark';
    e.currentTarget.classList.toggle('active', state.studioTheme === 'dark');
  });

  document.getElementById('btnToggleGrid')?.addEventListener('click', (e) => {
    const next = !engine.showGrid;
    engine.setShowGrid(next);
    e.currentTarget.classList.toggle('active', next);
  });

  document.getElementById('btnToggleCameraLock')?.addEventListener('click', (e) => {
    const next = !engine.cameraLocked;
    engine.setCameraLocked(next);
    e.currentTarget.classList.toggle('active', next);
    e.currentTarget.textContent = next ? '🔒 Cam Locked' : '🔓 Orbit';
  });

  document.getElementById('btnToggleIK')?.addEventListener('change', (e) => {
    engine.setShowIKHandles(e.target.checked);
  });

  // Keyboard shortcuts
  function hasOpenDirectorModal() {
    return Array.from(document.querySelectorAll('.director-modal')).some(
      (m) => m.style.display !== '' && m.style.display !== 'none'
    );
  }

  function closeDirectorModal(modal) {
    if (modal) modal.style.display = 'none';
  }

  function closeAllDirectorModals() {
    document.querySelectorAll('.director-modal').forEach((m) => {
      if (m.style.display !== '' && m.style.display !== 'none') {
        m.style.display = 'none';
      }
    });
  }

  window.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && hasOpenDirectorModal()) {
      e.preventDefault();
      closeAllDirectorModals();
      return;
    }
    if (hasOpenDirectorModal()) return;
    if (isTypingInInput(e.target)) return;
    const k = e.key.toLowerCase();
    if (k === 'w') {
      engine.setInteractionMode('object');
      engine.setTransformMode('translate');
      syncModeButtons();
    } else if (k === 'e') {
      engine.setInteractionMode('object');
      engine.setTransformMode('rotate');
      syncModeButtons();
    } else if (k === 'r') {
      engine.setInteractionMode('object');
      engine.setTransformMode('scale');
      syncModeButtons();
    } else if (k === 'p') {
      engine.setInteractionMode(engine.interactionMode === 'pose' ? 'object' : 'pose');
      syncModeButtons();
    } else if (k === 'f') {
      e.preventDefault();
      engine.focusOnElement(state.selectedId);
    } else if ((e.key === 'Delete' || e.key === 'Backspace') && state.selectedId) {
      e.preventDefault();
      deleteSelectedElement();
    }
  });

  // Left Palette
  document.querySelectorAll('.palette-item').forEach((btn) => {
    btn.addEventListener('click', () => {
      addElement(btn.getAttribute('data-type'), btn.getAttribute('data-subtype'));
    });
  });

  // Pose Shelf Biped / Quadruped toggle
  document.getElementById('btnPoseTabBiped')?.addEventListener('click', () => {
    document.getElementById('btnPoseTabBiped').classList.add('active');
    document.getElementById('btnPoseTabQuadruped').classList.remove('active');
    document.getElementById('quickPoseGridFront').style.display = 'grid';
    document.getElementById('quickPoseGridQuadrupedFront').style.display = 'none';
  });
  document.getElementById('btnPoseTabQuadruped')?.addEventListener('click', () => {
    document.getElementById('btnPoseTabQuadruped').classList.add('active');
    document.getElementById('btnPoseTabBiped').classList.remove('active');
    document.getElementById('quickPoseGridFront').style.display = 'none';
    document.getElementById('quickPoseGridQuadrupedFront').style.display = 'grid';
  });

  // Environment bar
  document.querySelectorAll('.env-type-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.environmentType = btn.getAttribute('data-env-type') || 'any';
      document.querySelectorAll('.env-type-btn').forEach((b) => {
        const active = b === btn;
        b.classList.toggle('active', active);
        b.style.background = active ? 'var(--bg-elevated)' : 'transparent';
        b.style.color = active ? 'var(--text-main)' : 'var(--text-muted)';
      });
      updateManifestPreview();
    });
  });
  document.getElementById('sceneEnvironmentInput')?.addEventListener('input', (e) => {
    state.environment = e.target.value;
    updateEnvironmentHUD();
    updateManifestPreview();
  });
  document.getElementById('sceneTimeOfDayInput')?.addEventListener('input', (e) => {
    state.timeOfDay = e.target.value;
    updateEnvironmentHUD();
    updateManifestPreview();
  });
  document.getElementById('btnClearEnvironment')?.addEventListener('click', () => {
    state.environment = '';
    state.timeOfDay = '';
    document.getElementById('sceneEnvironmentInput').value = '';
    document.getElementById('sceneTimeOfDayInput').value = '';
    updateEnvironmentHUD();
    updateManifestPreview();
  });

  // Inspector transform controls
  document.getElementById('elColorPicker')?.addEventListener('input', (e) => {
    const el = getSelectedElement();
    if (!el) return;
    el.color = e.target.value;
    const node = engine.nodeMap.get(el.id);
    node?.setColor?.(el.color);
    node?.updateBubble?.(el);
  });
  document.querySelectorAll('.pastel-swatch-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const el = getSelectedElement();
      if (!el) return;
      const c = btn.getAttribute('data-color');
      el.color = c;
      const node = engine.nodeMap.get(el.id);
      node?.setColor?.(c);
      node?.updateBubble?.(el);
      const cp = document.getElementById('elColorPicker');
      if (cp) cp.value = c;
    });
  });

  ['propPosX', 'propPosY', 'propPosZ'].forEach((id, idx) => {
    document.getElementById(id)?.addEventListener('input', (e) => {
      const el = getSelectedElement();
      if (!el || !engine.nodeMap.has(el.id)) return;
      const v = parseFloat(e.target.value) || 0;
      engine.applyRigidGroupTransformToElement(el.id, (node) => {
        if (idx === 0) node.root.position.x = v;
        if (idx === 1) node.root.position.y = v;
        if (idx === 2) node.root.position.z = v;
      });
      updateManifestPreview();
    });
  });

  document.getElementById('propScaleSlider')?.addEventListener('input', (e) => {
    const el = getSelectedElement();
    const node = el && engine.nodeMap.get(el.id);
    if (!node) return;
    const s = Number(e.target.value);
    node.root.scale.setScalar(s);
    el.scale = s;
    el.scale3d = { x: s, y: s, z: s };
    document.getElementById('propScaleVal').textContent = `${s.toFixed(2)}x`;
    node.syncIKHandles?.();
    engine.runInteractions();
    updateManifestPreview();
  });

  document.getElementById('btnScaleDown')?.addEventListener('click', () => {
    const s = document.getElementById('propScaleSlider');
    if (s) {
      s.value = Math.max(0.2, Number(s.value) - 0.1).toFixed(2);
      s.dispatchEvent(new Event('input'));
    }
  });
  document.getElementById('btnScaleUp')?.addEventListener('click', () => {
    const s = document.getElementById('propScaleSlider');
    if (s) {
      s.value = Math.min(4.0, Number(s.value) + 0.1).toFixed(2);
      s.dispatchEvent(new Event('input'));
    }
  });

  document.getElementById('propRotateSlider')?.addEventListener('input', (e) => {
    const el = getSelectedElement();
    if (!el || !engine.nodeMap.has(el.id)) return;
    const deg = Number(e.target.value);
    document.getElementById('propRotateVal').textContent = `${deg}°`;
    engine.applyRigidGroupTransformToElement(el.id, (node) => {
      node.root.rotation.y = (deg * Math.PI) / 180;
    });
    updateManifestPreview();
  });

  document.getElementById('btnSnapGround')?.addEventListener('click', () => {
    const el = getSelectedElement();
    const node = el && engine.nodeMap.get(el.id);
    if (!node) return;
    node.root.position.y = 0;
    if (node.snapToFloor) node.snapToFloor();
    node.syncIKHandles?.();
    syncTransformInputs();
    updateManifestPreview();
  });

  document.getElementById('btnFlipH')?.addEventListener('click', () => {
    const el = getSelectedElement();
    const node = el && engine.nodeMap.get(el.id);
    if (!el || !node) return;
    if (el.type === 'character' && node.getPose3D) {
      const mirrored = mirrorPose3D(node.getPose3D());
      el.pose3d = mirrored;
      node.applyPose3D(mirrored);
      node.snapToFloor?.();
      node.syncIKHandles?.();
      syncJointSlidersFromRig();
      notify('Pose mirrored', 'info');
    } else {
      node.root.rotation.y += Math.PI;
      syncTransformInputs();
    }
    updateManifestPreview();
  });
  document.getElementById('btnDuplicateEl')?.addEventListener('click', duplicateSelectedElement);
  document.getElementById('btnDeleteEl')?.addEventListener('click', deleteSelectedElement);

  // Facing Quick-Turn relative to camera
  document.querySelectorAll('.facing-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      if (!state.selectedId) return;
      engine.faceElementRelativeToCamera(state.selectedId, btn.getAttribute('data-facing'));
      syncTransformInputs();
    });
  });

  // FK Joint Sliders
  document.getElementById('fkJointSelect')?.addEventListener('change', (e) => {
    engine.setSelectedJoint(e.target.value);
    syncModeButtons();
    syncJointSlidersFromRig();
  });
  ['fkRotX', 'fkRotY', 'fkRotZ'].forEach((id, axisIdx) => {
    document.getElementById(id)?.addEventListener('input', (e) => {
      const el = getSelectedElement();
      const sel = document.getElementById('fkJointSelect');
      const node = el && engine.nodeMap.get(el.id);
      const j = node?.joints?.[sel?.value];
      if (!j) return;
      const deg = Number(e.target.value);
      const rad = (deg * Math.PI) / 180;
      if (axisIdx === 0) j.rotation.x = rad;
      if (axisIdx === 1) j.rotation.y = rad;
      if (axisIdx === 2) j.rotation.z = rad;
      clampJointEuler(sel.value, j.rotation);
      node.syncIKHandles?.();
      syncJointSlidersFromRig();
      updateManifestPreview();
    });
  });
  document.getElementById('btnResetJoint')?.addEventListener('click', () => {
    const el = getSelectedElement();
    const sel = document.getElementById('fkJointSelect');
    const node = el && engine.nodeMap.get(el.id);
    const j = node?.joints?.[sel?.value];
    if (!j) return;
    j.rotation.set(0, 0, 0);
    node.syncIKHandles?.();
    syncJointSlidersFromRig();
    updateManifestPreview();
  });

  // Character Attributes bindings
  document.querySelectorAll('.char-gender-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const el = getSelectedElement();
      if (!el || el.type !== 'character') return;
      el.gender = btn.getAttribute('data-gender');
      el.color = getGenderDefaultColor(el);
      const cp = document.getElementById('elColorPicker');
      if (cp) cp.value = el.color;
      document.querySelectorAll('.char-gender-btn').forEach((b) => b.classList.toggle('active', b === btn));
      engine.rebuildElementNode(el);
      updateManifestPreview();
    });
  });
  document.querySelectorAll('.char-age-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const el = getSelectedElement();
      if (!el || el.type !== 'character') return;
      const ag = btn.getAttribute('data-age-group') || 'adult';
      el.ageGroup = ag;
      el.age = AGE_GROUP_LABELS[ag] || ag;
      document.querySelectorAll('.char-age-btn').forEach((b) => b.classList.toggle('active', b === btn));
      // Intentionally decoupled from physicalHeight / stature
      updateManifestPreview();
    });
  });
  document.querySelectorAll('.char-stature-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const el = getSelectedElement();
      if (!el || el.type !== 'character') return;
      const st = btn.getAttribute('data-stature');
      el.stature = st;
      if (STATURE_PRESETS[st]) {
        el.physicalHeight = `${STATURE_PRESETS[st].cm} cm`;
        const hIn = document.getElementById('charHeightInput');
        if (hIn) hIn.value = el.physicalHeight;
        syncHeightSlider(el);
      }
      document.querySelectorAll('.char-stature-btn').forEach((b) => b.classList.toggle('active', b === btn));
      const sum = document.getElementById('charStatureSummary');
      if (sum) sum.textContent = STATURE_PRESETS[st]?.label || st;
      engine.rebuildElementNode(el);
      updateManifestPreview();
    });
  });

  const bindCharInput = (id, key, onChange) => {
    document.getElementById(id)?.addEventListener('input', (e) => {
      const el = getSelectedElement();
      if (!el || el.type !== 'character') return;
      el[key] = e.target.value;
      if (onChange) onChange(el, e.target.value);
      updateManifestPreview();
    });
  };
  bindCharInput('charNameInput', 'name', (el, val) => {
    const b = document.getElementById('charSelectedBadge');
    if (b) b.textContent = val || el.type;
    engine.nodeMap.get(el.id)?.updateBubble?.(el);
  });
  function syncHeightSlider(el) {
    const sl = document.getElementById('charHeightSlider');
    if (!sl || !el) return;
    const cm = Math.round(parsePhysicalHeightMeters(el.physicalHeight, getDefaultHeightCmForElement(el)) * 100);
    sl.value = String(Math.max(50, Math.min(200, cm)));
  }

  bindCharInput('charHeightInput', 'physicalHeight', (el, val) => {
    syncHeightSlider(el);
    const node = engine.nodeMap.get(el.id);
    if (node?.setPhysicalHeight) {
      node.setPhysicalHeight(val);
      node.snapToFloor?.();
      node.syncIKHandles?.();
      node.repositionBubble?.();
      engine.runInteractions();
    }
  });

  document.getElementById('charHeightSlider')?.addEventListener('input', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'character') return;
    const cm = Number(e.target.value);
    el.physicalHeight = `${cm} cm`;
    const hIn = document.getElementById('charHeightInput');
    if (hIn) hIn.value = el.physicalHeight;
    const node = engine.nodeMap.get(el.id);
    if (node?.setPhysicalHeight) {
      node.setPhysicalHeight(cm);
      node.snapToFloor?.();
      node.syncIKHandles?.();
      node.repositionBubble?.();
      engine.runInteractions();
    }
    updateManifestPreview();
  });
  bindCharInput('charPhysiqueInput', 'physique');
  bindCharInput('charPoseInput', 'poseName');
  bindCharInput('charAnatomyInput', 'anatomy');
  bindCharInput('charExpressionInput', 'expression', (el) => {
    engine.nodeMap.get(el.id)?.updateBubble?.(el);
  });
  bindCharInput('charHairInput', 'hair');
  bindCharInput('charClothingInput', 'clothing');
  bindCharInput('charDetailsInput', 'details');
  bindCharInput('charSpeciesInput', 'species', (el) => {
    engine.rebuildElementNode(el);
  });

  document.querySelectorAll('.mood-chip-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const el = getSelectedElement();
      if (!el || el.type !== 'character') return;
      const mood = btn.getAttribute('data-mood') || '';
      el.expression = mood;
      const expIn = document.getElementById('charExpressionInput');
      if (expIn) expIn.value = mood;
      engine.nodeMap.get(el.id)?.updateBubble?.(el);
      updateManifestPreview();
    });
  });

  document.querySelectorAll('.species-preset-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const el = getSelectedElement();
      if (!el || el.type !== 'character') return;
      el.species = btn.getAttribute('data-species');
      const spIn = document.getElementById('charSpeciesInput');
      if (spIn) spIn.value = el.species;
      el.physicalHeight = `${getDefaultHeightCmForElement(el)} cm`;
      const hIn = document.getElementById('charHeightInput');
      if (hIn) hIn.value = el.physicalHeight;
      syncHeightSlider(el);
      engine.rebuildElementNode(el);
      updateManifestPreview();
    });
  });

  const adjustHeight = (deltaCm) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'character') return;
    const curCm = Math.round(parsePhysicalHeightMeters(el.physicalHeight, getDefaultHeightCmForElement(el)) * 100);
    const nextCm = Math.max(10, Math.min(500, curCm + deltaCm));
    el.physicalHeight = `${nextCm} cm`;
    const hIn = document.getElementById('charHeightInput');
    if (hIn) hIn.value = el.physicalHeight;
    syncHeightSlider(el);
    const node = engine.nodeMap.get(el.id);
    if (node?.setPhysicalHeight) {
      node.setPhysicalHeight(nextCm);
      node.snapToFloor?.();
      node.syncIKHandles?.();
      node.repositionBubble?.();
      engine.runInteractions();
    }
    updateManifestPreview();
  };
  document.getElementById('btnHeightDown')?.addEventListener('click', () => adjustHeight(-5));
  document.getElementById('btnHeightUp')?.addEventListener('click', () => adjustHeight(5));

  document.getElementById('charLookingAtSelect')?.addEventListener('change', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'character') return;
    el.lookingAtId = e.target.value;
    if (!el.lookingAtPart) el.lookingAtPart = 'head';
    if (!el.gazeMode) el.gazeMode = 'eyes_only';
    updateLookAtPartVisibility(el);
    engine.updateAllGazeTargets();
    syncHeadEyeSlidersFromRig();
    updateManifestPreview();
  });

  document.getElementById('charLookingAtPartSelect')?.addEventListener('change', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'character') return;
    el.lookingAtPart = e.target.value || 'head';
    engine.updateAllGazeTargets();
    syncHeadEyeSlidersFromRig();
    updateManifestPreview();
  });

  document.querySelectorAll('.gaze-mode-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const el = getSelectedElement();
      if (!el || el.type !== 'character') return;
      el.gazeMode = btn.getAttribute('data-gaze-mode') || 'eyes_only';
      document.querySelectorAll('.gaze-mode-btn').forEach((b) => b.classList.toggle('active', b === btn));
      engine.updateAllGazeTargets();
      syncHeadEyeSlidersFromRig();
      updateManifestPreview();
    });
  });

  // --- Entity Interactions & Attachments (Part 1) ---
  function populateAttachControls(el) {
    const srcSel = document.getElementById('attachSourcePartSelect');
    const dstSel = document.getElementById('attachTargetSelect');
    if (!srcSel || !dstSel || !el || el.type !== 'character') return;

    const srcOpts = el.skeletonType === 'quadruped' ? SOURCE_PARTS_QUAD : SOURCE_PARTS_BIPED;
    srcSel.innerHTML = '';
    srcOpts.forEach((o) => {
      const opt = document.createElement('option');
      opt.value = o.value;
      opt.textContent = o.label;
      srcSel.appendChild(opt);
    });

    const prevDst = dstSel.value;
    dstSel.innerHTML = '<option value="">-- Target --</option>';
    state.elements.forEach((other) => {
      if (other.id === el.id || other.type === 'light' || other.type === 'note') return;
      const opt = document.createElement('option');
      opt.value = other.id;
      opt.textContent = other.name || other.specificType || other.label || other.subtype || other.type;
      dstSel.appendChild(opt);
    });
    if (Array.from(dstSel.options).some((o) => o.value === prevDst)) dstSel.value = prevDst;
    else if (dstSel.options.length > 1) dstSel.selectedIndex = 1;

    populateAttachTargetParts();
  }

  function populateAttachTargetParts() {
    const dstSel = document.getElementById('attachTargetSelect');
    const partSel = document.getElementById('attachTargetPartSelect');
    if (!dstSel || !partSel) return;
    const dstEl = state.elements.find((x) => x.id === dstSel.value);
    const kind = getTargetKindForElement(dstEl);
    const opts = TARGET_PARTS_BY_KIND[kind] || TARGET_PARTS_BY_KIND.prop;
    partSel.innerHTML = '';
    opts.forEach((o) => {
      const opt = document.createElement('option');
      opt.value = o.value;
      opt.textContent = o.label;
      partSel.appendChild(opt);
    });
    populateAttachSpots();
  }

  function populateAttachSpots() {
    const partSel = document.getElementById('attachTargetPartSelect');
    const spotSel = document.getElementById('attachTargetSpotSelect');
    if (!partSel || !spotSel) return;
    const opts = SPOTS_BY_PART[partSel.value] || SPOTS_BY_PART.default;
    spotSel.innerHTML = '';
    opts.forEach((o) => {
      const opt = document.createElement('option');
      opt.value = o.value;
      opt.textContent = o.label;
      spotSel.appendChild(opt);
    });
  }

  function renderActiveAttachments() {
    const listEl = document.getElementById('activeAttachmentsList');
    const countEl = document.getElementById('attachCountBadge');
    const selEl = getSelectedElement();
    if (!listEl || !selEl) return;

    const relevant = state.interactions.filter((a) => a.sourceId === selEl.id || a.targetId === selEl.id);
    if (countEl) countEl.textContent = String(relevant.length);
    listEl.innerHTML = '';

    relevant.forEach((att) => {
      const row = document.createElement('div');
      row.style.cssText = 'display:flex;align-items:center;justify-content:space-between;gap:4px;background:var(--bg-surface);border:1px solid var(--border-navy);border-radius:4px;padding:4px 6px;font-size:9.5px;';
      const desc = document.createElement('div');
      desc.style.cssText = 'flex:1;min-width:0;line-height:1.25;color:var(--text-main);';
      let statusBadge = '✓ ';
      if (att.status === 'stretched') {
        statusBadge = '⚠ ';
        desc.style.color = '#fbbf24';
      } else if (att.adaptation === 'elevated' || att.status === 'elevated') {
        statusBadge = '⬆ ';
        desc.style.color = '#38bdf8';
      } else if (att.adaptation === 'source_adapted' || att.adaptation === 'target_adapted') {
        statusBadge = '⚡ ';
        desc.style.color = '#34d399';
      }
      desc.textContent = statusBadge + formatInteractionDescription(att, state.elements);
      row.appendChild(desc);

      const btnPin = document.createElement('button');
      btnPin.type = 'button';
      btnPin.className = 'btn-ghost';
      btnPin.style.cssText = 'padding:1px 5px;font-size:9.5px;';
      btnPin.title = 'Re-pin exact current 3D contact spot on target';
      btnPin.textContent = '📌';
      btnPin.addEventListener('click', () => {
        const sNode = engine.nodeMap.get(att.sourceId);
        const tNode = engine.nodeMap.get(att.targetId);
        if (!sNode || !tNode) return;
        att.localOffset = captureExactLocalOffset(sNode, att.sourcePart, tNode, att.targetPart);
        att.targetSpot = 'exact';
        engine.runInteractions();
        updateManifestPreview();
        notify('Pinned exact contact spot!', 'success');
      });
      row.appendChild(btnPin);

      const btnDetach = document.createElement('button');
      btnDetach.type = 'button';
      btnDetach.className = 'btn-danger';
      btnDetach.style.cssText = 'padding:1px 5px;font-size:9.5px;';
      btnDetach.title = 'Detach link';
      btnDetach.textContent = '✕';
      btnDetach.addEventListener('click', () => {
        state.interactions = state.interactions.filter((a) => a.id !== att.id);
        engine.setInteractions(state.interactions);
        [att.sourceId, att.targetId].forEach((entityId) => {
          const stillLinked = state.interactions.some((a) => a.sourceId === entityId || a.targetId === entityId);
          if (!stillLinked) {
            const ent = state.elements.find((x) => x.id === entityId);
            if (ent && ent.type === 'character' && (ent._wasAdapted || ent._wasElevated)) {
              engine.restoreCharacterBasePosture(ent);
            }
          }
        });
        renderActiveAttachments();
        updateManifestPreview();
        notify('Detached', 'info');
      });
      row.appendChild(btnDetach);

      listEl.appendChild(row);
    });
  }

  document.querySelectorAll('.pose-policy-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const el = getSelectedElement();
      if (!el || el.type !== 'character') return;
      const policy = btn.getAttribute('data-pose-policy') === 'fixed' ? 'fixed' : 'adaptive';
      el.posePolicy = policy;
      document.querySelectorAll('.pose-policy-btn').forEach((b) => b.classList.toggle('active', b === btn));
      engine.runInteractions({ allowPostureAdapt: true });
      renderActiveAttachments();
      updateManifestPreview();
    });
  });

  document.getElementById('chkLinkGroupTransform')?.addEventListener('change', (e) => {
    engine.setLinkGroupTransforms(e.target.checked);
  });

  document.getElementById('attachTargetSelect')?.addEventListener('change', populateAttachTargetParts);
  document.getElementById('attachTargetPartSelect')?.addEventListener('change', populateAttachSpots);
  document.getElementById('btnAddAttach')?.addEventListener('click', () => {
    const srcEl = getSelectedElement();
    if (!srcEl || srcEl.type !== 'character') return;
    const sourcePart = document.getElementById('attachSourcePartSelect')?.value;
    const targetId = document.getElementById('attachTargetSelect')?.value;
    const targetPart = document.getElementById('attachTargetPartSelect')?.value || 'head';
    const targetSpot = document.getElementById('attachTargetSpotSelect')?.value || 'top';
    const actionLabel = document.getElementById('attachActionLabelInput')?.value.trim() || '';

    if (!sourcePart || !targetId) {
      notify('Choose a target entity to attach to.', 'info');
      return;
    }
    const sourceNode = engine.nodeMap.get(srcEl.id);
    const targetNode = engine.nodeMap.get(targetId);
    if (!sourceNode || !targetNode) return;

    const kind = classifyAttachmentKind(sourcePart);
    const localOffset = targetSpot === 'exact'
      ? captureExactLocalOffset(sourceNode, sourcePart, targetNode, targetPart)
      : (targetNode.getPresetLocalOffset ? targetNode.getPresetLocalOffset(targetPart, targetSpot) : { x: 0, y: 0, z: 0 });

    // Replace existing attachment using the same sourcePart on the same source character
    state.interactions = state.interactions.filter(
      (a) => !(a.sourceId === srcEl.id && a.sourcePart === sourcePart)
    );
    state.interactions.push({
      id: `att_${Date.now()}_${Math.floor(Math.random() * 1000)}`,
      sourceId: srcEl.id,
      sourcePart,
      targetId,
      targetPart,
      targetSpot,
      localOffset,
      kind,
      actionLabel,
      status: 'ok',
    });

    const actionIn = document.getElementById('attachActionLabelInput');
    if (actionIn) actionIn.value = '';
    engine.setInteractions(state.interactions);
    renderActiveAttachments();
    updateManifestPreview();
    notify('Attached!', 'success');
  });

  // Realistic Head Rotation sliders (independent of eyes!)
  const bindHeadSlider = (sliderId, valId, axis) => {
    document.getElementById(sliderId)?.addEventListener('input', (e) => {
      const el = getSelectedElement();
      const node = el && engine.nodeMap.get(el.id);
      const head = node?.joints?.head;
      if (!head) return;
      const deg = Number(e.target.value);
      const lbl = document.getElementById(valId);
      if (lbl) lbl.textContent = `${deg}°`;
      head.rotation[axis] = (deg * Math.PI) / 180;
      clampJointEuler('head', head.rotation);
      // If looking at a target in Eyes-Only mode, re-aim eyes smoothly while keeping the new head angle
      if (el.lookingAtId && (el.gazeMode || 'eyes_only') === 'eyes_only') {
        engine.updateAllGazeTargets();
      }
      syncJointSlidersFromRig();
      updateManifestPreview();
    });
  };
  bindHeadSlider('headYawSlider', 'headYawVal', 'y');
  bindHeadSlider('headPitchSlider', 'headPitchVal', 'x');
  bindHeadSlider('headRollSlider', 'headRollVal', 'z');

  document.getElementById('btnResetHead')?.addEventListener('click', () => {
    const el = getSelectedElement();
    const node = el && engine.nodeMap.get(el.id);
    if (!node?.joints?.head) return;
    node.joints.head.rotation.set(0, 0, 0);
    if (node.joints.neck) node.joints.neck.rotation.set(0, 0, 0);
    if (el.lookingAtId) engine.updateAllGazeTargets();
    syncHeadEyeSlidersFromRig();
    syncJointSlidersFromRig();
    updateManifestPreview();
  });

  // Independent Eye Direction sliders (does NOT rotate head!)
  const onManualEyeChange = () => {
    const el = getSelectedElement();
    const node = el && engine.nodeMap.get(el.id);
    if (!el || !node?.setEyeGaze) return;
    const yawDeg = Number(document.getElementById('eyeYawSlider')?.value || 0);
    const pitchDeg = Number(document.getElementById('eyePitchSlider')?.value || 0);
    document.getElementById('eyeYawVal').textContent = `${yawDeg}°`;
    document.getElementById('eyePitchVal').textContent = `${pitchDeg}°`;
    el.lookingAtId = '';
    el.eyeGaze = { x: yawDeg, y: pitchDeg, z: 0 };
    const lookSel = document.getElementById('charLookingAtSelect');
    if (lookSel) lookSel.value = '';
    updateLookAtPartVisibility(el);
    node.setEyeGaze((yawDeg * Math.PI) / 180, (pitchDeg * Math.PI) / 180);
    engine.updateAllGazeTargets();
    updateManifestPreview();
  };
  document.getElementById('eyeYawSlider')?.addEventListener('input', onManualEyeChange);
  document.getElementById('eyePitchSlider')?.addEventListener('input', onManualEyeChange);
  document.getElementById('btnCenterEyes')?.addEventListener('click', () => {
    const el = getSelectedElement();
    const node = el && engine.nodeMap.get(el.id);
    if (!el || !node?.setEyeGaze) return;
    el.eyeGaze = { x: 0, y: 0, z: 0 };
    el.lookingAtId = '';
    const lookSel = document.getElementById('charLookingAtSelect');
    if (lookSel) lookSel.value = '';
    updateLookAtPartVisibility(el);
    node.setEyeGaze(0, 0);
    syncHeadEyeSlidersFromRig();
    engine.updateAllGazeTargets();
    updateManifestPreview();
  });

  document.getElementById('posePresetSelect')?.addEventListener('change', (e) => {
    if (e.target.value) applyPoseByName(e.target.value);
  });
  document.getElementById('btnResetPose')?.addEventListener('click', () => {
    const el = getSelectedElement();
    if (!el || el.type !== 'character') return;
    applyPoseByName(el.skeletonType === 'quadruped' ? 'Quadruped: Standing Alert' : 'Standing Idle');
  });

  // Prop bindings
  document.getElementById('propSubtypeSelect')?.addEventListener('change', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'prop') return;
    el.subtype = e.target.value;
    el.markerRole = el.subtype === 'marker' ? 'character_feature' : 'environment';
    engine.rebuildElementNode(el);
    updateInspector();
  });
  document.getElementById('propSpecificTypeInput')?.addEventListener('input', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'prop') return;
    el.specificType = e.target.value;
    engine.rebuildElementNode(el);
    updateManifestPreview();
  });
  document.getElementById('propDescInput')?.addEventListener('input', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'prop') return;
    el.description = e.target.value;
    updateManifestPreview();
  });
  document.getElementById('propLabelInput')?.addEventListener('input', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'prop') return;
    el.label = e.target.value;
    updateManifestPreview();
  });
  document.getElementById('propRoleSelect')?.addEventListener('change', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'prop') return;
    el.markerRole = e.target.value;
    engine.rebuildElementNode(el);
    updateInspector();
  });
  document.getElementById('propTargetCharSelect')?.addEventListener('change', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'prop') return;
    el.targetCharacterId = e.target.value;
    engine.reattachAllMarkers(state.elements);
    updateManifestPreview();
  });
  document.getElementById('propBodyPartInput')?.addEventListener('input', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'prop') return;
    el.targetBodyPart = e.target.value;
    engine.reattachAllMarkers(state.elements);
    updateManifestPreview();
  });

  // Note binding
  document.getElementById('noteTextInput')?.addEventListener('input', (e) => {
    const el = getSelectedElement();
    if (!el || el.type !== 'note') return;
    el.text = e.target.value;
    engine.nodeMap.get(el.id)?.setText?.(el.text);
    updateManifestPreview();
  });

  // --- Export PNG & Copy Image ---
  document.getElementById('btnExportPng')?.addEventListener('click', () => {
    const dataUrl = engine.captureDataURL(state.width, state.height, { hideGrid: true, hideNotes: true });
    const a = document.createElement('a');
    a.download = `${(document.getElementById('sceneNameInput')?.value.trim() || 'scene_3d')}.png`;
    a.href = dataUrl;
    document.body.appendChild(a);
    a.click();
    a.remove();
    notify('3D PNG exported!', 'success');
  });

  document.getElementById('btnCopyImg')?.addEventListener('click', async () => {
    const dataUrl = engine.captureDataURL(state.width, state.height, { hideGrid: true, hideNotes: true });
    try {
      const res = await fetch(dataUrl);
      const blob = await res.blob();
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]);
      notify('3D snapshot copied to clipboard!', 'success');
    } catch (_) {
      notify('Clipboard image copy unavailable; use Export PNG.', 'info');
    }
  });

  // --- Save / Open Compositions ---
  document.getElementById('btnSaveComposition')?.addEventListener('click', async () => {
    const directorNote = document.getElementById('directorUserHint')?.value || '';
    const sceneObj = serializeScene3D(state, engine, directorNote);
    const thumb = engine.captureDataURL(480, Math.round(480 * (state.height / state.width)), { hideGrid: true, hideNotes: true });
    const name = document.getElementById('sceneNameInput')?.value.trim() || 'Untitled 3D Scene';
    const promptOutput = document.getElementById('directorPromptOutput')?.value || '';

    try {
      const res = await fetch('/admin/compositions/save', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        body: JSON.stringify({
          id: state.compositionId || 0,
          name,
          description: '',
          scene_json: JSON.stringify(sceneObj),
          thumbnail_data: thumb,
          prompt_output: promptOutput,
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || 'Save failed');
      state.compositionId = data.id;
      document.getElementById('sceneIdBadge').textContent = `#${data.id}`;
      notify(`Scene "${name}" saved!`, 'success');
      refreshSavedCompositions();
    } catch (err) {
      notify(`Error saving scene: ${err.message}`, 'error');
    }
  });

  async function refreshSavedCompositions() {
    const listEl = document.getElementById('scenesModalList');
    const countEl = document.getElementById('savedScenesCount');
    try {
      const res = await fetch('/api/compositions');
      if (!res.ok) return;
      const comps = await res.json();
      if (countEl) countEl.textContent = String(comps.length);
      if (!listEl) return;
      if (!comps.length) {
        listEl.innerHTML = '<div style="grid-column:1/-1;text-align:center;padding:40px 20px;color:var(--text-muted);">No saved scene compositions yet.</div>';
        return;
      }
      listEl.innerHTML = '';
      comps.forEach((c) => {
        const card = document.createElement('div');
        card.className = 'composition-card';
        card.style.cssText = 'background:var(--bg-card);border:1px solid var(--border-navy);border-radius:8px;overflow:hidden;display:flex;flex-direction:column;';
        const thumbHtml = c.thumbnail_data && c.thumbnail_data.startsWith('data:image/')
          ? `<img src="${c.thumbnail_data}" style="width:100%;height:100%;object-fit:contain;" />`
          : '<span style="color:var(--text-dim);font-size:12px;">🎬 3D Scene</span>';
        card.innerHTML = `
          <div style="height:130px;background:var(--bg-deep);display:flex;align-items:center;justify-content:center;overflow:hidden;border-bottom:1px solid var(--border-navy);">${thumbHtml}</div>
          <div style="padding:10px 12px;flex:1;display:flex;flex-direction:column;justify-content:space-between;">
            <div style="font-weight:600;color:var(--text-main);font-size:13px;margin-bottom:6px;"></div>
            <div style="display:flex;justify-content:space-between;align-items:center;">
              <a href="/?tab=director&composition_id=${c.id}" class="btn-primary" style="padding:4px 10px;font-size:11px;">Load Scene</a>
              <button type="button" class="btn-danger" style="padding:4px 8px;font-size:11px;">Delete</button>
            </div>
          </div>`;
        card.querySelector('div[style*="font-weight:600"]').textContent = c.name || 'Untitled';
        card.querySelector('button.btn-danger').addEventListener('click', async () => {
          await fetch('/admin/compositions/delete', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
            body: JSON.stringify({ id: c.id }),
          });
          refreshSavedCompositions();
        });
        listEl.appendChild(card);
      });
    } catch (_) {}
  }

  document.getElementById('btnOpenScenesModal')?.addEventListener('click', () => {
    refreshSavedCompositions();
    document.getElementById('scenesModal').style.display = 'flex';
  });

  // --- Save Custom Pose Modal ---
  document.getElementById('btnSavePoseModal')?.addEventListener('click', () => {
    const el = getSelectedElement();
    if (!el || el.type !== 'character') {
      notify('Select a character first to save its pose.', 'info');
      return;
    }
    document.getElementById('poseSaveModal').style.display = 'flex';
  });
  document.getElementById('btnConfirmSavePose')?.addEventListener('click', async () => {
    const el = getSelectedElement();
    const node = el && engine.nodeMap.get(el.id);
    const name = document.getElementById('poseSaveName')?.value.trim();
    const category = document.getElementById('poseSaveCategory')?.value || 'Custom';
    if (!name || !node?.getPose3D) {
      notify('Enter a pose name.', 'info');
      return;
    }
    const poseJson = JSON.stringify(node.getPose3D());
    const res = await fetch('/admin/poses/save', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, category, pose_json: poseJson, description: '3D custom pose' }),
    });
    if (res.ok) {
      customPosesCache.push({ name, category, pose_json: poseJson });
      populatePoseDropdownAndShelves();
      const galleryModal = document.getElementById('poseGalleryModal');
      if (galleryModal && galleryModal.style.display === 'flex') {
        const activeCat = document.querySelector('.pose-cat-btn.active')?.getAttribute('data-cat') || 'all';
        renderPoseGallery(activeCat, document.getElementById('poseGallerySearch')?.value || '');
      }
      document.getElementById('poseSaveModal').style.display = 'none';
      document.getElementById('poseSaveName').value = '';
      notify(`Pose "${name}" saved!`, 'success');
    }
  });

  // --- Visual Pose Gallery Modal ---
  function getPoseGalleryEntries() {
    const entries = [];
    Object.entries(BIPED_POSES_3D).forEach(([name, def]) => {
      entries.push({
        name,
        label: name,
        cat: normalizePoseCategory(def.category, false),
        pose3d: def,
        isQuad: false,
        custom: false,
      });
    });
    Object.entries(QUADRUPED_POSES_3D).forEach(([name, def]) => {
      entries.push({
        name,
        label: name.replace('Quadruped: ', ''),
        cat: 'quadruped',
        pose3d: def,
        isQuad: true,
        custom: false,
      });
    });
    customPosesCache.forEach((p) => {
      let parsed = null;
      try {
        parsed = JSON.parse(p.pose_json);
      } catch (_) {
        parsed = null;
      }
      if (!parsed || !isValidPose3D(parsed)) return;
      const isQuad = String(p.category || '').toLowerCase().includes('quad');
      entries.push({
        name: p.name,
        label: p.name,
        cat: normalizePoseCategory(p.category || 'custom', isQuad),
        pose3d: parsed,
        isQuad,
        custom: true,
      });
    });
    return entries;
  }

  function updatePoseGalleryCounts(entries) {
    const counts = {
      all: entries.length,
      standing: 0,
      kneeling: 0,
      sitting: 0,
      lying: 0,
      sports: 0,
      couple: 0,
      aerial: 0,
      action: 0,
      quadruped: 0,
      custom: 0,
    };
    entries.forEach((item) => {
      if (Object.prototype.hasOwnProperty.call(counts, item.cat)) {
        counts[item.cat] += 1;
      }
    });
    Object.entries(counts).forEach(([cat, val]) => {
      const span = document.getElementById(`pose-count-${cat}`);
      if (span) span.textContent = String(val);
    });
    const customBtn = document.getElementById('poseCatCustomBtn');
    if (customBtn) customBtn.style.display = counts.custom > 0 ? '' : 'none';
  }

  function renderPoseGallery(filterCat = 'all', query = '') {
    const grid = document.getElementById('poseGalleryGrid');
    if (!grid) return;
    grid.innerHTML = '';

    const entries = getPoseGalleryEntries();
    updatePoseGalleryCounts(entries);

    const normalizedCat = String(filterCat || 'all').toLowerCase().trim();
    const q = String(query || '').trim().toLowerCase();
    const selectedEl = getSelectedElement();
    const currentPoseName = selectedEl?.type === 'character' ? selectedEl.poseName : '';

    let rendered = 0;
    entries.forEach((item) => {
      if (normalizedCat !== 'all' && item.cat !== normalizedCat) return;
      if (
        q &&
        !item.name.toLowerCase().includes(q) &&
        !item.label.toLowerCase().includes(q) &&
        !item.cat.toLowerCase().includes(q)
      ) {
        return;
      }
      rendered += 1;

      const isCurrent = Boolean(currentPoseName && currentPoseName === item.name);
      const card = document.createElement('button');
      card.type = 'button';
      card.className = 'pose-gallery-card';
      card.style.cssText = [
        'cursor:pointer',
        `background:${isCurrent ? '#1c1c20' : '#141416'}`,
        `border:1px solid ${isCurrent ? '#ececef' : '#242428'}`,
        'border-radius:8px',
        'padding:8px',
        'display:flex',
        'flex-direction:column',
        'align-items:center',
        'gap:6px',
        'text-align:center',
        'position:relative',
        'color:var(--text-main)',
      ].join(';');

      if (isCurrent) {
        const badge = document.createElement('div');
        badge.style.cssText = 'position:absolute;top:5px;right:5px;background:#ececef;color:#0b0b0c;font-size:8.5px;font-weight:700;padding:1px 4px;border-radius:3px;z-index:2;';
        badge.textContent = 'CURRENT';
        card.appendChild(badge);
      } else if (item.custom || item.isQuad) {
        const tag = document.createElement('div');
        tag.style.cssText = item.isQuad
          ? 'position:absolute;top:5px;left:5px;font-size:10px;z-index:2;'
          : 'position:absolute;top:5px;left:5px;font-size:10px;z-index:2;';
        tag.textContent = item.isQuad ? '🐾' : '⭐';
        card.appendChild(tag);
      }

      const thumbWrap = document.createElement('div');
      thumbWrap.style.cssText = 'width:100%;aspect-ratio:1/1;display:flex;align-items:center;justify-content:center;background:#0d0d0f;border-radius:6px;overflow:hidden;border:1px solid rgba(255,255,255,0.06);';
      thumbWrap.innerHTML = createPose3DThumbnailSVG(item.pose3d, item.isQuad);
      card.appendChild(thumbWrap);

      const labelEl = document.createElement('div');
      labelEl.style.cssText = 'font-size:10.5px;font-weight:600;line-height:1.25;max-width:100%;word-break:break-word;';
      labelEl.textContent = item.label;
      card.appendChild(labelEl);

      card.addEventListener('click', () => {
        const sel = getSelectedElement();
        if (!sel || sel.type !== 'character') {
          notify('Select a character on the stage first to apply a pose.', 'info');
          return;
        }
        if (item.isQuad && sel.skeletonType !== 'quadruped') {
          notify('Select a quadruped character to apply quadruped poses.', 'info');
          return;
        }
        if (!item.isQuad && !item.custom && sel.skeletonType === 'quadruped') {
          notify('Select a biped character to apply biped poses.', 'info');
          return;
        }
        if (!applyPoseByName(item.name)) return;

        const statusEl = document.getElementById('poseGalleryStatus');
        if (statusEl) {
          statusEl.textContent = `Pose "${item.label}" applied to ${sel.name || 'Selected Character'}`;
        }
        if (!document.getElementById('chkKeepGalleryOpen')?.checked) {
          closeDirectorModal(document.getElementById('poseGalleryModal'));
        } else {
          renderPoseGallery(normalizedCat, query);
        }
      });

      grid.appendChild(card);
    });

    if (rendered === 0) {
      const empty = document.createElement('div');
      empty.style.cssText = 'grid-column:1/-1;text-align:center;padding:40px 16px;color:var(--text-muted);font-size:13px;';
      empty.textContent = 'No poses found matching your filter.';
      grid.appendChild(empty);
    }
  }

  function openPoseGallery() {
    const modal = document.getElementById('poseGalleryModal');
    if (!modal) return;
    document.querySelectorAll('.pose-cat-btn').forEach((b) => {
      b.classList.toggle('active', b.getAttribute('data-cat') === 'all');
    });
    const searchInput = document.getElementById('poseGallerySearch');
    if (searchInput) searchInput.value = '';

    const sel = getSelectedElement();
    const statusEl = document.getElementById('poseGalleryStatus');
    if (statusEl) {
      statusEl.textContent = sel && sel.type === 'character'
        ? `Applying pose to: ${sel.name || 'Selected Character'}`
        : 'Select a character on the stage, then click a pose to apply.';
    }

    renderPoseGallery('all', '');
    modal.style.display = 'flex';
  }

  document.getElementById('btnOpenPoseGallery')?.addEventListener('click', openPoseGallery);
  document.querySelectorAll('.pose-cat-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.pose-cat-btn').forEach((b) => b.classList.remove('active'));
      btn.classList.add('active');
      renderPoseGallery(btn.getAttribute('data-cat'), document.getElementById('poseGallerySearch')?.value || '');
    });
  });
  document.getElementById('poseGallerySearch')?.addEventListener('input', (e) => {
    const activeCat = document.querySelector('.pose-cat-btn.active')?.getAttribute('data-cat') || 'all';
    renderPoseGallery(activeCat, e.target.value);
  });

  // Close buttons & backdrop clicks for all Director modals
  document.querySelectorAll('.close-modal').forEach((btn) => {
    btn.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      const m = btn.closest('.director-modal, [data-director-modal], #poseGalleryModal, #scenesModal, #poseSaveModal, #imageToSceneModal');
      closeDirectorModal(m);
    });
  });
  document.querySelectorAll('.director-modal').forEach((modal) => {
    modal.addEventListener('click', (e) => {
      if (e.target === modal) closeDirectorModal(modal);
    });
  });

  // --- Image to Scene Modal ---
  let i2sImageData = '';
  const i2sModal = document.getElementById('imageToSceneModal');
  const i2sInput = document.getElementById('i2sFileInput');
  const i2sConfirm = document.getElementById('btnConfirmImageToScene');

  const setI2SImage = (dataUrl) => {
    i2sImageData = dataUrl;
    const img = document.getElementById('i2sPreviewImg');
    if (img) img.src = dataUrl;
    document.getElementById('i2sPlaceholder').style.display = 'none';
    document.getElementById('i2sPreviewContainer').style.display = 'flex';
    const status = document.getElementById('i2sStatusText');
    if (status) status.textContent = '';
    if (i2sConfirm) i2sConfirm.disabled = !dataUrl;
  };
  const loadI2SFile = (file) => {
    if (!file || !file.type || !file.type.startsWith('image/')) return;
    const reader = new FileReader();
    reader.onload = () => setI2SImage(String(reader.result));
    reader.readAsDataURL(file);
  };
  const i2sDropzone = document.getElementById('i2sDropzone');
  document.getElementById('btnImageToScene')?.addEventListener('click', () => {
    const status = document.getElementById('i2sStatusText');
    if (status) status.textContent = '';
    if (i2sModal) i2sModal.style.display = 'flex';
  });
  i2sDropzone?.addEventListener('click', () => i2sInput?.click());
  i2sDropzone?.addEventListener('dragover', (e) => {
    e.preventDefault();
    e.stopPropagation();
    i2sDropzone.style.borderColor = 'var(--accent-primary)';
  });
  i2sDropzone?.addEventListener('dragleave', (e) => {
    e.preventDefault();
    e.stopPropagation();
    i2sDropzone.style.borderColor = 'var(--border-strong)';
  });
  i2sDropzone?.addEventListener('drop', (e) => {
    e.preventDefault();
    e.stopPropagation();
    i2sDropzone.style.borderColor = 'var(--border-strong)';
    const file = e.dataTransfer?.files?.[0];
    if (file) loadI2SFile(file);
  });
  window.addEventListener('paste', (e) => {
    if (!i2sModal || i2sModal.style.display !== 'flex') return;
    const items = e.clipboardData?.items;
    if (!items) return;
    for (let i = 0; i < items.length; i += 1) {
      if (items[i].type && items[i].type.startsWith('image/')) {
        const blob = items[i].getAsFile();
        if (blob) {
          e.preventDefault();
          loadI2SFile(blob);
          break;
        }
      }
    }
  });
  document.getElementById('i2sClearBtn')?.addEventListener('click', (e) => {
    e.stopPropagation();
    i2sImageData = '';
    if (i2sInput) i2sInput.value = '';
    document.getElementById('i2sPlaceholder').style.display = 'block';
    document.getElementById('i2sPreviewContainer').style.display = 'none';
    if (i2sConfirm) i2sConfirm.disabled = true;
  });
  i2sInput?.addEventListener('change', (e) => {
    const file = e.target.files?.[0];
    if (file) loadI2SFile(file);
  });
  i2sConfirm?.addEventListener('click', async () => {
    if (!i2sImageData) return;
    const status = document.getElementById('i2sStatusText');
    const spinner = document.getElementById('i2sBtnSpinner');
    if (spinner) spinner.style.display = 'inline';
    if (status) status.textContent = 'Analyzing image with Vision AI...';
    i2sConfirm.disabled = true;
    try {
      const res = await fetch('/admin/compositions/image-to-scene', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          image_data: i2sImageData,
          user_hint: document.getElementById('i2sHintInput')?.value || '',
          provider_id: document.getElementById('i2sProviderSelect')?.value || '',
          model: document.getElementById('i2sModelSelect')?.value || '',
          think_level: document.getElementById('i2sThinkSelect')?.value || '',
          aspect_ratio: '',
          canvas_width: 0,
          canvas_height: 0,
        }),
      });
      const data = await res.json();
      if (!res.ok || data.status !== 'ok') throw new Error(data.error || 'Failed');
      const parsed = data.scene || JSON.parse(data.scene_json);
      applySceneData(parsed);
      if (i2sModal) i2sModal.style.display = 'none';
      notify('Reconstructed image into 3D scene!', 'success');
    } catch (err) {
      if (status) status.textContent = err.message;
      notify(`Image to Scene failed: ${err.message}`, 'error');
    } finally {
      if (spinner) spinner.style.display = 'none';
      i2sConfirm.disabled = !i2sImageData;
    }
  });

  // --- Prompt Synthesizer ---
  const btnSynth = document.getElementById('btnSynthesizePrompt');
  const btnStopSynth = document.getElementById('btnStopSynthesizePrompt');
  btnStopSynth?.addEventListener('click', () => {
    currentAbortController?.abort();
  });

  btnSynth?.addEventListener('click', async () => {
    const outContainer = document.getElementById('directorOutputContainer');
    const out = document.getElementById('directorPromptOutput');
    const targetBadge = document.getElementById('directorPromptTargetBadge');
    const spinner = document.getElementById('synthSpinner');
    const btnText = document.getElementById('synthBtnText');
    const durBadge = document.getElementById('directorPromptDurationBadge');
    const tokBadge = document.getElementById('directorPromptTokensBadge');
    const profileSelect = document.getElementById('directorTargetProfile');

    const origBtnBg = btnSynth.style.background;
    const origBtnBorder = btnSynth.style.borderColor;
    const origBtnShadow = btnSynth.style.boxShadow;
    const origPlaceholder = out ? out.placeholder : '';

    const resetOutputCardStyles = () => {
      if (outContainer) {
        outContainer.style.background = 'var(--bg-panel)';
        outContainer.style.borderColor = 'var(--border-navy)';
        outContainer.style.boxShadow = 'none';
      }
      if (out) {
        out.style.background = 'var(--bg-input)';
        out.style.borderColor = 'var(--border-navy)';
        out.style.color = '#a7f3d0';
      }
    };

    const directorHint = document.getElementById('directorUserHint')?.value || '';
    const sceneObj = serializeScene3D(state, engine, directorHint);
    const snapshot = engine.captureDataURL(state.width, state.height, { hideGrid: true, hideNotes: true });

    currentAbortController = new AbortController();
    if (btnStopSynth) btnStopSynth.style.display = 'inline-flex';
    if (spinner) spinner.style.display = 'inline-block';

    // Set output card to violet while generating (matching Prompt Studio)
    if (outContainer) {
      outContainer.style.background = '#2e1065';
      outContainer.style.borderColor = '#9333ea';
      outContainer.style.boxShadow = '0 0 24px rgba(147, 51, 234, 0.55)';
      try {
        outContainer.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      } catch (_) {}
    }
    if (out) {
      out.style.background = '#1e1138';
      out.style.borderColor = '#7e22ce';
      out.style.color = '#e9d5ff';
      if (!out.value.trim()) {
        out.placeholder = 'Generating prompt...';
      }
    }
    if (targetBadge) {
      targetBadge.textContent = profileSelect?.value || 'Diffusion Staging Result';
    }
    if (durBadge) durBadge.style.display = 'none';
    if (tokBadge) tokBadge.style.display = 'none';

    btnSynth.disabled = true;
    btnSynth.style.background = 'linear-gradient(135deg, #9333ea, #db2777)';
    btnSynth.style.borderColor = '#c026d3';
    btnSynth.style.boxShadow = '0 0 16px rgba(219,39,119,0.5)';
    if (btnText) btnText.textContent = '✨ Synthesizing... (0.0s)';

    const startMs = performance.now();
    const timer = setInterval(() => {
      if (btnText) {
        const elapsed = ((performance.now() - startMs) / 1000).toFixed(1);
        btnText.textContent = `✨ Synthesizing... (${elapsed}s)`;
      }
    }, 100);

    try {
      const res = await fetch('/admin/compositions/synthesize', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        signal: currentAbortController.signal,
        body: JSON.stringify({
          scene_json: JSON.stringify(sceneObj),
          canvas_image_data: snapshot,
          target_profile: profileSelect?.value || '',
          user_hint: directorHint,
          provider_id: document.getElementById('directorProvider')?.value || '',
          model: document.getElementById('directorModel')?.value || '',
          think_level: document.getElementById('directorThink')?.value || '',
        }),
      });
      const data = await res.json();
      if (!res.ok || data.status !== 'ok') throw new Error(data.error || 'Synthesis failed');

      const duration = Number(data.duration_sec || ((performance.now() - startMs) / 1000));
      const durationStr = `${duration.toFixed(1)}s`;

      // Transition output card to emerald green upon delivery (matching Prompt Studio)
      if (outContainer) {
        outContainer.style.background = '#052e24';
        outContainer.style.borderColor = '#10b981';
        outContainer.style.boxShadow = '0 0 20px rgba(16, 185, 129, 0.45)';
        try {
          outContainer.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
        } catch (_) {}
      }
      if (out) {
        out.value = data.prompt || '';
        out.style.background = '#03281f';
        out.style.borderColor = '#059669';
        out.style.color = '#a7f3d0';
      }
      if (durBadge) {
        durBadge.textContent = `⏱️ ${durationStr}`;
        durBadge.style.display = 'inline-block';
      }
      if (tokBadge && data.prompt && data.prompt.trim()) {
        const approxTok = Math.max(1, Math.round(data.prompt.trim().split(/\s+/).length * 1.3));
        tokBadge.textContent = `~${approxTok} tok`;
        tokBadge.style.display = 'inline-block';
      }
      if (targetBadge) {
        targetBadge.textContent = data.target_profile || profileSelect?.value || 'Diffusion Staging Result';
      }
      const remixLink = document.getElementById('btnSendToRemix');
      if (remixLink) {
        const tp = encodeURIComponent(data.target_profile || profileSelect?.value || '');
        remixLink.href = `/?tab=studio&concept=${encodeURIComponent(data.prompt || '')}&target_profile=${tp}`;
      }
      if (typeof window.addPromptToHistoryList === 'function') {
        window.addPromptToHistoryList({
          target: data.target_profile || profileSelect?.value || '',
          duration_sec: duration,
          provider: data.provider || '',
          model: data.model || '',
          output: data.prompt || '',
          input: directorHint,
        });
      }
      if (typeof window.notifyGenerationFinished === 'function') window.notifyGenerationFinished();
      notify(`Prompt synthesized in ${durationStr} via [${data.provider || 'AI'}] ${data.model || ''}`, 'success');
    } catch (err) {
      resetOutputCardStyles();
      if (err.name === 'AbortError') {
        notify('Prompt synthesis stopped.', 'info');
      } else {
        notify(`Synthesis failed: ${err.message}`, 'error');
      }
    } finally {
      clearInterval(timer);
      currentAbortController = null;
      btnSynth.disabled = false;
      btnSynth.style.background = origBtnBg;
      btnSynth.style.borderColor = origBtnBorder;
      btnSynth.style.boxShadow = origBtnShadow;
      if (out) out.placeholder = origPlaceholder;
      if (btnStopSynth) btnStopSynth.style.display = 'none';
      if (spinner) spinner.style.display = 'none';
      if (btnText) btnText.textContent = '🚀 Synthesize Diffusion Prompt';
    }
  });

  document.getElementById('btnCopyPrompt')?.addEventListener('click', (e) => {
    const val = document.getElementById('directorPromptOutput')?.value || '';
    if (val && typeof window.copyToClipboard === 'function') {
      window.copyToClipboard(val, e.currentTarget, 'Prompt copied to clipboard!');
    }
  });

  document.getElementById('directorUserHint')?.addEventListener('input', updateManifestPreview);

  window.updateDirectorActiveIndicator = function () {
    const provEl = document.getElementById('directorProvider');
    const modEl = document.getElementById('directorModel');
    const thinkEl = document.getElementById('directorThink');
    const hintEl = document.getElementById('directorLLMCurrentHint');
    if (!hintEl) return;
    const p = provEl?.selectedOptions?.[0]?.textContent?.trim() || provEl?.value || '';
    const m = modEl?.value || '';
    let label = `[${p}] ${m}`;
    if (thinkEl && !thinkEl.disabled && thinkEl.value && thinkEl.value !== 'default') {
      label += ` (${thinkEl.value})`;
    }
    hintEl.textContent = label;
  };
  window.switchI2SProvider = function () {
    if (typeof window.switchProviderSelect === 'function') {
      window.switchProviderSelect('i2s');
    }
  };

  function applySceneData(raw) {
    const hydrated = hydrateSceneTo3D(raw);
    state.aspectRatio = hydrated.aspectRatio;
    state.width = hydrated.width;
    state.height = hydrated.height;
    state.studioTheme = hydrated.studioTheme;
    state.translucent = hydrated.translucent;
    state.environmentType = hydrated.environmentType;
    state.environment = hydrated.environment;
    state.timeOfDay = hydrated.timeOfDay;
    state.elements = hydrated.elements;
    state.interactions = hydrated.interactions || [];
    state.selectedId = null;

    setAspectRatio(state.aspectRatio);
    engine.setStudioTheme(state.studioTheme);
    engine.setTranslucent(state.translucent);
    document.getElementById('btnToggleTranslucent')?.classList.toggle('active', state.translucent);
    const themeBtn = document.getElementById('btnToggleStudioTheme');
    if (themeBtn) {
      themeBtn.textContent = state.studioTheme === 'light' ? '☀ Studio' : '🌙 Dark';
      themeBtn.classList.toggle('active', state.studioTheme === 'dark');
    }

    const envIn = document.getElementById('sceneEnvironmentInput');
    if (envIn) envIn.value = state.environment;
    const timeIn = document.getElementById('sceneTimeOfDayInput');
    if (timeIn) timeIn.value = state.timeOfDay;
    const hintIn = document.getElementById('directorUserHint');
    if (hintIn && hydrated.directorNote) hintIn.value = hydrated.directorNote;

    engine.interactions = state.interactions;
    engine.syncElements(state.elements);
    if (state.interactions.length > 0) {
      engine.setInteractions(state.interactions);
    }
    engine.updateAllGazeTargets();
    if (hydrated.camera3d) {
      engine.restoreCamera3D(hydrated.camera3d);
      const lensSel = document.getElementById('camLensSelect');
      if (lensSel && hydrated.camera3d.focalLengthMm) {
        lensSel.value = String(Math.round(hydrated.camera3d.focalLengthMm));
      }
      const rollSl = document.getElementById('camRollSlider');
      if (rollSl) rollSl.value = Math.round(hydrated.camera3d.rollDeg || 0);
      const rollVal = document.getElementById('camRollVal');
      if (rollVal) rollVal.textContent = `${Math.round(hydrated.camera3d.rollDeg || 0)}°`;
    } else {
      engine.applyCameraPreset('front');
    }
    updateEmptyHint();
    updateEnvironmentHUD();
    updateInspector();
    updateCameraHUD(engine.getCameraMeta());
    updateManifestPreview();
  }

  // Presets & Randomizers
  const presetsUI = initPresetsUI({
    getState: () => state,
    getSelectedElement,
    applyPoseByName,
    onEnvironmentChanged: () => {
      updateEnvironmentHUD();
      updateManifestPreview();
    },
    onCharacterFieldChanged: () => {
      const el = getSelectedElement();
      if (el?.type === 'character') engine.nodeMap.get(el.id)?.updateBubble?.(el);
      updateManifestPreview();
    },
    showToast: notify,
  });
  document.getElementById('btnRandomizeEnvironment')?.addEventListener('click', presetsUI.randomizeEnvironment);
  document.getElementById('btnRandomizeChar')?.addEventListener('click', presetsUI.randomizeCharacter);

    // Load saved custom poses from server (filter out legacy 2D percentage-coordinate poses)
  fetch('/api/poses')
    .then((r) => (r.ok ? r.json() : []))
    .then((list) => {
      if (Array.isArray(list)) {
        customPosesCache = list.filter((p) => {
          try {
            return isValidPose3D(JSON.parse(p.pose_json));
          } catch (_) {
            return false;
          }
        });
        populatePoseDropdownAndShelves();
        const galleryModal = document.getElementById('poseGalleryModal');
        if (galleryModal && galleryModal.style.display === 'flex') {
          const activeCat = document.querySelector('.pose-cat-btn.active')?.getAttribute('data-cat') || 'all';
          renderPoseGallery(activeCat, document.getElementById('poseGallerySearch')?.value || '');
        }
      }
    })
    .catch(() => {});

  populatePoseDropdownAndShelves();

  // Initial Scene Load
  if (initData.sceneJSON) {
    try {
      const parsed = typeof initData.sceneJSON === 'string' ? JSON.parse(initData.sceneJSON) : initData.sceneJSON;
      if (parsed && typeof parsed === 'object') {
        applySceneData(parsed);
      }
    } catch (e) {
      console.warn('Failed to load saved 3D scene:', e);
    }
  } else {
    setAspectRatio('4:3');
    updateEmptyHint();
    updateEnvironmentHUD();
    updateCameraHUD(engine.getCameraMeta());
    updateManifestPreview();
  }

  window.updateDirectorActiveIndicator();
  window.__director3d = { engine, state, addElement, applyPoseByName, applySceneData, serializeScene3D: () => serializeScene3D(state, engine) };
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', initDirector3D);
} else {
  initDirector3D();
}
