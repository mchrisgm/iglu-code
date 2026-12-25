import { describe, expect, it } from 'vitest'
import type { Me } from '../api/client'
import { adminHome, adminSections, opens } from './adminNav'
import { advancedGroups } from './homeView'
import { staticOptions } from './searchView'

const everything = [...new Set(adminSections.map((s) => s.needs))]
const owner = { home: true, permissions: everything, owns_groups: true, approvals: 0, review_items: 0, data_requests: 0, team_templates: false, jobs: true } as unknown as Me

describe('the admin area at home', () => {
  it('leaves out the parts that need other people', () => {
    const seen = adminSections.filter((s) => opens(owner, s)).map((s) => s.name)
    for (const name of ['Roles & admins', 'Users', 'Groups', 'Policies', 'Overrides', 'Change requests', 'Learning', 'Access reviews', 'Barriers & crossings', 'Integrations', 'Setup', 'Problem reports', 'Budgets'])
      expect(seen).not.toContain(name)
    expect(seen).toContain('Templates')
    expect(seen).toContain('Audit log')
  })

  it('lists every part that is left on the Advanced page', () => {
    const left = adminSections.filter((s) => opens(owner, s))
    expect(advancedGroups(left).flatMap((g) => g.pages.map((p) => p.name)).sort()).toEqual(left.map((s) => s.name).sort())
  })

  it('shows a company all of it', () => {
    expect(adminSections.every((s) => opens({ ...owner, home: false }, s))).toBe(true)
    expect(adminHome({ ...owner, home: false })).toBe('/admin/roles')
  })

  it('is named after Home settings in the search', () => {
    const labels = staticOptions(owner).map((o) => o.label)
    expect(labels).toContain('Go to Home settings → Passcode & devices')
    expect(labels).toContain('Go to Home settings → Templates')
    for (const gone of ['Go to Shared with me', 'Go to Requests', 'Go to Admin → Templates']) expect(labels).not.toContain(gone)
  })
})
