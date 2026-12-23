import type { Page } from '@playwright/test'
import { clientAddress, expect, freshIgloo, overflow, scan, settled, signInAs, skipFirstRun, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

const checked = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
}

// Yara is in no other test; each screen size shares an igloo of its own, with a visitor of its own.
const visitors: Record<string, string> = { desktop: 'Uma Usher', 'phone-360': 'Vic Vance' }

test('an owner shares an igloo, its visitor reads it, and support looks in with a reason', async ({ page, browser }, testInfo) => {
  test.slow() // three people, and an igloo to build
  const project = testInfo.project.name
  const name = `shared-${project === 'desktop' ? 'desk' : 'phone'}`
  const visitor = visitors[project] ?? ''
  const [first] = visitor.split(' ')
  const { viewport } = testInfo.project.use
  const guest = await (await browser.newContext({ viewport, baseURL: testInfo.project.use.baseURL, extraHTTPHeaders: { 'X-Forwarded-For': clientAddress(`${testInfo.testId} guest`) } })).newPage()
  await skipFirstRun(guest)
  await signInAs(guest, 'Microsoft', visitor) // so Iglu knows them

  await signInAs(page, 'Microsoft', 'Yara Young')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const igloo = await freshIgloo(page, name, { 'igloos.cores': 1, 'igloos.memory_mb': 2048, 'igloos.disk_gb': 10 })
  await page.goto(`/igloos/${igloo}`)

  // The owner shares it, within what the policies allow.
  await expect(page.getByText('Only you can see this igloo’s files.')).toBeVisible()
  await page.getByRole('button', { name: 'Share', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: `Share ${name}` })
  await dialog.getByLabel('Days').fill('31')
  await dialog.getByRole('button', { name: 'Share', exact: true }).click()
  await expect(dialog.getByText('Choose a person.')).toBeVisible()
  await expect(dialog.getByText('Enter a number of days from 1 to 30.')).toBeVisible()
  await dialog.getByLabel('Days').fill('5')
  await dialog.getByLabel('Find a person').fill(first ?? '')
  await dialog.getByLabel('Person', { exact: true }).selectOption({ label: visitor })
  await dialog.getByLabel('Message (optional)').fill('Does the summary match your notebook?')
  await checked(page)
  await shot(page, 'sharing-dialog', project)
  await dialog.getByRole('button', { name: 'Share', exact: true }).click()
  await expect(page.getByText(`Shared with ${visitor}, who has been told.`)).toBeVisible()
  const shares = page.getByRole('list', { name: 'People this igloo is shared with' })
  await expect(shares.getByRole('listitem')).toContainText('Has not opened a file yet')

  // The visitor finds it, reads a file and its commits, and never sees what is kept back.
  await guest.goto('/shared')
  const igloos = guest.getByRole('list', { name: 'Igloos' })
  await expect(igloos.getByRole('listitem').filter({ hasText: name })).toContainText('Does the summary match your notebook?')
  await checked(guest)
  await shot(guest, 'shared-with-me', project)
  await igloos.getByRole('link', { name }).click()
  await expect(guest.getByRole('heading', { name, level: 1 })).toBeVisible()
  const tree = guest.getByRole('navigation', { name: 'Files' })
  await tree.getByRole('button', { name: 'config' }).click()
  await expect(tree.getByText('Empty')).toBeVisible() // the .env file in it is never shared
  await tree.getByRole('button', { name: 'config' }).click()
  await tree.getByRole('button', { name: 'results' }).click()
  await tree.getByRole('button', { name: 'curve.py' }).click()
  const code = guest.getByLabel('Content of results/curve.py')
  await expect(code).toContainText('print(os.environ.get("DESK"))')
  await expect(code.locator('.code--keyword').first()).toHaveText('import')
  await expect(guest).toHaveURL(/file=results%2Fcurve\.py/)
  await checked(guest)
  await shot(guest, 'shared-viewer', project)
  if (project === 'phone-360') {
    await expect(tree).toBeHidden()
    await expect(guest.getByRole('button', { name: 'Back to the files' })).toBeFocused()
    await guest.getByRole('button', { name: 'Back to the files' }).click()
  }
  await expect(tree).toBeVisible()
  await guest.getByRole('button', { name: 'Commits' }).click()
  await guest.getByLabel('Folder').selectOption('results')
  await expect(guest.getByRole('list', { name: 'Last commits in results, newest first' }).getByRole('listitem')).toHaveCount(3)
  await checked(guest)
  await shot(guest, 'shared-commits', project)
  await guest.getByLabel('Folder').selectOption('config')
  await expect(guest.getByText('config is not a git repository. Choose another folder.')).toBeVisible()

  // Support looks in with a reason, and the owner hears of it.
  const help = await (await browser.newContext({ viewport, baseURL: testInfo.project.use.baseURL, extraHTTPHeaders: { 'X-Forwarded-For': clientAddress(`${testInfo.testId} help`) } })).newPage()
  await skipFirstRun(help)
  await signInAs(help, 'Microsoft', 'Jane Jones')
  await help.goto('/admin/live')
  await help.getByRole('table', { name: 'Igloos' }).getByRole('row').filter({ hasText: name }).getByRole('button').first().click()
  const drawer = help.getByRole('dialog', { name })
  await drawer.getByRole('button', { name: 'Support access' }).click()
  const form = drawer.getByRole('form', { name: `Support access to ${name}` })
  // Helpdesk may only look at files, and never without telling the owner.
  await expect(form.getByLabel('Access')).toHaveCount(0)
  await expect(form.getByRole('checkbox')).toHaveCount(0)
  await form.getByLabel('Reason').fill('ticket')
  await form.getByRole('button', { name: 'Look at the files' }).click()
  await expect(form.getByText('Give a reason of at least 10 characters.')).toBeVisible()
  await form.getByLabel('Reason').fill('Ticket 4121: the summary has no rows')
  await settled(help)
  expect((await scan(help)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await form.scrollIntoViewIfNeeded()
    await help.screenshot({ path: `../docs/screenshots/support-access-form-${project}.png` })
  }
  await form.getByRole('button', { name: 'Look at the files' }).click()
  await expect(help.getByText('Support access: files')).toBeVisible()
  await expect(help.getByText('Ticket 4121: the summary has no rows')).toBeVisible()
  await help.getByRole('navigation', { name: 'Files' }).getByRole('button', { name: 'notes.md' }).click()
  await expect(help.getByLabel('Content of notes.md')).toContainText('Rates curve rebuild.')
  await checked(help)
  await shot(help, 'support-access', project)
  await help.getByRole('button', { name: 'End support access' }).click()
  await expect(help.getByRole('heading', { name: 'Shared with me' })).toBeVisible()
  await expect(help.getByRole('link', { name })).toHaveCount(0)

  await page.goto('/notifications')
  await expect(page.getByText(`Jane Jones can look at the files of ${name} for 30 minutes`).first()).toBeVisible()

  // The owner stops sharing, and the visitor's page says so.
  await page.goBack()
  await expect(shares.getByRole('listitem')).toContainText('Last opened a file')
  await checked(page)
  await shot(page, 'igloo-sharing', project)
  await shares.getByRole('button', { name: `Stop sharing with ${visitor}` }).click()
  await expect(page.getByText(`${visitor} can no longer look at ${name}.`)).toBeVisible()
  await guest.reload()
  await expect(guest.getByRole('heading', { name: 'Not shared with you' })).toBeVisible()
})

const id = '5b0c1a52-0000-4000-8000-0000000000cc'
const view = {
  id,
  kind: 'share',
  level: 'view',
  igloo_name: 'pricing-model',
  owner_name: 'Maya Moore',
  note: '',
  state: 'saved',
  starts: false,
  created_at: '2026-12-20T09:00:00Z',
  expires_at: '2027-01-20T09:00:00Z',
}

// Played back: a saved igloo, one that starts, and a workspace need people and igloos other tests are busy with. The server's tests cover the endpoints.
test('a saved igloo says who must start it, or starts once and shows its files', async ({ page }) => {
  let now: Record<string, unknown> = view
  let opened = 0
  await page.route(`**/api/shared-with-me/${id}`, (route) => route.fulfill({ json: now }))
  await page.route(`**/api/shared-with-me/${id}/files?*`, (route) => route.fulfill({ json: { path: '', truncated: false, entries: [] } }))
  await page.route(`**/api/shared-with-me/${id}/open`, (route) => {
    opened++
    if (opened === 1) return route.fulfill({ status: 409, json: { error: 'not_started', message: 'The igloo cannot start just now. Ask Maya Moore to start it.' } })
    now = { ...view, starts: true, state: 'starting' }
    return route.fulfill({ json: now })
  })
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.goto(`/shared/${id}`)
  await expect(page.getByText('The owner must start the igloo to share files.')).toBeVisible()
  expect(opened).toBe(0)

  now = { ...view, starts: true }
  await page.reload()
  await expect(page.getByText('The igloo cannot start just now. Ask Maya Moore to start it.')).toBeVisible()
  await checked(page)
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByText('The igloo is starting. Its files show here when it is ready.')).toBeVisible()
  now = { ...view, state: 'ready' }
  await expect(page.getByText('Nothing to show')).toBeVisible({ timeout: 10_000 })
  expect(opened).toBe(2)
})

test('an admin asks a second admin for the workspace, and opens it from the viewer', async ({ page }, testInfo) => {
  await page.route(`**/api/shared-with-me/${id}`, (route) => route.fulfill({ json: { ...view, kind: 'support', level: 'workspace', state: 'ready', note: 'Ticket 4122: the kernel dies', igloo_id: id } }))
  await page.route(`**/api/shared-with-me/${id}/files?*`, (route) => route.fulfill({ json: { path: '', truncated: false, entries: [{ name: 'model.ipynb', kind: 'file', size: 900, modified: '2026-12-20T09:00:00Z' }] } }))
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto(`/shared/${id}`)
  await expect(page.getByText('Support access: workspace')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Open the workspace' })).toHaveAttribute('href', `/api/igloos/${id}/open`)
  await checked(page)
  await shot(page, 'support-workspace', testInfo.project.name)
})
