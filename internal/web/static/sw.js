// Rydr's service worker. Its only job: receive files shared from other apps
// (share_target in the manifest), keep them in the browser and open /share,
// whose page uploads them (share.js). Everything else goes to the network.
const BOX = 'rydr-share';

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('fetch', (e) => {
  const u = new URL(e.request.url);
  if (e.request.method === 'POST' && u.origin === location.origin && u.pathname === '/share') {
    e.respondWith(receive(e.request));
  }
});

async function receive(req) {
  try {
    const form = await req.formData();
    const box = await caches.open(BOX);
    const stamp = Date.now();
    let i = 0;
    for (const f of form.getAll('files')) {
      if (!(f instanceof File) || !f.size) continue;
      await box.put(`/share/file/${stamp}-${i++}`, new Response(f, {
        headers: { 'Content-Type': f.type || 'application/octet-stream', 'X-File-Name': encodeURIComponent(f.name) },
      }));
    }
  } catch (err) {
    console.error('share', err);
  }
  return Response.redirect('/share', 303);
}
