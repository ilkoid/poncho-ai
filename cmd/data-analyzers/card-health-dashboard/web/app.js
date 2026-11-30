/* Ранняя диагностика · карточки без заказов: фильтры → KPI → гипотезы →
   таблица. Все данные в #payload; подсветка приходит из payload (hl), JS
   решений не принимает — только красит. Фото: прямые ссылки CDN WB. */
'use strict';

const P = JSON.parse(document.getElementById('payload').textContent);
const M = P.meta, R = P.rows, COLS = P.cols;

const esc = (s) => String(s).replace(/[&<>"']/g, (ch) => (
  { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
const fmtN = (v) => v.toLocaleString('ru-RU');
const ND = '<span class="nd">н/д</span>';

/* сентинел пустых значений фильтров: '' занят как «фильтр выключен» */
const EMPTY = '∅';
const lbl = (v) => (v === EMPTY || v === '' ? '— пусто —' : v); // только подпись опции/чипа

const SIGNAL_RU = { slow_start: 'медленный старт', stall: 'остановка продаж', pre_sales: 'продажи не начались' };

/* метка гипотезы для бара/дропдауна: полный текст — в tooltip; короткая —
   до 64 символов (не до «:» — у веток «видимость: …» префикс совпадает
   и метки становятся неразличимы) */
const hypoLabel = (h) => (h.length <= 64 ? h : h.slice(0, 64).trimEnd() + '…');

/* карточка товара на WB по nmID */
const wbCardURL = (nm) => `https://www.wildberries.ru/catalog/${nm}/detail.aspx`;

const state = {
  cat1: '', subject: '', prio: '', hypo: '', days: '', signal: '', search: '',
  seasons: new Set(),  // выбранные сезоны; пустое множество = все
  avails: new Set(),   // выбранные коды «Доступности»; пустое = все
  factors: new Set(),  // выбранные факторы-проблемы (AND); пустое = все
  funnel: '',          // '' | noopens | nocarts — пресет, где рвётся воронка
  sortKey: null, sortDir: -1, // null = натуральный порядок payload (как xlsx)
};

/* ── значение ячейки для сортировки ── */
function sortVal(key, r) {
  switch (key) {
    case 'num': return 0;
    case 'photo': return 0;
    case 'fastrisk_txt': return r.fastrisk === null ? null : (r.fastrisk ? 1 : 0);
    case 'pchg14': return r.pchg === null ? null : (r.pchg ? 1 : 0);
    case 'oeval14': return r.oeval === null ? null : (r.oeval ? 1 : 0);
    case 'shadow_txt': return r.shadow === null ? null : (r.shadow ? 1 : 0);
    case 'supply_s': return r.supply_s === '' ? null : r.supply_s;
    case 'reliab': return r.reliab_raw === null ? null : (r.reliab_raw === 'ok' ? 1 : 0);
    default: return r[key];
  }
}

/* ── фильтры ── */
function rowsInView() {
  const q = state.search.trim().toLowerCase();
  const out = [];
  for (let i = 0; i < R.length; i++) {
    const r = R[i];
    if (state.cat1 && (state.cat1 === EMPTY ? r.cat1 !== '' : r.cat1 !== state.cat1)) continue;
    if (state.subject && (state.subject === EMPTY ? r.subject !== '' : r.subject !== state.subject)) continue;
    if (state.prio && r.prio !== state.prio) continue;
    if (state.hypo && r.hypo !== state.hypo) continue;
    if (state.signal && r.signal_raw !== state.signal) continue;
    if (state.seasons.size && !state.seasons.has(r.season)) continue;
    if (state.avails.size && !state.avails.has(r.avail_raw)) continue;
    if (state.factors.size && !FACTORS.every((f) => !state.factors.has(f.key) || f.test(r))) continue;
    if (state.funnel === 'noopens' && r.opens !== 0) continue;
    if (state.funnel === 'nocarts' && r.carts !== 0) continue;
    if (state.days !== '') {
      const d = Number(state.days);
      if (state.days === '0') { if (r.days >= 3) continue; } // 0–2
      else if (d === 7) { if (r.days < 7) continue; }        // 7+ без верхней границы
      else if (r.days < d || r.days >= d + 2) continue;       // 3–4 / 5–6
    }
    if (q && !r.article.toLowerCase().includes(q) &&
        !String(r.nm).includes(q) && !r.title.toLowerCase().includes(q) &&
        !r.name_1c.toLowerCase().includes(q)) continue;
    out.push(i);
  }
  if (state.sortKey !== null) {
    const k = state.sortKey, dir = state.sortDir, nat = out.slice();
    out.sort((a, b) => {
      const va = sortVal(k, R[a]), vb = sortVal(k, R[b]);
      if (va === null && vb === null) return 0;
      if (va === null) return 1;  // н/д всегда вниз
      if (vb === null) return -1;
      if (typeof va === 'number' && typeof vb === 'number') return (va - vb) * dir;
      return String(va).localeCompare(String(vb), 'ru') * dir;
    });
    if (k === 'num') return nat; // № — натуральный порядок выборки
  }
  return out;
}

/* ── форматирование ячеек ── */
function pct1(v) { return v === null ? ND : v.toFixed(1); }
function triTxt(v) { return v === null ? ND : (v ? 'да' : ''); }
function intNd(v) { return v === null ? ND : fmtN(v); }
/* цена числом «как отдал WB» (5817.57), без округления и локали — v2.1 */
function priceNd(v) { return v === null ? ND : String(v); }

function cellHTML(key, r, n) {
  const hl = r.hl;
  const w = (cls, html) => `<td class="${cls}">${html}</td>`;
  switch (key) {
    case 'photo':
      // Клик по фото — карточка на WB; наведение — подсказка с идентификацией
      // (категория/предмет/артикул/nmID/сезон/наименование 1С).
      // NB: без loading="lazy" — в IAB-вебвью lazy не активируется и миниатюры
      // молча не грузятся (форс-переприсвоение src лечит); браузер сам
      // распределит лёгкие CDN-запросы.
      return w('ph', `<a href="${wbCardURL(r.nm)}" target="_blank" rel="noopener" title="Карточка на WB (новая вкладка)">${r.photo_tm ? `<img src="${esc(r.photo_tm)}" alt="nm ${r.nm}">` : '<span class="noimg">…</span>'}</a>`);
    case 'num': return w('', String(n));
    case 'cat1': return w('tl', esc(r.cat1) || '—');
    case 'subject': return w('tl', esc(r.subject) || '—');
    case 'article': return w('tl mono', esc(r.article));
    case 'nm': return w('mono', String(r.nm));
    case 'title': {
      const cls = 'tl' + (hl.title === 'bad' ? ' hl-bad' : hl.title === 'warn' ? ' hl-warn' : '');
      return `<td class="${cls}" title="${esc(r.title)}"><span class="nm">${esc(r.title)}</span></td>`;
    }
    case 'season': return w('tl', esc(r.season) || '—');
    case 'start': return w('', r.start === '—' ? ND : esc(r.start));
    case 'anchor': return w('tl', esc(r.anchor));
    case 'days': {
      const cls = hl.days === 7 ? 'hl-d7' : hl.days === 5 ? 'hl-d5' : hl.days === 3 ? 'hl-d3' : '';
      return w(cls, String(r.days));
    }
    case 'signal': return w('tl', esc(r.signal));
    case 'orders': return w('', fmtN(r.orders));
    case 'cancels': return w('', fmtN(r.cancels));
    case 'opens': return w('', fmtN(r.opens));
    case 'carts': return w('', fmtN(r.carts));
    case 'c_oc': return w(hl.c_oc ? 'hl-warn' : '', pct1(r.c_oc));
    case 'c_co': return w(hl.c_co ? 'hl-warn' : '', pct1(r.c_co));
    case 'reliab': return w('', r.reliab === 'низкая' ? '<span class="nd">низкая</span>' : esc(r.reliab));
    case 'buyout': return w(hl.buyout ? 'hl-warn' : '', pct1(r.buyout));
    case 'orders14': return w('', intNd(r.orders14));
    case 'shadow_txt': return w(hl.shadow ? 'hl-bad' : '', r.shadow_txt === 'н/д' ? ND : esc(r.shadow_txt));
    case 'rating': return w('', r.rating === null ? ND : String(Number(r.rating.toFixed(2))));
    case 'feedbacks': return w('', intNd(r.feedbacks));
    case 'questions': return w('', intNd(r.questions));
    case 'name_1c': return w('tl', `<span class="sid">${esc(r.name_1c)}</span>`);
    case 'stock': return w('', intNd(r.stock));
    case 'swb': return w('', intNd(r.swb));
    case 'stotal': return w('', intNd(r.stotal));
    case 'savail': return w(hl.savail ? 'hl-warn' : '', pct1(r.savail));
    case 'supply_d': return w('', r.supply_d === null ? ND : esc(r.supply_d));
    case 'supply_s': return w('tl', r.supply_s === '' ? ND : esc(r.supply_s));
    case 'avail': return w(hl.avail ? 'hl-warn' : 'tl', esc(r.avail) || '—');
    case 'camps': return w(hl.camps ? 'hl-warn' : '', String(r.camps));
    case 'apos': return w('', r.apos === null ? ND : r.apos.toFixed(1));
    case 'rate': return w('', pct1(r.rate));
    case 'daysleft': return w('', pct1(r.daysleft));
    case 'fastrisk_txt': return w(hl.fastrisk ? 'hl-bad' : '', triTxt(r.fastrisk));
    case 'sval_wb': return w(hl.p1 ? 'hl-bad' : '', intNd(r.sval_wb));
    case 'sval': return w('', intNd(r.sval));
    case 'pwb': return w('', priceNd(r.pwb));
    case 'pclub': return w('', priceNd(r.pclub));
    case 'disc': return w('', intNd(r.disc));
    case 'poek': return w('', priceNd(r.poek));
    case 'pchg14': return w('', triTxt(r.pchg));
    case 'oeval14': return w('', triTxt(r.oeval));
    case 'prio': return w('', `<span class="tag ${hl.p1 ? 'p1' : r.prio === 'P3' ? 'p3' : 'p2'}">${esc(r.prio)}</span>`);
    case 'hypo': return w('tl', esc(r.hypo));
    default: return w('', esc(r[key]));
  }
}

/* ── рендер ── */
function renderHeader() {
  const mode = M.slow_only
    ? 'режим slow-start-only (пилот ОЭК): stall не собирается, вырожденные колонки скрыты'
    : 'полный режим: медленный старт + остановка продаж';
  document.getElementById('subtitle').textContent =
    `срез ${M.snapshot_date} · сгенерирован ${M.generated_at} МСК · ${mode}`;
  const b = document.getElementById('db-badge');
  if (M.db === 'wb_data_prod') { b.textContent = 'прод'; b.classList.remove('test'); }
  else { b.textContent = 'тест: ' + M.db; b.classList.add('test'); }
  document.getElementById('p1-th').textContent = fmtN(M.thresholds.p1_stock_value_rub) + ' ₽';
}

function renderChips() {
  const chips = document.getElementById('chips');
  chips.innerHTML = '';
  const mk = (label, val, clear) => {
    if (!val) return;
    const el = document.createElement('span');
    el.className = 'chip';
    el.innerHTML = `${esc(label)}: <b title="${esc(val)}">${esc(val)}</b><button class="x" title="Сбросить">×</button>`;
    el.querySelector('.x').onclick = clear;
    chips.appendChild(el);
  };
  mk('Категория', state.cat1 === EMPTY ? '— без категории —' : state.cat1, () => { state.cat1 = ''; wireSelects(); render(); });
  mk('Предмет', state.subject === EMPTY ? '— без предмета —' : state.subject, () => { state.subject = ''; wireSelects(); render(); });
  mk('Приоритет', state.prio, () => { state.prio = ''; wireSelects(); render(); });
  mk('Гипотеза', state.hypo, () => { state.hypo = ''; wireSelects(); render(); });
  mk('Сигнал', SIGNAL_RU[state.signal] || '', () => { state.signal = ''; wireSelects(); render(); });
  const DAYS_RU = { '0': '0–2 дня', '3': '3–4 дня', '5': '5–6 дней', '7': '7+ дней' };
  mk('Дней без заказов', DAYS_RU[state.days] || '', () => { state.days = ''; syncDaysUI(); render(); });
  for (const s of [...state.seasons].sort((a, b) => a.localeCompare(b, 'ru'))) {
    mk('Сезон', s, () => { state.seasons.delete(s); syncMSelect('season'); render(); });
  }
  for (const a of [...state.avails].sort()) {
    mk('Доступность', a, () => { state.avails.delete(a); syncMSelect('avail'); render(); });
  }
  for (const k of [...state.factors]) {
    const f = FACTORS.find((x) => x.key === k);
    if (f) mk('Фактор', f.label, () => { state.factors.delete(k); syncFactorSelect(); render(); });
  }
  const FUNNEL_RU = { noopens: '0 открытий', nocarts: '0 корзин' };
  mk('Воронка', FUNNEL_RU[state.funnel] || '', () => { state.funnel = ''; syncFunnelUI(); render(); });
  if (state.search.trim()) {
    mk('Поиск', state.search.trim(), () => { state.search = ''; document.getElementById('f-search').value = ''; render(); });
  }
}

function renderKpis(view) {
  let p1 = 0, p2 = 0, p3 = 0, d7 = 0, novis = 0, shadow = 0;
  for (const i of view) {
    const r = R[i];
    if (r.prio === 'P1') p1++; else if (r.prio === 'P2') p2++; else if (r.prio === 'P3') p3++;
    if (r.days >= 7) d7++;
    if (r.opens === 0) novis++;
    if (r.shadow === true) shadow++;
  }
  const el = document.getElementById('kpis');
  const kpi = (cls, l, v, s) => `<div class="kpi ${cls}"><div class="l">${l}</div><div class="v">${v}</div><div class="s">${s}</div></div>`;
  el.innerHTML =
    kpi('hero', 'В выборке', fmtN(view.length), 'из ' + fmtN(M.counts.total) + ' среза') +
    kpi('bad', 'P1', fmtN(p1), 'значимый остаток / критическая ошибка') +
    kpi('', 'P2', fmtN(p2), 'стандартная диагностика') +
    kpi('dim', 'P3', fmtN(p3), 'мало данных — наблюдение') +
    kpi('bad', 'Эскалация 7+', fmtN(d7), 'руководителю ОЭК (п.5)') +
    kpi('warn', 'Не видны', fmtN(novis), 'без открытий за 7 дней') +
    kpi('bad', 'Скрыты WB', fmtN(shadow), 'isShadowed — kill-фактор');
}

function renderHypoBars(view) {
  const counts = new Map();
  for (const i of view) counts.set(R[i].hypo, (counts.get(R[i].hypo) || 0) + 1);
  const list = [...counts.entries()].sort((a, b) => b[1] - a[1]);
  const max = list.length ? list[0][1] : 1;
  const el = document.getElementById('hypo-bars');
  el.innerHTML = '';
  for (const [hypo, n] of list) {
    const short = hypoLabel(hypo);
    const row = document.createElement('div');
    row.className = 'hbar' + (state.hypo === hypo ? ' active' : '');
    row.title = hypo + ' — клик: фильтровать по гипотезе';
    row.innerHTML =
      `<div class="t">${esc(short)}</div>` +
      `<div class="track"><div class="fill" style="width:${Math.max(2, Math.round(100 * n / max))}%"></div></div>` +
      `<div class="n">${fmtN(n)}</div>`;
    row.onclick = () => {
      state.hypo = state.hypo === hypo ? '' : hypo;
      wireSelects(); render();
    };
    el.appendChild(row);
  }
}

function renderTable(view) {
  const thead = document.querySelector('#tbl thead');
  const tbody = document.querySelector('#tbl tbody');
  const firstLeft = ['title', 'anchor', 'signal', 'supply_s', 'avail', 'hypo'];
  thead.innerHTML = '<tr>' + COLS.map((c) => {
    const cls = (firstLeft.includes(c.key) ? 'tl' : '') + (state.sortKey === c.key ? ' sorted' : '');
    const arrow = state.sortKey === c.key ? (state.sortDir < 0 ? ' ↓' : ' ↑') : '';
    return `<th class="${cls}" data-k="${esc(c.key)}" title="${esc(c.h)}${arrow}">${esc(c.h)}${arrow}</th>`;
  }).join('') + '</tr>';
  thead.querySelectorAll('th').forEach((th) => {
    th.onclick = () => {
      const k = th.dataset.k;
      if (k === 'photo') return;
      if (state.sortKey === k) {
        if (state.sortDir < 0) { state.sortDir = 1; } else { state.sortKey = null; state.sortDir = -1; }
      } else { state.sortKey = k; state.sortDir = -1; }
      render();
    };
  });

  const parts = new Array(view.length);
  for (let j = 0; j < view.length; j++) {
    const r = R[view[j]];
    // data-i — индекс строки payload для всплывающей подсказки (идентификация).
    const trCls = r.signal_raw === 'pre_sales' ? ' class="pre"' : '';
    let row = `<tr data-i="${view[j]}"` + trCls + '>';
    for (const c of COLS) row += cellHTML(c.key, r, j + 1);
    parts[j] = row + '</tr>';
  }
  tbody.innerHTML = parts.join('');

  const empty = document.getElementById('tbl-empty');
  if (view.length === 0) {
    empty.hidden = false;
    empty.textContent = 'Под фильтры не попала ни одна карточка.';
  } else {
    empty.hidden = true;
  }
}

function render() {
  const view = rowsInView();
  renderChips();
  renderKpis(view);
  renderHypoBars(view);
  renderTable(view);
}

/* ── наполнение селектов ── */
function fillSelect(id, values, current, title) {
  const el = document.getElementById(id);
  el.innerHTML = '<option value="">' + title + '</option>' +
    values.map(([v, n]) => {
      const val = v === '' ? EMPTY : v; // '' занят «фильтр выключен»
      return `<option value="${esc(val)}"${val === current ? ' selected' : ''}>${esc(lbl(v))} · ${fmtN(n)}</option>`;
    }).join('');
}

function wireSelects() {
  const uniq = (fn) => {
    const m = new Map();
    for (const r of R) { const v = fn(r); m.set(v, (m.get(v) || 0) + 1); }
    return [...m.entries()].sort((a, b) => (a[0] === '' ? 1 : b[0] === '' ? -1 : a[0].localeCompare(b[0], 'ru')));
  };
  fillSelect('f-cat1', uniq((r) => r.cat1), state.cat1, 'Все категории 1С');
  fillSelect('f-subject', uniq((r) => r.subject), state.subject, 'Все предметы WB');
  fillSelect('f-prio', uniq((r) => r.prio), state.prio, 'Все приоритеты');
  const hypoUniq = uniq((r) => r.hypo).sort((a, b) => b[1] - a[1]);
  const hypoEl = document.getElementById('f-hypo');
  hypoEl.innerHTML = '<option value="">Все гипотезы</option>' +
    hypoUniq.map(([v, n]) => `<option value="${esc(v)}"${v === state.hypo ? ' selected' : ''} title="${esc(v)}">${esc(hypoLabel(v))} · ${fmtN(n)}</option>`).join('');

  const sigEl = document.getElementById('f-signal');
  if (M.slow_only) {
    sigEl.hidden = true;
  } else {
    const sigUniq = uniq((r) => r.signal_raw);
    sigEl.innerHTML = '<option value="">Все сигналы</option>' +
      sigUniq.map(([v, n]) => `<option value="${esc(v)}"${v === state.signal ? ' selected' : ''}>${esc(SIGNAL_RU[v] || v)} · ${fmtN(n)}</option>`).join('');
  }
}

function syncDaysUI() {
  document.querySelectorAll('#seg-days button').forEach((b) => {
    b.classList.toggle('active', b.dataset.d === state.days);
  });
}

/* ── события ── */
document.querySelectorAll('#seg-days button').forEach((b) => {
  b.onclick = () => { state.days = b.dataset.d; syncDaysUI(); render(); };
});
document.querySelectorAll('#seg-funnel button').forEach((b) => {
  b.onclick = () => { state.funnel = b.dataset.f; syncFunnelUI(); render(); };
});
document.getElementById('f-search').addEventListener('input', (e) => {
  state.search = e.target.value; render();
});
document.getElementById('f-cat1').addEventListener('change', () => { state.cat1 = document.getElementById('f-cat1').value; render(); });
document.getElementById('f-subject').addEventListener('change', () => { state.subject = document.getElementById('f-subject').value; render(); });
document.getElementById('f-prio').addEventListener('change', () => { state.prio = document.getElementById('f-prio').value; render(); });
document.getElementById('f-hypo').addEventListener('change', () => { state.hypo = document.getElementById('f-hypo').value; render(); });
document.getElementById('f-signal').addEventListener('change', () => { state.signal = document.getElementById('f-signal').value; render(); });

/* ── мультиселекты (xlsx-стиль: кнопка + дропдаун с чекбоксами) ── */
const MSELECTS = {
  season: { btn: 'f-season-btn', pop: 'f-season-pop', all: 'Все сезоны', label: 'Сезоны: ', set: () => state.seasons, values: () => R.map((r) => r.season || '—') },
  avail: { btn: 'f-avail-btn', pop: 'f-avail-pop', all: 'Вся доступность', label: 'Доступность: ', set: () => state.avails, values: () => R.map((r) => r.avail_raw || '—') },
};

/* факторы-проблемы (категория проблемы одним кликом): условия — по существующим
   колонкам payload, новых расчётов нет. v2.0: фото/ряд WB-1С/видео ушли из
   рендера источника — факторы по ним убраны вместе с колонками */
const FACTORS = [
  { key: 'nocamps', label: 'нет кампаний', test: (r) => r.camps === 0 },
  { key: 'shadow', label: 'скрыта WB', test: (r) => r.shadow === true },
  { key: 'nofb', label: 'без отзывов', test: (r) => r.feedbacks === 0 },
];

function wireMSelect(key) {
  const conf = MSELECTS[key];
  const box = document.getElementById(conf.btn).parentElement;
  const pop = document.getElementById(conf.pop);
  document.getElementById(conf.btn).onclick = (e) => {
    e.stopPropagation();
    document.querySelectorAll('.mselect.open').forEach((m) => { if (m !== box) m.classList.remove('open'); });
    box.classList.toggle('open');
  };
  pop.addEventListener('click', (e) => e.stopPropagation());
  document.addEventListener('click', () => box.classList.remove('open'));
}

function syncMSelect(key) {
  const conf = MSELECTS[key];
  const set = conf.set();
  const counts = new Map();
  for (const v of conf.values()) counts.set(v, (counts.get(v) || 0) + 1);
  const list = [...counts.entries()].sort((a, b) => (a[0] === '—' ? 1 : b[0] === '—' ? -1 : a[0].localeCompare(b[0], 'ru')));
  const pop = document.getElementById(conf.pop);
  pop.innerHTML = `<button type="button" class="msel-all">${conf.all}</button>` +
    list.map(([v, n]) => `<label class="msel-item"><input type="checkbox" value="${esc(v)}"${set.has(v) ? ' checked' : ''}>` +
      `<span>${esc(v)}</span><span class="cnt">${fmtN(n)}</span></label>`).join('');
  pop.querySelector('.msel-all').onclick = () => { set.clear(); syncMSelect(key); render(); };
  pop.querySelectorAll('input').forEach((cb) => {
    cb.onchange = () => {
      if (cb.checked) set.add(cb.value); else set.delete(cb.value);
      syncMSelect(key); render();
    };
  });
  const btn = document.getElementById(conf.btn);
  btn.textContent = set.size === 0 ? conf.all : conf.label + set.size;
  btn.classList.toggle('active', set.size > 0);
}

function wireFactorSelect() {
  const box = document.getElementById('f-factor-btn').parentElement;
  const pop = document.getElementById('f-factor-pop');
  document.getElementById('f-factor-btn').onclick = (e) => {
    e.stopPropagation();
    document.querySelectorAll('.mselect.open').forEach((m) => { if (m !== box) m.classList.remove('open'); });
    box.classList.toggle('open');
  };
  pop.addEventListener('click', (e) => e.stopPropagation());
  document.addEventListener('click', () => box.classList.remove('open'));
}

function syncFactorSelect() {
  const pop = document.getElementById('f-factor-pop');
  pop.innerHTML = `<button type="button" class="msel-all">Все карточки</button>` +
    FACTORS.map((f) => {
      const n = R.filter(f.test).length;
      return `<label class="msel-item"><input type="checkbox" value="${f.key}"${state.factors.has(f.key) ? ' checked' : ''}>` +
        `<span>${esc(f.label)}</span><span class="cnt">${fmtN(n)}</span></label>`;
    }).join('');
  pop.querySelector('.msel-all').onclick = () => { state.factors.clear(); syncFactorSelect(); render(); };
  pop.querySelectorAll('input').forEach((cb) => {
    cb.onchange = () => {
      if (cb.checked) state.factors.add(cb.value); else state.factors.delete(cb.value);
      syncFactorSelect(); render();
    };
  });
  const btn = document.getElementById('f-factor-btn');
  btn.textContent = state.factors.size === 0 ? 'Все факторы' : 'Факторы: ' + state.factors.size;
  btn.classList.toggle('active', state.factors.size > 0);
}

function syncFunnelUI() {
  document.querySelectorAll('#seg-funnel button').forEach((b) => {
    b.classList.toggle('active', b.dataset.f === state.funnel);
  });
}

/* ── всплывающая подсказка: наведение на фото → полная справка строки ── */
const rowtip = document.getElementById('rowtip');
let tipRow = -1;

function tipRow3(rows) {
  return rows.map(([label, v]) =>
    `<div class="rt-kv"><span class="rt-k">${esc(label)}</span><span class="rt-v">${v}</span></div>`).join('');
}
function tipSection(title, rows) {
  return `<div class="rt-sec">${esc(title)}</div>` + tipRow3(rows.filter(([, v]) => v !== null));
}

function tipHTML(r) {
  const n = (v) => (v === null || v === undefined) ? null : fmtN(v);
  // цены — числом как отдал WB (не форматировать)
  const p = (v) => (v === null || v === undefined) ? null : String(v);
  return `<a class="rt-link" href="${wbCardURL(r.nm)}" target="_blank" rel="noopener">открыть карточку на WB ↗</a>` +
    tipSection('Идентификация', [
      ['Категория 1С', esc(r.cat1 || '—')],
      ['Предмет WB', esc(r.subject || '—')],
      ['Артикул', esc(r.article)],
      ['nmID', String(r.nm)],
      ['Сезон 1С', esc(r.season || '—')],
      ['Наименование 1С', esc(r.name_1c || '—')],
    ]) +
    tipSection('Продажи', [
      ['Начало продаж', esc(r.start)],
      ['Остаток WB, шт', n(r.stock)],
      ['Открытия 7д', n(r.opens)],
      ['Корзины 7д', n(r.carts)],
      ['Заказов всего', n(r.orders)],
      ['Отменённых заказов', n(r.cancels)],
    ]) +
    tipSection('Цены', [
      ['Цена WB, ₽', p(r.pwb)],
      ['Цена Клуб WB, ₽', p(r.pclub)],
      ['Скидка, %', n(r.disc)],
      ['Цена ОЭК, ₽', p(r.poek)],
      ['Цена WB менялась 14д', r.pchg === null ? null : (r.pchg ? 'да' : 'нет')],
      ['Переоценка ОЭК 14д', r.oeval === null ? null : (r.oeval ? 'да' : 'нет')],
    ]) +
    tipSection('Промо и поиск', [
      ['Кампаний', n(r.camps)],
      ['Показы кампаний 7д', n(r.promo_views)],
      ['Видимость в поиске', r.svis === null ? null : (r.svis * 100).toFixed(1) + '%'],
      ['Кластеров в топ-100', n(r.stop100)],
      ['Средняя позиция', r.spos === null ? null : r.spos.toFixed(1)],
    ]);
}

function moveTip(e) {
  const pad = 14;
  let x = e.clientX + pad, y = e.clientY + pad;
  const rect = rowtip.getBoundingClientRect();
  if (x + rect.width > window.innerWidth - 8) x = e.clientX - rect.width - pad;
  if (y + rect.height > window.innerHeight - 8) y = e.clientY - rect.height - pad;
  rowtip.style.left = x + 'px';
  rowtip.style.top = y + 'px';
}

document.getElementById('tbl').addEventListener('mouseover', (e) => {
  const td = e.target.closest('td.ph');
  if (!td) return;
  const tr = td.closest('tr');
  const i = Number(tr.dataset.i);
  if (tipRow !== i) {
    tipRow = i;
    rowtip.innerHTML = tipHTML(R[i]);
    rowtip.hidden = false;
  }
  moveTip(e);
});
document.getElementById('tbl').addEventListener('mousemove', (e) => {
  if (!rowtip.hidden) moveTip(e);
});
document.getElementById('tbl').addEventListener('mouseout', (e) => {
  if (e.target.closest('td.ph') && !e.relatedTarget?.closest?.('td.ph')) {
    rowtip.hidden = true; tipRow = -1;
  }
});

/* глоссарий: панель + Esc */
const gPanel = document.getElementById('glossary');
const gBack = document.getElementById('glossary-back');
const gOpen = (open) => { gPanel.classList.toggle('open', open); gBack.classList.toggle('open', open); };
document.getElementById('glossary-btn').onclick = () => gOpen(true);
document.getElementById('glossary-close').onclick = () => gOpen(false);
gBack.onclick = () => gOpen(false);
document.addEventListener('keydown', (e) => { if (e.key === 'Escape') gOpen(false); });

/* ── старт ── */
renderHeader();
wireSelects();
syncDaysUI();
syncFunnelUI();
wireMSelect('season');
wireMSelect('avail');
wireFactorSelect();
syncMSelect('season');
syncMSelect('avail');
syncFactorSelect();
render();
