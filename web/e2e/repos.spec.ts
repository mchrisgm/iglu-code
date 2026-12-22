import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test('a developer finds a repository and opens it in a new igloo', async ({ page }, testInfo) => {
  await signInAs(page, 'Microsoft', testInfo.project.name === 'phone-360' ? 'Bob Brown' : 'Alice Adams')
  await page.getByRole('link', { name: 'Repos' }).click()
  await expect(page.getByRole('heading', { name: 'Repos', level: 1 })).toBeVisible()
  await page.getByRole('button', { name: 'Azure DevOps' }).click()
  await page.getByRole('searchbox', { name: 'Search' }).fill('pricing')
  await page.getByRole('button', { name: 'Branches of firm/QuantResearch/pricing' }).click()
  await expect(page.getByRole('list', { name: 'Branches of firm/QuantResearch/pricing' })).toContainText('(default)')
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/repos-${testInfo.project.name}.png`, fullPage: true })
  await page.getByRole('button', { name: 'Open firm/QuantResearch/pricing in a new igloo' }).click()
  const dialog = page.getByRole('dialog', { name: /New igloo/ })
  await expect(dialog.getByRole('combobox', { name: 'Repository' })).toHaveValue('azure_devops firm/QuantResearch/pricing')
})
