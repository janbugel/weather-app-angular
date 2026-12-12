// Weatherbench front end: reads data/benchmark.json (written by the Go
// collector) and renders it. No framework, no build step.
'use strict';

const $ = (sel) => document.querySelector(sel);
const COLORS = ['--s1', '--s2', '--s3', '--s4'];
const state = { data: null, lead: null, sort: { key: 'mae', dir: 1 }, station: null };

function el(tag, props = {}, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (k === 'class') n.className = v;
    else if (k === 'style') n.style.cssText = v;
    else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (v !== null && v !== undefined && v !== false) n.setAttribute(k, v);
  }
  for (const kid of kids.flat()) if (kid !== null && kid !== undefined && kid !== false) n.append(kid);
  return n;
}
const svg = (tag, attrs = {}, text) => {
  const n = document.createElementNS('http://www.w3.org/2000/svg', tag);
  for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
  if (text !== undefined) n.textContent = text;
  return n;
};

const has = (v) => v !== null && v !== undefined;
const num = (v, digits = 1) => (has(v) ? v.toFixed(digits) : '–');
const signed = (v, digits = 1) => (has(v) ? (v > 0 ? '+' : v < 0 ? '−' : '') + Math.abs(v).toFixed(digits) : '–');
const count = (v) => v.toLocaleString('en');
const leadName = (h) => (h === 0 ? 'Now' : h + ' h');
const color = (i) => `var(${COLORS[i % COLORS.length]})`;
const swatch = (i) => el('span', { class: 'swatch', style: `background:${color(i)}` });

function ago(unix) {
  const mins = Math.round((Date.now() / 1000 - unix) / 60);
  if (mins < 1) return 'just now';
  if (mins < 60) return `${mins} min ago`;
  if (mins < 48 * 60) return `${Math.round(mins / 60)} h ago`;
  return `${Math.round(mins / 1440)} days ago`;
}

/* ---------- tooltip ---------- */
const tip = $('#tip');
function showTip(x, y, title, rows) {
  tip.replaceChildren(el('b', {}, title), ...rows.map((r) => el('div', {}, has(r.i) ? swatch(r.i) : null, el('span', {}, r.label), el('span', {}, r.value))));
  tip.hidden = false;
  const w = tip.offsetWidth, h = tip.offsetHeight;
  tip.style.left = Math.max(8, Math.min(x + 14, innerWidth - w - 8)) + 'px';
  tip.style.top = Math.max(8, y - h - 12) + 'px';
}
const hideTip = () => { tip.hidden = true; };

/* ---------- line chart ---------- */
// series: [{ name, i (colour index), values: [number|null] }], xs: numeric x per index.
function lineChart(host, { xs, series, xTicks, xLabel, yUnit, tipTitle }) {
  host.replaceChildren();
  const W = host.clientWidth || 640, H = 230, m = { l: 38, r: 12, t: 10, b: 26 };
  const all = series.flatMap((s) => s.values.filter(has));
  if (!all.length) { host.append(el('p', { class: 'note' }, 'Nothing to plot yet.')); return; }
  let lo = Math.min(...all), hi = Math.max(...all);
  if (hi - lo < 2) { hi += 1; lo -= 1; }
  const step = [0.5, 1, 2, 5, 10, 20].find((s) => (hi - lo) / s <= 5) || 50;
  lo = Math.floor(lo / step) * step; hi = Math.ceil(hi / step) * step;
  const x = (v) => m.l + ((v - xs[0]) / (xs[xs.length - 1] - xs[0] || 1)) * (W - m.l - m.r);
  const y = (v) => m.t + (1 - (v - lo) / (hi - lo)) * (H - m.t - m.b);

  const root = svg('svg', { viewBox: `0 0 ${W} ${H}`, height: H, role: 'img', 'aria-label': tipTitle ? 'Line chart' : '' });
  for (let v = lo; v <= hi + 1e-9; v += step) {
    root.append(svg('line', { class: 'grid', x1: m.l, x2: W - m.r, y1: y(v), y2: y(v) }));
    root.append(svg('text', { x: m.l - 6, y: y(v) + 4, 'text-anchor': 'end' }, `${+v.toFixed(1)}${yUnit}`));
  }
  for (const t of xTicks) {
    const edge = t === xs[xs.length - 1] ? 'end' : t === xs[0] ? 'start' : 'middle';
    root.append(svg('text', { x: x(t), y: H - 8, 'text-anchor': edge }, xLabel(t)));
  }

  for (const s of series) {
    let d = '', pen = false;
    s.values.forEach((v, k) => {
      if (!has(v)) { pen = false; return; }
      d += `${pen ? 'L' : 'M'}${x(xs[k]).toFixed(1)} ${y(v).toFixed(1)}`;
      pen = true;
    });
    root.append(svg('path', { d, fill: 'none', stroke: color(s.i), 'stroke-width': 2, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' }));
    // A lone point has no line to show it; mark it.
    if (s.values.filter(has).length === 1) {
      const k = s.values.findIndex(has);
      root.append(svg('circle', { class: 'dot', cx: x(xs[k]), cy: y(s.values[k]), r: 4, fill: color(s.i) }));
    }
  }

  const cross = svg('line', { class: 'cross', y1: m.t, y2: H - m.b, visibility: 'hidden' });
  const dots = series.map((s) => svg('circle', { class: 'dot', r: 4, fill: color(s.i), visibility: 'hidden' }));
  root.append(cross, ...dots);
  const move = (ev) => {
    const box = root.getBoundingClientRect();
    const px = ((ev.clientX - box.left) / box.width) * W;
    let k = 0;
    xs.forEach((v, j) => { if (Math.abs(x(v) - px) < Math.abs(x(xs[k]) - px)) k = j; });
    cross.setAttribute('x1', x(xs[k])); cross.setAttribute('x2', x(xs[k])); cross.setAttribute('visibility', 'visible');
    series.forEach((s, j) => {
      const v = s.values[k];
      dots[j].setAttribute('visibility', has(v) ? 'visible' : 'hidden');
      if (has(v)) { dots[j].setAttribute('cx', x(xs[k])); dots[j].setAttribute('cy', y(v)); }
    });
    const rows = series.filter((s) => has(s.values[k])).map((s) => ({ i: s.i, label: s.name, value: `${num(s.values[k])}${yUnit}` }));
    showTip(ev.clientX, box.top + m.t + 30, tipTitle(xs[k]), rows.sort((a, b) => parseFloat(b.value) - parseFloat(a.value)));
  };
  const leave = () => { hideTip(); cross.setAttribute('visibility', 'hidden'); dots.forEach((d) => d.setAttribute('visibility', 'hidden')); };
  root.addEventListener('pointermove', move);
  root.addEventListener('pointerdown', move);
  root.addEventListener('pointerleave', leave);
  host.append(root);
}

const legend = (host, items) => host.replaceChildren(...items.map((p) => el('span', {}, swatch(p.i), p.name)));

/* ---------- sections ---------- */
function renderHeader(d) {
  $('#updated').textContent = `Updated ${ago(d.generatedAt)} · ${new Date(d.generatedAt * 1000).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })}`;
  const days = Math.max(1, Math.ceil((d.generatedAt - d.started) / 86400));
  const stat = (v, label) => el('div', { class: 'stat' }, el('b', {}, v), el('span', {}, label));
  $('#stats').replaceChildren(
    stat(count(d.scored), 'forecasts scored'),
    stat(count(d.pending), 'awaiting their moment'),
    stat(String(d.providers.length), 'providers'),
    stat(String(d.stations.length), 'airports'),
    stat(String(Math.min(days, d.windowDays)), days === 1 ? 'day of data' : 'days of data'),
  );
  $('#window').textContent = d.windowDays;
}

function sortable(label, key, sub) {
  const active = state.sort.key === key;
  const btn = el('button', { type: 'button', 'aria-sort': active ? (state.sort.dir > 0 ? 'ascending' : 'descending') : null,
    onclick: () => { state.sort = { key, dir: active ? -state.sort.dir : 1 }; renderAccuracy(state.data); } }, label);
  return el('th', {}, btn, sub ? el('span', { class: 'sub' }, sub) : null);
}

function renderAccuracy(d) {
  const lead = String(state.lead);
  $('#leads').replaceChildren(...d.leads.map((h) => {
    const any = d.providers.some((p) => p.leads[h]);
    return el('button', { type: 'button', class: any ? '' : 'none', 'aria-pressed': String(h === state.lead),
      onclick: () => { state.lead = h; renderAccuracy(d); } }, leadName(h));
  }));

  const rows = d.providers.map((p, i) => ({ p, i, s: p.leads[lead] }));
  const scored = rows.filter((r) => r.s);
  const what = state.lead === 0 ? "each provider's reading of the present" : `forecasts made ${state.lead} hours ahead`;
  const waiting = state.lead === 0
    ? 'No readings have been checked yet. The first are scored about an hour after they are collected.'
    : `No ${state.lead}-hour forecasts have come due yet. A new batch is issued every six hours and scored ${state.lead} hours later.`;
  $('#accuracy-note').textContent = scored.length
    ? `How far ${what} landed from the airport's measurement, averaged over every station. Lower is better.`
    : waiting;

  const val = (r) => {
    if (!r.s) return null;
    const k = state.sort.key;
    return k === 'bias' ? Math.abs(r.s.bias) : r.s[k];
  };
  rows.sort((a, b) => {
    const va = val(a), vb = val(b);
    if (!has(va) || !has(vb)) return has(va) ? -1 : has(vb) ? 1 : a.i - b.i; // unscored always last
    return (va - vb) * state.sort.dir || a.i - b.i;
  });
  const worst = Math.max(0.1, ...scored.map((r) => r.s.mae));

  const head = el('tr', {}, el('th', {}, 'Provider'), sortable('Temperature error', 'mae', '°C, average miss'),
    sortable('Bias', 'bias', '°C'), sortable('Humidity', 'maeRh', '% points'), sortable('Wind', 'maeWind', 'm/s'), sortable('Samples', 'n'));
  const body = rows.map(({ p, i, s }) => el('tr', {},
    el('td', {}, el('div', { class: 'name' }, swatch(i), el('a', { href: p.home, rel: 'noopener' }, p.name)), el('small', {}, `${p.source} · ${p.step}`)),
    el('td', {}, s ? el('div', { class: 'bar', style: `--c:${color(i)}` }, el('div', { class: 'track' }, el('i', { style: `width:${(s.mae / worst) * 100}%` })), el('span', {}, num(s.mae, 2))) : el('span', { class: 'dim' }, 'no data yet')),
    el('td', { class: s && Math.abs(s.bias) >= 0.05 ? (s.bias > 0 ? 'warm' : 'cold') : '' }, s ? signed(s.bias, 2) : '–', s && Math.abs(s.bias) >= 0.05 ? el('small', {}, s.bias > 0 ? 'runs warm' : 'runs cold') : null),
    el('td', {}, s ? num(s.maeRh) : '–'),
    el('td', {}, s ? num(s.maeWind, 2) : '–'),
    el('td', {}, s ? count(s.n) : '–'),
  ));
  $('#accuracy').replaceChildren(el('thead', {}, head), el('tbody', {}, body));

  // Error-by-lead chart needs at least two lead times with scores.
  const leadsWithData = d.leads.filter((h) => d.providers.some((p) => p.leads[h]));
  const fig = $('#lead-figure');
  fig.hidden = leadsWithData.length < 2;
  if (!fig.hidden) {
    const series = d.providers.map((p, i) => ({ name: p.name, i, values: d.leads.map((h) => (p.leads[h] ? p.leads[h].mae : null)) }));
    legend($('#lead-legend'), series);
    lineChart($('#lead-chart'), { xs: d.leads, series, xTicks: d.leads, xLabel: leadName, yUnit: '°', tipTitle: (h) => (h === 0 ? 'Present conditions' : `${h} hours ahead`) });
  }
}

function renderSpeed(d) {
  const slowest = Math.max(1, ...d.providers.map((p) => p.reliability.p95 || 0));
  const head = el('tr', {}, el('th', {}, 'Provider'), el('th', {}, 'Response time', el('span', { class: 'sub' }, 'median · 95th percentile')),
    el('th', {}, 'Success'), el('th', {}, 'Payload'), el('th', {}, 'Requests'));
  const body = d.providers.map((p, i) => {
    const r = p.reliability;
    const time = has(r.p50)
      ? el('div', { class: 'bar', style: `--c:${color(i)}` },
          el('div', { class: 'track' }, el('i', { style: `width:${(r.p50 / slowest) * 100}%` }),
            el('span', { class: 'whisker', style: `left:${(r.p50 / slowest) * 100}%;width:${((r.p95 - r.p50) / slowest) * 100}%` })),
          el('span', {}, `${r.p50} ms`))
      : el('span', { class: 'dim' }, r.requests ? 'no successful request' : 'no data yet');
    return el('tr', {},
      el('td', {}, el('div', { class: 'name' }, swatch(i), p.name), r.lastError ? el('small', { class: 'err' }, `Last request failed: ${r.lastError}`) : null),
      el('td', {}, time, has(r.p95) ? el('small', {}, `95% under ${r.p95} ms`) : null),
      el('td', {}, has(r.okPct) ? `${num(r.okPct, r.okPct === 100 ? 0 : 1)}%` : '–'),
      el('td', {}, has(r.avgKb) ? `${num(r.avgKb, 0)} kB` : '–'),
      el('td', {}, r.requests ? count(r.requests) : '–'));
  });
  $('#speed').replaceChildren(el('thead', {}, head), el('tbody', {}, body));
}

function renderStation(d) {
  const sel = $('#station');
  if (!sel.options.length) {
    sel.append(...d.stations.map((s) => el('option', { value: s.id }, `${s.city} (${s.id})`)));
    sel.addEventListener('change', () => { state.station = sel.value; renderStation(state.data); });
  }
  sel.value = state.station;
  const st = d.stations.find((s) => s.id === state.station);
  const obs = st.obs;
  $('#now-note').textContent = obs
    ? `${st.name} airport reported ${num(obs.temp)} °C ${ago(st.obsAt)}. Each provider's current reading is shown with its difference from that.`
    : `${st.name} airport has no recent report, so readings are shown without a comparison.`;

  const diff = (v, ref, digits) => {
    if (!has(v) || !has(ref)) return null;
    const dlt = v - ref;
    return el('small', {}, Math.abs(dlt) < 0.05 ? 'same' : signed(dlt, digits));
  };
  const cell = (v, ref, unit, digits = 1) => el('td', {}, has(v) ? `${num(v, digits)}${unit}` : el('span', { class: 'dim' }, 'not given'), obs ? diff(v, ref, digits) : null);
  const head = el('tr', {}, el('th', {}, 'Source'), el('th', {}, 'Temperature'), el('th', {}, 'Humidity'), el('th', {}, 'Wind'));
  const rows = [];
  if (obs) rows.push(el('tr', { class: 'obs' }, el('td', {}, 'Observed', el('small', {}, 'airport report')), el('td', {}, `${num(obs.temp)} °C`), el('td', {}, has(obs.rh) ? `${num(obs.rh, 0)}%` : '–'), el('td', {}, has(obs.wind) ? `${num(obs.wind)} m/s` : '–')));
  d.providers.forEach((p, i) => {
    const r = (st.now || {})[p.id];
    rows.push(el('tr', {}, el('td', {}, el('div', { class: 'name' }, swatch(i), p.name)),
      ...(r ? [cell(r.temp, obs && obs.temp, ' °C'), cell(r.rh, obs && obs.rh, '%', 0), cell(r.wind, obs && obs.wind, ' m/s')]
            : [el('td', { colspan: 3, class: 'dim' }, 'no answer this cycle')])));
  });
  $('#now').replaceChildren(el('thead', {}, head), el('tbody', {}, rows));

  const series = d.providers.map((p, i) => ({ name: p.name, i, values: (st.outlook || {})[p.id] || [] })).filter((s) => s.values.some(has));
  const n = Math.max(0, ...series.map((s) => s.values.length));
  const xs = Array.from({ length: n }, (_, k) => k * d.outlookStepHours);
  series.forEach((s) => { while (s.values.length < n) s.values.push(null); });
  legend($('#outlook-legend'), series);
  const at = (h) => new Date((st.at + h * 3600) * 1000);
  lineChart($('#outlook-chart'), {
    xs, series, yUnit: '°',
    xTicks: xs.filter((h) => h % 24 === 0),
    xLabel: (h) => (h === 0 ? 'now' : `+${h} h`),
    tipTitle: (h) => at(h).toLocaleString([], { weekday: 'short', hour: '2-digit', minute: '2-digit', timeZone: st.tz }) + ` in ${st.city}`,
  });
}

function render(d) {
  state.data = d;
  if (state.lead === null) {
    // Open on the 24 h forecast once it has scores; until then, the nearest lead that does.
    const withData = d.leads.filter((h) => d.providers.some((p) => p.leads[h]));
    state.lead = withData.includes(24) ? 24 : withData.length ? withData[withData.length - 1] : 0;
  }
  if (!state.station) state.station = d.stations[0].id;
  $('#app').hidden = false;
  $('#empty').hidden = true;
  renderHeader(d);
  renderAccuracy(d);
  renderSpeed(d);
  renderStation(d);
}

// The data file sits next to the page. When the collector publishes somewhere
// else (see config.js), that copy is read too and the newer of the two wins.
async function fetchReport(url) {
  const res = await fetch(url, { cache: 'no-store' });
  if (!res.ok) throw new Error(`${url}: ${res.status}`);
  return res.json();
}

async function load() {
  const urls = ['data/benchmark.json', window.WEATHERBENCH_DATA_URL].filter(Boolean);
  const found = (await Promise.allSettled(urls.map(fetchReport))).filter((r) => r.status === 'fulfilled').map((r) => r.value);
  if (found.length) {
    render(found.reduce((a, b) => (b.generatedAt > a.generatedAt ? b : a)));
  } else if (!state.data) {
    $('#empty').hidden = false;
    $('#updated').textContent = '';
  }
}

load();
setInterval(load, 5 * 60 * 1000);
addEventListener('scroll', hideTip, { passive: true });
let resizing;
addEventListener('resize', () => { clearTimeout(resizing); resizing = setTimeout(() => state.data && render(state.data), 150); });
