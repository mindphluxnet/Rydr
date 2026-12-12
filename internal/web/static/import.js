// Strava import page: chunked, resumable upload of the export and live progress.
(() => {
  const form = document.getElementById('zip-upload');
  const input = document.getElementById('zip');
  const box = document.getElementById('zip-progress');
  const bar = document.getElementById('zip-bar');
  const text = document.getElementById('zip-text');
  const job = document.getElementById('job');
  const L = form.dataset;
  const chunk = +L.chunk;
  const mb = (b) => (b / 1048576).toFixed(1).replace('.', document.documentElement.lang === 'de' ? ',' : '.');

  async function upload(file) {
    const name = file.name.replace(/[^A-Za-z0-9._-]/g, '_');
    const q = (extra) => '/import/chunk?name=' + encodeURIComponent(name) + extra;
    box.hidden = false;
    bar.max = file.size;
    try {
      let st = await (await fetch(q(''))).json();
      if (st.error) throw new Error(st.error);
      let off = st.done ? file.size : st.size;
      while (off < file.size) {
        bar.value = off;
        text.textContent = L.lBusy + ' ' + mb(off) + ' / ' + mb(file.size) + ' MB';
        const r = await fetch(q('&offset=' + off + '&total=' + file.size), {
          method: 'POST', body: file.slice(off, off + chunk), headers: { 'Content-Type': 'application/octet-stream' },
        });
        st = await r.json();
        if (r.status === 409) { off = st.size; continue; }
        if (!r.ok || st.error) throw new Error(st.error || r.statusText);
        off = st.size;
      }
      bar.value = file.size;
      text.textContent = L.lStart;
      const body = new URLSearchParams({ name });
      await fetch('/import/start', { method: 'POST', body, headers: { Accept: 'application/json' } });
      location.reload();
    } catch (e) {
      text.textContent = L.lErr + ': ' + e.message;
      text.className = 'err';
    }
  }

  input.addEventListener('change', () => input.files[0] && upload(input.files[0]));
  form.addEventListener('submit', (e) => e.preventDefault());
  for (const ev of ['dragenter', 'dragover']) form.addEventListener(ev, (e) => { e.preventDefault(); form.classList.add('over'); });
  for (const ev of ['dragleave', 'drop']) form.addEventListener(ev, () => form.classList.remove('over'));
  form.addEventListener('drop', (e) => { e.preventDefault(); if (e.dataTransfer.files[0]) upload(e.dataTransfer.files[0]); });

  // Live progress while an import runs.
  if (job.dataset.running !== 'true') return;
  const set = (id, v) => { const el = document.getElementById(id); if (el) el.textContent = v; };
  const poll = async () => {
    const p = await (await fetch('/import/status.json')).json();
    const barEl = document.getElementById('job-bar');
    barEl.max = p.total || 1;
    barEl.value = p.done;
    set('job-current', p.current || '');
    set('job-added', p.added); set('job-linked', p.linked); set('job-skipped', p.skipped);
    set('job-photos', p.photos); set('job-failed', p.failed);
    if (p.running) setTimeout(poll, 1000);
    else location.reload();
  };
  setTimeout(poll, 500);
})();
