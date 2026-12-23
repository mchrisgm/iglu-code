import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// Uma and Vic (Analysts, so downloads need approval) are in no other test; Jane owns Analysts and approves.
const people: Record<string, string> = { desktop: 'Uma Usher', 'phone-360': 'Vic Vance' }

const check = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
}

/** A running igloo of the signed-in person's, made afresh. */
async function freshIgloo(page: Page, name: string) {
  const made = await page.evaluate(async (name) => {
    const list = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos
    for (const i of (await list()).filter((i) => i.name === name)) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await list()).some((i) => i.name === name) && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
    const res = await fetch('/api/igloos', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, description: 'Downloads', template_id: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 } }),
    })
    return `${res.status} ${await res.text()}`
  }, name)
  expect(made).toMatch(/^202/)
}

test('an owner asks for files, the group owner approves, and the link works once', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const person = people[project]
  const igloo = `files-${project === 'desktop' ? 'desk' : 'phone'}`
  await signInAs(page, 'Microsoft', person)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await freshIgloo(page, igloo)
  await page.reload()
  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: igloo }) })
  await expect(card).toContainText('Running', { timeout: 20_000 })
  // The card opens the Downloads tab directly (spec §16.2 step 1).
  await card.getByRole('link', { name: `Downloads from ${igloo}` }).click()
  await expect(page.getByRole('link', { name: 'Downloads', exact: true })).toHaveAttribute('aria-current', 'page')
  await expect(page.getByText('None yet.')).toBeVisible()
  await page.getByRole('button', { name: 'results/' }).click()
  const files = page.getByRole('list', { name: 'Contents of results' })
  await files.getByRole('checkbox', { name: /summary\.csv/ }).check()
  await files.getByRole('checkbox', { name: /curve\.py/ }).check()
  await expect(page.getByText('2 of 20 files chosen')).toBeVisible()
  await check(page)
  await shot(page, 'downloads-tab', project)

  // Approval needs a reason.
  await page.getByRole('button', { name: 'Ask to download' }).click()
  await expect(page.getByRole('alert')).toContainText(/reason|why/i)
  await page.getByRole('textbox', { name: 'Why you need them' }).fill(`The desk summary for the ${project} review.`)
  await page.getByRole('button', { name: 'Ask to download' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Sent to your approvers' })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Download requests' })).toContainText('Waiting')

  // Jane, who owns Analysts, decides.
  await signInAs(page, 'Microsoft', 'Jane Jones')
  await page.getByRole('link', { name: 'Approvals', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'My approvals' })).toBeVisible()
  const asked = page.getByRole('link', { name: `${person}: download 2 files from` }).first()
  await check(page)
  await shot(page, 'download-approvals', project)
  await asked.click()
  await expect(page.getByRole('heading', { name: `${person} asks for 2 files` })).toBeVisible()
  await expect(page.getByText(`The desk summary for the ${project} review.`)).toBeVisible()
  const findings = page.locator('[data-tour="download-findings"]')
  await expect(findings).toContainText('results/curve.py')
  await expect(findings).not.toContainText('8kQ2mZ7xV4nR1tY6uW3pL9sD5fH0jC2bA7eG')
  await page.getByRole('button', { name: 'Preview results/summary.csv' }).click()
  await expect(page.getByRole('region', { name: 'First rows of results/summary.csv' })).toContainText('Credit')
  await check(page)
  await shot(page, 'download-approval', project)

  // A rejection needs a comment; then she approves.
  await page.getByRole('button', { name: 'Reject' }).click()
  await expect(page.getByRole('alert')).toBeVisible()
  await page.getByRole('textbox', { name: 'Comment' }).fill('The token in curve.py is a test one; fine.')
  await page.getByRole('button', { name: 'Approve' }).click()
  await expect(page.getByRole('heading', { name: 'Decisions' })).toBeVisible()
  await expect(page.getByText('Jane Jones approved')).toBeVisible()

  // The requester downloads once; the link is then spent.
  await signInAs(page, 'Microsoft', person)
  await page.goto('/downloads')
  const row = page.getByRole('list', { name: 'Download requests' }).getByRole('listitem').first()
  await expect(row).toContainText('Approved')
  await expect(row).toContainText(`From ${igloo}`)
  await check(page)
  await shot(page, 'my-downloads', project)
  const download = page.waitForEvent('download')
  await row.getByRole('link', { name: 'Download' }).click()
  expect((await download).suggestedFilename()).toMatch(/\.zip$/)
  await page.reload()
  await expect(page.getByRole('list', { name: 'Download requests' }).getByRole('listitem').first().getByRole('link', { name: 'Download' })).toHaveCount(0)
})

test('a site from an igloo whose downloads need approval goes online once an approver agrees', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const person = people[project]
  const igloo = `files-${project === 'desktop' ? 'desk' : 'phone'}`
  const site = `report-${project === 'desktop' ? 'desk' : 'phone'}-${Date.now().toString(36)}`
  await signInAs(page, 'Microsoft', person)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await freshIgloo(page, igloo)
  await page.reload()
  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: igloo }) })
  await expect(card).toContainText('Running', { timeout: 20_000 })
  await card.getByRole('link', { name: igloo, exact: true }).click()
  await page.getByRole('link', { name: 'Hosting' }).click()
  await page.getByRole('button', { name: 'Host a folder' }).click()
  const dialog = page.getByRole('dialog', { name: 'Host a site' })
  await expect(dialog.getByRole('combobox', { name: 'What to host' })).toHaveValue('static_snapshot')
  await dialog.getByRole('textbox', { name: 'Name' }).fill(site)
  await dialog.getByRole('textbox', { name: 'Folder' }).fill('results')
  await dialog.getByRole('button', { name: 'Host it' }).click()
  await expect(dialog).toBeHidden()
  await page.getByRole('link', { name: site, exact: true }).click()

  await page.getByRole('button', { name: 'Ask to publish…' }).click()
  const asking = page.getByRole('dialog', { name: `Ask to publish ${site}` })
  await asking.getByRole('button', { name: 'Ask to publish' }).click()
  await expect(asking.getByRole('alert')).toContainText(/reason|why/i)
  await asking.getByRole('textbox', { name: 'Why it should be published' }).fill('The desk reads the results every morning.')
  await check(page)
  await shot(page, 'site-ask-publish', project)
  await asking.getByRole('button', { name: 'Ask to publish' }).click()
  await expect(page.locator('[data-tour="site-waiting"]')).toContainText('for approval since')
  await check(page)
  await shot(page, 'site-waiting', project)
  const address = page.url()

  await signInAs(page, 'Microsoft', 'Jane Jones')
  await page.goto('/approvals')
  await page.getByRole('link', { name: new RegExp(`${person}.*${site}`) }).click()
  await expect(page.getByRole('heading', { name: `${person} asks to publish ${site}` })).toBeVisible()
  await expect(page.locator('[data-tour="download-site"]')).toContainText(`online at once as the site ${site}`)
  await check(page)
  await shot(page, 'site-publish-approval', project)
  await page.getByRole('button', { name: 'Approve' }).click()
  await expect(page.getByText('Jane Jones approved')).toBeVisible()

  await signInAs(page, 'Microsoft', person)
  await page.goto(address)
  await expect(page.locator('[data-tour="site-waiting"]')).toHaveCount(0)
  await expect(page.locator('[data-tour="site-versions"]')).toContainText('Live')
})

test('an admin reads the report and adds a pattern to the DLP library', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/downloads')
  await expect(page.getByRole('heading', { name: 'Downloads', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'DLP patterns' })).toContainText('isin')
  await check(page)
  await shot(page, 'admin-downloads', project)

  const run = Date.now().toString(36)
  const id = `client-id-${project === 'desktop' ? 'desk' : 'phone'}-${run}`
  await page.getByRole('link', { name: 'New pattern' }).click()
  await page.getByRole('textbox', { name: 'Name' }).fill(`Client id ${project} ${run}`)
  await page.getByRole('textbox', { name: 'ID' }).fill(id)
  await page.getByRole('textbox', { name: 'Regular expression' }).fill('\\bCL-[0-9]{6}\\b')
  await page.getByRole('textbox', { name: 'Try it on a line' }).fill('client CL-123456 bought')
  await expect(page.getByText('Matches.')).toBeVisible()
  await check(page)
  await shot(page, 'dlp-pattern', project)
  await page.getByRole('button', { name: 'Create pattern' }).click()
  await expect(page.getByRole('heading', { name: `Client id ${project} ${run}` })).toBeVisible()
  await expect(page.getByLabel('The regular expression')).toHaveText('\\bCL-[0-9]{6}\\b')
  await page.getByRole('link', { name: 'History' }).click()
  await expect(page.getByText('Version 1').or(page.getByText(/v1\b/)).first()).toBeVisible()
})
