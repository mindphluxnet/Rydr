// Upload page: send files one after another and show the result of each.
(() => {
  const form = document.getElementById('upload');
  const input = document.getElementById('files');
  const list = document.getElementById('results');
  const L = form.dataset;
  let queue = Promise.resolve();

  const item = (name) => {
    const li = document.createElement('li');
    const fname = document.createElement('span');
    fname.className = 'fname';
    fname.textContent = name;
    const st = document.createElement('span');
    st.className = 'st muted';
    st.textContent = L.lWait;
    li.append(fname, st);
    list.prepend(li);
    return { li, fname, st };
  };

  const send = async (file, ui) => {
    ui.st.className = 'st busy';
    ui.st.textContent = L.lBusy;
    const body = new FormData();
    body.append('file', file);
    let res;
    try {
      const r = await fetch('/upload', { method: 'POST', body, headers: { Accept: 'application/json' } });
      res = await r.json().catch(() => ({ error: r.status + ' ' + r.statusText }));
    } catch (e) {
      res = { error: e.message };
    }
    if (res.error) {
      ui.st.className = 'st err';
      ui.st.textContent = L.lErr;
      const why = document.createElement('small');
      why.textContent = res.error;
      ui.fname.append(why);
      return;
    }
    const a = document.createElement('a');
    a.href = '/activities/' + res.id;
    a.textContent = res.name || file.name;
    ui.fname.replaceChildren(a);
    ui.st.className = 'st ' + (res.duplicate ? 'dup' : 'new');
    ui.st.textContent = res.duplicate ? L.lDup : L.lNew;
  };

  const handle = (files) => {
    for (const f of files) {
      const ui = item(f.name);
      queue = queue.then(() => send(f, ui));
    }
    input.value = '';
  };

  input.addEventListener('change', () => handle(input.files));
  form.addEventListener('submit', (e) => e.preventDefault());
  for (const ev of ['dragenter', 'dragover']) {
    form.addEventListener(ev, (e) => { e.preventDefault(); form.classList.add('over'); });
  }
  for (const ev of ['dragleave', 'drop']) {
    form.addEventListener(ev, () => form.classList.remove('over'));
  }
  form.addEventListener('drop', (e) => { e.preventDefault(); handle(e.dataTransfer.files); });
})();
