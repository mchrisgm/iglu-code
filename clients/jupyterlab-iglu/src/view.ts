/** What the igloo's agent serves (GET /v1/igloo, spec §12.20; Go: agentapi.EditorInfo), passed on by the server extension. */
export type EditorInfo = {
  igloo_id: string
  name: string
  status?: string
  template: string
  template_version: string
  template_update?: string
  apps: string[]
  cores: number
  memory_mb: number
  disk_gb: number
  idle_stop_at?: string
  /** report is absent from an older Iglu. */
  links: { igloo: string; finish: string; settings: string; save_points: string; help: string; host_port: string; rename_site: string; downloads?: string; report?: string }
  sources: { slug: string; name: string; kind: string; environment: string; mode: string; status: string; env_vars: string[]; snippets: Record<string, string> }[]
  discoverable: { name: string; kind: string; environment: string; url: string }[]
  ports: { port: number; process: string }[]
  sites: { name: string; state: string; url: string }[]
  /** run_url asks in the browser whether to run it; absent from older agents. */
  jobs: { name: string; next_run?: string; last_result: string; run_url?: string }[]
  tutorials: { id: string; title: string; required: boolean; done: boolean; url: string }[]
  /** The commands typed in the igloo's terminals are recorded (spec §12.13); absent when they are not. */
  commands_recorded?: boolean
}

/** How long before an idle stop JupyterLab warns, as Iglu's notice does. */
export const warnBefore = 10 * 60_000

/** The notice shown for as long as commands are recorded (spec §12.13), and what it means. */
export const recorded = { text: 'Commands recorded', tip: 'Commands typed in this igloo’s terminals are recorded, with known secrets hidden. Command auditors can read them, and have to give a reason each time.' }

const appNames: Record<string, string> = { vscode: 'VS Code', jupyterlab: 'JupyterLab', rstudio: 'RStudio', terminal: 'Terminal' }

export const appsText = (i: EditorInfo) => i.apps.map((a) => appNames[a] ?? a).join(', ')
export const sizeText = (i: EditorInfo) => `${i.cores} cores · ${Math.round(i.memory_mb / 1024)} GB memory · ${i.disk_gb} GB disk`
export const templateText = (i: EditorInfo) => `${i.template} ${i.template_version}` + (i.template_update ? ` · ${i.template_update} available` : '')

/** "Idle stop in 25 min", or nothing when idle stop is off. */
export function idleText(i: EditorInfo, now: number): string {
  if (!i.idle_stop_at) return ''
  return `Idle stop in ${Math.max(0, Math.ceil((Date.parse(i.idle_stop_at) - now) / 60_000))} min`
}

/** Whether to warn now: in the last ten minutes before the idle stop, once per stop time. */
export function shouldWarn(i: EditorInfo, now: number, warnedFor: string | undefined): boolean {
  if (!i.idle_stop_at || i.idle_stop_at === warnedFor) return false
  const left = Date.parse(i.idle_stop_at) - now
  return left > 0 && left <= warnBefore
}

const languages = [['python', 'Python'], ['r', 'R'], ['sql', 'SQL'], ['cli', 'Command line']] as const

/** The snippets a source has, in the order the picker offers them. */
export const snippetsOf = (s: { snippets: Record<string, string> }) => languages.filter(([l]) => s.snippets[l]).map(([l, label]) => ({ label, code: s.snippets[l] }))

/** "Name this port…": Iglu's host dialog, pre-filled with the port. */
export const namePortLink = (i: EditorInfo, port: number) => `${i.links.host_port}&port=${port}`

/** "Rename…": the site's own dialog in Iglu. */
export const renameSiteLink = (i: EditorInfo, site: string) => `${i.links.rename_site}&site=${encodeURIComponent(site)}`

const statusNames: Record<string, string> = { quarantined: 'under review', configuring: 'setting up' }

/** The igloo's state in words; nothing from an agent that does not say. */
export const stateText = (i: EditorInfo) => (i.status ? (statusNames[i.status] ?? i.status) : '')
