import type { Page } from '@playwright/test'
import { ensureGroup, expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('a policy admin creates, changes and deletes a policy', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Quant developers ${project}`
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.goto('/admin/policies')
  // An earlier run that stopped half way may have left the policy.
  const left = page.getByRole('list', { name: 'Policies' }).getByRole('link', { name, exact: true })
  if (await left.isVisible()) {
    await left.click()
    await page.getByRole('button', { name: 'Delete' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Delete policy' }).click()
    await expect(page.getByRole('heading', { name: 'Policies', level: 1 })).toBeVisible()
  }
  await expect(page.getByRole('list', { name: 'Policies' })).toContainText('no-access')

  await page.getByRole('link', { name: 'New policy' }).click()
  await expect(page.getByRole('heading', { name: 'New policy' })).toBeVisible()
  await expect(page.getByText('This policy sets nothing')).toBeVisible()
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await page.getByRole('textbox', { name: 'Description' }).fill('Bigger igloos for the quant team')
  await page.getByRole('combobox', { name: 'Add a field' }).selectOption({ label: 'Cores per igloo' })
  await page.getByRole('button', { name: 'Add', exact: true }).click()
  const cores = page.getByRole('dialog', { name: 'Cores per igloo' })
  await cores.getByRole('textbox', { name: 'Cores per igloo' }).fill('8')
  await cores.getByRole('button', { name: 'Add to changes' }).click()
  const fields = page.getByRole('list', { name: 'Fields' })
  await expect(fields).toContainText('Cores per igloo')
  await expect(fields).toContainText('8')
  // A field already set is no longer offered.
  await expect(page.getByRole('combobox', { name: 'Add a field' }).locator('option', { hasText: 'Cores per igloo' })).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'policy-editor', project)
  await page.getByRole('button', { name: 'Create policy' }).click()

  // Saved: the page shows it, read-only until Edit.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText('Version 1')).toBeVisible()
  await expect(page.getByText('Not attached to any group')).toBeVisible()
  await page.getByRole('button', { name: 'Edit' }).click()
  await fields.getByRole('button', { name: 'Change Cores per igloo' }).click()
  await expect(cores.getByRole('textbox', { name: 'Cores per igloo' })).toHaveValue('8')
  await cores.getByRole('textbox', { name: 'Cores per igloo' }).fill('4')
  await cores.getByRole('button', { name: 'Add to changes' }).click()
  await page.getByRole('button', { name: 'Save policy' }).click()
  await expect(page.getByText('Version 2')).toBeVisible()
  await expect(fields).toContainText('4')
  await expect(page.getByRole('region', { name: 'Unsaved policy' })).toHaveCount(0)

  // In the list, then deleted.
  await page.getByRole('link', { name: 'All policies' }).click()
  const row = page.getByRole('list', { name: 'Policies' }).getByRole('listitem').filter({ hasText: name })
  await expect(row).toContainText('1 field')
  await expect(row).toContainText('Version 2')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'policies', project)
  await row.getByRole('link', { name }).click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog', { name: `Delete ${name}` }).getByRole('button', { name: 'Delete policy' }).click()
  await expect(page.getByRole('list', { name: 'Policies' })).not.toContainText(name)
})

test('a name the server refuses is explained beside the name', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.goto('/admin/policies/new')
  await page.getByRole('textbox', { name: 'Name' }).fill('no-access')
  await page.getByRole('button', { name: 'Create policy' }).click()
  await expect(page.getByRole('textbox', { name: 'Name' })).toHaveAttribute('aria-invalid', 'true')
})

test('an auditor reads policies but changes nothing', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/policies')
  await expect(page.getByRole('link', { name: 'New policy' })).toHaveCount(0)
  await page.getByRole('link', { name: 'no-access', exact: true }).click()
  await expect(page.getByText('This policy sets nothing')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Edit' })).toHaveCount(0)
})

test('an admin attaches a policy to a group and sees what its members get', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const group = `Policy team ${project}`
  const policy = `Policy team grant ${project}`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/policies')
  const id = await ensureGroup(page, group)
  // The policy is made afresh each run; one left by an earlier run is taken off and deleted first.
  await page.evaluate(
    async ({ id, policy }) => {
      const { policies } = (await (await fetch('/api/admin/policies')).json()) as { policies: { id: string; name: string }[] }
      const old = policies.find((p) => p.name === policy)
      if (old) {
        await fetch(`/api/admin/groups/${id}/policies/${old.id}`, { method: 'DELETE' })
        await fetch(`/api/admin/policies/${old.id}`, { method: 'DELETE' })
      }
      const res = await fetch('/api/admin/policies', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: policy, description: '', kind: 'grant', fields: { 'igloos.cores': 6 } }),
      })
      if (res.status !== 201) throw new Error(`create policy: ${res.status}`)
    },
    { id, policy },
  )
  await page.goto(`/admin/groups/${id}`)
  const attached = page.getByRole('list', { name: 'Policies on this group' })
  await expect(page.getByText('No policies on this group')).toBeVisible()
  await page.getByRole('button', { name: 'Attach a policy' }).click()
  const dialog = page.getByRole('dialog', { name: 'Attach a policy' })
  await dialog.getByRole('combobox', { name: 'Policy' }).selectOption({ label: `${policy} (grant)` })
  await dialog.getByRole('button', { name: 'Attach' }).click()
  await expect(attached.getByRole('link', { name: policy })).toBeVisible()
  const effective = page.getByRole('list', { name: 'Effective settings' })
  const cores = effective.getByRole('listitem').filter({ hasText: 'Cores per igloo' })
  await expect(cores).toContainText('6')
  await expect(cores).toContainText(`Granted by ${policy} v1, through ${group}`)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'group-policies', project)

  await attached.getByRole('button', { name: `Take ${policy} off this group` }).click()
  await expect(page.getByText('No policies on this group')).toBeVisible()
  await expect(effective.getByRole('listitem').filter({ hasText: policy })).toHaveCount(0)
})
