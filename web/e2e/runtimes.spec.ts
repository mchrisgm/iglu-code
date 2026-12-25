import { createHash } from 'node:crypto'
import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

const versions = (page: Page, lang: string) => page.getByRole('list', { name: `Versions of ${lang}` })
const versionRow = (page: Page, lang: string, version: string) => versions(page, lang).getByRole('listitem').filter({ hasText: new RegExp(`^${version.replaceAll('.', '\\.')}`) })

test('an admin reads the runtime catalogue, checks upstream and imports R with its own checksum', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Runtimes' }).click()
  await expect(page.getByRole('heading', { name: 'Runtimes', level: 1 })).toBeVisible()

  // The mock seeds Python 3.12.7 blocked by a critical finding and Node 20 past its end of life.
  await expect(versionRow(page, 'Python', '3.12.8')).toContainText('Current')
  await expect(versionRow(page, 'Python', '3.12.7')).toContainText('Blocked')
  await expect(versionRow(page, 'Python', '3.12.7')).toContainText('critical')
  await expect(versionRow(page, 'Python', '3.14.0')).toContainText('Not published')
  await expect(versionRow(page, 'Node.js', '20.18.1')).toContainText('Ended')
  await expect(versions(page, 'ruff')).toBeVisible()

  // The mock seeds Python 3.12.8 a quarter of the way through its patch rollout.
  const rollout = page.getByRole('list', { name: 'Patch rollouts' }).getByRole('listitem').filter({ hasText: 'Python 3.12.8' })
  await expect(rollout).toContainText(/Rolling out|Paused/)
  await expect(rollout).toContainText(/25% of igloos on its line|All igloos on its line/)

  await page.getByRole('button', { name: 'Check for updates' }).click()
  const upstream = page.getByRole('list', { name: 'New versions upstream' })
  await expect(upstream).toContainText('Node.js 24.24.0 for Windows')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'runtimes', project)

  // One project imports and publishes, so the two never race over the shared mock.
  if (project !== 'desktop') return
  if ((await versions(page, 'R').count()) === 0 || (await versionRow(page, 'R', '4.6.2').count()) === 0) {
    await upstream.getByRole('button', { name: 'Import R 4.6.2', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'Import R 4.6.2?' })
    await expect(dialog).toContainText('Upstream publishes none')
    await dialog.getByRole('button', { name: 'Import' }).click()
    await expect(dialog).toContainText('Paste a SHA-256')
    const link = 'https://cdn.posit.co/r/manylinux_2_34/R-4.6.2-manylinux_2_34.tar.gz'
    await dialog.getByLabel('Published checksum').fill(createHash('sha256').update(`iglu mock runtime ${link}`).digest('hex'))
    await settled(page)
    expect((await scan(page)).violations).toEqual([])
    await shot(page, 'runtime-import', project)
    await dialog.getByRole('button', { name: 'Import' }).click()
    await expect(dialog).toBeHidden()
  }
  const r = versionRow(page, 'R', '4.6.2')
  await expect(r).toBeVisible()
  if ((await r.textContent())?.includes('Not published')) {
    await r.getByRole('button', { name: 'Publish as supported R 4.6.2' }).click()
    await page.getByRole('dialog', { name: 'Publish as supported R 4.6.2?' }).getByRole('button', { name: 'Publish as supported' }).click()
  }
  await expect(r).toContainText('Supported')
  await expect(r).toContainText('No known vulnerabilities')

  // Its build for Windows igloos comes later, and is published by itself.
  if (!(await r.textContent())?.includes('Windows: ')) {
    if ((await upstream.count()) === 0) await page.getByRole('button', { name: 'Check for updates' }).click()
    await upstream.getByRole('button', { name: 'Import R 4.6.2 for Windows' }).click()
    const dialog = page.getByRole('dialog', { name: 'Import R 4.6.2 for Windows?' })
    const link = 'https://cloud.r-project.org/bin/windows/base/old/4.6.2/R-4.6.2-win.exe'
    await dialog.getByLabel('Published checksum').fill(createHash('sha256').update(`iglu mock runtime ${link}`).digest('hex'))
    await dialog.getByRole('button', { name: 'Import' }).click()
    await expect(dialog).toBeHidden()
    await expect(r).toContainText('Not published.')
    await r.scrollIntoViewIfNeeded()
    await settled(page)
    expect((await scan(page)).violations).toEqual([])
    if (process.env.IGLU_SCREENSHOTS === '1') await r.screenshot({ path: `../docs/screenshots/runtime-windows-build-${project}.png` })
    await r.getByRole('button', { name: 'Publish for Windows R 4.6.2' }).click()
    const publish = page.getByRole('dialog', { name: 'Publish for Windows R 4.6.2?' })
    await expect(publish).toContainText('Windows igloos are offered it too.')
    await publish.getByRole('button', { name: 'Publish for Windows' }).click()
    await expect(publish).toBeHidden()
  }
  await expect(r).toContainText('Windows: No known vulnerabilities')
  await expect(r).not.toContainText('Not published.')

  // An admin pauses the Python rollout and resumes it.
  const pause = rollout.getByRole('button', { name: 'Pause the rollout of Python 3.12.8' })
  if ((await pause.count()) === 0) await rollout.getByRole('button', { name: 'Resume the rollout of Python 3.12.8' }).click()
  await pause.click()
  await expect(rollout).toContainText('Paused by an admin.')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await rollout.scrollIntoViewIfNeeded()
  await shot(page, 'runtime-rollout-paused', project)
  await rollout.getByRole('button', { name: 'Resume the rollout of Python 3.12.8' }).click()
  await expect(rollout).toContainText('Rolling out')
})

test('an admin imports a tool version from its address', async ({ page }, testInfo) => {
  // One project imports, so the projects never race over the shared mock.
  test.skip(testInfo.project.name !== 'desktop')
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/runtimes')
  await page.getByRole('button', { name: 'Import from address' }).click()
  const dialog = page.getByRole('dialog', { name: 'Import from address' })
  await dialog.getByRole('button', { name: 'Import' }).click()
  await expect(dialog).toContainText('Choose a language or tool.')
  const link = 'https://github.com/astral-sh/uv/releases/download/0.99.0/uv-x86_64-unknown-linux-gnu.tar.gz'
  await dialog.getByLabel('Language or tool').selectOption('uv')
  await dialog.getByLabel('Version').fill('0.99.0')
  await dialog.getByLabel('Artifact address').fill(link)
  await dialog.getByLabel('Published checksum').fill(createHash('sha256').update(`iglu mock runtime ${link}`).digest('hex'))
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await dialog.getByRole('button', { name: 'Import' }).click()
  await expect(dialog).toBeHidden()
  await expect(versionRow(page, 'uv', '0.99.0')).toContainText('Not published')
})

test('an auditor reads runtimes but cannot change or import them', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/runtimes')
  await expect(versionRow(page, 'Python', '3.12.8')).toContainText('Current')
  await expect(page.getByRole('list', { name: 'Patch rollouts' })).toContainText('Python 3.12.8')
  await expect(page.getByRole('button', { name: /^(Block|Deprecate|Make|Publish|Check for updates|Pause|Resume)/ })).toHaveCount(0)
})

test('the runtime report shows what needs attention', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/runtimes')
  await page.getByRole('link', { name: 'Report' }).click()
  await expect(page.getByRole('heading', { name: 'Runtime report', level: 1 })).toBeVisible()
  // The mock's Node 20.18.1 ended in April 2026. What igloos have installed
  // depends on the igloos other tests are making, so only the sections are checked.
  await expect(page.getByRole('list', { name: 'End of life within 90 days' })).toContainText('Node.js 20.18.1')
  await expect(page.getByRole('heading', { name: 'On deprecated or blocked versions' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'In use by group' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'runtime-report', testInfo.project.name)
})
