import * as THREE from 'three';
import { solveTwoBoneIK, resolvePose3DByName, posePresetToPose3D } from './poses3d.js';

export const BIPED_ADAPT_LADDER = [
  { name: null, torsoLean: 0, label: 'Base' },
  { name: null, torsoLean: 0.42, label: 'Leaning Forward' },
  { name: 'Crouching Action', torsoLean: 0.15, label: 'Crouching Action' },
  { name: 'Kneeling (One Knee)', torsoLean: 0.25, label: 'Kneeling (One Knee)' },
  { name: 'Kneeling (Both Knees)', torsoLean: 0.55, label: 'Kneeling (Both Knees)' },
  { name: 'Crawling / All Fours', torsoLean: 0.10, label: 'Crawling / All Fours' },
  { name: 'Lying Down', torsoLean: 0, label: 'Lying Down' },
];

export const QUADRUPED_ADAPT_LADDER = [
  { name: null, label: 'Base' },
  { name: 'Quadruped: Sitting', label: 'Quadruped: Sitting' },
  { name: 'Quadruped: Stalking / Pouncing', label: 'Quadruped: Stalking / Pouncing' },
  { name: 'Quadruped: Lying Down / Resting', label: 'Quadruped: Lying Down / Resting' },
];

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

function ensureBasePoseSnapshot(rig, el) {
  if (!el) return;
  if (!el.basePose3d) {
    const cur = rig?.getPose3D ? rig.getPose3D() : el.pose3d;
    if (cur) {
      el.basePose3d = JSON.parse(JSON.stringify(cur));
    }
  }
  if (!el.basePoseName && el.poseName) {
    el.basePoseName = el.poseName;
  }
}

export function applyCandidatePosture(rig, el, candidate, isMounted = false) {
  if (!rig) return;
  const isQuad = el?.skeletonType === 'quadruped' || rig.skeletonType === 'quadruped';
  const savedHeadRot = rig.joints?.head
    ? { x: rig.joints.head.rotation.x, y: rig.joints.head.rotation.y, z: rig.joints.head.rotation.z }
    : null;
  const savedEyes = rig.getEyeGaze ? rig.getEyeGaze() : null;

  let pose3d = null;
  if (candidate?.name) {
    const preset = resolvePose3DByName(candidate.name, isQuad);
    pose3d = posePresetToPose3D(preset);
  } else if (el?.basePose3d) {
    pose3d = el.basePose3d;
  } else {
    const fallbackName = el?.basePoseName || el?.poseName || (isQuad ? 'Quadruped: Standing Alert' : 'Standing Idle');
    pose3d = posePresetToPose3D(resolvePose3DByName(fallbackName, isQuad));
  }

  rig.applyPose3D?.(pose3d);

  if (candidate?.torsoLean && rig.joints?.torso) {
    rig.joints.torso.rotation.x = THREE.MathUtils.clamp(candidate.torsoLean, -0.8, 1.35);
  }

  if (savedHeadRot && rig.joints?.head) {
    rig.joints.head.rotation.set(savedHeadRot.x, savedHeadRot.y, savedHeadRot.z);
  }
  if (savedEyes && rig.setEyeGaze) {
    rig.setEyeGaze(savedEyes.yaw, savedEyes.pitch);
  }

  if (!isMounted) {
    rig.root.position.y = 0;
    rig.snapToFloor?.();
  }
  rig.root.updateMatrixWorld(true);
}

export function getLimbReachEnvelope(rig, limbPart, out = new THREE.Vector3()) {
  const cfg = rig?.ikChains?.[limbPart];
  if (!cfg || !rig) return null;
  rig.root.updateMatrixWorld(true);
  cfg.rootJoint.getWorldPosition(out);
  const scaleY = (rig.scaleGroup?.scale?.y || 1) * (rig.root?.scale?.y || 1);
  const maxReach = (cfg.upperLen + cfg.lowerLen) * scaleY;
  return { shoulderPos: out, maxReach };
}

export function approachHorizontallyXZ(
  actorNode,
  actorRig,
  targetWorld,
  desiredHorizDist,
  minBodyClearance,
  actorEl = null,
  targetBodyNode = null,
  targetBodyClearance = 0
) {
  if (!actorNode || !targetWorld) return false;
  const origX = actorNode.root.position.x;
  const origZ = actorNode.root.position.z;
  let nextX = origX;
  let nextZ = origZ;
  let changed = false;

  const dx = targetWorld.x - origX;
  const dz = targetWorld.z - origZ;
  const curDist = Math.hypot(dx, dz);
  const stopDist = Math.max(minBodyClearance, desiredHorizDist);
  if (curDist >= 1e-4 && curDist > stopDist + 0.02) {
    const moveDist = curDist - stopDist;
    const inv = 1 / curDist;
    nextX += dx * inv * moveDist;
    nextZ += dz * inv * moveDist;
    changed = true;
  }

  // Push candidate XZ radially outside the target's body envelope to prevent torso clipping
  if (targetBodyNode && targetBodyClearance > 0) {
    const bx = targetBodyNode.root.position.x;
    const bz = targetBodyNode.root.position.z;
    const cdx = nextX - bx;
    const cdz = nextZ - bz;
    const cDist = Math.hypot(cdx, cdz);
    if (cDist < targetBodyClearance) {
      let dirX = origX - bx;
      let dirZ = origZ - bz;
      let dirLen = Math.hypot(dirX, dirZ);
      if (dirLen < 1e-3) {
        dirX = targetWorld.x - bx;
        dirZ = targetWorld.z - bz;
        dirLen = Math.hypot(dirX, dirZ);
      }
      if (dirLen < 1e-3) {
        dirX = 0;
        dirZ = 1;
        dirLen = 1;
      }
      nextX = bx + (dirX / dirLen) * targetBodyClearance;
      nextZ = bz + (dirZ / dirLen) * targetBodyClearance;
      changed = true;
    }
  }

  if (!changed) return false;
  if (actorEl && !actorEl._basePosXZ) {
    actorEl._basePosXZ = { x: origX, z: origZ };
  }
  actorNode.root.position.x = nextX;
  actorNode.root.position.z = nextZ;
  actorNode.root.updateMatrixWorld(true);
  actorRig?.syncIKHandles?.();
  actorRig?.repositionBubble?.();
  return true;
}

export function solveInteractions(interactions, nodeMap, elementRefs, opts = {}) {
  if (!Array.isArray(interactions) || interactions.length === 0) return;

  const allowPostureAdapt = opts.allowPostureAdapt !== false;
  const allowHorizontalNudge = opts.allowHorizontalNudge !== false;
  const tmpTarget = new THREE.Vector3();
  const tmpSource = new THREE.Vector3();
  const tmpShoulder = new THREE.Vector3();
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
      att.adaptation = '';
      att.adaptedPose = '';
    }
  }

  // Pass 2: Macro Posture Adaptation (FIXED vs ADAPTIVE ladder + XZ approach + elevation fallback)
  if (allowPostureAdapt && limbs.length > 0) {
    const adaptedIds = new Set();

    // Reset previously adapted/elevated unmounted limb-attached characters back to floor & base pose
    // so growing back into reach restores upright standing cleanly.
    const limbActorIds = new Set();
    for (const att of limbs) {
      limbActorIds.add(att.sourceId);
      limbActorIds.add(att.targetId);
    }
    limbActorIds.forEach((id) => {
      const el = elementRefs?.get(id);
      const node = nodeMap.get(id);
      if (!el || !node || el.type !== 'character') return;
      if (!el._wasAdapted && !el._wasElevated) return;
      if (isMountedSource(id, interactions)) return;
      if (el._basePosXZ) {
        node.root.position.x = el._basePosXZ.x;
        node.root.position.z = el._basePosXZ.z;
        el._basePosXZ = null;
      }
      applyCandidatePosture(node, el, { name: null, torsoLean: 0 }, false);
      node.syncIKHandles?.();
      node.repositionBubble?.();
      el._wasAdapted = false;
      el._wasElevated = false;
    });

    for (const att of limbs) {
      att.adaptation = '';
      att.adaptedPose = '';

      const srcEl = elementRefs?.get(att.sourceId);
      const dstEl = elementRefs?.get(att.targetId);
      const srcNode = nodeMap.get(att.sourceId);
      const dstNode = nodeMap.get(att.targetId);
      if (!srcEl || !dstEl || !srcNode || !dstNode || srcNode === dstNode) continue;
      if (!srcNode.ikChains?.[att.sourcePart]) continue;

      const tPos = computeTargetWorldPos(att, nodeMap, tmpTarget);
      const env = getLimbReachEnvelope(srcNode, att.sourcePart, tmpShoulder);
      if (!tPos || !env) continue;

      const baseDist = env.shoulderPos.distanceTo(tPos);
      if (baseDist <= env.maxReach * 0.96) continue;

      const srcMounted = isMountedSource(srcEl.id, interactions);
      const dstMounted = dstEl.type === 'character' && isMountedSource(dstEl.id, interactions);
      const srcPolicy = srcEl.posePolicy === 'fixed' ? 'fixed' : 'adaptive';
      const dstPolicy = dstEl.posePolicy === 'fixed' ? 'fixed' : 'adaptive';
      const minClearance = Math.max(0.28, (srcNode.heightM || 1.7) * 0.22);
      const bodyClearance = dstEl.type === 'character'
        ? Math.max(0.32, (srcNode.heightM || 1.7) * 0.18 + (dstNode.heightM || 1.7) * 0.22)
        : 0;

      let reached = false;
      const baseVertGap = Math.abs(env.shoulderPos.y - tPos.y);

      // Case A: Source is adaptive (e.g. tall person reaching gnome)
      if (srcPolicy === 'adaptive' && !adaptedIds.has(srcEl.id) && !srcMounted && srcEl.skeletonType !== 'quadruped') {
        ensureBasePoseSnapshot(srcNode, srcEl);
        let bestCand = null;
        let bestGap = baseVertGap;
        let foundWithinReach = false;

        for (const cand of BIPED_ADAPT_LADDER) {
          applyCandidatePosture(srcNode, srcEl, cand, false);
          const candEnv = getLimbReachEnvelope(srcNode, att.sourcePart, tmpShoulder);
          if (!candEnv) continue;
          const vGap = Math.abs(candEnv.shoulderPos.y - tPos.y);
          if (vGap <= candEnv.maxReach * 0.88) {
            bestCand = cand;
            bestGap = vGap;
            foundWithinReach = true;
            break;
          }
          if (vGap < bestGap - 0.03) {
            bestGap = vGap;
            bestCand = cand;
          }
        }

        // Only commit a non-Base adaptation if it actually improved reach or met the vertical envelope
        if (bestCand && bestCand.label !== 'Base') {
          applyCandidatePosture(srcNode, srcEl, bestCand, false);
          if (allowHorizontalNudge) {
            approachHorizontallyXZ(srcNode, srcNode, tPos, env.maxReach * 0.65, minClearance, srcEl, dstNode, bodyClearance);
          }
          adaptedIds.add(srcEl.id);
          srcEl._wasAdapted = true;
          att.adaptation = 'source_adapted';
          att.adaptedPose = bestCand.label;
          reached = foundWithinReach;
        } else {
          // Restore Base before checking Case B / Case C (e.g. gnome reaching tall person)
          applyCandidatePosture(srcNode, srcEl, BIPED_ADAPT_LADDER[0], false);
        }
      }

      // Case B: Target is adaptive character and source couldn't adapt to reach it
      if (!reached && dstEl.type === 'character' && dstPolicy === 'adaptive' && !adaptedIds.has(dstEl.id) && !dstMounted) {
        const curSrcEnv = getLimbReachEnvelope(srcNode, att.sourcePart, tmpShoulder);
        const curTPos = computeTargetWorldPos(att, nodeMap, tmpTarget);
        if (curSrcEnv && curTPos) {
          const curGap = Math.abs(curSrcEnv.shoulderPos.y - curTPos.y);
          if (curGap > curSrcEnv.maxReach * 0.88 || srcPolicy === 'fixed') {
            ensureBasePoseSnapshot(dstNode, dstEl);
            const ladder = dstEl.skeletonType === 'quadruped' ? QUADRUPED_ADAPT_LADDER : BIPED_ADAPT_LADDER;
            let bestCand = null;
            let bestGap = curGap;
            let foundWithinReach = false;

            for (const cand of ladder) {
              applyCandidatePosture(dstNode, dstEl, cand, false);
              const nextTPos = computeTargetWorldPos(att, nodeMap, tmpTarget);
              if (!nextTPos) continue;
              const vGap = Math.abs(curSrcEnv.shoulderPos.y - nextTPos.y);
              if (vGap <= curSrcEnv.maxReach * 0.88) {
                bestCand = cand;
                bestGap = vGap;
                foundWithinReach = true;
                break;
              }
              if (vGap < bestGap - 0.03) {
                bestGap = vGap;
                bestCand = cand;
              }
            }

            if (bestCand && bestCand.label !== 'Base') {
              applyCandidatePosture(dstNode, dstEl, bestCand, false);
              const finalTPos = computeTargetWorldPos(att, nodeMap, tmpTarget);
              if (allowHorizontalNudge && finalTPos && !srcMounted) {
                approachHorizontallyXZ(srcNode, srcNode, finalTPos, curSrcEnv.maxReach * 0.65, minClearance, srcEl, dstNode, bodyClearance);
              }
              adaptedIds.add(dstEl.id);
              dstEl._wasAdapted = true;
              att.adaptation = 'target_adapted';
              att.adaptedPose = bestCand.label;
              reached = foundWithinReach;
            } else {
              applyCandidatePosture(dstNode, dstEl, ladder[0], false);
            }
          }
        }
      }

      // Case C: Elevation fallback when target is still vertically above reach (e.g. both FIXED)
      if (!reached && !srcMounted) {
        const curSrcEnv = getLimbReachEnvelope(srcNode, att.sourcePart, tmpShoulder);
        const curTPos = computeTargetWorldPos(att, nodeMap, tmpTarget);
        if (curSrcEnv && curTPos && curTPos.y > curSrcEnv.shoulderPos.y + curSrcEnv.maxReach * 0.72) {
          ensureBasePoseSnapshot(srcNode, srcEl);
          const liftY = Math.max(0, curTPos.y - (curSrcEnv.shoulderPos.y + curSrcEnv.maxReach * 0.45));
          if (liftY > 0.01) {
            srcNode.root.position.y += liftY;
            srcNode.root.updateMatrixWorld(true);
            if (allowHorizontalNudge) {
              approachHorizontallyXZ(srcNode, srcNode, curTPos, curSrcEnv.maxReach * 0.62, minClearance, srcEl, dstNode, bodyClearance);
            }
            srcNode.syncIKHandles?.();
            srcNode.repositionBubble?.();
            srcEl._wasElevated = true;
            att.adaptation = 'elevated';
            att.adaptedPose = 'Elevated';
          }
        }
      }
    }
  }

  // Pass 3: Iterative 2-bone IK relaxation for limb attachments (handles mutual A<->B and chains)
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
        att.status = err <= 0.11 ? (att.adaptation === 'elevated' ? 'elevated' : 'ok') : 'stretched';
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

  let adaptSuffix = '';
  if (att.adaptation === 'elevated') {
    adaptSuffix = ' [Elevated]';
  } else if ((att.adaptation === 'source_adapted' || att.adaptation === 'target_adapted') && att.adaptedPose) {
    const who = att.adaptation === 'target_adapted' ? dstName : srcName;
    adaptSuffix = ` [${who}: ${att.adaptedPose}]`;
  }

  if (kind === 'mount') {
    const verb = customAction || (dst?.skeletonType === 'quadruped' ? 'riding/seated on' : 'seated/mounted on');
    return `[${srcName}] ${verb} [${dstName}]'s ${dstPart}${spotSuffix}${adaptSuffix}`;
  }
  const verb = customAction || 'touching/attached to';
  return `[${srcName}]'s ${srcPart} ${verb} [${dstName}]'s ${dstPart}${spotSuffix}${adaptSuffix}`;
}
