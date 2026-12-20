import { readFileSync } from 'node:fs'
import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

// The registries the profile points at, made and removed through the API as the signed-in admin.
const registries = (project: string) => [
  { id: `prof-pypi-${project}`, name: `Profile PyPI ${project}`, ecosystem: 'pip', url: 'https://nexus.firm.example/repository/pypi/simple/' },
  { id: `prof-pypi-ml-${project}`, name: `Profile PyPI ML ${project}`, ecosystem: 'pip', url: 'https://ml.firm.example/simple/' },
  { id: `prof-npm-${project}`, name: `Profile npm ${project}`, ecosystem: 'npm', url: 'https://nexus.firm.example/repository/npm/' },
]

const reset = (page: Page, profile: string, regs: { id: string }[], make: unknown[]) =>
  page.evaluate(
    async ({ profile, ids, make }) => {
      await fetch(`/api/admin/package-profiles/${profile}`, { method: 'DELETE' })
      for (const id of ids) await fetch(`/api/admin/package-registries/${id}`, { method: 'DELETE' })
      for (const body of make) {
        const res = await fetch('/api/admin/package-registries', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
        if (!res.ok) throw new Error(`registry: ${res.status} ${await res.text()}`)
      }
    },
    { profile, ids: regs.map((r) => r.id), make },
  )

test('a policy admin builds a registry profile and reads the files it writes', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Data science ${project}`
  const id = `data-science-${project}`
  const regs = registries(project)
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await reset(page, id, regs, regs)
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Registry profiles' }).click()
  await expect(page.getByRole('heading', { name: 'Registry profiles', level: 1 })).toBeVisible()

  await page.getByRole('link', { name: 'New profile' }).click()
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await expect(page.getByRole('textbox', { name: 'ID' })).toHaveValue(id)
  await page.getByRole('textbox', { name: 'Description' }).fill('Python and JavaScript through Nexus')

  // pip: the ML index first, then Nexus, then Nexus moved up to be the primary.
  const pip = page.getByRole('region', { name: /^pip/ })
  await pip.getByRole('combobox', { name: /^Registry for pip/ }).selectOption({ label: regs[1].name })
  await pip.getByRole('combobox', { name: /^Extra registry for pip/ }).selectOption({ label: regs[0].name })
  await pip.getByRole('button', { name: `Move ${regs[0].name} up` }).click()
  await expect(pip.getByRole('list', { name: /registries$/ }).getByRole('listitem')).toContainText([regs[0].name, regs[1].name])
  await pip.getByRole('textbox', { name: 'Timeout (seconds)' }).fill('soon')
  await pip.getByRole('combobox', { name: 'Require hashes' }).selectOption({ label: 'Yes' })

  const npm = page.getByRole('region', { name: /^npm/ })
  // No options until the package manager has a registry.
  await expect(npm.getByRole('combobox', { name: 'Ignore install scripts' })).toHaveCount(0)
  await npm.getByRole('combobox', { name: /^Registry for npm/ }).selectOption({ label: regs[2].name })
  await npm.getByRole('combobox', { name: 'Ignore install scripts' }).selectOption({ label: 'Yes' })
  await npm.getByRole('textbox', { name: 'Scoped registries' }).fill(`@firm=${regs[2].id}`)

  // The server names the bad option; the form keeps everything.
  await page.getByRole('button', { name: 'Create profile' }).click()
  await expect(page.getByRole('alert')).toContainText('The pip option "timeout" has a value it cannot take.')
  await pip.getByRole('textbox', { name: 'Timeout (seconds)' }).fill('30')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'package-profile-editor', project)
  await page.getByRole('button', { name: 'Create profile' }).click()

  // Saved: read-only, with exactly the files an igloo gets.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText('Version 1')).toBeVisible()
  const files = page.getByRole('region', { name: 'Files this profile writes' })
  const pipConf = files.getByLabel('Content of /etc/pip.conf')
  await expect(pipConf).toContainText(`# Managed by Iglu, profile ${name} v1. Edits will be overwritten.`)
  await expect(pipConf).toContainText('index-url = https://nexus.firm.example/repository/pypi/simple/')
  await expect(pipConf).toContainText('timeout = 30')
  await expect(files.getByLabel('Content of /etc/npmrc')).toContainText(`@firm:registry=https://nexus.firm.example/repository/npm/`)
  await expect(files.getByLabel('Content of /etc/npmrc')).toContainText('ignore-scripts=true')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'package-profile', project)

  // Changed: the extra index goes, and the files follow.
  await page.getByRole('button', { name: 'Edit' }).click()
  await page.getByRole('region', { name: /^pip/ }).getByRole('button', { name: `Remove ${regs[1].name} from pip (also uv, poetry, pipenv)` }).click()
  await page.getByRole('button', { name: 'Save profile' }).click()
  await expect(page.getByText('Version 2')).toBeVisible()
  await expect(page.getByLabel('Content of /etc/pip.conf')).not.toContainText('extra-index-url')

  // A registry the profile uses cannot be deleted; the list shows the profile.
  await page.getByRole('link', { name: 'All registry profiles' }).click()
  const row = page.getByRole('list', { name: 'Registry profiles' }).getByRole('listitem').filter({ hasText: name })
  await expect(row).toContainText('pip, npm')
  await expect(row).toContainText('2 registries')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'package-profiles', project)

  await row.getByRole('link', { name }).click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog', { name: `Delete ${name}` }).getByRole('button', { name: 'Delete profile' }).click()
  await expect(page.getByRole('heading', { name: 'Registry profiles', level: 1 })).toBeVisible()
  await expect(page.getByRole('main')).not.toContainText(name)
  await reset(page, id, regs, [])
})

test('a profile gives apt a signing key, and only a public key', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Debian mirror ${project}`
  const id = `debian-mirror-${project}`
  const regs = [{ id: `prof-deb-${project}`, name: `Profile Debian ${project}`, ecosystem: 'apt', url: 'https://apt.firm.example/debian' }]
  const key = readFileSync(new URL('./fixtures/firm-apt.asc', import.meta.url), 'utf8')
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await reset(page, id, regs, regs)
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Registry profiles' }).click()
  await page.getByRole('link', { name: 'New profile' }).click()
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  const apt = page.getByRole('region', { name: /^apt/ })
  await apt.getByRole('combobox', { name: /^Registry for apt/ }).selectOption({ label: regs[0].name })
  await apt.getByRole('textbox', { name: 'Signing key' }).fill(key.replaceAll('PUBLIC', 'PRIVATE'))
  await page.getByRole('button', { name: 'Create profile' }).click()
  await expect(page.getByRole('alert')).toContainText('The apt option "signing_key" has a value it cannot take.')
  await apt.getByRole('textbox', { name: 'Signing key' }).fill(key)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await page.getByRole('button', { name: 'Create profile' }).click()

  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText('Set. The key is among the files below.')).toBeVisible()
  const files = page.getByRole('region', { name: 'Files this profile writes' })
  await expect(files.getByLabel('Content of /etc/apt/sources.list.d/iglu.sources')).toContainText(`Signed-By: /etc/apt/keyrings/iglu-${id}.asc`)
  await expect(files.getByLabel(`Content of /etc/apt/keyrings/iglu-${id}.asc`)).toContainText('-----BEGIN PGP PUBLIC KEY BLOCK-----')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'package-profile-apt-key', project)
  await reset(page, id, regs, [])
})

test('the files preview shows registry credentials with their secrets masked', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Private PyPI ${project}`
  const id = `private-pypi-${project}`
  const regs = [{ id: `prof-priv-${project}`, name: `Private index ${project}`, ecosystem: 'pip', url: 'https://nexus.firm.example/simple/', auth: 'basic', secret_name: 'nexus-pypi-cred' }]
  await signInAs(page, 'Microsoft', 'Frank Foster')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await reset(page, id, regs, regs)
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Registry profiles' }).click()
  await page.getByRole('link', { name: 'New profile' }).click()
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await page.getByRole('region', { name: /^pip/ }).getByRole('combobox', { name: /^Registry for pip/ }).selectOption({ label: regs[0].name })
  await page.getByRole('button', { name: 'Create profile' }).click()

  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  const files = page.getByRole('region', { name: 'Files this profile writes' })
  await expect(files.getByLabel('Content of /etc/iglu/packages.env')).toContainText("NETRC='/run/iglu/creds/netrc'")
  await expect(files.getByLabel('Content of /run/iglu/creds/netrc')).toContainText('machine nexus.firm.example login ******** password ********')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'package-profile-credentials', project)
  await reset(page, id, regs, [])
})

test('the new-igloo dialog shows a profile locked while it needs a secret the person may not use', async ({ page }, testInfo) => {
  await page.route('/api/entitlements', async (route) => {
    const body = (await (await route.fetch()).json()) as { fields: { key: string; value: unknown }[] }
    for (const f of body.fields) if (f.key === 'packages.package_profiles') f.value = ['data-science', 'trades']
    await route.fulfill({ json: body })
  })
  await page.route('/api/igloos/choices', async (route) => {
    const body = (await (await route.fetch()).json()) as Record<string, unknown>
    await route.fulfill({
      json: {
        ...body,
        package_profiles: [
          { id: 'data-science', name: 'Data science', description: 'Python and R through Nexus' },
          { id: 'trades', name: 'Trades', description: 'The trading desk npm registry', unavailable: 'Needs credentials for Trades npm, which you may not use.' },
        ],
      },
    })
  })
  // Stubbed before sign-in: the dashboard may fetch these first.
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.getByRole('button', { name: 'New igloo' }).click()
  const profiles = page.getByRole('dialog', { name: 'New igloo' }).getByRole('group', { name: 'Package profiles' })
  await expect(profiles.getByRole('checkbox', { name: 'Data science' })).toBeEnabled()
  await expect(profiles.getByRole('checkbox', { name: 'Trades' })).toBeDisabled()
  await expect(profiles).toContainText('Needs credentials for Trades npm, which you may not use.')
  await profiles.scrollIntoViewIfNeeded()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'new-igloo-locked-profile', testInfo.project.name)
})

test('an auditor reads registry profiles but cannot change them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/package-profiles')
  await expect(page.getByRole('heading', { name: 'Registry profiles', level: 1 })).toBeVisible()
  await expect(page.getByRole('link', { name: 'New profile' })).toHaveCount(0)
})

test('the files preview says when it could not be fetched', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  const profile = { id: 'ds', name: 'Data science', description: '', entries: { pip: ['nexus-pypi'] }, options: {}, version: 1, updated_at: '2026-12-01T00:00:00Z' }
  await page.route('**/api/admin/package-profiles/ds', (route) => route.fulfill({ json: profile }))
  await page.route('**/api/admin/package-profiles/ds/files', (route) => route.fulfill({ status: 500, json: { error: 'internal', message: 'Something failed.' } }))
  await page.goto('/admin/package-profiles/ds')
  await expect(page.getByRole('heading', { name: 'Data science', level: 1 })).toBeVisible()
  await expect(page.getByText('Unable to load the files')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible()
})
