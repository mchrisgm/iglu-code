import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png` })
}

const checked = async (page: Page, name: string, project: string, ...parts: string[]) => {
  await settled(page)
  expect((await scan(page, ...parts)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  await shot(page, name, project)
}

// Zoe and Xander (Developers, so a copy needs a yes) are in no other test but transfer.spec.ts,
// which hands igloos between them; Carol owns Developers and approves.
const people: Record<string, string> = { desktop: 'Zoe Zhang', 'phone-360': 'Xander Xu' }

const card = (page: Page, name: string) => page.getByRole('listitem').filter({ has: page.getByRole('heading', { name, exact: true }) })

/** Signs the person in with one running igloo of that name and no other: two may run at a time. */
async function onlyIgloo(page: Page, person: string, name: string): Promise<string> {
  await signInAs(page, 'Microsoft', person)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const id = await page.evaluate(async (name) => {
    const list = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos
    for (const i of await list()) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await list()).length > 0 && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
    const res = await fetch('/api/igloos', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, description: 'To be copied', template_id: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 } }),
    })
    return res.ok ? ((await res.json()) as { id: string }).id : `${res.status} ${await res.text()}`
  }, name)
  expect(id).toMatch(/^[0-9a-f-]{36}$/)
  await page.reload()
  await expect(card(page, name)).toContainText('Running', { timeout: 20_000 })
  return id
}

test('an owner asks to duplicate an igloo, the group owner approves, and the copy runs', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const person = people[project]
  const name = `model-${project === 'desktop' ? 'desk' : 'phone'}`
  const id = await onlyIgloo(page, person, name)

  await card(page, name).getByText('More', { exact: true }).click()
  await card(page, name).getByRole('button', { name: 'Duplicate' }).click()
  const dialog = page.getByRole('dialog', { name: `Duplicate ${name}` })
  await expect(dialog.getByRole('button', { name: 'Ask for approval' })).toBeDisabled()
  await dialog.getByRole('textbox', { name: 'Why you need a copy' }).fill(`Trying the new pricing library on ${project} without breaking the one in use.`)
  await checked(page, 'duplicate-ask', project)
  await dialog.getByRole('button', { name: 'Ask for approval' }).click()
  await expect(dialog.getByRole('status')).toContainText('Sent to your approvers')

  // Carol, who owns Developers, sees who asks for what and why.
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Approvals', exact: true }).click()
  await page.getByRole('link', { name: `${person}: duplicate the igloo ${name}` }).click()
  await expect(page.getByRole('heading', { name: `${person} asks to duplicate ${name}` })).toBeVisible()
  await expect(page.getByText(`Trying the new pricing library on ${project}`)).toBeVisible()
  await expect(page.locator('[data-tour="download-findings"]')).toHaveCount(0)
  await checked(page, 'duplicate-approval', project)
  await page.getByRole('button', { name: 'Approve' }).click()
  await expect(page.getByText('Carol Clark approved')).toBeVisible()

  // The notice leads to the dialog, filled in from the original.
  await signInAs(page, 'Microsoft', person)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto(`/?duplicate=${id}`)
  await expect(dialog.getByRole('combobox', { name: 'Copy', exact: true })).toHaveValue('')
  await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue(`${name}-copy`)
  await expect(dialog).toContainText('Your approval is good for one copy')
  await dialog.getByRole('checkbox', { name: `Stop ${name} while it is copied` }).check()
  await checked(page, 'duplicate-dialog', project)
  await dialog.getByRole('button', { name: 'Duplicate igloo' }).click()
  const making = page.getByRole('dialog', { name: `Making ${name}-copy` })
  await expect(making).toBeVisible()
  await making.getByRole('button', { name: 'Close' }).last().click()
  await expect(card(page, `${name}-copy`)).toContainText('Running', { timeout: 30_000 })
  await expect(card(page, name)).toContainText('Running')

  // One yes is good for one copy.
  await page.goto(`/?duplicate=${id}`)
  await expect(dialog.getByRole('button', { name: 'Ask for approval' })).toBeVisible()
})

test('an admin duplicates someone’s igloo with a reason, and the owner is told', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const person = people[project]
  const name = `stuck-${project === 'desktop' ? 'desk' : 'phone'}`
  await onlyIgloo(page, person, name)

  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto('/admin/live')
  await page.getByPlaceholder('Name, owner, address, template').fill(name)
  await page.getByRole('button', { name: `Details and actions for ${name}`, exact: true }).click()
  await page.getByRole('dialog', { name, exact: true }).getByRole('button', { name: 'Duplicate' }).click()
  const dialog = page.getByRole('dialog', { name: `Duplicate ${name}` })
  await expect(dialog).toContainText(`The copy belongs to ${person}`)
  await expect(dialog.getByRole('button', { name: 'Duplicate igloo' })).toBeDisabled()
  await dialog.getByRole('textbox', { name: 'Reason' }).fill('To look into the crash without touching the original.')
  await checked(page, 'duplicate-admin', project, '[data-tour="duplicate-admin"]')
  await dialog.getByRole('button', { name: 'Duplicate igloo' }).click()
  await expect(dialog.getByRole('status')).toContainText(`${name}-copy is being made. It belongs to ${person}`)

  await signInAs(page, 'Microsoft', person)
  await expect(card(page, `${name}-copy`)).toBeVisible()
  await page.goto('/notifications')
  await expect(page.getByText('To look into the crash without touching the original.').first()).toBeVisible()
})
