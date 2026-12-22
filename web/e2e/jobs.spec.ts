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

// Theo (Developers, so Jobs-Scheduled) is in no other test; each screen size has its own igloo.
const iglooOf = (project: string) => (project === 'desktop' ? 'job-desk' : 'job-phone')

/** Signs Theo in on the dashboard with a running igloo of that name, made afresh, and returns its id. */
async function freshIgloo(page: Page, name: string): Promise<string> {
  await signInAs(page, 'Microsoft', 'Theo Tran')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const id = await page.evaluate(async (name) => {
    const list = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos
    for (const i of (await list()).filter((i) => i.name === name)) await fetch(`/api/igloos/${i.id}?confirm=${i.name}`, { method: 'DELETE' })
    for (let tries = 0; (await list()).some((i) => i.name === name) && tries < 100; tries++) await new Promise((r) => setTimeout(r, 200))
    const res = await fetch('/api/igloos', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, description: 'Jobs', template_id: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20 } }),
    })
    return res.ok ? ((await res.json()) as { id: string }).id : `${res.status} ${await res.text()}`
  }, name)
  expect(id).toMatch(/^[0-9a-f-]{36}$/)
  await page.reload()
  await expect(card(page, name)).toContainText('Running', { timeout: 20_000 })
  return id
}

const card = (page: Page, name: string) => page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) })

/** Makes a job over the API, for tests that are not about the editor. */
const makeJob = (page: Page, igloo: string, job: object) =>
  page.evaluate(
    async ({ igloo, job }) => {
      const body = { type: 'run_now', argv: ['python', 'load.py'], timeout_minutes: 30, tz: 'UTC', ...job }
      const res = await fetch(`/api/igloos/${igloo}/jobs`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
      return `${res.status} ${await res.text()}`
    },
    { igloo, job },
  )

test('an owner builds a scheduled job, runs it, and reads its log and files', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const id = await freshIgloo(page, iglooOf(project))
  await page.goto(`/igloos/${id}`)
  await page.getByRole('navigation', { name: 'Views of this igloo' }).getByRole('link', { name: 'Jobs' }).click()
  await expect(page.getByRole('heading', { name: 'No jobs yet' })).toBeVisible()
  await checked(page, 'jobs-empty', project)

  // The editor: a whole command typed as the program is split, never run as a shell line.
  await page.getByRole('button', { name: 'New job' }).click()
  const editor = page.getByRole('dialog', { name: 'New job' })
  await editor.getByRole('textbox', { name: 'Name', exact: true }).fill('Morning risk report')
  await editor.getByRole('textbox', { name: 'Program' }).fill('python report.py --desk "fx rates"')
  await editor.getByRole('button', { name: 'Split it into arguments' }).click()
  await expect(editor.getByRole('textbox', { name: 'Program' })).toHaveValue('python')
  await expect(editor.getByRole('textbox', { name: 'Argument 3' })).toHaveValue('fx rates')
  await editor.getByRole('textbox', { name: 'Argument 3' }).press('Enter')
  await expect(editor.getByRole('textbox', { name: 'Argument 4' })).toBeFocused()
  await editor.getByRole('textbox', { name: 'Argument 4' }).fill('--all')
  await editor.getByRole('textbox', { name: 'Files to list after a run' }).fill('results/*.csv')

  // The schedule: presets in words, and its next five runs in the chosen time zone.
  await editor.getByRole('checkbox', { name: 'Run it on a schedule' }).check()
  await editor.getByRole('combobox', { name: 'Repeats' }).selectOption({ label: 'Every weekday' })
  await editor.getByLabel('At', { exact: true }).fill('07:15')
  await editor.getByRole('combobox', { name: 'Time zone' }).fill('Mars/Olympus')
  await expect(editor.locator('[data-tour="job-next-runs"]')).toContainText('time zone')
  await editor.getByRole('combobox', { name: 'Time zone' }).fill('Europe/London')
  const next = editor.locator('[data-tour="job-next-runs"]').getByRole('listitem')
  await expect(next).toHaveCount(5)
  await expect(next.first()).toContainText(/7:15/)
  await checked(page, 'job-editor', project)

  // What the server refuses is said by the field, which gets the focus.
  await editor.getByRole('spinbutton', { name: 'Stop it after (minutes)' }).fill('5000')
  await editor.getByRole('button', { name: 'Create job' }).click()
  await expect(editor.getByRole('spinbutton', { name: 'Stop it after (minutes)' })).toBeFocused()
  await expect(editor.getByRole('spinbutton', { name: 'Stop it after (minutes)' })).toHaveAttribute('aria-invalid', 'true')
  await editor.getByRole('spinbutton', { name: 'Stop it after (minutes)' }).fill('60')
  await editor.getByRole('button', { name: 'Create job' }).click()
  await expect(editor).toBeHidden()

  // Its page: what it runs, then a run followed to its end.
  await expect(page.getByRole('heading', { name: 'Morning risk report' })).toBeVisible()
  await expect(page.getByText('python report.py --desk "fx rates" --all')).toBeVisible()
  await expect(page.getByText('It has not run yet.')).toBeVisible()
  await page.getByRole('button', { name: 'Run now (Morning risk report)' }).click()
  const log = page.getByRole('log', { name: 'Lines of the log' })
  const runs = page.getByRole('list', { name: 'Runs of Morning risk report, newest first' }).getByRole('listitem')
  await expect(runs.first()).toContainText('Succeeded', { timeout: 20_000 })
  await expect(log).toContainText('Done')
  await expect(page.getByRole('region', { name: 'Files' })).toContainText('results/summary.csv')
  await page.getByRole('searchbox', { name: 'Search the log' }).fill('STEP')
  await expect(log.locator('mark').first()).toHaveText('step')
  await expect(log).not.toContainText('Done')
  await page.getByRole('searchbox', { name: 'Search the log' }).fill('')
  await expect(page.getByRole('link', { name: 'Download log' })).toHaveAttribute('href', /\/log\?download=true$/)
  await checked(page, 'job-page', project)

  // Off and on again, without touching the rest.
  await page.getByRole('button', { name: 'Switch schedule off' }).click()
  await expect(page.getByRole('button', { name: 'Switch schedule on' })).toBeVisible()
  await page.getByRole('button', { name: 'Switch schedule on' }).click()
  await expect(page.getByText(/^Every weekday at 7:15/)).toBeVisible()

  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('dialog', { name: 'Delete Morning risk report?' }).getByRole('button', { name: 'Delete job' }).click()
  await expect(page.getByRole('heading', { name: 'No jobs yet' })).toBeVisible()
})

test('a notebook is picked and given parameters, and My jobs, the palette and an editor lead to it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const id = await freshIgloo(page, iglooOf(project))
  const notebook = `Desk notebook ${project}`
  await page.goto(`/igloos/${id}?tab=jobs`)
  await page.getByRole('button', { name: 'New job' }).click()
  const editor = page.getByRole('dialog', { name: 'New job' })
  await editor.getByRole('textbox', { name: 'Name', exact: true }).fill(notebook)
  await editor.getByRole('button', { name: 'A notebook' }).click()
  await editor.getByRole('button', { name: 'Pick a notebook' }).click()
  await editor.getByRole('button', { name: 'notebooks (folder)' }).click()
  await editor.getByRole('button', { name: 'analysis.ipynb' }).click()
  await expect(editor.getByRole('textbox', { name: 'Notebook' })).toHaveValue('/home/dev/work/notebooks/analysis.ipynb')
  await editor.getByRole('button', { name: 'Add parameter' }).click()
  const params = editor.getByRole('group', { name: 'Parameters' })
  await params.getByRole('textbox', { name: 'Name' }).fill('days')
  await params.getByRole('combobox', { name: 'Kind' }).selectOption({ label: 'Number' })
  await params.getByRole('textbox', { name: 'Value' }).fill('30')
  await checked(page, 'job-notebook', project)
  await editor.getByRole('button', { name: 'Create job' }).click()
  await expect(page.getByText('days = 30')).toBeVisible()

  // A job that fails says so in every list. This one, unlike a schedule, only runs when asked.
  expect(await makeJob(page, id, { name: `Load trades ${project}`, env: { IGLU_MOCK_EXIT: '2', IGLU_MOCK_SECONDS: '1' } })).toMatch(/^201/)
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Jobs' }).click()
  await expect(page.getByRole('heading', { name: 'My jobs' })).toBeVisible()
  const rows = page.getByRole('list', { name: 'Your jobs, soonest first' }).getByRole('listitem').filter({ hasText: project })
  await expect(rows).toHaveCount(2)
  const load = rows.filter({ hasText: 'Load trades' })
  await load.getByRole('button', { name: `Run now (Load trades ${project})` }).click()
  await expect(load).toContainText('Failed', { timeout: 20_000 })
  await expect(load.getByRole('button', { name: `Run now (Load trades ${project})` })).toBeVisible()
  await checked(page, 'my-jobs', project)

  // The palette finds it by name and opens it on its igloo's page.
  await page.keyboard.press('ControlOrMeta+k')
  await page.getByRole('combobox', { name: /search/i }).fill(notebook)
  await page.getByRole('option', { name: new RegExp(notebook) }).click()
  await expect(page).toHaveURL(new RegExp(`/igloos/${id}\\?tab=jobs&job=`))
  const job = new URL(page.url()).searchParams.get('job')!

  // An editor's Run now link asks first, then leaves the address clean (spec §12.20).
  await page.goto(`/igloos/${id}?action=run-job&job=${job}&source=editor`)
  const ask = page.getByRole('dialog', { name: `Run ${notebook} now?` })
  await expect(ask).toContainText('notebooks/analysis.ipynb')
  await ask.getByRole('button', { name: 'Run now' }).click()
  await expect(page.getByRole('list', { name: `Runs of ${notebook}, newest first` }).getByRole('listitem').first()).toContainText('Succeeded', { timeout: 20_000 })
  await expect(page.getByRole('region', { name: 'Files' })).toContainText('.ipynb')
})

test('finishing with a job running waits for it or cancels it, and a saved igloo wakes for a job', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const igloo = iglooOf(project)
  const id = await freshIgloo(page, igloo)
  expect(await makeJob(page, id, { name: 'Long backtest', argv: ['python', 'backtest.py'], env: { IGLU_MOCK_SECONDS: '600' } })).toMatch(/^201/)
  await page.goto(`/igloos/${id}?tab=jobs`)
  await page.getByRole('button', { name: 'Run now (Long backtest)' }).click()
  const runs = page.getByRole('list', { name: 'Runs of Long backtest, newest first' }).getByRole('listitem')
  await expect(runs.first()).toContainText('Running', { timeout: 20_000 })
  await expect(page.getByRole('log', { name: 'Lines of the log' })).toContainText('step 2 done') // followed while it runs

  await page.goto('/')
  await expect(card(page, igloo).getByRole('link', { name: '1 running or waiting' })).toBeVisible()
  await card(page, igloo).getByRole('button', { name: 'Finish work' }).click()
  const finish = page.getByRole('dialog', { name: `Finish work on ${igloo}?` })
  await expect(finish.getByRole('group', { name: 'A job is running or waiting: Long backtest' })).toBeVisible()
  await expect(finish.getByRole('radio', { name: 'Keep running until the jobs finish' })).toBeChecked()
  await checked(page, 'finish-with-jobs', project)
  await finish.getByRole('button', { name: 'Finish when they end' }).click()
  await expect(finish).toBeHidden()
  await expect(card(page, igloo)).toContainText('Finishes work once its jobs have ended.')
  await card(page, igloo).getByRole('button', { name: 'Keep it running' }).click()
  await expect(card(page, igloo)).not.toContainText('Finishes work once its jobs have ended.')

  await card(page, igloo).getByRole('button', { name: 'Finish work' }).click()
  await finish.getByRole('radio', { name: 'Cancel the jobs and finish now' }).check()
  await finish.getByRole('button', { name: /^(Save anyway|Cancel jobs and finish)$/ }).click()
  await expect(card(page, igloo)).toContainText('Saved', { timeout: 20_000 })

  // A run in a saved igloo starts it, and saves it again afterwards.
  await page.goto(`/igloos/${id}?tab=jobs`)
  await expect(page.getByRole('link', { name: 'Long backtest' })).toBeVisible()
  await expect(page.getByRole('list', { name: 'This igloo’s jobs' })).toContainText('Cancelled')
  expect(await makeJob(page, id, { name: 'Quick check', env: { IGLU_MOCK_SECONDS: '1' }, after_run: 'return_to_previous' })).toMatch(/^201/)
  await page.reload()
  await page.getByRole('button', { name: 'Run now (Quick check)' }).click()
  await expect(page.getByRole('list', { name: 'Runs of Quick check, newest first' }).getByRole('listitem').first()).toContainText('Succeeded', { timeout: 40_000 })
  await page.goto('/')
  await expect(card(page, igloo)).toContainText('Saved', { timeout: 20_000 })
})
