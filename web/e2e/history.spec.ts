import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

/** Sends a change through the API as the signed-in person and returns the JSON answer. */
const api = (page: Page, method: string, path: string, body?: unknown) =>
  page.evaluate(
    async ({ method, path, body }) => {
      const res = await fetch(path, { method, headers: { 'Content-Type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body) })
      return { status: res.status, json: (await res.json().catch(() => ({}))) as { id?: string; version?: number; policies?: { id: string; name: string }[] } }
    },
    { method, path, body },
  )

test('a policy admin compares two versions of a policy and rolls back', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `History ${project}`
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  // An earlier run that stopped half way may have left the policy.
  const left = (await api(page, 'GET', '/api/admin/policies')).json.policies?.find((p) => p.name === name)
  if (left) await api(page, 'DELETE', `/api/admin/policies/${left.id}`)
  const made = await api(page, 'POST', '/api/admin/policies', { name, kind: 'grant', fields: { 'igloos.cores': 4 } })
  expect(made.status).toBe(201)
  const id = made.json.id ?? ''
  expect((await api(page, 'PUT', `/api/admin/policies/${id}`, { name, kind: 'grant', fields: { 'igloos.cores': 12 }, version: made.json.version })).status).toBe(200)

  await page.goto(`/admin/policies/${id}`)
  await page.getByRole('navigation', { name: 'Views of this policy' }).getByRole('link', { name: 'History' }).click()
  await expect(page.getByRole('heading', { name: `History of ${name}`, level: 1 })).toBeVisible()
  const versions = page.getByRole('list', { name: 'Versions' })
  await expect(versions.getByRole('listitem')).toHaveCount(2)
  await expect(versions.getByRole('listitem').first()).toContainText('Current')
  // The latest against the one before: the cores went from 4 to 12.
  const diff = page.getByRole('list', { name: 'Differences' })
  await expect(diff).toContainText('fields.igloos.cores')
  await expect(diff).toContainText('4')
  await expect(diff).toContainText('12')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'history', project)

  // Compared with nothing, every field is new.
  await page.getByRole('combobox', { name: 'From' }).selectOption({ label: 'Nothing (before it existed)' })
  await expect(diff).toContainText('name')

  // Approval is off in this suite, so the roll back applies at once.
  await versions.getByRole('listitem').nth(1).getByRole('button', { name: 'Roll back to this version' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Roll back' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Rolled back' })).toContainText('Rolled back to version 1')
  await expect(versions.getByRole('listitem')).toHaveCount(3)
  await page.getByRole('navigation', { name: 'Views of this policy' }).getByRole('link', { name: 'Details' }).click()
  await expect(page.getByRole('heading', { name, exact: true, level: 1 })).toBeVisible()
  await expect(page.getByText('Version 3', { exact: true })).toBeVisible()

  await api(page, 'DELETE', `/api/admin/policies/${id}`)
})

test('a setting links to its own history', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/settings')
  await page.getByRole('link', { name: /^History of / }).first().click()
  await expect(page).toHaveURL(/\/admin\/settings\/history\/[a-z_.]+$/)
  await expect(page.getByRole('heading', { name: /^History of [a-z_.]+$/, level: 1 })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
})
