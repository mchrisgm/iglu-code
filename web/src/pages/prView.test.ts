import { describe, expect, it } from 'vitest'
import { behind, closedText, forkNote, prName, type IglooPR } from './prView'

const pr: IglooPR = {
  provider: 'github', repo: 'firm/app', number: 12, title: 'Fix the rate', url: 'https://github.com/firm/app/pull/12', source_branch: 'fix-rate', target_branch: 'main',
  state: 'open', head_sha: 'c1', latest_sha: 'c1', unpushed: 'unknown',
}
const now = new Date('2026-12-23T10:00:00Z')

describe('the pull request of an igloo', () => {
  it('has newer commits only while it is open, checked out and running', () => {
    expect(behind(pr, 'running')).toBe(false)
    const newer = { ...pr, latest_sha: 'c2' }
    expect(behind(newer, 'running')).toBe(true)
    expect(behind(newer, 'stopped')).toBe(false)
    expect(behind({ ...newer, head_sha: '' }, 'running')).toBe(false)
    expect(behind({ ...newer, state: 'merged' }, 'running')).toBe(false)
  })

  it('says when its igloo goes once it is closed, and what keeps it', () => {
    expect(closedText(pr, 'running', now)).toBe('')
    const closed: IglooPR = { ...pr, state: 'closed', closed_at: '2026-12-23T09:00:00Z', deletes_at: '2026-12-24T09:00:00Z', unpushed: 'none' }
    expect(closedText(closed, 'saved', now)).toBe('Pull request #12 was closed. Iglu deletes this igloo in 23 hours, unless you keep it.')
    expect(closedText({ ...closed, state: 'merged', deletes_at: '2026-12-23T09:30:00Z' }, 'saved', now)).toBe('Pull request #12 was merged. Iglu is about to delete this igloo, unless you keep it.')
    expect(closedText({ ...closed, unpushed: 'some' }, 'saved', now)).toBe('Pull request #12 was closed. This igloo holds work that is not pushed, so Iglu won’t delete it. Keep it, or delete it yourself.')
    expect(closedText({ ...closed, unpushed: 'unknown' }, 'saved', now)).toBe('Pull request #12 was closed. Iglu can’t tell whether all work in this igloo is pushed, so it won’t delete it. Keep it, or delete it yourself.')
    expect(closedText({ ...closed, unpushed: 'unknown' }, 'running', now)).toBe('Pull request #12 was closed. Iglu deletes this igloo in 23 hours, unless you keep it or it holds work that is not pushed.')
    expect(closedText({ ...closed, unpushed: 'unknown' }, 'starting', now)).toMatch(/unless you keep it or it holds work that is not pushed\.$/)
    // One on legal hold, say; nor does what an action answers say when, and the next refresh does.
    expect(closedText({ ...closed, deletes_at: undefined }, 'saved', now)).toBe('Pull request #12 was closed.')
    expect(closedText({ ...closed, deletes_at: undefined, unpushed: 'some' }, 'quarantined', now)).toBe('Pull request #12 was closed.')
  })

  it('gives its igloo a name to start from', () => {
    expect(prName({ number: 12, repo: 'firm/risk-dashboard' })).toBe('pr-12-risk-dashboard')
    expect(prName({ number: 31, repo: 'firm/Quant/risk-models' })).toBe('pr-31-risk-models')
  })

  it('says where the branch of a fork is, and whether it can be opened', () => {
    expect(forkNote(undefined, true)).toBe('')
    expect(forkNote('contractor/app', true)).toBe('From contractor/app')
    expect(forkNote('contractor/app', false)).toBe('From contractor/app. Pull requests from other repositories can’t be opened in igloos here.')
  })
})
