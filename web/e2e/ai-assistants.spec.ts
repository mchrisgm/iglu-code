import { expect, overflow, scan, settled, signInAs, test } from './helpers'

// Alice is in Developers, whose AI-Pilot policy allows the firm's AI gateway (spec §12.11).
test('the new-igloo dialog offers allowed AI providers once their usage policy is ticked', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await page.getByRole('button', { name: 'New igloo' }).click()
  const dialog = page.getByRole('dialog', { name: 'New igloo' })
  const ai = dialog.getByRole('group', { name: 'AI providers' })
  await expect(ai).toContainText('Opens ai-gateway.firm.example. Goes through the firm’s AI gateway.')
  // GitHub Copilot is in the catalogue, but no policy of Alice's allows it.
  await expect(ai).not.toContainText('GitHub Copilot')
  await expect(ai.getByRole('link', { name: 'Firm AI gateway data terms' })).toHaveAttribute('href', 'https://intranet.firm.example/ai/terms')
  const gateway = ai.getByRole('checkbox', { name: 'Firm AI gateway' })
  // The tick is kept once per person and provider, so only a first run sees it.
  const tick = ai.getByRole('checkbox', { name: 'I’ve read the firm’s AI usage policy' }).or(ai.getByRole('checkbox', { name: "I've read the firm's AI usage policy" }))
  if (await tick.isVisible()) {
    await expect(gateway).toBeDisabled()
    // click, not check: the tick goes away once saved, so check() could wait on a gone box.
    await tick.click()
  }
  await expect(gateway).toBeEnabled()
  await gateway.check()
  await expect(gateway).toBeChecked()
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await ai.screenshot({ path: `../docs/screenshots/new-igloo-ai-${project}.png` })
})
