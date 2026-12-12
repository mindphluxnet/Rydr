// Charts drawn from a JSON spec in data-chart. The server formats every value
// shown as text, so numbers follow the page language; this script only lays
// out marks, axes, legend and the hover tooltip. Sizes follow the real width,
// so text stays readable on a phone.
(() => {
  const NS = 'http://www.w3.org/2000/svg';
  const lang = document.documentElement.lang || 'en';
  const num = (v, dec = 0) => new Intl.NumberFormat(lang, { maximumFractionDigits: dec }).format(v);

  function svg(name, attrs = {}, parent) {
    const e = document.createElementNS(NS, name);
    for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
    if (parent) parent.append(e);
    return e;
  }

  // --- tooltip: one for the page; values lead, names follow -----------------
  const tip = document.createElement('div');
  tip.className = 'chart-tip';
  tip.hidden = true;
  document.body.append(tip);
  function showTip(evt, title, rows) {
    tip.replaceChildren();
    if (title) {
      const h = document.createElement('div');
      h.className = 'tip-title';
      h.textContent = title;
      tip.append(h);
    }
    for (const r of rows) {
      const row = document.createElement('div');
      row.className = 'tip-row';
      if (r.cls) {
        const k = document.createElement('span');
        k.className = 'tip-key ' + r.cls;
        row.append(k);
      }
      const v = document.createElement('strong');
      v.textContent = r.value;
      row.append(v);
      if (r.name) {
        const n = document.createElement('span');
        n.className = 'tip-name';
        n.textContent = r.name;
        row.append(n);
      }
      tip.append(row);
    }
    tip.hidden = false;
    const pad = 14;
    const w = tip.offsetWidth;
    const h = tip.offsetHeight;
    let x = evt.clientX + pad;
    if (x + w > window.innerWidth - 8) x = evt.clientX - pad - w;
    let y = evt.clientY - h - pad;
    if (y < 8) y = evt.clientY + pad;
    tip.style.left = Math.max(8, x) + 'px';
    tip.style.top = y + 'px';
  }
  const hideTip = () => { tip.hidden = true; };

  // Clean tick values covering min…max (min ≤ 0).
  function niceTicks(max, count = 4, min = 0) {
    if (!(max > min)) return [min, min + 1];
    const raw = (max - min) / count;
    const mag = Math.pow(10, Math.floor(Math.log10(raw)));
    const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw);
    const out = [];
    for (let v = Math.floor(min / step) * step; v <= max + step * 0.001; v += step) out.push(Math.round(v / step) * step);
    if (out[out.length - 1] < max) out.push(out[out.length - 1] + step);
    return out;
  }

  function legend(box, series) {
    if (series.length < 2) return;
    const lg = document.createElement('ul');
    lg.className = 'chart-legend';
    for (const s of series) {
      const li = document.createElement('li');
      const k = document.createElement('span');
      k.className = 'tip-key ' + s.cls;
      const n = document.createElement('span');
      n.textContent = s.name;
      li.append(k, n);
      lg.append(li);
    }
    box.append(lg);
  }

  // --- line chart ------------------------------------------------------------
  function line(box, spec) {
    const W = box.clientWidth;
    const H = spec.height || 260;
    const m = { l: 44, r: 12, t: 24, b: 26 };
    const pw = W - m.l - m.r;
    const ph = H - m.t - m.b;
    const lx = (v) => (spec.x.log ? Math.log(v) : v);
    const x0 = lx(spec.x.min);
    const x1 = lx(spec.x.max);
    const X = (v) => m.l + ((lx(v) - x0) / (x1 - x0)) * pw;
    let ymax = 0, ymin = 0;
    for (const s of spec.series) for (const p of s.pts) { ymax = Math.max(ymax, p[1]); ymin = Math.min(ymin, p[1]); }
    if (spec.y && spec.y.nozero) {
      // changes matter more than the distance from zero: start below the smallest value
      let lo = Infinity;
      for (const s of spec.series) for (const p of s.pts) lo = Math.min(lo, p[1]);
      ymin = Math.max(0, lo - Math.max((ymax - lo) * 0.3, ymax * 0.02));
    }
    for (const b of spec.bands || []) { ymax = Math.max(ymax, Math.min(b[1], ymax * 1.2 + 5)); }
    const ticks = niceTicks(ymax, 4, ymin);
    const lo = ticks[0], hi = ticks[ticks.length - 1];
    const Y = (v) => m.t + ph - ((v - lo) / (hi - lo)) * ph;
    const root = svg('svg', { width: W, height: H, class: 'viz', role: 'img', 'aria-label': spec.label || '' });
    // background bands with a label at the right edge
    for (const [b0, b1, cls, label] of spec.bands || []) {
      const y0 = Y(Math.min(Math.max(b1, lo), hi)), y1 = Y(Math.min(Math.max(b0, lo), hi));
      if (y1 - y0 < 1) continue;
      svg('rect', { x: m.l, y: y0, width: pw, height: y1 - y0, class: 'band ' + cls }, root);
      if (y1 - y0 >= 14) {
        const t = svg('text', { x: W - m.r - 4, y: y0 + 12, 'text-anchor': 'end', class: 'tick band-label' }, root);
        t.textContent = label;
      }
    }
    const grid = svg('g', { class: 'grid' }, root);
    for (const t of ticks) {
      svg('line', { x1: m.l, x2: W - m.r, y1: Y(t), y2: Y(t) }, grid);
      const tx = svg('text', { x: m.l - 6, y: Y(t) + 4, 'text-anchor': 'end', class: 'tick' }, root);
      tx.textContent = num(t);
    }
    if (spec.y && spec.y.unit) {
      const u = svg('text', { x: m.l - 6, y: 10, 'text-anchor': 'end', class: 'tick unit' }, root);
      u.textContent = spec.y.unit;
    }
    // x ticks, dropped when too close to the previous one
    let lastX = -1e9;
    for (const [v, l] of spec.x.ticks) {
      const x = X(v);
      if (x - lastX < 38) continue;
      lastX = x;
      const tx = svg('text', { x, y: H - 6, 'text-anchor': 'middle', class: 'tick' }, root);
      tx.textContent = l;
    }
    svg('line', { x1: m.l, x2: W - m.r, y1: Y(Math.max(lo, 0)), y2: Y(Math.max(lo, 0)), class: 'axis' }, root);
    // reference series first (under the data lines)
    const order = [...spec.series].sort((a, b) => (b.cls === 'ref') - (a.cls === 'ref'));
    for (const s of order) {
      if (!s.pts.length) continue;
      const d = s.step
        ? s.pts.map((p, i) => (i ? 'H' + X(p[0]).toFixed(1) + 'V' : 'M' + X(p[0]).toFixed(1) + ' ') + Y(p[1]).toFixed(1)).join('') + 'H' + X(spec.x.max).toFixed(1)
        : s.pts.map((p, i) => (i ? 'L' : 'M') + X(p[0]).toFixed(1) + ' ' + Y(p[1]).toFixed(1)).join('');
      svg('path', { d, class: 'line ' + s.cls + (s.step ? ' step' : '') }, root);
      if (spec.dots && s.cls !== 'ref') for (const p of s.pts) svg('circle', { cx: X(p[0]), cy: Y(p[1]), r: 4, class: 'dot ' + s.cls }, root);
      const last = s.pts[s.pts.length - 1];
      if (s.cls !== 'ref' && spec.endDots) svg('circle', { cx: X(last[0]), cy: Y(last[1]), r: 4, class: 'dot ' + s.cls }, root);
    }
    // hover: crosshair snaps to the nearest x; one tooltip lists every series
    const cross = svg('line', { y1: m.t, y2: m.t + ph, class: 'cross', visibility: 'hidden' }, root);
    const dots = svg('g', {}, root);
    const hx = spec.hover.map((h) => X(h[0]));
    const byX = spec.series.map((s) => new Map(s.pts.map((p, i) => [p[0], i])));
    const hit = svg('rect', { x: m.l, y: 0, width: pw, height: H, class: 'hit' }, root);
    hit.addEventListener('pointermove', (e) => {
      const r = root.getBoundingClientRect();
      const px = e.clientX - r.left;
      let k = 0;
      for (let i = 1; i < hx.length; i++) if (Math.abs(hx[i] - px) < Math.abs(hx[k] - px)) k = i;
      const [xv, title] = spec.hover[k];
      cross.setAttribute('x1', hx[k]);
      cross.setAttribute('x2', hx[k]);
      cross.setAttribute('visibility', 'visible');
      dots.replaceChildren();
      const rows = [];
      spec.series.forEach((s, si) => {
        const i = byX[si].get(xv);
        if (i === undefined) return;
        rows.push({ cls: s.cls, value: s.labels[i], name: s.name });
        svg('circle', { cx: hx[k], cy: Y(s.pts[i][1]), r: 4, class: 'dot ' + s.cls }, dots);
      });
      showTip(e, title, rows);
    });
    hit.addEventListener('pointerleave', () => {
      cross.setAttribute('visibility', 'hidden');
      dots.replaceChildren();
      hideTip();
    });
    box.append(root);
    legend(box, spec.series);
  }

  // --- columns (one series) ----------------------------------------------------
  function bars(box, spec) {
    const W = box.clientWidth;
    const H = spec.height || 220;
    const m = { l: 44, r: 8, t: 24, b: 26 };
    const pw = W - m.l - m.r;
    const ph = H - m.t - m.b;
    const n = spec.bars.length;
    const slot = pw / Math.max(n, 1);
    const bw = Math.max(2, Math.min(24, slot - 2)); // 2px surface gap, at most 24px
    const ticks = niceTicks(Math.max(0, ...spec.bars.map((b) => b.v)));
    const top = ticks[ticks.length - 1];
    const Y = (v) => m.t + ph - (v / top) * ph;
    const root = svg('svg', { width: W, height: H, class: 'viz', role: 'img', 'aria-label': spec.label || '' });
    const grid = svg('g', { class: 'grid' }, root);
    for (const t of ticks) {
      svg('line', { x1: m.l, x2: W - m.r, y1: Y(t), y2: Y(t) }, grid);
      const tx = svg('text', { x: m.l - 6, y: Y(t) + 4, 'text-anchor': 'end', class: 'tick' }, root);
      tx.textContent = num(t);
    }
    if (spec.unit) {
      const u = svg('text', { x: m.l - 6, y: 10, 'text-anchor': 'end', class: 'tick unit' }, root);
      u.textContent = spec.unit;
    }
    const every = Math.ceil(46 / slot); // x labels at least 46px apart
    spec.bars.forEach((b, i) => {
      const cx = m.l + slot * i + slot / 2;
      const h = Math.max(0, Y(0) - Y(b.v));
      if (h > 0) {
        // 4px rounded data end, square at the baseline
        const r = Math.min(4, bw / 2, h);
        const x = cx - bw / 2;
        const y = Y(b.v);
        const d = `M${x} ${Y(0)}V${y + r}Q${x} ${y} ${x + r} ${y}H${x + bw - r}Q${x + bw} ${y} ${x + bw} ${y + r}V${Y(0)}Z`;
        svg('path', { d, class: 'bar' + (b.cur ? ' current' : '') }, root);
      }
      const hit = svg('rect', { x: m.l + slot * i, y: m.t, width: slot, height: ph, class: 'hit' }, root);
      hit.addEventListener('pointermove', (e) => showTip(e, b.title, [{ value: b.t }]));
      hit.addEventListener('pointerleave', hideTip);
      if (i % every === (n - 1) % every) {
        const tx = svg('text', { x: cx, y: H - 6, 'text-anchor': 'middle', class: 'tick' }, root);
        tx.textContent = b.l;
      }
    });
    svg('line', { x1: m.l, x2: W - m.r, y1: Y(0), y2: Y(0), class: 'axis' }, root);
    box.append(root);
  }

  // --- calendar: one column per week, one row per weekday ----------------------
  function calendar(box, spec) {
    const W = box.clientWidth;
    const lx = 22;
    const gap = 2;
    const cell = Math.max(8, Math.min(16, Math.floor((W - lx) / spec.weeks.length) - gap));
    // on narrow screens only the most recent weeks that fit
    const skip = Math.max(0, spec.weeks.length - Math.floor((W - lx) / (cell + gap)));
    spec = { ...spec, weeks: spec.weeks.slice(skip), months: spec.months.filter(([w]) => w >= skip).map(([w, l]) => [w - skip, l]) };
    const weeks = spec.weeks.length;
    const top = 16;
    const H = top + 7 * (cell + gap);
    const root = svg('svg', { width: Math.min(W, lx + weeks * (cell + gap)), height: H, class: 'viz calendar', role: 'img', 'aria-label': spec.label || '' });
    spec.days.forEach((l, i) => {
      if (!l) return;
      const t = svg('text', { x: 0, y: top + i * (cell + gap) + cell - 1, class: 'tick' }, root);
      t.textContent = l;
    });
    for (const [w, l] of spec.months) {
      const t = svg('text', { x: lx + w * (cell + gap), y: 11, class: 'tick' }, root);
      t.textContent = l;
    }
    spec.weeks.forEach((wk, w) => {
      wk.forEach((d, i) => {
        if (!d) return;
        const r = svg('rect', { x: lx + w * (cell + gap), y: top + i * (cell + gap), width: cell, height: cell, rx: 2, class: 'cal l' + d.lvl }, root);
        r.addEventListener('pointermove', (e) => showTip(e, d.title, [{ value: d.t }]));
        r.addEventListener('pointerleave', hideTip);
      });
    });
    box.append(root);
  }

  const kinds = { line, bars, calendar };
  function render() {
    for (const box of document.querySelectorAll('[data-chart]')) {
      const spec = JSON.parse(box.dataset.chart);
      box.replaceChildren();
      kinds[spec.kind]?.(box, spec);
    }
  }
  render();
  let timer;
  let lastW = window.innerWidth;
  window.addEventListener('resize', () => {
    if (window.innerWidth === lastW) return; // phones fire resize on scroll
    lastW = window.innerWidth;
    clearTimeout(timer);
    timer = setTimeout(render, 150);
  });
})();
