// Iglu's service worker (spec §29.4). The build puts VERSION and SHELL above
// this line: the release's hash and the app-shell files to keep.
// It caches only the shell (scripts, styles, fonts, icons and the offline
// page). API calls, sign-in, workspaces and anything off this origin pass by
// untouched, so no user data is ever stored.
/* global VERSION, SHELL */
const CACHE = `iglu-shell-${VERSION}`
const OFFLINE = '/offline.html'
const shell = new Set(SHELL)
const passBy = /^\/(api|auth|w)(\/|$)/

self.addEventListener('install', (event) => {
  event.waitUntil(caches.open(CACHE).then((cache) => cache.addAll(SHELL)))
})

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k.startsWith('iglu-shell-') && k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  )
})

// The page sends "update" when someone chooses to reload into a new release.
self.addEventListener('message', (event) => {
  if (event.data === 'update') self.skipWaiting()
})

self.addEventListener('fetch', (event) => {
  const request = event.request
  if (request.method !== 'GET') return
  const url = new URL(request.url)
  if (url.origin !== self.location.origin || passBy.test(url.pathname)) return
  if (shell.has(url.pathname)) {
    event.respondWith(caches.match(request, { ignoreSearch: true }).then((hit) => hit || fetch(request)))
  } else if (request.mode === 'navigate') {
    event.respondWith(fetch(request).catch(() => caches.match(OFFLINE).then((page) => page || Response.error())))
  }
})
