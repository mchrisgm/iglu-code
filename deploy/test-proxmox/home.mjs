// One person at home sets Iglu up in the browser and opens an igloo in VS Code.
// home.sh starts it with the link that the installer printed and a file for a
// picture of what went wrong. It writes the igloo's name when all is well.
import { chromium, expect as plain } from '../../web/node_modules/@playwright/test/index.mjs'

const [link, screen] = process.argv.slice(2)
const expect = plain.configure({ timeout: 30_000 })
// The home network is that of the node, which home.sh reaches over SSH.
const browser = await chromium.launch({ proxy: { server: 'socks5://127.0.0.1:1080' } })
const context = await browser.newContext()
const page = await context.newPage()
const next = () => page.locator('[data-tour="set-up-next"]').click()
const question = (name) => expect(page.getByRole('heading', { level: 1, name })).toBeFocused()
const said = []
context.on('page', (p) => p.on('console', (m) => said.push(`${m.type()}: ${m.text()}`.slice(0, 300))))

try {
  await page.goto(link)
  await expect(page.getByRole('heading', { level: 1, name: 'Welcome to Iglu' })).toBeVisible()
  await next()
  await question('Who will use Iglu?')
  await page.getByLabel('Just me, at home').check()
  await next()
  await question('About you')
  await page.getByLabel('Your name').fill('Robin')
  await page.getByLabel('Passcode', { exact: true }).fill('246810')
  await page.getByLabel('The passcode again').fill('246810')
  await next()
  await question('Your Proxmox server')
  await expect(page.getByText('The installer connected it already')).toBeVisible()
  await next()
  await question('Choose your features')
  await expect(page.getByRole('switch', { checked: false })).toHaveCount(0)
  await next()
  await question('Your GitHub repositories')
  await page.getByRole('button', { name: 'Set up later' }).click()
  await question('Ready?')
  await next()
  await page.getByRole('button', { name: 'Start using Iglu' }).click({ timeout: 60_000 })
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible()
  const later = page.getByRole('button', { name: 'Skip for now' })
  await later.or(page.getByRole('button', { name: 'New igloo' }).first()).first().waitFor()
  if (await later.isVisible()) await later.click()

  await page.getByRole('button', { name: 'New igloo' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'New igloo' })
  await dialog.getByRole('radio', { name: /Blank workspace/ }).check()
  await dialog.getByRole('textbox', { name: 'Name' }).fill('first')
  await dialog.getByRole('button', { name: 'Create igloo' }).click()
  const making = page.getByRole('dialog', { name: 'Making first' })
  await expect(making.getByText('first is ready.')).toBeVisible({ timeout: 300_000 })
  await making.getByRole('button', { name: 'Close', exact: true }).last().click()

  const opened = context.waitForEvent('page')
  await page.getByRole('link', { name: /^Open first in VS Code/ }).click()
  const code = await opened
  await expect(code.locator('.monaco-workbench')).toBeVisible({ timeout: 120_000 })
  if (new URL(code.url()).port === '8787') throw new Error(`VS Code is on Iglu's own origin: ${code.url()}`)
} catch (e) {
  for (const p of context.pages()) {
    console.error(`${p.url()} shows:\n${(await p.locator('body').innerText()).slice(0, 3000)}`)
    await p.screenshot({ path: screen }) // the last one's stays
  }
  console.error(said.slice(-60).join('\n'))
  console.error(e)
  process.exitCode = 1
}
await browser.close()
