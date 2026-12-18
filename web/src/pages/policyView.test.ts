import { describe, expect, it } from 'vitest'
import type { SettingCategory, SettingDefinition } from '../api/client'
import { addable, keptDraft, newDraft } from './policyView'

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
