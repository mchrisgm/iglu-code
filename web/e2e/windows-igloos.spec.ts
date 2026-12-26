import { readFile } from 'node:fs/promises'
import type { Page } from '@playwright/test'
import { expect, overflow, removeIgloo, scan, settled, signInAs, skipFirstRun, test } from './helpers'

const checked = async (page: Page, name: string, project: string) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBeLessThanOrEqual(0)
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png` })
}

const home = (page: Page, person: string) =>
  // The other screen size may be signing the same person in at this very moment.
  expect(async () => {
    await signInAs(page, 'Microsoft', person)
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
  }).toPass({ timeout: 40_000 })

/** Takes a team template away, as the owner of its group, and comes back as Emil. */
async function clearTemplate(page: Page, name: string) {
  await home(page, 'Jane Jones')
  await expect(() =>
    page.evaluate(async (name) => {
      const { templates } = (await (await fetch('/api/team-templates')).json()) as { templates: { id: string; name: string; versions: { version: string }[] }[] }
      for (const t of templates.filter((t) => t.name === name))
        for (const v of t.versions) await fetch(`/api/team-templates/${t.id}/versions/${v.version}`, { method: 'DELETE' })
    }, name),
  ).toPass({ timeout: 10_000 }) // the API answers one address only so often
  await home(page, 'Emil Ek')
}

test('a Windows igloo is made, and its desktop takes keys, text and files', async ({ page, context, browser }, testInfo) => {
  test.slow()
  const project = testInfo.project.name
  const name = `${project}-model`
  await home(page, 'Emil Ek')
  await removeIgloo(page, name)
  await page.reload()

  await page.getByRole('button', { name: 'New igloo' }).click()
  const dialog = page.getByRole('dialog', { name: 'New igloo' })
  await dialog.getByRole('radio', { name: 'Blank workspace' }).check()
  await dialog.getByRole('textbox', { name: 'Name' }).fill(name)
  const python = dialog.getByRole('combobox', { name: 'Python' })
  await expect(python.getByRole('option')).toHaveCount(3)
  await dialog.getByRole('radio', { name: 'Windows virtual machine', exact: true }).check()

  // What Windows does not have is gone, and its desktop is recorded, as Emil's policy requires.
  await expect(dialog.locator('[data-tour="new-igloo-templates"]').getByRole('radio', { name: /^Windows 11/ })).toBeChecked()
  // Of its languages it is offered those that have a build for Windows.
  await expect(python.getByRole('option')).toHaveText(['None', '3.12.8 · default'])
  await expect(python).toHaveValue('3.12.8')
  await expect(dialog.locator('[data-tour="new-igloo-recorded"]')).toContainText('What this igloo’s desktop shows is recorded')
  await expect(dialog.getByRole('checkbox', { name: 'Terminal' })).toBeChecked()
  await dialog.getByRole('combobox', { name: 'Local editor' }).selectOption('ssh_gateway')
  await dialog.getByRole('heading', { name: 'Basics' }).evaluate((e) => e.scrollIntoView({ block: 'start' }))
  await checked(page, 'windows-new-igloo', project)
  await dialog.getByRole('button', { name: 'Create igloo' }).click()
  const making = page.getByRole('dialog', { name: `Making ${name}` })
  await expect(making.getByText(`${name} is ready.`)).toBeVisible({ timeout: 40_000 })
  await making.getByRole('button', { name: 'Close', exact: true }).last().click()

  const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name }) })
  await expect(card).toContainText('Windows virtual machine')
  const [desk] = await Promise.all([context.waitForEvent('page'), card.getByRole('link', { name: /^Open/ }).click()])
  await expect(desk.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(desk.getByText('Recorded')).toBeVisible()
  const keys = desk.getByRole('textbox', { name: /^The desktop’s keyboard/ })
  await expect(keys).toBeFocused()

  // Keys go in, and what is copied there comes out. The browser's own clipboard has text too, as it does outside a test.
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await desk.keyboard.type('profit')
  await desk.keyboard.press('Control+c')
  await expect(desk.locator('.desktop__note')).toHaveText('Copied from the desktop.')
  await checked(desk, 'windows-desktop', project)
  await desk.getByRole('button', { name: 'Clipboard' }).click()
  const clipboard = desk.getByRole('dialog', { name: 'Clipboard' })
  await expect(clipboard.getByRole('textbox', { name: 'Text' })).toHaveValue('profit')
  await clipboard.getByRole('textbox', { name: 'Text' }).fill(' and loss')
  await clipboard.getByRole('button', { name: 'Send to the desktop' }).click()
  await expect(clipboard.getByRole('status')).toContainText('The desktop has it.')
  await checked(desk, 'windows-clipboard', project)
  await clipboard.getByRole('button', { name: 'Close' }).click()
  await desk.getByRole('button', { name: 'Special keys' }).click()
  await desk.getByRole('dialog', { name: 'Special keys' }).getByRole('button', { name: 'Close' }).click()
  await keys.focus()
  await desk.keyboard.press('Control+v')
  await desk.keyboard.press('Control+c')
  await desk.getByRole('button', { name: 'Clipboard' }).click()
  await expect(clipboard.getByRole('textbox', { name: 'Text' })).toHaveValue('profit and loss')

  // What is copied outside the desktop goes in with Ctrl+V alone.
  await clipboard.getByRole('textbox', { name: 'Text' }).fill(', 2026')
  await clipboard.getByRole('textbox', { name: 'Text' }).selectText()
  await desk.keyboard.press('ControlOrMeta+c')
  await clipboard.getByRole('button', { name: 'Close' }).click()
  await keys.focus()
  await desk.keyboard.press('Control+v')
  await desk.keyboard.press('Control+c')
  await desk.getByRole('button', { name: 'Clipboard' }).click()
  await expect(clipboard.getByRole('textbox', { name: 'Text' })).toHaveValue('profit and loss, 2026')
  await clipboard.getByRole('button', { name: 'Close' }).click()

  // A file goes in, and comes out again.
  await desk.getByRole('button', { name: 'Files' }).click()
  const files = desk.getByRole('dialog', { name: 'Files' })
  const body = 'month,amount\n'.repeat(20_000)
  await files.locator('input[type=file]').setInputFiles({ name: 'budget.csv', mimeType: 'text/csv', buffer: Buffer.from(body) })
  const sent = files.getByRole('list', { name: 'Files of this session' })
  await expect(sent.getByRole('listitem').first()).toContainText('budget.csv')
  await expect(sent.getByRole('listitem').first()).toContainText('In the Iglu drive')
  await checked(desk, 'windows-files', project)
  await files.getByRole('button', { name: 'Close' }).click()
  const picture = (await desk.locator('.desktop__screen').boundingBox())!
  const [download] = await Promise.all([desk.waitForEvent('download'), desk.mouse.click(picture.x + 30, picture.y + 30)])
  expect(download.suggestedFilename()).toBe('budget.csv')
  expect(await readFile(await download.path(), 'utf8')).toBe(body)

  // The keyboard can always leave the desktop.
  await expect(keys).toBeFocused()
  await desk.keyboard.press('Control+Alt+Shift')
  await expect(desk.getByRole('button', { name: 'Clipboard' })).toBeFocused()

  // PowerShell opens beside it.
  await card.getByText('Other apps').click()
  const [terminal] = await Promise.all([context.waitForEvent('page'), card.getByRole('link', { name: 'Terminal' }).click()])
  await expect(terminal.getByText('A real igloo shows its Terminal at this address.')).toBeVisible()
  await terminal.close()
  await card.getByText('Other apps').click()

  // Its languages change as those of any igloo.
  await card.getByRole('button', { name: 'Edit settings' }).click()
  const edit = page.getByRole('dialog', { name: `Edit settings of ${name}` })
  await expect(edit.locator('[data-tour="igloo-languages"]')).toContainText('Python 3.12.8')
  await edit.getByRole('button', { name: 'Close', exact: true }).first().click()
  await expect(edit).toBeHidden()

  // Its jobs and sites are those of any igloo. Folders may be named as Windows names them.
  await card.getByRole('link', { name, exact: true }).click()
  const tabs = page.getByRole('navigation', { name: 'Views of this igloo' })
  await expect(tabs.getByRole('link')).toHaveText(['Overview', 'Hosting', 'Jobs', 'Downloads'])
  await expect(page.locator('[data-tour="igloo-recorded"]')).toContainText('What this igloo’s desktop shows is recorded')
  await tabs.getByRole('link', { name: 'Jobs' }).click()
  await page.getByRole('button', { name: 'New job' }).click()
  const editor = page.getByRole('dialog', { name: 'New job' })
  await editor.getByRole('textbox', { name: 'Name', exact: true }).fill('Refresh the model')
  await editor.getByRole('textbox', { name: 'Program' }).fill('powershell')
  await editor.getByRole('button', { name: 'Add argument' }).click()
  await editor.getByRole('textbox', { name: 'Argument 1' }).fill('.\\refresh.ps1')
  await editor.getByRole('textbox', { name: 'Working folder (optional)' }).fill('C:\\Users\\iglu\\work\\model')
  await editor.getByRole('button', { name: 'Create job' }).click()
  await expect(page.getByRole('heading', { name: 'Refresh the model' })).toBeVisible()
  await expect(page.getByText('work/model', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Run now (Refresh the model)' }).click()
  await expect(page.getByRole('list', { name: 'Runs of Refresh the model, newest first' }).getByRole('listitem').first()).toContainText('Succeeded', { timeout: 20_000 })
  await checked(page, 'windows-job', project)
  await tabs.getByRole('link', { name: 'Hosting' }).click()
  await page.getByRole('button', { name: 'Host a folder' }).click()
  const host = page.getByRole('dialog', { name: 'Host a site' })
  await host.getByRole('textbox', { name: 'Name' }).fill(`${name}-${Date.now().toString(36)}`) // a name is held for a while after its site ends
  await host.getByRole('textbox', { name: 'Folder' }).fill('model\\charts')
  await host.getByRole('button', { name: 'Host it' }).click()
  await expect(host).toBeHidden()
  await expect(page.getByText(/Live folder · work\/model\/charts/)).toBeVisible()
  await checked(page, 'windows-site', project)
  await page.goto('/')

  // Its owner stops it: the desktop says so, and offers to connect again.
  await card.getByRole('button', { name: 'Stop', exact: true }).click()
  await expect(desk.getByRole('heading', { name: 'The igloo is not running' })).toBeVisible({ timeout: 40_000 })
  await expect(desk.getByRole('button', { name: 'Connect again' })).toBeVisible()
  await checked(desk, 'windows-desktop-ended', project)
  await desk.close()

  // Colleagues get its programs as a team template, which stands with the Windows ones.
  const team = `excel-${project === 'desktop' ? 'desk' : 'phone'}`
  await clearTemplate(page, team)
  await card.getByText('More', { exact: true }).click()
  await card.getByRole('button', { name: 'Save as team template' }).click()
  const saving = page.getByRole('dialog', { name: `Save ${name} as a team template` })
  await saving.getByRole('textbox', { name: 'Name', exact: true }).fill(team)
  await saving.getByRole('combobox', { name: 'Group it belongs to' }).selectOption({ label: 'Excel Modelling' })
  await saving.getByText('What Iglu removes from the copy').click()
  await expect(saving.getByText('In Windows, also everything in Documents')).toBeVisible()
  await saving.getByText('In Windows, also everything in Documents').scrollIntoViewIfNeeded()
  await checked(page, 'windows-team-template', project)
  await saving.getByRole('button', { name: 'Save as team template' }).click()
  await saving.getByRole('link', { name: 'See how far it is' }).click()
  const publish = page.locator('[data-tour="team-template-publish"]').filter({ hasText: team })
  await expect(publish).toContainText('Waiting for approval', { timeout: 60_000 })
  await home(page, 'Jane Jones')
  await page.getByRole('link', { name: 'Approvals', exact: true }).click()
  await page.getByRole('link', { name: `Emil Ek: share the team template ${team}` }).click()
  await publish.getByRole('button', { name: 'Approve' }).click()
  await expect(publish).toContainText('Published', { timeout: 15_000 })
  await home(page, 'Emil Ek')
  await page.getByRole('button', { name: 'New igloo' }).click()
  await dialog.getByRole('radio', { name: 'Blank workspace' }).check()
  const teams = dialog.getByRole('group', { name: 'Team templates' })
  await expect(teams.getByRole('radio', { name: new RegExp(`^${team}`) })).toHaveCount(0)
  await dialog.getByRole('radio', { name: 'Windows virtual machine', exact: true }).check()
  await expect(teams).toContainText('Made by Emil Ek in Excel Modelling, based on windows-11')
  await page.keyboard.press('Escape')
  await clearTemplate(page, team)
  await removeIgloo(page, name)

  // A command auditor watches what it showed, after saying why.
  const auditor = await (await browser.newContext()).newPage()
  await skipFirstRun(auditor)
  await signInAs(auditor, 'Microsoft', 'Gina Gray')
  await auditor.goto('/admin/command-audit')
  const form = auditor.locator('[data-tour="command-audit-form"]')
  await form.getByRole('combobox', { name: 'What' }).selectOption('Recordings of Windows desktops')
  await form.getByLabel('Find a person').fill('Emil')
  await form.getByRole('combobox', { name: 'Person' }).selectOption('Emil Ek')
  await form.getByLabel('Reason').fill('Case 43: a file left the model')
  await form.getByRole('button', { name: 'List recordings' }).click()
  const recordings = auditor.getByRole('list', { name: 'Desktop recordings' })
  const newest = recordings.getByRole('listitem').filter({ hasText: name }).first()
  await expect(newest).toContainText('Emil Ek')
  await newest.evaluate((e) => e.scrollIntoView({ block: 'center' }))
  await checked(auditor, 'windows-recordings', project)
  await newest.getByRole('button', { name: /^Watch/ }).click()
  const player = auditor.getByRole('dialog', { name: `Desktop of ${name}` })
  await expect(player.getByRole('button', { name: 'Pause' })).toBeVisible()
  await player.getByRole('button', { name: 'Pause' }).click()
  const position = player.getByRole('slider', { name: 'Position' })
  await position.press('End')
  await expect(position).toHaveAttribute('aria-valuetext', /^(\d+:\d\d) of \1$/)
  // The practice desktop is blue, and an empty picture is not.
  const colours = await player.locator('canvas').evaluateAll((all) =>
    all.flatMap((c) => {
      const canvas = c as HTMLCanvasElement
      return canvas.width > 200 ? [[...canvas.getContext('2d')!.getImageData(canvas.width / 2, 200, 1, 1).data].join()] : []
    }),
  )
  expect(colours.some((c) => !c.endsWith(',0') && c !== '0,0,0,255')).toBe(true)
  await checked(auditor, 'windows-recording', project)
  // From the end it plays from the start again.
  await player.getByRole('button', { name: 'Play' }).click()
  await expect(player.getByRole('button', { name: 'Pause' })).toBeVisible()
  await expect(position).not.toHaveAttribute('aria-valuetext', /^(\d+:\d\d) of \1$/)
  await auditor.context().close()
})
