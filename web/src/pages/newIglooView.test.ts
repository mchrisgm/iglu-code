import { describe, expect, it } from 'vitest'
import type { Entitlement, SettingDefinition } from '../api/client'
import { changedSettings, chipFor, control, progress, recording, sections, ruledName, startOfProject, suggestName, summary, withShippedApps, cloneProgress, startTemplate, rstudioWithoutR, quickStart, fieldsOf, forKind, withinSizes, pickedVersions } from './newIglooView'

const def = (over: Partial<SettingDefinition>): SettingDefinition => ({
  key: 'x.y',
  label: 'Thing',
  help: '',
  type: 'bool',
  default: false,
  category: 'igloos_resources',
  subcategory: 'Size',
  scopes: ['global', 'policy', 'user_override', 'igloo'],
  control: 'hard',
  restart: 'none',
  sensitive: false,
  four_eyes: false,
  since: '0.1.0',
  has_ceiling: false,
  ...over,
})

describe('control', () => {
  it('caps a number at the entitlement', () => {
    expect(control(def({ type: 'int', min: 0, merge: 'max' }), 8)).toEqual({ kind: 'number', min: 0, max: 8, locked: false })
  })

  it('locks a number the person has none of', () => {
    expect(control(def({ type: 'int', min: 0, merge: 'max' }), 0)).toMatchObject({ locked: true, max: 0 })
  })

  it('leaves a number with no limit open, and keeps 0 out when it would mean no limit', () => {
    const lifetime = def({ type: 'int', min: 0, merge: 'max', zero_is_unlimited: true })
    expect(control(lifetime, 0)).toEqual({ kind: 'number', min: 0, max: null, locked: false })
    expect(control(lifetime, 30)).toEqual({ kind: 'number', min: 1, max: 30, locked: false })
  })

  it('locks a switch the person may not turn on', () => {
    expect(control(def({ merge: 'or' }), false)).toEqual({ kind: 'switch', locked: true, required: false })
    expect(control(def({ merge: 'or' }), true)).toEqual({ kind: 'switch', locked: false, required: false })
  })

  it('offers enum choices only up to the entitled one', () => {
    const mode = def({ type: 'enum', allowed: ['none', 'allowlist', 'open'], merge: 'most_permissive' })
    expect(control(mode, 'allowlist')).toEqual({ kind: 'choice', options: ['none', 'allowlist'], locked: false, required: false })
    expect(control(mode, 'none')).toMatchObject({ options: ['none'], locked: true })
  })

  it('offers a requirement only as strict or stricter', () => {
    const audit = def({ type: 'enum', allowed: ['off', 'warn', 'block'], merge: 'strictest' })
    expect(control(audit, 'warn')).toEqual({ kind: 'choice', options: ['warn', 'block'], locked: false, required: true })
    expect(control(audit, 'off')).toMatchObject({ options: ['off', 'warn', 'block'], required: false })
  })

  it('offers every choice of a preference', () => {
    const app = def({ type: 'enum', allowed: ['vscode', 'jupyterlab'], merge: 'preference' })
    expect(control(app, 'vscode')).toMatchObject({ options: ['vscode', 'jupyterlab'], locked: false })
  })

  it('offers only the entitled items of a list', () => {
    const sets = def({ type: 'list', elem: 'string', merge: 'union' })
    expect(control(sets, ['python-docs'])).toEqual({ kind: 'pick', options: ['python-docs'], locked: false })
    expect(control(sets, [])).toEqual({ kind: 'pick', options: [], locked: true })
    const all = def({ type: 'list', elem: 'enum', allowed: ['a', 'b'], merge: 'union', empty_means_all: true })
    expect(control(all, [])).toEqual({ kind: 'pick', options: ['a', 'b'], locked: false })
  })

  it('hides what the dialog does not draw yet, and the templates it picks apart', () => {
    expect(control(def({ type: 'object', merge: 'fieldwise' }), {})).toEqual({ kind: 'hidden' })
    expect(control(def({ type: 'list', elem: 'object', merge: 'rules' }), [])).toEqual({ kind: 'hidden' })
    expect(control(def({ key: 'igloos.allowed_templates', type: 'list', elem: 'string', merge: 'union' }), ['base'])).toEqual({ kind: 'hidden' })
    expect(control(def({ key: 'workspace.kinds', type: 'list', elem: 'enum', allowed: ['lxc', 'vm_linux'], merge: 'union' }), ['lxc'])).toEqual({ kind: 'hidden' })
  })
})

describe('virtual machines', () => {
  const steps = [{ layer: 'grant', changed: true, group: 'Systems', policy: 'VMs', version: 1 }]
  const ent = (key: string, value: unknown, from: unknown[] = []) => [key, { key, value, steps: from }] as unknown as [string, Entitlement]
  const ents = new Map([ent('igloos.cores', 4), ent('igloos.memory_mb', 8192), ent('igloos.disk_gb', 50), ent('workspace.vm_sizes', { cores: 2, memory_mb: 32768 }, steps)])

  it('have ceilings of their own, and the container’s where none is set', () => {
    const vm = forKind(ents, 'vm_linux')
    expect(['igloos.cores', 'igloos.memory_mb', 'igloos.disk_gb'].map((k) => vm.get(k)?.value)).toEqual([2, 32768, 50])
    expect(chipFor(vm.get('igloos.cores')!)).toBe('From: Systems, policy VMs v1')
    expect(vm.get('igloos.disk_gb')).toBe(ents.get('igloos.disk_gb'))
    expect(forKind(ents, 'lxc')).toBe(ents)
  })

  it('bring a size over their ceiling down, and leave the rest', () => {
    const settings = { 'igloos.cores': 4, 'igloos.memory_mb': 4096, 'igloos.disk_gb': 50, 'features.sudo': true }
    expect(withinSizes(settings, forKind(ents, 'vm_linux'))).toEqual({ ...settings, 'igloos.cores': 2 })
  })

  it('alone can keep running programs', () => {
    const fields = [def({ key: 'saving.vm_ram_snapshots' }), def({ key: 'features.sudo' })]
    expect(fieldsOf(fields, 'lxc').map((f) => f.key)).toEqual(['features.sudo'])
    expect(fieldsOf(fields, 'vm_linux')).toHaveLength(2)
  })
  it('leaves out what Windows does not have, and records only its desktop', () => {
    const keys = (kind: 'lxc' | 'vm_windows') =>
      fieldsOf(
        ['features.terminal', 'features.docker', 'features.extensions', 'features.sudo', 'workspace.apps', 'workspace.default_app', 'sync.local_ide', 'jobs.jobs', 'hosting.max_exposure', 'gpu.mode', 'audit.command_audit', 'audit.session_recording', 'hygiene.secret_scanning'].map((key) => def({ key })),
        kind,
      ).map((f) => f.key)
    expect(keys('vm_windows')).toEqual(['features.terminal', 'features.extensions', 'features.sudo', 'sync.local_ide', 'jobs.jobs', 'hosting.max_exposure', 'gpu.mode', 'audit.session_recording', 'hygiene.secret_scanning'])
    expect(keys('lxc')).not.toContain('audit.session_recording')
    expect(keys('lxc')).toContain('audit.command_audit')
  })
})

describe('suggestName', () => {
  it('makes a name that fits the rule from a repository name', () => {
    expect(suggestName('Risk_Models', [])).toBe('risk-models')
    expect(suggestName('firm/QuantResearch/pricing', [])).toBe('pricing')
    expect(suggestName('x', [])).toBe('x-igloo')
    expect(suggestName('', [])).toBe('workspace')
    expect(suggestName('a'.repeat(80), [])).toHaveLength(64)
  })

  it('keeps clear of the names the person has', () => {
    expect(suggestName('pricing', ['pricing', 'pricing-2'])).toBe('pricing-3')
    expect(suggestName('b'.repeat(70), ['b'.repeat(64)])).toBe(`${'b'.repeat(62)}-2`)
  })
})

describe('sections', () => {
  it('groups the drawn fields by category and subcategory, in registry order', () => {
    const fields = [
      def({ key: 'igloos.cores', type: 'int', merge: 'max', subcategory: 'Size' }),
      def({ key: 'network.network_mode', type: 'enum', allowed: ['none'], merge: 'most_permissive', category: 'network_egress', subcategory: 'Egress' }),
      def({ key: 'features.terminal', merge: 'or', subcategory: 'Workspace features' }),
      def({ key: 'runtimes.allowed', type: 'object', merge: 'fieldwise', category: 'languages_tools_quality' }),
    ]
    const ents = { 'igloos.cores': 4, 'network.network_mode': 'none', 'features.terminal': true, 'runtimes.allowed': {} }
    const categories = [
      { id: 'igloos_resources', name: 'Igloos & resources' },
      { id: 'network_egress', name: 'Network & egress' },
      { id: 'languages_tools_quality', name: 'Languages' },
    ]
    const got = sections(categories, fields, ents)
    expect(got.map((s) => [s.id, s.name, s.groups.map((g) => [g.name, g.fields.map((f) => f.def.key)])])).toEqual([
      ['igloos_resources', 'Igloos & resources', [['Size', ['igloos.cores']], ['Workspace features', ['features.terminal']]]],
      ['network_egress', 'Network & egress', [['Egress', ['network.network_mode']]]],
    ])
  })
})

const ent = (key: string, value: unknown, policy?: string): Entitlement => ({
  key,
  value,
  steps: policy
    ? [
        { layer: 'default', value: false, changed: false },
        { layer: 'grant', value, changed: true, policy, version: 3, group: 'Developers' },
      ]
    : [{ layer: 'default', value, changed: false }],
})

describe('summary', () => {
  const terminal = def({ key: 'features.terminal', label: 'Terminal', merge: 'or' })
  const docker = def({ key: 'features.docker', label: 'Docker', merge: 'or' })
  const mode = def({ key: 'network.network_mode', label: 'Network access', type: 'enum', allowed: ['none', 'allowlist', 'open'], merge: 'most_permissive' })
  const cores = def({ key: 'igloos.cores', label: 'Cores per igloo', type: 'int', merge: 'max' })
  const sets = def({ key: 'network.egress_sets', label: 'Egress sets', type: 'list', merge: 'union' })

  it('sorts what the igloo will and will not be able to do, with where a capped value came from', () => {
    const ents = new Map([
      ['features.terminal', ent('features.terminal', true, 'Dev-Standard')],
      ['features.docker', ent('features.docker', false)],
      ['network.network_mode', ent('network.network_mode', 'allowlist', 'Dev-Standard')],
      ['igloos.cores', ent('igloos.cores', 8, 'Dev-Standard')],
      ['network.egress_sets', ent('network.egress_sets', [])],
    ])
    const settings = { 'features.terminal': true, 'features.docker': false, 'network.network_mode': 'allowlist', 'igloos.cores': 4, 'network.egress_sets': [] }
    const audit = def({ key: 'audit.command_audit', label: 'Command audit', type: 'enum', allowed: ['off', 'commands'], merge: 'strictest' })
    ents.set('audit.command_audit', ent('audit.command_audit', 'off'))
    const gpus = [
      def({ key: 'gpu.mode', label: 'GPU', type: 'enum', allowed: ['none', 'shared'], merge: 'most_permissive' }),
      def({ key: 'gpu.max_per_igloo', label: 'GPUs per igloo', type: 'int', merge: 'max' }),
    ]
    const lifetime = def({ key: 'igloos.max_lifetime_days', label: 'Igloo lifetime', type: 'int', merge: 'max', zero_is_unlimited: true })
    ents.set('gpu.mode', ent('gpu.mode', 'none'))
    ents.set('gpu.max_per_igloo', ent('gpu.max_per_igloo', 0))
    ents.set('igloos.max_lifetime_days', ent('igloos.max_lifetime_days', 0))
    const got = summary([terminal, docker, mode, cores, sets, audit, ...gpus, lifetime], ents, {
      ...settings,
      'audit.command_audit': 'off',
      'gpu.mode': 'none',
      'gpu.max_per_igloo': 0,
      'igloos.max_lifetime_days': 0,
    })
    expect(got.will).toEqual([
      { key: 'features.terminal', text: 'Terminal', from: 'From: Developers, policy Dev-Standard v3' },
      { key: 'network.network_mode', text: 'Network access: Allowlist', from: 'From: Developers, policy Dev-Standard v3' },
      { key: 'igloos.cores', text: 'Cores per igloo: 4' },
      { key: 'igloos.max_lifetime_days', text: 'Igloo lifetime: No limit' },
    ])
    expect(got.wont).toEqual([
      { key: 'features.docker', text: 'Docker' },
      { key: 'network.egress_sets', text: 'Egress sets' },
      { key: 'gpu.mode', text: 'GPU' },
    ])
    ents.set('gpu.mode', ent('gpu.mode', 'shared', 'GPU-Workspaces'))
    expect(summary(gpus, ents, { 'gpu.mode': 'shared', 'gpu.models': ['Tesla T4'], 'gpu.max_per_igloo': 1 })).toEqual({ will: [{ key: 'gpu.mode', text: 'GPU: Tesla T4, shared' }], wont: [] })
  })
})

describe('recording', () => {
  it('follows the choice, unless a policy requires it', () => {
    const chosen = { 'audit.command_audit': 'commands' }
    const off = { 'audit.command_audit': 'off' }
    const none = new Map([['audit.command_audit', ent('audit.command_audit', 'off')]])
    const required = new Map([['audit.command_audit', ent('audit.command_audit', 'commands', 'Contractor-Basic')]])
    const from = 'Required by Developers, policy Contractor-Basic v3'
    expect(recording(off, none, 'lxc')).toEqual({ on: false })
    expect(recording(chosen, none, 'lxc')).toEqual({ on: true })
    expect(recording(off, required, 'lxc')).toEqual({ on: true, from })
    // A Windows igloo's desktop is recorded where commands must be.
    expect(recording(off, required, 'vm_windows')).toEqual({ on: true, from })
    expect(recording(chosen, none, 'vm_windows')).toEqual({ on: false })
    expect(recording({ 'audit.session_recording': 'on' }, none, 'vm_windows')).toEqual({ on: true })
    expect(recording({ 'audit.session_recording': 'on' }, none, 'lxc')).toEqual({ on: false })
  })
})

describe('chipFor', () => {
  it('names the group and policy for a policy step, and says the rest in words', () => {
    expect(chipFor(ent('k', 8, 'Dev-Standard'))).toBe('From: Developers, policy Dev-Standard v3')
    expect(chipFor(ent('k', 8))).toBeUndefined()
  })
})

describe('progress', () => {
  it('walks the steps, leaving Cloning out of a blank workspace', () => {
    expect(progress('queued', true)).toEqual({ steps: ['Queued', 'Creating', 'Starting', 'Configuring', 'Cloning', 'Ready'], at: 0, done: false, failed: false })
    expect(progress('cloning', true).at).toBe(4)
    expect(progress('configuring', false)).toEqual({ steps: ['Queued', 'Creating', 'Starting', 'Configuring', 'Ready'], at: 3, done: false, failed: false })
    expect(progress('running', false)).toMatchObject({ at: 4, done: true })
  })

  it('stops at an error', () => {
    expect(progress('error', true)).toMatchObject({ failed: true, done: false })
  })

  it('waits for a repository’s setup steps before Ready, and stops where one failed', () => {
    const setup = (state: 'pending' | 'running' | 'done' | 'failed' | 'undone') => ({ state, step: 1, steps: 2 })
    expect(progress('cloning', true, setup('pending'))).toEqual({ steps: ['Queued', 'Creating', 'Starting', 'Configuring', 'Cloning', 'Setting up', 'Ready'], at: 4, done: false, failed: false })
    expect(progress('running', true, setup('running'))).toMatchObject({ at: 5, done: false, failed: false })
    expect(progress('running', true, setup('failed'))).toMatchObject({ at: 5, done: false, failed: true })
    expect(progress('running', true, setup('done'))).toMatchObject({ at: 6, done: true, failed: false })
    expect(progress('running', true, { state: 'done', step: 0, steps: 0 }).steps).not.toContain('Setting up')
  })
})

describe('changedSettings', () => {
  const defs = [def({ key: 'igloos.cores', label: 'Cores', restart: 'igloo' }), def({ key: 'igloos.idle_stop_minutes', label: 'Idle stop' }), def({ key: 'features.docker', label: 'Docker', restart: 'igloo' })]
  it('lists what changed, and which of it waits for a restart', () => {
    const got = changedSettings(defs, { 'igloos.cores': 2, 'igloos.idle_stop_minutes': 30, 'features.docker': false }, { 'igloos.cores': 4, 'igloos.idle_stop_minutes': 60, 'features.docker': false })
    expect(got).toEqual({ changed: ['Cores', 'Idle stop'], restart: ['Cores'] })
  })
  it('sees nothing when lists hold the same items', () => {
    expect(changedSettings([def({ key: 'x', label: 'X', restart: 'igloo' })], { x: ['a', 'b'] }, { x: ['a', 'b'] })).toEqual({ changed: [], restart: [] })
  })
})

describe('withShippedApps', () => {
  it('keeps only the apps the template ships, in their order', () => {
    expect(withShippedApps({ 'workspace.apps': ['rstudio', 'vscode', 'jupyterlab'], x: 1 }, ['vscode', 'jupyterlab'])).toEqual({
      'workspace.apps': ['vscode', 'jupyterlab'],
      x: 1,
    })
  })
  it('leaves settings alone without a template or an app list', () => {
    const s = { 'workspace.apps': ['rstudio'] }
    expect(withShippedApps(s, undefined)).toBe(s)
    expect(withShippedApps({ x: 1 }, ['vscode'])).toEqual({ x: 1 })
  })
})

describe('ruledName', () => {
  it('previews the rule with the repository as {name}', () => {
    expect(ruledName('ig', 'firm/Risk_Models')).toEqual({ rule: 'ig', name: 'risk-models', project: 'risk-models' })
    expect(ruledName('ig', '', 'Risk Lab')).toEqual({ rule: 'ig', name: 'workspace', project: 'Risk Lab' })
  })
})

describe('startOfProject', () => {
  it('clones the new project’s repositories, or starts blank', () => {
    expect(startOfProject([{ provider: 'github', full_name: 'firm/lab' }], 10)).toEqual({ from: 'clone', rows: [{ id: 0, provider: 'github', repo: 'firm/lab' }] })
    expect(startOfProject([], 10)).toEqual({ from: 'blank', rows: [] })
  })
})

describe('cloneProgress', () => {
  it('reads the count only from a clone detail', () => {
    expect(cloneProgress('Cloning firm/app (42%)')).toBe(42)
    expect(cloneProgress('Cloning firm/app (999%)')).toBe(100)
    expect(cloneProgress('Cloning firm/app')).toBeUndefined()
    expect(cloneProgress('Copying the template (42%)')).toBeUndefined()
    expect(cloneProgress(undefined)).toBeUndefined()
  })
})

describe('startTemplate', () => {
  it('takes the suggestion only when it may be used', () => {
    const usable = [{ id: 'base' }, { id: 'data-science' }]
    expect(startTemplate(usable, 'data-science')).toBe('data-science')
    expect(startTemplate(usable, 'gpu')).toBe('base')
    expect(startTemplate(usable)).toBe('base')
    expect(startTemplate([], 'base')).toBe('')
  })
})

it('a language has its default until a version is picked that this kind of igloo is offered', () => {
  const offers = [
    { lang: 'python', default: '3.12.8', versions: [{ version: '3.13.1', status: 'supported' as const }, { version: '3.12.8', status: 'current' as const }] },
    { lang: 'node', versions: [{ version: '22.12.0', status: 'current' as const }] },
  ]
  expect(pickedVersions(offers, {})).toEqual({ python: '3.12.8', node: '' })
  expect(pickedVersions(offers, { python: '3.13.1', node: '20.18.1' })).toEqual({ python: '3.13.1', node: '' })
  expect(pickedVersions(offers, { python: '', node: '22.12.0', ruff: '0.8.4' })).toEqual({ python: '', node: '22.12.0' })
})

describe('rstudioWithoutR', () => {
  it('warns only when RStudio is picked, shipped and no R is offered', () => {
    expect(rstudioWithoutR(['rstudio'], ['vscode', 'rstudio'], [{ lang: 'python' }])).toBe(true)
    expect(rstudioWithoutR(['rstudio'], ['rstudio'], [{ lang: 'r' }])).toBe(false)
    expect(rstudioWithoutR(['rstudio'], ['vscode'], [])).toBe(false)
    expect(rstudioWithoutR(['vscode'], undefined, [])).toBe(false)
  })
})

it('a quick start picks its template and app', () => {
  const templates = [{ id: 'base', for_analysts: false }, { id: 'python-data', for_analysts: true }]
  expect(quickStart('notebook', templates, ['vscode', 'jupyterlab'])).toEqual({ template: 'python-data', app: 'jupyterlab' })
  expect(quickStart('code', templates, ['jupyterlab'])).toEqual({ template: 'base', app: undefined })
  expect(quickStart(undefined, templates, [])).toEqual({})
})
