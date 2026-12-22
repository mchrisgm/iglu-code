import type { components } from '../api/schema'

export type TutorialDocument = components['schemas']['TutorialDocument']
export type DocumentStep = components['schemas']['TutorialDocumentStep']
export type AdminTutorial = components['schemas']['AdminTutorial']
export type AdminTutorialSummary = components['schemas']['AdminTutorialSummary']

export const idPattern = /^[a-z0-9]+(-[a-z0-9]+)*$/

/** Audiences in words, for the checkboxes and the preview. */
export const audienceWords: Record<string, string> = {
  everyone: 'Everyone',
  developer: 'Developers',
  analyst: 'Analysts',
  group_owner: 'Group owners',
  approver: 'Approvers',
  admin: 'Admins',
  compliance: 'Compliance',
  privacy_officer: 'Privacy officers',
}

export const blankStep = (): DocumentStep => ({ title: '' })

/** A new tutorial: one step, for everyone, 5 minutes. */
export const blankDocument = (): TutorialDocument => ({ id: '', version: 1, title: '', audience: ['everyone'], duration_min: 5, steps: [blankStep()] })

/** A copy of a tutorial to change: a free id ending in -copy, version 1. */
export function copyOf(doc: TutorialDocument, taken: string[]): TutorialDocument {
  let id = `${doc.id}-copy`.slice(0, 60)
  for (let n = 2; taken.includes(id); n++) id = `${doc.id}-copy-${n}`.slice(0, 60)
  return { ...structuredClone(doc), id, version: 1, title: `${doc.title} (copy)`.slice(0, 120) }
}

/** The steps with one moved by delta (−1 up, 1 down); out of range leaves them. */
export function moveStep(steps: DocumentStep[], i: number, delta: number): DocumentStep[] {
  const j = i + delta
  if (j < 0 || j >= steps.length) return steps
  const out = [...steps]
  ;[out[i], out[j]] = [out[j], out[i]]
  return out
}

/**
 * Whether a persona would be recommended the tutorial (spec §29.3): written
 * for everyone or for them. The policies that offer it are checked by the
 * server when it is shown.
 */
export const forPersona = (doc: TutorialDocument, persona: string) => doc.audience.includes('everyone') || doc.audience.includes(persona)

/** Who a preview can be read as: every audience but everyone, and someone in none of them. */
export const previewPersonas: [string, string][] = [...Object.entries(audienceWords).filter(([id]) => id !== 'everyone'), ['other', 'Someone else']]

/** Where a tutorial image is served from. */
export const imageURL = (id: string) => `/api/tutorial-images/${id}`

/** Mistakes to fix before saving, by field; the server checks the rest (CEL, prerequisites). */
export function problems(doc: TutorialDocument): Record<string, string> {
  const out: Record<string, string> = {}
  if (!idPattern.test(doc.id) || doc.id.length > 60) out.id = 'Use lower-case words joined by hyphens, at most 60 characters.'
  if (!doc.title.trim()) out.title = 'Give it a title.'
  if (doc.audience.length === 0) out.audience = 'Choose who it is for.'
  if (!(doc.duration_min >= 1 && doc.duration_min <= 120)) out.duration_min = 'From 1 to 120 minutes.'
  if (!(doc.version >= 1)) out.version = 'Version 1 or more.'
  if (doc.steps.length === 0) out.steps = 'Add a step.'
  doc.steps.forEach((s, i) => {
    const at = `step${i}`
    if (!s.title.trim()) out[`${at}.title`] = 'Give the step a title.'
    if (s.target && !s.where?.trim()) out[`${at}.where`] = 'Say where the element is in words, so the spotlight is never the only cue.'
    if (s.route && !s.route.startsWith('/')) out[`${at}.route`] = 'A page address starts with /.'
    if (s.image && !s.image_alt?.trim()) out[`${at}.image_alt`] = 'Say what the image shows, for people who cannot see it.'
    if (s.video && !s.video.startsWith('https://')) out[`${at}.video`] = 'A video address starts with https://.'
    if (s.video && !s.video_caption?.trim()) out[`${at}.video_caption`] = 'Give the video in words, for people who cannot see or hear it.'
    if (s.quiz) {
      if (!s.quiz.question.trim()) out[`${at}.quiz`] = 'Ask a question.'
      else if (s.quiz.options.filter((o) => o.trim()).length < 2) out[`${at}.quiz`] = 'Give two or more answers.'
      else if (!s.quiz.options[s.quiz.answer]?.trim()) out[`${at}.quiz`] = 'Choose the right answer.'
    }
  })
  return out
}

/** The document as the server takes it: empty optional fields left out. */
export function cleaned(doc: TutorialDocument): TutorialDocument {
  const steps = doc.steps.map((s) => {
    const out: DocumentStep = { title: s.title.trim() }
    for (const k of ['body', 'target', 'where', 'route', 'when', 'image', 'video'] as const) if (s[k]?.trim()) out[k] = s[k]!.trim()
    if (s.complete_when?.event) out.complete_when = Object.fromEntries(Object.entries(s.complete_when).filter(([k, v]) => k && v))
    if (s.quiz) out.quiz = { ...s.quiz, options: s.quiz.options.map((o) => o.trim()) }
    if (out.image) out.image_alt = s.image_alt?.trim()
    if (out.video) out.video_caption = s.video_caption?.trim()
    return out
  })
  const out: TutorialDocument = { ...doc, title: doc.title.trim(), steps }
  if (!out.summary?.trim()) delete out.summary
  if (!out.requires?.trim()) delete out.requires
  if (!out.prerequisites?.length) delete out.prerequisites
  return out
}
