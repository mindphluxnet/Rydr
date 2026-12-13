// Activity page: map (Leaflet) and a profile chart with switchable channels.
// Hovering the chart shows the values and the position on the map.
(() => {
  const root = document.getElementById('activity');
  if (!root) return;
  const D = root.dataset;
  const isRun = D.run === 'true';
  const nf = (d) => new Intl.NumberFormat(D.lang, { maximumFractionDigits: d, minimumFractionDigits: d });
  const f0 = nf(0), f1 = nf(1);
  const SVG = 'http://www.w3.org/2000/svg';
  const metres = (la1, lo1, la2, lo2) => {
    const r = Math.PI / 180, x = (lo2 - lo1) * r * Math.cos((la1 + la2) * r / 2), y = (la2 - la1) * r;
    return 6371000 * Math.hypot(x, y);
  };

  const pace = (v) => {
    if (!v || v < 0.3) return '–';
    const s = Math.round(1000 / v);
    return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0') + ' /km';
  };
  const clock = (s) => {
    s = Math.round(s);
    const h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60, sec = s % 60;
    return (h ? h + ':' + String(m).padStart(2, '0') : m) + ':' + String(sec).padStart(2, '0');
  };

  // Channels shown in the chart: key, label, unit formatter, on by default.
  const CH = [
    { k: 'alt', label: D.lAlt, fmt: (v) => f0.format(v) + ' m', on: true },
    { k: 'speed', label: D.lSpeed, fmt: (v) => (isRun ? pace(v) : f1.format(v * 3.6) + ' km/h'), on: false },
    { k: 'hr', label: D.lHr, fmt: (v) => f0.format(v) + ' bpm', on: true },
    { k: 'power', label: D.lPower, fmt: (v) => f0.format(v) + ' W', on: true, smooth: true },
    { k: 'cad', label: D.lCad, fmt: (v) => f0.format(v) + ' rpm', on: false, smooth: true },
    { k: 'temp', label: D.lTemp, fmt: (v) => f0.format(v) + ' °C', on: false },
  ];

  fetch('/activities/' + D.id + '/streams.json')
    .then((r) => r.json())
    .then(init)
    .catch(() => { document.getElementById('chart').hidden = true; });

  // Centred moving average over w samples; gaps (null) stay gaps.
  function smooth(a, w) {
    if (w < 2) return a;
    const h = Math.floor(w / 2), out = new Array(a.length);
    let sum = 0, cnt = 0;
    for (let i = 0; i <= Math.min(h, a.length - 1); i++) if (a[i] != null) { sum += a[i]; cnt++; }
    for (let i = 0; i < a.length; i++) {
      out[i] = a[i] == null ? null : (cnt ? sum / cnt : null);
      const add = i + h + 1, rem = i - h;
      if (add < a.length && a[add] != null) { sum += a[add]; cnt++; }
      if (rem >= 0 && a[rem] != null) { sum -= a[rem]; cnt--; }
    }
    return out;
  }

  function init(s) {
    const n = s.time ? s.time.length : 0;
    if (n < 2) { document.getElementById('chart').hidden = true; return; }

    // --- map ---
    let marker = null, map = null;
    const mapEl = document.getElementById('map');
    // The track as lines: it breaks where the position jumps without the
    // distance following, as between the parts of a joined activity.
    const lines = (a, b) => {
      const out = [];
      let cur = [], last = -1;
      for (let i = a; i <= b; i++) {
        if (s.lat[i] == null || s.lon[i] == null) continue;
        if (last >= 0) {
          const jump = metres(s.lat[last], s.lon[last], s.lat[i], s.lon[i]);
          const went = s.dist ? s.dist[i] - s.dist[last] : jump;
          if (jump > 200 && !(went > jump / 2)) { if (cur.length > 1) out.push(cur); cur = []; }
        }
        cur.push([s.lat[i], s.lon[i]]);
        last = i;
      }
      if (cur.length > 1) out.push(cur);
      return out;
    };
    if (mapEl && s.lat && window.L) {
      const segs = lines(0, n - 1);
      const pts = segs.flat();
      if (pts.length > 1) {
        const accent = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim() || '#0f766e';
        map = L.map(mapEl, { scrollWheelZoom: false, zoomSnap: 0.25 });
        // OSM blocks browser tile requests without a Referer, but the page sends none
        // (Referrer-Policy: same-origin). For tiles, send the origin only – never the path.
        L.tileLayer(D.tiles, { attribution: D.attrib, maxZoom: 18, referrerPolicy: 'strict-origin-when-cross-origin' }).addTo(map);
        const line = L.polyline(segs, { color: accent, weight: 4, opacity: 0.9 }).addTo(map);
        map.fitBounds(line.getBounds(), { padding: [24, 24] });
        const dot = (p, c) => L.circleMarker(p, { radius: 6, color: '#fff', weight: 2, fillColor: c, fillOpacity: 1 }).addTo(map);
        dot(pts[0], '#16a34a');
        dot(pts[pts.length - 1], '#dc2626');
        marker = L.circleMarker(pts[0], { radius: 7, color: '#fff', weight: 3, fillColor: accent, fillOpacity: 1 });
        mapEl.addEventListener('wheel', () => map.scrollWheelZoom.enable(), { once: true });
        // Photos with a position: small thumbnails that open the lightbox.
        document.querySelectorAll('#gallery a[data-lat]').forEach((a) => {
          const img = document.createElement('img');
          img.src = a.querySelector('img').src;
          img.alt = '';
          const icon = L.divIcon({ className: 'photo-pin', html: img, iconSize: [40, 40], iconAnchor: [20, 20] });
          L.marker([+a.dataset.lat, +a.dataset.lon], { icon, keyboard: false })
            .on('click', () => document.dispatchEvent(new CustomEvent('rydr:photo', { detail: +a.dataset.index })))
            .addTo(map);
        });
      }
    }

    // --- chart ---
    const useDist = s.dist && s.dist[n - 1] - s.dist[0] > 200;
    // a missing distance keeps the previous one instead of falling back to 0 km
    const d0 = useDist ? (s.dist.find((d) => d != null) ?? 0) : 0;
    let prevX = 0;
    const xs = useDist ? s.dist.map((d) => (prevX = d != null ? (d - d0) / 1000 : prevX)) : s.time.map((t) => t);
    const xFmt = useDist ? (v) => f1.format(v) + ' km' : clock;
    const w = Math.max(5, Math.round(n / 120));
    const chans = CH.filter((c) => s[c.k] && s[c.k].some((v) => v != null && v !== 0)).map((c) => ({
      ...c, raw: s[c.k], data: c.smooth ? smooth(s[c.k], w) : (c.k === 'alt' ? s[c.k] : smooth(s[c.k], 3)),
    }));
    if (!chans.length) { document.getElementById('chart').hidden = true; return; }
    if (!chans.some((c) => c.on)) chans[0].on = true;

    const toggles = document.getElementById('toggles');
    for (const c of chans) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 't-' + c.k;
      b.textContent = c.label;
      b.setAttribute('aria-pressed', c.on);
      b.addEventListener('click', () => { c.on = !c.on; b.setAttribute('aria-pressed', c.on); draw(); });
      toggles.append(b);
    }

    const plot = document.getElementById('plot');
    const tip = document.getElementById('tip');
    const H = 220, PL = 44, PR = 12, PT = 8, PB = 22;
    let svg, cursor, W, x0 = xs[0], x1 = xs[n - 1];
    const X = (v) => PL + ((v - x0) / (x1 - x0 || 1)) * (W - PL - PR);

    function range(a) {
      let lo = Infinity, hi = -Infinity;
      for (const v of a) if (v != null) { if (v < lo) lo = v; if (v > hi) hi = v; }
      if (lo === hi) { lo -= 1; hi += 1; }
      return [lo, hi];
    }

    function el(name, attrs, parent) {
      const e = document.createElementNS(SVG, name);
      for (const k in attrs) e.setAttribute(k, attrs[k]);
      if (parent) parent.append(e);
      return e;
    }

    function path(c, area) {
      let [lo, hi] = range(c.data);
      if (c.k === 'alt') { const pad = (hi - lo) * 0.15 + 5; lo -= pad; hi += pad / 3; }
      else if (c.k !== 'temp') { lo = Math.min(lo, 0); }
      c.lo = lo; c.hi = hi;
      const Y = (v) => PT + (1 - (v - lo) / (hi - lo)) * (H - PT - PB);
      // Gaps (null) split the line into runs; as an area each run is closed
      // down to the baseline on its own, or the fill would cut across the chart.
      let d = '', pen = false, first = 0, last = 0;
      const close = () => {
        if (area && pen) d += 'L' + X(xs[last]).toFixed(1) + ' ' + (H - PB) + 'L' + X(xs[first]).toFixed(1) + ' ' + (H - PB) + 'Z';
      };
      for (let i = 0; i < n; i++) {
        const v = c.data[i];
        if (v == null) { close(); pen = false; continue; }
        if (!pen) first = i;
        d += (pen ? 'L' : 'M') + X(xs[i]).toFixed(1) + ' ' + Y(v).toFixed(1);
        pen = true;
        last = i;
      }
      close();
      return { d, Y };
    }

    function draw() {
      W = plot.clientWidth || 600;
      svg = el('svg', { viewBox: `0 0 ${W} ${H}`, height: H, role: 'img' });
      const axis = el('g', { class: 'axis' }, svg);
      // x ticks
      const span = x1 - x0;
      const steps = useDist ? [0.5, 1, 2, 5, 10, 20, 25, 50, 100] : [60, 300, 600, 900, 1800, 3600, 7200];
      const step = steps.find((st) => span / st <= Math.max(3, W / 90)) || steps[steps.length - 1];
      for (let v = Math.ceil(x0 / step) * step; v <= x1; v += step) {
        el('line', { x1: X(v), x2: X(v), y1: PT, y2: H - PB }, axis);
        const t = el('text', { x: X(v), y: H - 6, 'text-anchor': 'middle' }, axis);
        t.textContent = useDist ? f0.format(v) + ' km' : clock(v).replace(/:00$/, '');
      }
      const on = chans.filter((c) => c.on);
      const alt = on.find((c) => c.k === 'alt');
      // y labels for the first visible channel
      const lead = alt || on[0];
      if (lead) {
        const p = path(lead, false);
        for (const frac of [0.1, 0.5, 0.9]) {
          const v = lead.lo + frac * (lead.hi - lead.lo);
          const t = el('text', { x: PL - 6, y: p.Y(v) + 4, 'text-anchor': 'end' }, axis);
          t.textContent = lead.k === 'speed' && !isRun ? f0.format(v * 3.6) : f0.format(v);
        }
      }
      if (alt) el('path', { d: path(alt, true).d, class: 's-alt' }, svg);
      for (const c of on) if (c !== alt) el('path', { d: path(c, false).d, class: 's-line s-' + c.k }, svg);
      cursor = el('line', { class: 'cursor', y1: PT, y2: H - PB, visibility: 'hidden' }, svg);
      selRect = el('rect', { class: 'sel', y: PT, height: H - PT - PB, visibility: 'hidden' }, svg);
      plot.replaceChildren(svg);
      if (sel) drawSel();
    }

    // --- selection: drag across the chart (mouse), shows totals and can become a segment ---
    const selBox = document.getElementById('selection');
    let sel = null, selRect = null, selLine = null, dragFrom = null;
    const idxAt = (clientX) => {
      const r = plot.getBoundingClientRect();
      const px = Math.min(Math.max(((clientX - r.left) / r.width) * W, PL), W - PR);
      return nearest(px);
    };
    function drawSel() {
      const [a, b] = sel;
      selRect.setAttribute('x', X(xs[a]));
      selRect.setAttribute('width', Math.max(1, X(xs[b]) - X(xs[a])));
      selRect.setAttribute('visibility', 'visible');
    }
    function selStats(a, b) {
      const parts = [];
      let dist = 0;
      if (s.dist && s.dist[b] != null && s.dist[a] != null) dist = s.dist[b] - s.dist[a];
      const secs = s.time[b] - s.time[a];
      if (dist > 0) parts.push((dist >= 1000 ? f1.format(dist / 1000) + ' km' : f0.format(dist) + ' m'));
      parts.push(clock(secs));
      if (dist > 0 && secs > 0) parts.push(isRun ? pace(dist / secs) : f1.format((dist / secs) * 3.6) + ' km/h');
      if (s.alt) {
        let up = 0;
        for (let i = a + 1; i <= b; i++) if (s.alt[i] != null && s.alt[i - 1] != null && s.alt[i] > s.alt[i - 1]) up += s.alt[i] - s.alt[i - 1];
        parts.push('↑ ' + f0.format(up) + ' m');
      }
      for (const [k, unit] of [['power', ' W'], ['hr', ' bpm']]) {
        if (!s[k]) continue;
        let sum = 0, w = 0;
        for (let i = a + 1; i <= b; i++) {
          const dt = s.time[i] - s.time[i - 1];
          if (s[k][i] != null && dt > 0 && dt < 60) { sum += s[k][i] * dt; w += dt; }
        }
        if (w) parts.push('Ø ' + f0.format(sum / w) + unit);
      }
      return parts.join(' · ');
    }
    function setSel(a, b, done) {
      sel = [a, b];
      drawSel();
      if (!done) return;
      document.getElementById('sel-stats').textContent = selStats(a, b);
      document.getElementById('sel-from').value = s.time[a];
      document.getElementById('sel-to').value = s.time[b];
      selBox.hidden = false;
      document.getElementById('sel-hint').hidden = true;
      if (map && s.lat) {
        if (selLine) selLine.remove();
        const c = getComputedStyle(document.documentElement).getPropertyValue('--s2').trim() || '#f47230';
        selLine = L.polyline(lines(a, b), { color: c, weight: 6, opacity: 0.95 }).addTo(map);
      }
    }
    function clearSel() {
      sel = null;
      if (selRect) selRect.setAttribute('visibility', 'hidden');
      if (selBox) { selBox.hidden = true; document.getElementById('sel-hint').hidden = false; }
      if (selLine) { selLine.remove(); selLine = null; }
    }
    if (selBox && s.lat && s.lat.some((v) => v != null)) {
      document.getElementById('sel-hint').hidden = false;
      document.getElementById('sel-clear').addEventListener('click', clearSel);
      plot.addEventListener('pointerdown', (e) => {
        if (e.pointerType !== 'mouse' || e.button !== 0) return;
        dragFrom = idxAt(e.clientX);
        e.preventDefault();
      });
      window.addEventListener('pointermove', (e) => {
        if (dragFrom == null) return;
        const i = idxAt(e.clientX);
        setSel(Math.min(dragFrom, i), Math.max(dragFrom, i), false);
      });
      window.addEventListener('pointerup', (e) => {
        if (dragFrom == null) return;
        const i = idxAt(e.clientX);
        const a = Math.min(dragFrom, i), b = Math.max(dragFrom, i);
        dragFrom = null;
        if (b - a < 3) { clearSel(); return; }
        setSel(a, b, true);
      });
    }

    function nearest(px) {
      const v = x0 + ((px - PL) / (W - PL - PR)) * (x1 - x0);
      let lo = 0, hi = n - 1;
      while (hi - lo > 1) { const m = (lo + hi) >> 1; if (xs[m] < v) lo = m; else hi = m; }
      return Math.abs(xs[lo] - v) < Math.abs(xs[hi] - v) ? lo : hi;
    }

    function show(clientX) {
      const r = plot.getBoundingClientRect();
      const px = ((clientX - r.left) / r.width) * W;
      if (px < PL || px > W - PR) return hide();
      const i = nearest(px);
      const cx = X(xs[i]);
      cursor.setAttribute('x1', cx);
      cursor.setAttribute('x2', cx);
      cursor.setAttribute('visibility', 'visible');
      const rows = [xFmt(xs[i]) + (useDist ? ' · ' + clock(s.time[i]) : '')];
      tip.replaceChildren();
      const head = document.createElement('b');
      head.textContent = rows[0];
      tip.append(head);
      for (const c of chans) {
        if (!c.on || c.raw[i] == null) continue;
        const line = document.createElement('div');
        const dot = document.createElement('i');
        dot.className = 'c-' + c.k;
        line.append(dot, c.label + ': ' + c.fmt(c.data[i] ?? c.raw[i]));
        tip.append(line);
      }
      tip.hidden = false;
      const left = (cx / W) * r.width;
      tip.style.left = Math.min(Math.max(8, left + 14), r.width - tip.offsetWidth - 8) + 'px';
      if (marker && s.lat && s.lat[i] != null) {
        marker.setLatLng([s.lat[i], s.lon[i]]);
        if (!map.hasLayer(marker)) marker.addTo(map);
      }
    }

    function hide() {
      if (cursor) cursor.setAttribute('visibility', 'hidden');
      tip.hidden = true;
      if (marker && map.hasLayer(marker)) marker.remove();
    }

    plot.addEventListener('mousemove', (e) => show(e.clientX));
    plot.addEventListener('mouseleave', hide);
    plot.addEventListener('touchmove', (e) => show(e.touches[0].clientX), { passive: true });
    plot.addEventListener('touchend', hide);
    let t;
    window.addEventListener('resize', () => { clearTimeout(t); t = setTimeout(draw, 150); });
    draw();
  }
})();
