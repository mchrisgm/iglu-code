import { describe, expect, it } from 'vitest'
import { changesOf, offerLine, repoWord, settingLine, stopText, type TransferCheck, type TransferOffer } from './iglooTransferView'

const check = (over: Partial<TransferCheck> = {}): TransferCheck => ({
  ok: true,
  name: 'alpha',
  repos: [],
  repos_required: false,
  settings: [],
  data: [],
  data_hidden: 0,
  jobs: 0,
  sites: 0,
  program_points: 0,
  ...over,
})

const dave = { id: 'd', name: 'Dave Diaz' }
const zoe = { id: 'z', name: 'Zoe Zhang' }
const carol = { id: 'c', name: 'Carol Clark' }
const offer = (over: Partial<TransferOffer> = {}): TransferOffer => ({
  id: 'o',
  igloo_id: 'i',
  igloo_name: 'alpha',
  from: dave,
  to: zoe,
  by: dave,
  message: '',
  status: 'open',
  created_at: '2026-12-20T10:00:00Z',
  expires_at: '2026-12-27T10:00:00Z',
  may_withdraw: false,
  ...over,
})

describe('stopText', () => {
  it('gives the server’s words to the owner and speaks to the recipient', () => {
    const full = check({ ok: false, code: 'igloo_limit', why: 'The recipient has as many igloos as they may: 4.' })
    expect(stopText(full, false)).toBe('The recipient has as many igloos as they may: 4.')
    expect(stopText(full, true)).toBe('You have as many igloos as you may. Delete one first, or ask for more under My access.')
  })

  it('falls back to the server’s words for a reason that is about neither', () => {
    const team = check({ ok: false, code: 'team_full', why: 'Developers has no room for this igloo.' })
    expect(stopText(team, true)).toBe('Developers has no room for this igloo.')
  })
})

describe('changesOf', () => {
  it('says nothing about what stays the same', () => {
    expect(changesOf(check(), 'alpha', 'Zoe Zhang')).toEqual([])
  })

  it('names what does not go along, for either side', () => {
    const c = check({ name: 'alpha-2', data: ['trades', 'prices'], data_hidden: 1, jobs: 2, sites: 1, program_points: 2 })
    expect(changesOf(c, 'alpha', 'Zoe Zhang')).toEqual([
      'Its name becomes alpha-2, as Zoe Zhang has another alpha.',
      'Its data sources are detached: trades, prices, and 1 you can’t see.',
      'Its 2 jobs are deleted.',
      'Its hosted site is taken offline.',
      '2 save points with running programs are deleted, as they hold its owner’s secrets.',
    ])
    expect(changesOf(c, 'alpha', undefined)[0]).toBe('Its name becomes alpha-2, as you have another alpha.')
  })

  it('counts data sources when none of them can be named', () => {
    expect(changesOf(check({ data_hidden: 2 }), 'alpha', undefined)).toEqual(['Its data sources are detached: 2 you can’t see.'])
  })
})

describe('settingLine', () => {
  it('reads as what it becomes', () => {
    expect(settingLine({ key: 'igloos.cores', label: 'CPU cores', unit: '', before: 16, after: 4 })).toBe('4 instead of 16')
    expect(settingLine({ key: 'igloos.docker', label: 'Docker', unit: '', before: true, after: false })).toBe('Off instead of On')
    expect(settingLine({ key: 'igloos.memory_mb', label: 'Memory', unit: 'MB', before: 8192, after: 4096 })).toBe('4096 MB instead of 8192 MB')
  })

  it('does not call an unset value a value', () => {
    expect(settingLine({ key: 'x', label: 'X', unit: '', before: undefined, after: 4 })).toBe('4 instead of Not set')
  })
})

describe('repoWord', () => {
  it('says what someone can do with a repository', () => {
    expect(repoWord('yes')).toEqual({ word: 'Has access', tone: 'success' })
    expect(repoWord('no')).toEqual({ word: 'No access', tone: 'danger' })
    expect(repoWord('unknown')).toEqual({ word: 'Not known', tone: 'info' })
  })
})

describe('offerLine', () => {
  it('tells each side what the offer is', () => {
    expect(offerLine(offer(), 'z')).toBe('Dave Diaz offers you the igloo alpha.')
    expect(offerLine(offer(), 'd')).toBe('You offered alpha to Zoe Zhang.')
  })

  it('names the owner and the admin when an admin made it', () => {
    const by = offer({ by: carol })
    expect(offerLine(by, 'z')).toBe('Carol Clark offers you Dave Diaz’s igloo alpha.')
    expect(offerLine(by, 'd')).toBe('Carol Clark offered your igloo alpha to Zoe Zhang.')
    expect(offerLine(by, 'c')).toBe('You offered Dave Diaz’s igloo alpha to Zoe Zhang.')
  })

  it('says how an offer ended', () => {
    expect(offerLine(offer({ status: 'handing_over' }), 'z')).toBe('alpha is on its way to you.')
    expect(offerLine(offer({ status: 'handing_over' }), 'd')).toBe('alpha is on its way to Zoe Zhang.')
    expect(offerLine(offer({ status: 'accepted' }), 'z')).toBe('alpha is yours now.')
    expect(offerLine(offer({ status: 'accepted' }), 'd')).toBe('Zoe Zhang has alpha now.')
    expect(offerLine(offer({ status: 'declined' }), 'z')).toBe('You declined alpha.')
    expect(offerLine(offer({ status: 'declined' }), 'd')).toBe('Zoe Zhang declined alpha.')
    expect(offerLine(offer({ status: 'withdrawn' }), 'z')).toBe('The offer of alpha was withdrawn.')
    expect(offerLine(offer({ status: 'expired' }), 'z')).toBe('The offer of alpha ended without an answer.')
  })
})
