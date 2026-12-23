import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage: true })
}

test('an admin sees what the next release changes, rolls out the agent and holds a feature back', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/cluster')
  await expect(page.getByRole('list', { name: 'Nodes' }).getByRole('listitem').filter({ hasText: 'pve-mock-2' })).toContainText('iglu-hostd: v1.')
  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Upgrades' }).click()
  await expect(page.getByRole('heading', { name: 'Upgrades', level: 1 })).toBeVisible()

  // The mock's iglu-admin checked v1.6.0, and its last upgrade went back once first.
  await expect(page.getByRole('region', { name: 'In use now' })).toContainText('v1.5.0')
  const next = page.getByRole('region', { name: 'Next release: v1.6.0' })
  await expect(next.getByRole('list', { name: 'To do by hand' })).toContainText('Mapping.Use')
  await expect(next.getByRole('list', { name: 'Release notes' })).toContainText('Hand an igloo to a colleague')
  await expect(next.getByRole('list', { name: 'Database migrations' })).toContainText('v1.4.0 is then the oldest release')
  await expect(next).toContainText('Too old')
  const past = page.getByRole('list', { name: 'Past upgrades' }).getByRole('listitem')
  await expect(past.first()).toContainText('iglu-1: v1.4.0 to v1.5.0')
  await expect(past.filter({ hasText: 'Went back' })).toContainText('was not ready')

  // One project changes things, so the two never race over the shared mock.
  if (project === 'desktop') {
    await page.getByRole('button', { name: 'Roll out v1.5.0' }).click()
    const rollout = page.getByRole('list', { name: 'Agent rollouts' }).getByRole('listitem').filter({ hasText: 'v1.5.0' })
    await expect(rollout).toContainText('5% of the running igloos')
    await rollout.getByRole('button', { name: 'Pause the rollout of v1.5.0' }).click()
    await expect(rollout).toContainText('Paused')
    await settled(page)
    expect((await scan(page)).violations).toEqual([])
    await rollout.getByRole('button', { name: 'Resume the rollout of v1.5.0' }).click()
    await expect(rollout.getByRole('button', { name: 'Pause the rollout of v1.5.0' })).toBeVisible()

    const flags = page.getByRole('region', { name: 'Features by release channel' })
    const jobs = flags.getByRole('checkbox', { name: 'Preview: Jobs' })
    await jobs.uncheck()
    await expect(flags.getByRole('status')).toHaveText('Jobs is off for the preview channel.')
    await jobs.check()
    await expect(flags.getByRole('status')).toHaveText('Jobs is on for the preview channel.')
    await page.reload()
    await expect(jobs).toBeChecked()
  }
  await expect(page.getByRole('list', { name: 'Features by release channel' })).toBeVisible()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
})

test('a rollout that igloos fail pauses, and says where and why', async ({ page }, testInfo) => {
  const at = '2026-12-22T09:00:00Z'
  await page.route('**/api/admin/agent-rollouts', (route) =>
    route.fulfill({
      json: {
        version: 'v1.5.0',
        hold: '',
        agents: [
          { version: 'v1.5.0', protocol: 1, supported: true, igloos: 9 },
          { version: 'v1.4.0', protocol: 1, supported: true, igloos: 31 },
          { version: 'v1.1.0', protocol: 0, supported: false, igloos: 1 },
        ],
        rollouts: [
          {
            version: 'v1.5.0',
            stage: 25,
            started_at: at,
            started_by: 'Carol Clark',
            stage_at: at,
            paused_reason: '1 of 10 igloos has no working new agent, more than 2%.',
            paused_by_iglu: true,
            updated: 9,
            failed: 1,
            waiting: 0,
          },
          { version: 'v1.4.0', stage: 100, started_at: at, started_by: 'Carol Clark', stage_at: at, paused_reason: '', paused_by_iglu: false, completed_at: at, updated: 40, failed: 0, waiting: 0 },
        ],
        failures: [{ igloo_id: '00000000-0000-4000-8000-000000000001', name: 'risk-model', owner: 'Alice Archer', at, error: 'The new agent did not answer within 5 minutes, so the old one runs again.' }],
      },
    }),
  )
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/upgrades')
  const rollouts = page.getByRole('list', { name: 'Agent rollouts' }).getByRole('listitem')
  await expect(rollouts.filter({ hasText: 'Paused' })).toContainText('more than 2%')
  await expect(rollouts.filter({ hasText: 'Replaced' })).toContainText('v1.4.0')
  await expect(page.getByRole('list', { name: 'Igloos without a working new agent' })).toContainText('risk-model')
  await expect(page.getByRole('list', { name: 'Agents in use' })).toContainText('Too old')
  await expect(page.getByRole('button', { name: /^Roll out/ })).toHaveCount(0)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await shot(page, 'upgrades', testInfo.project.name)
})

test('people are told of maintenance from 15 minutes before', async ({ page }, testInfo) => {
  await page.route('**/status.json', async (route) => {
    const real = await (await route.fetch()).json()
    const soon = (minutes: number) => new Date(Date.now() + minutes * 60_000).toISOString()
    real.incidents.upcoming = [
      { id: '1', kind: 'maintenance', title: 'Iglu is being upgraded', body: '', components: [], impact: 'maintenance', starts_at: soon(12), ends_at: soon(20), updates: [], version: 1, created_at: soon(0), updated_at: soon(0) },
    ]
    real.incidents.active = []
    await route.fulfill({ json: real })
  })
  await signInAs(page, 'Microsoft', 'Alice Archer')
  await expect(page.locator('[data-tour="status-incident-banner"]')).toContainText(/Maintenance at .*: Iglu is being upgraded/)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await shot(page, 'maintenance-banner', testInfo.project.name)
})
