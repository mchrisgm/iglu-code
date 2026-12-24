import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import AxeBuilder from '@axe-core/playwright'
import { expect, test as base, type Page } from '@playwright/test'

/**
 * A stable made-up client address for a name, all in one network: a person
 * who signs in from another one raises a "Login anomalies" alert (spec §17),
 * which stands in the way of erasing them.
 */
export function clientAddress(name: string): string {
  const [a, b] = createHash('sha256').update(name).digest()
  return `10.90.${a}.${b}`
}

/** Runs iglu-admin on the test's database, with the fixed key iglu-server has in mock mode, and answers what it printed. */
export function igluAdmin(args: string[], input = ''): string {
  const run = spawnSync('../bin/iglu-admin', args, {
    env: {
      ...process.env,
      IGLU_DATABASE_URL: process.env.IGLU_TEST_DATABASE_URL ?? 'postgres://iglu:iglu@127.0.0.1:5432/iglu?sslmode=disable',
      IGLU_ENC_KEYS: 'mock:' + createHash('sha256').update('iglu mock mode: not a secret').digest('base64'),
      IGLU_BASE_URL: 'http://localhost:8787',
    },
    input,
    encoding: 'utf8',
  })
  return run.stdout + run.stderr
}

const skipOnboarding = (page: Page) =>
  page.route('**/api/me/onboarding', (route) =>
    route.request().method() === 'GET'
      ? route.fulfill({ json: { welcome: 'done', tour_mandatory: false, checklist_dismissed: true, steps: [], whats_new: [], persona: 'developer', group_welcomes: [], welcome_note: '', path: [], required: [], nudges: false, nudges_off: false, nudges_dismissed: [], pull_requests: true } })
      : route.continue(),
  )

const skipSetup = (page: Page) =>
  page.route('**/api/admin/setup', (route) =>
    route.request().method() === 'GET' ? route.fulfill({ json: { steps: [], done: 8, total: 8, finished: true, started: true } }) : route.continue(),
  )

/** Keeps the welcome and the first-run setup away, for a page a test opens itself. */
export const skipFirstRun = (page: Page) => Promise.all([skipOnboarding(page), skipSetup(page)])

/**
 * `test` with every browser arriving from its own client address, the way
 * separate people would through the firm's reverse proxy. The server limits
 * requests and sign-ins per client; without this the whole suite would share
 * one allowance.
 */
export const test = base.extend<{ onboarding: boolean; setup: boolean }>({
  extraHTTPHeaders: async ({}, use, testInfo) => {
    await use({ 'X-Forwarded-For': clientAddress(testInfo.testId) })
  },
  // Everyone signs in for the first time in these tests, and the welcome and
  // checklist (spec §29.1) would stand over every page, and the first-run
  // setup wizard (§29.3) over the admin pages. Only specs about them see
  // them: test.use({ onboarding: true }) or test.use({ setup: true }).
  onboarding: [false, { option: true }],
  setup: [false, { option: true }],
  page: async ({ page, onboarding, setup }, use) => {
    if (!onboarding) await skipOnboarding(page)
    if (!setup) await skipSetup(page)
    await use(page)
  },
})

export { expect }

/** Checks the page against WCAG 2.2 AA, or only the parts named: a page of thousands of elements takes axe many seconds. */
export const scan = (page: Page, ...parts: string[]) =>
  parts.reduce((axe, part) => axe.include(part), new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'])).analyze()
export const overflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

// Loads the fonts and moves the entrance animation to its end, so scans and
// screenshots see the settled page. Waiting for the fonts and for `finished`
// without a limit hung about once in 300 runs, for a reason never pinned down.
export async function settled(page: Page) {
  await page.evaluate(() => Promise.race([document.fonts.ready.then(() => undefined), new Promise((done) => setTimeout(done, 10_000))]))
  await page.evaluate(() => {
    // Endless animations (spinners, skeletons) have no end to move to.
    for (const a of document.getAnimations()) if (a.effect?.getComputedTiming().endTime !== Infinity) a.finish()
  })
}

export async function signInAs(page: Page, provider: 'Microsoft' | 'GitHub' | 'Firm ID', person: string) {
  await page.goto('/sign-in')
  await page.getByRole('link', { name: `Sign in with ${provider}` }).click()
  await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
  await page.getByRole('link', { name: person }).click()
}

/** Signs the person in once so Iglu knows them, then signs Carol (admin) in and opens Assignments without anything an earlier run left. */
export async function openAssignments(page: Page, person: string) {
  await signInAs(page, 'Microsoft', person)
  await page.getByRole('button', { name: 'Sign out' }).click()
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.getByRole('link', { name: 'Admin', exact: true }).click()
  await page.getByRole('link', { name: 'Assignments' }).click()
  await expect(page.getByRole('list', { name: 'Assignments' })).toBeVisible()
  const left = page.getByRole('button', { name: new RegExp(`^Remove \\w+ from ${person}$`) })
  // Each removal is waited for by the row going: the notice of an earlier one would still be showing.
  for (let n = await left.count(); n > 0; n--) {
    await left.first().click()
    await page.getByRole('dialog').getByRole('button', { name: 'Remove role' }).click()
    await expect(left).toHaveCount(n - 1)
  }
}

export async function choose(page: Page, role: string, person: string) {
  await page.getByRole('link', { name: 'Give a role' }).click()
  await expect(page.getByRole('heading', { name: 'Give a role', level: 1 })).toBeVisible()
  await page.getByRole('combobox', { name: 'Role' }).selectOption({ label: role })
  await page.getByRole('searchbox', { name: 'Person' }).fill(person.split(' ')[0].toLowerCase())
  await page.getByRole('button', { name: `Choose ${person}` }).click()
  await expect(page.locator('[data-tour="assignment-person"]')).toContainText(person)
}

/** The id of the group with this name, made by whoever is signed in (as its owner) if it does not exist yet. */
export async function ensureGroup(page: Page, name: string, parent?: string): Promise<string> {
  return page.evaluate(
    async ({ name, parent }) => {
      const { groups } = (await (await fetch('/api/admin/groups')).json()) as { groups: { id: string; name: string }[] }
      const found = groups.find((g) => g.name === name)
      if (found) return found.id
      const me = (await (await fetch('/api/me')).json()) as { id: string }
      const res = await fetch('/api/admin/groups', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name, owners: [me.id], parents: parent ? [parent] : [] }),
      })
      return ((await res.json()) as { id: string }).id
    },
    { name, parent },
  )
}

export const removeIgloo = (page: Page, name: string) =>
  page.evaluate(async (name) => {
    const mine = async () => ((await (await fetch('/api/igloos')).json()) as { igloos: { id: string; name: string }[] }).igloos.filter((i) => i.name === name)
    for (const i of await mine()) await fetch(`/api/igloos/${i.id}?confirm=${name}`, { method: 'DELETE' })
    // Five looks a second is all the API's rate limit lets one address have, page loads included.
    for (let tries = 0; tries < 60 && (await mine()).length > 0; tries++) await new Promise((r) => setTimeout(r, 500))
  }, name)

/** Makes a running igloo with this name, in place of one that an earlier run left. */
export const freshIgloo = async (page: Page, name: string, settings: Record<string, unknown> = {}) => {
  await removeIgloo(page, name)
  const made = await page.evaluate(
    async ([name, settings]) => {
      const res = await fetch('/api/igloos', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name, description: 'Connections', template_id: 'base', settings: { 'igloos.cores': 2, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 20, ...settings } }),
      })
      if (res.status !== 202) return { problem: `${res.status} ${await res.text()}` }
      const { id } = (await res.json()) as { id: string }
      let last
      for (let tries = 0; tries < 60; tries++) {
        const { igloos } = (await (await fetch('/api/igloos')).json()) as { igloos: { id: string; status: string; error?: string; waiting?: { reason: string } }[] }
        last = igloos.find((i) => i.id === id)
        if (last?.status === 'running') return { id }
        await new Promise((r) => setTimeout(r, 500))
      }
      return { problem: `the igloo did not start in 30 seconds: ${last?.status} ${last?.waiting?.reason ?? last?.error ?? ''}` }
    },
    [name, settings] as const,
  )
  expect(made.problem).toBeUndefined()
  return made.id ?? ''
}
