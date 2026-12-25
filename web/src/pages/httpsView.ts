import type { components } from '../api/schema'

export type HomeHttps = components['schemas']['HomeHttps']
export type Device = 'windows' | 'macos' | 'ios' | 'android' | 'linux'

export const devices: { id: Device; name: string }[] = [
  { id: 'windows', name: 'Windows' },
  { id: 'macos', name: 'Mac' },
  { id: 'ios', name: 'iPhone or iPad' },
  { id: 'android', name: 'Android' },
  { id: 'linux', name: 'Linux' },
]

/** The kind of device that a browser runs on. An iPad calls itself a Mac, but no Mac has a touch screen. */
export function deviceOf(userAgent: string, touchPoints: number): Device {
  if (/Android/.test(userAgent)) return 'android'
  if (/iPhone|iPad/.test(userAgent) || (/Macintosh/.test(userAgent) && touchPoints > 1)) return 'ios'
  if (/Windows/.test(userAgent)) return 'windows'
  return /Macintosh/.test(userAgent) ? 'macos' : 'linux'
}

/** Iglu over HTTPS at the address in use, on the page that was asked for if that is one of its own, or of an app on another port. */
export function target(at: { host: string }, to: string | null): string {
  const home = new URL(`https://${at.host}/`)
  const page = to && URL.canParse(to, home) ? new URL(to, home) : home
  return page.protocol === 'https:' && page.hostname === home.hostname && page.pathname !== '/https' ? page.href : home.href
}

/** Whether this browser opens Iglu, and what is on its ports, over HTTPS without a warning. Its answer stays closed to the page, which does not need it. */
export const trusts = (): Promise<boolean> =>
  fetch(`https://${window.location.host}/healthz`, { mode: 'no-cors', cache: 'no-store', credentials: 'omit' }).then(
    () => true,
    () => false,
  )
