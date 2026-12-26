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

/** Signs Sara in, who is in no other test, without the igloos of this screen size: the two sizes run at once, and she may run only a few. */
async function start(page: Page, size: string) {
  // Her GitHub repositories need her GitHub account. The other screen size may be signing her in for
  // the first time, or linking it, at this very moment, and one of the two is then turned away.
  await expect(async () => {
    await signInAs(page, 'Microsoft', 'Sara Stone')
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
    await page.goto('/profile')
    const link = page.getByRole('button', { name: 'Link GitHub', exact: true })
    await expect(link.or(page.getByRole('button', { name: 'Unlink GitHub' }))).toBeVisible()
    if (await link.isVisible()) {
      await link.click()
      await page.getByRole('link', { name: 'Sara Stone' }).click()
      await expect(page.getByRole('button', { name: 'Unlink GitHub' })).toBeVisible()
    }
  }).toPass({ timeout: 40_000 })
  await page.evaluate(async (size) => {
    const mine = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos.filter((i) => i.name.endsWith(size))
    for (const i of await mine()) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await mine()).length > 0 && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
  }, size)
}

/** Opens the New igloo dialog with a repository chosen on the Repos page. */
async function openFrom(page: Page, provider: 'GitHub' | 'Azure DevOps', repo: string) {
  await page.goto('/repos')
  await page.getByRole('button', { name: provider }).click()
  await page.getByRole('button', { name: `Open ${repo} in a new igloo`, exact: true }).click()
  return page.getByRole('dialog', { name: 'New igloo' })
}

const chip = 'Settings suggested by this repo'

test('a trusted repository fills in the dialog, sets its igloo up, and suggests a site and a job', async ({ page }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const name = `setup-${project}`
  await start(page, project)
  await page.goto('/repos')
  const row = page.getByRole('list', { name: 'GitHub repositories' }).getByRole('listitem')
  await expect(row.filter({ hasText: 'firm/risk-dashboard' })).toContainText('Trusted repo config')
  await expect(row.filter({ hasText: 'firm-ds/notebooks' })).not.toContainText('Trusted repo config')
  await shot(page, 'repos-trusted', project)

  const dialog = await openFrom(page, 'GitHub', 'firm/risk-dashboard')
  const file = dialog.getByRole('region', { name: 'What .iglu.yml asks for' })
  await expect(file.getByRole('checkbox', { name: 'Use this repository’s .iglu.yml' })).toBeChecked()
  const memory = dialog.getByRole('spinbutton', { name: 'Memory per igloo (MB)' })
  await expect(memory).toHaveValue('4096')
  const field = (name: string) => dialog.locator('.new-igloo__field').filter({ has: page.getByRole('spinbutton', { name }) })
  await expect(field('Memory per igloo (MB)')).toContainText(chip)

  // A value the person changes is theirs again; the rest goes and comes with the box.
  const cores = dialog.getByRole('spinbutton', { name: 'Cores per igloo' })
  await cores.fill('1')
  await expect(field('Cores per igloo')).not.toContainText(chip)
  await file.getByRole('checkbox', { name: 'Use this repository’s .iglu.yml' }).uncheck()
  await expect(memory).not.toHaveValue('4096')
  await expect(dialog.getByText(chip)).toHaveCount(0)
  await expect(cores).toHaveValue('1')
  await file.getByRole('checkbox', { name: 'Use this repository’s .iglu.yml' }).check()
  await expect(memory).toHaveValue('4096')

  // The commands it would run are there to read before anything runs.
  await file.getByText('Runs 2 setup steps after the clone').click()
  await expect(file).toContainText('python scripts/sample_data.py --days 30')
  await expect(file).toContainText('Suggests 1 site and 1 job')
  // What the policy keeps out is named, with a request for exactly that.
  await expect(file).toContainText('Requested by repo, not available to you')
  await expect(file).toContainText('ms-toolsai.jupyter')
  await file.scrollIntoViewIfNeeded()
  await checked(page, 'repo-setup-dialog', project)
  await file.getByRole('button', { name: 'Request access to Extension allowlist' }).click()
  const ask = page.getByRole('dialog', { name: 'Request access to Extension allowlist' })
  await expect(ask.getByRole('textbox', { name: 'Extension allowlist' })).toHaveValue(/ms-toolsai\.jupyter/)
  await ask.getByRole('button', { name: 'Cancel' }).click()

  await dialog.getByRole('textbox', { name: 'Name' }).fill(name)
  await dialog.getByRole('button', { name: 'Create igloo' }).click()
  const making = page.getByRole('dialog', { name: `Making ${name}` })
  await expect(making.getByRole('listitem').filter({ hasText: 'Setting up' }).first()).toBeVisible()
  await expect(making.getByText('Load sample data', { exact: true })).toBeVisible({ timeout: 40_000 })
  await expect(making.getByText(`${name} is ready.`)).toBeVisible({ timeout: 40_000 })
  await checked(page, 'repo-setup-progress', project)
  await making.getByRole('button', { name: 'Close' }).last().click()

  // Its page keeps the steps and what they printed.
  await page.getByRole('link', { name, exact: true }).click()
  await page.getByText('All 2 steps are done.').click()
  await page.getByRole('button', { name: 'Output of Load sample data' }).click()
  await expect(page.getByRole('log', { name: 'Lines of the log' })).not.toBeEmpty()
  await expect(page.getByRole('list', { name: 'Events, newest first' })).toContainText('Setup step Install dependencies finished')
  await checked(page, 'repo-setup-page', project)

  // The site it suggests is hosted only when the owner says so, and private.
  const views = page.getByRole('navigation', { name: 'Views of this igloo' })
  await views.getByRole('link', { name: 'Hosting' }).click()
  await expect(page.getByRole('heading', { name: 'Suggested by firm/risk-dashboard' })).toBeVisible()
  await checked(page, 'repo-setup-hosting', project)
  await page.getByRole('button', { name: 'Host it… Dashboard' }).click()
  const host = page.getByRole('dialog', { name: 'Host a site' })
  await expect(host.getByRole('textbox', { name: 'Port', exact: true })).toHaveValue('8501')
  await host.getByRole('button', { name: 'Cancel' }).click()

  // So is the job: filled in, with no schedule.
  await views.getByRole('link', { name: 'Jobs' }).click()
  await checked(page, 'repo-setup-jobs', project)
  await page.getByRole('button', { name: 'Add suggested job Nightly refresh' }).click()
  const editor = page.getByRole('dialog', { name: 'New job' })
  await expect(editor.getByRole('textbox', { name: 'Program' })).toHaveValue('python')
  await expect(editor.getByRole('textbox', { name: 'Working folder (optional)' })).toHaveValue('risk-dashboard')
  await expect(editor.getByRole('checkbox', { name: 'Run it on a schedule' })).not.toBeChecked()
  await editor.getByRole('button', { name: 'Create job' }).click()
  await expect(page.getByRole('heading', { name: 'Nightly refresh' })).toBeVisible()
  await page.goto(page.url().replace(/&job=.*/, ''))
  await expect(page.getByRole('list', { name: 'This igloo’s jobs' })).toContainText('Nightly refresh')
  await expect(page.getByRole('button', { name: /^Add suggested job/ })).toHaveCount(0)
})

test('a setup step that fails leaves the igloo running, with its output and a retry', async ({ page }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const name = `models-${project}`
  await start(page, project)
  const dialog = await openFrom(page, 'Azure DevOps', 'firm/QuantResearch/risk-models')
  await expect(dialog.getByText('Runs 2 setup steps after the clone')).toBeVisible()
  await dialog.getByRole('textbox', { name: 'Name' }).fill(name)
  await dialog.getByRole('spinbutton', { name: 'Cores per igloo' }).fill('2') // of the 16 all the tests' igloos share
  await dialog.getByRole('button', { name: 'Create igloo' }).click()
  const making = page.getByRole('dialog', { name: `Making ${name}` })
  await expect(making.getByText('Step 2 of 2, Build the pricing library, failed.')).toBeVisible({ timeout: 60_000 })
  await expect(making.getByRole('log', { name: 'Lines of the log' })).toBeVisible()
  await checked(page, 'repo-setup-failed', project)
  await making.getByRole('button', { name: 'Close' }).last().click()
  await expect(page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) })).toContainText('Running (setup failed)')

  await page.getByRole('link', { name, exact: true }).click()
  await expect(page.getByText('Running (setup failed)')).toBeVisible()
  await page.getByRole('button', { name: 'Retry setup' }).click()
  await expect(page.getByText('Running (setup failed)')).toBeHidden()
  // The mock step fails each time; the one before it is not run again.
  await expect(page.getByText('Running (setup failed)')).toBeVisible({ timeout: 60_000 })
})

test('a file with mistakes, or from a repository nobody trusts, is said and left alone', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await start(page, project)
  const dialog = await openFrom(page, 'Azure DevOps', 'firm/QuantResearch/pricing')
  const wrong = dialog.getByRole('alert').filter({ hasText: '.iglu.yml has mistakes' })
  await expect(wrong).toContainText('Line 2, size.cores: it must be a whole number')
  await expect(dialog.getByRole('button', { name: 'Create igloo' })).toBeEnabled()
  await wrong.scrollIntoViewIfNeeded()
  await checked(page, 'repo-setup-mistakes', project)

  await dialog.getByRole('combobox', { name: 'Repository' }).selectOption({ label: 'firm-ds/notebooks' })
  await expect(dialog.getByText('found but not trusted')).toBeVisible()
  await expect(dialog.getByText(chip)).toHaveCount(0)

  // A devcontainer.json stands in where there is no .iglu.yml.
  await dialog.getByRole('combobox', { name: 'Repository' }).selectOption({ label: 'firm/iglu-demo' })
  const file = dialog.getByRole('region', { name: 'What .devcontainer/devcontainer.json asks for' })
  await file.getByText('Iglu ignores some of it').click()
  await expect(file).toContainText('Keys Iglu does not use: image.')
})
