import { describe, expect, it } from 'vitest'
import {
  agoing,
  cleanedText,
  madeBy,
  nextSaves,
  packageText,
  problemField,
  publishWord,
  statusesFor,
  waitingFor,
  type TeamTemplateVersion,
  type TemplatePublish,
} from './teamTemplateView'

const publish = (over: Partial<TemplatePublish> = {}): TemplatePublish => ({
  id: 'p1',
  template: 'team-quant-base-1a2b',
  name: 'quant-base',
  description: '',
  note: '',
  next_version: false,
  status: 'waiting',
  status_at: '2026-12-23T08:00:00Z',
  created_at: '2026-12-23T07:00:00Z',
  author: 'Dave Diaz',
  igloo: 'risk-model',
  keep_work: false,
  based_on: 'python-data 2026.12.1',
  group: 'Quants',
  groups: [
    { name: 'Quants', decision: 'approved', decided_by: 'Alice Adams', owners: 1 },
    { name: 'Rates', decision: 'none', owners: 2 },
  ],
  may_decide: false,
  may_withdraw: true,
  ...over,
})

const version = (over: Partial<TeamTemplateVersion> = {}): TeamTemplateVersion => ({
  version: '2',
  status: 'current',
  built_at: '2026-12-23T08:00:00Z',
  origin: { group: 'Quants', author: 'Dave Diaz', based_on: 'python-data 2026.12.1', min_disk_gb: 20 },
  base_blocked: false,
  igloos: 0,
  ...over,
})

describe('a publishing', () => {
  it('goes on until it is answered', () => {
    expect(agoing('scanning')).toBe(true)
    expect(agoing('waiting')).toBe(true)
    expect(agoing('published')).toBe(false)
    expect(agoing('failed')).toBe(false)
  })

  it('says what it does now', () => {
    expect(publishWord.cleaning.word).toBe('Removing personal files')
    expect(publishWord.denied.tone).toBe('danger')
  })

  it('names the groups that have not answered', () => {
    expect(waitingFor(publish())).toBe('Waits for an owner of Rates.')
    expect(waitingFor(publish({ groups: [{ name: 'Quants', decision: 'none', owners: 1 }, { name: 'Rates', decision: 'none', owners: 1 }] }))).toBe('Waits for an owner of Quants and of Rates.')
  })

  it('says that an admin answers for a group that only its author owns', () => {
    expect(waitingFor(publish({ groups: [{ name: 'Rates', decision: 'none', owners: 0 }] }))).toBe('Waits for an admin, because nobody else owns Rates.')
    expect(waitingFor(publish({ groups: [{ name: 'Quants', decision: 'none', owners: 1 }, { name: 'Rates', decision: 'none', owners: 0 }] }))).toBe(
      'Waits for an owner of Quants. Waits for an admin, because nobody else owns Rates.',
    )
    expect(waitingFor(publish({ status: 'scanning' }))).toBe('')
  })
})

describe('what an approver reads', () => {
  it('counts what was removed, without names', () => {
    expect(cleanedText({ kind: 'history', files: 3, bytes: 2048 })).toBe('Shell and program history: 3 files, 2 KB')
    expect(cleanedText({ kind: 'ssh', files: 1, bytes: 400 })).toBe('SSH keys and settings: 1 file, 400 B')
  })

  it('says what became of a package', () => {
    expect(packageText({ from: 'python', name: 'numpy', was: '1.26', now: '2.1' })).toBe('numpy 1.26 is now 2.1')
    expect(packageText({ from: 'apt', name: 'gcc', now: '14' })).toBe('gcc 14 added')
    expect(packageText({ from: 'apt', name: 'nano', was: '7' })).toBe('nano 7 removed')
  })
})

describe('a version', () => {
  it('says who made it of what', () => {
    expect(madeBy(version().origin)).toBe('Made by Dave Diaz in Quants, based on python-data 2026.12.1')
    expect(madeBy({ ...version().origin, author: '', group: '' })).toBe('Based on python-data 2026.12.1')
    expect(madeBy({ ...version().origin, author: '' })).toBe('Made in Quants, based on python-data 2026.12.1')
  })

  it('offers a group owner only the statuses they may set', () => {
    expect(statusesFor(version())).toEqual(['deprecated', 'blocked'])
    expect(statusesFor(version({ status: 'deprecated' }))).toEqual(['current', 'blocked'])
    expect(statusesFor(version({ status: 'deprecated', base_blocked: true }))).toEqual(['blocked'])
    expect(statusesFor(version({ status: 'blocked' }))).toEqual([])
  })
})

describe('saving an igloo', () => {
  it('offers a new template and a next version of each there is', () => {
    expect(nextSaves([{ id: 't1', name: 'quant-base', group: 'Quants', groups: ['Quants', 'Rates'], version: '2' }])).toEqual([
      { value: '', label: 'A new team template' },
      { value: 't1', label: 'The next version of quant-base of Quants, now at 2' },
    ])
  })

  it('puts a problem at the field it is about', () => {
    expect(problemField('name_taken')).toBe('name')
    expect(problemField('bad_name')).toBe('name')
    expect(problemField('group')).toBe('groups')
    expect(problemField('template_limit')).toBe('other')
  })
})
