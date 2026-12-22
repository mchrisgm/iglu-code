import type { EditorInfo } from './info'

/** How long before an idle stop the editor warns, as Iglu's notice does (spec §12.20). */
export const warnBefore = 10 * 60_000

/** One row of an Iglu panel. `context` names what the row's inline actions are. */
export type Row = { label: string; description?: string; tooltip?: string; command?: { id: string; args?: unknown[] }; context?: string; icon?: string }

/** The notice shown for as long as commands are recorded (spec §12.13), and what it means. */
export const recorded = { text: 'Commands recorded', tip: 'Commands typed in this igloo’s terminals are recorded, with known secrets hidden. Command auditors can read them, and have to give a reason each time.' }

const appNames: Record<string, string> = { vscode: 'VS Code', jupyterlab: 'JupyterLab', rstudio: 'RStudio', terminal: 'Terminal' }

/** Minutes until the idle stop, rounded up; undefined when idle stop is off. */
export function idleMinutes(info: EditorInfo, now: number): number | undefined {
  if (!info.idle_stop_at) return undefined
  return Math.max(0, Math.ceil((Date.parse(info.idle_stop_at) - now) / 60_000))
}

const statusNames: Record<string, string> = { quarantined: 'under review', configuring: 'setting up' }

/** The igloo's state in words; nothing from an agent that does not say. */
export const stateText = (info: EditorInfo) => (info.status ? (statusNames[info.status] ?? info.status) : '')

/** "risk-model · running · idle stop in 25 min" for the status bar. */
export function statusText(info: EditorInfo, now: number): string {
  const mins = idleMinutes(info, now)
  return [info.name, stateText(info), mins === undefined ? '' : `idle stop in ${mins} min`].filter(Boolean).join(' · ')
}

/** Whether to warn now about the idle stop: inside the last ten minutes, once per stop time. */
export function shouldWarn(info: EditorInfo, now: number, warnedFor: string | undefined): boolean {
  if (!info.idle_stop_at || info.idle_stop_at === warnedFor) return false
  const left = Date.parse(info.idle_stop_at) - now
  return left > 0 && left <= warnBefore
}

/** One warning per repository whose pinned versions the policy does not allow (spec §12.22), leaving out those already said. */
export function pinWarnings(info: EditorInfo, said: ReadonlySet<string>): string[] {
  const byDir = new Map<string, string[]>()
  for (const f of info.fallbacks ?? []) {
    byDir.set(f.dir, [...(byDir.get(f.dir) ?? []), `${f.lang} ${f.pinned} is pinned but not allowed; ${f.used} is used instead.`])
  }
  return [...byDir].map(([dir, lines]) => `${dir}: ${lines.join(' ')}`).filter((m) => !said.has(m))
}

const size = (i: EditorInfo) => `${i.cores} cores · ${Math.round(i.memory_mb / 1024)} GB memory · ${i.disk_gb} GB disk`

/** The Igloo panel: apps, size, template version and update, and the links into Iglu. */
export function iglooRows(info: EditorInfo): Row[] {
  return [
    { label: 'Apps', description: info.apps.map((a) => appNames[a] ?? a).join(', '), icon: 'window' },
    { label: 'Size', description: size(info), icon: 'server' },
    {
      label: 'Template',
      description: `${info.template} ${info.template_version}` + (info.template_update ? ` · ${info.template_update} available` : ''),
      tooltip: info.template_update ? `A newer version, ${info.template_update}, is available. Move to it from the igloo in Iglu.` : undefined,
      icon: info.template_update ? 'arrow-circle-up' : 'package',
    },
    ...(info.commands_recorded ? [{ label: recorded.text, tooltip: recorded.tip, icon: 'record' }] : []),
    { label: 'Finish…', tooltip: 'Save the igloo and stop it, in Iglu', command: { id: 'iglu.finish' }, icon: 'check' },
    { label: 'Settings', tooltip: 'Change the igloo’s settings, in Iglu', command: { id: 'iglu.settings' }, icon: 'settings-gear' },
    { label: 'Save points', tooltip: 'See and use the igloo’s save points, in Iglu', command: { id: 'iglu.savePoints' }, icon: 'history' },
    ...(info.links.downloads ? [{ label: 'Downloads', tooltip: 'Take files out of the igloo, in Iglu', command: { id: 'iglu.downloads' }, icon: 'cloud-download' }] : []),
  ]
}

/** The Data panel: each attached source with its environment, mode and status. */
export function dataRows(info: EditorInfo): Row[] {
  const ask: Row[] = (info.discoverable ?? []).map((s, i) => ({ label: s.name, description: `${s.environment} · Request access`, tooltip: 'Ask for this data source in Iglu', command: { id: 'iglu.requestAccess', args: [i] }, icon: 'lock' }))
  if (info.sources.length === 0) return [{ label: 'No data sources are attached to this igloo.' }, ...ask]
  return [...info.sources.map((s, i) => ({
    label: s.name,
    description: `${s.environment} · ${s.mode} · ${s.status}`,
    tooltip: `${s.kind}. Environment variables: ${s.env_vars.join(', ') || 'none'}`,
    context: 'iglu.source',
    command: { id: 'iglu.copySnippet', args: [i] },
    icon: 'database',
  })), ...ask]
}

/** The Hosting panel: detected ports, then the igloo's sites. */
export function hostingRows(info: EditorInfo): Row[] {
  const rows: Row[] = info.ports.map((p, i) => ({ label: `Port ${p.port}`, description: p.process, context: 'iglu.port', command: { id: 'iglu.namePort', args: [i] }, tooltip: 'Name this port… (opens Iglu)', icon: 'plug' }))
  rows.push(...info.sites.map((s, i) => ({ label: s.name, description: s.state, context: 'iglu.site', command: { id: 'iglu.openSite', args: [i] }, icon: 'globe' })))
  return rows.length > 0 ? rows : [{ label: 'Nothing is listening and the igloo has no sites.' }]
}

/** "Name this port…": Iglu's host dialog, pre-filled with the port. */
export const namePortLink = (info: EditorInfo, port: number) => `${info.links.host_port}&port=${port}`

/** "Rename…": the site's own dialog in Iglu. */
export const renameSiteLink = (info: EditorInfo, site: string) => `${info.links.rename_site}&site=${encodeURIComponent(site)}`

/** The status bar's way back to the igloo's Hosting tab (spec §24.6); nothing while it hosts no site. */
export const hostedSites = (info: EditorInfo) =>
  info.sites.length > 0 ? { text: `Hosted sites (${info.sites.length})`, url: `${info.links.igloo.split('?')[0]}?tab=hosting&source=editor` } : undefined

/** The Jobs panel; "Run now…" asks in Iglu, in the owner's own session (spec §12.20). */
export function jobRows(info: EditorInfo, format: (iso: string) => string): Row[] {
  if (info.jobs.length === 0) return [{ label: 'This igloo has no jobs.' }]
  return info.jobs.map((j, i) => ({
    label: j.name,
    description: [j.next_run && `next ${format(j.next_run)}`, j.last_result && `last: ${j.last_result}`].filter(Boolean).join(' · '),
    ...(j.run_url && { context: 'iglu.job', command: { id: 'iglu.runJob', args: [i] }, tooltip: 'Run now… (opens Iglu)' }),
    icon: 'clock',
  }))
}

/** The owner's tutorials, required ones first, in the order the Learn panel shows them. */
export const tutorialsOf = (info: EditorInfo) => [...info.tutorials].sort((a, b) => Number(b.required) - Number(a.required))

/** The Learn panel: the walkthrough, then the owner's tutorials, each opening in Iglu. */
export function learnRows(info: EditorInfo): Row[] {
  return [
    { label: 'Get started in your igloo', command: { id: 'workbench.action.openWalkthrough', args: ['iglu.iglu#iglu.start'] }, icon: 'mortar-board' },
    ...tutorialsOf(info).map((t, i) => ({ label: t.title, description: [t.required && 'required', t.done && 'done'].filter(Boolean).join(' · '), tooltip: 'Open this tutorial in Iglu', command: { id: 'iglu.openTutorial', args: [i] }, icon: t.done ? 'pass' : 'circle-large-outline' })),
  ]
}

const languages = [['python', 'Python'], ['r', 'R'], ['sql', 'SQL'], ['cli', 'Command line']] as const

/** The snippets a source has, in the order the picker offers them. */
export const snippetsOf = (s: { snippets: Record<string, string> }) => languages.filter(([l]) => s.snippets[l]).map(([l, label]) => ({ label, code: s.snippets[l] }))

/** What a connection test found, in words. */
export const testText = (name: string, t: { ok: boolean; check: string; detail: string; latency_ms: number }) =>
  t.ok ? `${name}: ${t.check} worked in ${t.latency_ms} ms.` : `${name}: the test failed. ${t.detail}`
