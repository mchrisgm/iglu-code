import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// A merge cannot be undone, so each project merges its own pair, and a
// second run against the same database finds the pair already merged.
const pairs: Record<string, { keep: string; away: string; login: string }> = {
  desktop: { keep: 'Olga Ortiz', away: 'O. Ortiz', login: 'olga-ortiz' },
  'phone-360': { keep: 'Tara Tate', away: 'T. Tate', login: 'tara-tate' },
}

test('an admin merges a person who signed up twice into one', async ({ page }, testInfo) => {
  const { keep, away, login } = pairs[testInfo.project.name]
  const surname = keep.split(' ')[1]
  for (const [provider, person] of [['GitHub', away], ['Microsoft', keep]] as const) {
    await signInAs(page, provider, person) // so Iglu knows them
    await page.getByRole('button', { name: 'Sign out' }).click()
  }
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/users')
  const users = page.getByRole('list', { name: 'Users' })
  await page.getByRole('searchbox', { name: 'Search' }).fill(surname)
  // Each row starts with the person's name, and "Merged into …" names the other one too.
  const row = (name: string) => users.getByRole('listitem').filter({ hasText: new RegExp(`^${name.replace('.', '\\.')}`) })
  const awayRow = row(away)
  const keepRow = row(keep)
  await expect(awayRow).toBeVisible()

  if (await awayRow.getByRole('button', { name: `Merge ${away} into someone else` }).isVisible()) {
    await awayRow.getByRole('button', { name: `Merge ${away} into someone else` }).click()
    const dialog = page.getByRole('dialog', { name: `Merge ${away} into someone else` })
    await expect(dialog).toContainText('This cannot be undone')
    await expect(dialog.getByRole('button', { name: 'Merge', exact: true })).toBeDisabled()
    await dialog.getByRole('searchbox', { name: 'Find the person to keep' }).fill(keep)
    await dialog.getByRole('radio', { name: keep }).check()
    await settled(page)
    expect((await scan(page)).violations).toEqual([])
    if (process.env.IGLU_SCREENSHOTS === '1') {
      await page.screenshot({ path: `../docs/screenshots/users-merge-${testInfo.project.name}.png` })
    }
    await dialog.getByRole('button', { name: `Merge into ${keep}` }).click()
    await expect(page.getByRole('status').filter({ hasText: `${away} is merged into ${keep}.` })).toBeVisible()
  }

  await expect(awayRow).toContainText(`Merged into ${keep}`)
  await expect(awayRow.getByRole('button')).toHaveCount(0)
  await expect(keepRow).toContainText(login) // the GitHub account moved
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') {
    await page.screenshot({ path: `../docs/screenshots/users-merged-${testInfo.project.name}.png`, fullPage: true })
  }
})
