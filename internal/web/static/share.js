// Share page: upload the files the service worker received (sw.js). Activity
// files go to /upload, photos to /photos – there to the activity chosen, or by
// default to the one under way when the photo was taken.
(async () => {
  const BOX = 'rydr-share';
  const root = document.getElementById('share');
  const L = root.dataset;
  const list = document.getElementById('share-results');
  const go = document.getElementById('share-go');
  const drop = document.getElementById('share-drop');
  const pick = document.getElementById('share-activity');
  const empty = document.getElementById('share-empty');

  const box = 'caches' in window ? await caches.open(BOX) : null;
  const keys = box ? await box.keys() : [];
  if (!keys.length) {
    empty.hidden = false;
    return;
  }

  const isPhoto = (type, name) => type.startsWith('image/') || /\.(jpe?g|png|webp|heic|heif)$/i.test(name);
  const items = [];
  for (const req of keys) {
    const res = await box.match(req);
    if (!res) continue;
    const name = decodeURIComponent(res.headers.get('X-File-Name') || 'file');
    const type = res.headers.get('Content-Type') || '';
    const file = new File([await res.blob()], name, { type });
    const li = document.createElement('li');
    const fname = document.createElement('span');
    fname.className = 'fname';
    fname.textContent = name;
    const st = document.createElement('span');
    st.className = 'st muted';
    st.textContent = L.lWait;
    li.append(fname, st);
    list.append(li);
    items.push({ req, file, photo: isPhoto(type, name), fname, st });
  }
  // Activities first: shared photos may belong to the ride shared with them.
  items.sort((a, b) => a.photo - b.photo);
  const photos = items.some((it) => it.photo);
  document.getElementById('share-photos').hidden = !photos;

  const send = async (it) => {
    it.st.className = 'st busy';
    it.st.textContent = L.lBusy;
    const body = new FormData();
    body.append('file', it.file);
    if (it.photo) body.append('activity', pick.value);
    let res;
    try {
      const r = await fetch(it.photo ? '/photos' : '/upload', { method: 'POST', body, headers: { Accept: 'application/json' } });
      res = await r.json().catch(() => ({ error: r.status + ' ' + r.statusText }));
    } catch (e) {
      res = { error: e.message };
    }
    if (res.error) {
      it.st.className = 'st err';
      it.st.textContent = L.lErr;
      const why = document.createElement('small');
      why.textContent = res.error;
      it.fname.replaceChildren(it.file.name, why);
      return false;
    }
    await box.delete(it.req);
    const a = document.createElement('a');
    a.href = '/activities/' + res.id;
    a.textContent = it.photo ? it.file.name + ' → ' + (res.name || res.id) : (res.name || it.file.name);
    it.fname.replaceChildren(a);
    it.st.className = 'st ' + (res.duplicate ? 'dup' : 'new');
    it.st.textContent = res.duplicate ? L.lDup : (it.photo ? L.lAdded : L.lNew);
    it.done = true;
    return true;
  };

  const run = async () => {
    go.disabled = drop.disabled = true;
    let ok = true;
    for (const it of items) if (!it.done) ok = (await send(it)) && ok;
    go.disabled = drop.disabled = false;
    // Failed files stay: choose an activity and try again, or discard them.
    go.hidden = drop.hidden = ok;
    const done = items.filter((it) => it.done);
    if (ok && done.length === 1 && !done[0].photo) location.href = done[0].fname.querySelector('a').href;
  };

  go.addEventListener('click', run);
  drop.addEventListener('click', async () => {
    for (const it of items) await box.delete(it.req);
    location.href = '/';
  });
  // Activity files alone need no choice: upload them right away.
  if (photos) {
    go.hidden = drop.hidden = false;
  } else {
    run();
  }
})();
