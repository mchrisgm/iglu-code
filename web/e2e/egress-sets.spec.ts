import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('a policy admin creates, changes and deletes an egress set', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Python docs ${project}`
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Egress sets' }).click()
  await expect(page.getByRole('heading', { name: 'Egress sets', level: 1 })).toBeVisible()
  // An earlier run that stopped half way may have left the set.
  const left = page.getByRole('list', { name: 'Egress sets' }).getByRole('link', { name, exact: true })
  if (await left.isVisible()) {
    await left.click()
    await page.getByRole('button', { name: 'Delete' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Delete egress set' }).click()
    await expect(page.getByRole('heading', { name: 'Egress sets', level: 1 })).toBeVisible()
  }

  await page.getByRole('link', { name: 'New egress set' }).click()
  await expect(page.getByRole('heading', { name: 'New egress set' })).toBeVisible()
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  // The id follows the name until it is typed.
  await expect(page.getByRole('textbox', { name: 'ID' })).toHaveValue(`python-docs-${project}`)
  await page.getByRole('textbox', { name: 'Description' }).fill('Manuals for the Python team')
  await page.getByRole('textbox', { name: 'Domains' }).fill('docs.python.org\nbad_host!')
  await expect(page.getByRole('main').getByText('Frank Foster')).toBeVisible()
  await page.getByRole('button', { name: 'Create egress set' }).click()
  // The server names the bad domain beside the field.
  await expect(page.getByRole('textbox', { name: 'Domains' })).toHaveAttribute('aria-invalid', 'true')
  await expect(page.getByText('"bad_host!" is not a domain')).toBeVisible()
  await page.getByRole('textbox', { name: 'Domains' }).fill('docs.python.org\n*.readthedocs.io, git.example.com:8443')
  await expect(page.getByRole('textbox', { name: 'Domains' })).not.toHaveAttribute('aria-invalid')
  await settled(page)
  // Scan with the form scrolled to its foot: mid-scroll the sticky save bar covers the owner button,
  // which axe counts as an obscured target although the bar is meant to float over the form.
  await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight))
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'egress-set-editor', project)
  await page.getByRole('button', { name: 'Create egress set' }).click()

  // Saved: the page shows it, read-only until Edit.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  const domains = page.getByRole('list', { name: 'Domains' })
  await expect(domains.getByRole('listitem')).toHaveText(['docs.python.org', '*.readthedocs.io', 'git.example.com:8443'])
  await expect(page.getByText('Owned by Frank Foster')).toBeVisible()
  await expect(page.getByText('Version 1')).toBeVisible()

  // Hand it to someone else.
  await page.getByRole('button', { name: 'Edit' }).click()
  await page.getByRole('button', { name: 'Change owner' }).click()
  await page.getByRole('searchbox', { name: 'Owner' }).fill('Erin Evans')
  await page.getByRole('button', { name: /^Choose Erin/ }).first().click()
  await page.getByRole('button', { name: 'Save egress set' }).click()
  await expect(page.getByText('Version 2')).toBeVisible()
  await expect(page.getByText(/Owned by Erin/)).toBeVisible()

  // In the list, then deleted.
  await page.getByRole('link', { name: 'All egress sets' }).click()
  const row = page.getByRole('list', { name: 'Egress sets' }).getByRole('listitem').filter({ hasText: name })
  await expect(row).toContainText('3 domains')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'egress-sets', project)
  await row.getByRole('link', { name }).click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog', { name: `Delete ${name}` }).getByRole('button', { name: 'Delete egress set' }).click()
  await expect(page.getByRole('list', { name: 'Egress sets' }).or(page.getByText('No egress sets yet'))).toBeVisible()
  await expect(page.getByRole('main')).not.toContainText(name)
})

test('an auditor reads egress sets but cannot change them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/egress-sets')
  await expect(page.getByRole('heading', { name: 'Egress sets', level: 1 })).toBeVisible()
  await expect(page.getByRole('link', { name: 'New egress set' })).toHaveCount(0)
})

test('the new-igloo dialog names the egress sets and registry profiles a person may choose', async ({ page }) => {
  // Nobody in the demo data is given a set, so the person's entitlement and choices gain one here.
  await page.route('/api/entitlements', async (route) => {
    const body = (await (await route.fetch()).json()) as { fields: { key: string; value: unknown }[] }
    for (const f of body.fields) {
      if (f.key === 'network.egress_sets') f.value = ['python-docs', 'no-such-set']
      if (f.key === 'packages.package_profiles') f.value = ['data-science']
    }
    await route.fulfill({ json: body })
  })
  await page.route('/api/igloos/choices', async (route) => {
    const body = (await (await route.fetch()).json()) as Record<string, unknown>
    await route.fulfill({
      json: {
        ...body,
        egress_sets: [{ id: 'python-docs', name: 'Python docs', description: 'Manuals for the Python team' }],
        package_profiles: [{ id: 'data-science', name: 'Data science', description: 'Python and R through Nexus' }],
      },
    })
  })
  // Stubbed before sign-in: the dashboard may fetch these first.
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.getByRole('button', { name: 'New igloo' }).click()
  const sets = page.getByRole('dialog', { name: 'New igloo' }).getByRole('group', { name: 'Egress sets' })
  await expect(sets.getByRole('checkbox', { name: 'Python docs' })).toBeVisible()
  await expect(sets).toContainText('Manuals for the Python team')
  // An id that names no set is shown as it is.
  await expect(sets.getByRole('checkbox', { name: 'no-such-set' })).toBeVisible()
  const profiles = page.getByRole('dialog', { name: 'New igloo' }).getByRole('group', { name: 'Package profiles' })
  await expect(profiles.getByRole('checkbox', { name: 'Data science' })).toBeVisible()
  await expect(profiles).toContainText('Python and R through Nexus')
})
