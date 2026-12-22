import type { components } from '../api/schema'
import type { Picks } from './NewIglooData'
import { line, suggestName, type Form as SiteForm } from './hostingView'
import { work, type Form as JobForm } from './jobsView'

export type RepoConfig = components['schemas']['RepoConfig']
export type IglooSetup = components['schemas']['IglooSetup']
export type SetupStep = components['schemas']['IglooSetupStep']
type Problem = components['schemas']['RepoConfigProblem']

/** What the new-igloo dialog holds that a repository's file can suggest (spec §11.1). */
export type Choice = { settings: Record<string, unknown>; template: string; langs: Record<string, string>; data: Picks }
/** The dialog's choices, with the repository's suggestion that was merged into them and what stood there before. */
export type Draft = Choice & { suggestion?: { was: Choice; gave: Omit<Choice, 'template'> & { template?: string } } }

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

/** The choices with a repository's requests as defaults: a list adds to what is chosen, anything else takes its place. */
export function suggest(now: Draft, c: Pick<RepoConfig, 'settings' | 'template_id' | 'runtimes' | 'data'>): Draft {
  const added = (key: string, v: unknown) => {
    const had = now.settings[key]
    return Array.isArray(v) ? [...new Set([...(Array.isArray(had) ? had : []), ...v])] : v
  }
  const gave = {
    settings: Object.fromEntries(Object.entries(c.settings).map(([key, v]) => [key, added(key, v)])),
    template: c.template_id,
    langs: c.runtimes,
    data: Object.fromEntries(c.data.map((d) => [d.source, d.mode])),
  }
  return {
    settings: { ...now.settings, ...gave.settings },
    template: gave.template ?? now.template,
    langs: { ...now.langs, ...gave.langs },
    data: { ...now.data, ...gave.data },
    suggestion: { was: now, gave },
  }
}

/** The choices without the repository's suggestion. What the person changed since stays as they put it. */
export function unsuggest(now: Draft): Draft {
  if (!now.suggestion) return now
  const { was, gave } = now.suggestion
  const back = <T>(n: Record<string, T>, w: Record<string, T>, g: Record<string, T>) =>
    Object.fromEntries(Object.entries(n).flatMap(([k, v]): [string, T][] => (!(k in g) || !same(v, g[k]) ? [[k, v]] : k in w ? [[k, w[k]]] : [])))
  return {
    settings: back(now.settings, was.settings, gave.settings),
    template: gave.template && now.template === gave.template ? was.template : now.template,
    langs: back(now.langs, was.langs, gave.langs),
    data: back(now.data, was.data, gave.data),
  }
}

/** Whether a choice still stands as the repository suggested it, so it carries the chip. */
export function suggested(d: Draft, part: 'settings' | 'langs' | 'data', key: string): boolean {
  const gave: Record<string, unknown> | undefined = d.suggestion?.gave[part]
  return !!gave && key in gave && same(d[part][key], gave[key])
}

export type Refused = { field: string; values: string[]; messages: string[] }

/** What the repository asks for that the person may not have, one entry for each setting it falls under. */
export function refusals(list: RepoConfig['refused']): Refused[] {
  const out: Refused[] = []
  for (const r of list) {
    const at = out.find((x) => x.field === r.field) ?? out[out.push({ field: r.field, values: [], messages: [] }) - 1]
    at.values.push(r.value)
    if (!at.messages.includes(r.message)) at.messages.push(r.message)
  }
  return out
}

/** The value an access request starts from: what the person has, with what the repository asks for. */
export function askValue(type: string, has: unknown, r: Refused): unknown {
  if (type === 'int') return parseInt(r.values[0], 10)
  if (type === 'list') return [...new Set([...(Array.isArray(has) ? has : []), ...r.values])]
  if (r.field !== 'runtimes.allowed') return has
  // "python 3.12" asks for every 3.12 release, as the file does.
  const versions = { ...(has as Record<string, string[]> | undefined) }
  for (const [lang, v] of r.values.map((x) => x.split(' '))) versions[lang] = [...new Set([...(versions[lang] ?? []), v.split('.').length < 3 ? `${v}.*` : v])]
  return versions
}

/** "Line 4, setup[0].run: must be a list": where a problem is in the file, and what it is. */
export function problemText(p: Problem): string {
  const where = [p.line ? `Line ${p.line}` : '', p.path].filter(Boolean).join(', ')
  return where ? `${where}: ${p.message}` : p.message
}

type Tone = 'running' | 'neutral' | 'info' | 'danger' | 'success'
const steps: Record<SetupStep['state'], { label: string; tone: Tone }> = {
  waiting: { label: 'Waiting', tone: 'neutral' },
  running: { label: 'Running', tone: 'running' },
  succeeded: { label: 'Done', tone: 'success' },
  failed: { label: 'Failed', tone: 'danger' },
  timed_out: { label: 'Timed out', tone: 'danger' },
  cancelled: { label: 'Stopped', tone: 'neutral' },
}
/** A setup step's state in words, with the badge tone that goes with it. */
export const stepState = (s: SetupStep['state']) => steps[s]

/** Whether the setup still has something to do, so the page looks again soon. */
export const settingUp = (s?: { state: IglooSetup['state'] }) => s?.state === 'pending' || s?.state === 'running'

/** How the setup stands, in a sentence. */
export function setupText(s: Pick<IglooSetup, 'state' | 'steps' | 'repo'>, running: boolean): string {
  const at = s.steps.findIndex((x) => x.state !== 'succeeded')
  const step = s.steps[at] ? `Step ${at + 1} of ${s.steps.length}, ${s.steps[at].name},` : 'The setup'
  switch (s.state) {
    case 'pending':
      return running ? 'Starting.' : 'Starts once the igloo runs.'
    case 'running':
      return `${step} is running.`
    case 'failed':
      return `${step} failed. The igloo runs without the rest.`
    case 'undone':
      return `A reset removed what the steps did. Clone ${s.repo} again, and they run again.`
    default:
      return s.steps.length === 1 ? 'Its step is done.' : `All ${s.steps.length} steps are done.`
  }
}

/** The work folder's path of the repository a setup came from. */
const folder = (s: Pick<IglooSetup, 'dir'>) => `${work}/${s.dir}`

/** The host dialog filled in from a site the repository suggests: private, and started by Iglu only where that is allowed. */
export const siteStart = (site: components['schemas']['RepoSite'], setup: Pick<IglooSetup, 'dir'>, managed: boolean): Partial<SiteForm> => ({
  type: 'live_port',
  port: String(site.port),
  name: suggestName({ process: site.label, port: site.port }),
  exposure: 'private',
  ...(managed && site.start?.length ? { command: line(site.start), workdir: folder(setup) } : {}),
})

/** The job editor filled in from a job the repository suggests, with no schedule (spec §23.4). */
export const jobStart = (job: components['schemas']['RepoJob'], setup: Pick<IglooSetup, 'dir'>): Partial<JobForm> => ({
  name: job.name,
  program: job.run[0],
  args: job.run.slice(1),
  workdir: folder(setup),
})
