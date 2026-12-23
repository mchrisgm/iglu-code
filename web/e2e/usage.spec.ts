import { readFile } from 'node:fs/promises'
import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

const checked = async (page: Page, name: string, project: string) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  await shot(page, name, project)
}

// Mock mode seeds two months of usage, rates in GBP and a budget on each team (spec §30).
test('a person sees the month so far on the Dashboard and what it is made of in Usage', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await page.getByRole('link', { name: /^This month so far: £[\d,]+\.\d\d$/ }).click()
  await expect(page.getByRole('heading', { name: 'Usage', level: 1 })).toBeVisible()

  const months = page.locator('[data-tour="usage-months"]').getByRole('button')
  await expect(months).toHaveCount(7)
  await months.nth(5).click()
  await expect(months.nth(5)).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('list', { name: 'Cost by what is charged for' }).getByRole('listitem').filter({ hasText: 'Cores' })).toContainText('£')
  const igloos = page.getByRole('list', { name: 'Usage by igloo' })
  await expect(igloos.getByRole('listitem')).toHaveCount(2)
  await expect(igloos).toContainText('risk-dashboard')
  await checked(page, 'my-usage', project)
})

test('a team’s owner sees the team’s usage, and nobody else’s', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Jane Jones')
  await page.goto('/usage?teams')
  await page.getByLabel('Period').selectOption({ label: 'Last 3 months' })
  await page.getByLabel('Add up by').selectOption({ label: 'Person' })
  const rows = page.getByRole('list', { name: 'Usage', exact: true })
  await expect(rows).toContainText('Bob')
  await expect(rows).not.toContainText('Alice')
  await checked(page, 'team-usage', testInfo.project.name)

  // Two filters changed at the same moment both count.
  await page.getByLabel('Period').evaluate((period: HTMLSelectElement) => {
    const by = [...document.querySelectorAll('select')].find((s) => s.labels[0]?.textContent?.includes('Add up by'))!
    const value = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!.set!
    for (const [select, i] of [[period, 0], [by, 0]] as const) {
      value.call(select, select.options[i].value)
      select.dispatchEvent(new Event('change', { bubbles: true }))
    }
  })
  await expect(page.getByLabel('Period')).not.toHaveValue('last-3')
  await expect(page.getByLabel('Add up by')).not.toHaveValue('user')
})

test('finance drills down, takes the files and prints the statement', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Ivan Iyer')
  await page.goto('/admin/usage?period=last-3')
  const rows = page.getByRole('list', { name: 'Usage', exact: true })
  await expect(rows).toContainText('CC-300')
  await checked(page, 'admin-usage', project)

  await rows.getByRole('link', { name: 'CC-100' }).click()
  await expect(page.getByRole('button', { name: 'Show all, not only Cost centre CC-100' })).toBeVisible()
  await expect(rows).toContainText('Analysts')
  await rows.getByRole('link', { name: 'Analysts' }).click()
  await expect(rows).toContainText('Bob')

  const download = page.waitForEvent('download')
  await page.getByRole('link', { name: 'CSV by month' }).click()
  const csv = await readFile(await (await download).path(), 'utf8')
  expect(csv).toContain('CC-100')
  expect(csv).not.toContain('CC-300')

  const file = page.waitForEvent('download')
  await page.getByRole('link', { name: /^Statement for / }).click()
  const html = await readFile(await (await file).path(), 'utf8')
  const statement = await page.context().newPage()
  await statement.setContent(html)
  await expect(statement.getByRole('heading', { name: /CC-100/ })).toBeVisible()
  expect((await scan(statement)).violations).toEqual([])
  await shot(statement, 'chargeback-statement', project)
})

test('finance sets rates that start later, and takes them back', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  // Each screen size has its own year, so the two do not meet.
  const from = project === 'desktop' ? '2032-01-01T00:00' : '2033-01-01T00:00'
  await signInAs(page, 'Microsoft', 'Ivan Iyer')
  await page.goto('/admin/usage/rates')
  const rates = page.getByRole('list', { name: 'Rates' })
  await expect(rates).toContainText('In force')
  await checked(page, 'usage-rates', project)

  await page.getByRole('button', { name: 'Set new rates' }).click()
  const dialog = page.getByRole('dialog', { name: 'Set new rates' })
  await dialog.getByLabel('From').fill(from)
  await dialog.getByLabel(/core.*hour/i).fill('0.025')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'usage-rates-new', project)
  // The first try needs a sign-in from the last few minutes; what was typed is there again after it.
  await page.route(
    '**/api/admin/usage-rates',
    (route) => route.fulfill({ status: 403, json: { error: 'step_up_required', message: "Sign in again to confirm it's you, then try again.", details: { sign_in: '/auth/login/microsoft?fresh=true' } } }),
    { times: 1 },
  )
  await dialog.getByRole('button', { name: 'Set rates' }).click()
  await page.getByRole('dialog', { name: 'Sign in again to continue' }).getByRole('link', { name: 'Sign in again' }).click()
  await page.getByRole('link', { name: 'Ivan Iyer' }).click()
  await expect(dialog.getByLabel('From')).toHaveValue(from)
  await dialog.getByRole('button', { name: 'Set rates' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Rates set.' })).toBeVisible()
  const made = rates.getByRole('listitem').filter({ hasText: from.slice(0, 4) })
  await expect(made).toContainText('To come')
  await expect(made).toContainText('£0.025')

  await made.getByRole('button', { name: 'Remove' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click()
  await expect(made).toHaveCount(0)
})

test('an owner asks for a top-up and finance approves it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  // Each screen size has its own team.
  const [team, owner] = project === 'desktop' ? ['Analysts', 'Jane Jones'] : ['Research', 'Fiona Fox']
  await signInAs(page, 'Microsoft', 'Ivan Iyer')
  await page.goto('/admin/budgets')
  await expect(page.getByRole('meter', { name: `Budget used by ${team}` })).toBeVisible()
  await checked(page, 'budgets', project)
  await page.getByRole('link', { name: team, exact: true }).click()
  await expect(page.getByRole('heading', { name: team, level: 1 })).toBeVisible()
  const address = page.url()
  // The seed's top-up, or one a stopped run left.
  const reject = page.getByRole('button', { name: 'Reject' })
  await expect(page.getByRole('button', { name: 'Change the budget' })).toBeVisible()
  if (await reject.isVisible()) {
    await reject.click()
    await page.getByRole('dialog').getByRole('button', { name: 'Reject top-up' }).click()
    await expect(page.getByRole('status').filter({ hasText: 'Rejected.' })).toBeVisible()
  }
  await page.getByRole('button', { name: 'Change the budget' }).click()
  const budget = page.getByRole('dialog', { name: `Budget for ${team}` })
  await budget.getByLabel('Alert at (percent)').fill('50, 80, 300')
  await expect(budget.getByText('Whole numbers from 1 to 200')).toBeVisible()
  await expect(budget.getByRole('button', { name: 'Save' })).toBeDisabled()
  await budget.getByLabel('Alert at (percent)').fill('50, 75, 100')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await budget.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('50%, 75%, 100%')).toBeVisible()
  await page.getByRole('button', { name: 'Sign out' }).click()

  await signInAs(page, 'Microsoft', owner)
  await page.goto(address)
  await page.getByRole('button', { name: 'Ask for a top-up' }).click()
  const ask = page.getByRole('dialog', { name: 'Ask for a top-up' })
  await ask.getByLabel(/^Amount/).fill('15')
  await ask.getByLabel('Reason').fill('Month-end risk runs')
  await ask.getByRole('button', { name: 'Send' }).click()
  const waiting = page.getByRole('list', { name: 'Top-ups' }).getByRole('listitem').filter({ hasText: 'Waiting' })
  await expect(waiting).toContainText('Someone else decides it.')
  await expect(page.getByRole('button', { name: 'Ask for a top-up' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Sign out' }).click()

  await signInAs(page, 'Microsoft', 'Ivan Iyer')
  await page.goto(address)
  await expect(waiting).toContainText('£15.00')
  await checked(page, 'group-budget', project)
  await waiting.getByRole('button', { name: 'Approve' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Approve top-up' }).click()
  await expect(page.getByRole('status').filter({ hasText: `Approved. ${team} has £15.00 more this month.` })).toBeVisible()
  await expect(page.getByText(/topped up this month/)).toBeVisible()
})

test('someone in two teams picks which one an igloo is billed to', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Kim Khan')
  // Choosing is a setting for everyone (usage.allow_billing_group_choice), so the answer is changed here and not the setting.
  const team = { id: '00000000-0000-4000-8000-0000000000aa', name: 'Analysts' }
  await page.route('**/api/igloos/choices', async (route) => {
    const choices = await (await route.fetch()).json()
    await route.fulfill({ json: { ...choices, billing: { ...choices.billing, groups: [choices.billing.default, team] } } })
  })
  await page.getByRole('button', { name: 'New igloo' }).click()
  const dialog = page.getByRole('dialog', { name: 'New igloo' })
  const billed = dialog.getByRole('combobox', { name: 'Billed to' })
  await expect(billed).toContainText('Developers')
  const checked = page.waitForRequest((r) => r.url().endsWith('/validate-settings') && r.postDataJSON().billing_group === team.id)
  await billed.selectOption({ label: 'Analysts' })
  await checked
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await dialog.screenshot({ path: `../docs/screenshots/new-igloo-billing-${testInfo.project.name}.png` })
})
