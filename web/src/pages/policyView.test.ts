import { describe, expect, it } from 'vitest'
import type { Entitlement, EntitlementStep, SettingCategory, SettingDefinition, SettingGroupValue } from '../api/client'
import { addable, decided, fromWords, groupValueWords, keptDraft, newDraft, newPolicyName } from './policyView'

const def = (key: string, category: string, scopes: SettingDefinition['scopes'] = ['global', 'policy']): SettingDefinition =>
  ({ key, label: key, help: '', type: 'int', default: 0, category, subcategory: '', scopes, control: 'hard', restart: 'none', sensitive: false, four_eyes: false, since: '0.1.0', has_ceiling: false }) as SettingDefinition
const categories: SettingCategory[] = [
  { id: 'igloos', name: 'Igloos' },
  { id: 'network', name: 'Network' },
  { id: 'empty', name: 'Empty' },
]
const fields = [def('igloos.cores', 'igloos'), def('network.mode', 'network'), def('igloos.disk', 'igloos'), def('preferences.app', 'igloos', ['policy', 'user_override'])]

describe('addable', () => {
  it('groups the fields not set yet by category, in category order', () => {
    expect(addable(fields, categories, { 'igloos.cores': 2 }).map(([c, ds]) => [c.name, ds.map((d) => d.key)])).toEqual([
      ['Igloos', ['igloos.disk', 'preferences.app']],
      ['Network', ['network.mode']],
    ])
  })
})

describe('keptDraft', () => {
  it('takes back a draft kept across a sign-in, holding only known fields', () => {
    expect(keptDraft({ name: 'Devs', description: 'd', kind: 'restrict', fields: { 'igloos.cores': 2, 'gone.field': 1 } }, fields)).toEqual({
      name: 'Devs',
      description: 'd',
      kind: 'restrict',
      fields: { 'igloos.cores': 2 },
    })
  })
  it('refuses anything else', () => {
    for (const kept of [undefined, null, 'x', { name: 1 }, { name: 'a', description: '', kind: 'other', fields: {} }, { name: 'a', description: '', kind: 'grant', fields: [] }]) {
      expect(keptDraft(kept, fields)).toBeUndefined()
    }
  })
})

describe('newDraft', () => {
  it('starts as an empty grant', () => {
    expect(newDraft()).toEqual({ name: '', description: '', kind: 'grant', fields: {} })
  })
})

describe('decided', () => {
  const step = (layer: EntitlementStep['layer'], changed: boolean, more: Partial<EntitlementStep> = {}): EntitlementStep => ({ layer, changed, value: 1, ...more })
  it('keeps the fields a policy, ceiling or rule decides, with the deciding step', () => {
    const fields: Entitlement[] = [
      { key: 'a', value: 0, steps: [step('default', true)] },
      { key: 'b', value: 2, steps: [step('default', true), step('global', true)] },
      { key: 'c', value: 8, steps: [step('default', true), step('grant', true, { policy: 'Big', version: 2, group: 'Quants' }), step('grant', false, { policy: 'Small', version: 1, group: 'Everyone' })] },
      { key: 'd', value: 4, steps: [step('default', true), step('grant', true), step('ceiling', true)] },
    ]
    expect(decided(fields).map(({ field, step }) => [field.key, fromWords(step)])).toEqual([
      ['c', 'Granted by Big v2, through Quants'],
      ['d', 'Held to the global ceiling'],
    ])
  })
  it('names restrictions and rules', () => {
    expect(fromWords(step('restrict', true, { policy: 'Cap', version: 3, group: 'Everyone' }))).toBe('Capped by Cap v3, through Everyone')
    expect(fromWords(step('rule', true, { reason: 'would bypass file transfer controls' }))).toBe('Turned off: would bypass file transfer controls')
    expect(fromWords(step('override', true, { reason: 'Model training' }))).toBe('Set for this person by an override: Model training')
    expect(fromWords(step('temporary_grant', true, { reason: 'Backtest' }))).toBe('Raised for this person by an approved access request: Backtest')
  })
})

describe('per-group values', () => {
  const row: SettingGroupValue = { group_id: 'g', group: 'Quant', policy_id: 'p', policy: 'Quant grant', kind: 'grant', version: 3, value: 4, users: 1 }
  it('says which policy holds the value and whom it reaches', () => {
    expect(groupValueWords(row)).toBe('Through Quant grant v3 · 1 person')
    expect(groupValueWords({ ...row, users: 12 })).toBe('Through Quant grant v3 · 12 people')
    expect(groupValueWords({ ...row, users: 0 })).toBe('Through Quant grant v3 · nobody yet')
  })
  it('names a new policy after the group and the setting, at most 80 characters', () => {
    expect(newPolicyName('Quant', 'Running igloos per person')).toBe('Quant · Running igloos per person')
    expect([...newPolicyName('Q'.repeat(90), 'Cores')]).toHaveLength(80)
  })
})
