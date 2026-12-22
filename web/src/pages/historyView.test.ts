import { describe, expect, it } from 'vitest'
import { canRollBack, defaultPair, exportPath, historyPath, kinds, nameIn } from './historyView'

describe('history', () => {
  it('compares the latest version with the one before', () => {
    expect(defaultPair([{ version: 3 }, { version: 2 }, { version: 1 }])).toEqual({ to: 3, from: 2 })
    expect(defaultPair([{ version: 1 }])).toEqual({ to: 1, from: undefined })
    expect(defaultPair([])).toEqual({ to: undefined, from: undefined })
  })

  it('rolls back only to an old version of an object that still exists', () => {
    const latest = { version: 3, deleted: false }
    expect(canRollBack({ version: 2, deleted: false }, latest)).toBe(true)
    expect(canRollBack(latest, latest)).toBe(false)
    expect(canRollBack({ version: 2, deleted: false }, { version: 3, deleted: true })).toBe(false)
    expect(canRollBack({ version: 2, deleted: true }, latest)).toBe(false)
  })

  it('puts the history under the object’s own page', () => {
    expect(historyPath('egress_set', 'a b')).toBe('/admin/egress-sets/a%20b/history')
    expect(historyPath('override', 'u1')).toBe('/admin/overrides/u1/history')
    expect(historyPath('setting', 'igloos.cores')).toBe('/admin/settings/history/igloos.cores')
  })

  it('keeps a secrets catalogue entry’s history under its page, with its export', () => {
    expect(historyPath('secret', 'db-password')).toBe('/admin/secrets/db-password/history')
    expect(kinds.secret.exports).toBe('secrets-catalog')
  })

  it('exports the projects catalogues and tutorials from their pages', () => {
    expect([kinds.naming_rule.exports, kinds.repo_location.exports, kinds.repo_template.exports, kinds.tutorial.exports, kinds.branch_protection_profile.exports]).toEqual(['naming-rules', 'repo-locations', 'repo-templates', 'tutorials', 'branch-protection-profiles'])
  })

  it('names the object from a version', () => {
    expect(nameIn({ name: 'Developers' })).toBe('Developers')
    expect(nameIn({ user: 'dave@firm.example' })).toBe('dave@firm.example')
    expect(nameIn({ name: '' })).toBeUndefined()
    expect(nameIn(undefined)).toBeUndefined()
  })
})

describe('exportPath', () => {
  it('downloads one object, a group with its entitlements when asked', () => {
    expect(exportPath('egress-sets', 'market data')).toBe('/api/admin/egress-sets/market%20data/export')
    expect(exportPath('groups', 'g1', { entitlements: true })).toBe('/api/admin/groups/g1/export?entitlements=true')
    expect(kinds.override.exports).toBeUndefined()
  })
})
