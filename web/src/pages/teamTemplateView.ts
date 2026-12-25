import type { TemplateStatus } from '../api/client'
import type { components } from '../api/schema'
import { bytesText } from './iglooPageView'

export type TeamTemplate = components['schemas']['TeamTemplate']
export type TeamTemplateVersion = components['schemas']['TeamTemplateVersion']
export type TeamTemplateOrigin = components['schemas']['TeamTemplateOrigin']
export type TemplatePublish = components['schemas']['TemplatePublish']
export type PublishTemplateChoices = components['schemas']['PublishTemplateChoices']

type Tone = 'running' | 'neutral' | 'info' | 'danger' | 'success'

/** Where the making of a team template is, in words. */
export const publishWord: Record<TemplatePublish['status'], { word: string; tone: Tone }> = {
  queued: { word: 'Waiting to start', tone: 'running' },
  copying: { word: 'Copying the igloo', tone: 'running' },
  cleaning: { word: 'Removing personal files', tone: 'running' },
  packing: { word: 'Making the template', tone: 'running' },
  scanning: { word: 'Scanning for vulnerabilities', tone: 'running' },
  waiting: { word: 'Waiting for approval', tone: 'info' },
  published: { word: 'Published', tone: 'success' },
  denied: { word: 'Denied', tone: 'danger' },
  withdrawn: { word: 'Withdrawn', tone: 'neutral' },
  failed: { word: 'Failed', tone: 'danger' },
}

/** Whether it still goes on, by itself or once someone answers. */
export const agoing = (status: TemplatePublish['status']) => !['published', 'denied', 'withdrawn', 'failed'].includes(status)

const and = new Intl.ListFormat('en', { type: 'conjunction' })

/** Whose answer is missing; empty when none is waited for. */
export function waitingFor(p: Pick<TemplatePublish, 'status' | 'groups'>): string {
  if (p.status !== 'waiting') return ''
  const open = p.groups.filter((g) => g.decision === 'none')
  const owned = open.filter((g) => g.owners > 0).map((g) => `of ${g.name}`)
  const alone = open.filter((g) => g.owners === 0).map((g) => g.name)
  return [owned.length && `Waits for an owner ${and.format(owned)}.`, alone.length && `Waits for an admin, because nobody else owns ${and.format(alone)}.`].filter(Boolean).join(' ')
}

const cleanedName: Record<components['schemas']['CleanedFiles']['kind'], string> = {
  history: 'Shell and program history',
  ssh: 'SSH keys and settings',
  git_credentials: 'Git sign-ins and identity',
  sign_ins: 'Sign-ins of other programs',
  dotfiles: 'Dotfiles',
  editor_settings: 'Editor settings and memory',
  personal_secrets: 'Personal secrets and scheduled work',
  agent_token: 'The igloo’s own keys',
  temporary_files: 'Caches, logs, containers and temporary files',
  work: 'The work folder and clones',
  git_remotes: 'Links and settings of the clones that stay',
  program_settings: 'Settings and data of Windows programs',
}

/** What was taken out of the copy of one kind: counts, never names. */
export const cleanedText = (c: components['schemas']['CleanedFiles']) => `${cleanedName[c.kind]}: ${c.files === 1 ? '1 file' : `${c.files} files`}, ${bytesText(c.bytes)}`

/** What became of a package of the official template. */
export const packageText = (p: components['schemas']['PackageChange']) =>
  p.was && p.now ? `${p.name} ${p.was} is now ${p.now}` : p.now ? `${p.name} ${p.now} added` : `${p.name} ${p.was} removed`

/** Who made a version and of what; an erased author or a deleted group is left out. */
export function madeBy(o: TeamTemplateOrigin): string {
  const who = [o.author && `by ${o.author}`, o.group && `in ${o.group}`].filter(Boolean).join(' ')
  return who ? `Made ${who}, based on ${o.based_on}` : `Based on ${o.based_on}`
}

/** The statuses an owner of its group can give a version. Only an admin lifts a block. */
export const statusesFor = (v: Pick<TeamTemplateVersion, 'status' | 'base_blocked'>): TemplateStatus[] =>
  v.status === 'blocked' ? [] : v.status === 'current' ? ['deprecated', 'blocked'] : v.base_blocked ? ['blocked'] : ['current', 'blocked']

/** What an igloo can be saved as. */
export const nextSaves = (templates: PublishTemplateChoices['templates']) => [
  { value: '', label: 'A new team template' },
  ...templates.map((t) => ({ value: t.id, label: `The next version of ${t.name} of ${t.group}, now at ${t.version}` })),
]

/** The part of the form that a refusal is about. */
export const problemField = (code: string): 'name' | 'groups' | 'other' =>
  ['name', 'bad_name', 'name_taken'].includes(code) ? 'name' : ['group', 'barrier', 'team_full'].includes(code) ? 'groups' : 'other'
