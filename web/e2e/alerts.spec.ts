import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string, fullPage = true) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage })
}

const checked = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

test('security finds an alert, reads its evidence and closes it with a note', async ({ page }, testInfo) => {
  // Each screen size closes an alert of its own.
  const [rule, person] = testInfo.project.name === 'desktop' ? ['Egress volume spike', 'Alice Adams'] : ['Mining pool access', 'Hugo Hale']
  await signInAs(page, 'Microsoft', 'Harry Hill')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('link', { name: 'Alerts', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Alerts', level: 1 })).toBeVisible()
  const list = page.getByRole('list', { name: 'Alerts' })
  await expect(list).toContainText('Possible crypto mining')
  await expect(list).not.toContainText('GPU idle while allocated') // resolved
  await checked(page)
  await shot(page, 'alerts', testInfo.project.name)

  await page.getByRole('combobox', { name: 'Status' }).selectOption('all')
  await expect(list).toContainText('GPU idle while allocated')
  await page.getByRole('combobox', { name: 'Severity' }).selectOption('low')
  await expect(list).not.toContainText('Possible crypto mining')
  await page.getByRole('combobox', { name: 'Severity' }).selectOption('')
  await page.getByLabel('Given to me').click()
  await expect(page).toHaveURL(/mine=1/)
  await expect(list.getByRole('listitem').filter({ hasText: 'Possible crypto mining' })).toContainText('Given to Harry Hill')
  await page.getByLabel('Given to me').click()
  await expect(page).not.toHaveURL(/mine=1/)

  await page.getByRole('combobox', { name: 'Status' }).selectOption('')
  await list.getByRole('listitem').filter({ hasText: rule }).filter({ hasText: person }).getByRole('link', { name: rule }).click()
  await expect(page.getByRole('heading', { name: rule, level: 1 })).toBeVisible()
  const evidence = page.locator('[data-tour="alert-evidence"]')
  await expect(evidence).toContainText('Rule’s limit')
  await expect(evidence.getByRole('img')).toBeVisible()
  await expect(evidence.getByRole('list', { name: 'What was recorded' }).getByRole('listitem')).toHaveCount(2)
  await checked(page)
  await shot(page, 'alert', testInfo.project.name)

  await page.getByRole('button', { name: 'Give to someone' }).click()
  let dialog = page.getByRole('dialog', { name: 'Give this alert to someone' })
  await dialog.getByRole('combobox', { name: 'Person' }).selectOption('Harry Hill')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(page.locator('[data-tour="alert-facts"]')).toContainText('Harry Hill')

  await page.getByRole('button', { name: 'Acknowledge' }).click()
  await expect(page.locator('[data-tour="alert-status"]')).toContainText('Acknowledged')
  await expect(page.getByRole('button', { name: 'Acknowledge' })).toHaveCount(0)

  await page.getByRole('button', { name: 'Resolve' }).click()
  dialog = page.getByRole('dialog', { name: 'Resolve this alert' })
  await expect(dialog.getByRole('button', { name: 'Resolve' })).toBeDisabled()
  await dialog.getByLabel('What it was, and what you did').fill('A large package cache was being built. Nothing to do.')
  await checked(page)
  await dialog.getByRole('button', { name: 'Resolve' }).click()
  await expect(page.locator('[data-tour="alert-status"]')).toContainText('Resolved')
  await expect(page.locator('[data-tour="alert-note"]')).toContainText('Harry Hill: A large package cache')
  await expect(page.getByRole('button', { name: 'Resolve' })).toHaveCount(0)
})

test('an igloo can be quarantined from its alert', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Harry Hill')
  const { alerts } = await (await page.request.get('/api/admin/alerts?status=acknowledged&rule=crypto-mining')).json()
  // The demo's igloos are gone, so this one is said to run.
  await page.route(`**/api/admin/alerts/${alerts[0].id}`, async (route) => {
    const answer = await route.fetch()
    const alert = await answer.json()
    await route.fulfill({ response: answer, json: { ...alert, igloo: { ...alert.igloo, status: 'running' } } })
  })
  const sent = page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith(`/api/admin/igloos/${alerts[0].igloo.id}/quarantine`))
  await page.route('**/api/admin/igloos/*/quarantine', (route) => route.fulfill({ json: { problems: [] } }))
  await page.goto(`/admin/alerts/${alerts[0].id}`)
  await page.getByRole('button', { name: 'Quarantine the igloo' }).click()
  const form = page.getByRole('form', { name: 'Quarantine vendor-portal?' })
  await form.getByLabel('Reason').fill('Mining, see the alert')
  await form.getByRole('button', { name: 'Quarantine' }).click()
  expect((await sent).postDataJSON()).toMatchObject({ reason: 'Mining, see the alert' })
  await expect(page.getByRole('status').filter({ hasText: 'vendor-portal is quarantined.' })).toBeVisible()
  await page.unrouteAll({ behavior: 'ignoreErrors' })
})

test('a rule is changed, exempts a suggested team, and can be added and deleted', async ({ page }, testInfo) => {
  const name = `Long jobs ${testInfo.project.name}`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/alerts/rules')
  const list = page.getByRole('list', { name: 'Rules' })
  await expect(list.getByRole('link', { name: 'Possible crypto mining' })).toBeVisible()
  await checked(page)
  await shot(page, 'alert-rules', testInfo.project.name, testInfo.project.name === 'desktop')

  // The suggestion opens the rule with the team already chosen; the test leaves it unsaved.
  await list.getByRole('link', { name: 'Exempt Developers' }).click()
  const exempt = page.getByRole('group', { name: 'Leave out these groups' })
  await expect(exempt.getByLabel('Developers')).toBeChecked()
  await page.getByRole('button', { name: 'Discard' }).click()

  await page.goto('/admin/alerts/rules/crypto-mining')
  await expect(page.locator('[data-tour="alert-rule-facts"]')).toContainText('while nobody uses the igloo and no job runs')
  await page.locator('[data-tour="alert-rule-edit"]').click()
  await expect(page.getByLabel('Only while no job runs in it')).toBeChecked()
  await checked(page)
  await page.getByRole('heading', { name: 'When it fires' }).evaluate((el) => el.scrollIntoView({ block: 'start' }))
  await shot(page, 'alert-rule', testInfo.project.name, false)

  await page.goto('/admin/alerts/rules/new')
  await page.getByLabel('Name').fill(name)
  await page.getByLabel('Measures').selectOption('Time a job has been running')
  await page.getByLabel('Fires over (hours)').fill('')
  await page.locator('[data-tour="alert-rule-save"]').click()
  await expect(page.locator('[data-tour="alert-rule-form"]')).toContainText('Enter a number.')
  await page.getByLabel('Fires over (hours)').fill('24')
  await page.getByLabel('Tell the owner').check()
  await page.locator('[data-tour="alert-rule-save"]').click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.locator('[data-tour="alert-rule-facts"]')).toContainText('More than 24 hours')
  await expect(page.locator('[data-tour="alert-rule-facts"]')).toContainText('tell the owner')
  await page.locator('[data-tour="object-history"]').click()
  await expect(page.getByRole('heading', { name: new RegExp(name), level: 1 })).toBeVisible()
  await page.goBack()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog', { name: `Delete ${name}` }).getByRole('button', { name: 'Delete rule' }).click()
  await expect(page).toHaveURL(/\/admin\/alerts\/rules$/)
  await expect(list).toContainText('Possible crypto mining')
  await expect(list).not.toContainText(name)
})

test('someone without the role sees no alerts', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Jane Jones')
  await page.goto('/admin/alerts')
  await expect(page.getByRole('heading', { name: 'You don’t have access to alerts' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Alerts', exact: true })).toHaveCount(0)
  expect((await page.request.get('/api/admin/alerts')).status()).toBe(403)
})
