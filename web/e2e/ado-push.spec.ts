import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Developers may push (Dev-Standard sets source.git_push). Each project uses
// its own person so the projects can run side by side.
const people: Record<string, string> = { desktop: 'Kim Khan', 'phone-360': 'Alice Adams' }

test('allow pushing to Azure DevOps from the profile, then stop it', async ({ page }, testInfo) => {
  const person = people[testInfo.project.name]
  const shot = async (name: string) => {
    if (process.env.IGLU_SCREENSHOTS === '1') {
      await page.screenshot({ path: `../docs/screenshots/${name}-${testInfo.project.name}.png` })
    }
  }
  await signInAs(page, 'Microsoft', person)
  await page.goto('/profile')
  const section = page.locator('[data-tour="profile-ado-push"]')
  const allow = section.getByRole('button', { name: 'Allow pushing' })
  const stop = section.getByRole('button', { name: 'Stop pushing' })
  const confirm = page.getByRole('dialog').getByRole('button', { name: 'Stop pushing' })
  await expect(section.getByRole('heading', { name: 'Pushing to Azure DevOps' })).toBeVisible()

  // An earlier run may have stopped with pushing still allowed.
  await expect(allow.or(stop)).toBeVisible()
  if (await stop.isVisible()) {
    await stop.click()
    await confirm.click()
    await expect(section.locator('p[role="status"]')).toContainText('can no longer push')
  }
  await expect(section).toContainText('Igloos can clone and fetch, but not push.')

  // Consenting with someone else's Microsoft account is refused.
  await allow.click()
  await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
  await page.getByRole('link', { name: person === 'Kim Khan' ? 'Alice Adams' : 'Kim Khan' }).click()
  await expect(section.getByRole('alert')).toContainText('different Microsoft account')
  await expect(page).toHaveURL(/\/profile$/)
  await expect(allow).toBeVisible()

  // Consenting with their own account allows pushing.
  await allow.click()
  await page.getByRole('link', { name: person }).click()
  await expect(section.locator('p[role="status"]')).toHaveText('Igloos can now push to Azure DevOps as you.')
  await expect(page).toHaveURL(/\/profile$/)
  await expect(section).toContainText('Pushing allowed since')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  await section.scrollIntoViewIfNeeded()
  await shot('profile-ado-push')

  // Stopping asks first, and Escape backs out.
  await stop.click()
  const dialog = page.getByRole('dialog', { name: 'Stop pushing to Azure DevOps?' })
  await expect(dialog).toContainText('They can still clone and fetch.')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(stop).toBeFocused()

  await stop.click()
  await confirm.click()
  await expect(section.locator('p[role="status"]')).toContainText('can no longer push')
  await expect(allow).toBeVisible()
})

test('people who may not push are not offered it', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', testInfo.project.name === 'desktop' ? 'Nina Nash' : 'Pete Park')
  await page.goto('/profile')
  await expect(page.getByRole('heading', { name: 'Linked accounts' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Pushing to Azure DevOps' })).toHaveCount(0)
  // A crafted address shows fixed words only.
  await page.goto('/profile?push_error=%3Cb%3Epwned%3C%2Fb%3E')
  await expect(page.getByRole('alert')).toHaveText('Allowing pushes didn’t complete. Try again.')
  await expect(page.getByText('pwned')).toHaveCount(0)
})
