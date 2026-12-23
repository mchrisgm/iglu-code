import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const checked = async (page: Page, name: string, project: string) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

const repo = 'firm/risk-dashboard'
/** Each screen size has its own pull request: the two run at once against one simulated GitHub. */
const pullOf = (project: string) => (project === 'desktop' ? { number: 12 } : { number: 14 })

/** Changes a pull request at the simulated GitHub, which tells Iglu at once, as a webhook would. */
const change = async (page: Page, number: number, what: 'push' | 'close' | 'merge' | 'reopen') =>
  expect(
    await page.evaluate(
      async (body) => (await fetch('/api/mock/pull-request', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })).status,
      { provider: 'github', repo: 'firm/risk-dashboard', number, do: what },
    ),
  ).toBe(204)

/** Signs Ravi in, who is in no other test, with his pull request open and without the igloos of this screen size. */
async function start(page: Page, size: string) {
  // The other screen size may be signing him in, or linking his GitHub account, at this very moment.
  await expect(async () => {
    await signInAs(page, 'Microsoft', 'Ravi Rao')
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
    await page.goto('/profile')
    const link = page.getByRole('button', { name: 'Link GitHub', exact: true })
    await expect(link.or(page.getByRole('button', { name: 'Unlink GitHub' }))).toBeVisible()
    if (await link.isVisible()) {
      await link.click()
      await page.getByRole('link', { name: 'Ravi Rao' }).click()
      await expect(page.getByRole('button', { name: 'Unlink GitHub' })).toBeVisible()
    }
  }).toPass({ timeout: 40_000 })
  await page.evaluate(async (size) => {
    const mine = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos.filter((i) => i.name.endsWith(size))
    for (const i of await mine()) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await mine()).length > 0 && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
  }, size)
}

test('a pull request opens in an igloo, is brought up to date, and its igloo is kept once it closed', async ({ page }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const { number } = pullOf(project)
  const name = `review-${project}`
  await start(page, project)
  await change(page, number, 'reopen')

  // The Repos page lists what is open, with its branches and checks.
  await page.goto('/repos')
  await page.getByRole('button', { name: `Pull requests of ${repo}` }).click()
  const pulls = page.getByRole('list', { name: `Pull requests of ${repo}` })
  await expect(pulls.getByRole('listitem').filter({ hasText: `#${number} by` })).toContainText('into main')
  const fork = pulls.getByRole('listitem').filter({ hasText: '#9 by' })
  await expect(fork).toContainText('From contractor/risk-dashboard. Pull requests from other repositories can’t be opened in igloos here.')
  await expect(fork.getByRole('button')).toHaveCount(0)
  await checked(page, 'pr-repos', project)

  // The dialog has the pull request fixed, and starts smaller than usual.
  await pulls.getByRole('button', { name: `Open PR in igloo: #${number} of ${repo}` }).click()
  const dialog = page.getByRole('dialog', { name: `Open PR #${number} in an igloo` })
  await expect(dialog.getByRole('radio', { name: 'Blank workspace' })).toHaveCount(0)
  await expect(dialog).toContainText('Pull request igloos: ')
  await dialog.getByRole('checkbox', { name: 'Use this repository’s .iglu.yml' }).uncheck()
  await expect(dialog.getByRole('spinbutton', { name: 'Memory per igloo (MB)' })).toHaveValue('4096')
  await expect(dialog.getByRole('spinbutton', { name: 'Cores per igloo' })).toHaveValue('2')
  await expect(dialog.getByRole('textbox', { name: 'Name' })).toHaveValue(new RegExp(`^pr-${number}-risk-dashboard`))
  await dialog.getByRole('heading', { name: 'Start from' }).scrollIntoViewIfNeeded()
  await checked(page, 'pr-dialog', project)
  await dialog.getByRole('textbox', { name: 'Name' }).fill(name)
  await dialog.getByRole('button', { name: 'Create igloo' }).click()
  const making = page.getByRole('dialog', { name: `Making ${name}` })
  await expect(making.getByText(`${name} is ready.`)).toBeVisible({ timeout: 40_000 })
  await making.getByRole('button', { name: 'Close' }).last().click()

  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) })
  await expect(card.getByRole('link', { name: `PR #${number}` })).toHaveAttribute('href', new RegExp(`/${repo}/pull/${number}$`))
  await expect(card.getByRole('button', { name: 'Update to latest' })).toHaveCount(0)

  // Someone pushes to it.
  await change(page, number, 'push')
  await page.reload()
  await expect(card).toContainText(`Pull request #${number} has newer commits.`)
  await checked(page, 'pr-newer', project)
  await card.getByRole('button', { name: 'Update to latest' }).click()
  await expect(card.getByRole('button', { name: 'Update to latest' })).toHaveCount(0)
  await expect(card).toContainText('Running', { timeout: 40_000 })
  await expect(card.getByRole('button', { name: 'Update to latest' })).toHaveCount(0)

  // The igloo's own page brings the next commits in, and sees that it is done.
  await change(page, number, 'push')
  await card.getByRole('link', { name, exact: true }).click()
  await page.getByRole('button', { name: 'Update to latest' }).click()
  await expect(page.getByRole('button', { name: 'Update to latest' })).toHaveCount(0, { timeout: 40_000 })
  await page.goto('/')

  // It closes: the igloo is saved and stopped, and says what becomes of it.
  await change(page, number, 'close')
  await page.reload()
  await expect(card).toContainText('Saved', { timeout: 40_000 })
  // The simulated agent always has notes that are not pushed, so this one is never deleted by itself.
  await expect(card).toContainText(`Pull request #${number} was closed. This igloo holds work that is not pushed, so Iglu won’t delete it.`)
  await checked(page, 'pr-closed', project)

  // Its page says the same, and keeps it: then it is a normal igloo.
  await card.getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText(`Pull request #${number} was closed.`)).toBeVisible()
  await expect(page.getByText('Saved', { exact: true })).toBeVisible({ timeout: 15_000 })
  await checked(page, 'pr-page', project)
  await page.getByRole('button', { name: `Keep ${name}` }).click()
  await expect(page.getByText(`${name} is a normal igloo now.`)).toBeFocused()
  await expect(page.getByText(`Pull request #${number} was closed.`)).toBeHidden()
  await expect(page.getByRole('link', { name: `PR #${number}` })).toBeHidden()
})

test('an update that would lose work asks first', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const project = testInfo.project.name
  // The simulated agent has no work to lose, so the server's answers are written here.
  const igloo = {
    id: '00000000-0000-4000-8000-000000000012', name: 'pr-12-app', status: 'running', owner_id: 'x', template_id: 'base', template_version: '1.0.0', settings: {}, repos: [{ provider: 'github', repo: 'firm/app', branch: 'fix-rate' }],
    created_at: new Date().toISOString(), policy_versions: [], apps: [{ app: 'vscode', state: 'up' }],
    pr: { provider: 'github', repo: 'firm/app', number: 12, title: 'Fix the rate', url: 'https://github.com/firm/app/pull/12', source_branch: 'fix-rate', target_branch: 'main', state: 'open', head_sha: 'c1', latest_sha: 'c2', unpushed: 'unknown' },
  }
  const asked: unknown[] = []
  await page.route('**/api/igloos', (route) => route.fulfill({ json: { igloos: [igloo] } }))
  await page.route('**/api/igloos/*/pr/update', async (route) => {
    const body = route.request().postDataJSON() as { anyway: boolean }
    asked.push(body)
    if (body.anyway) return route.fulfill({ status: 202, json: { ...igloo, status: 'cloning' } })
    return route.fulfill({
      status: 409,
      json: { error: 'unsaved_work', message: 'Some work is not pushed.', details: { repos: [{ dir: 'app', branch: 'pr-12', changed: 2, unpushed: 1, elsewhere: 1, files: ['rate.py', 'notes.md'] }] } },
    })
  })
  await page.reload()
  await page.getByRole('button', { name: 'Update to latest' }).click()
  const ask = page.getByRole('dialog', { name: 'Update pr-12-app and lose work?' })
  await expect(ask).toContainText('app on pr-12: 2 changed files, 1 commit not pushed, 1 commit not pushed on other branches or stashed')
  await checked(page, 'pr-lose-work', project)
  await ask.getByRole('button', { name: 'Discard and update' }).click()
  await expect(ask).toBeHidden()
  expect(asked).toEqual([{ anyway: false }, { anyway: true }])
})
