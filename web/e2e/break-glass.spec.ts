import { createHash, createHmac } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// The break-glass account is one per Iglu, switched on from the host CLI, so
// this runs once (desktop) and checks the phone layout by resizing.
const database = process.env.IGLU_TEST_DATABASE_URL ?? 'postgres://iglu:iglu@127.0.0.1:5432/iglu?sslmode=disable'
// The fixed mock-mode key iglu-server uses when IGLU_ENC_KEYS is not set.
const mockKey = 'mock:' + createHash('sha256').update('iglu mock mode: not a secret').digest('base64')

function admin(...args: string[]): string {
  return execFileSync('../bin/iglu-admin', ['breakglass', ...args], {
    env: { ...process.env, IGLU_DATABASE_URL: database, IGLU_ENC_KEYS: mockKey, IGLU_BASE_URL: 'http://localhost:8787' },
    encoding: 'utf8',
  })
}

// RFC 6238, as an authenticator app computes it.
function totp(secret: string, at = Date.now()): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  let bits = ''
  for (const ch of secret) bits += alphabet.indexOf(ch).toString(2).padStart(5, '0')
  const key = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)))
  const step = Buffer.alloc(8)
  step.writeBigUInt64BE(BigInt(Math.floor(at / 30000)))
  const mac = createHmac('sha1', key).update(step).digest()
  const offset = mac[mac.length - 1] & 0x0f
  return String((mac.readUInt32BE(offset) & 0x7fffffff) % 1_000_000).padStart(6, '0')
}

test('the break-glass account signs in with its one-time password and a code, under a red bar', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'one break-glass account per Iglu')
  // Carol (admin) has signed in, so she is one of the admins who are told.
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('button', { name: 'Sign out' }).click()

  const secret = admin('setup').match(/secret=([A-Z2-7]+)/)![1]
  await page.goto('/break-glass')
  await expect(page.getByRole('heading', { name: 'Break-glass sign-in' })).toBeVisible()
  await page.getByLabel('One-time password').fill('NOT-SWITCHED-ON')
  await page.getByLabel('Authenticator code').fill(totp(secret))
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('alert')).toContainText('didn’t work')

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  for (const [name, size] of [['desktop', { width: 1280, height: 800 }], ['phone-360', { width: 360, height: 740 }]] as const) {
    await page.setViewportSize(size)
    expect(await overflow(page)).toBe(0)
    if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/break-glass-sign-in-${name}.png`, fullPage: true })
  }
  await page.setViewportSize({ width: 1280, height: 800 })

  const password = admin('enable', '--minutes', '30').match(/One-time password: ([A-Z2-7]+)/)![1]
  await page.getByLabel('One-time password').fill(password.toLowerCase()) // typed as it comes
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const bar = page.locator('[data-tour="break-glass-bar"]')
  await expect(bar).toContainText('Break-glass session')
  await expect(page.locator('[data-tour="admin-mode-bar"]')).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Admin', exact: true })).toBeVisible()

  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  for (const [name, size] of [['desktop', { width: 1280, height: 800 }], ['phone-360', { width: 360, height: 740 }]] as const) {
    await page.setViewportSize(size)
    expect(await overflow(page)).toBe(0)
    if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/break-glass-session-${name}.png`, fullPage: true })
  }

  // Switching it off ends the session at once.
  admin('disable')
  await page.reload()
  await expect(page).toHaveURL(/\/sign-in/)
})
