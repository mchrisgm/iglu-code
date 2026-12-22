import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Each project asks as its own person; neither is in a group, so helpdesk (or an
// admin on phone, where admins.spec signs Jane out everywhere) decides.
const cast: Record<string, { asker: string; decider: string }> = {
  desktop: { asker: 'Quinn Quist', decider: 'Jane Jones' },
  'phone-360': { asker: 'Rita Rossi', decider: 'Carol Clark' },
}

test('a requester hears about the decision, reads it and mutes the kind', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const { asker, decider } = cast[project]

  await signInAs(page, 'Microsoft', asker)
  const id = await page.evaluate(async () => {
    const { requests } = (await (await fetch('/api/me/access-requests')).json()) as { requests: { id: string; status: string }[] }
    for (const r of requests.filter((r) => r.status === 'pending')) await fetch(`/api/me/access-requests/${r.id}/withdraw`, { method: 'POST' })
    const res = await fetch('/api/me/access-requests', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ field: 'features.docker', value: true, justification: 'Container builds', days: 1 }),
    })
    return ((await res.json()) as { id: string }).id
  })
  await page.getByRole('button', { name: 'Sign out' }).click()

  await signInAs(page, 'Microsoft', decider)
  await expect(page.getByRole('link', { name: /^Notifications/ })).toBeVisible()
  const decided = await page.evaluate(
    async (id) =>
      (await fetch(`/api/access-requests/${id}/decision`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ approve: false, note: 'Use the shared runner' }) })).status,
    id,
  )
  expect(decided).toBe(200)
  await page.getByRole('button', { name: 'Sign out' }).click()

  await signInAs(page, 'Microsoft', asker)
  const bell = page.getByRole('link', { name: /^Notifications/ })
  await expect(bell).toHaveAccessibleName(/Notifications, \d+ unread/)
  await bell.click()
  await expect(page.getByRole('heading', { name: 'Notifications', level: 1 })).toBeVisible()
  const notice = page.getByRole('list', { name: 'Notifications' }).getByRole('listitem').first()
  await expect(notice).toContainText('Your access request was denied')
  await expect(notice).toContainText('Docker: On, for 1 day.')
  await expect(notice).toContainText('Use the shared runner')
  await expect(notice).toContainText('Warning')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/notifications-${project}.png`, fullPage: true })

  await page.getByRole('button', { name: 'Mark all read' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'All read' })).toBeVisible()
  await expect(bell).toHaveAccessibleName('Notifications')

  const decisions = page.getByRole('checkbox', { name: 'Decisions on your access requests' })
  await expect(page.getByRole('checkbox', { name: 'A broken audit chain' })).toBeDisabled()
  // Reload only once the change is stored: the box flips before the request ends.
  const saved = () => page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/api/notifications/kinds/'))
  await Promise.all([saved(), decisions.uncheck()])
  await page.reload()
  await expect(decisions).not.toBeChecked()
  await Promise.all([saved(), decisions.check()])
  await page.reload()
  await expect(decisions).toBeChecked()
})

test('two notifications marked one after the other both stay read', async ({ page }) => {
  const notice = (n: number) => ({ id: `5b0c1a52-0000-4000-8000-00000000000${n}`, kind: 'access.decided', severity: 'info', title: `Notice ${n}`, body: '', created_at: '2026-12-20T09:00:00Z' })
  await page.route('**/api/notifications', (route) => route.fulfill({ json: { notifications: [notice(1), notice(2)], unread: 2 } }))
  const waiting: (() => void)[] = []
  await page.route('**/api/notifications/read', async (route) => {
    const left = 1 - waiting.length
    await new Promise<void>((done) => waiting.push(done))
    await route.fulfill({ json: { unread: left } })
  })
  await signInAs(page, 'Microsoft', 'Quinn Quist')
  await page.goto('/notifications')
  const marks = page.getByRole('list', { name: 'Notifications' }).getByRole('button', { name: /^Mark/ })
  await marks.nth(0).click()
  await marks.nth(1).click()
  await expect.poll(() => waiting.length).toBe(2)
  for (const answer of waiting) answer()
  await expect(page.getByRole('status').filter({ hasText: 'All read' })).toBeVisible()
  await expect(marks).toHaveCount(0)
})
