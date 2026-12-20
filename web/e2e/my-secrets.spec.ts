import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Both are developers: Dev-Standard grants secrets.personal. Each project keeps its own list.
const people: Record<string, string> = { desktop: 'Alice Adams', 'phone-360': 'Kim Khan' }

const inDays = (n: number) => {
  const d = new Date()
  d.setDate(d.getDate() + n)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

test('My secrets adds, changes and deletes a personal secret without ever showing its value', async ({ page }, testInfo) => {
  const name = `E2E_${testInfo.project.name.replace(/\W/g, '_').toUpperCase()}`
  await signInAs(page, 'Microsoft', people[testInfo.project.name])
  await page.goto('/profile')
  // A secret left by an earlier, failed run would make the list unpredictable.
  await page.evaluate(async (n) => {
    const { secrets } = (await (await fetch('/api/me/secrets')).json()) as { secrets: { id: string; name: string }[] }
    for (const s of secrets.filter((s) => s.name === n)) await fetch(`/api/me/secrets/${s.id}`, { method: 'DELETE' })
  }, name)
  await page.reload()
  const section = page.locator('[data-tour="profile-my-secrets"]')
  await expect(section.getByRole('heading', { name: 'My secrets' })).toBeVisible()

  await section.getByRole('button', { name: 'New secret' }).click()
  const dialog = page.getByRole('dialog', { name: 'New secret' })
  await dialog.getByRole('button', { name: 'Add secret' }).click()
  await expect(dialog.getByLabel('Name')).toHaveAccessibleDescription(/2 to 64 characters/)
  await expect(dialog.getByLabel('Value', { exact: true })).toHaveAccessibleDescription('Enter the secret’s value.')

  await dialog.getByLabel('Name').fill(name.toLowerCase()) // sent in capitals
  await dialog.getByLabel('Value', { exact: true }).fill('sk-e2e-value')
  await expect(dialog.getByLabel('Value', { exact: true })).toHaveAttribute('type', 'password')
  await dialog.getByLabel('Description').fill('A key for the e2e test.')
  await dialog.getByRole('radio', { name: 'A file' }).check()
  await expect(dialog).toContainText(`/run/iglu/personal/${name}, readable only by you.`)
  await dialog.getByLabel('Expires on').fill(inDays(5))
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/my-secrets-new-${testInfo.project.name}.png` })
  await dialog.getByRole('button', { name: 'Add secret' }).click()

  await expect(dialog).toBeHidden()
  await expect(section.getByText(`${name} added.`)).toHaveRole('status')
  const row = section.getByRole('listitem').filter({ hasText: name })
  await expect(row).toContainText(`File at /run/iglu/personal/${name}`)
  await expect(row).toContainText('All your igloos')
  await expect(row).toContainText('Expires soon')
  await expect(section).not.toContainText('sk-e2e-value')
  await row.scrollIntoViewIfNeeded()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await section.screenshot({ path: `../docs/screenshots/my-secrets-${testInfo.project.name}.png` })

  // Changing keeps the name and the value unless a new one is typed.
  await row.getByRole('button', { name: `Change ${name}` }).click()
  const change = page.getByRole('dialog', { name: `Change ${name}` })
  await expect(change.getByLabel('Name')).toBeDisabled()
  await expect(change.getByLabel('New value')).toHaveValue('')
  await change.getByRole('radio', { name: 'An environment variable' }).check()
  await change.getByRole('button', { name: 'Save changes' }).click()
  await expect(change).toBeHidden()
  await expect(row).toContainText(`Environment variable $${name}`)

  await row.getByRole('button', { name: `Delete ${name}` }).click()
  const confirm = page.getByRole('dialog', { name: `Delete ${name}` })
  await confirm.getByRole('button', { name: 'Delete secret' }).click()
  await expect(section.getByText(`${name} deleted.`)).toHaveRole('status')
  await expect(row).toHaveCount(0)
})

test('My secrets says so when your access has no personal secrets', async ({ page }) => {
  // Maya is an analyst: Analyst-Notebook does not grant secrets.personal.
  await signInAs(page, 'Microsoft', 'Maya Moore')
  await page.goto('/profile')
  const section = page.locator('[data-tour="profile-my-secrets"]')
  await expect(section).toContainText('Your access doesn’t include personal secrets.')
  await expect(section.getByRole('button', { name: 'New secret' })).toHaveCount(0)
})
