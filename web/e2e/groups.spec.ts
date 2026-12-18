import type { Page } from '@playwright/test'
import { ensureGroup, expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// Adds people to a group from a list of addresses; they must have signed in once.
async function importMembers(page: Page, group: string, text: string, days?: number) {
  const status = await page.evaluate(
    async ({ group, text, days }) => {
      const expires_at = days ? new Date(Date.now() + days * 86_400_000).toISOString() : undefined
      const res = await fetch(`/api/admin/groups/${group}/members/import`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ format: 'list', text, apply: true, expires_at }),
      })
      return res.status
    },
    { group, text, days },
  )
  expect(status).toBe(200)
}

test('an admin finds a group and sees who is in it and how', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const research = `Research ${project}`
  const lab = `Lab ${project}`
  // Dave and Erin sign in once so that Iglu knows them.
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/groups')
  await expect(page.getByRole('list', { name: 'Groups' })).toBeVisible()
  const parent = await ensureGroup(page, research)
  const child = await ensureGroup(page, lab, parent)
  await importMembers(page, parent, 'erin@firm.example', 10)
  await importMembers(page, child, 'dave@firm.example')

  await page.reload()
  await page.getByRole('searchbox', { name: 'Search groups' }).fill(research.toUpperCase())
  const list = page.getByRole('list', { name: 'Groups' })
  await expect(list.getByRole('listitem')).toHaveCount(1)
  await expect(list).toContainText('1 group below')
  await expect(list).toContainText('Owned by Carol Clark')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'groups', project)

  await page.getByRole('searchbox', { name: 'Search groups' }).fill('no group is called this')
  await expect(page.getByText('No groups match “no group is called this”')).toBeVisible()
  await page.getByRole('searchbox', { name: 'Search groups' }).fill(research)

  await list.getByRole('link', { name: research }).click()
  await expect(page.getByRole('heading', { level: 1, name: research })).toBeVisible()
  await expect(page.getByRole('link', { name: lab })).toBeVisible()
  const members = page.getByRole('list', { name: 'Members' })
  await expect(members.getByRole('listitem').filter({ hasText: 'Erin Evans' })).toContainText('Added by Carol Clark, ends ')
  await expect(members.getByRole('listitem').filter({ hasText: 'Dave Diaz' })).toContainText(`In ${lab}, below this group`)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'group', project)

  await page.getByRole('link', { name: lab }).click()
  await expect(page.getByRole('heading', { level: 1, name: lab })).toBeVisible()
  await expect(page.getByRole('link', { name: research })).toBeVisible()
})

test('an auditor reads groups, and someone without a role or a group of their own cannot', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.getByRole('link', { name: 'Admin' }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Groups' }).click()
  await page.getByRole('list', { name: 'Groups' }).getByRole('link', { name: 'Everyone' }).click()
  await expect(page.getByText('Everyone who signs in to Iglu is a member. They are not listed.')).toBeVisible()

  await signInAs(page, 'Microsoft', 'Dave Diaz') // no role, owns no group
  await page.goto('/admin/groups')
  await expect(page.getByRole('heading', { name: 'You don’t have access to groups' })).toBeVisible()
  await page.goto('/admin/groups/00000000-0000-0000-0000-000000000000')
  await expect(page.getByRole('heading', { name: /You don’t have access to this group|There is no such group/ })).toBeVisible()
})
