// Maps of routes, segments and the heatmap: Leaflet with encoded polylines,
// either inline (data-lines) or loaded (data-src).
(() => {
  if (!window.L) return;

  // Google's encoded polyline format, 5 decimal places.
  function decode(s) {
    const pts = [];
    let i = 0, lat = 0, lon = 0;
    const next = () => {
      let shift = 0, result = 0, b;
      do {
        if (i >= s.length) return null;
        b = s.charCodeAt(i++) - 63;
        result |= (b & 0x1f) << shift;
        shift += 5;
      } while (b >= 0x20);
      return result & 1 ? ~(result >> 1) : result >> 1;
    };
    while (i < s.length) {
      const dl = next(), dn = next();
      if (dl == null || dn == null) break;
      lat += dl;
      lon += dn;
      pts.push([lat / 1e5, lon / 1e5]);
    }
    return pts;
  }

  const css = (name, fallback) => getComputedStyle(document.documentElement).getPropertyValue(name).trim() || fallback;

  function base(el) {
    const map = L.map(el, { scrollWheelZoom: false, zoomSnap: 0.25 });
    // OSM wants a Referer; send the origin only (see activity.js)
    L.tileLayer(el.dataset.tiles, { attribution: el.dataset.attrib, maxZoom: 18, referrerPolicy: 'strict-origin-when-cross-origin' }).addTo(map);
    el.addEventListener('wheel', () => map.scrollWheelZoom.enable(), { once: true });
    return map;
  }

  for (const el of document.querySelectorAll('[data-map="line"]')) {
    const lines = JSON.parse(el.dataset.lines || '[]').map(decode).filter((l) => l.length > 1);
    if (!lines.length) { el.hidden = true; continue; }
    const map = base(el);
    const accent = css('--accent', '#0f766e');
    const b = L.latLngBounds([]);
    for (const l of lines) for (const p of l) b.extend(p);
    map.fitBounds(b, { padding: [24, 24] }); // a view first, then the lines
    for (const l of lines) L.polyline(l, { color: accent, weight: 5, opacity: 0.9 }).addTo(map);
    const dot = (p, c) => L.circleMarker(p, { radius: 6, color: '#fff', weight: 2, fillColor: c, fillOpacity: 1 }).addTo(map);
    dot(lines[0][0], '#16a34a');
    dot(lines[0][lines[0].length - 1], '#dc2626');
  }

  const heat = document.querySelector('[data-map="heat"]');
  if (heat) {
    const map = base(heat);
    map.setView([0, 0], 2);
    fetch(heat.dataset.src)
      .then((r) => r.json())
      .then((data) => {
        const lines = (data.lines || []).map(decode).filter((l) => l.length > 1);
        const count = document.getElementById('heat-count');
        if (count) count.textContent = count.dataset.text.replace('%d', lines.length);
        if (!lines.length) return;
        const renderer = L.canvas({ padding: 0.5 });
        const accent = css('--heat', '#e11d48');
        for (const l of lines) L.polyline(l, { color: accent, weight: 2, opacity: 0.35, renderer, interactive: false }).addTo(map);
        // Fit to home: the lines starting near the most common start, so one
        // holiday far away does not zoom everything out.
        const cell = (p) => Math.round(p[0] * 20) + ',' + Math.round(p[1] * 20);
        const n = {};
        let home = null;
        for (const l of lines) {
          const k = cell(l[0]);
          n[k] = (n[k] || 0) + 1;
          if (!home || n[k] > n[cell(home)]) home = l[0];
        }
        // the points within about 25 km of it; the long tours run off the edge
        const kx = Math.cos((home[0] * Math.PI) / 180);
        const b = L.latLngBounds([]);
        for (const l of lines) for (const p of l) if (Math.abs(p[0] - home[0]) < 0.23 && Math.abs(p[1] - home[1]) * kx < 0.23) b.extend(p);
        map.fitBounds(b.isValid() ? b : L.latLngBounds(lines.flat()), { padding: [16, 16] });
      });
  }
})();
