import { describe, expect, it } from 'vitest'
import { byGroup, costWords, decisionWords, draftFrom, draftProblems, dueWords, filtered, givesWords, howWords, removalWords, inactive, noFilter, progress, trainingWords, type ReviewItem } from './reviewView'

const now = Date.parse('2026-12-21T09:00:00Z')
const day = 24 * 60 * 60 * 1000
const item = (over: Partial<ReviewItem>): ReviewItem => ({
  id: 'i1',
  review_id: 'r1',
  review_name: 'Q1',
  due_at: new Date(now + 3 * day).toISOString(),
  subject_type: 'membership',
  subject_id: 'g1',
  group_id: 'g1',
  group_name: 'Quants',
  user_id: 'u1',
  user_name: 'Mia',
  ...over,
})

describe('reviewView', () => {
  it('says the person’s required training', () => {
    expect(trainingWords(item({}))).toBeUndefined()
    expect(trainingWords(item({ training: { required: 2, passed: 2, overdue: 0 } }))).toBe('Training 2 of 2 passed')
    expect(trainingWords(item({ training: { required: 2, passed: 0, overdue: 1 } }))).toBe('Training 0 of 2 passed, 1 overdue')
  })

  it('says what the person cost this quarter', () => {
    expect(costWords(item({}))).toBeUndefined()
    expect(costWords(item({ cost_this_quarter: [] }))).toBe('No cost this quarter')
    expect(costWords(item({ cost_this_quarter: [{ currency: 'GBP', amount: 1234.5 }] }))).toBe('Cost £1,234.50 this quarter')
    expect(costWords(item({ cost_this_quarter: [{ currency: 'GBP', amount: 1 }, { currency: 'EUR', amount: 2 }] }))).toBe('Cost £1.00 and €2.00 this quarter')
  })

  it('says how the access was given', () => {
    expect(howWords(item({}))).toBe('Added to Quants by hand')
    expect(howWords(item({ subject_type: 'external_member' }))).toContain('a linked group of a sign-in provider')
    expect(howWords(item({ subject_type: 'pending_member', user_id: undefined }))).toBe('Invited to Quants but never signed in')
    expect(howWords(item({ subject_type: 'role_assignment', user_id: undefined }))).toBe('An admin role given to Quants')
    expect(howWords(item({ subject_type: 'data_grant', data_detail: 'Trades (read)' }))).toBe('Data access to Trades (read)')
    expect(howWords(item({ subject_type: 'site', site_detail: 'pnl' }))).toBe('Site pnl shared with the whole firm')
    expect(howWords(item({ subject_type: 'team_template', template_detail: 'quant-base' }))).toBe('Published quant-base as a template of Quants')
    expect(howWords(item({ subject_type: 'barrier_crossing', crossing_detail: 'Pete Park, across Research and Trading' }))).toBe(
      'A wall crossing to work with Pete Park, across Research and Trading',
    )
  })

  it('flags people with no sign-in or igloo use for 60 days', () => {
    expect(inactive(item({}), now)).toBe(true)
    expect(inactive(item({ last_login_at: new Date(now - 61 * day).toISOString() }), now)).toBe(true)
    expect(inactive(item({ last_login_at: new Date(now - 61 * day).toISOString(), last_igloo_activity_at: new Date(now - day).toISOString() }), now)).toBe(false)
    expect(inactive(item({ user_id: undefined }), now)).toBe(false)
  })

  it('counts progress without the informational items', () => {
    const items = [item({ id: 'a', decision: 'keep' }), item({ id: 'b' }), item({ id: 'c', subject_type: 'external_member' })]
    expect(progress(items)).toEqual([{ id: 'r1', name: 'Q1', due: items[0].due_at, decided: 1, total: 2 }])
  })

  it('says when a review is due', () => {
    expect(dueWords(new Date(now + 3 * day).toISOString(), now)).toBe('Due in 3 days')
    expect(dueWords(new Date(now + day).toISOString(), now)).toBe('Due tomorrow')
    expect(dueWords(new Date(now - day).toISOString(), now)).toBe('Overdue')
  })

  it('filters and groups', () => {
    const items = [
      item({ id: 'a', decision: 'keep', last_login_at: new Date(now).toISOString() }),
      item({ id: 'b', group_id: 'g2', group_name: 'Analysts' }),
      item({ id: 'c', subject_type: 'override', group_id: undefined, group_name: undefined }),
    ]
    expect(filtered(items, { ...noFilter, undecidedOnly: true }, now).map((i) => i.id)).toEqual(['b', 'c'])
    expect(filtered(items, { ...noFilter, inactiveOnly: true }, now).map((i) => i.id)).toEqual(['b', 'c'])
    expect(byGroup(items).map((g) => g.title)).toEqual(['Analysts', 'Quants', 'Other access'])
  })

  it('describes decisions', () => {
    expect(decisionWords(item({}))).toBe('Not decided')
    expect(decisionWords(item({ decision: 'remove', decided_by: 'u2' }))).toBe('To be removed')
    expect(decisionWords(item({ decision: 'remove', applied_at: 'x' }))).toBe('Removed (no response)')
    expect(decisionWords(item({ decision: 'remove', decided_by: 'u2', applied_at: 'x', apply_error: 'Not removed: last admin' }))).toBe('Not removed: last admin')
  })

  it('builds a draft and checks it', () => {
    const form = { name: ' Q1 ', scope: 'groups' as const, groups: [], rule: 'named_users' as const, reviewers: [], cadence: 'quarterly' as const, start: '2027-01-05', due: '2027-01-01', auto: 'keep' as const }
    expect(draftProblems(form)).toEqual({ groups: expect.any(String), reviewers: expect.any(String), due: 'The due date must come after the start.' })
    const draft = draftFrom({ ...form, groups: ['g1'], reviewers: ['u1'], due: '2027-01-19' })
    expect(draft).toMatchObject({ name: 'Q1', group_ids: ['g1'], reviewer_ids: ['u1'], cadence: 'quarterly' })
    expect(draftFrom({ ...form, scope: 'all', rule: 'managers' })).not.toHaveProperty('group_ids')
  })

  it('gives a week before a review removes unanswered access', () => {
    const at = new Date('2027-01-05T12:00:00').getTime()
    const form = { name: 'Q1', scope: 'all' as const, groups: [], rule: 'managers' as const, reviewers: [], cadence: 'one_off' as const, start: '2027-01-05', due: '2027-01-12', auto: 'remove' as const }
    expect(draftProblems(form, at).due).toMatch(/at least 8 days/)
    expect(draftProblems({ ...form, due: '2027-01-13' }, at)).toEqual({})
    expect(draftProblems({ ...form, start: '2027-02-01', due: '2027-02-08' }, at)).toEqual({})
    expect(draftProblems({ ...form, auto: 'keep' }, at)).toEqual({})
  })
})

it('words what a group gives', () => {
  expect(givesWords(item({ group_entitlements: [{ key: 'igloos.max_running_igloos', label: 'Running igloos per person', value: 7 }] }))).toEqual(['Running igloos per person: 7'])
  expect(givesWords(item({}))).toEqual([])
})

it('says when a removal takes effect', () => {
  expect(removalWords(true).dialog).toContain('ends now')
  expect(removalWords(true).hint).not.toContain('change your mind')
  expect(removalWords(false).hint).toContain('change your mind')
})
