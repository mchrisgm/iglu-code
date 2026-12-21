/** The service worker's side of the page (spec §29.4): register it, offer new releases, and forget it on sign-out. */

type Listener = (apply: (() => void) | undefined) => void

let listeners: Listener[] = []
let pending: (() => void) | undefined
let started = false
let asked = false // someone chose to reload into the new release

const offer = (worker: ServiceWorker) => {
  pending = () => {
    asked = true
    worker.postMessage('update')
  }
  for (const l of listeners) l(pending)
}

/** How often an open page asks whether a new release is out. */
const checkEvery = 30 * 60 * 1000

/** Registers the worker once; listeners hear of a waiting release with the function that applies it. */
export function watchForUpdates(listener: Listener): () => void {
  listeners.push(listener)
  if (pending) listener(pending)
  if (!started && 'serviceWorker' in navigator && import.meta.env.PROD) {
    started = true
    navigator.serviceWorker.register('/sw.js', { scope: '/' }).then((reg) => {
      if (reg.waiting && navigator.serviceWorker.controller) offer(reg.waiting)
      reg.addEventListener('updatefound', () => {
        const worker = reg.installing
        worker?.addEventListener('statechange', () => {
          if (worker.state === 'installed' && navigator.serviceWorker.controller) offer(worker)
        })
      })
      setInterval(() => void reg.update().catch(() => {}), checkEvery)
    }, () => {}) // no worker (a private window, or blocked by policy): the app works without it
    // Only a reload someone asked for: the first install also changes the controller.
    navigator.serviceWorker.addEventListener('controllerchange', () => {
      if (asked) window.location.reload()
    })
  }
  return () => {
    listeners = listeners.filter((l) => l !== listener)
  }
}

/** On sign-out: drop the cached shell and the worker, so nothing of this session stays behind. */
export async function forgetOffline(): Promise<void> {
  try {
    if ('caches' in window) await Promise.all((await caches.keys()).filter((k) => k.startsWith('iglu-')).map((k) => caches.delete(k)))
    if ('serviceWorker' in navigator) await Promise.all((await navigator.serviceWorker.getRegistrations()).map((r) => r.unregister()))
  } catch {
    // Storage switched off or already gone: nothing is left to clear.
  }
}
