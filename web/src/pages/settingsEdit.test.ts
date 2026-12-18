import { describe, expect, it } from 'vitest'
import type { SettingDefinition, SettingValue } from '../api/client'
import { draftKey, hint, parse, restored, toInput, withCeiling, withChange } from './settingsEdit'

const def = (over: Partial<SettingDefinition>): SettingDefinition => ({
  key: 'admins.min_admins',
  label: 'Minimum number of admins',
  help: '',
  type: 'int',
  default: 2,
  min: 1,
  max: 20,
  category: 'admins_roles',
  subcategory: 'Admin accounts',
  scopes: ['global'],
  control: 'hard',
  restart: 'none',
  sensitive: false,
  four_eyes: true,
  has_ceiling: false,
  since: '0.1.0',
  ...over,
})
const text = def({ key: 'identity.entra_tenant_id', type: 'string', default: '', min: undefined, max: undefined })
const list = def({ key: 'identity.github_orgs', type: 'list', elem: 'string', default: [], min: undefined, max: undefined })
const choice = def({ key: 'identity.login_providers', type: 'list', elem: 'enum', allowed: ['microsoft', 'github'], default: ['microsoft', 'github'] })

describe('toInput', () => {
  it('turns a value into what its control holds', () => {
    expect(toInput(def({}), 3)).toBe('3')
    expect(toInput(def({ type: 'bool' }), true)).toBe(true)
    expect(toInput(list, ['acme', 'globex'])).toBe('acme, globex')
    expect(toInput(choice, ['github'])).toEqual(['github'])
    expect(toInput(text, 'abc')).toBe('abc')
    // A sensitive value never reaches the browser, so its box starts empty.
    expect(toInput(def({ type: 'string', sensitive: true }), undefined)).toBe('')
  })
})

describe('parse', () => {
  it('reads a whole number within the setting’s range', () => {
    expect(parse(def({}), ' 3 ')).toEqual({ value: 3 })
    expect(parse(def({}), '0')).toEqual({ problem: 'Enter a whole number from 1 to 20.' })
    expect(parse(def({}), '21')).toEqual({ problem: 'Enter a whole number from 1 to 20.' })
    expect(parse(def({}), '2.5')).toEqual({ problem: 'Enter a whole number from 1 to 20.' })
    expect(parse(def({}), '')).toEqual({ problem: 'Enter a whole number from 1 to 20.' })
    expect(parse(def({}), 'three')).toEqual({ problem: 'Enter a whole number from 1 to 20.' })
  })
  it('reads a number with decimals, with one bound or none', () => {
    expect(parse(def({ type: 'number', max: undefined }), '1.5')).toEqual({ value: 1.5 })
    expect(parse(def({ type: 'number', max: undefined }), '0.5')).toEqual({ problem: 'Enter a number of at least 1.' })
    expect(parse(def({ type: 'number', min: undefined }), '21')).toEqual({ problem: 'Enter a number of at most 20.' })
    expect(parse(def({ type: 'number', min: undefined, max: undefined }), 'x')).toEqual({ problem: 'Enter a number.' })
  })
  it('splits a list at commas and drops the gaps', () => {
    expect(parse(list, ' acme, globex ,, ')).toEqual({ value: ['acme', 'globex'] })
    expect(parse(list, '  ')).toEqual({ value: [] })
  })
  it('passes switches, choices and text as they are, leaving their rules to the server', () => {
    expect(parse(def({ type: 'bool' }), false)).toEqual({ value: false })
    expect(parse(choice, ['microsoft'])).toEqual({ value: ['microsoft'] })
    expect(parse(text, ' abc ')).toEqual({ value: 'abc' })
    expect(parse(def({ type: 'duration' }), '45m')).toEqual({ value: '45m' })
  })
})

describe('hint', () => {
  it('says what a value must look like', () => {
    expect(hint(def({}))).toBe('A whole number from 1 to 20.')
    expect(hint(def({ type: 'duration' }))).toBe('A length of time such as 30m or 2h.')
    expect(hint(list)).toBe('Separate items with commas. Leave empty for none.')
    expect(hint(def({ type: 'regex' }))).toBe('A regular expression.')
    expect(hint(def({ type: 'cidr' }))).toBe('A network in CIDR form, such as 10.0.0.0/8.')
    expect(hint(text)).toBe('')
  })
})

const inForce: SettingValue = { key: 'admins.min_admins', value: 3, changed: true, differs_from_seed: false }

describe('withChange', () => {
  it('keeps a change that differs from the value in force', () => {
    expect(withChange({}, def({}), inForce, { key: 'admins.min_admins', value: 4 })).toEqual({ 'admins.min_admins': { key: 'admins.min_admins', value: 4 } })
  })
  it('drops a change back to the value in force, so nothing is left to save', () => {
    const draft = { 'admins.min_admins': { key: 'admins.min_admins', value: 4 }, other: { key: 'other', value: 1 } }
    expect(withChange(draft, def({}), inForce, { key: 'admins.min_admins', value: 3 })).toEqual({ other: { key: 'other', value: 1 } })
    expect(withChange({}, list, { key: list.key, value: ['a', 'b'], changed: true, differs_from_seed: false }, { key: list.key, value: ['a', 'b'] })).toEqual({})
  })
  it('keeps a reset only when a value is stored that is not the default', () => {
    expect(withChange({}, def({}), inForce, { key: 'admins.min_admins', reset: true })).toEqual({ 'admins.min_admins': { key: 'admins.min_admins', reset: true } })
    expect(withChange({}, def({}), { ...inForce, value: 2, changed: false }, { key: 'admins.min_admins', reset: true })).toEqual({})
  })
  it('turns a change to the default into a reset', () => {
    expect(withChange({}, def({}), inForce, { key: 'admins.min_admins', value: 2 })).toEqual({ 'admins.min_admins': { key: 'admins.min_admins', reset: true } })
  })
})

describe('restored', () => {
  const registry = [def({}), text]
  it('takes back changes kept across a sign-in, for settings that still exist', () => {
    const kept = { 'admins.min_admins': { key: 'admins.min_admins', value: 4 }, 'identity.entra_tenant_id': { key: 'identity.entra_tenant_id', reset: true }, gone: { key: 'gone', value: 1 } }
    expect(restored(kept, registry)).toEqual({ 'admins.min_admins': { key: 'admins.min_admins', value: 4 }, 'identity.entra_tenant_id': { key: 'identity.entra_tenant_id', reset: true } })
  })
  it('ignores anything that is not a set of changes', () => {
    for (const junk of [undefined, null, 'x', 3, [], { 'admins.min_admins': 'x' }, { 'admins.min_admins': { key: 'identity.entra_tenant_id', value: 1 } }, { 'admins.min_admins': { key: 'admins.min_admins' } }]) {
      expect(restored(junk, registry)).toEqual({})
    }
  })
})

describe('withCeiling', () => {
  const cores = def({ key: 'igloos.cores', default: 0, min: 0, max: undefined, has_ceiling: true, scopes: ['global', 'policy'] })
  const value: SettingValue = { key: 'igloos.cores', value: 2, changed: true, differs_from_seed: false }
  it('keeps a ceiling apart from a change to the value', () => {
    const draft = withChange({}, cores, value, { key: 'igloos.cores', value: 4 })
    expect(withCeiling(draft, value, { key: 'igloos.cores', value: 16, ceiling: true })).toEqual({
      'igloos.cores': { key: 'igloos.cores', value: 4 },
      'igloos.cores#ceiling': { key: 'igloos.cores', value: 16, ceiling: true },
    })
  })
  it('drops a ceiling equal to the one in force, and a removal when there is none', () => {
    expect(withCeiling({}, { ...value, ceiling: 16 }, { key: 'igloos.cores', value: 16, ceiling: true })).toEqual({})
    expect(withCeiling({}, value, { key: 'igloos.cores', reset: true, ceiling: true })).toEqual({})
    expect(withCeiling({}, { ...value, ceiling: 16 }, { key: 'igloos.cores', reset: true, ceiling: true })).toEqual({
      'igloos.cores#ceiling': { key: 'igloos.cores', reset: true, ceiling: true },
    })
  })
  it('names a ceiling change apart from a value change', () => {
    expect(draftKey({ key: 'a', value: 1 })).toBe('a')
    expect(draftKey({ key: 'a', value: 1, ceiling: true })).toBe('a#ceiling')
  })
  it('takes back ceiling changes kept across a sign-in, only for settings that have ceilings', () => {
    const kept = {
      'igloos.cores#ceiling': { key: 'igloos.cores', value: 16, ceiling: true },
      'admins.min_admins#ceiling': { key: 'admins.min_admins', value: 3, ceiling: true },
      'igloos.cores': { key: 'igloos.cores', reset: true, ceiling: true },
    }
    expect(restored(kept, [cores, def({})])).toEqual({ 'igloos.cores#ceiling': { key: 'igloos.cores', value: 16, ceiling: true } })
  })
})

describe('objects', () => {
  const object = def({ key: 'backup.retention', type: 'object', default: {}, min: undefined, max: undefined })
  const items = def({ key: 'learning.required_tutorials', type: 'list', elem: 'object', default: [], min: undefined, max: undefined })
  it('are edited as JSON text', () => {
    expect(toInput(object, { keep_daily: 7 })).toBe('{"keep_daily":7}')
    expect(toInput(items, [{ id: 'a' }])).toBe('[{"id":"a"}]')
    expect(parse(object, ' {"keep_daily": 7} ')).toEqual({ value: { keep_daily: 7 } })
    expect(parse(items, '[{"id":"a"}]')).toEqual({ value: [{ id: 'a' }] })
    expect(hint(object)).toMatch(/JSON/)
  })
  it('say when the text is not JSON of the right shape', () => {
    expect(parse(object, '{keep_daily: 7}')).toHaveProperty('problem')
    expect(parse(object, '[1]')).toHaveProperty('problem')
    expect(parse(items, '{}')).toHaveProperty('problem')
  })
})
