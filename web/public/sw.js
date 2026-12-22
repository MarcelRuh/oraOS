// Nur Seitenaufrufe der Oberfläche erhalten bei einem Netzausfall eine
// Ersatzseite. Kein Cache für Dateien, Sitzungen, API oder alte UI-Versionen.
const pages = new Set([
  '/', '/index.html', '/me', '/shares', '/disks', '/storage', '/accounts',
  '/apps', '/tasks', '/vms', '/terminal', '/files', '/notifications', '/backup', '/system',
])

self.addEventListener('fetch', (event) => {
  const request = event.request
  if (request.method !== 'GET' || request.mode !== 'navigate' || request.destination !== 'document') return
  const url = new URL(request.url)
  if (url.origin !== self.location.origin || !pages.has(url.pathname)) return
  event.respondWith(fetch(request).catch(offline))
})

function offline() {
  const en = self.navigator.language.startsWith('en')
  const title = en ? 'Server unreachable' : 'Server nicht erreichbar'
  return new Response(`<!doctype html>
<html lang="${en ? 'en' : 'de'}">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${title} · oraOS</title>
<style>
  body{margin:0;background:#0a0a0f;color:#f5f4fb;font:1rem/1.5 system-ui;display:grid;place-items:center;min-height:100dvh}
  main{max-width:24rem;padding:1.5rem}strong{color:#f686c2}h1{font-size:1.5rem;margin:.5rem 0}
  p{color:#cdc9db;margin:0 0 1.5rem}a{display:inline-block;background:#7030ce;color:#fff;text-decoration:none;padding:.75rem 1rem;border-radius:.5rem}
</style>
<main><strong>oraOS</strong><h1>${title}</h1>
<p>${en ? 'Check that your server is on and you are connected to its network.' : 'Prüfe, ob dein Server eingeschaltet ist und du mit seinem Netzwerk verbunden bist.'}</p>
<a href="">${en ? 'Try again' : 'Erneut versuchen'}</a></main>
</html>`, {
    status: 503,
    headers: {
      'Content-Type': 'text/html; charset=utf-8',
      'Cache-Control': 'no-store',
      'Content-Security-Policy': "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
      'Referrer-Policy': 'no-referrer',
    },
  })
}
