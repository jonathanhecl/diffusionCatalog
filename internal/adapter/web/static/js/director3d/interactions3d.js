import * as THREE from 'three';
import { solveTwoBoneIK } from './poses3d.js';

export const SOURCE_PARTS_BIPED = [
  { value: 'r_hand', label: 'Right Hand (IK)' },
  { value: 'l_hand', label: 'Left Hand (IK)' },
  { value: 'r_foot', label: 'Right Foot (IK)' },
  { value: 'l_foot', label: 'Left Foot (IK)' },
  { value: 'hips', label: 'Hips / Seat (Mount)' },
  { value: 'torso', label: 'Torso (Mount)' },
];

export const SOURCE_PARTS_QUAD = [
  { value: 'body', label: 'Body / Torso (Mount)' },
  { value: 'hips', label: 'Back / Saddle (Mount)' },
];

export const TARGET_PARTS_BY_KIND = {
  biped: [
    { value: 'head', label: 'Head' },
    { value: 'torso', label: 'Torso' },
    { value: 'hips', label: 'Hips' },
    { value: 'l_hand', label: 'Left Hand' },
    { value: 'r_hand', label: 'Right Hand' },
    { value: 'l_knee', label: 'Left Knee' },
    { value: 'r_knee', label: 'Right Knee' },
    { value: 'l_foot', label: 'Left Foot' },
    { value: 'r_foot', label: 'Right Foot' },
    { value: 'neck', label: 'Neck' },
  ],
  quadruped: [
    { value: 'back', label: 'Back / Saddle' },
    { value: 'head', label: 'Head' },
    { value: 'neck', label: 'Neck' },
    { value: 'body', label: 'Body / Center' },
    { value: 'tail', label: 'Tail' },
  ],
  prop: [
    { value: 'surface', label: 'Surface' },
  ],
};

export const SPOTS_BY_PART = {
  head: [
    { value: 'top', label: 'Top' },
    { value: 'nose', label: 'Nose' },
    { value: 'chin', label: 'Chin' },
    { value: 'l_cheek', label: 'Left Cheek' },
    { value: 'r_cheek', label: 'Right Cheek' },
    { value: 'back', label: 'Back of Head' },
    { value: 'center', label: 'Center' },
    { value: 'exact', label: 'Exact Current Spot' },
  ],
  torso: [
    { value: 'front', label: 'Front / Chest' },
    { value: 'back', label: 'Back' },
    { value: 'l_shoulder', label: 'Left Shoulder' },
    { value: 'r_shoulder', label: 'Right Shoulder' },
    { value: 'center', label: 'Center' },
    { value: 'exact', label: 'Exact Current Spot' },
  ],
  back: [
    { value: 'saddle', label: 'Saddle / Top' },
    { value: 'neck', label: 'Front / Withers' },
    { value: 'center', label: 'Center' },
    { value: 'exact', label: 'Exact Current Spot' },
  ],
  body: [
    { value: 'saddle', label: 'Saddle / Top' },
    { value: 'neck', label: 'Front / Withers' },
    { value: 'center', label: 'Center' },
    { value: 'exact', label: 'Exact Current Spot' },
  ],
  hips: [
    { value: 'center', label: 'Center' },
    { value: 'front', label: 'Front' },
    { value: 'back', label: 'Back' },
    { value: 'exact', label: 'Exact Current Spot' },
  ],
  surface: [
    { value: 'top', label: 'Top Surface' },
    { value: 'center', label: 'Center' },
    { value: 'exact', label: 'Exact Current Spot' },
  ],
  default: [
    { value: 'center', label: 'Center' },
    { value: 'exact', label: 'Exact Current Spot' },
  ],
};

const MOUNT_PARTS = new Set(['hips', 'torso', 'body', 'back']);
const LIMB_PARTS = new Set(['l_hand', 'r_hand', 'l_foot', 'r_foot']);

export function classifyAttachmentKind(sourcePart) {
  if (MOUNT_PARTS.has(sourcePart)) return 'mount';
  if (LIMB_PARTS.has(sourcePart)) return 'limb';
  return 'mount';
}

export function getTargetKindForElement(el) {
  if (!el) return 'prop';
  if (el.type === 'character') {
    return el.skeletonType === 'quadruped' ? 'quadruped' : 'biped';
  }
  return 'prop';
}

export function getPartDisplayLabel(partKey) {
  const labels = {
    head: 'head',
    neck: 'neck',
    torso: 'torso',
    hips: 'hips',
    body: 'body',
    back: 'back',
    tail: 'tail',
    l_hand: 'left hand',
    r_hand: 'right hand',
    l_foot: 'left foot',
    r_foot: 'right foot',
    l_knee: 'left knee',
    r_knee: 'right knee',
    surface: 'surface',
  };
  return labels[partKey] || partKey || 'body';
}

export function getSpotDisplayLabel(spotKey) {
  const labels = {
    top: 'top',
    nose: 'nose',
    chin: 'chin',
    l_cheek: 'left cheek',
    r_cheek: 'right cheek',
    back: 'back',
    front: 'front',
    l_shoulder: 'left shoulder',
    r_shoulder: 'right shoulder',
    saddle: 'saddle',
    neck: 'withers',
    center: '',
    exact: 'pinned spot',
  };
  return labels[spotKey] !== undefined ? labels[spotKey] : (spotKey || '');
}

export function getConnectedComponent(startId, interactions) {
  const visited = new Set();
  if (!startId) return visited;
  visited.add(startId);
  if (!Array.isArray(interactions) || !interactions.length) return visited;

  const queue = [startId];
  while (queue.length > 0) {
    const cur = queue.shift();
    for (const att of interactions) {
      if (!att) continue;
      if (att.sourceId === cur && !visited.has(att.targetId)) {
        visited.add(att.targetId);
        queue.push(att.targetId);
      } else if (att.targetId === cur && !visited.has(att.sourceId)) {
        visited.add(att.sourceId);
        queue.push(att.sourceId);
      }
    }
  }
  return visited;
}

export function isMountedSource(elId, interactions) {
  if (!elId || !Array.isArray(interactions)) return false;
  return interactions.some(
    (att) => att && att.sourceId === elId && (att.kind || classifyAttachmentKind(att.sourcePart)) === 'mount'
  );
}

export function getSourceAnchorWorldPos(sourceNode, sourcePart, out = new THREE.Vector3()) {
  if (!sourceNode) return null;
  sourceNode.root.updateMatrixWorld(true);
  if (sourceNode.getAttachJoint) {
    const joint = sourceNode.getAttachJoint(sourcePart);
    if (joint) return joint.getWorldPosition(out);
  }
  if (sourceNode.anchors?.[sourcePart]) {
    return sourceNode.anchors[sourcePart].getWorldPosition(out);
  }
  if (sourceNode.joints?.[sourcePart]) {
    return sourceNode.joints[sourcePart].getWorldPosition(out);
  }
  return sourceNode.root.getWorldPosition(out);
}

export function computeTargetWorldPos(att, nodeMap, out = new THREE.Vector3()) {
  const targetNode = nodeMap.get(att.targetId);
  if (!targetNode) return null;
  targetNode.root.updateMatrixWorld(true);

  const joint = targetNode.getAttachJoint
    ? targetNode.getAttachJoint(att.targetPart)
    : targetNode.root;
  if (!joint) return null;

  const off = att.localOffset || (targetNode.getPresetLocalOffset
    ? targetNode.getPresetLocalOffset(att.targetPart, att.targetSpot)
    : { x: 0, y: 0, z: 0 });

  out.set(Number(off.x) || 0, Number(off.y) || 0, Number(off.z) || 0);
  return out.applyMatrix4(joint.matrixWorld);
}

export function captureExactLocalOffset(sourceNode, sourcePart, targetNode, targetPart) {
  if (!sourceNode || !targetNode) return { x: 0, y: 0, z: 0 };
  const worldPos = getSourceAnchorWorldPos(sourceNode, sourcePart, new THREE.Vector3());
  if (!worldPos) return { x: 0, y: 0, z: 0 };

  targetNode.root.updateMatrixWorld(true);
  const targetJoint = targetNode.getAttachJoint
    ? targetNode.getAttachJoint(targetPart)
    : targetNode.root;
  if (!targetJoint) return { x: 0, y: 0, z: 0 };

  const localPos = targetJoint.worldToLocal(worldPos.clone());
  return {
    x: Number(localPos.x.toFixed(4)),
    y: Number(localPos.y.toFixed(4)),
    z: Number(localPos.z.toFixed(4)),
  };
}

export function solveInteractions(interactions, nodeMap, elementRefs) {
  if (!Array.isArray(interactions) || interactions.length === 0) return;

  const tmpTarget = new THREE.Vector3();
  const tmpSource = new THREE.Vector3();
  const tmpDelta = new THREE.Vector3();

  const mounts = interactions.filter(
    (a) => a && (a.kind || classifyAttachmentKind(a.sourcePart)) === 'mount'
  );
  const limbs = interactions.filter(
    (a) => a && (a.kind || classifyAttachmentKind(a.sourcePart)) === 'limb'
  );

  // Pass 1: Mounts (2 passes handle mount chains like seat block -> horse -> rider)
  for (let pass = 0; pass < 2; pass++) {
    for (const att of mounts) {
      const sourceNode = nodeMap.get(att.sourceId);
      const targetNode = nodeMap.get(att.targetId);
      if (!sourceNode || !targetNode || sourceNode === targetNode) continue;

      const tPos = computeTargetWorldPos(att, nodeMap, tmpTarget);
      const sPos = getSourceAnchorWorldPos(sourceNode, att.sourcePart, tmpSource);
      if (!tPos || !sPos) continue;

      tmpDelta.subVectors(tPos, sPos);
      sourceNode.root.position.add(tmpDelta);
      sourceNode.root.updateMatrixWorld(true);
      sourceNode.syncIKHandles?.();
      sourceNode.repositionBubble?.();
      att.status = 'ok';
      att.reachErrorM = 0;
    }
  }

  // Pass 2: Iterative 2-bone IK relaxation for limb attachments (handles mutual A<->B and chains)
  const MAX_ITERS = 4;
  for (let iter = 0; iter < MAX_ITERS; iter++) {
    for (const att of limbs) {
      const sourceNode = nodeMap.get(att.sourceId);
      const targetNode = nodeMap.get(att.targetId);
      if (!sourceNode || !targetNode || sourceNode === targetNode) continue;
      if (!sourceNode.ikChains?.[att.sourcePart]) {
        att.status = 'stretched';
        att.reachErrorM = 99;
        continue;
      }

      const tPos = computeTargetWorldPos(att, nodeMap, tmpTarget);
      if (!tPos) continue;

      solveTwoBoneIK(sourceNode, att.sourcePart, tPos);
      sourceNode.repositionBubble?.();

      if (iter === MAX_ITERS - 1) {
        const effPos = getSourceAnchorWorldPos(sourceNode, att.sourcePart, tmpSource);
        const err = effPos ? effPos.distanceTo(tPos) : 99;
        att.reachErrorM = Number(err.toFixed(2));
        att.status = err <= 0.10 ? 'ok' : 'stretched';
      }
    }
  }
}

export function formatInteractionDescription(att, elements) {
  if (!att) return '';
  const src = elements?.find((e) => e.id === att.sourceId);
  const dst = elements?.find((e) => e.id === att.targetId);
  const srcName = src ? (src.name || src.specificType || src.label || src.subtype || 'Source') : 'Source';
  const dstName = dst ? (dst.name || dst.specificType || dst.label || dst.subtype || 'Target') : 'Target';

  const kind = att.kind || classifyAttachmentKind(att.sourcePart);
  const srcPart = getPartDisplayLabel(att.sourcePart);
  const dstPart = getPartDisplayLabel(att.targetPart);
  const spotLabel = getSpotDisplayLabel(att.targetSpot);
  const spotSuffix = spotLabel ? ` (${spotLabel})` : '';
  const customAction = (att.actionLabel || '').trim();

  if (kind === 'mount') {
    const verb = customAction || (dst?.skeletonType === 'quadruped' ? 'riding/seated on' : 'seated/mounted on');
    return `[${srcName}] ${verb} [${dstName}]'s ${dstPart}${spotSuffix}`;
  }
  const verb = customAction || 'touching/attached to';
  return `[${srcName}]'s ${srcPart} ${verb} [${dstName}]'s ${dstPart}${spotSuffix}`;
}
