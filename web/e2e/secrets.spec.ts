import { expect, overflow, scan, settled, signInAs, test } from './helpers'

test('the new-igloo dialog offers the catalogue secrets the policy allows, by name', async ({ page }, testInfo) => {
  // Maya is an analyst: Analyst-Notebook grants market-*, which matches two of the three catalogue entries.
  await signInAs(page, 'Microsoft', 'Maya Moore')
  await page.getByRole('button', { name: 'New igloo' }).click()
  const dialog = page.getByRole('dialog', { name: 'New igloo' })
  // The subcategory and its one field are both named Secrets: the field is the inner group.
  const picker = dialog.getByRole('group', { name: 'Secrets' }).last()
  const data = picker.getByRole('checkbox', { name: 'Market data API key' })
  await expect(data).not.toBeChecked() // nothing is injected unless chosen
  await expect(picker.getByRole('checkbox', { name: 'Market news API key' })).toBeVisible()
  await expect(picker.getByRole('checkbox', { name: 'Trades UAT password' })).toHaveCount(0)
  await expect(picker).toContainText("The vendor feed's key for prices and reference data.")
  await data.check()
  await picker.scrollIntoViewIfNeeded()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await picker.screenshot({ path: `../docs/screenshots/new-igloo-secrets-${testInfo.project.name}.png` })
})
