// Draws the app icons (spec §29.4) from the igloo mark in public/icons/*.svg.
// Run `node scripts/icons.mjs` after changing an SVG, and commit the PNGs.
import { readFile } from 'node:fs/promises'
import { chromium } from '@playwright/test'

const out = [
  ['icon.svg', 'icon-192.png', 192],
  ['icon.svg', 'icon-512.png', 512],
  ['maskable.svg', 'maskable-512.png', 512],
  ['icon.svg', 'apple-touch-icon.png', 180],
]
const browser = await chromium.launch()
const page = await browser.newPage()
for (const [svg, png, size] of out) {
  const src = await readFile(new URL(`../public/icons/${svg}`, import.meta.url), 'utf8')
  await page.setViewportSize({ width: size, height: size })
  await page.setContent(`<style>*{margin:0}svg{display:block;width:${size}px;height:${size}px}</style>${src}`)
  await page.screenshot({ path: new URL(`../public/icons/${png}`, import.meta.url).pathname, omitBackground: true })
}
await browser.close()
