import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('a policy admin starts a review, and the group owner keeps one member and removes another', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const team = `Review desk ${project}`
  const name = `${team} ${Date.now()}`
  // Everyone in the review must have signed in once to be a person in Iglu.
  for (const person of ['Ivan Iyer', 'Pete Park', 'Fiona Fox']) await signInAs(page, 'Microsoft', person)
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  await page.evaluate(async (team) => {
    const json = (r: Response) => r.json()
    const post = (path: string, body: unknown) => fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    const person = async (q: string, name: string) => ((await json(await fetch(`/api/admin/users?q=${q}`))) as { users: { id: string; name: string }[] }).users.find((u) => u.name === name)!.id
    const { groups } = (await json(await fetch('/api/admin/groups'))) as { groups: { id: string; name: string }[] }
    let id = groups.find((g) => g.name === team)?.id
    if (!id) id = ((await json(await post('/api/admin/groups', { name: team, owners: [await person('Fiona', 'Fiona Fox')], parents: [] }))) as { id: string }).id
    // An earlier run may have left people in the group; start from an empty one.
    const { members } = (await json(await fetch(`/api/admin/groups/${id}/members`))) as { members: { user: { id: string }; direct: boolean }[] }
    for (const m of members.filter((m) => m.direct)) await fetch(`/api/admin/groups/${id}/members/${m.user.id}`, { method: 'DELETE' })
    await post(`/api/admin/groups/${id}/members`, { users: [await person('Ivan', 'Ivan Iyer'), await person('Pete', 'Pete Park')] })
  }, team)

  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.goto('/admin/access-reviews')
  await page.getByRole('button', { name: 'New review' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('textbox', { name: 'Name' }).fill(name)
  await dialog.getByRole('checkbox', { name: team }).check()
  await dialog.getByRole('button', { name: 'Start review' }).click()
  await expect(page.getByRole('status').filter({ hasText: name })).toContainText('has started with 2 items')
  // A quarterly review schedules its next run at once, under the same name.
  const runs = page.getByRole('list', { name: 'Access reviews' }).getByRole('listitem').filter({ hasText: name })
  await expect(runs.filter({ hasText: 'Scheduled' })).toHaveCount(1)
  await runs.filter({ hasText: 'Open' }).getByRole('link', { name }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Items' }).getByRole('listitem')).toHaveCount(2)
  const report = await page.request.get((await page.getByRole('link', { name: 'Report (CSV)' }).getAttribute('href'))!)
  expect(report.status()).toBe(200)
  expect(await report.text()).toContain('membership,' + team + ',Ivan Iyer,Fiona Fox,')
  const printable = await page.request.get((await page.getByRole('link', { name: 'Report to print' }).getAttribute('href'))!)
  expect(await printable.text()).toContain('0% (0 of 2)')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'access-review', project)

  await signInAs(page, 'Microsoft', 'Fiona Fox')
  await page.getByRole('link', { name: 'Reviews' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Access reviews' })).toBeVisible()
  const desk = page.getByRole('list', { name: `Access in ${team}` })
  // Earlier runs may have left their own reviews of the same group open: work on this one.
  await expect(page.getByRole('progressbar', { name: new RegExp(name) })).toBeVisible()
  const pick = page.getByRole('combobox', { name: 'Review' })
  if (await pick.count()) await pick.selectOption({ label: name })
  await desk.getByRole('button', { name: 'Keep Pete Park' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Kept' })).toContainText('Pete Park')
  await desk.getByRole('button', { name: 'Remove Ivan Iyer' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click()
  await expect(page.getByRole('dialog').getByText('Say why')).toBeVisible()
  await page.getByRole('dialog').getByRole('textbox', { name: 'Reason' }).fill('Moved to sales')
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Marked for removal' })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Your open reviews' }).getByRole('listitem').filter({ hasText: name })).toContainText('2 of 2 decided')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'access-reviews-mine', project)

  // The review stays open; take the people out of the group so no other test finds them in it.
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  await page.evaluate(async (team) => {
    const json = (r: Response) => r.json()
    const { groups } = (await json(await fetch('/api/admin/groups'))) as { groups: { id: string; name: string }[] }
    const id = groups.find((g) => g.name === team)!.id
    const { members } = (await json(await fetch(`/api/admin/groups/${id}/members`))) as { members: { user: { id: string }; direct: boolean }[] }
    for (const m of members.filter((m) => m.direct)) {
      const r = await fetch(`/api/admin/groups/${id}/members/${m.user.id}`, { method: 'DELETE' })
      if (!r.ok) throw new Error(`remove member: ${r.status}`)
    }
  }, team)
})
