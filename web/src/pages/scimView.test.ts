import { createHash } from 'node:crypto'
import { expect, it } from 'vitest'
import type { ScimDirectory, ScimToken } from '../api/client'
import { networks, newScimToken, roomForToken, scimNext, tokenState } from './scimView'

const now = new Date('2026-12-24T12:00:00Z')
const token = (expires_at: string): ScimToken => ({ id: expires_at, label: 'Okta', addresses: [], created_at: '2026-12-01T00:00:00Z', created_by: 'Alice', expires_at })
const good = token('2027-12-01T00:00:00Z')
const over = token('2026-12-24T11:59:59Z')
const directory: ScimDirectory = {
  address: 'https://iglu.example/scim/v2',
  on: true,
  issuer: 'https://firm.okta.example',
  last_request_at: '2026-12-24T11:00:00Z',
  silent: false,
  people: 3,
  inactive: 0,
  bound: 1,
  without_record: 0,
  groups: 2,
  errors: [],
  tokens: [good],
  tokens_max: 2,
}

it('makes a token that nobody can guess and sends only its hash', async () => {
  const [a, b] = await Promise.all([newScimToken(), newScimToken()])
  expect(a.token).toMatch(/^iglu_scim_[0-9a-f]{64}$/)
  expect(a.token).not.toBe(b.token)
  expect(a.sha256).toBe(createHash('sha256').update(a.token).digest('hex'))
})

it('reads networks however they are typed', () => {
  expect(networks(' 203.0.113.0/24,\n198.51.100.7  2001:db8::/32 ')).toEqual(['203.0.113.0/24', '198.51.100.7', '2001:db8::/32'])
  expect(networks(' \n')).toEqual([])
})

it('says when a token needs replacing', () => {
  expect(tokenState(good, now)).toEqual({ text: 'Good', tone: 'success' })
  expect(tokenState(token('2027-01-10T12:00:00Z'), now)).toEqual({ text: 'Ends in 17 days', tone: 'danger' })
  expect(tokenState(token('2026-12-25T13:00:00Z'), now).text).toBe('Ends in 1 day')
  expect(tokenState(token('2026-12-24T13:00:00Z'), now).text).toBe('Ends within a day')
  expect(tokenState(over, now)).toEqual({ text: 'Expired', tone: 'neutral' })
})

it('counts only the tokens that are good', () => {
  expect(roomForToken({ ...directory, tokens: [good, over] }, now)).toBe(true)
  expect(roomForToken({ ...directory, tokens: [good, token('2027-02-01T00:00:00Z')] }, now)).toBe(false)
})

it('names the one thing to do next', () => {
  expect(scimNext(directory, now)).toBe('')
  expect(scimNext({ ...directory, issuer: '', on: false }, now)).toContain('issuer')
  expect(scimNext({ ...directory, on: false }, now)).toContain('Turn on')
  expect(scimNext({ ...directory, tokens: [over] }, now)).toContain('Make a token')
  expect(scimNext({ ...directory, last_request_at: undefined }, now)).toContain('Nothing has arrived')
})
