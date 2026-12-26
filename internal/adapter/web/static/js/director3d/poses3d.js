import * as THREE from 'three';

const v = (x = 0, y = 0, z = 0) => ({ x, y, z });

// Right-handed Three.js conventions for biped facing +Z (Left side = +X, Right side = -X):
// For a limb hanging straight down (-Y):
//   rotation.x < 0 swings forward (+Z)
//   rotation.x > 0 swings backward (-Z)
//   rotation.z > 0 abducts LEFT arm/leg outward (+X)
//   rotation.z < 0 abducts RIGHT arm/leg outward (-X)
//   elbow bends forward -> rotation.x < 0
//   knee bends backward -> rotation.x > 0
export const BIPED_POSES_3D = {
  'Standing Idle': {
    category: 'Standing',
    hipsOffsetY: 0,
    joints: {
      l_shoulder: v(0, 0, 0.04),
      l_elbow: v(-0.08, 0, 0),
      r_shoulder: v(0, 0, -0.04),
      r_elbow: v(-0.08, 0, 0),
    },
  },
  'Holding Hand (Left)': {
    category: 'Interaction',
    hipsOffsetY: 0,
    joints: {
      head: v(0, 0.25, 0),
      l_shoulder: v(-0.32, 0, 0.36),
      l_elbow: v(-0.22, 0, 0),
      r_shoulder: v(0, 0, -0.04),
      r_elbow: v(-0.08, 0, 0),
    },
  },
  'Holding Hand (Right)': {
    category: 'Interaction',
    hipsOffsetY: 0,
    joints: {
      head: v(0, -0.25, 0),
      r_shoulder: v(-0.32, 0, -0.36),
      r_elbow: v(-0.22, 0, 0),
      l_shoulder: v(0, 0, 0.04),
      l_elbow: v(-0.08, 0, 0),
    },
  },
  'Walking / Striding': {
    category: 'Action',
    hipsOffsetY: -0.015,
    joints: {
      torso: v(0.06, -0.08, 0),
      head: v(-0.04, 0.08, 0),
      l_shoulder: v(0.45, 0, 0.05),
      l_elbow: v(-0.42, 0, 0),
      r_shoulder: v(-0.45, 0, -0.05),
      r_elbow: v(-0.48, 0, 0),
      l_hip: v(-0.42, 0, 0),
      l_knee: v(0.18, 0, 0),
      l_ankle: v(0.12, 0, 0),
      r_hip: v(0.36, 0, 0),
      r_knee: v(0.32, 0, 0),
      r_ankle: v(-0.18, 0, 0),
    },
  },
  'Running / Sprint': {
    category: 'Action',
    hipsOffsetY: -0.04,
    joints: {
      torso: v(0.28, 0.14, 0),
      head: v(-0.22, -0.10, 0),
      l_shoulder: v(-0.95, 0, 0.08),
      l_elbow: v(-1.25, 0, 0),
      r_shoulder: v(0.75, 0, -0.08),
      r_elbow: v(-1.15, 0, 0),
      l_hip: v(0.55, 0, 0),
      l_knee: v(0.85, 0, 0),
      r_hip: v(-0.88, 0, 0),
      r_knee: v(0.75, 0, 0),
    },
  },
  'Sitting Relaxed': {
    category: 'Sitting',
    hipsOffsetY: -0.22,
    joints: {
      torso: v(0.02, 0, 0),
      head: v(0, 0, 0),
      l_shoulder: v(-0.20, 0, 0.16),
      l_elbow: v(-0.85, -0.58, 0.10),
      r_shoulder: v(-0.20, 0, -0.16),
      r_elbow: v(-0.85, 0.58, -0.10),
      l_hip: v(-1.57, 0.03, 0.02),
      l_knee: v(1.57, 0, 0),
      l_ankle: v(0, 0, 0),
      r_hip: v(-1.57, -0.03, -0.02),
      r_knee: v(1.57, 0, 0),
      r_ankle: v(0, 0, 0),
    },
  },
  'Sitting Cross-Legged (Lotus)': {
    category: 'Sitting',
    hipsOffsetY: -0.40,
    joints: {
      l_shoulder: v(-0.25, 0, 0.18),
      l_elbow: v(-0.72, -0.15, 0),
      r_shoulder: v(-0.25, 0, -0.18),
      r_elbow: v(-0.72, 0.15, 0),
      l_hip: v(-1.42, 0.55, 0.65),
      l_knee: v(2.15, 0, 0),
      r_hip: v(-1.42, -0.55, -0.65),
      r_knee: v(2.15, 0, 0),
    },
  },
  'Sitting Legs Forward': {
    category: 'Sitting',
    hipsOffsetY: -0.40,
    joints: {
      torso: v(-0.05, 0, 0),
      l_shoulder: v(0.18, 0, 0.22),
      l_elbow: v(-0.25, 0, 0),
      r_shoulder: v(0.18, 0, -0.22),
      r_elbow: v(-0.25, 0, 0),
      l_hip: v(-1.55, 0.04, 0.08),
      l_knee: v(0.08, 0, 0),
      r_hip: v(-1.55, -0.04, -0.08),
      r_knee: v(0.08, 0, 0),
    },
  },
  'Crouching Action': {
    category: 'Action',
    hipsOffsetY: -0.19,
    joints: {
      torso: v(0.45, 0, 0),
      head: v(-0.35, 0, 0),
      l_shoulder: v(-0.55, 0, 0.16),
      l_elbow: v(-0.95, 0, 0),
      r_shoulder: v(-0.55, 0, -0.16),
      r_elbow: v(-0.95, 0, 0),
      l_hip: v(-1.25, 0.12, 0.12),
      l_knee: v(1.92, 0, 0),
      l_ankle: v(-0.62, 0, 0),
      r_hip: v(-1.25, -0.12, -0.12),
      r_knee: v(1.92, 0, 0),
      r_ankle: v(-0.62, 0, 0),
    },
  },
  'Arms Crossed': {
    category: 'Standing',
    hipsOffsetY: 0,
    joints: {
      l_shoulder: v(-0.68, -0.25, 0.24),
      l_elbow: v(-1.52, -0.95, 0.25),
      r_shoulder: v(-0.60, 0.25, -0.24),
      r_elbow: v(-1.48, 0.95, -0.25),
      l_hip: v(0, 0, 0.04),
      r_hip: v(0, 0, -0.04),
    },
  },
  'Hands on Hips': {
    category: 'Standing',
    hipsOffsetY: 0,
    joints: {
      torso: v(-0.05, 0, 0),
      l_shoulder: v(-0.10, 0, 0.62),
      l_elbow: v(-1.35, -0.75, 0.25),
      r_shoulder: v(-0.10, 0, -0.62),
      r_elbow: v(-1.35, 0.75, -0.25),
      l_hip: v(0, 0, 0.06),
      r_hip: v(0, 0, -0.06),
    },
  },
  'Reaching Dynamic': {
    category: 'Action',
    hipsOffsetY: 0,
    joints: {
      torso: v(-0.10, 0.18, 0.06),
      head: v(-0.22, -0.12, 0),
      l_shoulder: v(-2.65, 0, 0.18),
      l_elbow: v(-0.18, 0, 0),
      r_shoulder: v(0.28, 0, -0.22),
      r_elbow: v(-0.35, 0, 0),
      l_hip: v(-0.18, 0, 0.05),
      r_hip: v(0.25, 0, -0.05),
    },
  },
  'Pointing Forward': {
    category: 'Interaction',
    hipsOffsetY: 0,
    joints: {
      torso: v(0, 0.12, 0),
      head: v(0, -0.08, 0),
      r_shoulder: v(-1.55, -0.08, -0.04),
      r_elbow: v(-0.06, 0, 0),
      l_shoulder: v(0.05, 0, 0.08),
      l_elbow: v(-0.25, 0, 0),
    },
  },
  'Hands Up (Surrender / Cheer)': {
    category: 'Interaction',
    hipsOffsetY: 0,
    joints: {
      torso: v(-0.06, 0, 0),
      l_shoulder: v(-2.45, 0, 0.38),
      l_elbow: v(-0.42, 0, 0),
      r_shoulder: v(-2.45, 0, -0.38),
      r_elbow: v(-0.42, 0, 0),
    },
  },
  'Hands on Face (Shock)': {
    category: 'Interaction',
    hipsOffsetY: 0,
    joints: {
      torso: v(-0.08, 0, 0),
      head: v(-0.08, 0, 0),
      l_shoulder: v(-1.72, -0.25, 0.35),
      l_elbow: v(-1.62, -0.55, 0.25),
      r_shoulder: v(-1.72, 0.25, -0.35),
      r_elbow: v(-1.62, 0.55, -0.25),
    },
  },
  'Boxing Guard (Defense)': {
    category: 'Action',
    hipsOffsetY: -0.04,
    joints: {
      torso: v(0.14, 0.25, 0),
      head: v(-0.12, -0.22, 0),
      l_shoulder: v(-1.05, -0.15, 0.15),
      l_elbow: v(-1.85, -0.30, 0),
      r_shoulder: v(-0.98, 0.15, -0.18),
      r_elbow: v(-1.95, 0.35, 0),
      l_hip: v(-0.32, 0, 0.12),
      l_knee: v(0.28, 0, 0),
      r_hip: v(0.32, 0, -0.12),
      r_knee: v(0.25, 0, 0),
    },
  },
  'Kneeling (Both Knees)': {
    category: 'Floor',
    hipsOffsetY: -0.22,
    joints: {
      l_hip: v(-0.08, 0, 0.04),
      l_knee: v(1.55, 0, 0),
      l_ankle: v(0.55, 0, 0),
      r_hip: v(-0.08, 0, -0.04),
      r_knee: v(1.55, 0, 0),
      r_ankle: v(0.55, 0, 0),
      l_shoulder: v(-0.10, 0, 0.08),
      l_elbow: v(-0.42, 0, 0),
      r_shoulder: v(-0.10, 0, -0.08),
      r_elbow: v(-0.42, 0, 0),
    },
  },
  'Kneeling (One Knee)': {
    category: 'Floor',
    hipsOffsetY: -0.20,
    joints: {
      torso: v(0.12, 0, 0),
      head: v(-0.08, 0, 0),
      l_hip: v(-1.42, 0, 0.06),
      l_knee: v(1.42, 0, 0),
      r_hip: v(0.05, 0, -0.06),
      r_knee: v(1.55, 0, 0),
      l_shoulder: v(-0.62, 0, 0.12),
      l_elbow: v(-0.68, 0, 0),
      r_shoulder: v(0.06, 0, -0.10),
      r_elbow: v(-0.25, 0, 0),
    },
  },
  'Sitting: Horseback Riding': {
    category: 'Sitting',
    hipsOffsetY: -0.06,
    joints: {
      torso: v(0.08, 0, 0),
      head: v(-0.06, 0, 0),
      l_shoulder: v(-0.48, 0, 0.14),
      l_elbow: v(-0.92, -0.35, 0.08),
      r_shoulder: v(-0.48, 0, -0.14),
      r_elbow: v(-0.92, 0.35, -0.08),
      l_hip: v(-1.15, 0.25, 0.58),
      l_knee: v(1.15, 0, 0),
      l_ankle: v(0.15, 0, 0),
      r_hip: v(-1.15, -0.25, -0.58),
      r_knee: v(1.15, 0, 0),
      r_ankle: v(0.15, 0, 0),
    },
  },
  'Crawling / All Fours': {
    category: 'Floor',
    hipsOffsetY: -0.18,
    joints: {
      hips: v(0, 0, 0),
      torso: v(1.42, 0, 0),
      head: v(-1.05, 0, 0),
      l_shoulder: v(-1.42, 0, 0.04),
      l_elbow: v(-0.15, 0, 0),
      r_shoulder: v(-1.42, 0, -0.04),
      r_elbow: v(-0.15, 0, 0),
      l_hip: v(-1.35, 0, 0.05),
      l_knee: v(1.42, 0, 0),
      r_hip: v(-1.35, 0, -0.05),
      r_knee: v(1.42, 0, 0),
    },
  },
  'Lying Down': {
    category: 'Floor',
    hipsOffsetY: -0.37,
    joints: {
      hips: v(-1.55, 0, 0),
      l_shoulder: v(0, 0, 0.18),
      r_shoulder: v(0, 0, -0.18),
      l_hip: v(0, 0, 0.06),
      r_hip: v(0, 0, -0.06),
    },
  },
  'High Kick (Martial Arts)': {
    category: 'Action',
    hipsOffsetY: 0,
    joints: {
      torso: v(-0.18, -0.35, -0.18),
      head: v(0.10, 0.25, 0),
      l_shoulder: v(-0.55, 0, 0.42),
      l_elbow: v(-1.10, 0, 0),
      r_shoulder: v(0.25, 0, -0.65),
      r_elbow: v(-0.65, 0, 0),
      l_hip: v(-1.95, 0, 0.25),
      l_knee: v(0.10, 0, 0),
      r_hip: v(0.08, 0, -0.08),
      r_knee: v(0.06, 0, 0),
    },
  },
  'Hanging / Suspended': {
    category: 'Action',
    hipsOffsetY: 0.35,
    joints: {
      l_shoulder: v(-2.95, 0, 0.12),
      r_shoulder: v(-2.95, 0, -0.12),
      l_knee: v(0.28, 0, 0),
      r_knee: v(0.45, 0, 0),
    },
  },
  'Victory (Chest Out)': {
    category: 'Standing',
    hipsOffsetY: 0,
    joints: {
      torso: v(-0.14, 0, 0),
      head: v(-0.12, 0, 0),
      l_shoulder: v(-2.55, 0, 0.45),
      l_elbow: v(-0.35, 0, 0),
      r_shoulder: v(-2.55, 0, -0.45),
      r_elbow: v(-0.35, 0, 0),
      l_hip: v(0, 0, 0.10),
      r_hip: v(0, 0, -0.10),
    },
  },
  'Warrior II (Yoga Pose)': {
    category: 'Action',
    hipsOffsetY: -0.09,
    joints: {
      torso: v(0, 0, 0),
      head: v(0, 1.05, 0),
      l_shoulder: v(0, 0, 1.52),
      r_shoulder: v(0, 0, -1.52),
      l_hip: v(0, 0, 0.62),
      l_knee: v(0.55, 0, 0),
      r_hip: v(0, 0, -0.58),
      r_knee: v(0.05, 0, 0),
    },
  },
  'Defeated (Collapsed)': {
    category: 'Floor',
    hipsOffsetY: -0.30,
    joints: {
      torso: v(0.85, 0, 0.12),
      head: v(0.35, 0.20, 0),
      l_shoulder: v(-0.25, 0, 0.35),
      r_shoulder: v(-0.20, 0, -0.42),
      l_hip: v(-0.45, 0, 0.18),
      l_knee: v(1.95, 0, 0),
      r_hip: v(-0.35, 0, -0.22),
      r_knee: v(1.85, 0, 0),
    },
  },
  'Model Runway': {
    category: 'Standing',
    hipsOffsetY: 0,
    joints: {
      hips: v(0, 0.14, -0.04),
      torso: v(-0.04, -0.14, 0.04),
      head: v(0.02, 0.08, 0),
      l_shoulder: v(-0.12, 0, 0.56),
      l_elbow: v(-1.28, -0.75, 0.22),
      r_shoulder: v(0.04, 0, -0.08),
      r_elbow: v(-0.18, 0, 0),
      l_hip: v(-0.14, 0, -0.06),
      l_knee: v(0.18, 0, 0),
      r_hip: v(0.06, 0, 0.02),
    },
  },
  'Leaning Forward': {
    category: 'Standing',
    hipsOffsetY: 0,
    joints: {
      torso: v(0.42, 0, 0),
      head: v(-0.28, 0, 0),
      l_shoulder: v(-0.55, 0, 0.15),
      l_elbow: v(-0.75, 0, 0),
      r_shoulder: v(-0.55, 0, -0.15),
      r_elbow: v(-0.75, 0, 0),
    },
  },
};

export const QUADRUPED_POSES_3D = {
  'Quadruped: Standing Alert': {
    category: 'Quadruped',
    hipsOffsetY: 0,
    joints: {
      neck: v(-0.48, 0, 0),
      head: v(0.48, 0, 0),
      tail_base: v(0.85, 0, 0),
    },
  },
  'Quadruped: Trotting / Walking': {
    category: 'Quadruped',
    hipsOffsetY: -0.02,
    joints: {
      neck: v(-0.42, 0, 0),
      head: v(0.42, 0, 0),
      tail_base: v(0.65, 0, 0),
      fl_shoulder: v(-0.42, 0, 0),
      fl_elbow: v(0.32, 0, 0),
      fr_shoulder: v(0.35, 0, 0),
      fr_elbow: v(0.18, 0, 0),
      bl_hip: v(0.38, 0, 0),
      bl_knee: v(-0.25, 0, 0),
      br_hip: v(-0.38, 0, 0),
      br_knee: v(0.28, 0, 0),
    },
  },
  'Quadruped: Galloping / Running': {
    category: 'Quadruped',
    hipsOffsetY: -0.04,
    joints: {
      body: v(-0.08, 0, 0),
      neck: v(-0.75, 0, 0),
      head: v(0.70, 0, 0),
      tail_base: v(1.35, 0, 0),
      fl_shoulder: v(-0.72, 0, 0),
      fl_elbow: v(0.48, 0, 0),
      fr_shoulder: v(-0.55, 0, 0),
      fr_elbow: v(0.35, 0, 0),
      bl_hip: v(0.68, 0, 0),
      bl_knee: v(-0.35, 0, 0),
      br_hip: v(0.55, 0, 0),
      br_knee: v(-0.28, 0, 0),
    },
  },
  'Quadruped: Sitting': {
    category: 'Quadruped',
    hipsOffsetY: -0.10,
    joints: {
      body: v(-0.42, 0, 0),
      neck: v(-0.18, 0, 0),
      head: v(0.58, 0, 0),
      tail_base: v(1.45, 0, 0),
      fl_shoulder: v(0.40, 0, 0),
      fr_shoulder: v(0.40, 0, 0),
      bl_hip: v(-0.85, 0, 0),
      bl_knee: v(1.25, 0, 0),
      br_hip: v(-0.85, 0, 0),
      br_knee: v(1.25, 0, 0),
    },
  },
  'Quadruped: Lying Down / Resting': {
    category: 'Quadruped',
    hipsOffsetY: -0.38,
    joints: {
      neck: v(-0.48, 0, 0),
      head: v(0.48, 0, 0),
      tail_base: v(1.55, 0.25, 0),
      fl_shoulder: v(-1.35, 0, 0.08),
      fl_elbow: v(0.05, 0, 0),
      fr_shoulder: v(-1.35, 0, -0.08),
      fr_elbow: v(0.05, 0, 0),
      bl_hip: v(-1.25, 0, 0.14),
      bl_knee: v(2.15, 0, 0),
      br_hip: v(-1.25, 0, -0.14),
      br_knee: v(2.15, 0, 0),
    },
  },
  'Quadruped: Stalking / Pouncing': {
    category: 'Quadruped',
    hipsOffsetY: -0.14,
    joints: {
      body: v(0.14, 0, 0),
      neck: v(-0.82, 0, 0),
      head: v(0.68, 0, 0),
      tail_base: v(1.38, 0, 0),
      fl_shoulder: v(-0.48, 0, 0),
      fl_elbow: v(0.62, 0, 0),
      fr_shoulder: v(-0.22, 0, 0),
      fr_elbow: v(0.45, 0, 0),
      bl_hip: v(-0.32, 0, 0),
      bl_knee: v(0.75, 0, 0),
      br_hip: v(-0.32, 0, 0),
      br_knee: v(0.75, 0, 0),
    },
  },
};

export const JOINT_LIMITS = {
  head: { x: [-0.70, 0.78], y: [-1.31, 1.31], z: [-0.52, 0.52] },
  neck: { x: [-0.5, 0.5], y: [-0.8, 0.8], z: [-0.35, 0.35] },
  torso: { x: [-0.95, 1.5], y: [-0.95, 0.95], z: [-0.65, 0.65] },
  l_elbow: { x: [-2.55, 0.05], y: [-1.3, 1.3], z: [-0.6, 0.6] },
  r_elbow: { x: [-2.55, 0.05], y: [-1.3, 1.3], z: [-0.6, 0.6] },
  l_knee: { x: [-0.05, 2.55], y: [-0.35, 0.35], z: [-0.25, 0.25] },
  r_knee: { x: [-0.05, 2.55], y: [-0.35, 0.35], z: [-0.25, 0.25] },
};

const POSE_ALIAS_MAP = {
  'standing idle (side)': 'Standing Idle',
  'walking (side)': 'Walking / Striding',
  'running (side)': 'Running / Sprint',
  'sitting (side)': 'Sitting Relaxed',
  'crouching (side)': 'Crouching Action',
  'arms crossed (side)': 'Arms Crossed',
  'hands on hips (side)': 'Hands on Hips',
  'reaching (side)': 'Reaching Dynamic',
  'lying down (side / lateral)': 'Lying Down',
  'kneeling both (side)': 'Kneeling (Both Knees)',
  'kneeling one (side)': 'Kneeling (One Knee)',
  'crawling (side)': 'Crawling / All Fours',
  'hanging (side)': 'Hanging / Suspended',
  'pointing (side)': 'Pointing Forward',
  'hands up (side)': 'Hands Up (Surrender / Cheer)',
  'hands on face (side)': 'Hands on Face (Shock)',
  'boxing guard (side)': 'Boxing Guard (Defense)',
  'sitting cross-legged (side)': 'Sitting Cross-Legged (Lotus)',
  'sitting legs forward (side)': 'Sitting Legs Forward',
  'high kick (side)': 'High Kick (Martial Arts)',
  'victory (side)': 'Victory (Chest Out)',
  'defeated (side)': 'Defeated (Collapsed)',
  'warrior ii (side)': 'Warrior II (Yoga Pose)',
  'model cross-legged (runway)': 'Model Runway',
  'model cross-legged (side)': 'Model Runway',
  'quadruped: standing alert (side)': 'Quadruped: Standing Alert',
  'quadruped: trotting / walking (side)': 'Quadruped: Trotting / Walking',
  'quadruped: galloping / running (side)': 'Quadruped: Galloping / Running',
  'quadruped: sitting (side)': 'Quadruped: Sitting',
  'quadruped: lying down / resting (side)': 'Quadruped: Lying Down / Resting',
  'quadruped: stalking / pouncing (side)': 'Quadruped: Stalking / Pouncing',
};

export function resolvePose3DByName(poseName, isQuadruped = false) {
  const dict = isQuadruped ? QUADRUPED_POSES_3D : BIPED_POSES_3D;
  if (!poseName) return isQuadruped ? QUADRUPED_POSES_3D['Quadruped: Standing Alert'] : BIPED_POSES_3D['Standing Idle'];

  if (dict[poseName]) return dict[poseName];
  const lower = poseName.toLowerCase().trim();
  const alias = POSE_ALIAS_MAP[lower];
  if (alias && dict[alias]) return dict[alias];

  for (const key of Object.keys(dict)) {
    if (key.toLowerCase() === lower) return dict[key];
  }
  const stripped = lower.replace(/\s*\(side[^)]*\)/g, '').trim();
  for (const key of Object.keys(dict)) {
    if (key.toLowerCase().includes(stripped) || stripped.includes(key.toLowerCase())) {
      return dict[key];
    }
  }
  if (lower.includes('sit')) return isQuadruped ? QUADRUPED_POSES_3D['Quadruped: Sitting'] : BIPED_POSES_3D['Sitting Relaxed'];
  if (lower.includes('walk') || lower.includes('trot')) return isQuadruped ? QUADRUPED_POSES_3D['Quadruped: Trotting / Walking'] : BIPED_POSES_3D['Walking / Striding'];
  if (lower.includes('run') || lower.includes('gallop')) return isQuadruped ? QUADRUPED_POSES_3D['Quadruped: Galloping / Running'] : BIPED_POSES_3D['Running / Sprint'];
  if (lower.includes('crouch')) return BIPED_POSES_3D['Crouching Action'];
  if (lower.includes('lie') || lower.includes('lying')) return isQuadruped ? QUADRUPED_POSES_3D['Quadruped: Lying Down / Resting'] : BIPED_POSES_3D['Lying Down'];
  if (lower.includes('kneel')) return BIPED_POSES_3D['Kneeling (One Knee)'];
  if (lower.includes('point')) return BIPED_POSES_3D['Pointing Forward'];
  if (lower.includes('hold') && lower.includes('left')) return BIPED_POSES_3D['Holding Hand (Left)'];
  if (lower.includes('hold') && lower.includes('right')) return BIPED_POSES_3D['Holding Hand (Right)'];

  return isQuadruped ? QUADRUPED_POSES_3D['Quadruped: Standing Alert'] : BIPED_POSES_3D['Standing Idle'];
}

export function posePresetToPose3D(preset) {
  const out = {
    _hipsOffsetY: { x: 0, y: preset.hipsOffsetY || 0, z: 0 },
  };
  Object.entries(preset.joints || {}).forEach(([k, rot]) => {
    out[k] = { x: rot.x || 0, y: rot.y || 0, z: rot.z || 0 };
  });
  return out;
}

export function clampJointEuler(jointName, euler) {
  const lim = JOINT_LIMITS[jointName];
  if (!lim || !euler) return euler;
  euler.x = Math.max(lim.x[0], Math.min(lim.x[1], euler.x));
  euler.y = Math.max(lim.y[0], Math.min(lim.y[1], euler.y));
  euler.z = Math.max(lim.z[0], Math.min(lim.z[1], euler.z));
  return euler;
}

export function mirrorPose3D(pose3d) {
  if (!pose3d || typeof pose3d !== 'object') return pose3d;
  const swapped = {};
  const swapPrefix = (k) => {
    if (k.startsWith('l_')) return 'r_' + k.slice(2);
    if (k.startsWith('r_')) return 'l_' + k.slice(2);
    if (k.startsWith('fl_')) return 'fr_' + k.slice(3);
    if (k.startsWith('fr_')) return 'fl_' + k.slice(3);
    if (k.startsWith('bl_')) return 'br_' + k.slice(3);
    if (k.startsWith('br_')) return 'bl_' + k.slice(3);
    return k;
  };
  Object.entries(pose3d).forEach(([k, val]) => {
    if (k === '_hipsOffsetY') {
      swapped[k] = { x: 0, y: val.y || 0, z: 0 };
      return;
    }
    const nk = swapPrefix(k);
    swapped[nk] = {
      x: val.x || 0,
      y: -(val.y || 0),
      z: -(val.z || 0),
    };
  });
  return swapped;
}

// Analytical 2-Bone IK solver in world space for limbs whose rest orientation points along -Y.
export function solveTwoBoneIK(rig, ikName, targetWorldPos) {
  const cfg = rig?.ikChains?.[ikName];
  if (!cfg || !targetWorldPos) return false;

  rig.root.updateMatrixWorld(true);

  const rootJoint = cfg.rootJoint;
  const midJoint = cfg.midJoint;
  const parentObj = rootJoint.parent;
  if (!parentObj) return false;

  // Convert target into rootJoint's parent space so limb lengths match unscaled rig coordinates
  const rootPosP = rootJoint.position.clone();
  const invParent = new THREE.Matrix4().copy(parentObj.matrixWorld).invert();
  const targetP = targetWorldPos.clone().applyMatrix4(invParent);

  const toTarget = new THREE.Vector3().subVectors(targetP, rootPosP);
  const maxReach = (cfg.upperLen + cfg.lowerLen) * 0.996;
  const minReach = Math.max(0.02, Math.abs(cfg.upperLen - cfg.lowerLen) + 0.01);
  const dist = THREE.MathUtils.clamp(toTarget.length(), minReach, maxReach);
  const dir = toTarget.lengthSq() > 1e-8 ? toTarget.normalize() : new THREE.Vector3(0, -1, 0);

  // Law of cosines for shoulder/hip angle offset (alpha) and elbow/knee bend angle (beta)
  const a = cfg.upperLen;
  const b = cfg.lowerLen;
  const cosAlpha = THREE.MathUtils.clamp((a * a + dist * dist - b * b) / (2 * a * dist), -1, 1);
  const alpha = Math.acos(cosAlpha);

  const cosInner = THREE.MathUtils.clamp((a * a + b * b - dist * dist) / (2 * a * b), -1, 1);
  const bendAngle = Math.PI - Math.acos(cosInner); // 0 = straight, >0 = bent

  // Project pole vector orthogonal to dir
  const pole = cfg.poleLocal.clone().normalize();
  let polePerp = pole.clone().addScaledVector(dir, -pole.dot(dir));
  if (polePerp.lengthSq() < 1e-6) {
    polePerp = new THREE.Vector3(0, 0, -1).addScaledVector(dir, -new THREE.Vector3(0, 0, -1).dot(dir));
    if (polePerp.lengthSq() < 1e-6) polePerp.set(1, 0, 0);
  }
  polePerp.normalize();

  // Compute upper bone direction (-Y axis of rootJoint in parent space)
  const upperDir = dir.clone().multiplyScalar(Math.cos(alpha)).addScaledVector(polePerp, Math.sin(alpha)).normalize();

  // Build orthonormal basis for upper bone (local -Y = upperDir, local +Z = forward hinge normal)
  const yAxis = upperDir.clone().negate();
  let xAxis = new THREE.Vector3().crossVectors(yAxis, polePerp);
  if (xAxis.lengthSq() < 1e-6) xAxis.set(1, 0, 0);
  xAxis.normalize();
  // Ensure arm/leg orientation doesn't twist backwards: flip xAxis sign based on limb type
  if (ikName.includes('hand')) {
    xAxis.negate();
  }
  const zAxis = new THREE.Vector3().crossVectors(xAxis, yAxis).normalize();

  const upperMat = new THREE.Matrix4().makeBasis(xAxis, yAxis, zAxis);
  const upperQuat = new THREE.Quaternion().setFromRotationMatrix(upperMat);
  rootJoint.quaternion.copy(upperQuat);

  // Mid joint bend around local X axis
  // Arms bend forward (elbow rotates negative X), legs bend backward (knee rotates positive X)
  const sign = ikName.includes('hand') ? -1 : 1;
  midJoint.rotation.set(sign * bendAngle, 0, 0);

  rig.root.updateMatrixWorld(true);
  rig.syncIKHandles();
  return true;
}

// Moves ONLY the character's eyes toward targetWorldPos while keeping head & neck untouched.
export function applyEyesLookAt(rig, targetWorldPos) {
  if (!rig?.joints?.head || !rig?.eyesPivot || !targetWorldPos) return;
  rig.root.updateMatrixWorld(true);
  const head = rig.joints.head;
  const invHead = new THREE.Matrix4().copy(head.matrixWorld).invert();
  const localTarget = targetWorldPos.clone().applyMatrix4(invHead);
  const delta = new THREE.Vector3().subVectors(localTarget, rig.eyesPivot.position);
  if (delta.lengthSq() < 1e-5) return;

  const yaw = THREE.MathUtils.clamp(Math.atan2(delta.x, delta.z), -0.62, 0.62);
  const horizDist = Math.sqrt(delta.x * delta.x + delta.z * delta.z);
  const pitch = THREE.MathUtils.clamp(-Math.atan2(delta.y, Math.max(0.05, horizDist)), -0.44, 0.44);
  rig.setEyeGaze?.(yaw, pitch);
}

// Turns head realistically within anatomical limits (~75 deg yaw, -40..+45 deg pitch) and finishes aim with eyes.
export function applyHeadAndEyesLookAt(rig, targetWorldPos) {
  if (!rig?.joints?.head || !rig?.joints?.neck || !targetWorldPos) return;
  const neck = rig.joints.neck;
  const head = rig.joints.head;

  rig.root.updateMatrixWorld(true);
  const headPos = rig.getHeadWorldPosition(new THREE.Vector3());
  const neckParent = neck.parent;
  if (!neckParent) return;

  const inv = new THREE.Matrix4().copy(neckParent.matrixWorld).invert();
  const localHead = headPos.clone().applyMatrix4(inv);
  const localTarget = targetWorldPos.clone().applyMatrix4(inv);
  const delta = new THREE.Vector3().subVectors(localTarget, localHead);
  if (delta.lengthSq() < 1e-5) return;

  const rawYaw = THREE.MathUtils.clamp(Math.atan2(delta.x, delta.z), -1.31, 1.31);
  const horizDist = Math.sqrt(delta.x * delta.x + delta.z * delta.z);
  const rawPitch = THREE.MathUtils.clamp(-Math.atan2(delta.y, Math.max(0.05, horizDist)), -0.70, 0.78);

  if (rig.skeletonType === 'quadruped') {
    head.rotation.set(-rig.proportions.neckAngle + rawPitch * 0.75, rawYaw * 0.75, 0);
  } else {
    neck.rotation.set(rawPitch * 0.22, rawYaw * 0.25, 0);
    head.rotation.set(rawPitch * 0.58, rawYaw * 0.55, 0);
  }
  applyEyesLookAt(rig, targetWorldPos);
}

// Backwards-compatible alias
export function applyHeadLookAt(rig, targetWorldPos) {
  return applyHeadAndEyesLookAt(rig, targetWorldPos);
}
