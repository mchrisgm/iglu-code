import { expect, signInAs, test } from './helpers'

// Mock mode gives the Developers 16 cores together (spec §30), and whoever asks
// first gets them first: one igloo that is left running, or one that is slow to
// stop, then keeps every later test's waiting. The tests are not about that, so
// their teams get ten times as much. internal/quotas tests the pools
// themselves, and quotas.spec.ts their pages.
test('the teams have room for every test', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  const answers = await page.evaluate(async () => {
    const { quotas } = (await (await fetch('/api/admin/quotas')).json()) as { quotas: { group: { id: string; name: string }; version: number }[] }
    const room: Record<string, number> = { Technology: 400, Developers: 160 }
    return Promise.all(
      quotas.filter((q) => q.group.name in room).map(async ({ group, version }) => {
        const res = await fetch(`/api/admin/groups/${group.id}/quotas`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ version, running_cores: room[group.name] }),
        })
        return `${group.name} ${res.status}`
      }),
    )
  })
  expect(answers.sort()).toEqual(['Developers 200', 'Technology 200'])
})
