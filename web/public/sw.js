// jynko Git Server PWA Service Worker
// CACHE_NAME is stamped with `jynko-shell-<version>-<commit>` during Docker builds.
const CACHE_NAME = 'jynko-shell-v1';

const STATIC_PRECACHE = [
  '/',
  '/index.html',
  '/manifest.webmanifest',
  '/manifest.json',
  '/icons/icon.svg',
  '/icons/icon-192.png',
  '/icons/icon-512.png',
  '/icons/apple-touch-icon.png',
  '/icons/favicon.png'
];

// Install: Pre-cache static shell assets and stay in `waiting` state if an older
// controller is active so the UI can notify the user and reload cleanly on demand.
self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(CACHE_NAME).then((cache) => cache.addAll(STATIC_PRECACHE))
  );
});

// Activate: Clean up old cache versions and claim clients
self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys().then((keys) =>
      Promise.all(
        keys.filter((key) => key !== CACHE_NAME).map((key) => caches.delete(key))
      )
    ).then(() => self.clients.claim())
  );
});

// Fetch event listener
self.addEventListener('fetch', (event) => {
  const request = event.request;
  const url = new URL(request.url);

  // Bypass cache completely for cross-origin, API, Git smart-http, MCP, CLI downloads, IAP, and healthz
  if (
    request.method !== 'GET' ||
    url.origin !== self.location.origin ||
    url.searchParams.has('gcp-iap-mode') ||
    url.pathname.startsWith('/api/') ||
    url.pathname.startsWith('/git/') ||
    url.pathname.startsWith('/mcp') ||
    url.pathname.startsWith('/downloads/') ||
    url.pathname.startsWith('/_gcp_iap/') ||
    url.pathname === '/healthz' ||
    url.pathname === '/sw.js'
  ) {
    return;
  }

  // Navigation requests (HTML pages / SPA routes)
  if (request.mode === 'navigate') {
    event.respondWith(
      fetch(request)
        .then((response) => {
          const contentType = (response && response.headers.get('content-type')) || '';
          if (
            response &&
            response.status === 200 &&
            !response.redirected &&
            contentType.includes('text/html')
          ) {
            const responseClone = response.clone();
            caches.open(CACHE_NAME).then((cache) => cache.put('/', responseClone));
          }
          return response;
        })
        .catch(async () => {
          const cachedRoot = await caches.match('/');
          if (cachedRoot) return cachedRoot;
          const cachedIndex = await caches.match('/index.html');
          if (cachedIndex) return cachedIndex;

          return new Response(
            `<!DOCTYPE html>
            `<html lang="en">
            <head>
              <meta charset="utf-8">
              <meta name="viewport" content="width=device-width, initial-scale=1">
              <meta name="color-scheme" content="light dark">
              <title>Offline | jynko Git Server</title>
              <style>
                :root { color-scheme: light dark; }
                body { font-family: system-ui, -apple-system, sans-serif; display: flex; align-items: center; justify-content: center; min-height: 100vh; margin: 0; background-color: #fafafa; background-color: light-dark(#fafafa, #09090b); color: #262626; color: light-dark(#262626, #e5e5e5); text-align: center; padding: 1.5rem; }
                .card { background: #ffffff; background: light-dark(#fff, #18181b); padding: 2rem; border-radius: 0.25rem; border: 1px solid #e4e4e7; border-color: light-dark(#e4e4e7, #303036); max-width: 420px; box-shadow: 0 1px 2px rgb(0 0 0 / 0.06); }
                h1 { font-size: 1.125rem; font-weight: 600; margin: 0 0 0.5rem; }
                p { color: #71717a; color: light-dark(#71717a, #a1a1aa); font-size: 0.875rem; line-height: 1.5; margin: 0 0 1.5rem; }
                button { background: #262626; background: light-dark(#262626, #e5e5e5); color: #fafafa; color: light-dark(#fafafa, #18181b); border: 1px solid transparent; padding: 0.5rem 1.25rem; border-radius: 0.25rem; font-weight: 500; font-size: 0.875rem; cursor: pointer; }
              </style>
            </head>
            <body>
              <div class="card">
                <h1>You're currently offline</h1>
                <p>jynko Git Server requires a network connection to communicate with repositories. Check your connection and try again.</p>
                <button onclick="window.location.reload()">Retry Connection</button>
              </div>
            </body>
            </html>`,
            {
              headers: { 'Content-Type': 'text/html; charset=utf-8' }
            }
          );
        })
    );
    return;
  }

  // Static assets (CSS, JS, Fonts, Images) — Stale-While-Revalidate
  event.respondWith(
    caches.match(request).then((cachedResponse) => {
      const fetchPromise = fetch(request)
        .then((networkResponse) => {
          if (
            networkResponse &&
            networkResponse.status === 200 &&
            (networkResponse.type === 'basic' || networkResponse.type === 'cors')
          ) {
            const responseClone = networkResponse.clone();
            caches.open(CACHE_NAME).then((cache) => {
              cache.put(request, responseClone);
            });
          }
          return networkResponse;
        })
        .catch(() => cachedResponse || Response.error());

      return cachedResponse || fetchPromise;
    })
  );
});

// Handle update activation and auth cache clearing from client
self.addEventListener('message', (event) => {
  if (!event.data) {
    return;
  }
  if (event.data.action === 'SKIP_WAITING') {
    self.skipWaiting();
    return;
  }
  if (event.data.action === 'CLEAR_AUTH_CACHE') {
    event.waitUntil(
      caches.keys()
        .then((keys) => Promise.all(keys.map((key) => caches.delete(key))))
        .then(() => {
          if (event.ports && event.ports[0]) {
            event.ports[0].postMessage({ cleared: true });
          }
        })
    );
  }
});
