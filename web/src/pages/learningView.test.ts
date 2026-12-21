import { describe, expect, it } from 'vitest'
import { countsText, peopleText, reportByGroup, type LearningReportRow } from './learningView'

const row = (group: string, tutorial: string, extra: Partial<LearningReportRow> = {}): LearningReportRow => ({
  group_id: group,
  group_name: group.toUpperCase(),
  members: 3,
  tutorial_id: tutorial,
  tutorial_title: tutorial,
  completed: 1,
  in_progress: 0,
  overdue: 0,
  ...extra,
})

describe('learning report', () => {
  it('groups rows by group, keeping the order', () => {
    const got = reportByGroup([row('a', 'x'), row('a', 'y'), row('b', 'x')])
    expect(got.map((g) => [g.name, g.tutorials.map((t) => t.tutorial_id)])).toEqual([
      ['A', ['x', 'y']],
      ['B', ['x']],
    ])
  })

  it('says the counts in words', () => {
    expect(countsText(row('a', 'x'))).toEqual(['1 of 3 passed'])
    expect(countsText(row('a', 'x', { in_progress: 2, average_score: 85 }))).toEqual(['1 of 3 passed', '2 in progress', 'average score 85%'])
    expect(peopleText(1)).toBe('1 person')
    expect(peopleText(4)).toBe('4 people')
  })
})
