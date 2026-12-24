import { describe, expect, it, test } from 'vitest'
import type { Role } from '../api/client'
import { cannotInherit, changedDraft, graph, impactSentence, inherited, returnPath, savedAgainst, stepUp } from './roleDraft'

const role = (name: string, own: string[], parents: Role[] = []): Role => {
  const effective = new Map<string, string[]>(own.map((p) => [p, [name]]))
  for (const parent of parents) for (const e of parent.effective) effective.set(e.permission, [...new Set([...(effective.get(e.permission) ?? []), ...e.from])].sort())
  return {
    id: `id-${name}`,
    name,
    description: '',
    builtin: false,
    version: 1,
    permissions: own,
    parents: parents.map((p) => ({ id: p.id, name: p.name })),
    effective: [...effective].map(([permission, from]) => ({ permission, from })),
  }
}
const viewer = role('viewer', ['system.read'])
const helpdesk = role('helpdesk', ['users.suspend'], [viewer])
const finance = role('finance', ['budgets.manage'], [viewer])
const lead = role('team_lead', [], [helpdesk])
const roles = [viewer, helpdesk, finance, lead]

test('says which chosen parents each inherited permission comes from', () => {
  expect(inherited(roles, ['id-helpdesk', 'id-finance'])).toEqual(
    new Map([
      ['users.suspend', ['helpdesk']],
      ['budgets.manage', ['finance']],
      ['system.read', ['viewer']],
    ]),
  )
  expect(inherited(roles, [])).toEqual(new Map())
})

test('a role cannot inherit from itself or from a role that inherits from it', () => {
  expect(cannotInherit(roles, 'id-viewer')).toEqual(new Set(['id-viewer', 'id-helpdesk', 'id-finance', 'id-team_lead']))
  expect(cannotInherit(roles, 'id-team_lead')).toEqual(new Set(['id-team_lead']))
  expect(cannotInherit(roles, undefined)).toEqual(new Set())
})

test('lays the inheritance graph out in levels, the role at the bottom and each ancestor above everything that inherits from it', () => {
  const g = graph(roles, 'new_role', ['id-helpdesk', 'id-finance', 'id-viewer'])
  expect(g.nodes.map((n) => [n.name, n.level, n.column])).toEqual([
    ['new_role', 0, 0],
    ['finance', 1, 0],
    ['helpdesk', 1, 1],
    ['viewer', 2, 0],
  ])
  expect(g.edges.map((e) => `${e.from}>${e.to}`).sort()).toEqual(['>id-finance', '>id-helpdesk', '>id-viewer', 'id-finance>id-viewer', 'id-helpdesk>id-viewer'])
  expect(g.columns).toBe(2)
  expect(g.levels).toBe(3)
  expect(g.label).toBe('new_role inherits from finance, helpdesk, and viewer.')
})

test('the graph of a role with no parents is the role alone', () => {
  const g = graph(roles, '', [])
  expect(g.nodes.map((n) => n.name)).toEqual(['This role'])
  expect(g.label).toBe('This role inherits from no other role.')
})

test('the graph names what comes through parents', () => {
  expect(graph(roles, 'x', ['id-team_lead']).label).toBe('x inherits from team_lead, and through it from helpdesk and viewer.')
})

test('sums up what saving would do', () => {
  expect(impactSentence({ people: 4, gained: ['a', 'b'], lost: ['c'] })).toBe('Saving gives up to 4 people 2 new permissions and removes 1.')
  expect(impactSentence({ people: 1, gained: ['a'], lost: [] })).toBe('Saving gives 1 person 1 new permission.')
  expect(impactSentence({ people: 2, gained: [], lost: ['a', 'b'] })).toBe('Saving removes 2 permissions from 2 people.')
  expect(impactSentence({ people: 3, gained: [], lost: [] })).toBe('Saving changes no permissions for the 3 people who hold this role.')
  expect(impactSentence({ people: 0, gained: ['a'], lost: [] })).toBe('Nobody holds this role yet, so saving changes nobody’s permissions.')
})

test('remembers where to come back to after signing in again, once, and only inside Iglu', () => {
  const kept = new Map<string, string>()
  const storage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) }
  stepUp.remember(storage, '/admin/roles/new', { name: 'x' })
  expect(returnPath(storage)).toBe('/admin/roles/new')
  expect(returnPath(storage)).toBeUndefined()
  expect(stepUp.take(storage, '/admin/roles/new')).toEqual({ name: 'x' })
  expect(stepUp.take(storage, '/admin/roles/new')).toBeUndefined()

  // A draft kept for one page is not handed to another.
  stepUp.remember(storage, '/admin/roles/new', { name: 'x' })
  expect(stepUp.take(storage, '/admin/roles/abc/edit')).toBeUndefined()

  for (const bad of ['//evil.example/x', 'https://evil.example', '/\\evil.example', 'admin']) {
    kept.set('iglu.step-up', JSON.stringify({ path: bad, draft: {}, at: Date.now() }))
    expect(returnPath(storage)).toBeUndefined()
  }
  // Someone who gave up on signing in again is not sent back much later.
  stepUp.remember(storage, '/admin/roles/new', { name: 'x' }, 1_000)
  expect(returnPath(storage, 1_000 + 10 * 60_000 + 1)).toBeUndefined()
  stepUp.remember(storage, '/admin/roles/new', { name: 'x' }, 1_000)
  expect(returnPath(storage, 1_000 + 10 * 60_000)).toBe('/admin/roles/new')
  expect(stepUp.take(storage, '/admin/roles/new', 1_000 + 20 * 60_000)).toBeUndefined()

  kept.set('iglu.step-up', 'not json')
  expect(returnPath(storage)).toBeUndefined()
})

it('saves kept work against the version it was made from, until the page shows a newer one', () => {
  const held = new Map<string, string>()
  const storage = { getItem: (k: string) => held.get(k) ?? null, setItem: (k: string, v: string) => void held.set(k, v), removeItem: (k: string) => void held.delete(k) }
  stepUp.remember(storage, '/admin/policies/1', { name: 'x' }, undefined, 5)
  const { draft: kept, version: from } = stepUp.takeWork(storage, '/admin/policies/1')
  // Somebody else saved version 6 meanwhile: the server has to hear 5, and refuses.
  expect(savedAgainst({ kept, from, shown: 6 }, 6)).toBe(5)
  // Their own save after that loads 7, which the next one is made from.
  expect(savedAgainst({ kept, from, shown: 6 }, 7)).toBe(7)
  // Nothing was kept, or it was a page that kept no version.
  expect(savedAgainst({ kept: undefined, from: undefined, shown: 6 }, 6)).toBe(6)
  expect(savedAgainst({ kept, from: undefined, shown: 6 }, 6)).toBe(6)
})

describe('changedDraft', () => {
  const saved = { name: 'lead', description: 'd', parents: ['a'], permissions: ['x', 'y'] }
  it('is false for the same choices in another order', () => {
    expect(changedDraft(saved, { ...saved, permissions: ['y', 'x'] })).toBe(false)
  })
  it('is true once a field or a box differs', () => {
    expect([{ name: 'n' }, { description: '' }, { parents: [] }, { permissions: ['x'] }].map((c) => changedDraft(saved, { ...saved, ...c }))).toEqual([true, true, true, true])
  })
})
