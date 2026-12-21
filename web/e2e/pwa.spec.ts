import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Spec §29.4: the installable app. The rest of the suite blocks the worker.
test.use({ serviceWorkers: 'allow' })

test('Iglu is installable: a manifest with icons from the palette', async ({ request }) => {
  const res = await request.get('/manifest.webmanifest')
  expect(res.headers()['content-type']).toBe('application/manifest+json')
  const m = await res.json()
  expect(m).toMatchObject({ name: 'Iglu', short_name: 'Iglu', display: 'standalone', start_url: '/', scope: '/', theme_color: '#0b1e33' })
  const sizes = m.icons.map((i: { sizes: string; purpose: string }) => `${i.sizes} ${i.purpose}`)
  expect(sizes).toEqual(expect.arrayContaining(['192x192 any', '512x512 any', '512x512 maskable']))
  for (const icon of m.icons) expect((await request.get(icon.src)).ok()).toBe(true)
})

test('the worker keeps only the app shell, shows the offline page, and is forgotten on sign-out', async ({ page, context }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await page.goto('/projects')
  await page.evaluate(() => navigator.serviceWorker.ready)
  await page.reload() // now the worker controls the page
  await expect(page.getByRole('heading', { name: 'Projects', level: 1 })).toBeVisible()

  const cached = await page.evaluate(async () => {
    const urls: string[] = []
    for (const key of await caches.keys()) for (const r of await (await caches.open(key)).keys()) urls.push(new URL(r.url).pathname)
    return urls
  })
  expect(cached).toContain('/offline.html')
  expect(cached.some((u) => u.startsWith('/assets/') && u.endsWith('.js'))).toBe(true)
  // Never an API answer, the page itself, or anything about the person.
  expect(cached.filter((u) => u.startsWith('/api') || u.startsWith('/auth') || u === '/' || u === '/projects')).toEqual([])

  await context.setOffline(true)
  await page.goto('/notifications')
  await expect(page.getByRole('heading', { name: 'You’re offline', level: 1 })).toBeVisible()
  await expect(page.getByText('Iglu needs the firm network')).toBeVisible()
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/offline-${testInfo.project.name}.png` })
  await context.setOffline(false)

  await page.goto('/projects')
  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/sign-in/)
  expect(await page.evaluate(async () => (await caches.keys()).filter((k) => k.startsWith('iglu-')))).toEqual([])
})

test('a new release offers a reload', async ({ page }, testInfo) => {
  // A deploy can't be staged against one server binary, and the browser fetches
  // a worker's script out of page.route's reach. So the page gets a stand-in
  // worker container that behaves as the browser's does when sw.js changes.
  await page.addInitScript(() => {
    type Fake = { addEventListener: (t: string, f: () => void) => void; emit: (t: string) => void; [k: string]: unknown }
    const fake = (o: Record<string, unknown>): Fake => {
      const l: Record<string, (() => void)[]> = {}
      return Object.assign(o, { addEventListener: (t: string, f: () => void) => (l[t] ??= []).push(f), emit: (t: string) => (l[t] ?? []).forEach((f) => f()) }) as Fake
    }
    const reg = fake({ waiting: null, installing: null, update: async () => {}, unregister: async () => true })
    const container = fake({ controller: {}, ready: Promise.resolve(reg), register: async () => reg, getRegistrations: async () => [reg] })
    Object.defineProperty(navigator, 'serviceWorker', { value: container })
    Object.assign(window, {
      deploy: () => {
        const worker = fake({
          state: 'installing',
          postMessage: (m: string) => {
            sessionStorage.setItem('applied', m)
            container.emit('controllerchange')
          },
        })
        reg.installing = worker
        reg.emit('updatefound')
        worker.state = 'installed'
        worker.emit('statechange')
      },
    })
  })
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await page.goto('/projects')
  await expect(page.getByRole('heading', { name: 'Projects', level: 1 })).toBeVisible()
  const toast = page.getByRole('status').filter({ hasText: 'A new version of Iglu is available.' })
  await expect(toast).toBeHidden()

  await page.evaluate(() => (window as unknown as { deploy: () => void }).deploy())
  await expect(toast).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/update-toast-${testInfo.project.name}.png` })
  await Promise.all([page.waitForEvent('load'), toast.getByRole('button', { name: 'Reload' }).click()])
  expect(await page.evaluate(() => sessionStorage.getItem('applied'))).toBe('update')
  await expect(page.getByRole('heading', { name: 'Projects', level: 1 })).toBeVisible()
  await expect(toast).toBeHidden()

  // "Later" puts it away until the next page load.
  await page.evaluate(() => (window as unknown as { deploy: () => void }).deploy())
  await toast.getByRole('button', { name: 'Later' }).click()
  await expect(toast).toBeHidden()
})
