import { expect, it } from 'vitest'
import { deviceOf, devices, target } from './httpsView'

it('knows the device from its browser', () => {
  const ua = (platform: string) => `Mozilla/5.0 (${platform}) AppleWebKit/537.36`
  expect(deviceOf(ua('Windows NT 10.0; Win64; x64'), 0)).toBe('windows')
  expect(deviceOf(ua('Macintosh; Intel Mac OS X 10_15_7'), 0)).toBe('macos')
  // An iPad says that it is a Mac, but has a touch screen.
  expect(deviceOf(ua('Macintosh; Intel Mac OS X 10_15_7'), 5)).toBe('ios')
  expect(deviceOf(ua('iPhone; CPU iPhone OS 18_4 like Mac OS X'), 5)).toBe('ios')
  expect(deviceOf(ua('Linux; Android 16; Pixel 9'), 5)).toBe('android')
  expect(deviceOf(ua('X11; Linux x86_64'), 0)).toBe('linux')
  expect(devices.map((d) => d.id).sort()).toEqual(['android', 'ios', 'linux', 'macos', 'windows'])
})

it('goes on to the page that was asked for, at the address with HTTPS', () => {
  const at = { protocol: 'http:', host: 'nas:8787' }
  expect(target(at, null)).toBe('https://nas:8787/')
  expect(target(at, '/igloos/abc?tab=files')).toBe('https://nas:8787/igloos/abc?tab=files')
  expect(target(at, 'https://nas:8800/lab?x=1')).toBe('https://nas:8800/lab?x=1') // an app's port
  for (const elsewhere of ['https://evil.example/', 'http://nas:8800/', 'https://nas@evil.example/', '//evil.example', '/\\evil.example', 'javascript:alert(1)', '/https']) expect(target(at, elsewhere)).toBe('https://nas:8787/')
})
