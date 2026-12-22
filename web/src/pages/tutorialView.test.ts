import { describe, expect, it } from 'vitest'
import { announce, completes, inline, placeOf, progressText, workspaceText, type Tutorial, type TutorialSummary } from './tutorialView'

const tutorial: Tutorial = {
  id: 'first-igloo', version: 2, title: 'Create your first igloo', audience: ['everyone'], duration_min: 5, prerequisites: [], practice: true,
  steps: 3, quizzes: 1, pass_mark: 80,
  step_list: [
    { index: 0, title: 'Open the dialog', target: 'new-igloo-button', where: 'the New igloo button, top right', complete_when: { event: 'dialog.opened', dialog: 'new-igloo' } },
    { index: 2, title: 'Save', complete_when: { event: 'igloo.saved', owner: 'me' } },
    { index: 3, title: 'Check', quiz: { question: 'Q', options: ['a', 'b'] } },
  ],
}

describe('tutorial player', () => {
  it('completes a step only on its event and values', () => {
    const [open, save] = tutorial.step_list
    expect(completes(open, { event: 'dialog.opened', data: { dialog: 'new-igloo' } })).toBe(true)
    expect(completes(open, { event: 'dialog.opened', data: { dialog: 'edit-igloo' } })).toBe(false)
    expect(completes(open, { event: 'igloo.saved' })).toBe(false)
    expect(completes(save, { event: 'igloo.saved', data: { target_id: 'x' } })).toBe(true)
    expect(completes(tutorial.step_list[2], { event: 'igloo.saved' })).toBe(false)
  })

  it('resumes at the saved step of the same version', () => {
    const at = (p?: Tutorial['progress']) => placeOf({ ...tutorial, progress: p })
    const p = { version: 2, status: 'in_progress' as const, step: 2, answers: {}, started_at: '', updated_at: '' }
    expect(at(p)).toBe(1)
    expect(at({ ...p, version: 1 })).toBe(0)
    expect(at({ ...p, status: 'completed' })).toBe(0)
    expect(at(undefined)).toBe(0)
  })

  it('names the target in words', () => {
    expect(announce(tutorial, 0)).toBe('Create your first igloo. Step 1 of 3: Open the dialog. Look at the New igloo button, top right.')
  })

  it('renders only bold and code, never markup', () => {
    expect(inline('Click **New igloo**, then `ls` <b>x</b>')).toEqual([
      { text: 'Click ' }, { text: 'New igloo', strong: true }, { text: ', then ' }, { text: 'ls', code: true }, { text: ' <b>x</b>' },
    ])
  })

  it('links only to https addresses and pages of Iglu', () => {
    expect(inline('See [the guide](https://wiki.firm.example/a) or [Learn](/learn).')).toEqual([
      { text: 'See ' }, { text: 'the guide', href: 'https://wiki.firm.example/a' }, { text: ' or ' }, { text: 'Learn', href: '/learn' }, { text: '.' },
    ])
    for (const bad of ['[x](javascript:alert(1))', '[x](//evil.example)', '[x](/\\evil.example)', '[x](http://a.example)', '[x](data:text/html,a)']) {
      expect(inline(bad).some((p) => p.href)).toBe(false)
    }
  })

  it('says where a person is in a tutorial', () => {
    const s: TutorialSummary = { ...tutorial }
    const p = { version: 2, status: 'completed' as const, step: 3, answers: {}, started_at: '', updated_at: '', score: 50 }
    expect(progressText(s)).toBe('5 min')
    expect(progressText({ ...s, progress: { ...p, status: 'in_progress' } })).toBe('In progress')
    expect(progressText({ ...s, progress: p })).toBe('Not passed (50%)')
    expect(progressText({ ...s, progress: { ...p, passed_version: 2 } })).toBe('Passed')
    expect(progressText({ ...s, quizzes: 0, progress: { ...p, passed_version: 2 } })).toBe('Done')
  })
})

describe('workspace tutorials', () => {
  it('counts the steps the agent reported and says where to open them', () => {
    const w = { id: 'jupyter-start', title: 'Notebooks', app: 'jupyterlab', steps: [{ id: 'basics', title: 'Basics', done: true }, { id: 'share', title: 'Share', done: false }] }
    expect(workspaceText(w)).toEqual({ progress: '1 of 2 steps done', opens: 'In JupyterLab: the tutorials folder, beside work.' })
    expect(workspaceText({ ...w, steps: w.steps.map((s) => ({ ...s, done: true })) }).progress).toBe('Done')
  })
})
