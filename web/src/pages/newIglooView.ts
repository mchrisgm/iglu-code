import type { Entitlement, SettingCategory, SettingDefinition } from '../api/client'
import type { components } from '../api/schema'
import { askedText } from './gpuView'
import { setupFailed, type Igloo, type IglooStatus, type WorkspaceKind } from './iglooView'
import { settingUp } from './repoSetupView'
import { showValue } from './settingsView'

/** How the dialog draws one igloo setting, held to the person's entitlement (spec §6: never a value outside it). */
export type Control =
  | { kind: 'number'; min: number; max: number | null; locked: boolean }
  | { kind: 'switch'; locked: boolean; required: boolean }
  | { kind: 'choice'; options: string[]; locked: boolean; required: boolean }
  | { kind: 'pick'; options: string[]; locked: boolean }
  | { kind: 'hidden' }

// Languages and data access have their own parts of the dialog, and the template says what an igloo is.
const byTemplate = ['igloos.allowed_templates', 'workspace.kinds', 'workspace.windows_templates']
const drawn = (def: SettingDefinition) => def.type !== 'object' && def.elem !== 'object' && !byTemplate.includes(def.key)

/** The part of `workspace.vm_sizes` that is each setting's ceiling in a virtual machine (spec §12.18). */
const vmSizes: Record<string, string> = { 'igloos.cores': 'cores', 'igloos.memory_mb': 'memory_mb', 'igloos.disk_gb': 'disk_gb' }

/** The person's entitlements as an igloo of this kind is held to them, as the server's entitlements.ForKind: virtual machines have sizes of their own. */
export function forKind(ents: Map<string, Entitlement>, kind: WorkspaceKind): Map<string, Entitlement> {
  const sizes = ents.get('workspace.vm_sizes')
  if (kind === 'lxc' || !sizes) return ents
  const parts = sizes.value as Record<string, unknown>
  return new Map([...ents].map(([key, e]) => [key, vmSizes[key] in parts ? { ...e, value: parts[vmSizes[key]], steps: sizes.steps } : e]))
}

/** Settings with the igloo's size cut to what these entitlements allow, for a template of another kind. */
export function withinSizes(settings: Record<string, unknown>, ents: Map<string, Entitlement>): Record<string, unknown> {
  const out = { ...settings }
  for (const key of Object.keys(vmSizes)) {
    const most = ents.get(key)?.value
    if (typeof most === 'number' && typeof out[key] === 'number') out[key] = Math.min(out[key], most)
  }
  return out
}

// What a Windows igloo does not have (spec §12.18, D-926). Recording its desktop records its commands too.
const notInWindows = /^(features\.docker|workspace\.(apps|default_app)|gpu\..+|audit\.command_audit|hygiene\.secret_scanning)$/

type LanguageOffer = components['schemas']['LanguageChoice']

/** The languages an igloo of this kind is offered: Windows has builds of its own (spec §12.22). */
export const offersFor = (c: { languages: LanguageOffer[]; windows_languages: LanguageOffer[] }, kind: WorkspaceKind) => (kind === 'vm_windows' ? c.windows_languages : c.languages)

/** Each offered language's version: the one picked ('' for none), or its default while none is picked that is offered. */
export const pickedVersions = (offers: LanguageOffer[], picked: Record<string, string>) =>
  Object.fromEntries(offers.map(({ lang, versions, default: standard }) => [lang, picked[lang] === '' || versions.some((v) => v.version === picked[lang]) ? picked[lang] : (standard ?? '')]))

/** The fields an igloo of this kind has: only a virtual machine's memory can be saved, and only a Windows desktop recorded. */
export const fieldsOf = (fields: SettingDefinition[], kind: WorkspaceKind) =>
  fields.filter(({ key }) => (kind === 'vm_windows' ? !notInWindows.test(key) : key !== 'audit.session_recording') && (kind !== 'lxc' || key !== 'saving.vm_ram_snapshots'))

export function control(def: SettingDefinition, ent: unknown): Control {
  if (!drawn(def)) return { kind: 'hidden' }
  const requirement = def.merge === 'strictest'
  switch (def.type) {
    case 'bool':
      // A requirement that is on stays on; anything else may be turned on only if entitled.
      return requirement ? { kind: 'switch', locked: ent === true, required: ent === true } : { kind: 'switch', locked: ent !== true, required: false }
    case 'int':
    case 'number': {
      const n = typeof ent === 'number' ? ent : 0
      const min = def.min ?? 0
      if (def.zero_is_unlimited) return n === 0 ? { kind: 'number', min, max: null, locked: false } : { kind: 'number', min: Math.max(min, 1), max: n, locked: false }
      return { kind: 'number', min, max: n, locked: n === 0 }
    }
    case 'enum': {
      const allowed = def.allowed ?? []
      const at = allowed.indexOf(String(ent))
      if (def.merge === 'preference' || at < 0) return { kind: 'choice', options: allowed, locked: false, required: false }
      if (requirement) return { kind: 'choice', options: allowed.slice(at), locked: false, required: at > 0 }
      return { kind: 'choice', options: allowed.slice(0, at + 1), locked: at === 0, required: false }
    }
    case 'list': {
      const items = Array.isArray(ent) ? ent.map(String) : []
      if (def.empty_means_all && items.length === 0) return { kind: 'pick', options: def.allowed ?? [], locked: false }
      return { kind: 'pick', options: items, locked: items.length === 0 }
    }
    default:
      return { kind: 'hidden' }
  }
}

const nameRule = /^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$/

/** A name within the igloo naming rule, from a repository's name, that none of the person's igloos has (spec §6). */
export function suggestName(from: string, taken: string[]): string {
  const last = from.split('/').pop() ?? ''
  let base = last
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
  if (!base) base = 'workspace'
  if (base.length < 3) base = `${base}-igloo`
  const fit = (s: string, room: number) => s.slice(0, room).replace(/-+$/, '')
  let name = fit(base, 64)
  for (let n = 2; taken.includes(name) || !nameRule.test(name); n++) name = `${fit(base, 64 - `-${n}`.length)}-${n}`
  return name
}

/** The preview that names a new igloo by the person's naming rule: {name} is the repository's, {project} the project's (spec §10.1). */
export function ruledName(rule: string, from: string, project?: string) {
  const name = suggestName(from, [])
  return { rule, name, project: project || name }
}

/** How the dialog goes on once a project is made in it (spec §10.1): it clones the project's repositories, or starts blank. */
export function startOfProject<P extends 'github' | 'azure_devops'>(repos: { provider: P; full_name: string }[], max: number) {
  const rows = repos.slice(0, max).map((r, id) => ({ id, provider: r.provider, repo: r.full_name }))
  return { from: rows.length ? ('clone' as const) : ('blank' as const), rows }
}

export type Drawn = { def: SettingDefinition; control: Exclude<Control, { kind: 'hidden' }> }
export type Section = { id: string; name: string; groups: { name: string; fields: Drawn[] }[] }

/** The settings sections after Basics: the drawn fields by category, then subcategory, in registry order. */
export function sections(categories: SettingCategory[], fields: SettingDefinition[], ents: Record<string, unknown>): Section[] {
  return categories.flatMap((c) => {
    const groups: Section['groups'] = []
    for (const def of fields.filter((f) => f.category === c.id)) {
      const ctl = control(def, ents[def.key])
      if (ctl.kind === 'hidden') continue
      const name = def.subcategory || c.name
      const group = groups.find((g) => g.name === name) ?? groups[groups.push({ name, fields: [] }) - 1]
      group.fields.push({ def, control: ctl })
    }
    return groups.length ? [{ id: c.id, name: c.name, groups }] : []
  })
}

/** "From: Developers, policy Dev-Standard v3" for a value a policy decided; nothing for a default. */
export function chipFor(e: Entitlement): string | undefined {
  const step = [...e.steps].reverse().find((s) => s.changed)
  if (!step) return undefined
  if (step.layer === 'grant' || step.layer === 'restrict') return `From: ${step.group}, policy ${step.policy} v${step.version}`
  if (step.layer === 'ceiling') return 'From: the firm-wide ceiling'
  if (step.layer === 'override' || step.layer === 'temporary_grant') return 'From: a setting for you alone'
  return undefined
}

/**
 * Whether what is done in the igloo is recorded: by choice, or because a policy requires it, which `from` names.
 * It is the commands typed in it (spec §12.13), and in Windows its desktop with them: there, asking for either is asking for both (spec §12.18).
 */
export function recording(settings: Record<string, unknown>, ents: Map<string, Entitlement>, kind: WorkspaceKind): { on: boolean; from?: string } {
  const desktop = kind === 'vm_windows' ? ents.get('audit.session_recording') : undefined
  const commands = ents.get('audit.command_audit')
  const e = desktop?.value === 'on' ? desktop : commands?.value === 'commands' ? commands : undefined
  if (e) return { on: true, from: chipFor(e)?.replace('From:', 'Required by') }
  return { on: kind === 'vm_windows' ? settings['audit.session_recording'] === 'on' : settings['audit.command_audit'] === 'commands' }
}

export type Line = { key: string; text: string; from?: string }

/** An enum value as a word: "allowlist" → "Allowlist". */
export const choiceWord = (v: string) => (v ? v[0].toUpperCase() + v.slice(1).replaceAll('_', ' ') : v)

/**
 * "This igloo will be able to…" and "…will not be able to…" (spec §6), with a
 * chip naming where the value came from wherever the choice sits at the
 * entitlement, which is where a policy caps it.
 */
export function summary(defs: SettingDefinition[], ents: Map<string, Entitlement>, settings: Record<string, unknown>): { will: Line[]; wont: Line[] } {
  const will: Line[] = []
  const wont: Line[] = []
  for (const def of defs) {
    const e = ents.get(def.key)
    const v = settings[def.key]
    if (def.key === 'gpu.models' || def.key === 'gpu.max_per_igloo') continue // said with gpu.mode
    if (!e || v === undefined || def.merge === 'strictest') continue // requirements show in the form, as required by policy
    const capped = JSON.stringify(v) === JSON.stringify(e.value) ? chipFor(e) : undefined
    const line = (text: string): Line => (capped ? { key: def.key, text, from: capped } : { key: def.key, text })
    const off = v === false || (v === 0 && !def.zero_is_unlimited) || (Array.isArray(v) && v.length === 0) || (def.type === 'enum' && def.merge !== 'preference' && v === def.allowed?.[0])
    if (off) wont.push({ key: def.key, text: def.label })
    else if (def.key === 'gpu.mode') will.push({ key: def.key, text: `${def.label}: ${askedText(settings)}` })
    else if (typeof v === 'boolean') will.push(line(def.label))
    else if (def.type === 'enum') will.push(line(`${def.label}: ${choiceWord(String(v))}`))
    else if (v === 0) will.push(line(`${def.label}: No limit`))
    else will.push(line(`${def.label}: ${showValue({ ...def, sensitive: false }, v)}`))
  }
  return { will, wont }
}

const order: IglooStatus[] = ['queued', 'creating', 'starting', 'configuring', 'cloning', 'running']

/**
 * The stepper after Create (spec §6): Queued → Creating → Starting → Configuring → Cloning → Ready.
 * A repository's own setup steps run in the running igloo, before Ready (spec §11.1).
 */
export function progress(status: IglooStatus, cloning: boolean, setup?: Igloo['setup']): { steps: string[]; at: number; done: boolean; failed: boolean } {
  const statuses = cloning ? order : order.filter((s) => s !== 'cloning')
  const steps = statuses.map((s) => (s === 'running' ? 'Ready' : choiceWord(s)))
  if (!setup?.steps) return { steps, at: statuses.indexOf(status), done: status === 'running', failed: status === 'error' }
  steps.splice(-1, 0, 'Setting up')
  const at = status === 'running' ? steps.length - (settingUp(setup) || setup.state === 'failed' ? 2 : 1) : statuses.indexOf(status)
  return { steps, at, done: at === steps.length - 1, failed: status === 'error' || setupFailed({ status, setup }) }
}

/** The labels of the settings an edit changes, and of those among them that wait for the igloo's next start (spec §5.4). */
export function changedSettings(defs: SettingDefinition[], before: Record<string, unknown>, after: Record<string, unknown>): { changed: string[]; restart: string[] } {
  const changed = defs.filter((d) => d.key in after && JSON.stringify(before[d.key]) !== JSON.stringify(after[d.key]))
  return { changed: changed.map((d) => d.label), restart: changed.filter((d) => d.restart === 'igloo').map((d) => d.label) }
}

/** Settings with `workspace.apps` cut to the apps the template ships (spec §12.15). */
export function withShippedApps(settings: Record<string, unknown>, shipped: string[] | undefined): Record<string, unknown> {
  const apps = settings['workspace.apps']
  if (!shipped || !Array.isArray(apps)) return settings
  return { ...settings, 'workspace.apps': apps.filter((a) => shipped.includes(String(a))) }
}

/** RStudio is picked and ships, but no R version is offered, so it cannot start (spec §12.15). */
export function rstudioWithoutR(apps: unknown, shipped: string[] | undefined, languages: { lang: string }[]): boolean {
  return Array.isArray(apps) && apps.includes('rstudio') && (!shipped || shipped.includes('rstudio')) && !languages.some((l) => l.lang === 'r')
}

/** How far a clone has got, from the status detail the server writes while git receives (spec §10). */
export function cloneProgress(detail: string | undefined): number | undefined {
  const m = /^Cloning .+ \((\d{1,3})%\)$/.exec(detail ?? '')
  return m ? Math.min(Number(m[1]), 100) : undefined
}

/** The template the dialog opens on: the project's starter's suggestion when the person may use it (spec §10.1). */
export const startTemplate = (usable: { id: string }[], suggested?: string) => (usable.find((t) => t.id === suggested) ?? usable[0])?.id ?? ''

/** What a quick start (spec §29.1) fills in: its template, and its app when allowed. */
export function quickStart(
  what: 'notebook' | 'code' | undefined,
  templates: { id: string; for_analysts: boolean }[],
  apps: unknown,
): { template?: string; app?: string } {
  if (!what) return {}
  const notebook = what === 'notebook'
  const app = notebook ? 'jupyterlab' : 'vscode'
  return {
    template: (templates.find((t) => t.for_analysts === notebook) ?? templates[0])?.id,
    app: Array.isArray(apps) && apps.includes(app) ? app : undefined,
  }
}
