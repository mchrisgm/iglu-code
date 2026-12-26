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

// Zoe and Xander (Developers, so a copy needs a yes and they may offer an igloo) and Wanda and Yusuf
// (Analysts, whose igloos are smaller) are in no other file; Carol owns Developers and approves.
const people: Record<string, string> = { desktop: 'Zoe Zhang', 'phone-360': 'Xander Xu' }
const recipients: Record<string, string> = { desktop: 'Wanda Wood', 'phone-360': 'Yusuf Yilmaz' }

// Each test deletes an igloo and makes another, which alone may take 40 seconds.
test.describe.configure({ timeout: 90_000 })

const card = (page: Page, name: string) => page.getByRole('listitem').filter({ has: page.getByRole('heading', { name, exact: true }) })

/** Signs the person in, with no igloos. */
async function noIgloos(page: Page, person: string) {
  await signInAs(page, 'Microsoft', person)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.evaluate(async () => {
    const list = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string; status: string }[] }).igloos
    // One still being copied can't be deleted yet, so it is asked again.
    for (let tries = 0, left = await list(); left.length > 0 && tries < 40; tries++, left = await list()) {
      for (const i of left) if (i.status !== 'deleting') await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
      await new Promise((r) => setTimeout(r, 500))
    }
  })
}

/** Signs the person in with one running igloo of that name and no other: two may run at a time. */
async function onlyIgloo(page: Page, person: string, name: string, extra: { cores?: number; repos?: { provider: string; repo: string }[] } = {}): Promise<string> {
  await noIgloos(page, person)
  const id = await page.evaluate(
    async ({ name, cores = 2, repos }) => {
      const res = await fetch('/api/igloos', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name, description: 'For the tests', template_id: 'base', settings: { 'igloos.cores': cores, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 }, repos }),
      })
      return res.ok ? ((await res.json()) as { id: string }).id : `${res.status} ${await res.text()}`
    },
    { name, ...extra },
  )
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

test('an owner offers an igloo to someone, who sees what changes and accepts', async ({ page }, testInfo) => {
  test.setTimeout(90_000)
  const project = testInfo.project.name
  const [person, recipient] = [people[project], recipients[project]]
  const name = `handover-${project === 'desktop' ? 'desk' : 'phone'}`
  await noIgloos(page, recipient)
  // One more core than the recipient may have: the tests share the 16 of Developers' pool.
  await onlyIgloo(page, person, name, { cores: 5, repos: [{ provider: 'azure_devops', repo: 'firm/QuantResearch/risk-models' }] })

  const dialog = page.getByRole('dialog', { name: `Transfer ${name}` })
  const offer = async () => {
    await card(page, name).getByText('More', { exact: true }).click()
    await card(page, name).getByRole('button', { name: 'Transfer' }).click()
    await dialog.getByRole('searchbox', { name: 'Find a person' }).fill(recipient.split(' ')[0])
    await dialog.getByRole('combobox', { name: 'New owner' }).selectOption({ label: recipient })
    const check = dialog.getByRole('region', { name: `What changes for ${recipient}` })
    await check.getByText(/settings change to what/).click()
    await expect(check).toContainText('Cores per igloo: 4 instead of 5')
    await expect(check).toContainText('firm/QuantResearch/risk-models')
  }
  await offer()
  await dialog.getByRole('textbox', { name: 'Message' }).fill('You look after the risk models from January.')
  await checked(page, 'transfer-offer', project)
  await dialog.getByRole('button', { name: 'Offer igloo' }).click()
  await expect(dialog.getByRole('status')).toContainText(`Offered to ${recipient}`)
  await dialog.getByRole('button', { name: 'Close' }).last().click()

  // It can be taken back, and offered again.
  const transfers = page.getByRole('list', { name: 'Igloo transfers' })
  await expect(transfers).toContainText(`You offered ${name} to ${recipient}.`)
  await transfers.getByRole('button', { name: `See the offer of ${name}` }).click()
  const open = page.getByRole('dialog', { name: `Transfer of ${name}` })
  await open.getByRole('button', { name: 'Withdraw the offer' }).click()
  await expect(open.getByRole('status')).toContainText('was withdrawn')
  await open.getByRole('button', { name: 'Close' }).last().click()
  await expect(transfers).toHaveCount(0)
  await offer()
  await dialog.getByRole('textbox', { name: 'Message' }).fill('You look after the risk models from January.')
  await dialog.getByRole('button', { name: 'Offer igloo' }).click()
  await expect(dialog.getByRole('status')).toContainText(`Offered to ${recipient}`)

  await signInAs(page, 'Microsoft', recipient)
  await page.getByRole('link', { name: 'Approvals', exact: true }).click()
  await page.getByRole('link', { name: `${person} offers you the igloo ${name}` }).click()
  await open.getByText(/settings change to what you may have/).click()
  await expect(open.getByRole('region', { name: 'What changes' })).toContainText('Cores per igloo: 4 instead of 5')
  await expect(open).toContainText('You look after the risk models from January.')
  await checked(page, 'transfer-answer', project)
  await open.getByRole('button', { name: 'Accept igloo' }).click()
  await expect(open.getByRole('status')).toContainText(`${name} is yours now.`, { timeout: 45_000 })
  await open.getByRole('button', { name: 'Close' }).last().click()
  await expect(card(page, name)).toContainText('Saved')

  await signInAs(page, 'Microsoft', person)
  await expect(page.getByText('No igloos yet')).toBeVisible()
})

test('an admin offers someone’s igloo with a reason, and the recipient declines', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const [person, recipient] = [people[project], recipients[project]]
  const name = `leaver-${project === 'desktop' ? 'desk' : 'phone'}`
  await noIgloos(page, recipient)
  await onlyIgloo(page, person, name)

  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto('/admin/live')
  await page.getByPlaceholder('Name, owner, address, template').fill(name)
  await page.getByRole('button', { name: `Details and actions for ${name}`, exact: true }).click()
  await page.getByRole('dialog', { name, exact: true }).getByRole('button', { name: 'Transfer' }).click()
  const dialog = page.getByRole('dialog', { name: `Transfer ${name}` })
  await dialog.getByRole('searchbox', { name: 'Find a person' }).fill(recipient.split(' ')[0])
  await dialog.getByRole('combobox', { name: 'New owner' }).selectOption({ label: recipient })
  await expect(dialog.getByRole('region', { name: `What changes for ${recipient}` })).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Offer igloo' })).toBeDisabled()
  await dialog.getByRole('textbox', { name: 'Reason' }).fill(`${person} moves to another team.`)
  await checked(page, 'transfer-admin', project, '[data-tour="transfer-form"]')
  await dialog.getByRole('button', { name: 'Offer igloo' }).click()
  await expect(dialog.getByRole('status')).toContainText(`${person} keeps it until then`)

  await signInAs(page, 'Microsoft', recipient)
  const transfers = page.getByRole('list', { name: 'Igloo transfers' })
  await expect(transfers).toContainText(`Carol Clark offers you ${person}’s igloo ${name}.`)
  await checked(page, 'dashboard-transfers', project)
  await transfers.getByRole('button', { name: `Answer the offer of ${name}` }).click()
  const open = page.getByRole('dialog', { name: `Transfer of ${name}` })
  await open.getByRole('button', { name: 'Decline' }).click()
  await expect(open.getByRole('status')).toContainText(`You declined ${name}.`)
  await open.getByRole('button', { name: 'Close' }).last().click()
  await expect(transfers).toHaveCount(0)

  await signInAs(page, 'Microsoft', person)
  await expect(card(page, name)).toContainText('Running')
  await page.goto('/notifications')
  await expect(page.getByText(`${person} moves to another team.`).first()).toBeVisible()
})

test('an owner exports the work folder once an approver has read the list of files', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const person = people[project]
  const name = `export-${project === 'desktop' ? 'desk' : 'phone'}`
  await onlyIgloo(page, person, name)

  await card(page, name).getByText('More', { exact: true }).click()
  await card(page, name).getByRole('button', { name: 'Export' }).click()
  const dialog = page.getByRole('dialog', { name: `Export ${name}` })
  await expect(dialog.getByRole('button', { name: 'Ask to export' })).toBeDisabled()
  await expect(dialog.getByRole('group', { name: 'What to export' })).toHaveCount(0)
  await dialog.getByRole('checkbox', { name: '.venv' }).uncheck()
  await dialog.getByRole('textbox', { name: 'Why you need it' }).fill(`The ${project} model goes to the regulator.`)
  await checked(page, 'export-ask', project)
  await dialog.getByRole('button', { name: 'Ask to export' }).click()
  await dialog.getByRole('status').getByRole('link', { name: 'Downloads' }).click()
  const mine = page.getByRole('list', { name: 'Download requests' }).getByRole('listitem').filter({ hasText: `Work folder of ${name}` }).first()
  await expect(mine).toContainText('Waiting for approval', { timeout: 20_000 })
  await expect(mine).toContainText('without node_modules and __pycache__')

  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Approvals', exact: true }).click()
  await page.getByRole('link', { name: `${person}: export the work folder of ${name}` }).first().click()
  await expect(page.getByRole('heading', { name: `${person} asks to export the work folder of ${name}` })).toBeVisible()
  const files = page.getByRole('region', { name: 'Files in the export' })
  await expect(files).toContainText('results/summary.csv')
  await expect(page.locator('[data-tour="download-findings"]')).toContainText('results/curve.py')
  await checked(page, 'export-approval', project)
  await page.getByRole('button', { name: 'Approve' }).click()
  await expect(page.getByText('Carol Clark approved')).toBeVisible()

  await signInAs(page, 'Microsoft', person)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto('/downloads')
  await checked(page, 'export-ready', project)
  const [download] = await Promise.all([page.waitForEvent('download'), mine.getByRole('link', { name: 'Download' }).click()])
  expect(download.suggestedFilename()).toMatch(/\.tar\.zst$/)
  await page.reload()
  await expect(mine).toContainText('Approved')
  await expect(mine.getByRole('link', { name: 'Download' })).toHaveCount(0) // once
})

test('an admin exports a whole igloo, imports it for someone else and deletes the export', async ({ page }, testInfo) => {
  test.setTimeout(90_000)
  const project = testInfo.project.name
  const [person, recipient] = [people[project], recipients[project]]
  const name = `whole-${project === 'desktop' ? 'desk' : 'phone'}`
  await noIgloos(page, recipient)
  await onlyIgloo(page, person, name)

  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto('/admin/live')
  await page.getByPlaceholder('Name, owner, address, template').fill(name)
  await page.getByRole('button', { name: `Details and actions for ${name}`, exact: true }).click()
  await page.getByRole('dialog', { name, exact: true }).getByRole('button', { name: 'Export' }).click()
  const dialog = page.getByRole('dialog', { name: `Export ${name}` })
  await expect(dialog.getByRole('button', { name: 'Export work folder' })).toBeDisabled()
  await dialog.getByRole('radio', { name: 'Whole igloo' }).check()
  await expect(dialog).toContainText(`${name} is stopped while its disk is copied`)
  await dialog.getByRole('textbox', { name: 'Reason' }).fill(`${person} leaves in January.`)
  await checked(page, 'export-admin', project, '[data-tour="export-form"]')
  await dialog.getByRole('button', { name: 'Export igloo' }).click()
  await dialog.getByRole('status').getByRole('link', { name: 'Admin → Exports' }).click()

  const item = page.getByRole('list', { name: 'Exports' }).getByRole('listitem').filter({ hasText: `${name} · ${person}` }).first()
  await expect(item).toContainText('Ready', { timeout: 45_000 })
  await checked(page, 'admin-exports', project)
  await item.getByRole('button', { name: `Import ${name}` }).click()
  const importing = page.getByRole('dialog', { name: `Import ${name}` })
  await importing.getByRole('searchbox', { name: 'Find a person' }).fill(recipient.split(' ')[0])
  await importing.getByRole('combobox', { name: 'New owner' }).selectOption({ label: recipient })
  await importing.getByRole('textbox', { name: 'Name', exact: true }).fill(`${name}-again`)
  await importing.getByRole('textbox', { name: 'Reason' }).fill('You take over from January.')
  await checked(page, 'import-igloo', project)
  await importing.getByRole('button', { name: 'Import igloo' }).click()
  await expect(page.getByRole('status').filter({ hasText: `It belongs to ${recipient}` })).toBeVisible()

  // A file that this Iglu did not make needs its template named.
  await page.getByRole('button', { name: /^Import exports-mock:/ }).click()
  const foreign = page.getByRole('dialog', { name: 'Import a file' })
  await foreign.getByRole('combobox', { name: 'Template it was made from' }).selectOption({ index: 1 })
  await expect(foreign.getByRole('button', { name: 'Import igloo' })).toBeDisabled()
  await checked(page, 'import-file', project)
  await foreign.getByRole('button', { name: 'Cancel' }).click()

  await signInAs(page, 'Microsoft', recipient)
  await expect(card(page, `${name}-again`)).toContainText('Running', { timeout: 45_000 })
  await page.goto('/notifications')
  await expect(page.getByText('You take over from January.').first()).toBeVisible()
  await signInAs(page, 'Microsoft', person)
  await expect(card(page, name)).toContainText('Running', { timeout: 30_000 }) // it started again

  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto('/admin/exports')
  await item.getByRole('button', { name: `Delete the export of ${name}` }).click()
  await page.getByRole('dialog', { name: `Delete the export of ${name}?` }).getByRole('button', { name: 'Delete export' }).click()
  await expect(page.getByRole('status').filter({ hasText: `The export of ${name} is deleted.` })).toBeVisible()
  await expect(item).toHaveCount(0)
  // Every test shares the team's 16 cores: what stays running here keeps a later one's igloo waiting.
  await noIgloos(page, recipient)
  await noIgloos(page, person)
})
