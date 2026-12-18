import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Each project asks as its own person, so the two runs never meet.
const person: Record<string, string> = { desktop: 'Fiona Fox', 'phone-360': 'Harry Hill' }

test('a person requests access to a locked feature, then withdraws it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', person[project])
  // A request left open by an earlier run that stopped half way is withdrawn first.
  await page.evaluate(async () => {
    const { requests } = (await (await fetch('/api/me/access-requests')).json()) as { requests: { id: string; status: string }[] }
    for (const r of requests.filter((r) => r.status === 'pending')) {
      await fetch(`/api/me/access-requests/${r.id}/withdraw`, { method: 'POST' })
    }
  })
  await page.goto('/profile')
  await expect(page.getByRole('heading', { name: 'What you can use' })).toBeVisible()
  await page.getByText('Igloos & resources', { exact: true }).click()
  const docker = page.getByRole('list', { name: 'Igloos & resources' }).getByRole('listitem').filter({ hasText: /^Docker/ })
  await expect(docker).toContainText('Locked')
  await expect(docker).toContainText('The default')
  await docker.getByRole('button', { name: 'Request access to Docker' }).click()

  const dialog = page.getByRole('dialog', { name: 'Request access to Docker' })
  await dialog.getByRole('checkbox', { name: 'Docker' }).check()
  await dialog.getByRole('button', { name: 'Send request' }).click()
  await expect(dialog.getByRole('textbox', { name: 'Why you need it' })).toHaveAccessibleDescription(/Say why you need it/)
  await dialog.getByRole('textbox', { name: 'Why you need it' }).fill('Building container images for the pricing service')
  await dialog.getByRole('textbox', { name: 'For how many days' }).fill('3')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/request-access-${project}.png` })
  await dialog.getByRole('button', { name: 'Send request' }).click()

  await expect(page.getByRole('status').filter({ hasText: 'Request sent' })).toBeVisible()
  const mine = page.getByRole('list', { name: 'Your access requests' }).getByRole('listitem').first()
  await expect(mine).toContainText('Docker')
  await expect(mine).toContainText('Waiting for a decision')
  await expect(mine).toContainText('On, for 3 days')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/access-requests-${project}.png`, fullPage: true })

  await mine.getByRole('button', { name: 'Withdraw the request for Docker' }).click()
  await expect(mine).toContainText('Withdrawn')
  await expect(mine.getByRole('button', { name: /Withdraw/ })).toHaveCount(0)
})

// Neither person is in a group, so their requests go straight to helpdesk.
// Jane decides as helpdesk on desktop; on phone admins.spec signs Jane out
// everywhere, so Carol (admin) decides there.
const asker: Record<string, { name: string; approve: boolean; decider: string }> = {
  desktop: { name: 'Nina Nash', approve: true, decider: 'Jane Jones' },
  'phone-360': { name: 'Gina Gray', approve: false, decider: 'Carol Clark' },
}

test('helpdesk or an admin decides a request no group owner can', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const { name, approve, decider } = asker[project]
  await signInAs(page, 'Microsoft', name)
  // The person has no Requests link: they decide nothing.
  await expect(page.getByRole('link', { name: 'Requests' })).toHaveCount(0)
  const why = `Nightly builds ${Date.now()}`
  await page.evaluate(async (why) => {
    const { requests } = (await (await fetch('/api/me/access-requests')).json()) as { requests: { id: string; status: string }[] }
    for (const r of requests.filter((r) => r.status === 'pending')) await fetch(`/api/me/access-requests/${r.id}/withdraw`, { method: 'POST' })
    const res = await fetch('/api/me/access-requests', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ field: 'features.docker', value: true, justification: why, days: 1 }) })
    if (!res.ok) throw new Error(`request failed: ${res.status}`)
  }, why)
  await page.getByRole('button', { name: 'Sign out' }).click()

  await signInAs(page, 'Microsoft', decider)
  await page.getByRole('link', { name: 'Requests' }).click()
  await expect(page.getByRole('heading', { name: 'Access requests', level: 1 })).toBeVisible()
  const row = page.getByRole('list', { name: 'Requests to decide' }).getByRole('listitem').filter({ hasText: why })
  await expect(row).toContainText(`${name} asks for Docker`)
  await expect(row).toContainText('With helpdesk')
  await expect(row).toContainText('On, for 1 day')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/decide-requests-${project}.png` })

  const verb = approve ? 'Approve' : 'Deny'
  await row.getByRole('button', { name: `${verb} ${name}’s request for Docker` }).click()
  const dialog = page.getByRole('dialog', { name: `${verb} ${name}’s request?` })
  await dialog.getByRole('textbox', { name: 'Note' }).fill('For this week only')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/decide-request-${project}.png` })
  await dialog.getByRole('button', { name: `${verb} request` }).click()
  await expect(page.getByRole('status').filter({ hasText: approve ? 'Approved' : 'Denied' })).toBeVisible()
  await expect(row).toHaveCount(0)
})
