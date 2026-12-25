// Two people edit one file in one igloo, each in VS Code in a browser of their
// own. TestIgluOnProxmox starts it with node and gives it, on stdin, Iglu's
// address, the igloo's id, and for each person the cookies of their sign-in.
import { text } from 'node:stream/consumers'
import { chromium } from '../../web/node_modules/@playwright/test/index.mjs'

const { address, igloo, cookies, screen } = JSON.parse(await text(process.stdin))
const browser = await chromium.launch({ args: [`--host-resolver-rules=MAP *.example.com 127.0.0.1:${new URL(address).port}`] })
const said = []
const opens = async (name) => {
  const context = await browser.newContext({ ignoreHTTPSErrors: true })
  await context.addCookies(cookies[name].map((c) => ({ name: c.Name, value: c.Value, url: address, secure: true })))
  const page = await context.newPage()
  page.on('console', (m) => said.push(`${name}: ${m.type()}: ${m.text()}`.slice(0, 300)))
  await page.goto(`${address}/api/igloos/${igloo}/open?app=vscode`)
  // VS Code writes a space as a no-break space, which \s finds.
  return {
    page,
    file: page.getByRole('treeitem', { name: 'together.txt' }),
    line: (words) => page.locator('.view-lines').getByText(new RegExp(words.replaceAll(' ', '\\s'))),
  }
}

const people = {}
try {
  // Ben sees nothing until Ada's editor is open and shares.
  const ada = (people.ada = await opens('ada'))
  await ada.file.dblclick({ timeout: 60_000 })
  await ada.line('from Ada').waitFor()
  const ben = (people.ben = await opens('ben'))
  await ben.file.dblclick({ timeout: 120_000 })
  await ben.line('from Ada').click()
  await ben.page.keyboard.press('Control+End')
  await ben.page.keyboard.type('and from Ben')
  await ada.line('and from Ben').click({ timeout: 30_000 })
  await ada.page.keyboard.press('Control+s')
  // Her browser does the saving, and its tab looks saved from the moment that begins.
  await ada.page.waitForTimeout(5_000)
} catch (e) {
  for (const [name, { page }] of Object.entries(people)) {
    console.error(`${name} sees:\n${(await page.locator('body').innerText()).slice(0, 3000)}`)
    await page.screenshot({ path: screen }) // the last one's stays
  }
  console.error(said.slice(-60).join('\n'))
  console.error(e)
  process.exitCode = 1
}
await browser.close()
