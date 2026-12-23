import { describe, expect, it } from 'vitest'
import { askValue, jobStart, problemText, refusals, setupText, siteStart, suggest, suggested, unsuggest, type Draft } from './repoSetupView'

const mine: Draft = {
  settings: { 'igloos.cores': 1, 'igloos.memory_mb': 2048, 'network.egress_sets': ['docs'], 'features.terminal': true },
  template: 'base',
  langs: { python: '3.13.1', node: '22.1.0' },
  data: { prices: 'read' },
}
const asks = {
  settings: { 'igloos.cores': 2, 'network.egress_sets': ['docs', 'python-docs'], 'secrets.secret_names': ['TOKEN'] },
  template_id: 'python-data',
  runtimes: { python: '3.12.8' },
  data: [{ source: 'market', mode: 'read' as const }],
}

describe('a repository’s suggestion', () => {
  it('becomes the defaults, adding to lists and leaving the rest', () => {
    const d = suggest(mine, asks)
    expect(d.settings).toEqual({
      'igloos.cores': 2,
      'igloos.memory_mb': 2048,
      'network.egress_sets': ['docs', 'python-docs'],
      'features.terminal': true,
      'secrets.secret_names': ['TOKEN'],
    })
    expect(d.template).toBe('python-data')
    expect(d.langs).toEqual({ python: '3.12.8', node: '22.1.0' })
    expect(d.data).toEqual({ prices: 'read', market: 'read' })
  })

  it('keeps the template when it names none the person may use', () => {
    expect(suggest(mine, { ...asks, template_id: undefined }).template).toBe('base')
  })

  it('marks what still stands as suggested, and nothing else', () => {
    const d = suggest(mine, asks)
    expect(suggested(d, 'settings', 'igloos.cores')).toBe(true)
    expect(suggested(d, 'settings', 'igloos.memory_mb')).toBe(false)
    expect(suggested(d, 'langs', 'python')).toBe(true)
    expect(suggested(d, 'data', 'market')).toBe(true)
    expect(suggested({ ...d, settings: { ...d.settings, 'igloos.cores': 4 } }, 'settings', 'igloos.cores')).toBe(false)
    expect(suggested(mine, 'settings', 'igloos.cores')).toBe(false)
  })

  it('is undone without a trace', () => {
    expect(unsuggest(suggest(mine, asks))).toEqual(mine)
    expect(unsuggest(mine)).toBe(mine)
  })

  it('is undone around what the person changed since', () => {
    const d = suggest(mine, asks)
    const back = unsuggest({ ...d, template: 'blank', settings: { ...d.settings, 'igloos.cores': 4 }, langs: { ...d.langs, node: '' }, data: { prices: 'read' } })
    expect(back.settings['igloos.cores']).toBe(4)
    expect(back.settings['network.egress_sets']).toEqual(['docs'])
    expect(back.template).toBe('blank')
    expect(back.langs).toEqual({ python: '3.13.1', node: '' })
    expect(back.data).toEqual({ prices: 'read' })
  })
})

describe('what the person may not have', () => {
  const list = refusals([
    { field: 'network.egress_sets', value: 'a', message: 'Beyond.' },
    { field: 'network.egress_sets', value: 'b', message: 'Beyond.' },
    { field: 'igloos.cores', value: '16 CPU cores', message: 'Up to 4.' },
  ])

  it('is one entry for each setting', () => {
    expect(list).toEqual([
      { field: 'network.egress_sets', values: ['a', 'b'], messages: ['Beyond.'] },
      { field: 'igloos.cores', values: ['16 CPU cores'], messages: ['Up to 4.'] },
    ])
  })

  it('fills in an access request', () => {
    expect(askValue('list', ['docs', 'a'], list[0])).toEqual(['docs', 'a', 'b'])
    expect(askValue('int', 4, list[1])).toBe(16)
    expect(askValue('enum', 'off', list[1])).toBe('off')
    const runtimes = { field: 'runtimes.allowed', values: ['python 3.12', 'go 1.27.5'], messages: [] }
    expect(askValue('object', { python: ['3.13.*'] }, runtimes)).toEqual({ python: ['3.13.*', '3.12.*'], go: ['1.27.5'] })
  })
})

it('says where a mistake is in the file', () => {
  expect(problemText({ line: 4, path: 'setup[0].run', message: 'must be a list' })).toBe('Line 4, setup[0].run: must be a list')
  expect(problemText({ path: 'size', message: 'is not known' })).toBe('size: is not known')
  expect(problemText({ path: '', message: 'The file is empty.' })).toBe('The file is empty.')
})

describe('what a repository suggests to host and run', () => {
  const site = { label: 'Dashboard', port: 8501, start: ['streamlit', 'run', 'my app.py'] }

  it('fills in a private site, started by Iglu only where that is allowed', () => {
    expect(siteStart(site, { dir: 'risk' }, true)).toEqual({
      type: 'live_port',
      port: '8501',
      name: 'dashboard-8501',
      exposure: 'private',
      command: 'streamlit run "my app.py"',
      workdir: '/home/dev/work/risk',
    })
    expect(siteStart(site, { dir: 'risk' }, false)).not.toHaveProperty('command')
  })

  it('fills in a job in the repository’s folder', () => {
    expect(jobStart({ name: 'Nightly', run: ['python', 'a b.py'] }, { dir: 'risk' })).toEqual({ name: 'Nightly', program: 'python', args: ['a b.py'], workdir: '/home/dev/work/risk' })
  })
})

describe('setupText', () => {
  const step = (name: string, state: 'waiting' | 'running' | 'succeeded' | 'failed') => ({ name, state, run: ['true'], timeout_minutes: 5 })
  it('says how the setup stands', () => {
    const two = (a: 'waiting' | 'running' | 'succeeded' | 'failed', b: 'waiting' | 'running' | 'succeeded' | 'failed') => [step('Install', a), step('Build', b)]
    expect(setupText({ repo: 'firm/risk', state: 'pending', steps: two('waiting', 'waiting') }, false)).toBe('Starts once the igloo runs.')
    expect(setupText({ repo: 'firm/risk', state: 'running', steps: two('succeeded', 'running') }, true)).toBe('Step 2 of 2, Build, is running.')
    expect(setupText({ repo: 'firm/risk', state: 'failed', steps: two('failed', 'waiting') }, true)).toBe('Step 1 of 2, Install, failed. The igloo runs without the rest.')
    expect(setupText({ repo: 'firm/risk', state: 'done', steps: two('succeeded', 'succeeded') }, true)).toBe('All 2 steps are done.')
    expect(setupText({ repo: 'firm/risk', state: 'undone', steps: two('waiting', 'waiting') }, true)).toBe('A reset removed what the steps did. Clone firm/risk again, and they run again.')
  })
})
