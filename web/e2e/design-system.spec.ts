import AxeBuilder from '@axe-core/playwright'
import { expect, test } from './helpers'

test.beforeEach(async ({ page }) => {
  await page.goto('/design-system')
  // The page's script loads after the shell; a scan before that would check an empty page.
  await expect(page.getByRole('heading', { name: 'Design system', level: 1 })).toBeVisible()
  await page.evaluate(() => document.fonts.ready)
})

test('has no WCAG 2.2 AA violations', async ({ page }) => {
  const scan = () => new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze()
  expect((await scan()).violations).toEqual([])

  await page.getByRole('button', { name: 'New igloo' }).click()
  await expect(page.getByRole('dialog')).toBeVisible()
  // The dialog fades in. Scanned mid-fade, its colours are blended with the
  // page behind and fail contrast by chance, so wait for it to settle.
  await page.getByRole('dialog').evaluate((el) => Promise.all(el.getAnimations({ subtree: true }).map((a) => a.finished)))
  expect((await scan()).violations).toEqual([])
})

test('fits the viewport without sideways scrolling', async ({ page }) => {
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
  expect(overflow).toBe(0)
})

test('dialog traps focus, closes on Escape and returns focus to its opener', async ({ page }) => {
  const opener = page.getByRole('button', { name: 'New igloo' })
  await opener.focus()
  await page.keyboard.press('Enter')
  const dialog = page.getByRole('dialog', { name: 'Delete risk-model-q3?' })
  await expect(dialog).toBeVisible()

  // Tab more times than there are controls: focus must still be inside.
  for (let i = 0; i < 6; i++) await page.keyboard.press('Tab')
  expect(await dialog.evaluate((el) => el.contains(document.activeElement))).toBe(true)

  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(opener).toBeFocused()
})

test('text field reports its error to assistive technology', async ({ page }) => {
  const input = page.getByLabel('Igloo name')
  await input.fill('')
  await expect(input).toHaveAttribute('aria-invalid', 'true')
  await expect(input).toHaveAccessibleDescription('Enter a name so you can find this igloo later.')
})

test('a loading button is marked busy', async ({ page }) => {
  const loading = page.getByRole('button', { name: 'Starting' })
  await expect(loading).toHaveAttribute('aria-busy', 'true')
})

test('screenshot', async ({ page }, testInfo) => {
  test.skip(!process.env.IGLU_SCREENSHOTS, 'set IGLU_SCREENSHOTS=1 to refresh docs/screenshots')
  await page.screenshot({ path: `../docs/screenshots/design-system-${testInfo.project.name}.png`, fullPage: true })
})
