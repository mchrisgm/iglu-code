import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shoot = async (page: Page, name: string, project: string, fullPage = true) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage })
}
const checked = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

test('the palette finds help, people and actions, and the search page pins them', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await expect(page.getByRole('heading', { name: 'Dashboard', level: 1 })).toBeVisible()

  await page.keyboard.press('Control+k')
  const palette = page.getByRole('dialog', { name: 'Search Iglu' })
  const box = palette.getByRole('combobox', { name: /Search igloos/ })
  await expect(box).toBeFocused()
  await box.fill('dashboard')
  await expect(palette.getByRole('group', { name: 'Help' }).getByRole('option').first()).toBeVisible()
  await checked(page)
  await shoot(page, 'palette', project, false)

  // Actions match what is typed, and Enter runs the highlighted one.
  await box.fill('new igloo')
  const action = palette.getByRole('group', { name: 'Actions' }).getByRole('option', { name: /New igloo/ })
  await expect(action).toBeVisible()
  await expect(action).toHaveAttribute('aria-selected', 'true')
  await page.keyboard.press('Escape')
  await expect(palette).toBeHidden()

  // People are found by name, and Show all opens the search page.
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await box.fill('Pete')
  await expect(palette.getByRole('group', { name: 'People' }).getByRole('option', { name: /Pete Park/ })).toBeVisible()
  await palette.getByRole('link', { name: 'Show all results' }).click()
  await expect(page).toHaveURL(/\/search\?q=Pete/)
  await expect(page.getByRole('heading', { name: 'Search', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'People' }).getByText('Pete Park')).toBeVisible()

  // A pin shows first in the palette before anything is typed.
  await page.getByRole('searchbox', { name: 'Search for' }).fill('dashboard')
  await page.keyboard.press('Enter')
  const first = page.getByRole('list', { name: 'Help' }).getByRole('button', { name: /^(Pin|Unpin) / }).first()
  if ((await first.getAttribute('aria-pressed')) === 'true') await first.click()
  await expect(first).toHaveAttribute('aria-pressed', 'false')
  await first.click()
  await expect(first).toHaveAttribute('aria-pressed', 'true')
  await checked(page)
  await shoot(page, 'search-page', project)
  await page.keyboard.press('Control+k')
  await expect(palette.getByRole('group', { name: 'Pinned' }).getByRole('option').first()).toBeVisible()
  await page.keyboard.press('Escape')
  await first.click()
  await expect(first).toHaveAttribute('aria-pressed', 'false')
})

test('nothing found says what to try', async ({ page }) => {
  await signInAs(page, 'Microsoft', 'Dave Diaz')
  await page.goto('/search?q=zzqqxxvv')
  await expect(page.getByText(/Nothing found/)).toBeVisible()
  await checked(page)
})
