import { describe, expect, it } from 'vitest'
import type { SettingCategory, SettingDefinition, SettingValue } from '../api/client'
import { found, onSettings, otherScopes, settingsHome, showValue, catalogueLinks } from './settingsView'

const def = (over: Partial<SettingDefinition>): SettingDefinition => ({
  key: 'admins.min_admins',
  label: 'Minimum number of admins',
  help: 'How many people must hold the admin role.',
  type: 'int',
  default: 2,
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

describe('showValue', () => {
  it('says a switch in words', () => {
    expect(showValue(def({ type: 'bool' }), true)).toBe('On')
    expect(showValue(def({ type: 'bool' }), false)).toBe('Off')
  })
  it('adds the unit to a number', () => {
    expect(showValue(def({ unit: 'hours' }), 4)).toBe('4 hours')
    expect(showValue(def({}), 2)).toBe('2')
  })
  it('says an object part by part, never as raw JSON', () => {
    expect(showValue(def({ type: 'object' }), { keep_daily: 7, keep_weekly: 4 })).toBe('keep daily 7, keep weekly 4')
    expect(showValue(def({ type: 'object' }), { python: ['3.12.*', '3.13.*'] })).toBe('python 3.12.*, 3.13.*')
    expect(showValue(def({ type: 'object' }), {})).toBe('None')
    expect(showValue(def({ type: 'list', elem: 'object' }), [{ id: 'firm-data', due_days: 14 }])).toBe('id firm-data, due days 14')
  })
  it('lists the items of a list, and says when there are none', () => {
    expect(showValue(def({ type: 'list' }), ['microsoft', 'github'])).toBe('microsoft, github')
    expect(showValue(def({ type: 'list' }), [])).toBe('None')
  })
  it('says when a text is empty rather than showing nothing', () => {
    expect(showValue(def({ type: 'regex' }), '')).toBe('Not set')
    expect(showValue(def({ type: 'duration' }), '8h')).toBe('8h')
  })
  it('never shows a sensitive value, which the server leaves out', () => {
    expect(showValue(def({ sensitive: true, type: 'string' }), undefined)).toBe('Hidden')
  })
})

const categories: SettingCategory[] = [
  { id: 'general', name: 'General' },
  { id: 'admins_roles', name: 'Admins & roles' },
  { id: 'system', name: 'System' },
]
const registry = [
  def({}),
  def({ key: 'admins.admin_upn_pattern', label: 'Admin account rule', help: 'A regular expression.', type: 'regex', default: '' }),
  def({ key: 'system.auto_migrate', label: 'Apply migrations at start', help: 'Whether the server updates its database.', category: 'system', four_eyes: false }),
  def({ key: 'admins.policy_only', label: 'Set only in policies', scopes: ['policy'] }),
]
const values: SettingValue[] = [
  { key: 'admins.min_admins', value: 3, changed: true, differs_from_seed: false },
  { key: 'admins.admin_upn_pattern', value: '', changed: false, differs_from_seed: false },
  { key: 'system.auto_migrate', value: true, changed: false, differs_from_seed: false },
]
const keys = (filter: Parameters<typeof found>[3]) => found(registry, values, categories, filter).map((d) => d.key)

describe('found', () => {
  it('shows one category in registry order', () => {
    expect(keys({ category: 'admins_roles', q: '' })).toEqual(['admins.min_admins', 'admins.admin_upn_pattern'])
    expect(keys({ category: 'general', q: '' })).toEqual([])
  })
  it('leaves out what has no value for everyone, which policies set', () => {
    expect(keys({ category: 'general', q: 'policies' })).toEqual([])
  })
  it('searches every category by label, key, help and category name, whatever the case', () => {
    expect(keys({ category: 'general', q: 'ACCOUNT rule' })).toEqual(['admins.admin_upn_pattern'])
    expect(keys({ category: 'general', q: 'auto_migrate' })).toEqual(['system.auto_migrate'])
    expect(keys({ category: 'general', q: 'updates its database' })).toEqual(['system.auto_migrate'])
    expect(keys({ category: 'general', q: ' admins & ' })).toEqual(['admins.min_admins', 'admins.admin_upn_pattern'])
    expect(keys({ category: 'admins_roles', q: 'no such thing' })).toEqual([])
  })
  it('narrows to changed settings and to those two people must approve', () => {
    expect(keys({ category: 'admins_roles', q: '', changed: true })).toEqual(['admins.min_admins'])
    expect(keys({ category: 'system', q: '', fourEyes: true })).toEqual([])
    expect(keys({ category: 'general', q: 'a', changed: true, fourEyes: true })).toEqual(['admins.min_admins'])
  })
})

describe('settingsHome', () => {
  it('opens the first category that has settings', () => {
    expect(settingsHome(categories, registry)).toBe('admins_roles')
    expect(settingsHome(categories, [])).toBe('general')
  })
})

describe('otherScopes', () => {
  it('names the scopes beyond the global one', () => {
    expect(otherScopes(def({}))).toEqual([])
    expect(otherScopes(def({ scopes: ['global', 'policy', 'user_override', 'igloo'] }))).toEqual(['Set per group', 'Set per person', 'Set per igloo'])
  })
})

describe('catalogueLinks', () => {
  const me = (permissions: string[]) => ({ permissions }) as Parameters<typeof catalogueLinks>[1]
  it('links the catalogues of a category for someone who may read them', () => {
    expect(catalogueLinks('projects_repositories', me(['policies.read'])).map((s) => s.to)).toEqual([
      '/admin/naming-rules',
      '/admin/repo-locations',
      '/admin/branch-protection',
      '/admin/repo-templates',
    ])
    expect(catalogueLinks('languages_tools_quality', me(['policies.read'])).map((s) => s.name)).toEqual(['Code quality'])
    expect(catalogueLinks('integrations', me(['integrations.manage'])).map((s) => s.to)).toEqual(['/admin/integrations'])
    expect(catalogueLinks('projects_repositories', me([]))).toEqual([])
    expect(catalogueLinks('igloos_resources', me(['policies.read']))).toEqual([])
  })
})

describe('onSettings', () => {
  it('is true for the pages that keep the unsaved changes, and no others', () => {
    expect(['/admin/settings', '/admin/settings/admins_roles'].map(onSettings)).toEqual([true, true])
    expect(['/admin/settings/history/a.b', '/admin/setup', '/'].map(onSettings)).toEqual([false, false, false])
  })
})
