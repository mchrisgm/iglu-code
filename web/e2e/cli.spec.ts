import { spawn, type ChildProcess } from 'node:child_process'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, skipFirstRun, test } from './helpers'

// The real command against the real server (spec §24.7): sign-in, a site on
// its .localhost name, a forwarded port and an admin who closes it.

const iglu = (config: string, ...args: string[]) => command('../bin/iglu', config, ...args)

const command = (program: string, config: string, ...args: string[]) => {
  const child: ChildProcess = spawn(program, args, { env: { PATH: process.env.PATH, HOME: config, XDG_CONFIG_HOME: config } })
  let said = ''
  child.stdout?.on('data', (b: Buffer) => (said += b.toString()))
  child.stderr?.on('data', (b: Buffer) => (said += b.toString()))
  const ended = new Promise<number | null>((done) => child.on('close', done))
  return { said: () => said, ended, stop: () => child.kill('SIGINT') }
}

const removeIgloo = (page: Page, name: string) =>
  page.evaluate(async (name) => {
    const mine = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos.filter((i) => i.name === name)
    for (const i of await mine()) await fetch(`/api/igloos/${i.id}?confirm=${name}`, { method: 'DELETE' })
    for (let tries = 0; tries < 150 && (await mine()).length > 0; tries++) await new Promise((r) => setTimeout(r, 200))
  }, name)

/** Makes a running igloo with this name, in place of one that an earlier run left. */
const freshIgloo = async (page: Page, name: string, settings: Record<string, unknown> = {}) => {
  await removeIgloo(page, name)
  const made = await page.evaluate(
    async ([name, settings]) => {
      const res = await fetch('/api/igloos', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name, description: 'Connections', template_id: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20, ...settings } }),
      })
      if (res.status !== 202) return { problem: `${res.status} ${await res.text()}` }
      const { id } = (await res.json()) as { id: string }
      for (let tries = 0; tries < 150; tries++) {
        const { igloos } = (await (await fetch('/api/igloos')).json()) as { igloos: { id: string; status: string }[] }
        if (igloos.some((i) => i.id === id && i.status === 'running')) return { id }
        await new Promise((r) => setTimeout(r, 200))
      }
      return { problem: 'the igloo did not start in 30 seconds' }
    },
    [name, settings] as const,
  )
  expect(made.problem).toBeUndefined()
  return made.id ?? ''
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
    const id = await freshIgloo(page, 'cli-test')
    const hosted = await page.evaluate(async ([id, name]) => {
      const res = await fetch(`/api/igloos/${id}/sites`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name, type: 'live_port', port: 8501, exposure: 'private' }) })
      return res.ok ? 'made' : `site: ${res.status} ${await res.text()}`
    }, [id, site])
    expect(hosted).toBe('made')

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
    await removeIgloo(page, 'cli-test')
  } finally {
    running.forEach((r) => r.stop())
    await Promise.all(running.map((r) => r.ended))
    await rm(config, { recursive: true })
  }
})

// The real ssh client against the real gateway (spec §26.3), set up with only
// what the profile page says.
test('ssh reaches an igloo with a key from the profile, until an admin closes it or the key goes', async ({ page, browser }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'a terminal has no screen size')
  test.slow()
  const home = await mkdtemp(join(tmpdir(), 'iglu-ssh-'))
  const running: ReturnType<typeof command>[] = []
  const ssh = (...args: string[]) => {
    const r = command('ssh', home, '-F', join(home, 'config'), '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes', '-o', `UserKnownHostsFile=${join(home, 'known_hosts')}`, ...args)
    running.push(r)
    return r
  }
  const shot = async (name: string, size: string) => {
    if (process.env.IGLU_SCREENSHOTS === '1') await page.locator('[data-tour="profile-ssh-keys"]').screenshot({ path: `../docs/screenshots/${name}-${size}.png` })
  }
  try {
    const key = join(home, 'id_ed25519')
    expect(await command('ssh-keygen', home, '-q', '-t', 'ed25519', '-N', '', '-C', 'wes@laptop', '-f', key).ended).toBe(0)
    await signInAs(page, 'Microsoft', 'Wes Wong')
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
    await freshIgloo(page, 'ssh-test', { 'sync.local_ide': 'ssh_gateway' })
    await page.evaluate(async () => {
      const { keys } = (await (await fetch('/api/me/ssh-keys')).json()) as { keys: { id: string }[] }
      for (const k of keys) await fetch(`/api/me/ssh-keys/${k.id}`, { method: 'DELETE' })
    })

    await page.goto('/profile')
    const section = page.locator('[data-tour="profile-ssh-keys"]')
    await expect(section.getByText('No SSH keys yet')).toBeVisible()
    await section.getByRole('button', { name: 'Add key' }).click()
    const adding = page.getByRole('dialog', { name: 'Add an SSH key' })
    await adding.getByRole('textbox', { name: 'Public key' }).fill('ssh-ed25519 nonsense')
    await adding.getByRole('button', { name: 'Add key' }).click()
    await expect(adding.getByRole('textbox', { name: 'Public key' })).toHaveAttribute('aria-invalid', 'true')
    await adding.getByRole('textbox', { name: 'Public key' }).fill(await readFile(`${key}.pub`, 'utf8'))
    await settled(page)
    expect((await scan(page)).violations).toEqual([])
    await adding.getByRole('button', { name: 'Add key' }).click()
    await expect(section.locator('p[role="status"]')).toContainText('wes@laptop added.')
    await expect(section.getByRole('listitem')).toContainText('Never used')

    await settled(page)
    expect((await scan(page)).violations).toEqual([])
    await shot('profile-ssh-keys', 'desktop')
    await page.setViewportSize({ width: 360, height: 740 })
    expect(await overflow(page)).toBe(0)
    await shot('profile-ssh-keys', 'phone-360')
    await page.setViewportSize({ width: 1280, height: 800 })

    const config = (await section.getByLabel('SSH config', { exact: true }).textContent()) ?? ''
    expect(config).toContain('Host iglu-ssh-test')
    await writeFile(join(home, 'config'), config.replaceAll('~/.ssh/id_ed25519', key))
    await writeFile(join(home, 'known_hosts'), `${await section.getByLabel('known hosts line', { exact: true }).textContent()}\n`)

    const asked = ssh('iglu-ssh-test', 'uname', '-a')
    expect(await asked.ended, asked.said()).toBe(0)
    expect(asked.said()).toContain('You asked for: uname -a')
    await page.reload()
    await expect(section.getByRole('listitem')).toContainText('Last used')

    // A port of the igloo on this computer, and the one connection it takes in the console.
    const forward = ssh('-N', '-L', '7793:localhost:8000', 'iglu-ssh-test')
    const local = () => fetch('http://localhost:7793/').then((r) => r.text(), () => '')
    await expect.poll(local).toContain('You reached port 8000')

    const admin = await (await browser.newContext({ extraHTTPHeaders: { 'X-Forwarded-For': '10.77.0.2' } })).newPage()
    await skipFirstRun(admin)
    await signInAs(admin, 'Microsoft', 'Carol Clark')
    await expect(admin.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
    await admin.goto('/admin/live')
    await admin.getByRole('button', { name: 'Details and actions for ssh-test' }).click()
    const sessions = admin.getByRole('dialog').getByRole('list', { name: 'Open sessions' })
    await expect(sessions).toContainText('Wes Wong over SSH', { timeout: 15_000 }) // the console samples every 5 s
    if (process.env.IGLU_SCREENSHOTS === '1') await admin.screenshot({ path: '../docs/screenshots/live-drawer-ssh-desktop.png' })
    await sessions.getByRole('button', { name: /^Close/ }).click()
    expect(await forward.ended).not.toBe(0)
    expect(await local()).toBe('')
    await admin.context().close()

    await section.getByRole('button', { name: 'Remove wes@laptop' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Remove key' }).click()
    await expect(section.getByText('No SSH keys yet')).toBeVisible()
    const after = ssh('iglu-ssh-test', 'true')
    expect(await after.ended).toBe(255)
    expect(after.said()).toContain('Permission denied')
    await page.goto('/')
    await removeIgloo(page, 'ssh-test')
  } finally {
    running.forEach((r) => r.stop())
    await Promise.all(running.map((r) => r.ended))
    await rm(home, { recursive: true })
  }
})
