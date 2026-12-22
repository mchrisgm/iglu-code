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

test('an admin makes a group, links it, changes it and deletes it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Rates ${project}`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/groups')
  const above = `Desk ${project}`
  await ensureGroup(page, above)
  await page.reload()
  await page.getByRole('button', { name: 'New group' }).click()
  const making = page.getByRole('dialog', { name: 'New group' })
  await expect(making.getByRole('button', { name: 'Create group' })).toBeDisabled()
  await making.getByRole('textbox', { name: 'Name' }).fill(name)
  await making.getByRole('textbox', { name: 'Cost centre' }).fill('CC-77')
  await making.getByRole('combobox', { name: 'Add a group above' }).selectOption({ label: above })
  await expect(making.getByRole('list', { name: 'Sits under' })).toContainText(above)
  // The maker owns it, and a group keeps one owner.
  await expect(making.getByRole('button', { name: 'Take out Carol Clark' })).toBeDisabled()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'group-new', project)
  await making.getByRole('button', { name: 'Create group' }).click()

  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(page.getByRole('link', { name: above })).toBeVisible()
  await expect(page.getByText('CC-77')).toBeVisible()

  await page.getByRole('button', { name: 'Link a group' }).click()
  const linking = page.getByRole('dialog', { name: `Link ${name}` })
  await linking.getByRole('textbox', { name: 'Object ID' }).fill('5a3b6c1e-0000-4000-8000-0000000000aa')
  await linking.getByRole('textbox', { name: 'Name to show' }).fill('SG-Rates')
  await linking.getByRole('button', { name: 'Link', exact: true }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Linked to Entra group SG-Rates.' })).toBeVisible()
  await page.getByRole('button', { name: 'Unlink Entra group SG-Rates' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Unlink' }).click()
  await expect(page.getByText('Nothing outside Iglu')).toBeVisible()

  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  const editing = page.getByRole('dialog', { name: `Edit ${name}` })
  await editing.getByRole('button', { name: `Take out ${above}` }).click()
  await editing.getByRole('textbox', { name: 'Name' }).fill(`${name} desk`)
  await editing.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('heading', { level: 1, name: `${name} desk` })).toBeVisible()
  await expect(page.getByText('No other group')).toBeVisible()

  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog', { name: `Delete ${name} desk?` }).getByRole('button', { name: 'Delete group' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Groups' })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Groups' })).not.toContainText(name)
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

test('an admin previews a pasted list, adds the people who match, and removes one', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const team = `Team ${project}`
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/groups')
  await expect(page.getByRole('list', { name: 'Groups' })).toBeVisible()
  const id = await ensureGroup(page, team)
  // Start from nobody added by hand, whatever an earlier run left.
  await page.evaluate(async (id) => {
    const { members } = (await (await fetch(`/api/admin/groups/${id}/members`)).json()) as { members: { user: { id: string }; direct: boolean }[] }
    for (const m of members.filter((m) => m.direct)) await fetch(`/api/admin/groups/${id}/members/${m.user.id}`, { method: 'DELETE' })
  }, id)
  await page.goto(`/admin/groups/${id}`)
  await expect(page.getByText('Nobody is in this group yet')).toBeVisible()

  await page.getByRole('button', { name: 'Add people' }).click()
  const dialog = page.getByRole('dialog', { name: `Add people to ${team}` })
  await dialog.getByRole('button', { name: 'Preview' }).click()
  await expect(dialog.getByText('Enter at least one sign-in name, email address or GitHub login.')).toBeVisible()
  await dialog.getByRole('textbox', { name: 'People' }).fill('dave@firm.example, ERIN@firm.example\nnobody-by-this-name\ndave@firm.example')
  await dialog.getByRole('button', { name: 'Preview' }).click()
  const entries = dialog.getByRole('list', { name: 'Entries' })
  await expect(entries.getByRole('listitem')).toHaveCount(4)
  await expect(entries).toContainText('Will add Dave Diaz')
  await expect(entries).toContainText('Will add Erin Evans')
  await expect(entries).toContainText('Skipped: nobody who has signed in to Iglu matches')
  await expect(entries).toContainText('Skipped: Dave Diaz is named earlier in the list')
  await expect(dialog.getByRole('status')).toHaveText('2 of 4 entries can be added. The rest are skipped.')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'group-add-preview', project)

  await dialog.getByRole('button', { name: 'Add 2 people' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByText('Added 2 people.')).toBeVisible()
  const members = page.getByRole('list', { name: 'Members' })
  await expect(members.getByRole('listitem')).toHaveCount(2)
  await expect(members.getByRole('listitem').filter({ hasText: 'Dave Diaz' })).toContainText('Added by Carol Clark')

  await page.getByRole('button', { name: 'Remove Dave Diaz' }).click()
  const confirm = page.getByRole('dialog', { name: `Remove Dave Diaz from ${team}?` })
  await expect(confirm).toContainText('They stop being a member at once')
  await confirm.getByRole('button', { name: 'Remove member' }).click()
  await expect(page.getByText('Removed Dave Diaz.')).toBeVisible()
  await expect(members.getByRole('listitem')).toHaveCount(1)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'group-members-managed', project)
})

test('someone who reads groups but cannot manage members gets no buttons for it', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans') // auditor
  await page.goto('/admin/groups')
  await page.getByRole('list', { name: 'Groups' }).getByRole('link').filter({ hasNotText: 'Everyone' }).first().click()
  await expect(page.getByRole('heading', { level: 2, name: 'Members' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Add people' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /^Remove / })).toHaveCount(0)
})

test('an owner without a role reaches their groups from the Admin link and manages members', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const team = `Analysts team ${project}`
  await signInAs(page, 'Microsoft', 'Maya Moore') // team lead, no role
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/groups')
  await expect(page.getByRole('list', { name: 'Groups' })).toBeVisible()
  await page.evaluate(async (team) => {
    const { groups } = (await (await fetch('/api/admin/groups')).json()) as { groups: { name: string }[] }
    if (groups.some((g) => g.name === team)) return
    const { users } = (await (await fetch('/api/admin/users?q=Maya')).json()) as { users: { id: string; name: string }[] }
    const maya = users.find((u) => u.name === 'Maya Moore')!
    await fetch('/api/admin/groups', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: team, owners: [maya.id], parents: [] }) })
  }, team)

  await signInAs(page, 'Microsoft', 'Maya Moore')
  await expect(page.locator('[data-tour="admin-mode-bar"]')).toHaveCount(0)
  await page.getByRole('link', { name: 'Admin' }).click()
  const sections = page.getByRole('navigation', { name: 'Admin' })
  // An owner also sees Learning: the training report for their own groups (D-261).
  await expect(sections.getByRole('link')).toHaveText(['Groups', 'Learning'])
  await page.getByRole('list', { name: 'Groups' }).getByRole('link', { name: team }).click()
  await expect(page.getByRole('heading', { level: 1, name: team })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Add people' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'group-owner', project)
})
