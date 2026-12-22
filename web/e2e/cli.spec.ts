import { spawn, type ChildProcess } from 'node:child_process'
import { mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, signInAs, skipFirstRun, test } from './helpers'

// The real command against the real server (spec §24.7): sign-in, a site on
// its .localhost name, a forwarded port and an admin who closes it.

const iglu = (config: string, ...args: string[]) => {
  const child: ChildProcess = spawn('../bin/iglu', args, { env: { PATH: process.env.PATH, HOME: config, XDG_CONFIG_HOME: config } })
  let said = ''
  child.stdout?.on('data', (b: Buffer) => (said += b.toString()))
  child.stderr?.on('data', (b: Buffer) => (said += b.toString()))
  const ended = new Promise<number | null>((done) => child.on('close', done))
  return { said: () => said, ended, stop: () => child.kill('SIGINT') }
}

test('the iglu command reaches a site and a port, until an admin closes the tunnel', async ({ page, browser }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'a terminal has no screen size')
  test.slow() // an igloo, two tunnels and the console's 5 s samples
  const config = await mkdtemp(join(tmpdir(), 'iglu-cli-'))
  const running: ReturnType<typeof iglu>[] = []
  const start = (...args: string[]) => {
    const r = iglu(config, ...args)
    running.push(r)
    return r
  }
  const run = async (...args: string[]) => {
    const r = start(...args)
    expect(await r.ended, r.said()).toBe(0)
    return r.said()
  }
  try {
    await signInAs(page, 'Microsoft', 'Wes Wong')
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
    const site = `cli-${Date.now().toString(36)}`
    const made = await page.evaluate(async (site) => {
      const igloos = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string; status: string }[] }).igloos
      const wait = async (until: () => Promise<boolean>) => {
        for (let tries = 0; tries < 150 && !(await until()); tries++) await new Promise((r) => setTimeout(r, 200))
      }
      const post = (path: string, body: unknown) => fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
      for (const i of (await igloos()).filter((i) => i.name === 'cli-test')) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
      await wait(async () => !(await igloos()).some((i) => i.name === 'cli-test'))
      const igloo = await post('/api/igloos', { name: 'cli-test', description: 'Tunnels', template_id: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 } })
      if (igloo.status !== 202) return `igloo: ${igloo.status} ${await igloo.text()}`
      const { id } = (await igloo.json()) as { id: string }
      await wait(async () => (await igloos()).some((i) => i.id === id && i.status === 'running'))
      const hosted = await post(`/api/igloos/${id}/sites`, { name: site, type: 'live_port', port: 8501, exposure: 'private' })
      return hosted.ok ? 'made' : `site: ${hosted.status} ${await hosted.text()}`
    }, site)
    expect(made).toBe('made')

    const login = start('login', '--no-browser', 'http://localhost:8787')
    await expect.poll(login.said).toMatch(/[A-Z]{4}-[A-Z]{4}/)
    await page.goto('/device')
    await page.getByRole('textbox', { name: 'Code' }).fill(login.said().match(/[A-Z]{4}-[A-Z]{4}/)?.[0] ?? '')
    await page.getByRole('button', { name: 'Continue' }).click()
    await page.getByRole('button', { name: 'Approve sign-in' }).click()
    expect(await login.ended, login.said()).toBe(0)
    expect(await run('ls')).toMatch(new RegExp(`cli-test +running +${site}`))
    expect(await run('hosts')).toContain(`127.0.0.1 ${site}.localhost`)

    // A browser resolves the .localhost name itself.
    start('up', '--port', '7791')
    const local = `http://${site}.localhost:7791/`
    await expect.poll(running.at(-1)!.said).toContain('Ctrl+C')
    expect(running.at(-1)!.said()).toContain(`http://${site}.localhost:7791`)
    await page.goto(`${local}reports`)
    await expect(page.locator('body')).toContainText('You asked for /reports.')

    const forward = start('forward', 'cli-test', '8000:7792')
    await expect.poll(forward.said).toContain('http://localhost:7792 is port 8000 in cli-test')
    await page.goto('http://localhost:7792/')
    await expect(page.locator('body')).toContainText('You reached port 8000')
    // A page of another website gets nothing from the site.
    const refused = page.waitForResponse(local)
    await page.evaluate((local) => fetch(local, { mode: 'no-cors' }).catch(() => undefined), local)
    expect((await refused).status()).toBe(403)

    // The live console shows both tunnels, and closing one ends that command alone.
    const admin = await (await browser.newContext({ extraHTTPHeaders: { 'X-Forwarded-For': '10.77.0.1' } })).newPage()
    await skipFirstRun(admin)
    await signInAs(admin, 'Microsoft', 'Carol Clark')
    await expect(admin.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
    await admin.goto('/admin/live')
    await admin.getByRole('button', { name: 'Details and actions for cli-test' }).click()
    const sessions = admin.getByRole('dialog').getByRole('list', { name: 'Open sessions' })
    await expect(sessions).toContainText('Wes Wong reaches port 8000')
    await expect(sessions).toContainText(`Wes Wong reaches ${site}`)
    if (process.env.IGLU_SCREENSHOTS === '1') await admin.screenshot({ path: `../docs/screenshots/live-drawer-tunnels-${testInfo.project.name}.png` })
    await sessions.getByRole('button', { name: 'Close tunnel to port 8000' }).click()
    await expect(sessions).not.toContainText('port 8000', { timeout: 15_000 }) // the console samples every 5 s
    await expect(fetch('http://localhost:7792/')).rejects.toThrow()
    expect(await forward.ended).toBe(1)
    expect(forward.said()).toContain('closed')
    await page.goto(local)
    await expect(page.locator('body')).toContainText('This is mock mode')
    await admin.context().close()

    expect(await run('logout')).toContain('This computer is signed out.')
    const after = start('ls')
    expect(await after.ended).toBe(1)
    expect(after.said()).toContain('Run iglu login')
    // Wes may run two igloos, and hosting.spec.ts needs both.
    await page.goto('/')
    await page.evaluate(async () => {
      const mine = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos.filter((i) => i.name === 'cli-test')
      for (const i of await mine()) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
      for (let tries = 0; tries < 150 && (await mine()).length > 0; tries++) await new Promise((r) => setTimeout(r, 200))
    })
  } finally {
    running.forEach((r) => r.stop())
    await Promise.all(running.map((r) => r.ended))
    await rm(config, { recursive: true })
  }
})
