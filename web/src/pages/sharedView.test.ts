import { describe, expect, it } from 'vitest'
import { colourText, looksInWords, openFolders, problemsOf, stateBadge, stateWords, type SharedView } from './sharedView'

const view: SharedView = {
  id: 'v1',
  kind: 'share',
  level: 'view',
  igloo_name: 'curves',
  owner_name: 'Alice Adams',
  note: '',
  state: 'ready',
  starts: false,
  opens: false,
  created_at: '2026-12-23T09:00:00Z',
  expires_at: '2026-12-30T09:00:00Z',
}

describe('stateWords', () => {
  it('says who must start a saved igloo', () => {
    expect(stateWords({ ...view, state: 'saved' })).toBe('The owner must start the igloo to share files.')
  })
  it('does not send support staff to the owner', () => {
    expect(stateWords({ ...view, kind: 'support', state: 'saved' })).toBe('The igloo is not running. Start it from the live console to look at its files.')
  })
  it('says that opening it starts it', () => {
    expect(stateWords({ ...view, state: 'saved', starts: true })).toBe('The igloo is starting. Its files show here when it is ready.')
    expect(stateWords({ ...view, state: 'starting' })).toBe('The igloo is starting. Its files show here when it is ready.')
  })
  it('says nothing while the files show', () => {
    expect(stateWords(view)).toBeUndefined()
  })
})

describe('stateBadge', () => {
  it('says whether the files show now', () => {
    expect(stateBadge(view)).toEqual({ tone: 'running', label: 'Running' })
    expect(stateBadge({ ...view, state: 'starting' })).toEqual({ tone: 'info', label: 'Starting' })
    expect(stateBadge({ ...view, state: 'saved' })).toEqual({ tone: 'neutral', label: 'Not running' })
    expect(stateBadge({ ...view, state: 'unavailable' })).toEqual({ tone: 'neutral', label: 'Not available' })
  })
})

describe('looksInWords', () => {
  it('tells a share from the two kinds of support access', () => {
    expect(looksInWords(view)).toBe('Read only')
    expect(looksInWords({ ...view, kind: 'support' })).toBe('Support access: files')
    expect(looksInWords({ ...view, kind: 'support', level: 'workspace' })).toBe('Support access: workspace')
  })
})

describe('openFolders', () => {
  it('opens every folder on the way to a file', () => {
    expect(openFolders('results/2026/fx.csv')).toEqual(['results', 'results/2026'])
    expect(openFolders('README.md')).toEqual([])
    expect(openFolders('')).toEqual([])
  })
})

describe('problemsOf', () => {
  const ok = { user: 'u1', days: '7', message: '' }
  it('accepts a person and days within the limit', () => {
    expect(problemsOf(ok, 14)).toEqual({})
  })
  it('asks for a person', () => {
    expect(problemsOf({ ...ok, user: '' }, 14)).toEqual({ user_id: 'Choose a person.' })
  })
  it('keeps the days within what the policies allow', () => {
    for (const days of ['0', '15', '1.5', '', 'x']) expect(problemsOf({ ...ok, days }, 14)).toEqual({ days: 'Enter a number of days from 1 to 14.' })
    expect(problemsOf({ ...ok, days: '14' }, 14)).toEqual({})
    expect(problemsOf({ ...ok, days: '2' }, 1)).toEqual({ days: 'Your policies let a share last 1 day.' })
  })
})

describe('colourText', () => {
  const kinds = (text: string, path: string) => colourText(text, path).filter((p) => p.kind).map((p) => [p.kind, p.text])
  it('never loses or changes a character', () => {
    const texts = ['x = "a\\"b" # c\n', '/* open', "it's `un\nclosed", '"""doc\n', "'", '\\', 'é 1.5e3 λ']
    for (const text of texts) for (const path of ['a.py', 'a.ts', 'a.sql', 'a.md', 'Makefile']) expect(colourText(text, path).map((p) => p.text).join('')).toBe(text)
  })
  it('knows comments, strings, numbers and keywords of common languages', () => {
    expect(kinds('def f():\n  return 1.5 # "x"', 'a/b.py')).toEqual([
      ['keyword', 'def'],
      ['keyword', 'return'],
      ['number', '1.5'],
      ['comment', '# "x"'],
    ])
    expect(kinds('const a = "//" // b', 'a.ts')).toEqual([
      ['keyword', 'const'],
      ['string', '"//"'],
      ['comment', '// b'],
    ])
    expect(kinds('SELECT a FROM b -- c', 'q.sql')).toEqual([
      ['keyword', 'SELECT'],
      ['keyword', 'FROM'],
      ['comment', '-- c'],
    ])
    expect(kinds('FROM debian # x', 'app/Dockerfile')).toEqual([['comment', '# x']])
  })
  it('colours no words in configuration files but true, false and null', () => {
    expect(kinds('for: true', 'a.yaml')).toEqual([['keyword', 'true']])
  })
  it('leaves prose and data plain', () => {
    expect(colourText('for 1 # x', 'README.md')).toEqual([{ text: 'for 1 # x' }])
    expect(colourText('a,1', 'a.csv')).toEqual([{ text: 'a,1' }])
  })
  it('stays quick on text made to be slow, and plain when it is long', () => {
    const bad = ['\\"'.repeat(40_000), '\\`'.repeat(40_000), "'".padEnd(80_000, "\\'"), '/*'.repeat(40_000), '"""\\'.repeat(20_000)]
    const start = performance.now()
    for (const text of bad) for (const path of ['a.py', 'a.ts']) expect(colourText(text, path).map((p) => p.text).join('')).toBe(text)
    expect(performance.now() - start).toBeLessThan(2000)
    expect(colourText('const '.repeat(40_000), 'a.ts')).toHaveLength(1)
  })
})
