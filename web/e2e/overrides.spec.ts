import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Each project gives its own person an override, so the two runs never meet.
const person: Record<string, string> = { desktop: 'Pete Park', 'phone-360': 'Ivan Iyer' }

test('a policy admin gives one person an override, then removes it', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = person[project]
  // Iglu lists only people who have signed in.
  await signInAs(page, 'Microsoft', name)
  await page.getByRole('button', { name: 'Sign out' }).click()
  await signInAs(page, 'Microsoft', 'Frank Foster')
  // An override left by an earlier run that stopped half way is removed first.
  await page.evaluate(async (name) => {
    const { users } = (await (await fetch(`/api/admin/users?q=${encodeURIComponent(name)}`)).json()) as { users: { id: string; name: string }[] }
    const id = users.find((u) => u.name === name)?.id
    if (id) await fetch(`/api/admin/overrides/${id}`, { method: 'DELETE' })
  }, name)

  await page.goto('/admin/overrides')
  await expect(page.getByRole('heading', { name: 'Overrides', level: 1 })).toBeVisible()
  await page.getByRole('link', { name: 'Give an override' }).click()
  await page.getByRole('searchbox', { name: 'Find a person' }).fill(name)
  await expect(page.getByRole('combobox', { name: 'Person' }).getByRole('option', { name })).toHaveCount(1)
  await page.getByRole('combobox', { name: 'Person' }).selectOption({ label: name })
  await page.getByRole('combobox', { name: 'Add a field' }).selectOption({ label: 'Cores per igloo' })
  await page.getByRole('button', { name: 'Add', exact: true }).click()
  const edit = page.getByRole('dialog', { name: 'Cores per igloo' })
  await edit.getByRole('textbox', { name: 'Cores per igloo' }).fill('16')
  await edit.getByRole('button', { name: 'Add to changes' }).click()
  await expect(page.getByRole('list', { name: 'Fields' })).toContainText('16')

  // The reason is required; the server says so beside it.
  await page.getByRole('button', { name: 'Give override' }).click()
  await expect(page.getByRole('textbox', { name: 'Reason' })).toHaveAccessibleDescription(/Give a reason of 1 to 500 characters/)
  await page.getByRole('textbox', { name: 'Reason' }).fill('Training a large model this month')
  const end = new Date(Date.now() + 30 * 86_400_000)
  const day = `${end.getFullYear()}-${String(end.getMonth() + 1).padStart(2, '0')}-${String(end.getDate()).padStart(2, '0')}`
  await page.getByLabel('Ends on').fill(day)
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.getByRole('button', { name: 'Give override' }).click()

  await expect(page.getByRole('heading', { name: `Override for ${name}` })).toBeVisible()
  await expect(page.getByText('Training a large model this month')).toBeVisible()
  await expect(page.getByText(/^Ends /)).toBeVisible()
  await expect(page.getByText('Changed by Frank Foster')).toBeVisible()
  await expect(page.getByRole('list', { name: 'Fields' })).toContainText('Cores per igloo')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/override-${project}.png` })

  await page.getByRole('link', { name: 'All overrides' }).click()
  const row = page.getByRole('list', { name: 'Overrides' }).getByRole('listitem').filter({ hasText: name })
  await expect(row).toContainText('1 field')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/overrides-${project}.png` })

  await row.getByRole('link', { name }).click()
  await page.getByRole('button', { name: 'Remove' }).click()
  const confirm = page.getByRole('dialog', { name: `Remove the override for ${name}` })
  await expect(confirm).toContainText('goes back to what their groups’ policies give')
  await confirm.getByRole('button', { name: 'Remove override' }).click()
  await expect(page.getByRole('heading', { name: 'Overrides', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Overrides' }).getByRole('listitem').filter({ hasText: name })).toHaveCount(0)
})

test('an auditor reads overrides but changes nothing', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Erin Evans')
  await page.goto('/admin/overrides')
  await expect(page.getByRole('heading', { name: 'Overrides', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Overrides' }).or(page.getByText('No overrides', { exact: true }))).toBeVisible()
  await expect(page.getByRole('link', { name: 'Give an override' })).toHaveCount(0)
})
