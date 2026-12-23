import { describe, expect, it } from 'vitest'
import { blocks, checklistShown, doneText, firstSection, helpAsked, stepIgloos, nudgeShown, paragraphs, welcomeDue, type Help, type Onboarding, type TutorialSummary } from './onboardingView'

const base: Onboarding = {
  welcome: 'pending',
  tour_mandatory: false,
  checklist_dismissed: false,
  whats_new: [],
  persona: '',
  group_welcomes: [],
  welcome_note: '',
  path: [],
  required: [],
  nudges: true,
  nudges_off: false,
  nudges_dismissed: [],
  pull_requests: false,
  steps: [
    { id: 'create', done: true, done_at: '2026-12-21T10:00:00Z' },
    { id: 'open', done: false },
    { id: 'finish', done: false },
  ],
}

describe('onboarding', () => {
  it('nudges once per feature, and only for a tutorial never started', () => {
    const t: TutorialSummary = { id: 'host-web-app', version: 1, title: 'Host a web app', audience: ['developer'], duration_min: 3, prerequisites: [], practice: true, steps: 4, quizzes: 1 }
    expect(nudgeShown(base, 'hosting', t)).toBe(true)
    expect(nudgeShown(base, 'hosting', undefined)).toBe(false)
    expect(nudgeShown(undefined, 'hosting', t)).toBe(false)
    expect(nudgeShown({ ...base, nudges: false }, 'hosting', t)).toBe(false)
    expect(nudgeShown({ ...base, nudges_dismissed: ['hosting'] }, 'hosting', t)).toBe(false)
    expect(nudgeShown({ ...base, nudges_dismissed: ['data'] }, 'hosting', t)).toBe(true)
    const started = { ...t, progress: { version: 1, status: 'in_progress' as const, step: 1, answers: {}, started_at: '', updated_at: '' } }
    expect(nudgeShown(base, 'hosting', started)).toBe(false)
  })

  it('keeps the checklist until done or dismissed', () => {
    expect(checklistShown(base)).toBe(true)
    expect(doneText(base)).toBe('1 of 3 done')
    expect(checklistShown({ ...base, checklist_dismissed: true })).toBe(false)
    expect(checklistShown({ ...base, steps: base.steps.map((s) => ({ ...s, done: true })) })).toBe(false)
  })

  it('opens the welcome only while it is pending', () => {
    expect(welcomeDue(base)).toBe(true)
    expect(welcomeDue({ ...base, welcome: 'skipped' })).toBe(false)
    expect(welcomeDue({ ...base, welcome: 'done' })).toBe(false)
  })

  it('splits the welcome message at blank lines', () => {
    expect(paragraphs('Hello.\n\n  Second\nline. \n \nThird')).toEqual(['Hello.', 'Second\nline.', 'Third'])
    expect(paragraphs('')).toEqual([])
  })

  it('opens help at the page’s own section', () => {
    const h: Help = { help_links: [], sections: [{ id: 'a', title: 'A', body: '' }, { id: 'b', title: 'B', body: '' }], section: 'b' }
    expect(firstSection(h)?.id).toBe('b')
    expect(firstSection({ ...h, section: undefined })?.id).toBe('a')
  })

  it('opens help from a link, then drops the flag from the address', () => {
    expect(helpAsked(new URLSearchParams('help=1&source=editor&tab=hosting'))?.toString()).toBe('tab=hosting')
    expect(helpAsked(new URLSearchParams('tab=hosting'))).toBeUndefined()
  })

  it('reads the guide’s paragraphs and lists as text', () => {
    expect(blocks('One\nline.\n\n- **Open** it\n  wraps.\n- Two\n\n<b>raw</b>')).toEqual([
      { items: ['One line.'] },
      { list: 'points', items: ['**Open** it wraps.', 'Two'] },
      { items: ['<b>raw</b>'] },
    ])
    expect(blocks('1. Ask.\n2. Wait\n   a bit.')).toEqual([{ list: 'steps', items: ['Ask.', 'Wait a bit.'] }])
  })
})

it('points Open and Finish at an igloo that can, never a practice one', () => {
  const can = (s: string) => ({ open: s === 'running', finish: s === 'running' })
  const got = stepIgloos([{ id: 'p', practice: {}, status: 'running' }, { id: 'a', status: 'stopped' }, { id: 'b', status: 'running' }], can)
  expect([got.first?.id, got.open?.id, got.finish?.id]).toEqual(['a', 'b', 'b'])
  expect(stepIgloos([], can).open).toBeUndefined()
})
