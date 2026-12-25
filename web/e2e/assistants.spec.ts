import { createHash, randomBytes } from 'node:crypto'
import type { APIRequestContext, Locator, Page } from '@playwright/test'
import { expect, overflow, removeIgloo, scan, settled, signInAs, skipFirstRun, test } from './helpers'

// Developers, one for each screen size, who have no igloo of their own in any other test.
const people: Record<string, string> = { desktop: 'Karl Kaya', 'phone-360': 'Lola Lee' }

type Answer = { result?: { tools?: { name: string }[]; isError?: boolean; content?: { text: string }[]; instructions?: string }; error?: { message: string } }

/** An assistant as Iglu meets one: it knows the address alone (extension spec §50 and §51). */
class Assistant {
  private readonly verifier = randomBytes(32).toString('base64url')
  private token = ''
  private asked = 0
  private client = ''
  // Nothing listens here: the test reads the answer off the address the browser goes to.
  private readonly back = 'http://127.0.0.1:4719/callback'
  constructor(
    private readonly request: APIRequestContext,
    private readonly name: string,
  ) {}

  /** Finds the sign-in from the 401 on, registers, and gives the address to open in the browser. */
  async start(): Promise<string> {
    const refused = await this.request.post('/mcp', { data: { jsonrpc: '2.0', id: 0, method: 'ping' } })
    expect(refused.status()).toBe(401)
    const resource = (await (await this.request.get(/resource_metadata="([^"]+)"/.exec(refused.headers()['www-authenticate'])![1])).json()) as { authorization_servers: string[] }
    const server = (await (await this.request.get(`${resource.authorization_servers[0]}/.well-known/oauth-authorization-server`)).json()) as Record<string, string>
    const registered = await this.request.post(server.registration_endpoint, { data: { client_name: this.name, redirect_uris: [this.back] } })
    expect(registered.status()).toBe(201)
    this.client = ((await registered.json()) as { client_id: string }).client_id
    return `${server.authorization_endpoint}?${new URLSearchParams({
      response_type: 'code',
      client_id: this.client,
      redirect_uri: this.back,
      code_challenge: createHash('sha256').update(this.verifier).digest('base64url'),
      code_challenge_method: 'S256',
      state: 'e2e',
    })}`
  }

  /** What the browser brings back once the person has decided. */
  answer = (page: Page) => page.waitForRequest((r) => r.url().startsWith(this.back)).then((r) => new URL(r.url()).searchParams)

  async finish(answer: URLSearchParams) {
    expect(answer.get('state')).toBe('e2e')
    const traded = await this.request.post('/api/oauth/token', {
      form: { grant_type: 'authorization_code', code: answer.get('code') ?? '', client_id: this.client, redirect_uri: this.back, code_verifier: this.verifier },
    })
    expect(traded.status(), await traded.text()).toBe(200)
    this.token = ((await traded.json()) as { access_token: string }).access_token
  }

  use(key: string) {
    this.token = key
  }

  async ask(method: string, params: unknown = {}): Promise<{ status: number; body: Answer }> {
    const res = await this.request.post('/mcp', {
      headers: { Authorization: `Bearer ${this.token}`, Accept: 'application/json, text/event-stream', 'MCP-Protocol-Version': '2025-06-18' },
      data: { jsonrpc: '2.0', id: ++this.asked, method, params },
      timeout: 60_000,
    })
    const text = await res.text()
    const line = text.split('\n').find((l) => l.startsWith('data:'))
    return { status: res.status(), body: res.ok() ? (JSON.parse(line ? line.slice(5) : text) as Answer) : {} }
  }

  async call(name: string, args: Record<string, unknown> = {}): Promise<Record<string, unknown>> {
    const { status, body } = await this.ask('tools/call', { name, arguments: args })
    expect(status).toBe(200)
    const text = body.result?.content?.[0].text ?? ''
    expect(body.result?.isError ?? false, `${name}: ${text || body.error?.message}`).toBe(false)
    return JSON.parse(text) as Record<string, unknown>
  }
}

async function checked(page: Page, what: Locator, name: string, project: string) {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await what.screenshot({ path: `../docs/screenshots/${name}-${project}.png` })
}

test('an assistant that knows only the address works in Iglu as the person who connects it', async ({ page, request }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const person = people[project]
  const name = `Assistant ${project}`
  const igloo = `made-by-ai-${project === 'desktop' ? 'd' : 'p'}`
  const assistant = new Assistant(request, name)
  await page.route('http://127.0.0.1:4719/**', (route) => route.fulfill({ contentType: 'text/html', body: '<h1>Back at the assistant</h1>' }))

  // It opens the browser, which is not signed in yet: the request survives the sign-in, and a newcomer's welcome waits.
  await page.goto(await assistant.start())
  await expect(page).toHaveURL(/\/sign-in$/)
  await page.getByRole('link', { name: 'Sign in with Microsoft' }).click()
  await page.getByRole('link', { name: person }).click()
  await expect(page.getByRole('heading', { name: `${name} asks to use Iglu as you` })).toBeVisible()
  await expect(page.getByText('A program on this computer')).toBeVisible()
  const work = page.getByRole('checkbox', { name: 'Make, change and delete igloos, and write and run code in them' })
  await expect(work).toBeChecked()
  await expect(page.getByRole('checkbox', { name: 'Use your admin access' })).toHaveCount(0) // there is none to give
  await checked(page, page.locator('main'), 'connect', project)

  const answer = assistant.answer(page)
  await page.getByRole('button', { name: 'Connect', exact: true }).click()
  await assistant.finish(await answer)
  await expect(page.getByRole('heading', { name: 'Back at the assistant' })).toBeVisible()
  await skipFirstRun(page)

  const { body } = await assistant.ask('tools/list')
  const tools = body.result?.tools?.map((t) => t.name) ?? []
  expect(tools).toEqual(expect.arrayContaining(['create_igloo', 'run_command', 'edit_file', 'call_operation']))

  // Set up, code, distribute.
  await page.goto('/')
  await removeIgloo(page, igloo)
  const { templates } = (await assistant.call('igloo_options')) as { templates: { id: string }[] }
  expect(templates.map((t) => t.id)).toContain('base')
  await assistant.call('create_igloo', { name: igloo, template: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 } })
  await expect.poll(async () => (await assistant.call('igloo_status', { igloo })).status, { timeout: 60_000, intervals: [1000] }).toBe('running')
  await assistant.call('write_file', { igloo, path: 'app.py', content: 'print("hello")\n' })
  await assistant.call('edit_file', { igloo, path: 'app.py', old_text: 'hello', new_text: 'hello from Iglu' })
  expect(await assistant.call('read_file', { igloo, path: 'app.py' })).toMatchObject({ text: 'print("hello from Iglu")\n' })
  expect(await assistant.call('run_command', { igloo, command: 'python app.py' })).toMatchObject({ running: false, exit_code: 0 })
  const id = (await assistant.call('igloo_status', { igloo })).id
  // A site's name is held for a week after it ends, so each run takes a new one.
  const publish = { operation: 'createIglooSite', path: { id }, body: { name: `${igloo}-${Date.now().toString(36)}`, type: 'live_port', port: 8000 } }
  const preview = await assistant.call('call_operation', publish)
  expect(preview).toMatchObject({ preview: { about: { name: igloo } } })
  expect(await assistant.call('call_operation', { ...publish, confirm: true, preview_token: preview.preview_token })).toMatchObject({ status: 201 })

  // The person sees it all, and ends it.
  await page.goto('/profile')
  const section = page.locator('[data-tour="profile-assistants"]')
  const row = section.getByRole('list', { name: 'Connected' }).getByRole('listitem').filter({ hasText: name }).first()
  await expect(row).toContainText('Works in Iglu as you')
  await expect(section.getByRole('list', { name: /^What AI assistants did/ })).toContainText('Create igloo site')
  await section.getByRole('combobox', { name: 'Assistant' }).selectOption('Codex')
  await expect(section.getByLabel('configuration', { exact: true })).toContainText('/mcp"')
  await section.getByRole('combobox', { name: 'Assistant' }).selectOption('Claude Code')
  await checked(page, section, 'profile-assistants', project)
  await row.getByRole('button', { name: `Disconnect ${name}` }).click()
  await expect(section.getByRole('status').filter({ hasText: `${name} is disconnected.` })).toBeFocused()
  expect((await assistant.ask('tools/list')).status).toBe(401)
  await page.goto('/')
  await removeIgloo(page, igloo)
})

test('a person refuses an assistant, and makes a key for another', async ({ page, request }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', people[project])
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.route('http://127.0.0.1:4719/**', (route) => route.fulfill({ contentType: 'text/html', body: '<h1>Back at the assistant</h1>' }))
  const unwanted = new Assistant(request, 'Unasked')
  await page.goto(await unwanted.start())
  const answer = unwanted.answer(page)
  await page.getByRole('button', { name: 'Refuse' }).click()
  expect((await answer).get('error')).toBe('access_denied')

  await page.goto('/connect?response_type=code&client_id=made-up&redirect_uri=https%3A%2F%2Fevil.example%2F')
  await expect(page.getByRole('alert')).toContainText('not registered with this Iglu')
  await checked(page, page.locator('main'), 'connect-problem', project)

  await page.goto('/profile')
  const section = page.locator('[data-tour="profile-assistants"]')
  await section.getByRole('button', { name: 'Make a key' }).click()
  const dialog = page.getByRole('dialog', { name: 'Make a key for an assistant' })
  await dialog.getByRole('button', { name: 'Make key' }).click()
  await expect(dialog.getByText('Enter a name for the key.')).toBeVisible()
  const name = `Nightly report ${project}`
  await dialog.getByRole('textbox', { name: 'Name' }).fill(name)
  await dialog.getByRole('checkbox', { name: 'Make, change and delete igloos' }).uncheck()
  await checked(page, dialog, 'assistant-key', project)
  await dialog.getByRole('button', { name: 'Make key' }).click()
  const made = page.getByRole('dialog', { name: 'Copy your key now' })
  const key = (await made.getByLabel('key', { exact: true }).textContent())?.trim() ?? ''
  expect(key).not.toBe('')
  expect((await scan(page)).violations).toEqual([])
  await made.getByRole('button', { name: 'Done' }).click()
  const keyed = new Assistant(request, name)
  keyed.use(key)
  const tools = (await keyed.ask('tools/list')).body.result?.tools?.map((t) => t.name) ?? []
  expect(tools).toContain('list_igloos')
  expect(tools).not.toContain('run_command')
  for (const button of await section.getByRole('button', { name: `Disconnect ${name}` }).all()) await button.click()
  await expect(section.getByRole('button', { name: `Disconnect ${name}` })).toHaveCount(0)
  expect((await keyed.ask('tools/list')).status).toBe(401)
})

test('someone whose policies do not allow assistants is told so', async ({ page, request }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Maya Moore')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto('/profile')
  const section = page.locator('[data-tour="profile-assistants"]')
  await expect(section.locator('[data-tour="assistants-off"]')).toContainText('Your policies don’t let AI assistants use Iglu.')
  await expect(section.getByRole('button', { name: 'Make a key' })).toHaveCount(0)
  await page.goto(await new Assistant(request, 'Hopeful').start())
  await expect(page.locator('[data-tour="connect-off"]')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Connect', exact: true })).toHaveCount(0)
  await checked(page, page.locator('main'), 'connect-off', testInfo.project.name)
})

test('an admin lets an assistant use their admin access, and confirms it by signing in again', async ({ page, request }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'one admin, whose override two runs would share')
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const change = (method: 'PUT' | 'DELETE', body?: unknown) =>
    page.evaluate(
      async ([method, body]) => {
        const me = ((await (await fetch('/api/admin/users?q=Frank%20Foster')).json()) as { users: { id: string }[] }).users[0].id
        return (await fetch(`/api/admin/overrides/${me}`, { method, headers: { 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })).status
      },
      [method, body] as const,
    )
  await change('DELETE') // one left by a run that stopped half way
  expect(await change('PUT', { fields: { 'ai.mcp': 'full' }, reason: 'Trying an assistant', version: 0 })).toBe(200)
  try {
    const name = 'Admin helper'
    const assistant = new Assistant(request, name)
    await page.route('http://127.0.0.1:4719/**', (route) => route.fulfill({ contentType: 'text/html', body: '<h1>Back at the assistant</h1>' }))
    await page.goto(await assistant.start())
    await expect(page.getByRole('checkbox', { name: 'Use your admin access' })).toBeChecked()
    await checked(page, page.locator('main'), 'connect-admin', 'desktop')
    await page.setViewportSize({ width: 360, height: 740 })
    await checked(page, page.locator('main'), 'connect-admin', 'phone-360')
    await page.setViewportSize({ width: 1280, height: 800 })
    const answer = assistant.answer(page)
    await page.getByRole('button', { name: 'Connect', exact: true }).click()
    await assistant.finish(await answer)
    expect(await assistant.call('call_operation', { operation: 'listOverrides' })).toMatchObject({ status: 200 })

    await page.goto('/profile')
    const section = page.locator('[data-tour="profile-assistants"]')
    const row = section.getByRole('list', { name: 'Connected' }).getByRole('listitem').filter({ hasText: name }).first()
    await expect(row).toContainText('Admin access until')
    // The sign-in was too long ago: the server asks for a new one, after which the button need not be pressed again.
    const path = '**/api/me/cli-tokens/*/confirm'
    await page.route(path, (route) =>
      route.fulfill({ status: 403, json: { error: 'step_up_required', message: "Sign in again to confirm it's you, then try again.", details: { sign_in: '/auth/login/company?fresh=true' } } }),
    )
    await row.getByRole('button', { name: `Confirm admin access for ${name}` }).click()
    const again = page.getByRole('dialog', { name: 'Sign in again to continue' })
    await expect(again).toBeVisible()
    await page.unroute(path)
    await again.getByRole('link', { name: 'Sign in again' }).click()
    await page.getByRole('link', { name: 'Frank Foster' }).click()
    await expect(section.getByRole('status').filter({ hasText: 'Admin access confirmed.' })).toBeFocused()
    await settled(page)
    expect((await scan(page)).violations).toEqual([])
    for (const button of await section.getByRole('button', { name: `Disconnect ${name}` }).all()) await button.click()
    await expect(section.getByRole('button', { name: `Disconnect ${name}` })).toHaveCount(0)
  } finally {
    await page.goto('/')
    expect(await change('DELETE')).toBeLessThan(300)
  }
})
