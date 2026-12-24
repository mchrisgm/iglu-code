import { describe, expect, it } from 'vitest'
import { changeTitle, diffOf, importOf, queueFrom, queuesFor, reach, shown, type ChangeImpact } from './changeView'

const none = { count: 0, names: [] }

describe('change requests', () => {
  it('names what a request does', () => {
    expect(changeTitle({ operation: 'changePolicy' })).toBe('Change a policy')
    expect(changeTitle({ operation: 'createCABundle' })).toBe('Add a CA bundle')
    expect(changeTitle({ operation: 'renameThing' })).toBe('Rename Thing')
  })

  it('lists the fields that differ, leaving out what every save changes', () => {
    const before = {
      name: 'Dev',
      version: 1,
      fields: { 'igloos.cores': 4, 'features.docker': true },
      groups: ['a'],
    }
    const after = {
      name: 'Dev',
      version: 2,
      fields: { 'igloos.cores': 2, 'workspace.apps': ['vscode'] },
      groups: ['a'],
    }
    expect(diffOf(before, after)).toEqual([
      { path: 'fields.features.docker', from: true, to: undefined },
      { path: 'fields.igloos.cores', from: 4, to: 2 },
      { path: 'fields.workspace.apps', from: undefined, to: ['vscode'] },
    ])
    expect(
      diffOf(undefined, {
        name: 'New',
        description: '',
        owner: { id: 'u1', name: 'Frank' },
      }),
    ).toEqual([
      { path: 'name', from: undefined, to: 'New' },
      { path: 'owner.name', from: undefined, to: 'Frank' },
    ])
  })

  it('reads an import object by object, with who stands in for whom', () => {
    const step = { path: 'policies/trading', name: 'Trading', action: 'update', changes: [{ field: 'fields.igloos.max_igloos', from: 9, to: 3 }] }
    const standIn = { type: 'user', ref: 'zoe@old.example', replacement: 'frank@polarcapital.example' }
    expect(importOf({ operation: 'importConfig', body: { strategy: 'overwrite', mappings: [standIn] }, after: { id: 'x', applied: [step] } })).toEqual({ steps: [step], standIns: [standIn] })
    expect(importOf({ operation: 'importConfig', body: undefined, after: undefined })).toEqual({ steps: [], standIns: [] })
    expect(importOf({ operation: 'changePolicy', body: {}, after: {} })).toBeUndefined()
  })

  it('shows values as words', () => {
    expect([shown(true), shown(false), shown([]), shown(['a', 'b']), shown(undefined), shown(3)]).toEqual(['Yes', 'No', 'None', 'a, b', '—', '3'])
  })

  it('sums up who a change reaches', () => {
    const impact: ChangeImpact = {
      people: { count: 1, names: ['Dave'] },
      groups: { count: 3, names: [] },
      igloos: none,
      fields: [],
      permissions: [],
      tightened_now: none,
      tightened_on_restart: none,
    }
    expect(reach(impact)).toBe('Reaches 1 person, 3 groups')
    expect(reach({ ...impact, people: none, groups: none })).toBe('Changes no one’s access')
    expect(reach(undefined)).toBe('')
  })

  it('gives approvers their queue first and keeps others to theirs', () => {
    expect(queuesFor(true).map((q) => q.queue)).toEqual(['awaiting', 'review', 'mine', 'all'])
    expect(queueFrom('?queue=review', false)).toBe('mine')
    expect(queueFrom('?queue=all', false)).toBe('all')
    expect(queueFrom('', true)).toBe('awaiting')
  })
})
