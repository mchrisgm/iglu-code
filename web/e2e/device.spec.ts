import { expect, overflow, scan, settled, test } from './helpers'

// Each project signs in as someone no other spec signs out or suspends.
const people: Record<string, string> = { desktop: 'Uma Usher', 'phone-360': 'Vic Vance' }

type Begun = { device_code: string; user_code: string; verification_uri_complete: string }

test('a person approves the iglu command, sees it on Profile and signs it out', async ({ page, request }, testInfo) => {
  const person = people[testInfo.project.name]
  const machine = `laptop-${testInfo.project.name}`
  const begin = async (): Promise<Begun> => {
    const answer = await request.post('/api/device/code', { form: { client_id: 'iglu-cli', scope: 'tunnel igloos:read', machine, os: 'Windows', client_version: '1.0.0' } })
    expect(answer.status()).toBe(200)
    return answer.json()
  }
  const collect = async (d: Begun) => {
    const answer = await request.post('/api/device/token', {
      form: { client_id: 'iglu-cli', grant_type: 'urn:ietf:params:oauth:grant-type:device_code', device_code: d.device_code },
    })
    return { status: answer.status(), body: (await answer.json()) as { access_token?: string; error?: string } }
  }

  // The command opens the page in a browser that is not signed in: the code survives the sign-in.
  const first = await begin()
  await page.goto(first.verification_uri_complete)
  await expect(page).toHaveURL(/\/sign-in$/)
  await page.getByRole('link', { name: 'Sign in with Microsoft' }).click()
  await page.getByRole('link', { name: person }).or(page.getByRole('button', { name: person })).first().click()
  await expect(page.getByRole('heading', { name: 'A computer asks to sign in as you' })).toBeVisible()
  await expect(page.getByText(machine)).toBeVisible()
  await expect(page.locator('dl').getByText(first.user_code)).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/device-${testInfo.project.name}.png`, fullPage: true })

  await page.getByRole('button', { name: 'Approve sign-in' }).click()
  await expect(page.getByRole('status')).toContainText(`${machine} is signed in`)
  await expect(page.getByRole('status')).toBeFocused()
  const { status, body } = await collect(first)
  expect(status).toBe(200)
  const list = () => request.get('/api/cli/igloos', { headers: { Authorization: `Bearer ${body.access_token}` } })
  expect((await list()).status()).toBe(200)

  // Refusing gives nothing, and the code is spent.
  const second = await begin()
  await page.goto('/device')
  const code = page.getByRole('textbox', { name: 'Code' })
  await page.getByRole('button', { name: 'Continue' }).click()
  await expect(page.getByText('Enter all 8 letters your terminal shows.')).toBeVisible()
  await code.fill(second.user_code.replace('-', ' ').toLowerCase())
  await expect(code).toHaveValue(second.user_code)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.getByRole('button', { name: 'Continue' }).click()
  await page.getByRole('button', { name: 'Refuse' }).click()
  await expect(page.getByRole('status')).toContainText('Nothing was signed in')
  expect((await collect(second)).body.error).toBe('access_denied')
  await page.reload()
  await expect(page.getByRole('alert')).toContainText('isn’t waiting for approval')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])

  // Profile lists the computer; signing it out ends its token.
  await page.goto('/profile')
  const section = page.getByRole('region', { name: 'Command line' })
  await expect(section.getByRole('listitem').filter({ hasText: machine }).first()).toContainText('Windows, iglu 1.0.0')
  await settled(page)
  expect(await overflow(page)).toBe(0)
  expect((await scan(page, '[data-tour="profile-command-line"]')).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await section.screenshot({ path: `../docs/screenshots/profile-command-line-${testInfo.project.name}.png` })
  // An earlier run may have left its own.
  for (const button of await section.getByRole('button', { name: `Sign out ${machine}` }).all()) {
    await button.click()
    await expect(section.getByRole('status')).toContainText(`${machine} signed out.`)
  }
  expect((await list()).status()).toBe(401)
})
