import { describe, expect, it } from 'vitest'
import type { AccessRequest, Me, SettingDefinition } from '../api/client'
import { daysWords, decidesRequests, isDecision, locked, requestState, seesRequests } from './accessView'

const def = (type: SettingDefinition['type'], more: Partial<SettingDefinition> = {}) => ({ key: 'k', label: 'K', type, ...more }) as SettingDefinition

describe('locked', () => {
  it('is a feature that is off, the lowest choice, nothing allowed or none of a number', () => {
    expect(locked(def('bool'), false)).toBe(true)
    expect(locked(def('bool'), true)).toBe(false)
    expect(locked(def('enum', { allowed: ['none', 'shared'] }), 'none')).toBe(true)
    expect(locked(def('enum', { allowed: ['none', 'shared'] }), 'shared')).toBe(false)
    expect(locked(def('list'), [])).toBe(true)
    expect(locked(def('list'), ['pypi'])).toBe(false)
    expect(locked(def('int'), 0)).toBe(true)
    expect(locked(def('int'), 2)).toBe(false)
  })
  it('is not where nothing means no limit', () => {
    expect(locked(def('int', { zero_is_unlimited: true }), 0)).toBe(false)
    expect(locked(def('list', { empty_means_all: true }), [])).toBe(false)
    expect(locked(def('object'), {})).toBe(false)
  })
})

describe('requestState', () => {
  const r = (more: Partial<AccessRequest>) => ({ status: 'pending', ...more }) as AccessRequest
  const now = new Date('2027-01-10T12:00:00Z')
  it('names where a request stands', () => {
    expect(requestState(r({}), now)).toEqual({ tone: 'info', word: 'Waiting for a decision' })
    expect(requestState(r({ status: 'approved', grant_expires_at: '2027-01-12T12:00:00Z' }), now)).toEqual({ tone: 'running', word: 'Approved' })
    expect(requestState(r({ status: 'approved', grant_expires_at: '2027-01-09T12:00:00Z' }), now)).toEqual({ tone: 'neutral', word: 'Ended' })
    expect(requestState(r({ status: 'denied' }), now)).toEqual({ tone: 'danger', word: 'Denied' })
    expect(requestState(r({ status: 'withdrawn' }), now)).toEqual({ tone: 'neutral', word: 'Withdrawn' })
  })
})

describe('daysWords', () => {
  it('counts days', () => {
    expect(daysWords(1)).toBe('1 day')
    expect(daysWords(30)).toBe('30 days')
  })
})

describe('decidesRequests', () => {
  const me = (more: Partial<Me>) => ({ permissions: [], owns_groups: false, ...more }) as Me
  it('is a group owner or a holder of access_requests.decide', () => {
    expect(decidesRequests(me({}))).toBe(false)
    expect(decidesRequests(me({ owns_groups: true }))).toBe(true)
    expect(decidesRequests(me({ permissions: ['access_requests.decide'] }))).toBe(true)
    expect(decidesRequests(me({ permissions: ['users.read'] }))).toBe(false)
  })
  it('opens the Requests page to anyone with a data request open', () => {
    expect(seesRequests(me({ data_requests: 0 }))).toBe(false)
    expect(seesRequests(me({ data_requests: 1 }))).toBe(true)
  })
})

describe('isDecision', () => {
  it('keeps a well-formed decision kept across a sign-in', () => {
    expect(isDecision({ id: 'r', approve: true, note: '' })).toBe(true)
    expect(isDecision({ id: 'r', approve: 'yes', note: '' })).toBe(false)
    expect(isDecision(undefined)).toBe(false)
  })
})
