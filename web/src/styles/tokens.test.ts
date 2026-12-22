import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const css = readFileSync(fileURLToPath(new URL('./tokens.css', import.meta.url)), 'utf8')

// Every custom property in tokens.css, with var() references resolved to hex.
const raw = new Map([...css.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]))
function resolve(name: string): string {
  const value = raw.get(name)
  if (!value) throw new Error(`token ${name} is not defined`)
  const ref = value.match(/^var\((--[\w-]+)\)$/)
  return ref ? resolve(ref[1]) : value
}

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
function contrast(fg: string, bg: string): number {
  const [hi, lo] = [luminance(resolve(fg)), luminance(resolve(bg))].sort((a, b) => b - a)
  return (hi + 0.05) / (lo + 0.05)
}

const TEXT = 4.5 // WCAG 2.2 SC 1.4.3
const UI = 3 // SC 1.4.11: control boundaries, focus rings, meaningful icons

// Each foreground with every background it is rendered on.
const pairs: [fg: string, bg: string, min: number][] = [
  ['--color-text', '--color-bg-page', TEXT],
  ['--color-text', '--color-bg-surface', TEXT],
  ['--color-text', '--color-bg-subtle', TEXT],
  ['--color-text-secondary', '--color-bg-page', TEXT],
  ['--color-text-secondary', '--color-bg-surface', TEXT],
  ['--color-text-secondary', '--color-bg-subtle', TEXT],
  ['--color-text-on-inverse', '--color-bg-inverse', TEXT],
  ['--color-text-on-inverse-muted', '--color-bg-inverse', TEXT],
  ['--color-brand', '--color-bg-inverse', UI],
  ['--color-count-text', '--color-count-bg', TEXT],
  ['--color-count-bg', '--color-bg-inverse', UI],
  ['--color-unread-mark', '--color-bg-surface', UI],
  ['--color-chart-1', '--color-bg-surface', UI],
  ['--color-chart-2', '--color-bg-surface', UI],
  ['--color-text-on-solid', '--color-accent-solid', TEXT],
  ['--color-text-on-solid', '--color-accent-solid-hover', TEXT],
  ['--color-accent-text', '--color-bg-page', TEXT],
  ['--color-accent-text', '--color-bg-surface', TEXT],
  ['--color-accent-subtle-text', '--color-accent-subtle', TEXT],
  ['--color-running-text', '--color-running-subtle', TEXT],
  ['--color-running-mark', '--color-running-subtle', UI],
  ['--color-neutral-subtle-text', '--color-neutral-subtle', TEXT],
  ['--color-success-subtle-text', '--color-success-subtle', TEXT],
  ['--color-danger-text', '--color-bg-page', TEXT],
  ['--color-danger-text', '--color-bg-surface', TEXT],
  ['--color-danger-subtle-text', '--color-danger-subtle', TEXT],
  ['--color-text-on-solid', '--color-danger-solid', TEXT],
  ['--color-text-on-solid', '--color-danger-solid-hover', TEXT],
  ['--color-border-control', '--color-bg-page', UI],
  ['--color-border-control', '--color-bg-surface', UI],
  ['--color-focus-ring', '--color-bg-page', UI],
  ['--color-focus-ring', '--color-bg-surface', UI],
  ['--color-focus-ring', '--color-bg-subtle', UI],
  ['--color-focus-ring', '--color-bg-inverse', UI],
]

describe('colour tokens', () => {
  it.each(pairs)('%s on %s meets %s:1', (fg, bg, min) => {
    expect(contrast(fg, bg)).toBeGreaterThanOrEqual(min)
  })

  it('semantic colours point at primitives, never at raw values', () => {
    const literal = [...raw].filter(([name, value]) => name.startsWith('--color-') && !value.startsWith('var('))
    expect(literal).toEqual([])
  })

  it('uses the spec identity colours', () => {
    expect(resolve('--color-bg-inverse')).toBe('#0b1e33')
    expect(resolve('--color-brand')).toBe('#9fd8f2')
  })
})
