import * as THREE from 'three';
import { RoundedBoxGeometry } from 'three/addons/geometries/RoundedBoxGeometry.js';

const DEFAULT_PROP_COLORS = {
  furniture: '#9ea8b8',
  vehicle: '#8899aa',
  architecture: '#b5afa6',
  nature: '#7da081',
  object: '#a398b5',
  marker: '#f43f5e',
};

function createSelectionRing(radius) {
  const geo = new THREE.RingGeometry(radius * 0.88, radius, 40);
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

function makePropMat(colorHex, translucent = false) {
  return new THREE.MeshStandardMaterial({
    color: new THREE.Color(colorHex),
    roughness: 0.68,
    metalness: 0.03,
    transparent: Boolean(translucent),
    opacity: translucent ? 0.78 : 1.0,
    depthWrite: !translucent,
  });
}

function addPart(group, geo, mat, x, y, z, elementId, meshes) {
  const m = new THREE.Mesh(geo, mat);
  m.position.set(x, y, z);
  m.castShadow = true;
  m.receiveShadow = true;
  m.userData = { elementId, isPropPart: true };
  group.add(m);
  meshes.push(m);
  return m;
}

function buildPropGeometry(group, category, specificType, mat, accentMat, elementId, meshes) {
  const kw = `${specificType || ''} ${category || ''}`.toLowerCase();

  if (kw.includes('block') || kw.includes('cube') || kw.includes('box') || kw.includes('plinth')) {
    const blockMat = makePropMat('#dfd9d2', false);
    addPart(group, new RoundedBoxGeometry(0.75, 0.50, 0.68, 2, 0.015), blockMat, 0, 0.25, 0, elementId, meshes);
    return 0.52;
  }

  if (kw.includes('sofa') || kw.includes('couch') || kw.includes('loveseat')) {
    addPart(group, new RoundedBoxGeometry(1.9, 0.36, 0.82, 3, 0.04), mat, 0, 0.24, 0, elementId, meshes);
    addPart(group, new RoundedBoxGeometry(1.9, 0.46, 0.18, 3, 0.04), mat, 0, 0.60, -0.32, elementId, meshes);
    addPart(group, new RoundedBoxGeometry(0.18, 0.42, 0.82, 3, 0.04), mat, -0.86, 0.42, 0, elementId, meshes);
    addPart(group, new RoundedBoxGeometry(0.18, 0.42, 0.82, 3, 0.04), mat, 0.86, 0.42, 0, elementId, meshes);
    return 1.1;
  }

  if (kw.includes('chair') || kw.includes('throne') || kw.includes('seat') || kw.includes('armchair')) {
    addPart(group, new RoundedBoxGeometry(0.52, 0.07, 0.50, 2, 0.015), mat, 0, 0.46, 0, elementId, meshes);
    addPart(group, new RoundedBoxGeometry(0.52, 0.52, 0.06, 2, 0.015), mat, 0, 0.74, -0.22, elementId, meshes);
    [[-0.21, -0.20], [0.21, -0.20], [-0.21, 0.20], [0.21, 0.20]].forEach(([lx, lz]) => {
      addPart(group, new THREE.BoxGeometry(0.05, 0.46, 0.05), mat, lx, 0.23, lz, elementId, meshes);
    });
    return 0.42;
  }

  if (kw.includes('table') || kw.includes('desk') || kw.includes('counter')) {
    addPart(group, new RoundedBoxGeometry(1.4, 0.07, 0.78, 2, 0.015), mat, 0, 0.75, 0, elementId, meshes);
    [[-0.62, -0.32], [0.62, -0.32], [-0.62, 0.32], [0.62, 0.32]].forEach(([lx, lz]) => {
      addPart(group, new THREE.BoxGeometry(0.07, 0.74, 0.07), mat, lx, 0.37, lz, elementId, meshes);
    });
    return 0.85;
  }

  if (kw.includes('bed')) {
    addPart(group, new RoundedBoxGeometry(1.45, 0.28, 2.05, 2, 0.03), mat, 0, 0.22, 0, elementId, meshes);
    addPart(group, new RoundedBoxGeometry(1.38, 0.18, 1.98, 2, 0.04), accentMat, 0, 0.44, 0, elementId, meshes);
    addPart(group, new RoundedBoxGeometry(1.45, 0.90, 0.10, 2, 0.02), mat, 0, 0.45, -0.98, elementId, meshes);
    addPart(group, new RoundedBoxGeometry(0.55, 0.10, 0.32, 3, 0.03), accentMat, -0.32, 0.56, -0.72, elementId, meshes);
    addPart(group, new RoundedBoxGeometry(0.55, 0.10, 0.32, 3, 0.03), accentMat, 0.32, 0.56, -0.72, elementId, meshes);
    return 1.25;
  }

  if (kw.includes('bench') || kw.includes('stool')) {
    addPart(group, new RoundedBoxGeometry(1.2, 0.08, 0.42, 2, 0.015), mat, 0, 0.45, 0, elementId, meshes);
    addPart(group, new THREE.BoxGeometry(0.08, 0.44, 0.36), mat, -0.48, 0.22, 0, elementId, meshes);
    addPart(group, new THREE.BoxGeometry(0.08, 0.44, 0.36), mat, 0.48, 0.22, 0, elementId, meshes);
    return 0.72;
  }

  if (category === 'vehicle' || kw.includes('car') || kw.includes('truck') || kw.includes('wagon') || kw.includes('stagecoach') || kw.includes('carriage')) {
    addPart(group, new RoundedBoxGeometry(1.75, 0.58, 3.8, 3, 0.08), mat, 0, 0.58, 0, elementId, meshes);
    addPart(group, new RoundedBoxGeometry(1.52, 0.54, 1.9, 3, 0.1), accentMat, 0, 1.08, -0.15, elementId, meshes);
    const wheelGeo = new THREE.CylinderGeometry(0.32, 0.32, 0.22, 18);
    wheelGeo.rotateZ(Math.PI / 2);
    const wheelMat = new THREE.MeshStandardMaterial({ color: 0x2c2f36, roughness: 0.8 });
    [[-0.86, 1.15], [0.86, 1.15], [-0.86, -1.15], [0.86, -1.15]].forEach(([wx, wz]) => {
      const w = new THREE.Mesh(wheelGeo, wheelMat);
      w.position.set(wx, 0.32, wz);
      w.castShadow = true;
      w.receiveShadow = true;
      w.userData = { elementId, isPropPart: true };
      group.add(w);
      meshes.push(w);
    });
    return 2.05;
  }

  if (kw.includes('door') || kw.includes('arch') || kw.includes('gate') || kw.includes('portico')) {
    addPart(group, new THREE.BoxGeometry(0.18, 2.2, 0.28), mat, -0.62, 1.1, 0, elementId, meshes);
    addPart(group, new THREE.BoxGeometry(0.18, 2.2, 0.28), mat, 0.62, 1.1, 0, elementId, meshes);
    addPart(group, new THREE.BoxGeometry(1.42, 0.22, 0.30), mat, 0, 2.15, 0, elementId, meshes);
    return 0.9;
  }

  if (kw.includes('window')) {
    addPart(group, new THREE.BoxGeometry(1.5, 0.14, 0.18), mat, 0, 0.9, 0, elementId, meshes);
    addPart(group, new THREE.BoxGeometry(1.5, 0.14, 0.18), mat, 0, 2.05, 0, elementId, meshes);
    addPart(group, new THREE.BoxGeometry(0.14, 1.25, 0.18), mat, -0.68, 1.47, 0, elementId, meshes);
    addPart(group, new THREE.BoxGeometry(0.14, 1.25, 0.18), mat, 0.68, 1.47, 0, elementId, meshes);
    addPart(group, new THREE.BoxGeometry(1.22, 1.0, 0.03), accentMat, 0, 1.47, 0, elementId, meshes);
    return 0.9;
  }

  if (kw.includes('stair') || kw.includes('ladder')) {
    for (let i = 0; i < 6; i++) {
      const h = (i + 1) * 0.22;
      addPart(group, new THREE.BoxGeometry(1.1, h, 0.32), mat, 0, h / 2, -i * 0.32 + 0.8, elementId, meshes);
    }
    return 1.2;
  }

  if (kw.includes('pillar') || kw.includes('column')) {
    addPart(group, new THREE.BoxGeometry(0.62, 0.18, 0.62), mat, 0, 0.09, 0, elementId, meshes);
    addPart(group, new THREE.CylinderGeometry(0.22, 0.24, 2.6, 20), mat, 0, 1.48, 0, elementId, meshes);
    addPart(group, new THREE.BoxGeometry(0.62, 0.18, 0.62), mat, 0, 2.87, 0, elementId, meshes);
    return 0.55;
  }

  if (kw.includes('tree')) {
    const trunkMat = new THREE.MeshStandardMaterial({ color: 0x7c6350, roughness: 0.85 });
    addPart(group, new THREE.CylinderGeometry(0.14, 0.20, 1.3, 12), trunkMat, 0, 0.65, 0, elementId, meshes);
    addPart(group, new THREE.SphereGeometry(0.75, 20, 16), mat, 0, 1.85, 0, elementId, meshes);
    addPart(group, new THREE.SphereGeometry(0.55, 16, 12), mat, -0.45, 1.65, 0.18, elementId, meshes);
    addPart(group, new THREE.SphereGeometry(0.52, 16, 12), mat, 0.42, 1.72, -0.15, elementId, meshes);
    return 0.95;
  }

  if (kw.includes('rock') || kw.includes('boulder')) {
    const m = addPart(group, new THREE.DodecahedronGeometry(0.52, 0), mat, 0, 0.36, 0, elementId, meshes);
    m.scale.set(1.2, 0.82, 1.0);
    return 0.72;
  }

  if (kw.includes('lamp') || kw.includes('street')) {
    addPart(group, new THREE.CylinderGeometry(0.05, 0.09, 2.8, 12), mat, 0, 1.4, 0, elementId, meshes);
    const bulbMat = new THREE.MeshStandardMaterial({
      color: 0xfef08a,
      emissive: 0xfacc15,
      emissiveIntensity: 0.9,
      roughness: 0.3,
    });
    addPart(group, new THREE.SphereGeometry(0.18, 16, 12), bulbMat, 0, 2.9, 0, elementId, meshes);
    return 0.45;
  }

  if (kw.includes('portal')) {
    const m = addPart(group, new THREE.TorusGeometry(0.88, 0.10, 14, 32), accentMat, 0, 1.05, 0, elementId, meshes);
    return 1.0;
  }

  if (category === 'architecture') {
    addPart(group, new RoundedBoxGeometry(1.8, 2.2, 0.28, 2, 0.03), mat, 0, 1.1, 0, elementId, meshes);
    return 1.0;
  }

  if (category === 'nature') {
    const m = addPart(group, new THREE.SphereGeometry(0.62, 18, 14), mat, 0, 0.45, 0, elementId, meshes);
    m.scale.set(1.25, 0.75, 1.0);
    return 0.85;
  }

  // Generic rounded object / pedestal
  addPart(group, new RoundedBoxGeometry(0.68, 0.68, 0.68, 3, 0.05), mat, 0, 0.34, 0, elementId, meshes);
  return 0.56;
}

function makeTextSprite(text, bgColor = 'rgba(16, 185, 129, 0.92)', textColor = '#ecfdf5', maxChars = 46) {
  const clean = String(text || '').trim();
  const display = clean.length > maxChars ? clean.slice(0, maxChars - 1) + '…' : clean;
  const canvas = document.createElement('canvas');
  const ctx = canvas.getContext('2d');
  ctx.font = 'bold 26px system-ui, -apple-system, sans-serif';
  const lines = display.split('\n').slice(0, 3);
  const maxWidth = Math.max(180, ...lines.map((l) => ctx.measureText(l).width + 44));
  canvas.width = Math.min(720, Math.ceil(maxWidth));
  canvas.height = Math.max(64, lines.length * 36 + 26);

  ctx.fillStyle = bgColor;
  const r = 14;
  ctx.beginPath();
  ctx.moveTo(r, 0);
  ctx.arcTo(canvas.width, 0, canvas.width, canvas.height, r);
  ctx.arcTo(canvas.width, canvas.height, 0, canvas.height, r);
  ctx.arcTo(0, canvas.height, 0, 0, r);
  ctx.arcTo(0, 0, canvas.width, 0, r);
  ctx.closePath();
  ctx.fill();

  ctx.font = 'bold 26px system-ui, -apple-system, sans-serif';
  ctx.fillStyle = textColor;
  ctx.textBaseline = 'middle';
  ctx.textAlign = 'center';
  lines.forEach((line, idx) => {
    const y = (canvas.height / (lines.length + 1)) * (idx + 1);
    ctx.fillText(line, canvas.width / 2, y);
  });

  const tex = new THREE.CanvasTexture(canvas);
  tex.colorSpace = THREE.SRGBColorSpace;
  const mat = new THREE.SpriteMaterial({ map: tex, transparent: true, depthTest: false });
  const sprite = new THREE.Sprite(mat);
  const aspect = canvas.width / canvas.height;
  sprite.scale.set(0.32 * aspect, 0.32, 1);
  sprite.renderOrder = 25;
  sprite.userData.isHelper = true;
  return { sprite, texture: tex, material: mat };
}

export function createPropNode(el, options = {}) {
  const isMarker = el.markerRole === 'character_feature' || el.subtype === 'marker';
  const root = new THREE.Group();
  root.name = `prop_${el.id}`;
  root.userData = { elementId: el.id, elementType: 'prop', isMarker };

  const meshes = [];
  const baseColor = el.color || DEFAULT_PROP_COLORS[el.subtype] || DEFAULT_PROP_COLORS.object;
  const mat = makePropMat(baseColor, false);
  const accentColor = new THREE.Color(baseColor).offsetHSL(0, 0, 0.14);
  const accentMat = makePropMat('#' + accentColor.getHexString(), false);

  let ringRadius = 0.55;
  if (isMarker) {
    const pinMat = new THREE.MeshStandardMaterial({
      color: 0xf43f5e,
      emissive: 0xf43f5e,
      emissiveIntensity: 0.45,
      roughness: 0.35,
    });
    const sphere = new THREE.Mesh(new THREE.SphereGeometry(0.068, 18, 14), pinMat);
    sphere.userData = { elementId: el.id, isPropPart: true, isMarker: true };
    root.add(sphere);
    meshes.push(sphere);

    const halo = new THREE.Mesh(new THREE.TorusGeometry(0.098, 0.012, 10, 28), pinMat);
    halo.userData = { elementId: el.id, isPropPart: true, isMarker: true, isHelper: true };
    root.add(halo);
    meshes.push(halo);
    ringRadius = 0.16;
  } else {
    ringRadius = buildPropGeometry(root, el.subtype, el.specificType || el.label, mat, accentMat, el.id, meshes);
  }

  const selectionRing = createSelectionRing(ringRadius);
  root.add(selectionRing);

  return {
    elementId: el.id,
    elementType: 'prop',
    isMarker,
    root,
    meshes,
    mat,
    accentMat,
    selectionRing,
    colorHex: baseColor,
    setColor(hex) {
      this.colorHex = hex;
      mat.color.set(hex);
      accentMat.color.copy(new THREE.Color(hex).offsetHSL(0, 0, 0.14));
    },
    setSelected(selected) {
      selectionRing.visible = Boolean(selected);
      mat.emissive.setHex(selected ? 0x1b2b34 : 0x000000);
      mat.emissiveIntensity = selected ? 0.2 : 0;
    },
    getCenterWorldPosition(target = new THREE.Vector3()) {
      root.updateMatrixWorld(true);
      const box = new THREE.Box3().setFromObject(root);
      if (!box.isEmpty()) return box.getCenter(target);
      return root.getWorldPosition(target);
    },
    getAttachJoint() {
      return root;
    },
    getPresetLocalOffset(partKey, spotKey = 'top') {
      const localBox = new THREE.Box3();
      meshes.forEach((m) => {
        if (m.userData?.isHelper) return;
        m.geometry?.computeBoundingBox();
        if (m.geometry?.boundingBox) {
          const b = m.geometry.boundingBox.clone();
          b.translate(m.position);
          localBox.union(b);
        }
      });
      if (localBox.isEmpty()) return { x: 0, y: 0.4, z: 0 };
      if (spotKey === 'center') {
        const c = new THREE.Vector3();
        localBox.getCenter(c);
        return { x: c.x, y: c.y, z: c.z };
      }
      return { x: 0, y: localBox.max.y, z: 0 };
    },
    dispose() {
      meshes.forEach((m) => m.geometry?.dispose());
      mat.dispose();
      accentMat.dispose();
      selectionRing.geometry.dispose();
      selectionRing.material.dispose();
    },
  };
}

export function createLightNode(el) {
  const root = new THREE.Group();
  root.name = `light_${el.id}`;
  root.userData = { elementId: el.id, elementType: 'light' };

  const colorHex = el.color || '#fde68a';
  const dirLight = new THREE.DirectionalLight(new THREE.Color(colorHex), 1.65);
  dirLight.castShadow = true;
  dirLight.shadow.mapSize.set(1024, 1024);
  dirLight.shadow.camera.near = 0.2;
  dirLight.shadow.camera.far = 20;
  const d = 5;
  dirLight.shadow.camera.left = -d;
  dirLight.shadow.camera.right = d;
  dirLight.shadow.camera.top = d;
  dirLight.shadow.camera.bottom = -d;
  dirLight.shadow.bias = -0.0005;
  dirLight.position.set(0, 0, 0);

  const lightTarget = new THREE.Object3D();
  lightTarget.position.set(0, -1, 1);
  root.add(lightTarget);
  dirLight.target = lightTarget;
  root.add(dirLight);

  // Visible helper gizmo (hidden during clean PNG export)
  const helperGroup = new THREE.Group();
  helperGroup.userData.isHelper = true;

  const bulbGeo = new THREE.SphereGeometry(0.14, 16, 12);
  const bulbMat = new THREE.MeshBasicMaterial({ color: new THREE.Color(colorHex) });
  const bulb = new THREE.Mesh(bulbGeo, bulbMat);
  bulb.userData = { elementId: el.id, isLightHandle: true, isHelper: true };
  helperGroup.add(bulb);

  const coneGeo = new THREE.ConeGeometry(0.12, 0.36, 14, 1, true);
  coneGeo.rotateX(-Math.PI / 2);
  const coneMat = new THREE.MeshBasicMaterial({
    color: new THREE.Color(colorHex),
    transparent: true,
    opacity: 0.45,
    side: THREE.DoubleSide,
  });
  const cone = new THREE.Mesh(coneGeo, coneMat);
  cone.position.set(0, -0.22, 0.22);
  cone.lookAt(lightTarget.position);
  cone.userData = { elementId: el.id, isLightHandle: true, isHelper: true };
  helperGroup.add(cone);

  const arrow = new THREE.ArrowHelper(
    new THREE.Vector3(0, -1, 1).normalize(),
    new THREE.Vector3(0, 0, 0),
    0.85,
    new THREE.Color(colorHex).getHex(),
    0.18,
    0.11
  );
  arrow.userData.isHelper = true;
  helperGroup.add(arrow);

  root.add(helperGroup);

  const selectionRing = createSelectionRing(0.28);
  selectionRing.position.y = 0;
  root.add(selectionRing);

  return {
    elementId: el.id,
    elementType: 'light',
    root,
    dirLight,
    lightTarget,
    helperGroup,
    selectionRing,
    colorHex,
    setColor(hex) {
      this.colorHex = hex;
      dirLight.color.set(hex);
      bulbMat.color.set(hex);
      coneMat.color.set(hex);
      arrow.setColor(new THREE.Color(hex));
    },
    setSelected(selected) {
      selectionRing.visible = Boolean(selected);
    },
    setHelperVisible(visible) {
      helperGroup.visible = Boolean(visible);
    },
    getCenterWorldPosition(target = new THREE.Vector3()) {
      return root.getWorldPosition(target);
    },
    dispose() {
      dirLight.dispose?.();
      bulbGeo.dispose();
      bulbMat.dispose();
      coneGeo.dispose();
      coneMat.dispose();
      selectionRing.geometry.dispose();
      selectionRing.material.dispose();
    },
  };
}

export function createNoteNode(el) {
  const root = new THREE.Group();
  root.name = `note_${el.id}`;
  root.userData = { elementId: el.id, elementType: 'note', isHelper: true };

  let spriteBundle = makeTextSprite(el.text || 'Directive Note');
  spriteBundle.sprite.userData = { elementId: el.id, isNoteHandle: true, isHelper: true };
  root.add(spriteBundle.sprite);

  const selectionRing = createSelectionRing(0.24);
  root.add(selectionRing);

  return {
    elementId: el.id,
    elementType: 'note',
    root,
    selectionRing,
    getSprite() {
      return spriteBundle.sprite;
    },
    setText(text) {
      root.remove(spriteBundle.sprite);
      spriteBundle.texture.dispose();
      spriteBundle.material.dispose();
      spriteBundle = makeTextSprite(text || 'Directive Note');
      spriteBundle.sprite.userData = { elementId: el.id, isNoteHandle: true, isHelper: true };
      root.add(spriteBundle.sprite);
    },
    setSelected(selected) {
      selectionRing.visible = Boolean(selected);
    },
    getCenterWorldPosition(target = new THREE.Vector3()) {
      return root.getWorldPosition(target);
    },
    dispose() {
      spriteBundle.texture.dispose();
      spriteBundle.material.dispose();
      selectionRing.geometry.dispose();
      selectionRing.material.dispose();
    },
  };
}
