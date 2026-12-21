import { describe, expect, it } from 'vitest'
import { cancelPick, finishPick, pending, startPick, takePick } from './tutorialPick'

const memory = () => {
  const m = new Map<string, string>()
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), removeItem: (k: string) => void m.delete(k) }
}
const draft = { id: 't', version: 1, title: 'T', audience: ['everyone'], duration_min: 3, steps: [{ title: 'a' }, { title: 'b', route: '/learn' }] }

describe('picking a step’s element', () => {
  it('applies the pick to the step once, on the page it started from', () => {
    const s = memory()
    startPick(s, { returnTo: '/admin/learning/tutorials/new', step: 0, draft })
    expect(takePick(s, '/admin/learning/tutorials/new')).toBeUndefined() // nothing picked yet
    finishPick(s, 'help-button', '/')
    expect(takePick(s, '/elsewhere')).toBeUndefined()
    const got = takePick(s, '/admin/learning/tutorials/new')
    expect(got?.steps[0]).toEqual({ title: 'a', target: 'help-button', route: '/' })
    expect(pending(s)).toBeUndefined()
  })

  it('keeps a page the step already names, and can be cancelled', () => {
    const s = memory()
    startPick(s, { returnTo: '/x', step: 1, draft })
    finishPick(s, 'learn-library', '/somewhere')
    expect(takePick(s, '/x')?.steps[1]).toEqual({ title: 'b', route: '/learn', target: 'learn-library' })
    startPick(s, { returnTo: '/x', step: 1, draft })
    cancelPick(s)
    expect(pending(s)).toBeUndefined()
    s.setItem('iglu.tutorial-pick', '{bad')
    expect(pending(s)).toBeUndefined()
  })
})
