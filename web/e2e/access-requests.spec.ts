import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Each project asks as its own person, so the two runs never meet.
const person: Record<string, string> = { desktop: 'Fiona Fox', 'phone-360': 'Harry Hill' }

test('a person requests access to a locked feature, then withdraws it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', person[project])
  // A request left open by an earlier run that stopped half way is withdrawn first.
  await page.evaluate(async () => {
    const { requests } = (await (await fetch('/api/me/access-requests')).json()) as { requests: { id: string; status: string }[] }
    for (const r of requests.filter((r) => r.status === 'pending')) {
      await fetch(`/api/me/access-requests/${r.id}/withdraw`, { method: 'POST' })
    }
  })
  await page.goto('/profile')
  await expect(page.getByRole('heading', { name: 'What you can use' })).toBeVisible()
  await page.getByText('Igloos & resources', { exact: true }).click()
  const docker = page.getByRole('list', { name: 'Igloos & resources' }).getByRole('listitem').filter({ hasText: /^Docker/ })
  await expect(docker).toContainText('Locked')
  await expect(docker).toContainText('The default')
  await docker.getByRole('button', { name: 'Request access to Docker' }).click()

  const dialog = page.getByRole('dialog', { name: 'Request access to Docker' })
  await dialog.getByRole('checkbox', { name: 'Docker' }).check()
  await dialog.getByRole('button', { name: 'Send request' }).click()
  await expect(dialog.getByRole('textbox', { name: 'Why you need it' })).toHaveAccessibleDescription(/Say why you need it/)
  await dialog.getByRole('textbox', { name: 'Why you need it' }).fill('Building container images for the pricing service')
  await dialog.getByRole('textbox', { name: 'For how many days' }).fill('3')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/request-access-${project}.png` })
  await dialog.getByRole('button', { name: 'Send request' }).click()

  await expect(page.getByRole('status').filter({ hasText: 'Request sent' })).toBeVisible()
  const mine = page.getByRole('list', { name: 'Your access requests' }).getByRole('listitem').first()
  await expect(mine).toContainText('Docker')
  await expect(mine).toContainText('Waiting for a decision')
  await expect(mine).toContainText('On, for 3 days')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/access-requests-${project}.png`, fullPage: true })

  await mine.getByRole('button', { name: 'Withdraw the request for Docker' }).click()
  await expect(mine).toContainText('Withdrawn')
  await expect(mine.getByRole('button', { name: /Withdraw/ })).toHaveCount(0)
})
