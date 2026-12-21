import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Both are analysts: Analyst-Notebook lets them ask for Trades PROD with their own sign-in.
const people: Record<string, string> = { desktop: 'Maya Moore', 'phone-360': 'Kim Khan' }

test('Data credentials keeps your own sign-in for a source and never shows the password', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', people[testInfo.project.name])
  await page.goto('/profile')
  // A sign-in left by an earlier, failed run would change the first state.
  await page.evaluate(() => fetch('/api/me/data-credentials/trades-prod', { method: 'DELETE' }))
  await page.reload()
  const section = page.locator('[data-tour="profile-data-credentials"]')
  await expect(section.getByRole('heading', { name: 'Data credentials' })).toBeVisible()
  const row = section.getByRole('listitem').filter({ hasText: 'Trades PROD' })
  await expect(row).toContainText('PROD')
  await expect(row).toContainText('No sign-in stored')

  await row.getByRole('button', { name: 'Set your sign-in for Trades PROD' }).click()
  const dialog = page.getByRole('dialog', { name: 'Your sign-in for Trades PROD' })
  await dialog.getByRole('button', { name: 'Save sign-in' }).click()
  await expect(dialog.getByLabel('User name')).toHaveAccessibleDescription(/Enter your user name for this source/)
  await expect(dialog.getByLabel('Password')).toHaveAccessibleDescription(/Enter your password for this source/)
  await dialog.getByLabel('User name').fill('FIRM\\trader1')
  await dialog.getByLabel('Password').fill('e2e-pass-123')
  await expect(dialog.getByLabel('Password')).toHaveAttribute('type', 'password')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/data-credentials-set-${testInfo.project.name}.png` })
  await dialog.getByRole('button', { name: 'Save sign-in' }).click()

  await expect(dialog).toBeHidden()
  await expect(section.getByText('Sign-in for Trades PROD saved.')).toHaveRole('status')
  await expect(row).toContainText('Signed in as FIRM\\trader1, saved')
  await expect(section).not.toContainText('e2e-pass-123')
  await row.scrollIntoViewIfNeeded()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await section.screenshot({ path: `../docs/screenshots/data-credentials-${testInfo.project.name}.png` })

  // For this session only.
  await row.getByRole('button', { name: 'Change your sign-in for Trades PROD' }).click()
  await expect(dialog.getByLabel('User name')).toHaveValue('FIRM\\trader1')
  await expect(dialog.getByLabel('Password')).toHaveValue('')
  await dialog.getByLabel('Password').fill('today-only')
  await dialog.getByRole('checkbox', { name: 'Keep it for later sessions' }).uncheck()
  await dialog.getByRole('button', { name: 'Save sign-in' }).click()
  await expect(row).toContainText('until you sign out of Iglu')

  await row.getByRole('button', { name: 'Delete your sign-in for Trades PROD' }).click()
  const confirm = page.getByRole('dialog', { name: 'Delete your sign-in for Trades PROD' })
  await confirm.getByRole('button', { name: 'Delete sign-in' }).click()
  await expect(section.getByText('Sign-in for Trades PROD deleted.')).toHaveRole('status')
  await expect(row).toContainText('No sign-in stored')
})
