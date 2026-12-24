import { describe, expect, it } from 'vitest'
import { askable, attachable, askBody, cardFacts, modeStrength, waitsForRestart, contextLines, ruleLines, kindOf, lockedBy, modeText, neverIn, notesOf, optionFor, statusTone, unmetBy, viaText, type Attachment, type MySource, testLine, mountLine } from './iglooDataView'

const source = (slug: string, more: Partial<MySource> = {}): MySource => ({
  slug, name: slug, description: '', type: 'postgres', environment: 'uat', classification: 'internal', owners: [], tags: [], docs_url: '', options: [], needs_microsoft: false, ...more,
})
const option = (mode: 'read' | 'read_write', requires_approval: 'none' | 'owner' = 'none') => ({
  mode, auth_mode: 'service' as const, requires_approval, max_grant_days: 0, auto_attach: false, subpaths: [], rule: { policy: 'Dev', version: 1 }, applied: [], conditions: [],
})

describe('attachable', () => {
  it('offers sources a rule lets you attach now, or a grant covers, and not those already attached', () => {
    const grant = { id: 'g', source: 'c', mode: 'read' as const, auth_mode: 'user_password' as const, subpaths: [], approved_at: '', expires_at: '' }
    const got = attachable(
      [
        source('a', { options: [option('read'), option('read_write')] }),
        source('b', { options: [option('read', 'owner')] }),
        source('c', { options: [option('read', 'owner')], grant }),
        source('d', { options: [option('read')] }),
        source('e'),
      ],
      ['d'],
    )
    expect(got).toEqual([
      { slug: 'a', name: 'a', modes: ['read_write', 'read'] },
      { slug: 'c', name: 'c', modes: ['read'] },
    ])
  })
})

describe('words', () => {
  const a = { via: 'rule', rule: { policy: 'Analyst-Notebook', version: 3 }, status: 'attached' } as Attachment
  it('says where an attachment comes from', () => {
    expect(viaText(a)).toBe('From Analyst-Notebook')
    expect(viaText({ ...a, via: 'request', expires_at: '2027-01-31T00:00:00Z' }, () => '31 Jan 2027')).toBe('Approved request, until 31 Jan 2027')
    expect(viaText({ ...a, via: 'owner_grant', expires_at: '2027-01-31T00:00:00Z' }, () => '31 Jan 2027')).toBe('Granted by an owner, until 31 Jan 2027')
  })
  it('names modes and marks anything not attached', () => {
    expect(modeText('read')).toBe('Read')
    expect(modeText('read_write')).toBe('Read and write')
    expect(statusTone('attached')).toBe('running')
    expect(statusTone('outside_hours')).toBe('neutral')
    expect(statusTone('blocked')).toBe('danger')
  })
})

describe('the dialog’s data', () => {
  const opt = (more: object = {}) => ({ ...option('read'), ...more })
  it('groups sources the way people look for them', () => {
    expect(['smb', 'nfs', 'mssql', 'snowflake', 's3', 'adls', 'http_api'].map((t) => kindOf(t as MySource['type']))).toEqual(['Drives', 'Drives', 'Databases', 'Databases', 'Storage', 'Storage', 'APIs'])
  })
  it('offers asking only where approval is needed and nothing is granted or asked yet', () => {
    expect(askable(source('a', { options: [option('read', 'owner'), option('read')] }))).toEqual(['read'])
    expect(askable(source('a', { options: [option('read', 'owner')], pending_request: 'r' }))).toEqual([])
    expect(askable(source('a', { options: [option('read')] }))).toEqual([])
  })
  it('says which conditions the choices miss, and how to meet them', () => {
    const conditions = [{ network_modes: ['none', 'allowlist'] as ('none' | 'allowlist')[], max_file_download: 'approval' as const, require_command_audit: true, templates: ['python-data'] }]
    const of = { ...option('read'), conditions }
    const got = unmetBy(of, 'postgres', { template: 'base', kind: 'lxc', recorded: false, settings: { 'network.network_mode': 'open', 'features.file_download': 'on' } })
    expect(got.map((u) => u.text)).toEqual(['Needs the python-data template.', 'Needs network access: none or allowlist.', 'File download must be approval or stricter.', 'Needs command audit on.'])
    expect(got.map((u) => u.fix?.value)).toEqual([undefined, 'none', 'approval', 'commands'])
    const made = { template: 'python-data', kind: 'lxc' as const, recorded: true, settings: { 'network.network_mode': 'allowlist', 'features.file_download': 'off' } }
    expect(unmetBy(of, 'postgres', made)).toEqual([])
    expect(unmetBy(of, 'postgres', { ...made, kind: 'vm_windows', recorded: false }).map((u) => u.fix)).toEqual([{ key: 'audit.session_recording', value: 'on', label: 'Record the desktop' }])
    expect(optionFor(source('a', { options: [opt({ requires_approval: 'owner' }), opt()] }), 'read')?.requires_approval).toBe('none')
  })
  it('keeps shared accounts away from the administrators of a virtual machine', () => {
    const admin = { template: 'windows-11', kind: 'vm_windows' as const, recorded: true, settings: { 'features.sudo': true } }
    expect(unmetBy(option('read'), 'postgres', admin).map((u) => u.fix)).toEqual([{ key: 'features.sudo', value: false, label: 'Turn off administrator rights' }])
    expect(unmetBy({ ...option('read'), auth_mode: 'entra_token' }, 'postgres', admin)).toEqual([])
    expect(unmetBy(option('read'), 'postgres', { ...admin, settings: {} })).toEqual([])
    // In Linux only for a drive: the igloo is given the password of any other source.
    expect(unmetBy(option('read'), 'postgres', { ...admin, kind: 'vm_linux' })).toEqual([])
    expect(unmetBy(option('read'), 'smb', { ...admin, kind: 'vm_linux' })).toHaveLength(1)
    expect(unmetBy({ ...option('read'), auth_mode: 'user_password' }, 'smb', { ...admin, kind: 'vm_linux' })).toEqual([])
  })
  it('keeps a shared account that may open some folders only out of Windows', () => {
    const some = { ...option('read'), subpaths: ['\\Quant'] }
    const windows = { template: 'windows-11', kind: 'vm_windows' as const, recorded: true, settings: {} }
    expect(unmetBy(some, 'postgres', windows)).toHaveLength(1)
    expect(unmetBy({ ...some, auth_mode: 'user_password' }, 'postgres', windows)).toEqual([])
    expect(unmetBy(some, 'postgres', { ...windows, kind: 'lxc' })).toEqual([])
  })
  it('says which drives a kind of igloo cannot have', () => {
    expect(['smb', 'nfs', 'postgres'].map((t) => !!neverIn(t as MySource['type'], 'lxc'))).toEqual([false, false, false])
    expect(['smb', 'nfs', 'postgres'].map((t) => !!neverIn(t as MySource['type'], 'vm_linux'))).toEqual([false, true, false])
    expect(['smb', 'nfs', 'postgres'].map((t) => !!neverIn(t as MySource['type'], 'vm_windows'))).toEqual([false, true, false])
  })
  it('says the conditions it cannot check', () => {
    expect(notesOf([{ hours: 'Mon-Fri 07:00-20:00', max_attached_igloos: 1 }])).toEqual(['Usable only Mon-Fri 07:00-20:00.', 'On at most 1 of your igloos at once.'])
    const tutorials = [{ id: 'handling-firm-data', title: 'Handling firm data in Iglu', passed: false }, { id: 'welcome', title: 'Welcome tour', passed: true }]
    expect(lockedBy([{ require_tutorials: ['handling-firm-data', 'welcome'] }, { require_tutorials: ['handling-firm-data', 'gone'] }], tutorials)).toEqual([
      tutorials[0],
      { id: 'gone', title: 'gone', passed: false },
    ])
  })
  it('says on a card what the source is, who owns it and how it signs in', () => {
    const s = source('a', { classification: 'confidential', owners: [{ id: '1', name: 'Olga Owen' }, { id: '2', name: 'Sam Lee' }], options: [option('read')] })
    expect(cardFacts(s, s.options[0])).toEqual(['PostgreSQL', 'confidential', 'Owners: Olga Owen, Sam Lee', 'Service account'])
    expect(cardFacts(source('b'))).toEqual(['PostgreSQL', 'internal'])
  })
  it('picks the widest rule the igloo meets, and says which and what limits it', () => {
    const desk = { ...option('read'), rule: { policy: 'Desk', version: 2 }, conditions: [{ templates: ['python-data'] }] }
    const firm = { ...option('read'), rule: { policy: 'Quant', group: 'Quant Research', version: 3 }, applied: ['Firm limits the mode to read'] }
    const s = source('a', { options: [desk, firm] })
    expect(optionFor(s, 'read', (o) => unmetBy(o, s.type, { template: 'base', kind: 'lxc', recorded: false, settings: {} }).length === 0)).toBe(firm)
    expect(optionFor(s, 'read', () => false)).toBe(desk)
    expect(ruleLines(firm)).toEqual(['From Quant (group Quant Research, version 3)', 'Firm limits the mode to read'])
    expect(ruleLines(desk)).toEqual(['From Desk (version 2)'])
  })
  it('asks for narrower folders of a drive only, and names the igloos', () => {
    const ask = { mode: 'read' as const, justification: ' Month end ', days: 7, folders: '\\q4\n\n \\q3 ', igloos: ['i1'] }
    expect(askBody(source('d', { type: 'smb' }), ask)).toEqual({ source: 'd', mode: 'read', justification: 'Month end', days: 7, igloos: ['i1'], subpaths: ['\\q4', '\\q3'] })
    expect(askBody(source('p'), ask)).not.toHaveProperty('subpaths')
  })
  it('tells an approver the requester’s groups, the igloos’ settings and the conditions', () => {
    const got = contextLines({
      groups: ['Traders'],
      igloos: [{ name: 'work', network_mode: 'open', file_download: 'on', command_audit: false }],
      conditions: [{}, { network_modes: ['none'], max_file_download: 'off', require_command_audit: true, hours: 'Mon-Fri 07:00-20:00' }],
    })
    expect(got).toEqual([
      'Their groups: Traders.',
      'Igloo work: network access open, file download on, command audit off.',
      'Will apply: network access none; file download off or stricter; command audit on; only Mon-Fri 07:00-20:00.',
    ])
    expect(contextLines({ groups: [], igloos: [], conditions: [{}] })).toEqual(['Their groups: none.', 'Will apply: no conditions.'])
  })
  it('offers a restart for a drive that only a restart brings', () => {
    const a = { source: 'd', status: 'attached', reason: 'It appears in /mnt/drives when the igloo next starts.' } as Attachment
    expect(waitsForRestart(a, [], '', 'lxc')).toBe(true)
    expect(waitsForRestart({ ...a, reason: '' }, [], '', 'lxc')).toBe(false)
    // Just attached: the server has not said so yet.
    expect(waitsForRestart({ ...a, reason: '' }, [source('d', { type: 'nfs' })], 'd', 'lxc')).toBe(true)
    expect(waitsForRestart({ ...a, reason: '' }, [source('d')], 'd', 'lxc')).toBe(false)
    // A virtual machine connects its drives itself, at once.
    expect(waitsForRestart({ ...a, reason: '' }, [source('d', { type: 'smb' })], 'd', 'vm_linux')).toBe(false)
    expect(waitsForRestart({ ...a, reason: '' }, [source('d', { type: 'smb' })], 'd', 'vm_windows')).toBe(false)
  })
  it('labels read access as enforced or advisory', () => {
    const hard = 'Read only is enforced.'
    const advisory = 'Advisory: your own permissions in the source decide what you can do.'
    expect(modeStrength('smb', 'user_password', 'read')).toBe(hard)
    expect(modeStrength('postgres', 'service', 'read')).toBe(hard)
    expect(modeStrength('s3', 'service', 'read')).toBe(hard)
    expect(modeStrength('adls', 'entra_token', 'read')).toBe(hard)
    expect(modeStrength('mssql', 'entra_token', 'read')).toBe(advisory)
    expect(modeStrength('postgres', 'user_password', 'read_write')).toBe(advisory)
    expect(modeStrength('http_api', 'anonymous', 'read')).toBe(advisory)
    expect(modeStrength('postgres', 'service', 'read_write')).toBeNull()
    expect(modeStrength('smb', 'user_password', 'read_write')).toBeNull()
    expect(modeStrength('smb', 'user_password', 'read', 'vm_windows')).toBe('Advisory: the account it signs in with decides what you can do.')
    expect(modeStrength('smb', 'user_password', 'read_write', 'vm_windows')).toBeNull()
    expect(modeStrength('smb', 'user_password', 'read', 'vm_linux')).toBe('Advisory: the account it signs in with decides what you can do.')
    expect(modeStrength('smb', 'service', 'read', 'vm_linux')).toBe(hard)
  })
})

describe('testLine', () => {
  it('says what was tried, or why it failed', () => {
    expect(testLine({ ok: true, check: 'SELECT 1', detail: '', latency_ms: 12 })).toBe('Works: SELECT 1 in 12 ms.')
    expect(testLine({ ok: false, check: '', detail: 'Login failed', latency_ms: 3 })).toBe('Failed: Login failed')
  })
})

describe('mountLine', () => {
  const drive = (free_bytes?: number, type = 'smb') => ({ type, source: 'research', free_bytes }) as Attachment
  it('shows a drive where it is, with what is free on it', () => {
    expect(mountLine(drive(1.5e12), 'vm_windows')).toBe('A drive in File Explorer. The igloo’s data/README.md has its letter.')
    expect(mountLine(drive(5, 'postgres'), 'vm_windows')).toBe('')
    expect(mountLine(drive(1.5e12))).toBe('/mnt/drives/research · 1.5 TB free')
    expect(mountLine(drive(0))).toBe('/mnt/drives/research · full')
    expect(mountLine(drive(undefined, 'nfs'))).toBe('/mnt/drives/research')
    expect(mountLine(drive(5, 'postgres'))).toBe('')
  })
})
