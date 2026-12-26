import { spawn, spawnSync, type ChildProcess } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { mkdtemp, readdir, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import type { Browser, Page, TestInfo } from '@playwright/test'
import { Assistant } from './assistant'
import { clientAddress, expect, overflow, scan, settled, test as base } from './helpers'

// Iglu for one person at home: the first start in the browser, the passcode
// and Home settings (home spec §44 to §46, §57.5 criteria 1 to 6).

const passcode = '246810'

/** Starts an Iglu on a new database, and answers once it serves the first start or the app. It takes the place of the one before it. */
const test = base.extend<{ iglu: (env: Record<string, string>) => Promise<void> }>({
  iglu: async ({}, use) => {
    const admin = process.env.IGLU_TEST_DATABASE_URL ?? 'postgres://iglu:iglu@127.0.0.1:5432/iglu?sslmode=disable'
    const names: string[] = []
    let server: ChildProcess | undefined
    const stop = async () => {
      if (!server || server.exitCode !== null) return
      const ended = new Promise((done) => server!.once('exit', done))
      server.kill()
      await ended
    }
    await use(async (env) => {
      await stop()
      const database = new URL(admin)
      database.pathname += `_home_${randomBytes(4).toString('hex')}`
      names.push(database.pathname.slice(1))
      let log = ''
      const started = (server = spawn('../bin/iglu-server', {
        env: { ...process.env, IGLU_MOCK: '1', IGLU_DATABASE_URL: database.href, TRUSTED_PROXY_CIDRS: '127.0.0.1/32,::1/128', DATA_ALLOWED_CIDRS: '10.20.0.0/16', ...env },
        stdio: ['ignore', 'pipe', 'pipe'],
      }))
      for (const out of [started.stdout, started.stderr]) out.on('data', (d: Buffer) => (log = (log + d.toString()).slice(-20_000)))
      await expect
        .poll(() => (started.exitCode !== null ? `it ended: ${log}` : fetch('http://localhost:8787/healthz').then((r) => `${r.status}`, String)), { timeout: 30_000, message: 'Iglu starts' })
        .toBe('200')
    })
    await stop()
    // shortcut: on a machine without PostgreSQL's own programs the databases stay until `make db-down`.
    for (const name of names) spawnSync('dropdb', ['--if-exists', '--force', `--maintenance-db=${admin}`, name])
  },
})

const sound = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

/** Checks the page, and keeps a picture of it for the pull request. */
async function look(page: Page, info: TestInfo, name: string) {
  await sound(page)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/home-${name}-${info.project.name}.png` })
}

const next = (page: Page) => page.locator('[data-tour="set-up-next"]').click()
const question = (page: Page, name: string) => expect(page.getByRole('heading', { level: 1, name })).toBeFocused()

async function type(page: Page, code: string) {
  await page.getByLabel('Passcode', { exact: true }).fill(code)
  await page.getByRole('button', { name: 'Open Iglu' }).click()
}

async function enter(page: Page) {
  await page.goto('/')
  await type(page, passcode)
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible()
}

/** A page of another device in the same home. */
async function device(browser: Browser, name: string) {
  const context = await browser.newContext({ extraHTTPHeaders: { 'X-Forwarded-For': clientAddress(name) } })
  return context.newPage()
}

test('one person sets Iglu up in the browser and starts using it', async ({ page, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'first-start' })
  await page.goto('/')
  await expect(page.getByRole('heading', { level: 1, name: 'Welcome to Iglu' })).toBeVisible()
  await look(page, info, 'set-up-welcome')
  await next(page)

  await question(page, 'Who will use Iglu?')
  await next(page)
  await expect(page.getByRole('alert')).toBeVisible()
  await page.getByLabel('Just me, at home').check()
  await look(page, info, 'set-up-who')
  await next(page)

  await question(page, 'About you')
  await page.getByLabel('Your name').fill('Robin')
  await page.getByLabel('Passcode', { exact: true }).fill('123456')
  await page.getByLabel('The passcode again').fill('123456')
  await next(page)
  await expect(page.getByLabel('Passcode', { exact: true })).toBeFocused()
  await page.getByLabel('Passcode', { exact: true }).fill(passcode)
  await page.getByLabel('The passcode again').fill(passcode)
  await look(page, info, 'set-up-you')
  await next(page)

  await question(page, 'Your Proxmox server')
  await page.getByLabel('Address').fill('192.168.1.10')
  await page.getByLabel('Token ID').fill('iglu@pve!iglu')
  await page.getByLabel('Token secret').fill('right')
  await page.getByRole('button', { name: 'Connect' }).click()
  await expect(page.getByRole('heading', { name: 'Is this your server?' })).toBeVisible()
  await look(page, info, 'set-up-certificate')
  await page.getByRole('button', { name: 'Yes, trust it' }).click()
  await expect(page.getByLabel('Storage for your igloos')).toBeVisible()
  await look(page, info, 'set-up-server')
  await next(page)

  await question(page, 'Choose your features')
  await expect(page.getByRole('switch', { checked: false })).toHaveCount(0)
  await page.getByRole('switch', { name: 'Docker' }).uncheck()
  await look(page, info, 'set-up-features')
  await next(page)

  await question(page, 'Your GitHub repositories')
  await look(page, info, 'set-up-github')
  await page.getByLabel('GitHub token').fill('github_pat_x')
  await next(page)

  await question(page, 'Ready?')
  await expect(page.getByRole('main')).toContainText('All on except Docker')
  await look(page, info, 'set-up-ready')
  await next(page)

  // Iglu goes on into its normal start by itself, and this device is in.
  await expect(page.getByRole('heading', { level: 1, name: 'Iglu is ready' })).toBeVisible({ timeout: 30_000 })
  await look(page, info, 'set-up-done')
  await page.getByRole('button', { name: 'Start using Iglu' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible()
  await page.getByRole('link', { name: 'Home settings' }).click()
  await expect(page.getByRole('switch', { name: 'Docker' })).not.toBeChecked()
  await page.getByRole('link', { name: 'GitHub', exact: true }).click()
  await expect(page.getByText('robin-demo')).toBeVisible()
  await page.getByRole('link', { name: 'Proxmox', exact: true }).click()
  await expect(page.getByText('192.168.1.10')).toBeVisible()
  // The first start is over for everybody.
  await page.goto('/set-up')
  await expect(page).toHaveURL('/')
  expect((await page.request.get('/api/first-start')).status()).toBe(404)
})

test('whoever leaves Proxmox for later finds it on the dashboard', async ({ page, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'first-start' })
  await page.goto('/')
  await next(page)
  await page.getByLabel('Just me, at home').check()
  await next(page)
  await page.getByLabel('Your name').fill('Robin')
  await page.getByLabel('Passcode', { exact: true }).fill(passcode)
  await page.getByLabel('The passcode again').fill(passcode)
  await next(page)
  await question(page, 'Your Proxmox server')
  await page.getByRole('button', { name: 'Set up later' }).click()
  await question(page, 'Choose your features')
  await next(page)
  await page.getByRole('button', { name: 'Set up later' }).click()
  await question(page, 'Ready?')
  await next(page)
  await page.getByRole('button', { name: 'Start using Iglu' }).click({ timeout: 30_000 })
  await expect(page.getByRole('heading', { name: 'Connect your Proxmox server' })).toBeVisible()
  await look(page, info, 'no-proxmox')
  await page.getByRole('link', { name: 'Connect Proxmox' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Proxmox' })).toBeVisible()
})

test('the first start asks for its code, and a reload keeps the answers but no secret', async ({ page, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'first-start', IGLU_SETUP_CODE: 'snow-fox' })
  await page.goto('/')
  await page.getByLabel('Setup code').fill('wrong')
  await page.getByRole('button', { name: 'Continue' }).click()
  await expect(page.getByText('That is not the setup code.')).toBeVisible()
  await look(page, info, 'set-up-code')
  // The installer's link carries the code, and the address forgets it.
  await page.goto('/set-up#code=snow-fox')
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Welcome to Iglu' })).toBeVisible()
  expect(page.url()).not.toContain('snow-fox')

  await next(page)
  await page.getByLabel('Just me, at home').check()
  await next(page)
  await page.getByLabel('Your name').fill('Robin')
  await page.getByLabel('Passcode', { exact: true }).fill(passcode)
  await page.getByLabel('The passcode again').fill(passcode)
  await next(page)
  await page.getByRole('button', { name: 'Set up later' }).click()
  await question(page, 'Choose your features')
  expect(await page.evaluate(() => JSON.stringify({ ...sessionStorage, ...localStorage }))).not.toContain(passcode)
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'About you' })).toBeVisible()
  await expect(page.getByLabel('Your name')).toHaveValue('Robin')
  await expect(page.getByLabel('Passcode', { exact: true })).toHaveValue('')
})

test('a company says where Iglu is and how people sign in', async ({ page, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'first-start' })
  await page.goto('/')
  await next(page)
  await page.getByLabel('My team or company').check()
  await next(page)
  await question(page, 'Where people find Iglu')
  await page.getByLabel('Address of Iglu').fill('https://iglu.firm.example')
  await page.getByLabel('Domain for workspaces').fill('ws.iglu.firm.example')
  await look(page, info, 'set-up-company-address')
  await next(page)
  await question(page, 'How people sign in')
  await expect(page.getByText('https://iglu.firm.example/auth/callback/microsoft')).toBeVisible()
  await page.getByLabel('Tenant ID').fill('11111111-1111-4111-8111-111111111111')
  await page.getByLabel('Client ID').fill('22222222-2222-4222-8222-222222222222')
  await page.getByLabel('Client secret').fill('a secret')
  await page.getByLabel('First admin').fill('robin@firm.example')
  await look(page, info, 'set-up-company-sign-in')
  await next(page)
  await question(page, 'Your Proxmox server')
  await page.getByRole('button', { name: 'Set up later' }).click()
  await question(page, 'Ready?')
  await look(page, info, 'set-up-company-ready')
  await next(page)
  await expect(page.getByRole('heading', { level: 1, name: 'Iglu is ready' })).toBeVisible({ timeout: 30_000 })
  await expect(page.getByText('https://iglu.firm.example')).toBeVisible()
  await expect.poll(async () => (await (await page.request.get('/auth/providers')).json()).home).toBe(false)
})

test('a home asks a new device for the passcode once, and has no parts for other people', async ({ page, browser, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'home' })
  await page.goto('/')
  await type(page, '111111')
  await expect(page.getByText('That is not the passcode')).toBeVisible()
  await look(page, info, 'passcode')
  await type(page, passcode)
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible()
  await look(page, info, 'dashboard')
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible()
  const top = page.getByRole('banner')
  for (const name of ['Admin', 'Requests', 'Shared with me']) await expect(top.getByRole('link', { name, exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Sign out' })).toHaveCount(0)

  // Changing the passcode puts the other devices out, not this one.
  const phone = await device(browser, `${info.testId} phone`)
  await enter(phone)
  await page.goto('/home-settings/passcode')
  await page.getByLabel('Passcode now').fill('111111')
  await page.getByLabel('New passcode', { exact: true }).fill('snow fox 9')
  await page.getByLabel('New passcode again').fill('snow fox 9')
  await page.getByRole('button', { name: 'Change passcode' }).click()
  await expect(page.getByLabel('Passcode now')).toBeFocused()
  await look(page, info, 'passcode-and-devices')
  await page.getByLabel('Passcode now').fill(passcode)
  await page.getByRole('button', { name: 'Change passcode' }).click()
  await expect(page.getByText('Passcode changed.')).toBeVisible()
  await phone.reload()
  await expect(phone.getByRole('heading', { level: 1, name: 'Enter your passcode' })).toBeVisible()
  await phone.context().close()

  await page.getByRole('switch', { name: 'Take the passcode from anywhere' }).click()
  await page.getByRole('dialog').getByLabel('Your passcode').fill('snow fox 9')
  await look(page, info, 'passcode-anywhere')
  await page.getByRole('button', { name: 'Take it from anywhere' }).click()
  await expect(page.getByRole('switch', { name: 'Take the passcode from anywhere' })).toBeChecked()

  await page.getByRole('button', { name: 'Forget this device' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Enter your passcode' })).toBeVisible()
  await page.goto('/home-settings')
  await expect(page.getByRole('heading', { level: 1, name: 'Enter your passcode' })).toBeVisible()
})

test('a feature that is switched off is gone from the app and from its API', async ({ page, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'home' })
  await enter(page)
  await page.getByRole('link', { name: 'Home settings' }).click()
  await look(page, info, 'features')
  const saved = () => page.waitForResponse((r) => r.url().endsWith('/api/home/features') && r.request().method() === 'PUT' && r.ok())
  for (const name of ['Jobs', 'Websites']) {
    const done = saved()
    await page.getByRole('switch', { name }).click()
    await done
  }
  await page.goto('/jobs')
  await expect(page.getByText('The Jobs feature is off.')).toBeVisible()
  await sound(page)
  await page.goto('/')
  await page.getByRole('link', { name: 'energy-notebook', exact: true }).click()
  await page.getByRole('link', { name: 'Hosting' }).click()
  await expect(page.getByText('The Websites feature is off.')).toBeVisible()
  const id = new URL(page.url()).pathname.split('/').pop()
  const refused = await page.evaluate(
    (igloo) => fetch(`/api/igloos/${igloo}/jobs`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: 'mine', type: 'command', command: ['true'] }) }).then((r) => r.json()),
    id,
  )
  expect(refused.error).toBe('not_allowed')

  await page.getByRole('link', { name: 'Turn it on in Home settings' }).click()
  const done = saved()
  await page.getByRole('switch', { name: 'Websites' }).click()
  await done
  await page.goto(`/igloos/${id}?tab=hosting`)
  await expect(page.getByRole('heading', { name: 'Detected servers' })).toBeVisible()
})

test('apps and websites of an igloo open without a domain, each on a port of its own', async ({ page, context, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'home', IGLU_HOME_PORTS: '8800-8809' })
  await enter(page)
  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'home-dashboard' }) })
  const [code] = await Promise.all([page.waitForEvent('popup'), card.getByRole('link', { name: /^Open/ }).click()])
  await expect(code.getByRole('heading', { level: 1 })).toBeVisible()
  const port = (p: Page) => new URL(p.url()).port
  expect(port(code)).toMatch(/^880\d$/)
  await code.reload()
  await expect(code.getByRole('heading', { level: 1 })).toBeVisible()

  // The browser sends Iglu's cookie along with what an igloo's page asks of
  // Iglu, which refuses: the owner stays signed in below.
  const refused = await context.request.post('http://localhost:8787/auth/logout', { headers: { Origin: new URL(code.url()).origin } })
  expect(refused.status()).toBe(403)

  await card.getByRole('link', { name: 'home-dashboard', exact: true }).click()
  await page.getByRole('link', { name: 'Hosting' }).click()
  await page.getByRole('list', { name: 'Detected servers' }).getByRole('listitem').filter({ hasText: '8501 · streamlit' }).getByRole('button', { name: 'Name it…' }).click()
  const dialog = page.getByRole('dialog', { name: 'Host a site' })
  await dialog.getByRole('textbox', { name: 'Name' }).fill('kitchen')
  await expect(dialog.getByText('This name is free.')).toBeVisible()
  await dialog.getByRole('button', { name: 'Host it' }).click()
  const address = page.getByRole('list', { name: 'This igloo’s sites' }).getByRole('link', { name: /^http:\/\/localhost:880\d\/$/ })
  await expect(address).toBeVisible()
  await expect(page.getByRole('main')).toContainText('only you. Same rules as this igloo.')
  await look(page, info, 'sites')
  const [site] = await Promise.all([page.waitForEvent('popup'), address.click()])
  await expect(site.getByRole('heading', { level: 1 })).toBeVisible()
  expect(port(site)).not.toBe(port(code))

  // A device that has not entered the passcode is asked for it, and then sees the site.
  await context.clearCookies()
  await page.goto(site.url())
  await type(page, passcode)
  await expect(page).toHaveURL(site.url())
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
})

test('HTTPS with a certificate of Iglu’s own: made, trusted by a device, and then the only way in', async ({ page, browser, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'home', IGLU_HOME_PORTS: '8800-8809' })
  const secure = 'https://localhost:8787'
  await enter(page)
  await page.goto('/home-settings/https')
  await page.getByRole('button', { name: 'Make a certificate' }).click()
  await expect(page.getByText('The certificate is ready.')).toBeVisible()
  await page.getByLabel('This device is').selectOption({ label: 'Mac' })
  await expect(page.getByText('Always Trust')).toBeVisible()
  await look(page, info, 'https')
  const [file] = await Promise.all([page.waitForEvent('download'), page.getByRole('link', { name: 'Download certificate' }).click()])
  expect(file.suggestedFilename()).toBe('iglu.crt')
  await page.getByRole('button', { name: 'Continue with HTTPS' }).click()
  await expect(page.getByRole('alert')).toContainText('does not trust the certificate yet')

  // A device that trusts the certificate goes on, and enters the passcode over HTTPS.
  const trusting = await browser.newContext({ ignoreHTTPSErrors: true, baseURL: secure, extraHTTPHeaders: { 'X-Forwarded-For': clientAddress(`${info.testId} trusting`) } })
  const trusted = await trusting.newPage()
  await trusted.goto('http://localhost:8787/https?to=/home-settings/https')
  await expect(trusted).toHaveURL(/^https:.*sign-in/)
  await type(trusted, passcode)
  await expect(trusted.getByText('This device uses HTTPS.')).toBeVisible()
  await expect(trusted.getByText('http://localhost:8787/https')).toBeVisible()
  await trusted.getByRole('switch', { name: 'Use HTTPS only' }).click()
  await expect(trusted.getByText('Iglu now takes HTTPS only.')).toBeVisible()
  await look(trusted, info, 'https-only')
  await trusted.goto('/')
  await trusted.getByRole('button', { name: 'Skip for now' }).click()
  const [code] = await Promise.all([
    trusted.waitForEvent('popup'),
    trusted.getByRole('listitem').filter({ has: trusted.getByRole('heading', { name: 'home-dashboard' }) }).getByRole('link', { name: /^Open/ }).click(),
  ])
  await expect(code.getByRole('heading', { level: 1 })).toBeVisible()
  expect(code.url()).toMatch(/^https:\/\/localhost:880\d\//)

  // Over plain HTTP, that device is taken to the same page over HTTPS, and one that does not trust it gets the steps.
  await trusted.goto('http://localhost:8787/jobs')
  await expect(trusted).toHaveURL(`${secure}/jobs`)
  await expect(trusted.getByRole('heading', { level: 1, name: 'Jobs' })).toBeVisible()
  const app = code.url().replace('https:', 'http:')
  await code.goto(app)
  await expect(code).toHaveURL(app.replace('http:', 'https:'))
  await page.goto(app)
  await expect(page).toHaveURL(/^http:\/\/localhost:8787\/https\?to=/)
  await page.goto('/jobs')
  await expect(page.getByRole('heading', { level: 1, name: 'Open Iglu with HTTPS' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Download certificate' })).toBeVisible()
  await look(page, info, 'https-device')
  await trusting.close()
})

test('an AI assistant asks for the passcode, and then does in a home what its owner can', async ({ page, request, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'home' })
  // It opens a browser that Iglu has not met: the request waits behind the passcode.
  const assistant = new Assistant(request, 'Claude')
  await page.route('http://127.0.0.1:4719/**', (route) => route.fulfill({ contentType: 'text/html', body: '<h1>Back at the assistant</h1>' }))
  const asked = await assistant.start()
  await page.goto(asked)
  await expect(page.getByRole('heading', { level: 1, name: 'Enter your passcode' })).toBeVisible()
  await type(page, '111111')
  await expect(page.getByText('That is not the passcode')).toBeVisible()
  await type(page, passcode)
  await expect(page.getByRole('heading', { name: 'Claude asks to use Iglu as you' })).toBeVisible()
  await expect(page).toHaveURL(asked)
  await look(page, info, 'assistant-connect')
  const answer = assistant.answer(page)
  await page.getByRole('button', { name: 'Connect', exact: true }).click()
  await assistant.finish(await answer)
  await expect(page.getByRole('heading', { name: 'Back at the assistant' })).toBeVisible()
  expect(await assistant.call('list_igloos')).toBeTruthy()

  await page.goto('/profile')
  const section = page.locator('[data-tour="profile-assistants"]')
  await expect(section).toContainText('http://localhost:8787/mcp')
  await section.getByRole('button', { name: 'Make a key' }).click()
  await page.getByLabel('Name').fill('Laptop')
  await page.getByLabel('Change how Iglu is set up').check()
  await look(page, info, 'assistant-key')
  await page.getByRole('button', { name: 'Make key' }).click()
  const key = await page.getByRole('dialog').getByLabel('key', { exact: true }).textContent()
  await page.getByRole('button', { name: 'Done' }).click()
  await expect(section).toContainText('Works in Iglu as you, and changes how it is set up')
  await expect(section.getByRole('button', { name: /Confirm admin access/ })).toHaveCount(0)
  assistant.use(key!.trim())
  expect(JSON.stringify(await assistant.call('call_operation', { operation: 'getHomeFeatures' }))).toContain('AI assistants')

  await page.goto('/home-settings')
  const saved = page.waitForResponse((r) => r.url().endsWith('/api/home/features') && r.request().method() === 'PUT' && r.ok())
  await page.getByRole('switch', { name: 'AI assistants' }).click()
  await saved
  await page.goto('/profile')
  await expect(section).toContainText('The AI assistants feature is off.')
})

test('Proxmox and GitHub are connected and changed in Home settings', async ({ page, iglu }, info) => {
  await iglu({ IGLU_DEMO: 'home' })
  await enter(page)
  await page.goto('/home-settings/proxmox')
  await page.getByLabel('Address').fill('192.168.1.10')
  await page.getByLabel('Token ID').fill('iglu@pve!iglu')
  await page.getByLabel('Token secret').fill('right')
  await page.getByRole('button', { name: 'Connect' }).click()
  await page.getByRole('button', { name: 'Yes, trust it' }).click()
  await expect(page.getByLabel('Storage for your igloos')).toBeVisible()
  await look(page, info, 'proxmox')
  await page.getByRole('button', { name: 'Use this server' }).click()
  // Iglu starts again with it, which this device outlives.
  await expect(page.getByText('Saved. Iglu uses this server now.')).toBeVisible({ timeout: 45_000 })
  await expect(page.getByRole('main')).toContainText('https://192.168.1.10:8006')
  await sound(page)

  await page.goto('/home-settings/github')
  await expect(page.getByText('robin-demo')).toBeVisible()
  await page.getByRole('button', { name: 'Disconnect' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Disconnect' }).click()
  await expect(page.getByLabel('GitHub token')).toBeVisible()
  await look(page, info, 'github')
  await page.getByLabel('GitHub token').fill('wrong')
  await page.getByRole('button', { name: 'Connect' }).click()
  await expect(page.getByLabel('GitHub token')).toHaveAttribute('aria-invalid', 'true')
  await page.getByLabel('GitHub token').fill('github_pat_x')
  await page.getByRole('button', { name: 'Connect' }).click()
  await expect(page.getByText('Connected as robin-demo.')).toBeVisible()
})

test('a home is backed up, by hand and every day, and comes back on another server', async ({ page, iglu }, info) => {
  test.setTimeout(90_000) // two servers
  const folder = await mkdtemp(join(tmpdir(), 'iglu-backups-'))
  await iglu({ IGLU_DEMO: 'home' })
  await enter(page)
  await page.goto('/home-settings/backups')
  await look(page, info, 'backups-first')
  await page.getByLabel('Passphrase', { exact: true }).fill('too short')
  await page.getByLabel('Passphrase again').fill('too short')
  await page.getByLabel('Your passcode').fill(passcode)
  await page.getByRole('button', { name: 'Save passphrase' }).click()
  await expect(page.getByLabel('Passphrase', { exact: true })).toBeFocused()
  await page.getByLabel('Passphrase', { exact: true }).fill('seven snow foxes 7')
  await page.getByLabel('Passphrase again').fill('seven snow foxes 7')
  await page.getByLabel('Your passcode').fill('111111')
  await page.getByRole('button', { name: 'Save passphrase' }).click()
  await expect(page.getByLabel('Your passcode')).toBeFocused()
  await page.getByLabel('Your passcode').fill(passcode)
  await page.getByRole('button', { name: 'Save passphrase' }).click()

  const [file] = await Promise.all([page.waitForEvent('download'), page.getByRole('link', { name: 'Download a backup' }).click()])
  expect(file.suggestedFilename()).toMatch(/^iglu-backup-.*\.tar\.gz\.age$/)
  const backup = await file.path()

  await page.getByLabel('Folder on the server').fill('backups')
  await page.getByRole('button', { name: 'Back up every day' }).click()
  await expect(page.getByLabel('Folder on the server')).toHaveAttribute('aria-invalid', 'true')
  await page.getByLabel('Folder on the server').fill(folder)
  await page.getByRole('button', { name: 'Back up every day' }).click()
  await expect(page.getByText('Last backup:')).toBeVisible()
  expect(await readdir(folder)).toHaveLength(1)
  await look(page, info, 'backups')
  await page.getByRole('button', { name: 'Stop' }).click()
  await expect(page.getByRole('button', { name: 'Back up every day' })).toBeVisible()

  // Another server, that nobody has set up.
  await iglu({ IGLU_DEMO: 'first-start' })
  await page.goto('/')
  await page.getByLabel('Restore from a backup').check()
  await next(page)
  await question(page, 'Restore from a backup')
  await next(page)
  await expect(page.getByLabel('Backup file')).toBeFocused()
  await page.getByLabel('Backup file').setInputFiles(backup)
  await page.getByLabel('Passphrase').fill('seven snow foxes 8')
  await next(page)
  await expect(page.getByText('That is not the passphrase of this backup.')).toBeVisible()
  await look(page, info, 'set-up-restore')
  await page.getByLabel('Passphrase').fill('seven snow foxes 7')
  await next(page)
  await question(page, 'Is this the one?')
  await expect(page.getByRole('main')).toContainText('Robin')
  await look(page, info, 'set-up-restore-check')
  await page.getByRole('button', { name: 'Back' }).click()
  await question(page, 'Restore from a backup')
  await next(page) // the file and the passphrase are still there
  await question(page, 'Is this the one?')
  await next(page)
  await expect(page.getByRole('heading', { level: 1, name: 'Iglu is back' })).toBeVisible({ timeout: 45_000 })
  await look(page, info, 'set-up-restored')
  await page.getByRole('button', { name: 'Open Iglu' }).click()
  await type(page, passcode)
  await expect(page.getByRole('link', { name: 'home-dashboard', exact: true })).toBeVisible()

  // The same Proxmox server has the igloos. Another one would have lost them.
  await page.goto('/home-settings/backups')
  await expect(page.getByRole('heading', { name: 'Back up now' })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Missing igloos' })).toBeHidden()
  const stuck = { id: '00000000-0000-4000-8000-000000000003', name: 'photo-sorter', why: 'It has no backup on your Proxmox server.' }
  const lost = ['energy-notebook', 'home-dashboard'].map((name, i) => ({ id: `00000000-0000-4000-8000-00000000000${i}`, name, backup_at: '2026-12-24T02:10:00Z' }))
  await page.route('**/api/home/backup/igloos', (route) => route.fulfill({ json: { igloos: route.request().method() === 'POST' ? [stuck] : [...lost, stuck] } }))
  await page.reload()
  await expect(page.getByRole('list', { name: 'Missing igloos' })).toContainText('home-dashboard')
  await look(page, info, 'backups-lost')
  await page.getByRole('button', { name: 'Bring back 2 igloos' }).click()
  await expect(page.getByText('They come back one after the other.')).toBeVisible()
  await expect(page.getByRole('list', { name: 'Missing igloos' })).not.toContainText('home-dashboard')
  await rm(folder, { recursive: true })
})

test('every page that a home offers opens, and none speaks of a firm’s people', async ({ page, context, iglu }, info) => {
  test.skip(info.project.name !== 'desktop', 'The same pages at another width: their own specs have those.')
  test.setTimeout(120_000)
  await iglu({ IGLU_DEMO: 'home' })
  await enter(page)
  await page.goto('/home-settings/advanced')
  const links = page.getByRole('main').getByRole('link')
  await expect(links.first()).toBeVisible()
  await look(page, info, 'advanced')
  const advanced = await links.evaluateAll((all) => all.map((a) => a.getAttribute('href') ?? ''))
  expect(advanced.length).toBeGreaterThan(15)

  const failed: string[] = []
  page.on('response', (r) => {
    if (r.status() >= 400) failed.push(`${page.url()}: ${r.status()} ${r.url()}`)
  })
  const own = ['/', '/projects', '/repos', '/jobs', '/usage', '/learn', '/help', '/profile', '/notifications', '/home-settings', '/home-settings/passcode', '/home-settings/https', '/home-settings/backups', '/home-settings/proxmox', '/home-settings/github']
  for (const [i, path] of [...own, ...advanced].entries()) {
    // Requests are limited for each address.
    if (i % 5 === 0) await context.setExtraHTTPHeaders({ 'X-Forwarded-For': clientAddress(`${info.testId} ${i}`) })
    await page.goto(path, { waitUntil: 'networkidle' })
    await expect(page.getByRole('heading', { level: 1 }), path).toBeVisible()
    await expect(page.getByText(/^Unable to|don’t have access/), path).toHaveCount(0)
    if (own.includes(path)) await expect(page.getByRole('main').getByText(/your (firm|admin|policies|group)|colleague/i), path).toHaveCount(0)
  }
  expect(failed).toEqual([])
})
