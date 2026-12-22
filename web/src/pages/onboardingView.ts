import type { components } from '../api/schema'

export type Onboarding = components['schemas']['Onboarding']
export type Help = components['schemas']['Help']
export type TutorialSummary = components['schemas']['TutorialSummary']
type StepID = Onboarding['steps'][number]['id']

/** What each getting-started step asks of the person (spec §29.1). */
export const stepText: Record<StepID, string> = {
  create: 'Create your first igloo',
  open: 'Open it in your browser',
  sample: 'Run a sample: make a project from a guided sample',
  finish: 'Save your work with Finish',
  site: 'Name a hosted site',
  data: 'Attach a data source',
}

/** Where Open and Finish on the checklist act: the first igloo of the person's own that can, if any. */
export function stepIgloos<T extends { id: string; practice?: unknown; status: string }>(
  igloos: T[],
  can: (status: T['status']) => { open: boolean; finish: boolean },
): { first?: T; open?: T; finish?: T } {
  const own = igloos.filter((i) => !i.practice)
  return { first: own[0], open: own.find((i) => can(i.status).open), finish: own.find((i) => can(i.status).finish) }
}

export type QuickStart = 'notebook' | 'code'

/** The Dashboard's quick-start buttons (spec §29.1), the persona's own first. */
export function quickStarts(persona: Onboarding['persona']): { id: QuickStart; label: string }[] {
  const code = { id: 'code', label: 'Code workspace' } as const
  const notebook = { id: 'notebook', label: 'Python notebook' } as const
  return persona === 'analyst' ? [notebook, code] : [code, notebook]
}

/** The tutorial that shows each step, where one does. */
export const stepTutorial: Partial<Record<StepID, string>> = {
  create: 'first-igloo',
  open: 'open-apps',
  finish: 'finish-and-resume',
  site: 'host-web-app',
}

/** The checklist stays on the Dashboard until every step is done or it is dismissed. */
export const checklistShown = (o: Onboarding) => !o.checklist_dismissed && o.steps.some((s) => !s.done)

/** "2 of 5 done". */
export const doneText = (o: Onboarding) => `${o.steps.filter((s) => s.done).length} of ${o.steps.length} done`

/** The welcome opens on first sign-in until it is taken or skipped. */
export const welcomeDue = (o: Onboarding) => o.welcome === 'pending'

/** The organisation's welcome message as paragraphs: a blank line starts a new one. */
export const paragraphs = (text: string) =>
  text
    .split(/\n\s*\n/)
    .map((p) => p.trim())
    .filter(Boolean)

/** The section to open first: the page's own, else the first. */
export const firstSection = (h: Help) => h.sections.find((s) => s.id === h.section) ?? h.sections[0]

/** A block of a help section: a paragraph, or a list of points or numbered steps. */
export type Block = { list?: 'points' | 'steps'; items: string[] }

/**
 * The markdown the user guide uses, as blocks to render as text: paragraphs
 * and "- " or "1. " lists whose items may wrap onto indented lines. Inline marks are
 * left for InlineText, so nothing reaches the page as HTML.
 */
export function blocks(md: string): Block[] {
  return md
    .split(/\n\s*\n/)
    .map((chunk) => chunk.split('\n').filter((l) => l.trim()))
    .filter((lines) => lines.length > 0)
    .map((lines) => {
      const mark = [/^- /, /^\d+\. /].find((m) => m.test(lines[0]))
      if (!mark) return { items: [lines.map((l) => l.trim()).join(' ')] }
      const items: string[] = []
      for (const l of lines) {
        if (mark.test(l)) items.push(l.replace(mark, '').trim())
        else items[items.length - 1] += ' ' + l.trim()
      }
      return { list: lines[0].startsWith('- ') ? 'points' : 'steps', items }
    })
}

/**
 * Whether a feature's "New to this?" chip shows (spec §29.3): nudges on by
 * policy and choice, this feature not dismissed, and the tutorial offered and
 * never started.
 */
export const nudgeShown = (o: Onboarding | undefined, feature: string, t: TutorialSummary | undefined) =>
  !!o && !!t && o.nudges && !o.nudges_dismissed.includes(feature) && !t.progress

/** For an address that asks for help (an editor's Help link, spec §12.20), the parameters to leave behind. */
export function helpAsked(params: URLSearchParams): URLSearchParams | undefined {
  if (params.get('help') !== '1') return undefined
  const rest = new URLSearchParams(params)
  rest.delete('help')
  rest.delete('source')
  return rest
}
