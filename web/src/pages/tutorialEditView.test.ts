import { describe, expect, it } from 'vitest'
import { blankDocument, cleaned, copyOf, forPersona, moveStep, previewPersonas, problems, type TutorialDocument } from './tutorialEditView'

const doc: TutorialDocument = {
  id: 'handling-firm-data',
  version: 3,
  title: 'Handling firm data',
  audience: ['analyst'],
  duration_min: 6,
  steps: [{ title: 'One' }, { title: 'Two', quiz: { question: 'Q?', options: ['a', 'b'], answer: 1 } }],
}

describe('tutorial editor', () => {
  it('copies under a free id, at version 1', () => {
    const c = copyOf(doc, ['handling-firm-data-copy'])
    expect(c.id).toBe('handling-firm-data-copy-2')
    expect(c.version).toBe(1)
    expect(c.title).toBe('Handling firm data (copy)')
    c.steps[0].title = 'changed'
    expect(doc.steps[0].title).toBe('One')
  })

  it('moves steps within range only', () => {
    expect(moveStep(doc.steps, 0, 1).map((s) => s.title)).toEqual(['Two', 'One'])
    expect(moveStep(doc.steps, 0, -1)).toBe(doc.steps)
  })

  it('knows who it is recommended to', () => {
    expect(forPersona(doc, 'analyst')).toBe(true)
    expect(forPersona(doc, 'developer')).toBe(false)
    expect(forPersona({ ...doc, audience: ['everyone'] }, 'developer')).toBe(true)
  })

  it('finds what to fix before saving', () => {
    expect(problems(doc)).toEqual({})
    const bad = { ...blankDocument(), id: 'Bad Id', steps: [{ title: '', target: 'x' }, { title: 'q', quiz: { question: 'Q', options: ['a', ''], answer: 1 } }] }
    expect(Object.keys(problems(bad)).sort()).toEqual(['id', 'step0.title', 'step0.where', 'step1.quiz', 'title'])
  })

  it('leaves out empty optional fields', () => {
    const out = cleaned({ ...doc, summary: ' ', prerequisites: [], steps: [{ title: ' One ', body: '', target: 'x', where: 'there', complete_when: { event: '' } }] })
    expect(out).toEqual({ ...doc, steps: [{ title: 'One', target: 'x', where: 'there' }] })
  })
  it('needs words for a step image and keeps them with it', () => {
    const img = 'a'.repeat(64)
    const withImage = { ...doc, steps: [{ title: 'Look', image: img, image_alt: ' ' }] }
    expect(problems(withImage)['step0.image_alt']).toBeTruthy()
    const ok = cleaned({ ...doc, steps: [{ title: 'Look', image: img, image_alt: ' A chart ' }, { title: 'No image', image_alt: 'stale' }] })
    expect(ok.steps[0]).toEqual({ title: 'Look', image: img, image_alt: 'A chart' })
    expect(ok.steps[1]).toEqual({ title: 'No image' })
  })
})

it('needs https and words for a video, and drops stale words', () => {
  const at = (step: Partial<Parameters<typeof cleaned>[0]['steps'][number]>) => ({ id: 'a', version: 1, title: 'A', audience: ['everyone'], duration_min: 2, steps: [{ title: 'Watch', ...step }] }) as Parameters<typeof cleaned>[0]
  expect(problems(at({ video: 'http://x/a.mp4' }))['step0.video']).toBeTruthy()
  expect(problems(at({ video: 'https://x/a.mp4' }))['step0.video_caption']).toBeTruthy()
  expect(cleaned(at({ video_caption: 'stale' })).steps[0]).toEqual({ title: 'Watch' })
})

it('offers every audience a tutorial can be written for to preview as', () => {
  expect(previewPersonas.map(([id]) => id)).toEqual(['developer', 'analyst', 'group_owner', 'approver', 'admin', 'compliance', 'privacy_officer', 'other'])
})
