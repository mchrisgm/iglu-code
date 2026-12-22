import type { components } from '../api/schema'

export type TutorialSummary = components['schemas']['TutorialSummary']
export type Tutorial = components['schemas']['Tutorial']
export type TutorialStep = components['schemas']['TutorialStep']
export type TutorialProgress = components['schemas']['TutorialProgress']

/** An event a step can wait for (spec §29.3): its name and the values it carries. */
export type TutorialEvent = { event: string; data?: Record<string, string | undefined> }

/**
 * Whether an event completes a step. The event's name must match, and so must
 * every other value the step names, except `owner: me`: server events reach a
 * person only for their own actions.
 */
export function completes(step: TutorialStep, e: TutorialEvent): boolean {
  const want = step.complete_when
  if (!want || want.event !== e.event) return false
  return Object.entries(want).every(([k, v]) => k === 'event' || (k === 'owner' && v === 'me') || e.data?.[k] === v)
}

/** Where the person is: the step to show, by its place in the step list. */
export function placeOf(t: Tutorial): number {
  const at = t.progress && t.progress.version === t.version && t.progress.status === 'in_progress' ? t.progress.step : -1
  const i = t.step_list.findIndex((s) => s.index === at)
  return Math.max(0, i)
}

/** "Step 2 of 5", for the live region and the progress dots. */
export function stepText(place: number, total: number): string {
  return `Step ${place + 1} of ${total}`
}

/** Whether the step needs more than Next: an event, or a quiz answer. */
export function waits(step: TutorialStep): boolean {
  return Boolean(step.complete_when || step.quiz)
}

/** What the person needs to do, in words, for the live region. */
export function announce(t: Tutorial, place: number): string {
  const s = t.step_list[place]
  const where = s.where ? ` Look at ${s.where}.` : ''
  return `${t.title}. ${stepText(place, t.step_list.length)}: ${s.title}.${where}`
}

/** A piece of step text: plain, bold or code (the markdown tutorials use). */
export type Inline = { text: string; strong?: boolean; code?: boolean; href?: string }

/**
 * The small markdown subset step bodies use, as pieces to render as text:
 * **bold**, `code` and links to an https address or a page of Iglu. Anything
 * else stays as written, so no markup from a tutorial ever reaches the page as HTML.
 */
export function inline(md: string): Inline[] {
  const out: Inline[] = []
  // A path starts with one slash: "//host" and "/\host" leave the site.
  const re = /\*\*([^*]+)\*\*|`([^`]+)`|\[([^\]]+)\]\((https:\/\/[^\s)]+|\/(?![/\\])[^\s)\\]*)\)/g
  let last = 0
  for (let m = re.exec(md); m; m = re.exec(md)) {
    if (m.index > last) out.push({ text: md.slice(last, m.index) })
    out.push(m[1] !== undefined ? { text: m[1], strong: true } : m[2] !== undefined ? { text: m[2], code: true } : { text: m[3], href: m[4] })
    last = m.index + m[0].length
  }
  if (last < md.length) out.push({ text: md.slice(last) })
  return out
}

/** "5 min", "Done", "Step 3 of 6": a tutorial's state for lists. */
export function progressText(t: TutorialSummary): string {
  const p = t.progress
  if (p?.passed_version === t.version) return t.quizzes > 0 ? 'Passed' : 'Done'
  if (p?.status === 'completed' && p.version === t.version) return t.quizzes > 0 ? `Not passed (${p.score ?? 0}%)` : 'Done'
  if (p?.status === 'in_progress' && p.version === t.version) return 'In progress'
  return `${t.duration_min} min`
}

/** A tutorial inside the workspace and the steps the agent has reported (spec §29.3). */
export type WorkspaceTutorial = { id: string; title: string; app: string; steps: { id: string; title: string; done: boolean }[] }

/** Where to open a workspace tutorial, by its app. */
const opens: Record<string, string> = {
  vscode: 'In VS Code: Help → Welcome → Get started in your igloo.',
  jupyterlab: 'In JupyterLab: the tutorials folder, beside work.',
  rstudio: 'In RStudio: ~/tutorials in the Files pane.',
}

/** "2 of 5 steps done" and where to open it. */
export function workspaceText(w: WorkspaceTutorial): { progress: string; opens: string } {
  const done = w.steps.filter((s) => s.done).length
  return { progress: done === w.steps.length ? 'Done' : `${done} of ${w.steps.length} steps done`, opens: opens[w.app] ?? '' }
}
