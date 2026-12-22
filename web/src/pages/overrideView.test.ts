import { describe, expect, it } from 'vitest'
import type { SettingDefinition } from '../api/client'
import { keptOverride, overrideBody } from './overrideView'
import { dayOf, endOfDay } from '../time'

describe('override dates', () => {
  it('ends at the last second of the local day', () => {
    const end = new Date(endOfDay('2027-01-31')!)
    expect([end.getFullYear(), end.getMonth(), end.getDate(), end.getHours(), end.getMinutes()]).toEqual([2027, 0, 31, 23, 59])
  })
  it('shows a moment as its local day, and nothing as no day', () => {
    expect(dayOf(endOfDay('2027-03-05'))).toBe('2027-03-05')
    expect(dayOf(undefined)).toBe('')
    expect(dayOf(null)).toBe('')
  })
})

describe('overrideBody', () => {
  const draft = { user: 'u', reason: 'Training', ends: '', fields: { 'igloos.cores': 16 } }
  it('sends no end when there is none', () => {
    expect(overrideBody(draft, 0)).toEqual({ version: 0, reason: 'Training', fields: { 'igloos.cores': 16 } })
  })
  it('sends the end of the chosen day', () => {
    expect(overrideBody({ ...draft, ends: '2027-01-31' }, 2)).toMatchObject({ version: 2, expires_at: endOfDay('2027-01-31') })
  })
})

describe('keptOverride', () => {
  const defs = [{ key: 'igloos.cores' }] as SettingDefinition[]
  it('keeps a well-formed draft and drops unknown fields', () => {
    expect(keptOverride({ user: 'u', reason: 'r', ends: '2027-01-31', fields: { 'igloos.cores': 4, 'x.y': 1 } }, defs)).toEqual({
      user: 'u',
      reason: 'r',
      ends: '2027-01-31',
      fields: { 'igloos.cores': 4 },
    })
  })
  it('refuses anything else', () => {
    expect(keptOverride(undefined, defs)).toBeUndefined()
    expect(keptOverride({ user: 'u', reason: 'r', ends: 'soon', fields: {} }, defs)).toBeUndefined()
    expect(keptOverride({ user: 1, reason: 'r', ends: '', fields: {} }, defs)).toBeUndefined()
  })
})
