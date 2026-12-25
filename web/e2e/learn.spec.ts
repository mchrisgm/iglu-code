import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Tutorial progress is the only state these touch, and each project learns as its own person.
const learner: Record<string, string> = { desktop: 'Ivan Iyer', 'phone-360': 'Gina Gray' }
const shoot = (name: string) => process.env.IGLU_SCREENSHOTS === '1' && `../docs/screenshots/${name}.png`

test('a person takes the welcome tour from the learning centre', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', learner[project])
  await page.getByRole('link', { name: 'Learn' }).click()
  await expect(page.getByRole('heading', { name: 'Learn', level: 1 })).toBeVisible()
  const list = page.getByRole('list', { name: 'Tutorials' })
  const welcome = list.getByRole('listitem').filter({ hasText: 'Welcome tour' })
  await expect(welcome).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  const learnShot = shoot(`learn-${project}`)
  if (learnShot) await page.screenshot({ path: learnShot, fullPage: true })

  await welcome.getByRole('button').click()
  const panel = page.getByRole('complementary', { name: 'Tutorial' })
  await expect(panel.getByRole('heading', { name: 'Your dashboard' })).toBeVisible()
  // The step's target is on the dashboard, not here: the panel offers the way back.
  await panel.getByRole('button', { name: 'Take me back to this step' }).click()
  await expect(page).toHaveURL(/\/$/)
  await expect(panel.getByRole('button', { name: 'Take me back to this step' })).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  const playerShot = shoot(`tutorial-player-${project}`)
  if (playerShot) await page.screenshot({ path: playerShot })

  await panel.getByRole('button', { name: 'Next' }).click()
  await expect(panel.getByRole('heading', { name: 'Make a new igloo' })).toBeVisible()
  // Saves wait for one another, so once this one is there, the next is the last.
  const back = page.waitForResponse((r) => r.url().includes('/progress') && r.request().method() === 'PUT' && r.request().postDataJSON()?.step === 0)
  await panel.getByRole('button', { name: 'Back' }).click()
  await expect(panel.getByRole('heading', { name: 'Your dashboard' })).toBeVisible()
  await back

  // Pause folds the panel to a chip that keeps the place.
  await panel.getByRole('button', { name: 'Pause' }).click()
  await page.getByRole('button', { name: /Resume “Welcome tour”/ }).click()
  await expect(panel.getByRole('heading', { name: 'Your dashboard' })).toBeVisible()

  // The place survives a reload, once the server has it.
  const saved = page.waitForResponse((r) => r.url().includes('/progress') && r.request().method() === 'PUT' && r.request().postDataJSON()?.step > 0)
  await panel.getByRole('button', { name: 'Next' }).click()
  await expect(panel.getByRole('heading', { name: 'Make a new igloo' })).toBeVisible()
  expect((await saved).ok()).toBe(true)
  await page.reload()
  await expect(panel.getByRole('heading', { name: 'Make a new igloo' })).toBeVisible()

  // How many steps remain depends on the person's entitlements (two steps need igloos).
  for (let last = false; !last; ) {
    const step = panel.getByRole('button', { name: /^(Next|Finish)$/ })
    await expect(step).toBeEnabled()
    last = (await step.textContent())?.trim() === 'Finish'
    await step.click()
  }
  await expect(panel.getByRole('status')).toHaveText('Done. Well done!')
  await panel.getByRole('button', { name: 'Close' }).click()
  await expect(panel).toHaveCount(0)

  await page.getByRole('link', { name: 'Learn' }).click()
  await expect(welcome).toContainText('Done')
  await expect(welcome.getByRole('button', { name: 'Take again' })).toBeVisible()
})

test('Learn shows the editors’ own tutorials for the apps a person has', async ({ page }, testInfo) => {
  // Kim is in Developers and Analysts: VS Code, JupyterLab and RStudio (spec §29.3).
  await signInAs(page, 'Microsoft', 'Kim Khan')
  await page.goto('/learn')
  const inIgloo = page.getByRole('list', { name: 'In your igloo', exact: true })
  const vscode = inIgloo.getByRole('listitem').filter({ hasText: 'Get started in your igloo (VS Code)' }).first()
  await expect(vscode).toContainText('Help → Welcome')
  await expect(vscode.getByRole('list', { name: /Steps of/ }).getByRole('listitem')).toHaveCount(5)
  await expect(inIgloo.getByRole('listitem').filter({ hasText: 'Notebooks in your igloo (JupyterLab)' }).first()).toContainText('the tutorials folder')
  await expect(inIgloo.getByRole('listitem').filter({ hasText: 'R in your igloo (RStudio)' }).first()).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  const shot = shoot(`learn-in-your-igloo-${testInfo.project.name}`)
  if (shot) await inIgloo.screenshot({ path: shot })
})

test('a quiz needs the pass mark, and a retry starts again', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', learner[project])
  await page.goto('/learn')
  const item = page.getByRole('list', { name: 'Tutorials' }).getByRole('listitem').filter({ hasText: 'Handling firm data in Iglu' })
  await item.getByRole('button').click()
  const panel = page.getByRole('complementary', { name: 'Tutorial' })

  const toQuiz = async () => {
    for (let i = 0; i < 3; i++) await panel.getByRole('button', { name: 'Next' }).click()
    await expect(panel.getByRole('group', { name: 'How should you share a dashboard built on firm data?' })).toBeVisible()
  }
  await toQuiz()
  await expect(panel.getByRole('button', { name: 'Answer' })).toBeDisabled()
  // A pass stays a pass. A learner who passed in an earlier run against this
  // database cannot fail again, so that run checks the pass alone (#373).
  if ((await item.getByText('Passed').count()) === 0) {
    await panel.getByRole('radio', { name: 'E-mail a CSV extract' }).check()
    await panel.getByRole('button', { name: 'Answer' }).click()
    await panel.getByRole('radio', { name: 'Nowhere: Iglu connects for you' }).check()
    if (project === 'desktop') {
      await settled(page)
      expect((await scan(page)).violations).toEqual([])
      const quizShot = shoot('tutorial-quiz-desktop')
      if (quizShot) await page.screenshot({ path: quizShot })
    }
    await panel.getByRole('button', { name: 'Answer' }).click()
    await expect(panel.getByRole('status')).toHaveText('50%: you need 80% to pass. You can try again.')

    await panel.getByRole('button', { name: 'Try again' }).click()
    await expect(panel.getByRole('heading', { name: 'Data stays in your igloo' })).toBeVisible()
    await toQuiz()
  }
  // The first answer takes long to save: the score counts it all the same.
  await page.route('**/api/tutorials/*/progress', async (route) => {
    await new Promise((r) => setTimeout(r, 1000))
    await route.continue()
  }, { times: 1 })
  await panel.getByRole('radio', { name: 'Host it in Iglu for the right audience' }).check()
  await panel.getByRole('button', { name: 'Answer' }).click()
  await panel.getByRole('radio', { name: 'Nowhere: Iglu connects for you' }).check()
  await panel.getByRole('button', { name: 'Answer' }).click()
  await expect(panel.getByRole('status')).toHaveText('Passed with 100%.')
  await panel.getByRole('button', { name: 'Close' }).click()
  await page.reload()
  await expect(item).toContainText('Passed')
})

test('a tutorial offers a practice igloo, labelled Practice and gone in a day', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'one practice igloo a person: the desktop run takes both sizes')
  await signInAs(page, 'Microsoft', 'Wes Wong')
  await page.goto('/learn')
  const item = page.getByRole('list', { name: 'Tutorials' }).getByRole('listitem').filter({ hasText: 'Create your first igloo' })
  await expect(item).toContainText('Can use a practice igloo')
  await item.getByRole('button').click()
  const panel = page.getByRole('complementary', { name: 'Tutorial' })
  await panel.getByRole('button', { name: 'Use a practice igloo' }).click()
  await expect(panel.getByRole('status').filter({ hasText: 'practice igloo' })).toContainText('is on your Dashboard')

  await page.goto('/')
  const card = page.getByRole('listitem').filter({ hasText: 'Practice igloo for' })
  await expect(card).toContainText('Practice')
  await expect(card).toContainText(/Deleted in 2[34] hours/)
  await panel.getByRole('button', { name: 'Pause' }).click()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  const name = (await card.getByRole('heading').textContent())!.trim()
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await card.screenshot({ path: '../docs/screenshots/practice-igloo-desktop.png' })
    await page.setViewportSize({ width: 360, height: 800 })
    await expect.poll(() => overflow(page)).toBe(0)
    await card.screenshot({ path: '../docs/screenshots/practice-igloo-phone-360.png' })
  }

  // Leave nothing behind for other runs, once it is made (a busy igloo is not deleted).
  await page.setViewportSize({ width: 1280, height: 800 })
  await expect(card).toContainText('Running', { timeout: 20_000 })
  const status = await page.evaluate(async (name) => {
    const { igloos } = (await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }
    const id = igloos.find((i) => i.name === name)!.id
    return (await fetch(`/api/igloos/${id}?confirm=${name}`, { method: 'DELETE', headers: { 'Idempotency-Key': crypto.randomUUID() } })).status
  }, name)
  expect(status).toBe(202)
})
