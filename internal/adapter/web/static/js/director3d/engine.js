import * as THREE from 'three';
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';
import { TransformControls } from 'three/addons/controls/TransformControls.js';
import { createCharacterRig, PASTEL_PALETTE } from './mannequin.js';
import { createPropNode, createLightNode, createNoteNode } from './props3d.js';
import { solveTwoBoneIK, applyEyesLookAt, applyHeadAndEyesLookAt, clampJointEuler } from './poses3d.js';
import {
  getConnectedComponent,
  isMountedSource,
  captureExactLocalOffset,
  computeTargetWorldPos,
  getSourceAnchorWorldPos,
  solveInteractions,
  classifyAttachmentKind,
} from './interactions3d.js';
import { computeCameraCinematography } from './projection.js';

const STUDIO_THEMES = {
  light: {
    bg: 0xefeae6,
    floor: 0xe6e0db,
    gridMain: 0xc8c0b8,
    gridSub: 0xdcd5ce,
    hemiSky: 0xffffff,
    hemiGround: 0xd6cfc8,
    hemiIntensity: 1.05,
    keyIntensity: 1.15,
    rimIntensity: 0.42,
  },
  dark: {
    bg: 0x111216,
    floor: 0x181a20,
    gridMain: 0x383c48,
    gridSub: 0x242730,
    hemiSky: 0xbfd4f5,
    hemiGround: 0x1d1d24,
    hemiIntensity: 0.85,
    keyIntensity: 1.35,
    rimIntensity: 0.55,
  },
};

const CAMERA_PRESETS = {
  front: { pos: [0, 1.45, 4.4], target: [0, 0.92, 0] },
  three_quarter_l: { pos: [-2.8, 1.65, 3.6], target: [0, 0.92, 0] },
  three_quarter_r: { pos: [2.8, 1.65, 3.6], target: [0, 0.92, 0] },
  side_l: { pos: [-4.4, 1.35, 0], target: [0, 0.92, 0] },
  side_r: { pos: [4.4, 1.35, 0], target: [0, 0.92, 0] },
  back: { pos: [0, 1.45, -4.4], target: [0, 0.92, 0] },
  top: { pos: [0, 5.8, 0.35], target: [0, 0.4, 0] },
  low: { pos: [0.6, 0.35, 3.8], target: [0, 1.15, 0] },
  high: { pos: [1.6, 3.2, 3.4], target: [0, 0.75, 0] },
};

export class Director3DEngine {
  constructor(mountEl, callbacks = {}) {
    this.mountEl = mountEl;
    this.callbacks = callbacks;

    this.studioTheme = 'light';
    this.translucent = false;
    this.interactionMode = 'object'; // 'object' | 'pose'
    this.transformMode = 'translate'; // 'translate' | 'rotate' | 'scale'
    this.cameraLocked = false;
    this.showGrid = true;
    this.showBubbles = true;
    this.showIKHandles = true;
    this.cameraRollDeg = 0;
    this.activeCameraPreset = 'front';

    this.selectedId = null;
    this.selectedJointName = null;
    this.selectedIKName = null;

    this.nodeMap = new Map();
    this.elementRefs = new Map();
    this.interactions = [];
    this.linkGroupTransforms = false;
    this._groupDrag = null;
    this.ikGroup = new THREE.Group();
    this.ikGroup.name = 'activeIKHandles';
    this.interactionHelperGroup = new THREE.Group();
    this.interactionHelperGroup.name = 'interactionHelpers';
    this.interactionHelperGroup.userData.isHelper = true;

    this.raycaster = new THREE.Raycaster();
    this.pointerNDC = new THREE.Vector2();
    this.pointerDownPos = { x: 0, y: 0 };
    this.disposed = false;
    this.rafId = null;

    this._initScene();
    this._initEvents();
    this._animate();
  }

  _initScene() {
    const w = Math.max(320, this.mountEl.clientWidth || 800);
    const h = Math.max(240, this.mountEl.clientHeight || 600);

    this.scene = new THREE.Scene();
    this.scene.background = new THREE.Color(STUDIO_THEMES.light.bg);

    this.camera = new THREE.PerspectiveCamera(39.6, w / h, 0.05, 100);
    this.camera.setFocalLength(35);
    this.camera.position.set(0, 1.45, 4.4);

    this.renderer = new THREE.WebGLRenderer({
      antialias: true,
      preserveDrawingBuffer: true,
      alpha: false,
      powerPreference: 'high-performance',
    });
    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
    this.renderer.setSize(w, h);
    this.renderer.shadowMap.enabled = true;
    this.renderer.shadowMap.type = THREE.PCFSoftShadowMap;
    this.renderer.outputColorSpace = THREE.SRGBColorSpace;
    this.renderer.toneMapping = THREE.ACESFilmicToneMapping;
    this.renderer.toneMappingExposure = 1.02;

    this.mountEl.innerHTML = '';
    this.renderer.domElement.style.display = 'block';
    this.renderer.domElement.style.width = '100%';
    this.renderer.domElement.style.height = '100%';
    this.renderer.domElement.style.outline = 'none';
    this.mountEl.appendChild(this.renderer.domElement);

    // Controls
    this.controls = new OrbitControls(this.camera, this.renderer.domElement);
    this.controls.enableDamping = true;
    this.controls.dampingFactor = 0.08;
    this.controls.target.set(0, 0.92, 0);
    this.controls.minDistance = 0.25;
    this.controls.maxDistance = 24;
    this.controls.maxPolarAngle = Math.PI * 0.498;
    this.controls.update();

    this.transformControls = new TransformControls(this.camera, this.renderer.domElement);
    this.transformControls.setSize(0.78);
    this.transformHelper = typeof this.transformControls.getHelper === 'function'
      ? this.transformControls.getHelper()
      : this.transformControls;
    this.scene.add(this.transformHelper);

    this.transformControls.addEventListener('dragging-changed', (ev) => {
      this.controls.enabled = !ev.value && !this.cameraLocked;
      if (ev.value) {
        if (this.linkGroupTransforms && this.interactionMode === 'object' && this.selectedId && (this.transformMode === 'translate' || this.transformMode === 'rotate')) {
          this._beginGroupDrag(this.selectedId);
        }
      } else {
        this._groupDrag = null;
        if (this.interactionMode === 'object' && (this.transformMode === 'translate' || this.transformMode === 'rotate')) {
          this.runInteractions({ allowPostureAdapt: true, allowHorizontalNudge: false });
        } else {
          this.runInteractions({ allowPostureAdapt: true });
        }
        if (this.callbacks.onTransformEnd) {
          this.callbacks.onTransformEnd();
        }
      }
    });

    this.transformControls.addEventListener('objectChange', () => {
      this._handleTransformChange();
    });

    // Studio Lighting Rig
    const theme = STUDIO_THEMES.light;
    this.hemiLight = new THREE.HemisphereLight(theme.hemiSky, theme.hemiGround, theme.hemiIntensity);
    this.scene.add(this.hemiLight);

    this.keyLight = new THREE.DirectionalLight(0xfffaf2, theme.keyIntensity);
    this.keyLight.position.set(3.2, 5.2, 4.0);
    this.keyLight.castShadow = true;
    this.keyLight.shadow.mapSize.set(2048, 2048);
    this.keyLight.shadow.camera.near = 0.5;
    this.keyLight.shadow.camera.far = 20;
    const sd = 4.5;
    this.keyLight.shadow.camera.left = -sd;
    this.keyLight.shadow.camera.right = sd;
    this.keyLight.shadow.camera.top = sd;
    this.keyLight.shadow.camera.bottom = -sd;
    this.keyLight.shadow.bias = -0.0004;
    this.keyLight.shadow.radius = 2.5;
    this.scene.add(this.keyLight);

    this.rimLight = new THREE.DirectionalLight(0xdce8ff, theme.rimIntensity);
    this.rimLight.position.set(-3.0, 2.8, -3.5);
    this.scene.add(this.rimLight);

    // Floor & Grid
    const floorGeo = new THREE.PlaneGeometry(40, 40);
    this.floorMat = new THREE.MeshStandardMaterial({
      color: theme.floor,
      roughness: 0.96,
      metalness: 0.0,
    });
    this.floorMesh = new THREE.Mesh(floorGeo, this.floorMat);
    this.floorMesh.rotation.x = -Math.PI / 2;
    this.floorMesh.receiveShadow = true;
    this.floorMesh.name = 'studioFloor';
    this.scene.add(this.floorMesh);

    this.gridHelper = new THREE.GridHelper(16, 16, theme.gridMain, theme.gridSub);
    this.gridHelper.position.y = 0.002;
    this.gridHelper.material.transparent = true;
    this.gridHelper.material.opacity = 0.5;
    this.gridHelper.userData.isHelper = true;
    this.scene.add(this.gridHelper);

    this.scene.add(this.ikGroup);
    this.scene.add(this.interactionHelperGroup);

    // Editor-only dashed cyan sightline showing active character's Look-At target
    const gazeGeo = new THREE.BufferGeometry().setFromPoints([new THREE.Vector3(), new THREE.Vector3()]);
    const gazeMat = new THREE.LineDashedMaterial({
      color: 0x0ea5e9,
      dashSize: 0.08,
      gapSize: 0.06,
      transparent: true,
      opacity: 0.78,
      depthTest: false,
    });
    this.gazeLine = new THREE.Line(gazeGeo, gazeMat);
    this.gazeLine.visible = false;
    this.gazeLine.renderOrder = 22;
    this.gazeLine.userData.isHelper = true;
    this.scene.add(this.gazeLine);
  }

  _initEvents() {
    const dom = this.renderer.domElement;

    this._onPointerDown = (e) => {
      if (e.button !== 0) return;
      this.pointerDownPos = { x: e.clientX, y: e.clientY };
    };

    this._onPointerUp = (e) => {
      if (e.button !== 0) return;
      const dx = e.clientX - this.pointerDownPos.x;
      const dy = e.clientY - this.pointerDownPos.y;
      if (dx * dx + dy * dy > 25) return; // Ignore orbit drags
      if (this.transformControls.dragging) return;
      this._pickObject(e);
    };

    dom.addEventListener('pointerdown', this._onPointerDown);
    dom.addEventListener('pointerup', this._onPointerUp);

    this.controls.addEventListener('change', () => {
      if (this.callbacks.onCameraChange) {
        this.callbacks.onCameraChange(this.getCameraMeta());
      }
    });

    this._resizeObserver = new ResizeObserver(() => {
      this.resize();
    });
    this._resizeObserver.observe(this.mountEl);
  }

  _pickObject(e) {
    const rect = this.renderer.domElement.getBoundingClientRect();
    if (!rect.width || !rect.height) return;
    this.pointerNDC.x = ((e.clientX - rect.left) / rect.width) * 2 - 1;
    this.pointerNDC.y = -((e.clientY - rect.top) / rect.height) * 2 + 1;

    this.raycaster.setFromCamera(this.pointerNDC, this.camera);

    // 1. Check IK handles first when in pose mode
    if (this.interactionMode === 'pose' && this.ikGroup.children.length > 0 && this.ikGroup.visible) {
      const ikHits = this.raycaster.intersectObjects(this.ikGroup.children, false);
      if (ikHits.length > 0) {
        const hit = ikHits[0].object;
        this.selectedId = hit.userData.elementId;
        this.selectedIKName = hit.userData.ikName;
        this.selectedJointName = null;
        this._attachActiveGizmo();
        if (this.callbacks.onSelect) {
          this.callbacks.onSelect(this.selectedId, { ikName: this.selectedIKName, jointName: null });
        }
        return;
      }
    }

    // 2. Check all staged element nodes
    const targets = [];
    this.nodeMap.forEach((node) => targets.push(node.root));
    const hits = this.raycaster.intersectObjects(targets, true);
    for (const h of hits) {
      const obj = h.object;
      if (!obj.visible) continue;
      if (obj.userData && obj.userData.elementId) {
        const elId = obj.userData.elementId;
        const jointName = obj.userData.jointName || null;
        this.selectElement(elId, { jointName });
        return;
      }
    }

    // 3. Clicked empty space / floor -> deselect
    this.selectElement(null);
  }

  _handleTransformChange() {
    if (!this.selectedId) return;
    const node = this.nodeMap.get(this.selectedId);
    const el = this.elementRefs.get(this.selectedId);
    if (!node || !el) return;

    if (this.interactionMode === 'pose' && el.type === 'character') {
      if (this.selectedIKName && node.ikHandles?.[this.selectedIKName]) {
        const handle = node.ikHandles[this.selectedIKName];
        solveTwoBoneIK(node, this.selectedIKName, handle.position);
        // If this limb is pinned via an attachment, live-update its exact local contact spot on the target
        const linked = this.interactions.find(
          (a) => a && a.sourceId === el.id && a.sourcePart === this.selectedIKName && (a.kind || classifyAttachmentKind(a.sourcePart)) === 'limb'
        );
        if (linked) {
          const targetNode = this.nodeMap.get(linked.targetId);
          if (targetNode) {
            linked.localOffset = captureExactLocalOffset(node, linked.sourcePart, targetNode, linked.targetPart);
            linked.targetSpot = 'exact';
          }
        }
      } else if (this.selectedJointName && node.joints?.[this.selectedJointName]) {
        const joint = node.joints[this.selectedJointName];
        clampJointEuler(this.selectedJointName, joint.rotation);
        node.syncIKHandles?.();
      }
      this.runInteractions({ allowPostureAdapt: false });
      if (this.callbacks.onSceneMutated) this.callbacks.onSceneMutated(el.id);
      return;
    }

    // Object mode: keep unmounted non-light/note/marker grounded >= 0 unless floating pose
    if (!isMountedSource(el.id, this.interactions) && (el.type === 'character' || (el.type === 'prop' && el.markerRole !== 'character_feature' && el.subtype !== 'marker'))) {
      if (node.root.position.y < 0) node.root.position.y = 0;
    }
    if (this.transformMode === 'translate') {
      el._basePosXZ = null;
    }
    if (this._groupDrag && this._groupDrag.leaderId === el.id) {
      this._applyGroupDragDelta();
    } else if (this.transformMode === 'scale') {
      this.runInteractions({ allowPostureAdapt: true, allowHorizontalNudge: false });
    } else {
      this.runInteractions({ allowPostureAdapt: false });
    }
    if (el.type === 'character' && node.syncIKHandles) {
      node.syncIKHandles();
    }
    this.updateAllGazeTargets();
    this._updateInteractionHelpers();
    if (this.callbacks.onSceneMutated) this.callbacks.onSceneMutated(el.id);
  }

  _beginGroupDrag(leaderId) {
    const leaderNode = this.nodeMap.get(leaderId);
    if (!leaderNode) {
      this._groupDrag = null;
      return;
    }
    const cluster = getConnectedComponent(leaderId, this.interactions);
    if (cluster.size <= 1) {
      this._groupDrag = null;
      return;
    }
    leaderNode.root.updateMatrixWorld(true);
    const invLeaderStart = leaderNode.root.matrixWorld.clone().invert();
    const members = [];
    cluster.forEach((id) => {
      if (id === leaderId) return;
      const n = this.nodeMap.get(id);
      if (!n) return;
      n.root.updateMatrixWorld(true);
      members.push({ id, node: n, startMatrix: n.root.matrixWorld.clone() });
    });
    this._groupDrag = { leaderId, invLeaderStart, members };
  }

  _applyGroupDragDelta() {
    if (!this._groupDrag) return;
    const leaderNode = this.nodeMap.get(this._groupDrag.leaderId);
    if (!leaderNode) return;
    leaderNode.root.updateMatrixWorld(true);
    const deltaMat = new THREE.Matrix4().multiplyMatrices(leaderNode.root.matrixWorld, this._groupDrag.invLeaderStart);
    const nextMat = new THREE.Matrix4();
    const pos = new THREE.Vector3();
    const quat = new THREE.Quaternion();
    const scl = new THREE.Vector3();
    for (const m of this._groupDrag.members) {
      nextMat.multiplyMatrices(deltaMat, m.startMatrix);
      nextMat.decompose(pos, quat, scl);
      m.node.root.position.copy(pos);
      m.node.root.quaternion.copy(quat);
      m.node.root.scale.copy(scl);
      const mEl = this.elementRefs.get(m.id);
      if (mEl) mEl._basePosXZ = null;
      m.node.root.updateMatrixWorld(true);
      m.node.syncIKHandles?.();
      m.node.repositionBubble?.();
    }
  }

  setLinkGroupTransforms(enabled) {
    this.linkGroupTransforms = Boolean(enabled);
    if (!this.linkGroupTransforms) this._groupDrag = null;
  }

  applyRigidGroupTransformToElement(leaderId, mutateFn) {
    if (this.linkGroupTransforms) {
      this._beginGroupDrag(leaderId);
    } else {
      this._groupDrag = null;
    }
    const leaderNode = this.nodeMap.get(leaderId);
    if (!leaderNode) {
      this._groupDrag = null;
      return;
    }
    mutateFn(leaderNode);
    const leaderEl = this.elementRefs.get(leaderId);
    if (leaderEl) leaderEl._basePosXZ = null;
    leaderNode.root.updateMatrixWorld(true);
    if (this.linkGroupTransforms && this._groupDrag) {
      this._applyGroupDragDelta();
      this._groupDrag = null;
    }
    leaderNode.syncIKHandles?.();
    leaderNode.repositionBubble?.();
    this.runInteractions({ allowPostureAdapt: false });
  }

  setInteractions(list) {
    this.interactions = Array.isArray(list) ? list : [];
    this.runInteractions({ allowPostureAdapt: true });
  }

  runInteractions(opts = { allowPostureAdapt: true }) {
    solveInteractions(this.interactions, this.nodeMap, this.elementRefs, opts);
    this._updateInteractionHelpers();
    this.updateAllGazeTargets();
    if (this.callbacks.onInteractionsSolved) {
      this.callbacks.onInteractionsSolved();
    }
  }

  restoreCharacterBasePosture(el) {
    if (!el || el.type !== 'character') return;
    const node = this.nodeMap.get(el.id);
    if (!node) return;
    const savedHeadRot = node.joints?.head
      ? { x: node.joints.head.rotation.x, y: node.joints.head.rotation.y, z: node.joints.head.rotation.z }
      : null;
    const savedEyes = node.getEyeGaze ? node.getEyeGaze() : null;
    if (el.basePose3d) {
      node.applyPose3D?.(el.basePose3d);
      el.pose3d = JSON.parse(JSON.stringify(el.basePose3d));
    }
    if (savedHeadRot && node.joints?.head) {
      node.joints.head.rotation.set(savedHeadRot.x, savedHeadRot.y, savedHeadRot.z);
    }
    if (savedEyes && node.setEyeGaze) {
      node.setEyeGaze(savedEyes.yaw, savedEyes.pitch);
    }
    if (el._basePosXZ) {
      node.root.position.x = el._basePosXZ.x;
      node.root.position.z = el._basePosXZ.z;
      el._basePosXZ = null;
    }
    node.root.position.y = 0;
    node.snapToFloor?.();
    node.syncIKHandles?.();
    node.repositionBubble?.();
    el._wasAdapted = false;
    el._wasElevated = false;
    this.updateAllGazeTargets();
  }

  _clearInteractionHelpers() {
    while (this.interactionHelperGroup.children.length > 0) {
      const child = this.interactionHelperGroup.children.pop();
      child.geometry?.dispose();
      child.material?.dispose();
    }
  }

  _updateInteractionHelpers() {
    this._clearInteractionHelpers();
    if (!this.interactions || !this.interactions.length) return;
    const tPos = new THREE.Vector3();
    const sPos = new THREE.Vector3();
    for (const att of this.interactions) {
      const sNode = this.nodeMap.get(att.sourceId);
      const tNode = this.nodeMap.get(att.targetId);
      if (!sNode || !tNode) continue;
      if (!computeTargetWorldPos(att, this.nodeMap, tPos)) continue;
      getSourceAnchorWorldPos(sNode, att.sourcePart, sPos);
      const color = att.status === 'elevated'
        ? 0x38bdf8
        : (att.status === 'stretched' ? 0xf59e0b : 0x10b981);

      const pin = new THREE.Mesh(
        new THREE.SphereGeometry(0.032, 12, 10),
        new THREE.MeshBasicMaterial({ color, transparent: true, opacity: 0.9, depthTest: false })
      );
      pin.position.copy(tPos);
      pin.renderOrder = 24;
      pin.userData.isHelper = true;
      this.interactionHelperGroup.add(pin);

      if (sPos.distanceToSquared(tPos) > 0.0009) {
        const lineGeo = new THREE.BufferGeometry().setFromPoints([sPos.clone(), tPos.clone()]);
        const lineMat = new THREE.LineBasicMaterial({ color, transparent: true, opacity: 0.72, depthTest: false });
        const line = new THREE.Line(lineGeo, lineMat);
        line.renderOrder = 23;
        line.userData.isHelper = true;
        this.interactionHelperGroup.add(line);
      }

      if ((att.status === 'elevated' || att.adaptation === 'elevated') && sNode.root.position.y > 0.05) {
        const ex = sNode.root.position.x;
        const ey = sNode.root.position.y;
        const ez = sNode.root.position.z;
        const dropGeo = new THREE.BufferGeometry().setFromPoints([
          new THREE.Vector3(ex, ey, ez),
          new THREE.Vector3(ex, 0.005, ez),
        ]);
        const dropMat = new THREE.LineDashedMaterial({
          color: 0x38bdf8,
          dashSize: 0.06,
          gapSize: 0.04,
          transparent: true,
          opacity: 0.85,
          depthTest: false,
        });
        const dropLine = new THREE.Line(dropGeo, dropMat);
        dropLine.computeLineDistances();
        dropLine.renderOrder = 22;
        dropLine.userData.isHelper = true;
        this.interactionHelperGroup.add(dropLine);

        const ringGeo = new THREE.RingGeometry(0.12, 0.15, 24);
        const ringMat = new THREE.MeshBasicMaterial({
          color: 0x38bdf8,
          side: THREE.DoubleSide,
          transparent: true,
          opacity: 0.72,
          depthTest: false,
        });
        const ring = new THREE.Mesh(ringGeo, ringMat);
        ring.rotation.x = -Math.PI / 2;
        ring.position.set(ex, 0.006, ez);
        ring.renderOrder = 22;
        ring.userData.isHelper = true;
        this.interactionHelperGroup.add(ring);
      }
    }
  }

  _attachActiveGizmo() {
    this.transformControls.detach();
    this.ikGroup.clear();

    if (!this.selectedId) return;
    const node = this.nodeMap.get(this.selectedId);
    const el = this.elementRefs.get(this.selectedId);
    if (!node || !el) return;

    if (this.interactionMode === 'pose' && el.type === 'character') {
      if (this.showIKHandles && node.ikHandles) {
        node.syncIKHandles?.();
        Object.values(node.ikHandles).forEach((h) => {
          this.ikGroup.add(h);
        });
      }

      if (this.selectedIKName && node.ikHandles?.[this.selectedIKName]) {
        this.transformControls.setMode('translate');
        this.transformControls.setSpace('world');
        this.transformControls.attach(node.ikHandles[this.selectedIKName]);
        return;
      }

      if (this.selectedJointName && node.joints?.[this.selectedJointName]) {
        this.transformControls.setMode('rotate');
        this.transformControls.setSpace('local');
        this.transformControls.attach(node.joints[this.selectedJointName]);
        return;
      }
      return;
    }

    // Object mode
    this.transformControls.setMode(this.transformMode);
    this.transformControls.setSpace(this.transformMode === 'translate' ? 'world' : 'local');
    this.transformControls.attach(node.root);
  }

  syncElements(elements) {
    const incomingIds = new Set(elements.map((e) => e.id));

    // Remove deleted elements
    for (const [id, node] of this.nodeMap.entries()) {
      if (!incomingIds.has(id)) {
        if (this.selectedId === id) {
          this.transformControls.detach();
          this.ikGroup.clear();
          this.selectedId = null;
        }
        node.root.parent?.remove(node.root);
        node.dispose?.();
        this.nodeMap.delete(id);
        this.elementRefs.delete(id);
      }
    }

    // Add or update elements
    let charCount = 0;
    elements.forEach((el) => {
      this.elementRefs.set(el.id, el);
      let node = this.nodeMap.get(el.id);
      if (!node) {
        node = this._createNodeForElement(el, charCount);
        this.nodeMap.set(el.id, node);
        this.scene.add(node.root);
      }
      if (el.type === 'character') charCount++;

      // Apply transform
      if (el.pos3d) node.root.position.set(el.pos3d.x || 0, el.pos3d.y || 0, el.pos3d.z || 0);
      if (el.rot3d) node.root.rotation.set(el.rot3d.x || 0, el.rot3d.y || 0, el.rot3d.z || 0);
      if (el.scale3d) node.root.scale.set(el.scale3d.x || 1, el.scale3d.y || 1, el.scale3d.z || 1);

      if (el.type === 'character') {
        if (el.color && node.colorHex !== el.color) node.setColor(el.color);
        node.setTranslucent(this.translucent);
        if (el.pose3d) node.applyPose3D(el.pose3d);
        if (!isMountedSource(el.id, this.interactions) && (!el.pose3d || !el.poseName?.toLowerCase().includes('hang'))) {
          node.snapToFloor?.();
          node.syncIKHandles?.();
        }
        node.updateBubble?.(el);
        node.setBubbleVisible?.(this.showBubbles);
      } else if (el.type === 'prop') {
        if (el.color && node.colorHex !== el.color) node.setColor(el.color);
      } else if (el.type === 'light') {
        if (el.color && node.colorHex !== el.color) node.setColor(el.color);
      } else if (el.type === 'note') {
        node.setText?.(el.text || 'Directive Note');
      }
    });

    // Attach bone markers onto target characters after all nodes exist
    this.reattachAllMarkers(elements);
    this._rebalanceStudioLights();
    this.runInteractions();
    this._attachActiveGizmo();
  }

  _createNodeForElement(el, charIdx) {
    if (el.type === 'character') {
      const node = createCharacterRig(el, {
        colorIndex: charIdx,
        translucent: this.translucent,
      });
      if (!el.color) el.color = node.colorHex || PASTEL_PALETTE[charIdx % PASTEL_PALETTE.length];
      return node;
    }
    if (el.type === 'light') return createLightNode(el);
    if (el.type === 'note') return createNoteNode(el);
    return createPropNode(el);
  }

  rebuildElementNode(el) {
    const oldNode = this.nodeMap.get(el.id);
    const savedPos = oldNode ? oldNode.root.position.clone() : new THREE.Vector3(el.pos3d?.x || 0, el.pos3d?.y || 0, el.pos3d?.z || 0);
    const savedRot = oldNode ? oldNode.root.rotation.clone() : new THREE.Euler(el.rot3d?.x || 0, el.rot3d?.y || 0, el.rot3d?.z || 0);
    const savedScale = oldNode ? oldNode.root.scale.clone() : new THREE.Vector3(el.scale3d?.x || 1, el.scale3d?.y || 1, el.scale3d?.z || 1);
    const savedPose = oldNode?.getPose3D ? oldNode.getPose3D() : el.pose3d;

    if (oldNode) {
      if (this.selectedId === el.id) this.transformControls.detach();
      oldNode.root.parent?.remove(oldNode.root);
      oldNode.dispose?.();
      this.nodeMap.delete(el.id);
    }

    const node = this._createNodeForElement(el, 0);
    node.root.position.copy(savedPos);
    node.root.rotation.copy(savedRot);
    node.root.scale.copy(savedScale);
    if (el.type === 'character' && savedPose) {
      node.applyPose3D(savedPose);
      if (!isMountedSource(el.id, this.interactions)) node.snapToFloor?.();
    }
    if (el.type === 'character') {
      node.updateBubble?.(el);
      node.setBubbleVisible?.(this.showBubbles);
    }
    this.nodeMap.set(el.id, node);
    this.elementRefs.set(el.id, el);
    this.scene.add(node.root);

    this.reattachAllMarkers(Array.from(this.elementRefs.values()));
    this._rebalanceStudioLights();
    this.updateAllGazeTargets();
    if (this.selectedId === el.id) {
      node.setSelected?.(true);
      this._attachActiveGizmo();
    }
    return node;
  }

  reattachAllMarkers(elements) {
    elements.forEach((el) => {
      if (el.type !== 'prop' || (el.markerRole !== 'character_feature' && el.subtype !== 'marker')) return;
      const markerNode = this.nodeMap.get(el.id);
      if (!markerNode) return;
      const targetCharNode = el.targetCharacterId ? this.nodeMap.get(el.targetCharacterId) : null;
      if (targetCharNode && targetCharNode.getJointObject) {
        const joint = targetCharNode.getJointObject(el.targetBodyPart || 'torso');
        if (markerNode.root.parent !== joint) {
          joint.add(markerNode.root);
          markerNode.root.position.set(0, 0, 0.08);
          markerNode.root.rotation.set(0, 0, 0);
          // Compensate for character heightScaleGroup scaling so marker stays crisp size
          const s = targetCharNode.scaleGroup ? (1 / targetCharNode.scaleGroup.scale.y) : 1;
          markerNode.root.scale.setScalar(s);
        }
      } else if (markerNode.root.parent !== this.scene) {
        this.scene.add(markerNode.root);
        markerNode.root.scale.setScalar(1);
        if (el.pos3d) markerNode.root.position.set(el.pos3d.x || 0, el.pos3d.y || 1.2, el.pos3d.z || 0);
      }
    });
  }

  _rebalanceStudioLights() {
    let customLights = 0;
    this.elementRefs.forEach((el) => {
      if (el.type === 'light') customLights++;
    });
    const theme = STUDIO_THEMES[this.studioTheme] || STUDIO_THEMES.light;
    this.keyLight.intensity = customLights > 0 ? theme.keyIntensity * 0.42 : theme.keyIntensity;
    this.hemiLight.intensity = customLights > 0 ? theme.hemiIntensity * 0.78 : theme.hemiIntensity;
  }

  updateAllGazeTargets() {
    const tmp = new THREE.Vector3();
    const eyeWorld = new THREE.Vector3();
    let drewSightline = false;

    this.elementRefs.forEach((el) => {
      if (el.type !== 'character') return;
      const rig = this.nodeMap.get(el.id);
      if (!rig) return;

      if (!el.lookingAtId) {
        if (el.eyeGaze && rig.setEyeGaze) {
          rig.setEyeGaze(
            THREE.MathUtils.degToRad(el.eyeGaze.x || 0),
            THREE.MathUtils.degToRad(el.eyeGaze.y || 0)
          );
        }
        return;
      }

      let hasTarget = false;
      if (el.lookingAtId === '__camera__') {
        tmp.copy(this.camera.position);
        hasTarget = true;
      } else {
        const targetNode = this.nodeMap.get(el.lookingAtId);
        if (targetNode) {
          if (targetNode.getTargetPartWorldPosition) {
            targetNode.getTargetPartWorldPosition(el.lookingAtPart || 'head', tmp);
          } else if (targetNode.getCenterWorldPosition) {
            targetNode.getCenterWorldPosition(tmp);
          } else {
            targetNode.root.getWorldPosition(tmp);
          }
          hasTarget = true;
        }
      }

      if (!hasTarget) return;
      if ((el.gazeMode || 'eyes_only') === 'head_and_eyes') {
        applyHeadAndEyesLookAt(rig, tmp);
      } else {
        applyEyesLookAt(rig, tmp);
      }

      if (el.id === this.selectedId && rig.eyesPivot && this.gazeLine) {
        rig.eyesPivot.getWorldPosition(eyeWorld);
        const posArr = this.gazeLine.geometry.attributes.position.array;
        posArr[0] = eyeWorld.x; posArr[1] = eyeWorld.y; posArr[2] = eyeWorld.z;
        posArr[3] = tmp.x; posArr[4] = tmp.y; posArr[5] = tmp.z;
        this.gazeLine.geometry.attributes.position.needsUpdate = true;
        this.gazeLine.computeLineDistances();
        this.gazeLine.visible = true;
        drewSightline = true;
      }
    });

    if (!drewSightline && this.gazeLine) {
      this.gazeLine.visible = false;
    }
  }

  selectElement(id, opts = {}) {
    if (this.selectedId && this.nodeMap.has(this.selectedId)) {
      this.nodeMap.get(this.selectedId).setSelected?.(false);
    }
    this.selectedId = id;
    this.selectedIKName = opts.ikName || null;
    this.selectedJointName = opts.jointName || null;

    if (id && this.nodeMap.has(id)) {
      const node = this.nodeMap.get(id);
      node.setSelected?.(true);
      if (this.interactionMode === 'pose' && !this.selectedJointName && !this.selectedIKName && node.skeletonType === 'biped') {
        this.selectedJointName = 'head';
      }
    }

    this._attachActiveGizmo();
    this.updateAllGazeTargets();
    if (this.callbacks.onSelect) {
      this.callbacks.onSelect(this.selectedId, {
        jointName: this.selectedJointName,
        ikName: this.selectedIKName,
      });
    }
  }

  setInteractionMode(mode) {
    this.interactionMode = mode === 'pose' ? 'pose' : 'object';
    if (this.interactionMode === 'object') {
      this.selectedIKName = null;
      this.selectedJointName = null;
    } else if (this.selectedId) {
      const node = this.nodeMap.get(this.selectedId);
      if (node?.skeletonType === 'biped' && !this.selectedJointName) {
        this.selectedJointName = 'head';
      }
    }
    this._attachActiveGizmo();
  }

  setTransformMode(mode) {
    if (!['translate', 'rotate', 'scale'].includes(mode)) return;
    this.transformMode = mode;
    if (this.interactionMode === 'object') {
      this.transformControls.setMode(mode);
      this.transformControls.setSpace(mode === 'translate' ? 'world' : 'local');
    }
  }

  setSelectedJoint(jointName) {
    this.selectedJointName = jointName;
    this.selectedIKName = null;
    if (this.interactionMode !== 'pose') {
      this.interactionMode = 'pose';
    }
    this._attachActiveGizmo();
  }

  setTranslucent(enabled) {
    this.translucent = Boolean(enabled);
    this.nodeMap.forEach((node) => {
      if (node.setTranslucent) node.setTranslucent(this.translucent);
    });
  }

  setStudioTheme(themeName) {
    this.studioTheme = themeName === 'dark' ? 'dark' : 'light';
    const t = STUDIO_THEMES[this.studioTheme];
    this.scene.background = new THREE.Color(t.bg);
    this.floorMat.color.setHex(t.floor);
    this.hemiLight.color.setHex(t.hemiSky);
    this.hemiLight.groundColor.setHex(t.hemiGround);
    this.scene.remove(this.gridHelper);
    this.gridHelper.geometry.dispose();
    this.gridHelper.material.dispose();
    this.gridHelper = new THREE.GridHelper(16, 16, t.gridMain, t.gridSub);
    this.gridHelper.position.y = 0.002;
    this.gridHelper.material.transparent = true;
    this.gridHelper.material.opacity = this.studioTheme === 'dark' ? 0.55 : 0.45;
    this.gridHelper.visible = this.showGrid;
    this.gridHelper.userData.isHelper = true;
    this.scene.add(this.gridHelper);
    this._rebalanceStudioLights();
  }

  setShowGrid(visible) {
    this.showGrid = Boolean(visible);
    this.gridHelper.visible = this.showGrid;
  }

  setShowBubbles(visible) {
    this.showBubbles = Boolean(visible);
    this.nodeMap.forEach((node) => {
      if (node.setBubbleVisible) node.setBubbleVisible(this.showBubbles);
    });
  }

  setShowIKHandles(visible) {
    this.showIKHandles = Boolean(visible);
    this.ikGroup.visible = this.showIKHandles;
  }

  setCameraLocked(locked) {
    this.cameraLocked = Boolean(locked);
    this.controls.enabled = !this.cameraLocked && !this.transformControls.dragging;
  }

  setFocalLength(mm) {
    const val = Math.max(16, Math.min(200, Number(mm) || 35));
    this.camera.setFocalLength(val);
    this.camera.updateProjectionMatrix();
    if (this.callbacks.onCameraChange) this.callbacks.onCameraChange(this.getCameraMeta());
  }

  setCameraRoll(deg) {
    this.cameraRollDeg = Math.max(-35, Math.min(35, Number(deg) || 0));
    if (this.callbacks.onCameraChange) this.callbacks.onCameraChange(this.getCameraMeta());
  }

  applyCameraPreset(presetName) {
    const preset = CAMERA_PRESETS[presetName] || CAMERA_PRESETS.front;
    this.activeCameraPreset = presetName;
    this.camera.position.set(preset.pos[0], preset.pos[1], preset.pos[2]);
    this.controls.target.set(preset.target[0], preset.target[1], preset.target[2]);
    this.controls.update();
    this.updateAllGazeTargets();
    if (this.callbacks.onCameraChange) this.callbacks.onCameraChange(this.getCameraMeta());
  }

  _expandBoxExcludingHelpers(box, node) {
    if (!node?.root) return;
    const excluded = new Set();
    if (node.bubbleStack?.sprite) excluded.add(node.bubbleStack.sprite);
    if (node.selectionRing) excluded.add(node.selectionRing);
    if (node.helperGroup) excluded.add(node.helperGroup);

    const meshBox = new THREE.Box3();
    node.root.updateMatrixWorld(true);
    node.root.traverse((obj) => {
      if (!obj.isMesh || !obj.visible) return;
      if (obj.userData?.isHelper) return;
      let p = obj;
      while (p) {
        if (excluded.has(p) || p.userData?.isHelper) return;
        p = p.parent;
      }
      meshBox.setFromObject(obj);
      if (!meshBox.isEmpty()) box.union(meshBox);
    });
  }

  focusOnElement(elId = null) {
    const targetId = elId || this.selectedId;
    const targetNode = targetId ? this.nodeMap.get(targetId) : null;
    const box = new THREE.Box3();

    if (targetNode) {
      this._expandBoxExcludingHelpers(box, targetNode);
      if (box.isEmpty()) {
        const p = targetNode.root.position;
        box.setFromCenterAndSize(p.clone().add(new THREE.Vector3(0, 0.4, 0)), new THREE.Vector3(0.6, 0.8, 0.6));
      }
    } else if (this.nodeMap.size > 0) {
      this.nodeMap.forEach((node) => this._expandBoxExcludingHelpers(box, node));
      if (box.isEmpty()) {
        this.controls.target.set(0, 0.92, 0);
        this.camera.position.set(0, 1.45, 4.4);
        this.controls.update();
        this.updateAllGazeTargets();
        this.callbacks.onCameraChange?.(this.getCameraMeta());
        return;
      }
    } else {
      this.controls.target.set(0, 0.92, 0);
      this.camera.position.set(0, 1.45, 4.4);
      this.controls.update();
      this.updateAllGazeTargets();
      this.callbacks.onCameraChange?.(this.getCameraMeta());
      return;
    }

    const sphere = box.getBoundingSphere(new THREE.Sphere());
    const center = sphere.center;
    const radius = Math.max(0.2, sphere.radius);
    const dir = new THREE.Vector3().subVectors(this.camera.position, this.controls.target);
    if (dir.lengthSq() < 1e-4) dir.set(0, 0.28, 1);
    dir.normalize();
    const dist = THREE.MathUtils.clamp(radius * 3.0, 0.75, 10.0);

    this.controls.target.copy(center);
    this.camera.position.copy(center).addScaledVector(dir, dist);
    this.camera.position.y = Math.max(0.15, this.camera.position.y);
    this.controls.update();
    this.updateAllGazeTargets();
    this.callbacks.onCameraChange?.(this.getCameraMeta());
  }

  restoreCamera3D(camMeta) {
    if (!camMeta || !camMeta.position) return;
    this.camera.position.set(camMeta.position.x, camMeta.position.y, camMeta.position.z);
    if (camMeta.target) {
      this.controls.target.set(camMeta.target.x, camMeta.target.y, camMeta.target.z);
    }
    if (camMeta.focalLengthMm > 0) {
      this.camera.setFocalLength(camMeta.focalLengthMm);
    } else if (camMeta.fov > 0) {
      this.camera.fov = camMeta.fov;
      this.camera.updateProjectionMatrix();
    }
    if (typeof camMeta.rollDeg === 'number') this.cameraRollDeg = camMeta.rollDeg;
    if (camMeta.preset) this.activeCameraPreset = camMeta.preset;
    this.controls.update();
    this.updateAllGazeTargets();
  }

  getCameraMeta() {
    return computeCameraCinematography(this.camera, this.controls, this.cameraRollDeg, this.activeCameraPreset);
  }

  faceElementRelativeToCamera(elId, facingKey) {
    const node = this.nodeMap.get(elId);
    if (!node) return;
    const toCam = new THREE.Vector3().subVectors(this.camera.position, node.root.position);
    toCam.y = 0;
    const camYaw = Math.atan2(toCam.x, toCam.z);
    const offsets = {
      front: 0,
      three_quarter_left: -Math.PI / 5,
      three_quarter_right: Math.PI / 5,
      left: -Math.PI / 2,
      right: Math.PI / 2,
      back: Math.PI,
    };
    node.root.rotation.y = camYaw + (offsets[facingKey] ?? 0);
    node.syncIKHandles?.();
    this.runInteractions({ allowPostureAdapt: false });
    if (this.callbacks.onSceneMutated) this.callbacks.onSceneMutated(elId);
  }

  resize() {
    if (this.disposed) return;
    const w = Math.max(200, this.mountEl.clientWidth || 800);
    const h = Math.max(150, this.mountEl.clientHeight || 600);
    this.camera.aspect = w / h;
    this.camera.updateProjectionMatrix();
    this.renderer.setSize(w, h, false);
  }

  _renderFrame() {
    this.controls.update();
    if (Math.abs(this.cameraRollDeg) >= 0.25) {
      const lookDir = new THREE.Vector3().subVectors(this.controls.target, this.camera.position).normalize();
      this.camera.up.set(0, 1, 0).applyAxisAngle(lookDir, THREE.MathUtils.degToRad(this.cameraRollDeg));
      this.camera.lookAt(this.controls.target);
    } else {
      this.camera.up.set(0, 1, 0);
    }
    this.renderer.render(this.scene, this.camera);
  }

  _animate() {
    if (this.disposed) return;
    this.rafId = requestAnimationFrame(() => this._animate());
    this._renderFrame();
  }

  captureDataURL(width = 1024, height = 768, opts = {}) {
    const prevTransformVis = this.transformHelper.visible;
    const prevIKVis = this.ikGroup.visible;
    const prevGridVis = this.gridHelper.visible;
    const prevGazeVis = this.gazeLine ? this.gazeLine.visible : false;
    const prevIntVis = this.interactionHelperGroup.visible;
    const prevSize = new THREE.Vector2();
    this.renderer.getSize(prevSize);
    const prevAspect = this.camera.aspect;

    this.transformHelper.visible = false;
    this.ikGroup.visible = false;
    this.interactionHelperGroup.visible = false;
    if (this.gazeLine) this.gazeLine.visible = false;
    if (opts.hideGrid !== false) this.gridHelper.visible = false;

    const hiddenHelpers = [];
    this.nodeMap.forEach((node) => {
      if (node.selectionRing && node.selectionRing.visible) {
        node.selectionRing.visible = false;
        hiddenHelpers.push(node.selectionRing);
      }
      if (node.helperGroup && node.helperGroup.visible) {
        node.helperGroup.visible = false;
        hiddenHelpers.push(node.helperGroup);
      }
      if (opts.hideNotes && node.elementType === 'note' && node.root.visible) {
        node.root.visible = false;
        hiddenHelpers.push(node.root);
      }
    });

    this.camera.aspect = width / height;
    this.camera.updateProjectionMatrix();
    this.renderer.setSize(width, height, false);
    this._renderFrame();
    const dataUrl = this.renderer.domElement.toDataURL('image/png');

    // Restore
    this.camera.aspect = prevAspect;
    this.camera.updateProjectionMatrix();
    this.renderer.setSize(prevSize.x, prevSize.y, false);
    this.transformHelper.visible = prevTransformVis;
    this.ikGroup.visible = prevIKVis;
    this.interactionHelperGroup.visible = prevIntVis;
    this.gridHelper.visible = prevGridVis;
    if (this.gazeLine) this.gazeLine.visible = prevGazeVis;
    hiddenHelpers.forEach((obj) => {
      obj.visible = true;
    });
    this._renderFrame();
    return dataUrl;
  }

  dispose() {
    this.disposed = true;
    if (this.rafId) cancelAnimationFrame(this.rafId);
    this._resizeObserver?.disconnect();
    this.renderer.domElement.removeEventListener('pointerdown', this._onPointerDown);
    this.renderer.domElement.removeEventListener('pointerup', this._onPointerUp);
    this.nodeMap.forEach((node) => node.dispose?.());
    this.nodeMap.clear();
    this.renderer.dispose();
  }
}
