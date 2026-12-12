// Activity photos: a lightbox for the gallery and uploading new photos.
(() => {
  // --- lightbox ---
  const gallery = document.getElementById('gallery');
  const box = document.getElementById('lightbox');
  if (gallery && box) {
    const items = [...gallery.querySelectorAll('a')];
    const img = box.querySelector('img');
    const cap = box.querySelector('figcaption');
    let cur = 0;
    const show = (i) => {
      cur = (i + items.length) % items.length;
      img.src = items[cur].href;
      img.alt = items[cur].dataset.caption || '';
      cap.textContent = items[cur].dataset.caption || '';
      box.querySelector('.prev').hidden = box.querySelector('.next').hidden = items.length < 2;
    };
    items.forEach((a, i) => a.addEventListener('click', (e) => { e.preventDefault(); show(i); box.showModal(); }));
    box.querySelector('.prev').addEventListener('click', () => show(cur - 1));
    box.querySelector('.next').addEventListener('click', () => show(cur + 1));
    box.addEventListener('click', (e) => { if (e.target === box) box.close(); });
    box.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowLeft') show(cur - 1);
      if (e.key === 'ArrowRight') show(cur + 1);
    });
    let x0 = null;
    box.addEventListener('touchstart', (e) => { x0 = e.touches[0].clientX; }, { passive: true });
    box.addEventListener('touchend', (e) => {
      if (x0 === null) return;
      const dx = e.changedTouches[0].clientX - x0;
      if (Math.abs(dx) > 50) show(cur + (dx < 0 ? 1 : -1));
      x0 = null;
    });
    // The map (activity.js) opens photos through this event.
    document.addEventListener('rydr:photo', (e) => { show(e.detail); box.showModal(); });
  }

  // --- upload ---
  const form = document.getElementById('photo-upload');
  const input = document.getElementById('photo-files');
  const status = document.getElementById('photo-status');
  if (!form || !input) return;
  input.addEventListener('change', async () => {
    const files = [...input.files];
    const errors = [];
    status.hidden = false;
    for (let i = 0; i < files.length; i++) {
      status.textContent = form.dataset.lBusy.replace('%d', i + 1).replace('%d', files.length);
      const body = new FormData();
      body.append('file', files[i]);
      try {
        const r = await fetch(form.dataset.url, { method: 'POST', body, headers: { Accept: 'application/json' } });
        const j = await r.json().catch(() => ({ error: r.status + ' ' + r.statusText }));
        if (j.error) errors.push(files[i].name + ': ' + j.error);
      } catch (e) {
        errors.push(files[i].name + ': ' + e.message);
      }
    }
    if (errors.length) {
      status.className = 'err';
      status.textContent = errors.join(' · ');
      setTimeout(() => location.reload(), 4000);
    } else {
      location.reload();
    }
  });
})();
