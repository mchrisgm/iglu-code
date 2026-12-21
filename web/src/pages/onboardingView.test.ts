import { describe, expect, it } from 'vitest'
import { blocks, checklistShown, doneText, firstSection, paragraphs, welcomeDue, type Help, type Onboarding } from './onboardingView'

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
  steps: [
    { id: 'create', done: true, done_at: '2026-12-21T10:00:00Z' },
    { id: 'open', done: false },
    { id: 'finish', done: false },
  ],
}

describe('onboarding', () => {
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

  it('reads the guide’s paragraphs and lists as text', () => {
    expect(blocks('One\nline.\n\n- **Open** it\n  wraps.\n- Two\n\n<b>raw</b>')).toEqual([
      { list: false, items: ['One line.'] },
      { list: true, items: ['**Open** it wraps.', 'Two'] },
      { list: false, items: ['<b>raw</b>'] },
    ])
  })
})
