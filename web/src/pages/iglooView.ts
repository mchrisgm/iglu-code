import type { components } from '../api/schema'
import { bytesText } from './iglooPageView'
import { dueWords } from './reviewView'
import { dateFormat, timeZone } from '../time'

export type Igloo = components['schemas']['Igloo']
export type IglooStatus = Igloo['status']
type Repo = components['schemas']['CloneRequest']
type UnsavedRepo = components['schemas']['UnsavedRepo']
type Settings = Record<string, unknown>

const labels: Record<IglooStatus, string> = {
  waiting: 'Waiting',
  queued: 'Queued',
  creating: 'Creating',
  starting: 'Starting',
  configuring: 'Configuring',
  cloning: 'Cloning',
  running: 'Running',
  stopping: 'Stopping',
  stopped: 'Stopped',
  saving: 'Saving',
  saved: 'Saved',
  restoring: 'Restoring',
  moving: 'Moving',
  archived: 'Archived',
  quarantined: 'Quarantined',
  error: 'Error',
  deleting: 'Deleting',
}

/** The status in words, shown beside its icon. */
export const statusLabel = (s: IglooStatus) => labels[s]

/** Warm for running, red for trouble, blue while something is happening. */
export function statusTone(s: IglooStatus): 'running' | 'neutral' | 'info' | 'danger' {
  if (s === 'running') return 'running'
  if (s === 'error' || s === 'quarantined') return 'danger'
  return busy(s) ? 'info' : 'neutral'
}

const settled: IglooStatus[] = ['running', 'stopped', 'saved', 'archived', 'quarantined', 'error']

/** Whether the igloo is on its way somewhere, so its card should be refreshed. */
export const busy = (s: IglooStatus) => !settled.includes(s)

/** Which card buttons apply: the server refuses the rest anyway. A start or resume waiting for team capacity is not offered again. */
export const actions = (s: IglooStatus, waiting = false) => ({
  edit: s === 'running' || s === 'stopped' || s === 'saved',
  start: !waiting && (s === 'stopped' || s === 'saved' || s === 'archived'),
  open: s === 'running',
  stop: s === 'running',
  // Stop on an igloo in error shuts down what still runs, so it can start again (spec §12.2).
  retry: s === 'error',
  finish: s === 'running',
  savePoints: s === 'running' || s === 'stopped' || s === 'saved',
  remove: !busy(s) && s !== 'quarantined',
})

/** What the owner reads while security looks at their igloo (spec §15.2). */
export const underReview = 'This igloo is under review by IT. You can’t open, start, delete or share it until IT releases it.'

/** An igloo that runs although a setup step of its repository failed (spec §11.1). */
export const setupFailed = (i: Pick<Igloo, 'status' | 'setup'>) => i.status === 'running' && i.setup?.state === 'failed'

/** The badge: the status, or Host unavailable while its node is offline (spec §15.3). */
export const badgeOf = (i: Pick<Igloo, 'status' | 'setup' | 'host_unavailable' | 'programs_saved'>): { label: string; tone: ReturnType<typeof statusTone> } =>
  i.host_unavailable
    ? { label: 'Host unavailable', tone: 'danger' }
    : setupFailed(i)
      ? { label: `${statusLabel(i.status)} (setup failed)`, tone: 'danger' }
      : { label: i.programs_saved ? 'Saved with programs running' : statusLabel(i.status), tone: statusTone(i.status) }

export type WorkspaceKind = components['schemas']['WorkspaceKind']

/** What an igloo is (spec §12.18). */
export const kindName: Record<WorkspaceKind, string> = { lxc: 'Container', vm_linux: 'Linux virtual machine', vm_windows: 'Windows virtual machine' }

/** A virtual machine whose memory is saved with it, so its programs run on after Resume (spec §12.18). */
export const keepsPrograms = (i: Pick<Igloo, 'workspace_kind' | 'settings'>) => i.workspace_kind !== 'lxc' && i.settings['saving.vm_ram_snapshots'] === true

/** What the owner reads while their igloo's server is down. */
export const hostDown =
  'The server this igloo runs on is not answering. An administrator will bring it back or move the igloo to another server; changes since its last save point may be lost.'

/** A saved or archived igloo resumes where Finish work left it (spec §12.8). */
export const startLabel = (s: IglooStatus) => (s === 'saved' || s === 'archived' ? 'Resume' : 'Start')

type Archive = NonNullable<Igloo['archive']>

/** An archive's owner was warned that it is deleted soon (spec §12.8: 14 days before). */
export const archiveEndsSoon = (a: Archive, now: Date) => !!a.deletes_at && new Date(a.deletes_at).getTime() - now.getTime() <= 14 * 86_400_000

/** Past its lifetime an igloo does not start again (spec §12.5). */
export function lifetimeOver(createdAt: string, settings: Settings, now: Date): boolean {
  const days = settings['igloos.max_lifetime_days']
  return typeof days === 'number' && days > 0 && new Date(createdAt).getTime() + days * 24 * hour <= now.getTime()
}

/** What an archived igloo's owner reads about its archive. */
export function archiveText(a: Archive, over: boolean): string {
  const day = (at: string) => dateFormat({ dateStyle: 'medium' }).format(new Date(at))
  const kept = `Archived on ${day(a.archived_at)}, taking ${bytesText(a.size_bytes)}.`
  if (over) return `${kept} Its lifetime is over, so it can’t resume.${a.deletes_at ? ` It is deleted on ${day(a.deletes_at)}: ask an administrator before then if you still need its files.` : ''}`
  return `${kept} Resuming it takes a few minutes.${a.deletes_at ? ` It is deleted on ${day(a.deletes_at)} unless you resume it before then.` : ''}`
}

/** "api on fix: 1 changed file, 3 commits not pushed". */
export function unsavedText(r: UnsavedRepo): string {
  const held = []
  if (r.changed > 0) held.push(`${r.changed} changed ${r.changed === 1 ? 'file' : 'files'}`)
  if (r.unpushed > 0) held.push(`${r.unpushed} ${r.unpushed === 1 ? 'commit' : 'commits'} not pushed`)
  if (r.elsewhere > 0) held.push(`${r.elsewhere} ${r.elsewhere === 1 ? 'commit' : 'commits'} not pushed on other branches or stashed`)
  return `${r.branch ? `${r.dir} on ${r.branch}` : r.dir}: ${held.join(', ')}`
}

const gb = (mb: number) => `${Number((mb / 1024).toFixed(1))} GB`

/** "2 cores · 4 GB memory · 20 GB disk", from the stored settings. */
export function sizeText(settings: Settings): string {
  const cores = settings['igloos.cores'], memory = settings['igloos.memory_mb'], disk = settings['igloos.disk_gb']
  if (typeof cores !== 'number' || typeof memory !== 'number' || typeof disk !== 'number') return ''
  return `${cores} ${cores === 1 ? 'core' : 'cores'} · ${gb(memory)} memory · ${disk} GB disk`
}

/** The repositories it was made with, in a few words. */
export function repoText(repos: Repo[]): string {
  if (repos.length === 0) return 'Blank workspace'
  const first = repos[0].branch ? `${repos[0].repo} (${repos[0].branch})` : repos[0].repo
  return repos.length === 1 ? first : `${repos[0].repo} and ${repos.length - 1} more`
}

/** The policy versions behind an igloo (spec §13.2): "Dev-Standard v7, Contractors v2". */
export const policyText = (policies: Igloo['policy_versions']): string => policies.map((p) => `${p.name} v${p.version}`).join(', ')

const hour = 3_600_000

/** How long is left before Iglu saves and stops it for good (spec §12.5). */
export function lifetimeText(createdAt: string, settings: Settings, now: Date): string {
  const days = settings['igloos.max_lifetime_days']
  if (typeof days !== 'number' || days <= 0) return 'No time limit'
  const left = new Date(createdAt).getTime() + days * 24 * hour - now.getTime()
  if (left <= 0) return 'Lifetime over'
  if (left < 48 * hour) {
    const hours = Math.max(1, Math.round(left / hour))
    return `Ends in ${hours} ${hours === 1 ? 'hour' : 'hours'}`
  }
  return `Ends in ${Math.floor(left / (24 * hour))} days`
}

/** What a practice igloo is and when it goes (spec §29.3). */
export function practiceText(deletesAt: string, now: Date): string {
  const left = new Date(deletesAt).getTime() - now.getTime()
  if (left <= 0) return 'Being deleted, with everything in it.'
  const hours = Math.max(1, Math.round(left / hour))
  return `Deleted in ${hours} ${hours === 1 ? 'hour' : 'hours'}, with everything in it.`
}

type SavePoint = components['schemas']['SavePoint']

const kinds: Record<SavePoint['kind'], string> = {
  base: 'As first set up',
  save: 'Saved',
  auto: 'Autosave',
  forensic: 'Kept for review',
  other: 'Taken outside Iglu',
}

/** What a save point is, in words. */
export const savePointKind = (k: SavePoint['kind']) => kinds[k]

/** Save points newest first, as a person looks for the latest. */
export const savePointRows = <P extends SavePoint>(points: P[]) => [...points].reverse()

/** "Backup 17 Dec 02:14", as the Save points list names a backup (spec §15.3). */
export const backupTitle = (at: Date) =>
  `Backup ${at.toLocaleString('en-GB', { timeZone: timeZone(), day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }).replace(',', '')}`

/** What the last verify job found of a backup, if one has looked. */
export function verifyText(v?: 'ok' | 'failed'): string {
  return v === 'ok' ? 'Verified' : v === 'failed' ? 'Verification failed' : ''
}

/** What the owner's backup policy means for this igloo. */
export function backupScheduleText(schedule: 'off' | 'daily' | 'weekly'): string {
  if (schedule === 'daily') return 'Backed up every night, kept as your policy says.'
  if (schedule === 'weekly') return 'Backed up every week, kept as your policy says.'
  return 'This igloo is not backed up. An admin decides which igloos are.'
}

/** "alpha-restored", cut to fit the 64 characters a name may have. */
export const restoredName = (name: string) => `${name.slice(0, 64 - '-restored'.length)}-restored`

/** Only named saves and autosaves can be deleted; the server keeps the rest. */
export const deletable = (k: SavePoint['kind']) => k === 'save' || k === 'auto'

/** The warning on an igloo whose template version is blocked (spec §12.7). */
export function blockedText(until: string, now: Date, archived = false): string {
  const end = new Date(until)
  if (archived && end <= now) return 'Its template version is blocked, so it can’t resume. Ask an administrator if you need its files.'
  if (end <= now) return 'Its template version is blocked, so it stays stopped. Move it to a newer version.'
  const day = dateFormat({ dateStyle: 'medium' }).format(end)
  if (archived) return `Its template version is blocked. From ${day} it can’t resume: resume it before then and move it to a newer version.`
  return `Its template version is blocked. It will be saved and stopped on ${day}. Move it to a newer version before then.`
}

/** A name for the igloo a move makes: the old name with the first free -2, -3… (spec §12.7). */
export function moveName(name: string, taken: string[]): string {
  for (let n = 2; ; n++) {
    const suffix = `-${n}`
    const next = name.slice(0, 64 - suffix.length).replace(/-+$/, '') + suffix
    if (!taken.includes(next)) return next
  }
}

const appNames: Record<string, string> = { vscode: 'VS Code', jupyterlab: 'JupyterLab', rstudio: 'RStudio', terminal: 'Terminal', desktop: 'Desktop' }

/** A workspace app as people know it (spec §12.15). */
export const appName = (app: string) => appNames[app] ?? app

/** The dialogs an editor's deep link may open on an igloo's card (spec §12.20). */
export type EditorAction = 'finish' | 'settings' | 'save-points'

/** The igloo and dialog a deep link from an editor asks for, if it names one Iglu knows. */
export function editorAction(params: URLSearchParams): { igloo: string; action: EditorAction } | undefined {
  const igloo = params.get('igloo')
  const action = params.get('action')
  if (!igloo || params.get('source') !== 'editor') return undefined
  return action === 'finish' || action === 'settings' || action === 'save-points' ? { igloo, action } : undefined
}

/** The dialogs an editor's deep link may open on the igloo's page, pre-filled (spec §12.20). */
export type PageAction = { editor: boolean } & ({ action: 'host-port'; port: number } | { action: 'rename-site'; site: string } | { action: 'request-access'; data: string } | { action: 'run-job'; job: string } | { action: 'report-problem' })

/** What the address of an igloo's page asks for, if it is something Iglu knows. Each only opens a dialog to send by hand. */
export function editorPageAction(params: URLSearchParams): PageAction | undefined {
  const editor = params.get('source') === 'editor'
  switch (params.get('action')) {
    case 'host-port': {
      const port = Number(params.get('port'))
      return Number.isInteger(port) && port >= 1 && port <= 65535 ? { action: 'host-port', port, editor } : undefined
    }
    case 'rename-site': {
      const site = params.get('site')
      return site ? { action: 'rename-site', site, editor } : undefined
    }
    case 'request-access': {
      const data = params.get('data')
      return data ? { action: 'request-access', data, editor } : undefined
    }
    case 'run-job': {
      const job = params.get('job')
      return job ? { action: 'run-job', job, editor } : undefined
    }
    case 'report-problem':
      return { action: 'report-problem', editor }
  }
}

/** Whether the card can open the dialog now, as its buttons would. */
export const editorActionOpen = (action: EditorAction, can: ReturnType<typeof actions>) =>
  action === 'finish' ? can.finish : action === 'settings' ? can.edit : can.savePoints

const actionNames: Record<EditorAction, string> = { finish: 'finish work on', settings: 'change the settings of', 'save-points': 'see the save points of' }

/** Why the deep link's dialog did not open. */
export const editorActionRefused = (action: EditorAction, name: string, status: IglooStatus) =>
  `You can’t ${actionNames[action]} ${name} while it is ${statusLabel(status).toLowerCase()}.`

/** "Position 2 in the queue. It gives up at 14:30 if no room frees up." (spec §12.9). */
export function waitText(position: number, until: string): string {
  const at = new Date(until).toLocaleTimeString('en-GB', { timeZone: timeZone(), hour: '2-digit', minute: '2-digit' })
  return `${position > 0 ? `Position ${position} in the queue. ` : ''}It gives up at ${at} if no room frees up.`
}

/** Its repository's setup steps still run, or are about to (spec §11.1). */
const settingUp = (i: Partial<Pick<Igloo, 'setup'>>) => i.setup?.state === 'pending' || i.setup?.state === 'running'

/** How often the dashboard asks again (spec §29): 2 s while anything is on its way, else 30 s. */
export const pollEvery = (igloos: ({ status: IglooStatus; waiting?: unknown } & Partial<Pick<Igloo, 'setup'>>)[]) =>
  igloos.some((i) => busy(i.status) || i.waiting || (i.status === 'running' && settingUp(i))) ? 2000 : 30_000

const sectionNames = ['Running', 'Saved', 'Archived', 'Quarantined'] as const

/** The Dashboard's sections (spec §29). Running holds all that is up, coming or going, or failed. */
export function sectionsOf<T extends { status: IglooStatus }>(igloos: T[]) {
  const of = (s: IglooStatus) => (s === 'saved' || s === 'stopped' ? 'Saved' : s === 'archived' ? 'Archived' : s === 'quarantined' ? 'Quarantined' : 'Running')
  return sectionNames.map((name) => ({ name, igloos: igloos.filter((i) => of(i.status) === name) })).filter((s) => s.igloos.length > 0)
}

/** What the newest scan of a card's template found, in words beside its dot. */
export function vulnText({ critical, high }: { critical: number; high: number }): string {
  const parts = [critical > 0 && `${critical} critical`, high > 0 && `${high} high`].filter(Boolean)
  return `Template has ${parts.join(' and ')} ${critical + high === 1 ? 'vulnerability' : 'vulnerabilities'}`
}

/** What waits for the person (spec §29): approvals to decide, and their soonest access review. */
export function pendingItems(approvals: number, reviewsDue: string[], now: Date) {
  const out: { to: string; text: string }[] = []
  if (approvals > 0) out.push({ to: '/approvals', text: `${approvals} ${approvals === 1 ? 'approval' : 'approvals'} waiting` })
  const soonest = [...reviewsDue].sort()[0]
  if (soonest) out.push({ to: '/reviews', text: `Access review ${dueWords(soonest, now.getTime()).toLowerCase()}` })
  return out
}

/** Who a card's site chip says may open the site, for people who cannot see its icon. */
export const chipReach = (v: { exposure: string; include_collaborators: boolean }) =>
  v.exposure === 'firm' ? 'everyone at the firm' : v.exposure === 'iglu_users' ? 'people you name' : v.include_collaborators ? 'you and your project' : 'only you'

/** What people are told where commands are recorded (spec §12.13), in the setup dialog and on the igloo's page. */
export const recordingText = (days: number) =>
  `Commands typed in this igloo’s terminals are recorded, with known secrets hidden. Command auditors can read them for ${days} ${days === 1 ? 'day' : 'days'}, and have to give a reason each time.`

/** The same for a Windows igloo, whose desktop is recorded too (spec §12.18). */
export function windowsRecordingText(desktop: number, commands: number) {
  const days = (n: number) => `${n} ${n === 1 ? 'day' : 'days'}`
  const kept = desktop === commands ? `see both for ${days(desktop)}` : `watch the desktop for ${days(desktop)} and read the commands for ${days(commands)}`
  return `What this igloo’s desktop shows is recorded, but not the keys you press, and so are the commands typed in PowerShell, with known secrets hidden. Command auditors can ${kept}, and have to give a reason each time.`
}
