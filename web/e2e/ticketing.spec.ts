import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

const check = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

/** Loads the page again until this is there: tickets are made and read in the background, within seconds. */
const until = (page: Page, look: () => Promise<void>) =>
  expect(async () => {
    await page.reload()
    await look()
  }).toPass({ timeout: 45_000, intervals: [1000, 2000, 3000] })

const signOut = (page: Page) => page.getByRole('button', { name: 'Sign out' }).click()

test('an admin connects a ticketing tool, tests it and maps a kind of request', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const phone = project !== 'desktop'
  // Connections have no delete, only off, so each run makes its own.
  const id = `desk-${project}-${Date.now()}`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Integrations' }).click()
  await expect(page.getByRole('heading', { name: 'Integrations', level: 1 })).toBeVisible()
  const connections = page.getByRole('list', { name: 'Ticketing connections' })
  await expect(connections).toContainText('ServiceNow')
  await expect(page.getByRole('list', { name: 'Which requests become tickets' }).getByRole('listitem').filter({ hasText: 'Problem reports' })).toContainText('incident in ServiceNow.')
  await check(page)
  await shot(page, 'integrations', project)

  await page.getByRole('link', { name: 'New connection' }).click()
  await page.getByRole('combobox', { name: 'Tool' }).selectOption('jira_dc')
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill(`Service desk ${id}`)
  await page.getByRole('textbox', { name: 'ID', exact: true }).fill(id)
  await page.getByRole('textbox', { name: 'Address' }).fill('http://jira.firm.example')
  await page.getByRole('textbox', { name: 'Name in the secrets store', exact: true }).fill('ticketing-secret')
  await page.getByRole('button', { name: 'Create connection' }).click()
  // The server names the bad field; the form keeps everything.
  await expect(page.getByRole('textbox', { name: 'Address' })).toHaveAttribute('aria-invalid', 'true')
  await page.getByRole('textbox', { name: 'Address' }).fill('https://jira.firm.example')
  await check(page)
  await shot(page, 'ticket-connection-editor', project)
  await page.getByRole('button', { name: 'Create connection' }).click()
  await expect(page.getByRole('heading', { name: `Service desk ${id}`, level: 1 })).toBeVisible()
  await page.locator('[data-tour="ticket-connection-test"]').click()
  await expect(page.getByRole('status').filter({ hasText: 'iglu' })).toBeVisible()
  await check(page)
  await shot(page, 'ticket-connection', project)

  // Each project maps a kind of its own, decided in Iglu, so nothing changes for other tests.
  const kind = phone ? 'Download requests' : 'Information barrier crossings'
  await page.goto('/admin/integrations')
  await page.getByRole('list', { name: 'Which requests become tickets' }).getByRole('link', { name: kind }).click()
  await expect(page.getByRole('heading', { name: kind, level: 1 })).toBeVisible()
  await page.getByRole('combobox', { name: 'Connection' }).selectOption('servicenow')
  await page.getByRole('textbox', { name: 'Closed state' }).fill('closed')
  await page.getByRole('button', { name: 'Preview with a sample request' }).click()
  await expect(page.locator('[data-tour="ticket-preview"]')).toContainText('Requested by')
  await check(page)
  await shot(page, 'ticket-mapping', project)
  await page.locator('[data-tour="ticket-mapping-save"]').click()
  await expect(page.getByText('sc_request in ServiceNow. Decided in Iglu.')).toBeVisible()
})

test('someone without the permission is told so', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Jane Jones')
  await page.goto('/admin/integrations')
  await expect(page.getByText('You don’t have access to integrations')).toBeVisible()
})

test('a problem report becomes a ticket, and closing the ticket closes the report', async ({ page }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const name = project === 'desktop' ? 'Dave Diaz' : 'Nina Nash'
  const what = `The page stays empty after I sign in ${Date.now()}`
  const report = async (text: string) => {
    await page.getByRole('button', { name: 'Help' }).click()
    await page.getByRole('button', { name: 'Report a problem' }).click()
    const dialog = page.getByRole('dialog', { name: 'Report a problem' })
    await expect(dialog.locator('[data-tour="report-diagnostics"]')).toBeVisible()
    await dialog.getByRole('textbox', { name: 'What went wrong' }).fill(text)
    return dialog
  }
  await signInAs(page, 'Microsoft', name)
  const dialog = await report(what)
  await check(page)
  await shot(page, 'report-problem', project)
  await dialog.getByRole('button', { name: 'Send report' }).click()
  const sent = page.getByRole('dialog', { name: 'Report sent' })
  await expect(sent).toContainText('It becomes a ticket')
  await sent.getByRole('link', { name: 'Your problem reports' }).click()
  const row = page.getByRole('list', { name: 'Problems you reported' }).getByRole('listitem').filter({ hasText: what })
  await until(page, () => expect(row.getByRole('link', { name: / in ServiceNow$/ })).toBeVisible({ timeout: 1000 }))
  const number = ((await row.getByRole('link').textContent()) ?? '').replace(' in ServiceNow', '')

  // The service desk closes the incident in its own tool.
  await page.goto((await row.getByRole('link').getAttribute('href'))?.replace(/^https?:\/\/[^/]+/, '') ?? '')
  const ticket = page.getByRole('list', { name: 'Tickets' }).getByRole('listitem')
  await expect(ticket).toHaveCount(1)
  await expect(ticket).toContainText(what)
  await expect(ticket).toContainText('Attached: ')
  await check(page)
  await shot(page, 'mock-tickets', project)
  await page.getByRole('button', { name: `Close ${number}` }).click()
  await expect(page.getByRole('status')).toContainText(`Closed ${number}`)
  await page.goto('/requests')
  await until(page, () => expect(row).toContainText('Closed with its ticket', { timeout: 1000 }))

  // The other way round: helpdesk closes a report in Iglu, with a word to the person.
  const again = `And again ${what}`
  await (await report(again)).getByRole('button', { name: 'Send report' }).click()
  await page.getByRole('dialog', { name: 'Report sent' }).getByRole('button', { name: 'Done' }).click()
  await signOut(page)
  await signInAs(page, 'Microsoft', 'Jane Jones')
  await page.goto('/admin/problems')
  const reports = page.getByRole('list', { name: 'Problem reports' })
  await expect(reports).toContainText(again)
  await check(page)
  await shot(page, 'problem-reports', project)
  await reports.getByRole('listitem').filter({ hasText: again }).getByRole('link').first().click()
  await expect(page.getByRole('heading', { name: 'Diagnostics' })).toBeVisible()
  await check(page)
  await shot(page, 'problem-report', project)
  await page.getByRole('button', { name: 'Close report' }).click()
  const closing = page.getByRole('dialog', { name: `Close the report from ${name}` })
  await closing.getByRole('textbox').fill('A browser extension blocked it. Turn it off for Iglu.')
  await closing.getByRole('button', { name: 'Close report' }).click()
  await expect(page.getByText('Closed by Jane Jones')).toBeVisible()
})

test('a data request is decided on its ticket, but not by the person who asked', async ({ page }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const [name, code] = project === 'desktop' ? ['Bob Brown', 'bob'] : ['Kim Khan', 'kim']
  const why = `Reconciling March ${Date.now()}`
  await signInAs(page, 'Microsoft', name)
  await page.evaluate(async (why) => {
    const res = await fetch('/api/data-access-requests', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ source: 'trades-prod', mode: 'read', justification: why, days: 7 }),
    })
    if (!res.ok) throw new Error(`request failed: ${res.status} ${await res.text()}`)
  }, why)
  await page.goto('/requests')
  const row = page.getByRole('listitem').filter({ hasText: why })
  const link = row.getByRole('link', { name: / in ServiceNow$/ })
  await until(page, () => expect(link).toBeVisible({ timeout: 1000 }))
  const open = async () => page.goto((await link.getAttribute('href'))?.replace(/^https?:\/\/[^/]+/, '') ?? '')
  const number = ((await link.textContent()) ?? '').replace(' in ServiceNow', '')

  await open()
  await page.getByRole('combobox', { name: 'Act as' }).selectOption(code)
  await page.getByRole('button', { name: `Approve ${number}` }).click()
  await expect(page.getByRole('status')).toContainText(`Approved ${number}`)
  await page.goto('/requests')
  await until(page, () => expect(row).toContainText('is part of the request, so someone else has to decide it', { timeout: 1000 }))
  await check(page)
  await shot(page, 'request-ticket', project)

  await open()
  await expect(page.getByText('Comment: ').first()).toBeVisible()
  await page.getByRole('combobox', { name: 'Act as' }).selectOption('fiona')
  await page.getByRole('button', { name: `Reject ${number}` }).click()
  await expect(page.getByRole('status')).toContainText(`Rejected ${number}`)
  await page.goto('/requests')
  await until(page, () => expect(row).toContainText('Rejected there by Fiona Fox', { timeout: 1000 }))
  await expect(row).toContainText('Denied')
})
