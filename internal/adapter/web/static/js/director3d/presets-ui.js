import { BIPED_POSES_3D, QUADRUPED_POSES_3D } from './poses3d.js';

export const AGE_GROUP_LABELS = {
  kids: 'child',
  young: 'young adult',
  adult: 'adult',
  senior: 'senior elderly',
};

export function inferAgeGroup(el) {
  if (!el) return 'adult';
  const g = String(el.ageGroup || '').toLowerCase().trim();
  if (AGE_GROUP_LABELS[g]) return g;
  const ageStr = String(el.age || '').toLowerCase();
  if (ageStr.includes('kid') || ageStr.includes('child') || ageStr.includes('8yo') || ageStr.includes('10yo')) return 'kids';
  if (ageStr.includes('teen') || ageStr.includes('young') || ageStr.includes('13yo') || ageStr.includes('20s') || ageStr.includes('22yo')) return 'young';
  if (ageStr.includes('senior') || ageStr.includes('elder') || ageStr.includes('68yo') || ageStr.includes('70s') || ageStr.includes('old')) return 'senior';
  return 'adult';
}

const KIDS_CLOTHING_POOL = [
  'casual graphic t-shirt, denim jeans, and colorful sneakers',
  'cozy knit sweater over denim overalls with canvas shoes',
  'bright hooded sweatshirt, jogger pants, and playful sneakers',
  'neat school uniform shirt, pleated shorts or skirt, and knee socks',
  'yellow waterproof raincoat, rain boots, and striped tee',
  'colorful summer t-shirt, denim shorts, and sporty sneakers',
  'soft plaid flannel shirt over a white tee with cargo pants',
  'whimsical fantasy adventurer tunic with leather satchel and boots',
];

const SENIOR_CLOTHING_POOL = [
  'tweed blazer with elbow patches over a buttoned knit cardigan, collared shirt, and pressed corduroy trousers',
  'heavy winter wool trench coat, knitted turtleneck, and leather boots',
  'classic knitted cardigan over a crisp button-down shirt and tailored slacks',
  'breezy summer linen button-down shirt, classic trousers, and loafers',
  'timeless tailored three-piece suit with silk tie and polished oxfords',
  'cozy cashmere shawl collar sweater, dark trousers, and walking shoes',
];

const SENIOR_HAIR_POOL = [
  'silver gray neat side-parted hair',
  'distinguished salt-and-pepper short textured hair',
  'soft white silver hair pulled back in a tidy low bun',
  'natural graying wavy shoulder-length hair',
  'receding silver hair with warm gentle smile lines',
];

const KIDS_ANATOMY_POOL = [
  'youthful bright eyes, rosy freckled cheeks, cheerful childlike features',
  'East Asian heritage, bright expressive dark eyes, smooth youthful skin',
  'African heritage, warm melanin complexion, lively bright smile',
  'Hispanic Latino heritage, sun-kissed warm complexion, expressive dark eyes',
  'fair skin with light freckles across nose, lively youthful energy',
];

const SENIOR_ANATOMY_POOL = [
  'distinguished elderly features, warm laugh lines, silver stubble, gentle eyes',
  'weathered wise senior face with graceful wrinkles and calm expression',
  'mature silver-haired complexion with expressive kind eyes and poised bearing',
];

function filterByGenderAndAge(field, items, el) {
  if (!el || el.type !== 'character' || el.skeletonType === 'quadruped') return items;
  const ageGroup = inferAgeGroup(el);
  const gender = String(el.gender || 'male').toLowerCase();

  if (field === 'clothing') {
    if (ageGroup === 'kids') return KIDS_CLOTHING_POOL;
    if (ageGroup === 'senior') {
      return gender === 'female'
        ? [...SENIOR_CLOTHING_POOL, 'elegant modest wool coat over a midi dress and classic low-heel pumps', 'classic embroidered blouse, tailored skirt, and soft cardigan']
        : SENIOR_CLOTHING_POOL;
    }
    const filtered = items.filter((val) => {
      const l = val.toLowerCase();
      if (gender === 'male') {
        return !/sundress|gown|miniskirt|pencil skirt|tennis skirt|women's|blouse|fishnet|daisy dukes|crop top|crop baby/.test(l);
      }
      if (gender === 'female') {
        return !/gentleman|three-piece bespoke executive suit/.test(l);
      }
      return true;
    });
    if (ageGroup === 'young') {
      const youngBias = filtered.filter((val) => !/elderly|senior|tweed blazer|victorian/.test(val.toLowerCase()));
      return youngBias.length ? youngBias : filtered;
    }
    return filtered.length ? filtered : items;
  }

  if (field === 'hair') {
    if (ageGroup === 'senior') return SENIOR_HAIR_POOL;
    const filtered = items.filter((val) => {
      const l = val.toLowerCase();
      if (ageGroup === 'kids' && /bald|gentleman|pompadour|slicked back/.test(l)) return false;
      if (gender === 'male' && /pigtails|ballerina|double ponytail|double afro puffs|space buns|pixie/.test(l)) return false;
      if (gender === 'female' && /gentleman|military high and tight/.test(l)) return false;
      return true;
    });
    return filtered.length ? filtered : items;
  }

  if (field === 'anatomy') {
    if (ageGroup === 'kids') return KIDS_ANATOMY_POOL;
    if (ageGroup === 'senior') return SENIOR_ANATOMY_POOL;
    const filtered = items.filter((val) => {
      const l = val.toLowerCase();
      if (ageGroup === 'young' && /elderly|senior|40s|wrinkles|silver stubble/.test(l)) return false;
      if (gender === 'male' && /feminine|hourglass|curvy/.test(l)) return false;
      if (gender === 'female' && /beard|mustache|clean-shaven|chiseled/.test(l)) return false;
      if (/young child|cute playful child/.test(l)) return false;
      return true;
    });
    return filtered.length ? filtered : items;
  }

  return items;
}

export const STATURE_PRESETS = {
  dwarf: { label: 'Dwarf / Gnome', cm: 115 },
  child: { label: 'Child', cm: 120 },
  short: { label: 'Short', cm: 155 },
  average: { label: 'Average', cm: 175 },
  tall: { label: 'Tall', cm: 195 },
  giant: { label: 'Giant', cm: 235 },
};

export const SPECIES_PRESETS = {
  cat: { label: 'Cat', cm: 38 },
  dog: { label: 'Dog', cm: 75 },
  wolf: { label: 'Wolf', cm: 85 },
  lion: { label: 'Lion', cm: 110 },
  bear: { label: 'Bear', cm: 130 },
  stag: { label: 'Stag', cm: 145 },
  horse: { label: 'Horse', cm: 165 },
  dragon: { label: 'Dragon', cm: 260 },
};

export const PROP_CATEGORY_META = {
  vehicle: {
    label: 'Vehicle / Mount',
    shortLabel: 'Vehicle',
    placeholder: 'e.g. stagecoach, vintage car, carriage, starfighter...',
    examples: ['vintage car', 'stagecoach', 'carriage', 'truck'],
  },
  architecture: {
    label: 'Architecture / Structure',
    shortLabel: 'Architecture',
    placeholder: 'e.g. doorway, archway, window, stairs, pillar...',
    examples: ['doorway', 'window', 'stairs', 'pillar'],
  },
  furniture: {
    label: 'Furniture / Seat',
    shortLabel: 'Furniture',
    placeholder: 'e.g. seat block, sofa, chair, table, bed, bench...',
    examples: ['seat block', 'sofa', 'chair', 'table', 'bed'],
  },
  nature: {
    label: 'Nature / Terrain',
    shortLabel: 'Nature',
    placeholder: 'e.g. tree, boulder, rock, bush...',
    examples: ['tree', 'boulder', 'rock', 'bush'],
  },
  object: {
    label: 'Object / Item',
    shortLabel: 'Object',
    placeholder: 'e.g. streetlamp, portal, pedestal, chest...',
    examples: ['streetlamp', 'portal', 'crate', 'pedestal'],
  },
  marker: {
    label: 'Body Feature',
    shortLabel: 'Feature',
    placeholder: 'e.g. cybernetic arm, facial scar, glowing tattoo...',
    examples: ['robotic arm', 'facial scar', 'glowing tattoo', 'bandaged knee'],
  },
};

function randPick(arr) {
  if (!arr || !arr.length) return '';
  return arr[Math.floor(Math.random() * arr.length)];
}

function readCategoriesFromSelect(selectId) {
  const sel = document.getElementById(selectId);
  if (!sel) return {};
  const cats = {};
  const groups = sel.querySelectorAll('optgroup');
  if (groups.length > 0) {
    groups.forEach((grp) => {
      const label = grp.label || 'Options';
      const items = [];
      grp.querySelectorAll('option').forEach((opt) => {
        if (!opt.value) return;
        items.push({ label: opt.textContent.trim(), value: opt.value, desc: opt.value });
      });
      if (items.length) cats[label] = items;
    });
  } else {
    const items = [];
    sel.querySelectorAll('option').forEach((opt) => {
      if (!opt.value) return;
      items.push({ label: opt.textContent.trim(), value: opt.value, desc: opt.value });
    });
    if (items.length) cats.Presets = items;
  }
  return cats;
}

function buildPoseCategories(isQuadruped) {
  const cats = {};
  const source = isQuadruped ? QUADRUPED_POSES_3D : BIPED_POSES_3D;
  Object.entries(source).forEach(([name, def]) => {
    const cat = def.category || (isQuadruped ? 'Quadruped' : 'Poses');
    if (!cats[cat]) cats[cat] = [];
    cats[cat].push({ label: name, value: name, desc: `${cat} 3D pose` });
  });
  return cats;
}

export function initPresetsUI(deps) {
  const {
    getState,
    getSelectedElement,
    applyPoseByName,
    onEnvironmentChanged,
    onCharacterFieldChanged,
    showToast,
  } = deps;

  const popover = document.getElementById('presetDropdownPopover');
  const titleEl = document.getElementById('popoverTitle');
  const searchEl = document.getElementById('popoverSearchInput');
  const bodyEl = document.getElementById('popoverItemsBody');
  const closeBtn = document.getElementById('popoverCloseBtn');
  const clearBtn = document.getElementById('popoverClearBtn');
  let activeConfig = null;

  function getConfig(target) {
    const el = getSelectedElement();
    const isQuad = el && (el.skeletonType === 'quadruped' || el.subtype === 'quadruped');
    const map = {
      environment: { title: 'Environment & Setting', inputId: 'sceneEnvironmentInput', selectId: 'sceneEnvironmentSelect', field: 'environment', isEnv: true },
      timeOfDay: { title: 'Time of Day & Lighting', inputId: 'sceneTimeOfDayInput', selectId: 'sceneTimeOfDaySelect', field: 'timeOfDay', isEnv: true },
      pose: { title: isQuad ? 'Quadruped 3D Poses' : 'Biped 3D Poses', inputId: 'charPoseInput', field: 'poseName', isPose: true, isQuad },
      anatomy: { title: 'Anatomy & Body', inputId: 'charAnatomyInput', selectId: 'charAnatomySelect', field: 'anatomy' },
      expression: { title: 'Expression & Mood', inputId: 'charExpressionInput', selectId: 'charExpressionSelect', field: 'expression' },
      hair: { title: 'Hairstyle & Color', inputId: 'charHairInput', selectId: 'charHairSelect', field: 'hair' },
      clothing: { title: 'Clothing & Outfit', inputId: 'charClothingInput', selectId: 'charClothingSelect', field: 'clothing' },
      details: { title: 'Accessories & Gear', inputId: 'charDetailsInput', selectId: 'charDetailsSelect', field: 'details' },
    };
    const cfg = map[target];
    if (!cfg) return null;
    cfg.categories = cfg.isPose ? buildPoseCategories(cfg.isQuad) : readCategoriesFromSelect(cfg.selectId);
    return cfg;
  }

  function applyValue(cfg, val, append = false) {
    if (!cfg) return;
    if (cfg.isEnv) {
      const st = getState();
      const input = document.getElementById(cfg.inputId);
      const next = append && st[cfg.field] && val ? `${st[cfg.field]}, ${val}` : val;
      st[cfg.field] = next;
      if (input) input.value = next;
      onEnvironmentChanged();
      return;
    }
    const el = getSelectedElement();
    if (!el) return;
    if (cfg.isPose) {
      if (val) applyPoseByName(val);
      const input = document.getElementById(cfg.inputId);
      if (input) input.value = val;
      el.poseName = val;
      onCharacterFieldChanged();
      return;
    }
    const input = document.getElementById(cfg.inputId);
    const next = append && el[cfg.field] && val ? `${el[cfg.field]}, ${val}` : val;
    el[cfg.field] = next;
    if (input) input.value = next;
    onCharacterFieldChanged();
  }

  function renderItems(cfg, query = '') {
    if (!bodyEl || !cfg) return;
    const q = query.trim().toLowerCase();
    bodyEl.innerHTML = '';
    let count = 0;

    Object.entries(cfg.categories || {}).forEach(([catName, items]) => {
      const filtered = items.filter((it) => {
        if (!q) return true;
        return it.label.toLowerCase().includes(q) || it.value.toLowerCase().includes(q) || catName.toLowerCase().includes(q);
      });
      if (!filtered.length) return;
      count += filtered.length;

      const header = document.createElement('div');
      header.className = 'popover-category-header';
      header.textContent = catName;
      bodyEl.appendChild(header);

      filtered.forEach((item) => {
        const row = document.createElement('div');
        row.className = 'popover-item';
        const main = document.createElement('div');
        main.className = 'popover-item-main';
        const lbl = document.createElement('div');
        lbl.className = 'popover-item-label';
        lbl.textContent = item.label;
        main.appendChild(lbl);
        if (item.desc && item.desc !== item.label) {
          const desc = document.createElement('div');
          desc.className = 'popover-item-desc';
          desc.textContent = item.desc;
          main.appendChild(desc);
        }
        main.addEventListener('click', () => {
          applyValue(cfg, item.value, false);
          closePopover();
        });
        row.appendChild(main);

        if (!cfg.isPose) {
          const addBtn = document.createElement('button');
          addBtn.type = 'button';
          addBtn.className = 'popover-add-btn';
          addBtn.textContent = '+ Add';
          addBtn.addEventListener('click', (e) => {
            e.stopPropagation();
            applyValue(cfg, item.value, true);
          });
          row.appendChild(addBtn);
        }
        bodyEl.appendChild(row);
      });
    });

    if (!count) {
      const empty = document.createElement('div');
      empty.style.cssText = 'padding:18px;text-align:center;color:var(--text-muted);font-size:11px;';
      empty.textContent = 'No matching presets.';
      bodyEl.appendChild(empty);
    }
  }

  function closePopover() {
    if (popover) popover.style.display = 'none';
    document.querySelectorAll('.preset-pill-btn').forEach((b) => b.classList.remove('active'));
    activeConfig = null;
  }

  function openPopover(btn, target) {
    if (!popover) return;
    const cfg = getConfig(target);
    if (!cfg) return;
    activeConfig = cfg;
    if (titleEl) titleEl.textContent = `✦ ${cfg.title}`;
    if (searchEl) searchEl.value = '';
    renderItems(cfg, '');

    const rect = btn.getBoundingClientRect();
    popover.style.display = 'flex';
    const popW = Math.min(360, window.innerWidth - 20);
    popover.style.width = `${popW}px`;
    const left = Math.max(10, Math.min(window.innerWidth - popW - 10, rect.right - popW));
    const top = Math.min(window.innerHeight - 340, rect.bottom + 6);
    popover.style.left = `${left}px`;
    popover.style.top = `${Math.max(10, top)}px`;

    document.querySelectorAll('.preset-pill-btn').forEach((b) => b.classList.remove('active'));
    btn.classList.add('active');
    setTimeout(() => searchEl?.focus(), 20);
  }

  document.querySelectorAll('.preset-pill-btn[data-preset-target]').forEach((btn) => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      openPopover(btn, btn.getAttribute('data-preset-target'));
    });
  });

  if (searchEl) {
    searchEl.addEventListener('input', () => {
      if (activeConfig) renderItems(activeConfig, searchEl.value);
    });
  }
  closeBtn?.addEventListener('click', closePopover);
  clearBtn?.addEventListener('click', () => {
    if (activeConfig) applyValue(activeConfig, '', false);
    closePopover();
  });
  document.addEventListener('click', (e) => {
    if (!popover || popover.style.display === 'none') return;
    if (!popover.contains(e.target) && !e.target.closest('.preset-pill-btn')) {
      closePopover();
    }
  });

  function randomValueFromTarget(target) {
    const cfg = getConfig(target);
    if (!cfg) return;
    let all = Object.values(cfg.categories || {}).flat().map((i) => i.value).filter(Boolean);
    all = filterByGenderAndAge(target, all, getSelectedElement());
    if (!all.length) return;
    const picked = randPick(all);
    applyValue(cfg, picked, false);
    showToast?.(`🎲 ${cfg.title}: ${picked.slice(0, 32)}`, 'success');
  }

  document.querySelectorAll('.field-random-btn[data-random-target]').forEach((btn) => {
    btn.addEventListener('click', () => randomValueFromTarget(btn.getAttribute('data-random-target')));
  });

  function randomizeEnvironment() {
    const envCfg = getConfig('environment');
    const timeCfg = getConfig('timeOfDay');
    if (envCfg) {
      const envPool = Object.values(envCfg.categories || {}).flat().map((i) => i.value);
      if (envPool.length) applyValue(envCfg, randPick(envPool), false);
    }
    if (timeCfg) {
      const timePool = Object.values(timeCfg.categories || {}).flat().map((i) => i.value);
      if (timePool.length) applyValue(timeCfg, randPick(timePool), false);
    }
    showToast?.('🎲 Randomized environment & lighting', 'success');
  }

  function randomizeCharacter() {
    const el = getSelectedElement();
    if (!el || el.type !== 'character') {
      showToast?.('Select a character first.', 'info');
      return;
    }
    ['anatomy', 'expression', 'hair', 'clothing', 'details'].forEach((field) => {
      const cfg = getConfig(field);
      let pool = Object.values(cfg?.categories || {}).flat().map((i) => i.value);
      pool = filterByGenderAndAge(field, pool, el);
      if (pool.length) applyValue(cfg, randPick(pool), false);
    });
    const ag = inferAgeGroup(el);
    showToast?.(`🎲 Randomized ${el.gender || 'person'} / ${ag} look`, 'success');
  }

  // Time-of-day quick preset chips
  document.querySelectorAll('.time-preset-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const val = btn.getAttribute('data-time') || '';
      const st = getState();
      st.timeOfDay = val;
      const inEl = document.getElementById('sceneTimeOfDayInput');
      if (inEl) inEl.value = val;
      onEnvironmentChanged();
    });
  });

  return {
    randomizeEnvironment,
    randomizeCharacter,
    closePopover,
  };
}
