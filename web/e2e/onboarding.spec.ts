import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test.use({ onboarding: true })

// Each project is its own newcomer, so the two never share a welcome.
const newcomer: Record<string, string> = { desktop: 'Harry Hill', 'phone-360': 'Lucy Lopez' }
const shoot = async (page: Page, name: string, project: string, fullPage = true) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage })
}
const checked = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

test('a newcomer is welcomed, finds help and gets started', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', newcomer[project])
  await expect(page.getByRole('heading', { name: 'Dashboard', level: 1 })).toBeVisible()
  // A rerun against the same database starts from a fresh welcome.
  await page.evaluate(() =>
    fetch('/api/me/onboarding', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ welcome: 'pending', checklist_dismissed: false }) }),
  )
  await page.reload()

  const welcome = page.getByRole('dialog', { name: 'Welcome to Iglu' })
  await expect(welcome).toBeVisible()
  await checked(page)
  await shoot(page, 'welcome', project, false)
  // The persona question shows until answered once (a rerun finds it answered).
  const persona = welcome.getByRole('group', { name: /What will you mostly do/ })
  if (await persona.isVisible()) await persona.getByLabel('Analyse data').check()
  await welcome.getByRole('button', { name: 'Skip for now' }).click()
  await expect(welcome).toBeHidden()
  await expect(persona).toHaveCount(0)

  // Tutorials are recommended from the first-day path, the tour first.
  const recommended = page.locator('[data-tour="recommended"]')
  await expect(recommended.getByText('Welcome tour')).toBeVisible()

  // The checklist stays on the Dashboard until done or hidden.
  const checklist = page.locator('[data-tour="getting-started"]')
  await expect(checklist.getByRole('heading', { name: 'Getting started' })).toBeVisible()
  await expect(checklist.getByText(/^0 of \d done$/)).toBeVisible()
  await expect(checklist.getByText('Create your first igloo')).toBeVisible()
  await checked(page)
  await shoot(page, 'getting-started', project)

  // Help opens at this page's section, from the ? button or the ? key, and brings the welcome back.
  const help = page.getByRole('dialog', { name: 'Help' })
  await page.keyboard.press('?')
  await expect(help).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(help).toBeHidden()
  await page.getByRole('button', { name: 'Help' }).click()
  await expect(help.getByRole('heading', { name: /Your dashboard/ })).toBeVisible()
  await expect(help.getByText('This page', { exact: true })).toBeVisible()
  await help.getByText('Keyboard shortcuts', { exact: true }).click()
  await checked(page)
  await shoot(page, 'help-panel', project, false)
  // An editor's Help link opens the panel and leaves the address clean (spec §12.20).
  await page.keyboard.press('Escape')
  await page.goto('/?help=1&source=editor')
  await expect(help).toBeVisible()
  await expect(page).toHaveURL(/\/$/)
  await help.getByRole('button', { name: 'Show the welcome again' }).click()
  await expect(help).toBeHidden()
  await expect(welcome).toBeVisible()
  await welcome.getByRole('button', { name: 'Take the tour' }).click()
  await expect(page.getByRole('complementary', { name: 'Tutorial' }).getByRole('heading', { name: 'Your dashboard' })).toBeVisible()

  // Taken once, the welcome does not come back on its own.
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Dashboard', level: 1 })).toBeVisible()
  await expect(welcome).toBeHidden()
  await checklist.getByRole('button', { name: 'Hide' }).click()
  await expect(checklist).toHaveCount(0)
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Dashboard', level: 1 })).toBeVisible()
  await expect(checklist).toHaveCount(0)
})

test('after an upgrade the Dashboard says what is new, and what training is due', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const required = [
    { id: 'get-help', title: 'Get help and report a problem', duration_min: 2, status: 'due', due_at: '2027-01-04T09:00:00Z' },
    { id: 'handling-firm-data', title: 'Handling firm data in Iglu', duration_min: 6, status: 'overdue', due_at: '2026-12-01T09:00:00Z' },
  ]
  // What an upgrade brings depends on the release; this shows a known one.
  await page.route('**/api/me/onboarding', (route) =>
    route.request().method() === 'GET'
      ? route.fulfill({
          json: {
            welcome: 'done',
            tour_mandatory: false,
            checklist_dismissed: false,
            steps: [
              { id: 'create', done: true, done_at: '2026-12-21T09:00:00Z' },
              { id: 'open', done: true, done_at: '2026-12-21T09:05:00Z' },
              { id: 'finish', done: false },
              { id: 'site', done: false },
            ],
            whats_new: [
              { version: '0.2.0', id: 'learn', title: 'Learn Iglu with hands-on tutorials', body: 'Open **Learn** in the top bar for short tutorials.' },
              { version: '0.2.0', id: 'hosting', title: 'Share what you build on the firm’s network', body: 'Host a dashboard from your igloo for exactly the people you pick.', tutorial: 'host-web-app' },
            ],
            persona: 'developer',
            group_welcomes: [],
            welcome_note: '',
            path: [],
            required,
            nudges: false,
            nudges_off: false,
            nudges_dismissed: [],
          },
        })
      : route.fulfill({ json: { welcome: 'done', tour_mandatory: false, checklist_dismissed: false, steps: [], whats_new: [], persona: 'developer', group_welcomes: [], welcome_note: '', path: [], required, nudges: false, nudges_off: false, nudges_dismissed: [] } }),
  )
  await signInAs(page, 'Microsoft', newcomer[project])
  const news = page.locator('[data-tour="whats-new"]')
  await expect(news.getByText('Learn Iglu with hands-on tutorials')).toBeVisible()
  await expect(page.locator('[data-tour="getting-started"]').getByText('2 of 4 done')).toBeVisible()
  await checked(page)
  await expect(news.locator('[data-tour="whats-new-show-hosting"]')).toHaveText('Show me')
  await expect(news.locator('[data-tour="whats-new-show-learn"]')).toHaveCount(0)
  await shoot(page, 'whats-new', project)
  await news.getByRole('button', { name: 'Got it' }).click()
  await expect(news).toHaveCount(0)

  // Required training: overdue first, with its date and a way to start (spec §29.3).
  const training = page.locator('[data-tour="required-training"]')
  await expect(training.getByRole('listitem').first()).toContainText('Overdue')
  await expect(training.getByText(/Was due (1 December|December 1,) 2026/)).toBeVisible()
  await expect(training.getByText('Handling firm data in Iglu')).toBeVisible()
  await checked(page)
  await shoot(page, 'required-training', project)
})

const admin: Record<string, string> = { desktop: 'Carol Clark', 'phone-360': 'Frank Foster' }

test('a feature offers its tutorial once, and Profile switches the offers off', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', admin[project])
  await page.evaluate(() => fetch('/api/me/onboarding', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ welcome: 'done' }) }))

  // Profile's switch is saved for the person (spec §29.3, learning.nudges).
  await page.goto('/profile')
  const nudges = page.locator('[data-tour="profile-learning"]').getByRole('checkbox', { name: /Suggest a short tutorial/ })
  await expect(nudges).toBeEnabled()
  if (!(await nudges.isChecked())) await nudges.check() // a rerun may find it off
  await nudges.uncheck()
  await expect(nudges).toBeEnabled()
  await page.reload()
  await expect(nudges).not.toBeChecked()
  await nudges.check()
  await expect(nudges).toBeEnabled()
  await expect(nudges).toBeChecked()

  // A rerun has dismissed it already, so the chip's own state is pinned here; the tutorial is the real one.
  let dismissed = ''
  await page.route('**/api/me/onboarding', async (route) => {
    if (route.request().method() === 'PUT') {
      dismissed = JSON.parse(route.request().postData() ?? '{}').dismiss_nudge ?? ''
      return route.fulfill({ json: {} })
    }
    const real = await (await route.fetch()).json()
    return route.fulfill({ json: { ...real, nudges: true, nudges_dismissed: [] } })
  })
  await page.goto('/admin/groups')
  const chip = page.getByRole('complementary', { name: 'Tutorial suggestion' })
  await expect(chip).toContainText(/New to this\? \d+-minute tutorial: /)
  await checked(page)
  await shoot(page, 'nudge', project)
  await chip.getByRole('button', { name: /Dismiss/ }).click()
  await expect(chip).toHaveCount(0)
  await expect.poll(() => dismissed).toBe('groups')
})

test('Admin → Learning shows tutorial completion by group', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', admin[project])
  await page.evaluate(async () => {
    const put = (path: string, body: object) => fetch(path, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    await put('/api/me/onboarding', { welcome: 'done' })
    await put('/api/tutorials/find-anything/progress', { step: 1 })
  })
  await page.goto('/admin/learning')
  await expect(page.getByRole('heading', { name: 'Tutorial completion', level: 1 })).toBeVisible()
  const everyone = page.getByRole('region', { name: /^Everyone/ })
  await expect(everyone.getByRole('list', { name: 'Tutorials in Everyone' }).getByText('Find anything with Ctrl+K')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Download CSV' })).toHaveAttribute('href', '/api/admin/learning/report?format=csv')
  await checked(page)
  await shoot(page, 'learning-report', project)
})

test('an admin duplicates a built-in tutorial, changes it and publishes it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', admin[project])
  await page.evaluate(() => fetch('/api/me/onboarding', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ welcome: 'done' }) }))
  const tutorialId = `find-anything-${project}`
  // A run that stopped half way left its copy behind.
  await page.evaluate((id) => fetch(`/api/admin/tutorials/${id}`, { method: 'DELETE' }), tutorialId)
  await page.goto('/admin/learning/tutorials')
  await expect(page.getByRole('heading', { name: 'Tutorials', level: 1 })).toBeVisible()
  await page.getByRole('link', { name: 'Duplicate Find anything with Ctrl+K' }).click()

  // The copy opens under a free id, with the built-in's steps (spec §29.3 authoring).
  await expect(page.getByRole('heading', { name: 'New tutorial', level: 1 })).toBeVisible()
  const id = page.getByLabel('ID', { exact: true })
  await expect(id).toHaveValue(/^find-anything-copy/)
  await id.fill(tutorialId)
  await page.getByRole('region', { name: 'About' }).getByLabel('Title').fill(`Find anything, the firm way (${project})`)

  // A new last step, pointing at an element picked from the page.
  await page.getByRole('button', { name: 'Add a step' }).click()
  const last = page.getByRole('group', { name: /^Step \d+$/ }).last()
  await last.getByLabel('Title').fill('Ask for help')
  await last.getByRole('button', { name: 'Pick on the page' }).click()
  // The real page opens in pick mode: a click records the element instead of using it.
  const bar = page.getByRole('region', { name: 'Picking an element' })
  await expect(bar.getByText(/Click the element step 3 points at/)).toBeVisible()
  await expect(bar.getByLabel('Or choose it').locator('option[value="help-button"]')).toHaveCount(1)
  await checked(page)
  await shoot(page, 'tutorial-picker', project, false)
  await page.getByRole('button', { name: 'Help' }).click()
  await expect(page.getByRole('dialog', { name: 'Help' })).toHaveCount(0)
  await expect(last.getByLabel('Points at')).toHaveValue('help-button')
  // Publishing needs the element named in words, so the spotlight is never the only cue.
  await page.getByRole('button', { name: 'Publish' }).click()
  await expect(last.getByText('Say where the element is in words')).toBeVisible()
  await last.getByLabel('Where it is, in words').fill('the ? button in the top bar')
  await last.getByRole('button', { name: 'Make it a quiz question' }).click()
  await last.getByLabel('Question').fill('Where is help?')
  await last.getByLabel('Answer 1', { exact: true }).fill('Behind the ? button')
  await last.getByLabel('Answer 2', { exact: true }).fill('Nowhere')
  // A picture, uploaded and described in words.
  const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64')
  await last.getByLabel('Image').setInputFiles({ name: 'help.png', mimeType: 'image/png', buffer: png })
  await last.getByLabel('What the image shows').fill('The ? button, circled')
  await expect(page.getByRole('complementary', { name: 'Preview' }).getByRole('img', { name: 'The ? button, circled' })).toBeVisible()
  await expect(page.getByRole('complementary', { name: 'Preview' }).getByRole('heading', { name: 'Ask for help' })).toBeVisible()
  await checked(page)
  await shoot(page, 'tutorial-editor', project)
  await page.getByRole('button', { name: 'Publish' }).click()

  // Published: it opens as itself, and the library lists it as the firm's own.
  await expect(page).toHaveURL(new RegExp(`/admin/learning/tutorials/${tutorialId}$`))
  await expect(page.getByRole('heading', { name: `Find anything, the firm way (${project})`, level: 1 })).toBeVisible()
  await page.goto('/admin/learning/tutorials')
  await expect(page.getByRole('region', { name: 'Your tutorials' }).getByRole('link', { name: `Find anything, the firm way (${project})` })).toBeVisible()
  await checked(page)
  await shoot(page, 'tutorial-library', project)

  // Deleted again, so a rerun starts from the same library.
  await page.getByRole('link', { name: `Find anything, the firm way (${project})` }).click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByRole('heading', { name: 'Tutorials', level: 1 })).toBeVisible()
})
