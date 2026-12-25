import { describe, expect, it } from 'vitest'
import type { PersonalSecret } from '../api/client'
import { bodyOf, deliveryText, draftOf, expiry, nameProblem, scopeText } from './mySecretView'

const secret: PersonalSecret = {
  id: 's1', name: 'OPENAI_KEY', description: 'My key', delivery: 'file', igloo_ids: ['i1', 'gone'],
  expires_at: '2027-01-15T23:59:59.000Z', created_at: '2026-12-01T00:00:00Z', rotated_at: '2026-12-01T00:00:00Z',
}
const now = new Date('2026-12-20T12:00:00Z')

describe('draftOf and bodyOf', () => {
  it('starts empty, as an environment variable for all igloos with no expiry', () => {
    expect(draftOf(undefined)).toEqual({ name: '', value: '', description: '', delivery: 'env', everywhere: true, igloos: [], expires: '' })
    expect(bodyOf(draftOf(undefined))).toEqual({ name: '', description: '', delivery: 'env', igloo_ids: null, expires_at: null })
  })
  it('copies a secret without a value, and sends a value only when one was typed', () => {
    const d = draftOf(secret)
    expect(d).toMatchObject({ name: 'OPENAI_KEY', value: '', delivery: 'file', everywhere: false, igloos: ['i1', 'gone'] })
    expect(bodyOf(d)).not.toHaveProperty('value')
    expect(bodyOf({ ...d, value: 'sk-1', name: ' openai_key ' })).toMatchObject({ value: 'sk-1', name: 'OPENAI_KEY', igloo_ids: ['i1', 'gone'] })
  })
  it('turns the expiry day into the end of that day, local time', () => {
    const at = bodyOf({ ...draftOf(undefined), expires: '2027-01-15' }).expires_at
    expect(new Date(at as string)).toEqual(new Date(2027, 0, 15, 23, 59, 59))
    expect(draftOf({ ...secret, expires_at: new Date(2027, 0, 15, 23, 59, 59).toISOString() }).expires).toBe('2027-01-15')
  })
})

describe('nameProblem', () => {
  it('asks for an env-var style name', () => {
    expect(nameProblem('MY_API_KEY')).toBeUndefined()
    expect(nameProblem('my_api_key')).toBeUndefined() // sent in capitals
    expect(nameProblem('A')).toMatch(/2 to 64/)
    expect(nameProblem('1KEY')).toMatch(/starting with a letter/)
    expect(nameProblem('MY-KEY')).toBeDefined()
  })
})

describe('expiry', () => {
  it('says whether a secret has expired, ends within 7 days, or neither', () => {
    expect(expiry({ ...secret, expires_at: '2026-12-19T00:00:00Z' }, now)).toBe('expired')
    expect(expiry({ ...secret, expires_at: '2026-12-26T00:00:00Z' }, now)).toBe('soon')
    expect(expiry(secret, now)).toBe('ok')
    expect(expiry({ ...secret, expires_at: null }, now)).toBe('ok')
  })
})

describe('scopeText and deliveryText', () => {
  it('names the igloos it reaches, skipping deleted ones', () => {
    const igloos = [{ id: 'i1', name: 'market-model' }]
    expect(scopeText({ ...secret, igloo_ids: null }, igloos)).toBe('All your igloos')
    expect(scopeText(secret, igloos)).toBe('market-model')
    expect(scopeText({ ...secret, igloo_ids: ['gone'] }, igloos)).toBe('No igloos you still have')
  })
  it('says where it lands', () => {
    const [linux, windows] = [{ workspace_kind: 'lxc' }, { workspace_kind: 'vm_windows' }]
    expect(deliveryText(secret, [])).toBe('File at /run/iglu/personal/OPENAI_KEY')
    expect(deliveryText(secret, [windows])).toBe('File at C:\\ProgramData\\Iglu\\run\\personal\\OPENAI_KEY')
    expect(deliveryText(secret, [linux, windows])).toBe('File at /run/iglu/personal/OPENAI_KEY, or C:\\ProgramData\\Iglu\\run\\personal\\OPENAI_KEY in a Windows igloo')
    expect(deliveryText({ ...secret, delivery: 'env' }, [])).toBe('Environment variable $OPENAI_KEY')
  })
})
