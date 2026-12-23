import type { Page } from '@playwright/test'
import { expect, freshIgloo, overflow, removeIgloo, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png` })
}

const checked = async (page: Page, name: string, project: string, ...parts: string[]) => {
  await settled(page)
  expect((await scan(page, ...parts)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  await shot(page, name, project)
}

// Lena and Otto (Analysts, who may publish with a yes) are in no other file; Jane owns Analysts.
const people: Record<string, string> = { desktop: 'Lena Lind', 'phone-360': 'Otto Olsen' }

const card = (page: Page, name: string) => page.getByRole('listitem').filter({ has: page.getByRole('heading', { name, exact: true }) })

/** Signs the person in on the Dashboard. */
async function home(page: Page, person: string) {
  await signInAs(page, 'Microsoft', person)
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
}

test('someone saves an igloo as a team template, the group’s owner approves it, and igloos start from it', async ({ page }, testInfo) => {
  test.setTimeout(150_000)
  const project = testInfo.project.name
  const person = people[project]
  const end = project === 'desktop' ? 'desk' : 'phone'
  const [name, igloo, started] = [`quant-${end}`, `tools-${end}`, `from-${end}`]

  // What an earlier run left goes first: its owner can delete versions, and its author withdraw.
  await home(page, 'Jane Jones')
  await page.evaluate(async (name) => {
    const { templates } = (await (await fetch('/api/team-templates')).json()) as { templates: { id: string; name: string; versions: { version: string }[] }[] }
    for (const t of templates.filter((t) => t.name === name))
      for (const v of t.versions) await fetch(`/api/team-templates/${t.id}/versions/${v.version}`, { method: 'DELETE' })
  }, name)
  await home(page, person)
  await page.evaluate(async () => {
    const { publishes } = (await (await fetch('/api/team-templates')).json()) as { publishes: { id: string; may_withdraw: boolean }[] }
    for (const p of publishes) if (p.may_withdraw) await fetch(`/api/template-publishes/${p.id}/withdraw`, { method: 'POST' })
  })
  await removeIgloo(page, started)
  const id = await freshIgloo(page, igloo)
  await page.evaluate((id) => fetch(`/api/igloos/${id}/stop`, { method: 'POST' }), id)
  await page.reload()
  await expect(card(page, igloo)).toContainText('Stopped', { timeout: 20_000 })

  // The author says what it is called, whose it is and what stays in it.
  await card(page, igloo).getByText('More', { exact: true }).click()
  await card(page, igloo).getByRole('button', { name: 'Save as team template' }).click()
  const dialog = page.getByRole('dialog', { name: `Save ${igloo} as a team template` })
  const save = dialog.getByRole('button', { name: 'Save as team template' })
  await expect(save).toBeDisabled()
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(name)
  await dialog.getByRole('combobox', { name: 'Group it belongs to' }).selectOption({ label: 'Analysts' })
  await dialog.getByRole('textbox', { name: 'Description (optional)' }).fill('The desk’s libraries and notebook settings.')
  await dialog.getByRole('textbox', { name: 'What is in it (optional)' }).fill('polars and duckdb.')
  await checked(page, 'team-template-save', project)
  await save.click()
  await expect(dialog.getByRole('status')).toContainText(`Iglu is making ${name} from a copy.`)

  // It is copied, cleaned, made a template and scanned; then it waits.
  await dialog.getByRole('link', { name: 'See how far it is' }).click()
  const publish = page.locator('[data-tour="team-template-publish"]')
  await expect(publish).toContainText('Waiting for approval', { timeout: 60_000 })
  await expect(publish).toContainText('Waits for an owner of Analysts.')
  await expect(publish.getByRole('button', { name: 'Approve' })).toHaveCount(0)
  await expect(publish.getByRole('button', { name: 'Withdraw' })).toBeVisible()

  // Jane reads what was removed, what is new in it and what the scan found.
  await home(page, 'Jane Jones')
  await page.getByRole('link', { name: 'Approvals', exact: true }).click()
  await page.getByRole('link', { name: `${person}: share the team template ${name}` }).click()
  await expect(publish.getByRole('heading', { name: 'Removed from the copy' })).toBeVisible()
  await expect(publish).toContainText('SSH keys and settings: 2 files')
  await expect(publish).toContainText('polars 1.32.0 added')
  await expect(publish).toContainText('1 high, 1 medium (1 fixable), 1 low')
  await publish.getByRole('heading', { name: 'Removed from the copy' }).scrollIntoViewIfNeeded()
  await checked(page, 'team-template-approval', project)
  await publish.getByRole('button', { name: 'Deny' }).click()
  await expect(publish.getByText(`Say why, so that ${person} knows what to change.`)).toBeVisible()
  await publish.getByRole('button', { name: 'Approve' }).click()
  await expect(publish).toContainText('Published', { timeout: 15_000 })
  await expect(page.getByRole('list', { name: `Versions of ${name}` })).toContainText('Version 1')

  // It stands apart from the official templates, and an igloo from it runs.
  await home(page, person)
  await removeIgloo(page, igloo)
  await page.reload()
  await page.getByRole('button', { name: 'New igloo' }).first().click()
  const making = page.getByRole('dialog', { name: 'New igloo' })
  await making.getByRole('radio', { name: 'Blank workspace' }).check()
  await making.getByRole('textbox', { name: 'Name', exact: true }).fill(started)
  const teams = making.getByRole('group', { name: 'Team templates' })
  await expect(teams).toContainText(`Made by ${person} in Analysts, based on base 2026.12.1`)
  await teams.getByRole('radio', { name: new RegExp(`^${name}`) }).check()
  await teams.scrollIntoViewIfNeeded()
  await checked(page, 'team-template-new-igloo', project)
  await making.getByRole('button', { name: 'Create igloo' }).click()
  await expect(page.getByRole('dialog', { name: `Making ${started}` }).getByText(`${started} is ready.`)).toBeVisible({ timeout: 30_000 })
  await removeIgloo(page, started)

  // The group's owner looks after it, and admins see it with the official ones.
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  await page.goto('/admin/templates')
  await expect(page.getByRole('list', { name: `Versions of ${name}` })).toContainText(`Made by ${person} in Analysts, based on base 2026.12.1.`)
  await home(page, 'Jane Jones')
  await page.getByRole('link', { name: 'Team templates', exact: true }).click()
  const versions = page.getByRole('list', { name: `Versions of ${name}` })
  await checked(page, 'team-templates', project)
  await versions.getByRole('button', { name: 'Deprecate' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Deprecate' }).click()
  await expect(versions).toContainText('Deprecated')
  await versions.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
  await expect(versions).toHaveCount(0)
})
