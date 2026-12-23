import { useEffect, useId, useMemo, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { ApiError, getJSON, sendJSON, sendOnce, type Entitlement, type SettingCategory, type SettingDefinition } from '../api/client'
import type { components } from '../api/schema'
import { Button, Checkbox, Dialog, ErrorState, Icon, Select, Skeleton, StatusBadge, TextField } from '../components'
import { askedGPU, askFor as askForGPU, fits, type GPUOffer, gpuText, noGPU, offerKey, offerText, withFittingGPU } from './gpuView'
import { estimateText, type CapacityEstimate } from './capacityView'
import { teamLine } from './quotaView'
import { RequestAccess } from './Access'
import { prName, type PickedPR } from './prView'
import { Languages } from './Languages'
import { NewIglooData } from './NewIglooData'
import { RepoFilePanel, useRepoFile } from './RepoFile'
import { SetupPanel, useSetup } from './SetupPanel'
import { askValue, settingUp, suggest, suggested, unsuggest, type Choice, type Draft, type Refused } from './repoSetupView'
import { mayCreateRepos, ProjectStart } from './ProjectFields'
import { CopyFrom } from './CopyFrom'
import { adjustedText, copyName, diskFor, stopFor, type DuplicateChoices } from './duplicateView'
import { reposPath, type ProjectChoices, type ProjectDetail } from './projectView'
import { busy, desktopRecordingText, kindName, recordingText, statusLabel, type Igloo, type WorkspaceKind } from './iglooView'
import { changedSettings, choiceWord, cloneProgress, type Drawn, fieldsOf, forKind, progress, quickStart, recording, rstudioWithoutR, ruledName, sections, startOfProject, startTemplate, suggestName, summary, withinSizes, withShippedApps } from './newIglooView'
import './new-igloo.css'
import { chosenRuntimes, langName, pickerLabel } from './runtimeView'
import { madeBy } from './teamTemplateView'
import { severityText } from './templateView'
import { emitTutorialEvent } from './tutorialBus'
import { Nudge } from './Nudge'
import { dateFormat } from '../time'
import { blocked, budgetLine, estimateLine } from './usageView'

type Choices = components['schemas']['IglooChoices']
type Repo = components['schemas']['Repo']
type Clone = components['schemas']['CloneRequest']
type Violation = components['schemas']['SettingViolation']
type Checked = components['schemas']['SettingsChecked']
type Requestable = { max_days: number; fields: SettingDefinition[]; categories: SettingCategory[] }
type Settings = Record<string, unknown>
type Loaded = { projects?: ProjectChoices; gpus: GPUOffer[]; choices: Choices; ents: Map<string, Entitlement>; defaults: Settings; requestable: Requestable }
export type Row = Clone & { id: number }
type Preset = components['schemas']['IglooPreset']

/** How long the dialog waits after the last change before it checks the settings (spec §6). */
const checkAfter = 300
const watchEvery = 2000
const gpusEvery = 15_000
const maxRepos = 10

const plural = new Intl.PluralRules('en')
const day = dateFormat({ dateStyle: 'medium' }).format
const countOf = (n: number, max: number, word: string) => `${word}: ${n} of ${max}`

type Props = {
  /** The names of the person's igloos, which a new one may not take. */
  taken?: string[]
  onClose: () => void
  /** The igloo was queued: the Dashboard lists it and keeps its card current. */
  onCreated?: (igloo: Igloo) => void
  /** Edit settings (spec §5.4): this igloo's settings, its name, template and repositories fixed. */
  editing?: Igloo
  /** The edit was saved; restart names the changed settings that wait for its next start. */
  onSaved?: (igloo: Igloo, restart: string[]) => void
  /** Made from a project's page (spec §10.1): the igloo joins the project and clones its repositories. */
  project?: ForProject
  /** A Dashboard quick start (spec §29.1): the template and app to begin with. */
  start?: 'notebook' | 'code'
  /** A repository to clone, picked before the dialog opened. */
  repo?: PickedRepo
  /** A pull request to open (spec §11.2): the igloo is for it, and clones nothing else. */
  pr?: PickedPR
  /** Duplicate (spec §25.1): the igloo to copy, whose template is fixed and whose settings come first. */
  copy?: Copying
}

const gpuOffers = () => getJSON<{ offers: GPUOffer[] }>('/api/gpus').then((r) => r.offers)

export type Copying = { igloo: Igloo; choices: DuplicateChoices }

export type PickedRepo = { provider: Clone['provider']; full_name: string; branch?: string }

type ForProject = { id: string; name: string; template?: string; repos: { provider: Clone['provider']; full_name: string }[] }

type Edited = { igloo: Igloo; restart: string[] }

/** Making an igloo (spec §6): every control drawn from the person's entitlements, checked as they choose. */
export function NewIgloo({ taken = [], onClose, onCreated, editing, onSaved, project, start, repo, pr, copy }: Props) {
  const [loaded, setLoaded] = useState<Loaded>()
  const [failed, setFailed] = useState(false)
  const [created, setCreated] = useState<Igloo>()
  const [dirty, setDirty] = useState(false)
  const [discarding, setDiscarding] = useState(false)
  // Tutorials wait for the dialog to open (spec §29.3).
  useEffect(() => emitTutorialEvent({ event: 'dialog.opened', data: { dialog: editing ? 'edit-igloo' : copy ? 'duplicate-igloo' : 'new-igloo' } }), [editing])

  const load = () => {
    setFailed(false)
    Promise.all([
      getJSON<Choices>('/api/igloos/choices'),
      getJSON<{ fields: Entitlement[] }>('/api/entitlements'),
      sendJSON<Checked>('POST', '/api/igloos/validate-settings', { settings: {} }),
      getJSON<Requestable>('/api/me/access-requests/fields'),
      // The project choices only add "Start from" options, so the dialog works without them.
      editing || project || pr || copy ? undefined : getJSON<ProjectChoices>('/api/projects/choices').catch(() => undefined),
      gpuOffers().catch(() => []), // read again while the dialog is open
    ]).then(
      // Editing starts from the igloo's own values; a setting added since it was made takes its default.
      // A pull request's igloo starts smaller than the person's usual one.
      ([choices, { fields }, checked, requestable, projects, gpus]) =>
        setLoaded({ projects, gpus, choices, ents: new Map(fields.map((f) => [f.key, f])), defaults: { ...checked.settings, ...(pr && choices.pr?.size), ...copy?.choices.settings, ...editing?.settings }, requestable }),
      () => setFailed(true),
    )
  }
  useEffect(load, [])

  const close = () => (dirty && !created ? setDiscarding(true) : onClose())

  return (
    <Dialog
      open
      size="large"
      title={created ? `Making ${created.name}` : editing ? `Edit settings of ${editing.name}` : copy ? `Duplicate ${copy.igloo.name}` : pr ? `Open PR #${pr.number} in an igloo` : 'New igloo'}
      onClose={onClose}
      onCancel={(e) => {
        if (dirty && !created) {
          e.preventDefault()
          setDiscarding(true)
        }
      }}
      footer={
        created ? (
          <Button variant="primary" onClick={onClose}>
            Close
          </Button>
        ) : undefined
      }
    >
      {!created && !editing && !copy && <Nudge feature="new-igloo" tutorial="first-igloo" />}
      {created ? (
        <Progress first={created} copied={!!copy} />
      ) : loaded ? (
        <SetUp
          loaded={loaded}
          taken={taken}
          editing={editing}
          project={project}
          start={start}
          repo={repo}
          pr={pr}
          copy={copy}
          onDirty={() => setDirty(true)}
          onCancel={close}
          onCreated={(i) => {
            setCreated(i)
            onCreated?.(i)
          }}
          onSaved={(r) => {
            onSaved?.(r.igloo, r.restart)
            onClose()
          }}
        />
      ) : failed ? (
        <ErrorState title="Can’t load your choices" onRetry={load}>
          Check your connection and try again.
        </ErrorState>
      ) : (
        <Skeleton label="Loading your choices" lines={6} />
      )}
      {discarding && (
        <Dialog
          open
          onClose={() => setDiscarding(false)}
          title={editing ? 'Discard your changes?' : copy ? 'Discard this copy?' : 'Discard this igloo?'}
          footer={
            <>
              <Button onClick={() => setDiscarding(false)}>Keep editing</Button>
              <Button variant="danger" onClick={onClose} data-tour="new-igloo-discard">
                Discard
              </Button>
            </>
          }
        >
          <p>{editing ? 'The igloo keeps its current settings.' : 'Your choices are not kept.'}</p>
        </Dialog>
      )}
    </Dialog>
  )
}

type SetUpProps = {
  loaded: Loaded
  taken: string[]
  editing?: Igloo
  project?: ForProject
  start?: 'notebook' | 'code'
  repo?: PickedRepo
  pr?: PickedPR
  copy?: Copying
  onDirty: () => void
  onCancel: () => void
  onCreated: (i: Igloo) => void
  onSaved: (r: Edited) => void
}

function SetUp({ loaded, taken, editing, project: given, start, repo: preset, pr, copy, onDirty, onCancel, onCreated, onSaved }: SetUpProps) {
  const { choices, defaults, requestable } = loaded
  // The page's project, or one made in "Start from".
  const [project, setProject] = useState(given)
  const formId = useId()
  const usable = choices.templates.filter((t) => t.allowed && t.status !== 'blocked')
  const [quick] = useState(() => quickStart(start, usable.filter((t) => !t.team), loaded.ents.get('workspace.apps')?.value))
  const kindOf = (id: string): WorkspaceKind => choices.templates.find((t) => t.id === id)?.kind ?? 'lxc'
  const driverOf = (id: string) => choices.templates.find((t) => t.id === id)?.gpu_driver ?? ''
  // What a repository's file can suggest (spec §11.1) is held together, so a suggestion is made and undone as one.
  const [draft, setDraft] = useState<Draft>(() => {
    const template = copy?.igloo.template_id ?? startTemplate(usable, given?.template ?? quick.template)
    const settings = quick.app ? { ...defaults, 'workspace.default_app': quick.app } : defaults
    return {
      settings: editing ? settings : withinSizes(settings, forKind(loaded.ents, kindOf(template))),
      template,
      // The Languages picker (spec §12.22): each language's default picked first, or what the copied igloo has.
      langs: Object.fromEntries(choices.languages.map((l) => [l.lang, (copy ? copy.choices.runtimes[l.lang] : l.default) ?? ''])),
      data: {},
    }
  })
  const { settings, template, langs, data: dataPicks } = draft
  const setPart = <K extends keyof Choice>(part: K, v: Choice[K]) => setDraft((d) => ({ ...d, [part]: v }))
  const setSettings = (v: Settings) => setPart('settings', v)
  // How many GPUs are free changes while the dialog is open (spec §12.17).
  const [gpus, setGPUs] = useState(loaded.gpus)
  const mayHaveGPU = (loaded.ents.get('gpu.mode')?.value ?? 'none') !== 'none'
  useEffect(() => {
    if (!mayHaveGPU) return
    const timer = setInterval(() => gpuOffers().then(setGPUs, () => undefined), gpusEvery)
    return () => clearInterval(timer)
  }, [mayHaveGPU])
  // A template of another kind has other sizes: what is over them comes down to them. So does a GPU it cannot use.
  const setTemplate = (v: string) =>
    setDraft((d) => {
      const sized = kindOf(v) === kindOf(d.template) ? d.settings : withinSizes(d.settings, forKind(loaded.ents, kindOf(v)))
      return { ...d, template: v, settings: withFittingGPU(sized, gpus, { kind: kindOf(v), gpu_driver: driverOf(v) }) }
    })
  const templateId = editing?.template_id ?? template
  const shipped = choices.templates.find((t) => t.id === templateId)?.apps
  const kind = editing?.workspace_kind ?? kindOf(template)
  const ents = useMemo(() => forKind(loaded.ents, kind), [loaded.ents, kind])
  const entValues = useMemo(() => Object.fromEntries([...ents].map(([k, e]) => [k, e.value])), [ents])
  const kinds = [...new Set(usable.map((t) => t.kind))]
  const ofKind = choices.templates.filter((t) => kinds.length < 2 || t.kind === kind)
  // The policy grants secret patterns; the dialog offers the catalogue entries they match (spec §12.10).
  // Apps are those the policy allows that the template ships (spec §12.15).
  const pickable = useMemo(
    () => ({ ...withShippedApps(entValues, shipped), 'secrets.secret_names': choices.secrets.map((s) => s.id), 'ai.ai_providers': choices.ai_providers.map((p) => p.id) }),
    [choices, entValues, shipped],
  )
  const drawn = useMemo(() => sections(choices.categories, fieldsOf(choices.fields, kind), pickable), [choices, kind, pickable])
  // Fields whose values are catalogue ids, shown by name and description.
  const namedBy: Record<string, Named> = useMemo(
    () => ({
      'network.egress_sets': new Map(choices.egress_sets.map((s) => [s.id, s])),
      'packages.package_profiles': new Map(choices.package_profiles.map((p) => [p.id, p])),
      'secrets.secret_names': new Map(choices.secrets.map((s) => [s.id, s])),
    }),
    [choices],
  )
  const keys = useMemo(() => drawn.flatMap((s) => s.groups.flatMap((g) => g.fields.map((f) => f.def.key))), [drawn])

  const [from, setFrom] = useState<'clone' | 'blank' | 'new' | 'existing'>(copy || (project && project.repos.length === 0) ? 'blank' : 'clone')
  const [name, setName] = useState(() => (choices.naming_rule ? '' : copy ? copyName(copy.igloo.name, taken) : suggestName(pr ? prName(pr) : '', taken)))
  const [named, setNamed] = useState(false) // the person typed a name: stop suggesting one
  const [description, setDescription] = useState(copy ? `Copy of ${copy.igloo.name}` : '')
  const [source, setSource] = useState('')
  const [stop, setStop] = useState(false)
  const [copyJobs, setCopyJobs] = useState(false)
  const [rows, setRows] = useState<Row[]>(() =>
    project?.repos.length ? project.repos.slice(0, maxRepos).map((r, id) => ({ id, provider: r.provider, repo: r.full_name })) : [{ id: 0, provider: preset?.provider ?? 'github', repo: preset?.full_name ?? '', branch: preset?.branch }],
  )
  // The team it is billed to (spec §14.2): the default's, unless the person may pick another.
  const teams = choices.billing?.groups ?? []
  const copiedTeam = teams.find((t) => t.id === copy?.igloo.billing_group)?.id
  const [billTo, setBillTo] = useState(editing ? (editing.billing_group ?? '') : (copiedTeam ?? choices.billing?.default?.id ?? ''))
  const billing_group = billTo && billTo !== (editing ? editing.billing_group : choices.billing?.default?.id) ? billTo : undefined
  const [violations, setViolations] = useState<Violation[]>([])
  const [costs, setCosts] = useState<Pick<Checked, 'estimate' | 'budgets'>>({})
  const [problem, setProblem] = useState<{ name?: string; other?: string }>({})
  const [sending, setSending] = useState(false)
  const [asking, setAsking] = useState<{ def: SettingDefinition; value: unknown }>()
  const [asked, setAsked] = useState('')
  const repos = useRepos(project?.id)
  const [sendCreate] = useState(sendOnce)

  const changed =
    <T,>(set: (v: T) => void) =>
    (v: T) => {
      onDirty()
      set(v)
    }
  const chosen = () => withShippedApps(Object.fromEntries(keys.map((k) => [k, settings[k]])), shipped)

  // Check the settings a moment after the last change (spec §6: debounced, 300 ms).
  useEffect(() => {
    let current = true // an answer about older settings must not replace a newer one
    const timer = setTimeout(() => {
      sendJSON<Checked>('POST', '/api/igloos/validate-settings', { settings: chosen(), template_id: templateId || undefined, billing_group: billTo || undefined }).then(
        (r) => current && (setViolations(r.violations), setCosts(r)),
        () => current && setCosts({}), // Create checks again and says what is wrong
      )
    }, checkAfter)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [settings, billTo, templateId])

  // Whether an igloo this size would start now or wait for capacity (spec §12.9), checked as the settings are.
  const [estimate, setEstimate] = useState('')
  const [cores, memory, disk] = ['igloos.cores', 'igloos.memory_mb', 'igloos.disk_gb'].map((k) => Number(settings[k]) || 0)
  useEffect(() => {
    if (editing) return
    let current = true
    const timer = setTimeout(() => {
      getJSON<CapacityEstimate>(`/api/capacity/estimate?cores=${cores}&memory_mb=${memory}&disk_gb=${disk}${billing_group ? `&billing_group=${billing_group}` : ''}`).then(
        (e) => current && setEstimate(estimateText(e)),
        () => current && setEstimate(''), // create admits or queues it either way
      )
    }, checkAfter)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [editing, cores, memory, disk, billing_group])

  const wanted = askedGPU(settings)
  const gpu = wanted && gpus.find((o) => offerKey(o) === offerKey(wanted))
  const waitsForGPU = !!wanted && !!gpu && gpu.free < wanted.count

  const cloning = !pr && from === 'clone'
  // A project still to be made: the igloo waits for it.
  const making = from === 'new' || from === 'existing'
  const offered = !given && !project && loaded.projects?.enabled ? loaded.projects : undefined
  const made = (p: ProjectDetail) => {
    onDirty()
    const start = startOfProject(p.repos, maxRepos)
    setProject({ id: p.id, name: p.name, repos: p.repos })
    if (p.setup?.igloo_template) setTemplate(startTemplate(usable, p.setup.igloo_template))
    setRows(start.rows.length ? start.rows : [{ id: 0, provider: 'github', repo: '' }])
    setFrom(start.from)
  }
  const picked = rows.filter((r) => r.repo)
  // The first repository's own file (spec §11.1): its requests are the defaults until the person leaves it out.
  // That of a pull request is its branch's, unless anyone could have written it.
  const first = editing ? undefined : pr ? prFile(pr) : cloning ? picked[0] : undefined
  const [file, readFile] = useRepoFile(first)
  const [leftOut, setLeftOut] = useState('')
  const useFile = !!first && leftOut !== repoKey(first)
  const config = useFile && file.status === 'ready' && file.config.sha256 ? file.config : undefined
  useEffect(() => {
    if (!config) return
    setDraft((d) => suggest(d, config))
    return () => setDraft(unsuggest)
  }, [config])
  const settingDef = (key: string) => requestable.fields.find((d) => d.key === key)
  const askFor = (r: Refused) => {
    const def = settingDef(r.field)
    // A file may name a template by its flavour; a request names it by its id.
    const values = r.field === 'igloos.allowed_templates' || r.field === 'workspace.windows_templates' ? r.values.map((v) => choices.templates.find((t) => t.id === v || t.flavour === v)?.id ?? v) : r.values
    if (def) setAsking({ def, value: askValue(def.type, ents.get(def.key)?.value, { ...r, values }) })
  }
  // Name it after the first repository until the person names it, by their
  // naming rule when they have one.
  const rule = choices.naming_rule
  useEffect(() => {
    if (named || editing || (copy && !rule)) return
    const from = copy ? copyName(copy.igloo.name, taken) : pr ? prName(pr) : cloning ? (picked[0]?.repo ?? '') : ''
    if (!rule) return setName(suggestName(from, taken))
    let stale = false
    sendJSON<components['schemas']['NamePreview']>('POST', '/api/naming/preview', ruledName(rule.id, from, project?.name)).then(
      (p) => !stale && setName(p.suggestion ?? p.name),
      () => undefined, // the person names it; Create says what is wrong
    )
    return () => {
      stale = true
    }
  }, [named, cloning, picked[0]?.repo, project?.id])

  const [have, most] = pr ? [choices.pr?.igloos ?? 0, choices.pr?.max_igloos ?? 0] : [choices.counts.igloos, choices.counts.max_igloos]
  const full = !editing && have >= most
  const edits = editing && changedSettings(choices.fields, defaults, chosen())
  const least = copy ? diskFor(copy.choices, source) : editing ? 0 : (choices.templates.find((t) => t.id === template)?.team?.min_disk_gb ?? 0)
  const small = disk < least
  const stops = copy ? stopFor(copy.choices, copy.igloo.status, source) : 'no'
  const stopped = editing
    ? (!edits?.changed.length && !billing_group) || violations.length > 0
    : full || !template || making || file.status === 'loading' || (cloning && picked.length === 0) || small || violations.length > 0 || blocked(costs.budgets)

  const save = () => {
    if (!editing) return
    setSending(true)
    setProblem({})
    sendJSON<Edited>('PATCH', `/api/igloos/${editing.id}`, { settings: chosen(), billing_group }).then(onSaved, (err: unknown) => {
      setSending(false)
      const { status, code, detail, details } = err instanceof ApiError ? err : new ApiError(0)
      if (code === 'settings_not_allowed' && Array.isArray(details.violations)) return setViolations(details.violations as Violation[])
      setProblem({ other: (status && detail) || 'Unable to save the settings. Check your connection and try again.' })
    })
  }

  // A team template carries what was installed in it, so a smaller disk would not hold it.
  const pickTemplate = (t: Choices['templates'][number]) => {
    changed(setTemplate)(t.id)
    if (t.team && Number(settings['igloos.disk_gb']) < t.team.min_disk_gb) setDraft((d) => ({ ...d, settings: { ...d.settings, 'igloos.disk_gb': t.team!.min_disk_gb } }))
  }
  const templateCard = (t: Choices['templates'][number]) => {
    const off = !t.allowed || t.status === 'blocked'
    return (
      <label key={t.id} className={`new-igloo__template${off ? ' new-igloo__template--off' : ''}`}>
        <input
          type="radio"
          name={`${formId}-template`}
          value={t.id}
          checked={template === t.id}
          disabled={off}
          onChange={() => {
            pickTemplate(t)
            emitTutorialEvent({ event: 'dialog.field_set', data: { field: 'template', value: t.id } })
          }}
        />
        <span className="new-igloo__template-head">
          <strong>{t.name}</strong>
          <StatusBadge tone="neutral">{t.team ? `version ${t.version}` : t.version}</StatusBadge>
          {kinds.length < 2 && t.kind !== 'lxc' && <StatusBadge tone="neutral">{kindName[t.kind]}</StatusBadge>}
          {t.status !== 'current' && <StatusBadge tone={t.status === 'blocked' ? 'danger' : 'info'}>{choiceWord(t.status)}</StatusBadge>}
        </span>
        {t.for_analysts && <span className="new-igloo__tag">Recommended for analysts</span>}
        {template === t.id && draft.suggestion?.gave.template === t.id && <FromRepo />}
        {t.team && <span className="new-igloo__template-text">{madeBy(t.team)}</span>}
        <span className="new-igloo__template-text">
          {off ? (t.allowed ? 'Blocked: igloos cannot be made from it.' : 'Not one you may use.') : t.description}
        </span>
        <span className="new-igloo__template-text" data-tour="new-igloo-template-scan">
          {t.vulnerabilities ? `Vulnerabilities: ${severityText(t.vulnerabilities)}` : 'Not scanned yet'}
        </span>
      </label>
    )
  }

  const create = (e: FormEvent) => {
    e.preventDefault()
    if (stopped) return
    if (editing) return save()
    const both = {
      name,
      settings: chosen(),
      runtimes: kind === 'vm_windows' ? undefined : chosenRuntimes(langs),
      data: Object.entries(dataPicks).map(([source, mode]) => ({ source, mode })),
    }
    const body = copy
      ? {
          ...both,
          description: description.trim(),
          save_point: source || undefined,
          stop: stops === 'must' || (stops === 'ask' && stop),
          copy_jobs: copyJobs,
          billing_group: (teams.length > 0 && billTo) || undefined,
        }
      : {
          ...both,
          description: description.trim() || undefined,
          template_id: template,
          project: project?.id,
          repos: cloning ? picked.map(({ id: _, ...clone }) => clone) : undefined,
          pr: pr && { provider: pr.provider, repo: pr.repo, number: pr.number },
          billing_group,
          repo_config: config && { sha256: config.sha256 },
        }
    setSending(true)
    setProblem({})
    sendCreate<Igloo>('POST', copy ? `/api/igloos/${copy.igloo.id}/duplicate` : '/api/igloos', body).then(onCreated, (err: unknown) => {
      setSending(false)
      const { status, code, detail, details } = err instanceof ApiError ? err : new ApiError(0)
      if (code === 'settings_not_allowed' && Array.isArray(details.violations)) return setViolations(details.violations as Violation[])
      if (code === 'name_taken' || code === 'bad_name') return setProblem({ name: detail })
      // The file changed, or no longer counts, since it was read: show what it says now.
      if (code.startsWith('repo_config')) readFile()
      if (code === 'data_not_allowed' && Array.isArray(details.sources)) return setProblem({ other: dataRefusal(detail, details.sources as DataRefusal[]) })
      setProblem({ other: (status && detail) || 'Unable to create the igloo. Check your connection and try again.' })
    })
  }

  const s = summary(
    choices.fields.filter((d) => keys.includes(d.key)),
    ents,
    settings,
  )
  const recorded = recording(settings, ents, kind)
  // A Windows template has its languages in it (spec §12.18).
  const languages = kind === 'vm_windows' ? [] : choices.languages
  const sectionList = [
    ...(editing
      ? [...(teams.length ? [{ id: 'billing', name: 'Billing' }] : []), ...(kind === 'vm_windows' ? [] : [{ id: 'languages', name: 'Languages' }])]
      : [
          { id: 'start', name: copy ? 'Copy from' : 'Start from' },
          { id: 'basics', name: 'Basics' },
          ...(languages.length ? [{ id: 'languages', name: 'Languages' }] : []),
          { id: 'data', name: 'Data' },
        ]),
    ...drawn.map((d) => ({ id: d.id, name: d.name })),
  ]
  const anchor = (id: string) => `${formId}-${id}`
  const violationOf = (key: string) => violations.find((v) => v.field === key)

  return (
    <div className="new-igloo">
      <nav className="new-igloo__nav" aria-label="Sections">
        <ul>
          {sectionList.map((x) => (
            <li key={x.id}>
              <button type="button" onClick={() => document.getElementById(anchor(x.id))?.scrollIntoView({ block: 'start' })}>
                {x.name}
              </button>
            </li>
          ))}
        </ul>
      </nav>
      <form id={formId} className="new-igloo__form" onSubmit={create} noValidate>
        {!editing && (
          <>
            <Part id={anchor('start')} title={copy ? 'Copy from' : 'Start from'}>
              {copy ? (
                <CopyFrom
                  igloo={copy.igloo}
                  choices={copy.choices}
                  source={source}
                  onSource={changed(setSource)}
                  stop={stop}
                  onStop={changed(setStop)}
                  jobs={copyJobs}
                  onJobs={changed(setCopyJobs)}
                  adjusted={adjustedText(copy.choices.adjusted, (key) => choices.fields.find((d) => d.key === key && keys.includes(key))?.label)}
                />
              ) : pr ? (
                <PullRequestStart pr={pr} graceHours={choices.pr?.grace_hours} />
              ) : (
                <fieldset className="new-igloo__group" data-tour="new-igloo-start">
                  <legend className="visually-hidden">Start from</legend>
                  <Radio
                    name={`${formId}-from`}
                    checked={cloning}
                    onChange={() => changed(setFrom)('clone')}
                    label="Clone a repository"
                    note="One or more repositories you can reach, cloned when the igloo first starts."
                  />
                  <Radio
                    name={`${formId}-from`}
                    checked={!cloning}
                    onChange={() => changed(setFrom)('blank')}
                    label="Blank workspace"
                    note="An empty folder to start from."
                  />
                  {offered && mayCreateRepos(offered) && (
                    <Radio
                      name={`${formId}-from`}
                      checked={from === 'new'}
                      onChange={() => changed(setFrom)('new')}
                      label="New project with a new repository"
                      note="Iglu creates the repository at the provider, named by your firm’s rules."
                    />
                  )}
                  {offered && (
                    <Radio
                      name={`${formId}-from`}
                      checked={from === 'existing'}
                      onChange={() => changed(setFrom)('existing')}
                      label="New project from existing repositories"
                      note="Repositories you can already reach."
                    />
                  )}
                </fieldset>
              )}
            </Part>
            <Part id={anchor('basics')} title="Basics">
              {project && <p className="page__hint">For the project {project.name}.</p>}
              <TextField
                label="Name"
                value={name}
                onChange={(e) => {
                  setNamed(true)
                  changed(setName)(e.target.value)
                  emitTutorialEvent({ event: 'dialog.field_set', data: { field: 'name', value: e.target.value } })
                }}
                help={`${rule ? `Your firm names igloos ${rule.template}. ` : ''}Lower-case letters, numbers and hyphens, 3 to 64 characters. None of your igloos may have it already.`}
                error={problem.name}
                autoComplete="off"
                spellCheck={false}
                maxLength={64}
                data-tour="new-igloo-name"
              />
              <TextField label="Description (optional)" value={description} onChange={(e) => changed(setDescription)(e.target.value)} maxLength={500} />
              {!copy && kinds.length > 1 && (
                <fieldset className="new-igloo__group" data-tour="new-igloo-kind">
                  <legend>Kind</legend>
                  {kinds.map((k) => (
                    <Radio
                      key={k}
                      name={`${formId}-kind`}
                      checked={kind === k}
                      onChange={() => changed(setTemplate)(usable.find((t) => t.kind === k)?.id ?? template)}
                      label={kindName[k]}
                      note={kindNote[k]}
                    />
                  ))}
                </fieldset>
              )}
              {!copy && <fieldset className="new-igloo__group" data-tour="new-igloo-templates">
                <legend>Template</legend>
                {choices.templates.length === 0 ? (
                  <p className="page__hint">No templates are registered yet. Ask IT to add one.</p>
                ) : (
                  <div className="new-igloo__templates">{ofKind.filter((t) => !t.team).map(templateCard)}</div>
                )}
                {ofKind.some((t) => t.team) && (
                  <div className="new-igloo__group" role="group" aria-labelledby={`${formId}-teams`} data-tour="new-igloo-team-templates">
                    <h4 id={`${formId}-teams`}>Team templates</h4>
                    <div className="new-igloo__templates">{ofKind.filter((t) => t.team).map(templateCard)}</div>
                  </div>
                )}
              </fieldset>}
              {teams.length > 0 && <BillTo teams={teams} value={billTo} fallback={choices.billing?.default?.id} onChange={changed(setBillTo)} />}
              {offered && (from === 'new' || from === 'existing') && <ProjectStart key={from} choices={offered} from={from} onMade={made} />}
              {cloning && <Repositories repos={repos.list} refresh={repos.refresh} refreshing={repos.refreshing} rows={rows} onRows={changed(setRows)} />}
              <RepoFilePanel
                file={file}
                repo={first?.repo}
                used={useFile}
                onUse={(on) => changed(setLeftOut)(on || !first ? '' : repoKey(first))}
                onRetry={readFile}
                windows={kind === 'vm_windows'}
                settingOf={(key) => ({ label: (key === 'data' ? 'Data' : (settingDef(key) ?? choices.fields.find((d) => d.key === key))?.label) ?? key, askable: !!settingDef(key) })}
                onAsk={askFor}
              />
            </Part>
            {languages.length > 0 && (
              <Part id={anchor('languages')} title="Languages">
                <fieldset className="new-igloo__group" data-tour="new-igloo-languages">
                  <legend className="visually-hidden">Languages</legend>
                  <p className="page__hint">
                    {copy
                      ? `Those of ${copy.igloo.name} that you may still have are picked.`
                      : 'Installed when the igloo first starts. Your firm’s defaults are picked; choose None to leave one out.'}
                  </p>
                  {violationOf('runtimes') && (
                    <p className="notice notice--error" role="alert">
                      {violationOf('runtimes')?.message}
                    </p>
                  )}
                  <div className="new-igloo__languages">
                    {languages.map((l) => (
                      <div key={l.lang} className="new-igloo__field">
                        <Select
                          label={langName(l.lang)}
                          value={langs[l.lang] ?? ''}
                          onChange={(e) => changed((v: Choice['langs']) => setPart('langs', v))({ ...langs, [l.lang]: e.target.value })}
                          data-tour={`new-igloo-language-${l.lang}`}
                        >
                          <option value="">None</option>
                          {l.versions.map((v) => (
                            <option key={v.version} value={v.version}>
                              {pickerLabel(v, day)}
                              {v.version === l.default ? ' · default' : ''}
                            </option>
                          ))}
                        </Select>
                        {suggested(draft, 'langs', l.lang) && <FromRepo />}
                      </div>
                    ))}
                  </div>
                </fieldset>
              </Part>
            )}
            <Part id={anchor('data')} title="Data">
              <div data-tour="new-igloo-data">
                {copy && (
                  <p className="page__hint">
                    A copy starts without the data of {copy.igloo.name}. Pick what it needs; your access is checked again.
                  </p>
                )}
                <NewIglooData
                  making={{ template, kind, recorded: recorded.on, settings }}
                  fixable={keys}
                  picks={dataPicks}
                  onPicks={changed((v: Choice['data']) => setPart('data', v))}
                  fromRepo={(source) => (copy?.choices.data.includes(source) ? <span className="new-igloo__chip">In {copy.igloo.name}</span> : suggested(draft, 'data', source) && <FromRepo />)}
                  onFix={(key, value) => changed(setSettings)({ ...settings, [key]: value })}
                  onAsked={(source) => setAsked(`Request for ${source} sent. You’ll get a notice when it’s decided; then attach it from the igloo’s page.`)}
                />
              </div>
            </Part>
          </>
        )}
        {editing && teams.length > 0 && (
          <Part id={anchor('billing')} title="Billing">
            <BillTo teams={teams} value={billTo} fallback={choices.billing?.default?.id} running={editing.status === 'running'} onChange={changed(setBillTo)} />
          </Part>
        )}
        {editing && kind !== 'vm_windows' && (
          <Part id={anchor('languages')} title="Languages">
            <Languages igloo={editing} offers={choices.languages} onUpgraded={(igloo) => onSaved({ igloo, restart: [] })} />
          </Part>
        )}
        {kind !== 'vm_windows' && rstudioWithoutR(settings['workspace.apps'], shipped, choices.languages) && (
          <p className="notice" role="status">
            RStudio is picked, but no R version is offered to you, so RStudio will not start. Ask an admin to publish R, or for access to Language versions.
          </p>
        )}
        {drawn.map((section) => (
          <Part key={section.id} id={anchor(section.id)} title={section.name}>
            {section.groups.map((g) => (
              <fieldset key={g.name} className="new-igloo__group">
                <legend>{g.name}</legend>
                {g.fields.map((f) =>
                  f.def.key === 'ai.ai_providers' && !f.control.locked ? (
                    <AIProviders
                      key={f.def.key}
                      fromRepo={suggested(draft, 'settings', f.def.key)}
                      providers={choices.ai_providers}
                      ackText={choices.ai_ack_text}
                      value={settings[f.def.key]}
                      error={violationOf(f.def.key)?.message}
                      onChange={(v) => changed(setSettings)({ ...settings, [f.def.key]: v })}
                    />
                  ) : (f.def.key === 'gpu.models' || f.def.key === 'gpu.max_per_igloo') && !f.control.locked ? null : f.def.key === 'gpu.mode' && !f.control.locked ? (
                    <GPUChoice
                      key={f.def.key}
                      offers={gpus}
                      template={{ kind, gpu_driver: driverOf(templateId) }}
                      others={editing || copy ? [] : usable.filter((t) => gpus.some((o) => fits(o, t)))}
                      settings={settings}
                      waits={waitsForGPU}
                      fromRepo={suggested(draft, 'settings', f.def.key)}
                      error={(violationOf('gpu.mode') ?? violationOf('gpu.models') ?? violationOf('gpu.max_per_igloo'))?.message}
                      onChange={(v) => changed(setSettings)({ ...settings, ...v })}
                    />
                  ) : (
                  <Field
                    key={f.def.key}
                    field={f}
                    value={settings[f.def.key]}
                    violation={violationOf(f.def.key)}
                    // A virtual machine's sizes are not the setting that a request would raise.
                    requestable={requestable.fields.some((d) => d.key === f.def.key) && ents.get(f.def.key) === loaded.ents.get(f.def.key)}
                    named={namedBy[f.def.key]}
                    fromRepo={suggested(draft, 'settings', f.def.key)}
                    onAsk={() => setAsking({ def: f.def, value: ents.get(f.def.key)?.value })}
                    onChange={(v) => changed(setSettings)({ ...settings, [f.def.key]: v })}
                  />
                  ),
                )}
              </fieldset>
            ))}
          </Part>
        ))}
      </form>
      <aside className="new-igloo__summary" aria-labelledby={`${formId}-summary`} data-tour="new-igloo-summary">
        <h3 id={`${formId}-summary`}>Summary</h3>
        {editing ? (
          <RestartNote igloo={editing} edits={edits || { changed: [], restart: [] }} rebilled={!!billing_group} />
        ) : (
          <p className="new-igloo__counts">
            {countOf(have, most, pr ? 'Pull request igloos' : 'Igloos')} · {countOf(choices.counts.running, choices.counts.max_running, 'Running')}
          </p>
        )}
        {!editing && choices.team && !billing_group && (
          <p className="new-igloo__counts" data-tour="new-igloo-team">
            {teamLine(choices.team)}
            {choices.team.cores_used >= choices.team.cores_limit && '. A new igloo waits until the team has room.'}
          </p>
        )}
        {!editing && estimate && !waitsForGPU && (
          <p className="new-igloo__counts" role="status" data-tour="new-igloo-capacity">
            {estimate}
          </p>
        )}
        {recorded.on && (
          <p className="notice" data-tour="new-igloo-recorded">
            {kind === 'vm_windows' ? desktopRecordingText(choices.recordings_kept_days) : recordingText(choices.commands_kept_days)}{' '}
            {recorded.from && <span className="new-igloo__chip">{recorded.from}</span>}
          </p>
        )}
        {costs.estimate && (
          <p className="new-igloo__counts" data-tour="new-igloo-cost">
            {estimateLine(costs.estimate)}
          </p>
        )}
        {costs.budgets?.map((b) => (
          <p key={b.group.id} className={b.blocks_starts ? 'notice notice--error' : 'new-igloo__counts'} role={b.blocks_starts ? 'alert' : undefined} data-tour="new-igloo-budget">
            {budgetLine(b)}
          </p>
        ))}
        <Lines title="This igloo will be able to…" lines={s.will} />
        <Lines title="This igloo will not be able to…" lines={s.wont} />
        {full && (
          <p className="notice notice--error">
            {fullText(most, !!pr)}
          </p>
        )}
        {small && (
          <p className="notice notice--error" role="alert" data-tour="duplicate-disk">
            Choose a disk of at least {least} GB. {copy ? 'A copy can’t have a smaller one than what it is copied from.' : 'The team template takes up that much.'}
          </p>
        )}
        {violations.length > 0 && (
          <p className="notice notice--error" role="alert">
            {violations.length} {plural.select(violations.length) === 'one' ? 'setting needs' : 'settings need'} changing before you can{' '}
            {editing ? 'save' : 'create it'}.
          </p>
        )}
        {problem.other && (
          <p className="notice notice--error" role="alert">
            {problem.other}
          </p>
        )}
        {asked && (
          <p className="notice" role="status">
            {asked}
          </p>
        )}
        {!editing && !copy && (
          <Presets
            current={{ template_id: template, settings: chosen() }}
            onUse={(p) => {
              onDirty()
              // Checked again by the live check, as entitlements may have changed since it was saved (spec §6).
              setSettings({ ...defaults, ...p.settings })
              if (usable.some((t) => t.id === p.template_id)) setTemplate(p.template_id)
            }}
          />
        )}
        <div className="new-igloo__buttons">
          <Button
            onClick={() => {
              onDirty()
              setSettings(defaults)
            }}
            data-tour="new-igloo-reset"
          >
            {editing || copy ? 'Undo my changes' : 'Reset to my defaults'}
          </Button>
          <Button onClick={onCancel}>Cancel</Button>
          {editing ? (
            <Button variant="primary" type="submit" form={formId} loading={sending} disabled={stopped} data-tour="edit-igloo-save">
              Save settings
            </Button>
          ) : (
            <Button variant="primary" type="submit" form={formId} loading={sending} disabled={stopped} data-tour="new-igloo-create">
              {copy ? 'Duplicate igloo' : 'Create igloo'}
            </Button>
          )}
        </div>
      </aside>
      {asking && (
        <RequestAccess
          def={asking.def}
          current={asking.value}
          maxDays={requestable.max_days}
          onClose={() => setAsking(undefined)}
          onDone={() => {
            setAsked(`Request for ${asking.def.label} sent. You’ll get a notice when it’s decided.`)
            setAsking(undefined)
          }}
        />
      )}
    </div>
  )
}

/** Why no more igloos can be made. */
const fullText = (most: number, pr: boolean) =>
  pr
    ? most === 0
      ? 'You may not open pull requests in igloos yet. Request access to Pull request igloos per person.'
      : 'You have as many pull request igloos as you may. Delete or keep one to open another.'
    : most === 0
      ? 'You may not make igloos yet. Request access to Igloos per person.'
      : 'You have as many igloos as you may. Delete one to make another.'

/** The repository and branch whose own file may shape a pull request's igloo. */
const prFile = (pr: PickedPR) => (pr.fork ? undefined : { provider: pr.provider, repo: pr.repo, branch: pr.source_branch })

/** The pull request an igloo is made for, which cannot be changed here (spec §11.2). */
function PullRequestStart({ pr, graceHours }: { pr: PickedPR; graceHours?: number }) {
  return (
    <div className="new-igloo__group" data-tour="new-igloo-pr">
      <p>
        <a href={pr.url} target="_blank" rel="noopener noreferrer">
          #{pr.number} {pr.title}
        </a>
      </p>
      <p className="page__hint">
        {pr.repo}, branch {pr.source_branch}. The igloo starts with that branch checked out, and is deleted {graceHours ? `${graceHours} hours after` : 'once'} the pull request closes, unless you keep it.
      </p>
      {pr.fork && (
        <p className="notice" role="note">
          This code comes from {pr.fork}, where people outside your firm may have written it. Read it before you run it. Iglu does not use its settings file or run its setup steps.
        </p>
      )}
    </div>
  )
}

/** The team an igloo is billed to, where people may choose (spec §14.2). */
function BillTo({ teams, value, fallback, running, onChange }: { teams: { id: string; name: string }[]; value: string; fallback?: string; running?: boolean; onChange: (id: string) => void }) {
  return (
    <Select
      label="Billed to"
      value={value}
      disabled={running}
      onChange={(e) => onChange(e.target.value)}
      help={running ? 'Stop or save the igloo to bill it to another team.' : 'The team whose budget and pooled quotas it counts against.'}
      data-tour="new-igloo-billing"
    >
      {/* The team of an igloo whose owner has left it since. */}
      {!teams.some((t) => t.id === value) && <option value={value}>{value ? 'A team you are no longer in' : 'No team'}</option>}
      {teams.map((t) => (
        <option key={t.id} value={t.id}>
          {t.name}
          {t.id === fallback ? ' · default' : ''}
        </option>
      ))}
    </Select>
  )
}

type DataRefusal = { source: string; code: string; unmet?: string[] }

/** Create's refusal of data, source by source, with what each still needs. */
const dataRefusal = (detail: string, sources: DataRefusal[]) =>
  [detail, ...sources.map((s) => `${s.source}: ${s.unmet?.length ? s.unmet.join(' ') : s.code === 'not_entitled' ? 'not open to you.' : 'not allowed.'}`)].join(' ')

/** What an edit changes, and when it takes effect (spec §5.4: the dialog says which changes need a restart). */
function RestartNote({ igloo, edits, rebilled }: { igloo: Igloo; edits: { changed: string[]; restart: string[] }; rebilled: boolean }) {
  const billed = 'The new team is billed from the next hour.'
  if (!edits.changed.length) return <p className="new-igloo__counts">{rebilled ? billed : 'No changes yet.'}</p>
  const list = new Intl.ListFormat('en', { type: 'conjunction' })
  const takes = (l: string[]) => (l.length === 1 ? 'takes' : 'take')
  return (
    <p className="notice" role="status" data-tour="edit-igloo-restart">
      {igloo.status !== 'running'
        ? `${list.format(edits.changed)} ${takes(edits.changed)} effect when ${igloo.name} next starts.`
        : edits.restart.length
          ? `${list.format(edits.restart)} ${takes(edits.restart)} effect when ${igloo.name} restarts.${edits.restart.length < edits.changed.length ? ' The rest apply within a minute.' : ''}`
          : 'These apply within a minute, with no restart.'}
      {rebilled && ` ${billed}`}
    </p>
  )
}

/** Up to five named sets of choices to start from (spec §6), saved and deleted here. */
function Presets({ current, onUse }: { current: { template_id: string; settings: Settings }; onUse: (p: Preset) => void }) {
  const [presets, setPresets] = useState<Preset[]>()
  const [saving, setSaving] = useState(false)
  const load = () =>
    getJSON<{ presets: Preset[] }>('/api/me/igloo-presets').then(
      (r) => setPresets(r.presets),
      () => setPresets([]),
    )
  useEffect(() => {
    load()
  }, [])
  if (!presets) return null
  return (
    <div className="new-igloo__presets" data-tour="new-igloo-presets">
      {presets.length > 0 && (
        <Select
          label="Start from a preset"
          value=""
          onChange={(e) => {
            const p = presets.find((x) => x.id === e.target.value)
            if (p) onUse(p)
          }}
        >
          <option value="">Choose a preset</option>
          {presets.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </Select>
      )}
      <div>
        <Button variant="ghost" onClick={() => setSaving(true)} data-tour="new-igloo-save-preset">
          Save as my preset
        </Button>
      </div>
      {saving && (
        <SavePreset
          presets={presets}
          current={current}
          onClose={() => setSaving(false)}
          onChanged={() => {
            load()
          }}
        />
      )}
    </div>
  )
}

function SavePreset({
  presets,
  current,
  onClose,
  onChanged,
}: {
  presets: Preset[]
  current: { template_id: string; settings: Settings }
  onClose: () => void
  onChanged: () => void
}) {
  const formId = useId()
  const [name, setName] = useState('')
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const full = presets.length >= 5 && !presets.some((p) => p.name === name.trim())
  const save = (e: FormEvent) => {
    e.preventDefault()
    if (!name.trim()) return setProblem('Give the preset a name.')
    setSending(true)
    setProblem('')
    sendJSON<Preset>('POST', '/api/me/igloo-presets', { name: name.trim(), ...current }).then(
      () => {
        onChanged()
        onClose()
      },
      (err: unknown) => {
        setSending(false)
        const { detail } = err instanceof ApiError ? err : new ApiError(0)
        setProblem(detail || 'Unable to save the preset. Check your connection and try again.')
      },
    )
  }
  const remove = (p: Preset) =>
    sendJSON('DELETE', `/api/me/igloo-presets/${p.id}`).then(onChanged, () => setProblem(`Unable to delete ${p.name}. Check your connection and try again.`))
  return (
    <Dialog
      open
      onClose={onClose}
      title="Save as my preset"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form={formId} loading={sending} disabled={full} data-tour="new-igloo-preset-save">
            Save preset
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={save} noValidate>
        <TextField
          label="Preset name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          maxLength={60}
          help={
            full
              ? 'You have 5 presets. Delete one below, or use the name of one to replace it.'
              : 'The template and settings chosen now. A preset of the same name is replaced.'
          }
          error={problem || undefined}
          autoComplete="off"
        />
      </form>
      {presets.length > 0 && (
        <ul className="rows" aria-label="Your presets">
          {presets.map((p) => (
            <li key={p.id} className="rows__split">
              <span className="rows__grow">{p.name}</span>
              <Button variant="ghost" aria-label={`Delete ${p.name}`} onClick={() => remove(p)}>
                Delete
              </Button>
            </li>
          ))}
        </ul>
      )}
    </Dialog>
  )
}

function Part({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section id={id} className="new-igloo__part" aria-labelledby={`${id}-title`}>
      <h3 id={`${id}-title`}>{title}</h3>
      {children}
    </section>
  )
}

/** What each kind is for (spec §12.18). */
const kindNote: Record<WorkspaceKind, string> = {
  lxc: 'Starts in seconds and uses only the memory your programs need. Right for most work.',
  vm_linux: 'A computer of its own, with its own kernel. For Docker without limits, kernel modules and a whole GPU. It takes longer to start.',
  vm_windows: 'For tools that run only on Windows. Its desktop opens in your browser. It has no terminal, jobs or web hosting of its own, and takes longer to start.',
}

function Radio({ name, checked, onChange, label, note }: { name: string; checked: boolean; onChange: () => void; label: string; note: string }) {
  const id = useId()
  return (
    <div className="check">
      <input id={id} type="radio" className="check__box" name={name} checked={checked} onChange={onChange} aria-describedby={`${id}-note`} />
      <label className="check__label" htmlFor={id}>
        {label}
      </label>
      <p id={`${id}-note`} className="check__note">
        {note}
      </p>
    </div>
  )
}

function Lines({ title, lines }: { title: string; lines: { key: string; text: string; from?: string }[] }) {
  if (lines.length === 0) return null
  return (
    <>
      <h4>{title}</h4>
      <ul className="new-igloo__lines">
        {lines.map((l) => (
          <li key={l.key}>
            {l.text}
            {l.from && <span className="new-igloo__chip">{l.from}</span>}
          </li>
        ))}
      </ul>
    </>
  )
}

/** What a pick option shows in place of its id, such as an egress set's name. */
type Named = Map<string, { name: string; description: string; unavailable?: string }>
type FieldProps = { field: Drawn; value: unknown; violation?: Violation; requestable: boolean; named?: Named; fromRepo: boolean; onAsk: () => void; onChange: (v: unknown) => void }

/** Marks a choice that stands as the repository's file suggested it (spec §6, §11.1). */
const FromRepo = () => <span className="new-igloo__chip">Settings suggested by this repo</span>

/** One setting, offering only what the person is entitled to, with Request access where it is locked (spec §6). */
function Field({ field: { def, control }, value, violation, requestable, named, fromRepo, onAsk, onChange }: FieldProps) {
  const id = useId()
  const error = violation?.message
  const ask = control.locked && requestable && (
    <Button variant="ghost" icon="lock" aria-label={`Request access to ${def.label}`} onClick={onAsk} data-tour={`new-igloo-request-${def.key}`}>
      Request access
    </Button>
  )
  const lockNote = 'Locked by policy.'
  switch (control.kind) {
    case 'switch':
      return (
        <div className="new-igloo__field">
          <Checkbox
            label={def.label}
            checked={value === true}
            disabled={control.locked}
            note={control.required ? 'On, required by policy.' : control.locked ? lockNote : def.help}
            onChange={(e) => onChange(e.target.checked)}
          />
          {fromRepo && <FromRepo />}
          {ask}
          {error && <p className="notice notice--error">{error}</p>}
        </div>
      )
    case 'number': {
      const unit = def.unit ? ` ${def.unit}` : ''
      const help = control.locked
        ? lockNote
        : control.max === null
          ? `${def.help} Any number${control.min ? ` from ${control.min}` : ''}.`
          : `${def.help} From ${control.min} to ${control.max}${unit}.`
      const n = typeof value === 'number' ? value : control.min
      return (
        <div className="new-igloo__field">
          <div className="field">
            <label className="field__label" htmlFor={id}>
              {def.unit ? `${def.label} (${def.unit})` : def.label}
            </label>
            <div className="new-igloo__number">
              <input
                id={id}
                className="field__input"
                type="number"
                inputMode="numeric"
                min={control.min}
                max={control.max ?? undefined}
                value={typeof value === 'number' ? String(value) : ''}
                disabled={control.locked}
                aria-invalid={error ? true : undefined}
                aria-describedby={`${id}-note`}
                onChange={(e) => onChange(e.target.value === '' ? '' : Number(e.target.value))}
              />
              {control.max !== null && !control.locked && (
                <input
                  type="range"
                  className="new-igloo__slider"
                  aria-label={`${def.label}, slider`}
                  min={control.min}
                  max={control.max}
                  value={Math.min(Math.max(n, control.min), control.max)}
                  onChange={(e) => onChange(Number(e.target.value))}
                />
              )}
            </div>
            {error ? (
              <p id={`${id}-note`} className="field__error">
                <Icon name="alert" />
                {error}
              </p>
            ) : (
              <p id={`${id}-note`} className="field__help">
                {help}
              </p>
            )}
          </div>
          {fromRepo && <FromRepo />}
          {ask}
        </div>
      )
    }
    case 'choice':
      return (
        <div className="new-igloo__field">
          <Select
            label={def.label}
            value={String(value ?? '')}
            disabled={control.locked}
            onChange={(e) => onChange(e.target.value)}
            help={control.locked ? lockNote : control.required ? `${def.help} Required by policy: at least ${choiceWord(control.options[0])}.` : def.help}
            error={error}
          >
            {control.options.map((o) => (
              <option key={o} value={o}>
                {choiceWord(o)}
              </option>
            ))}
          </Select>
          {fromRepo && <FromRepo />}
          {ask}
        </div>
      )
    case 'pick': {
      const list = Array.isArray(value) ? value.map(String) : []
      return (
        <fieldset className="new-igloo__field new-igloo__pick">
          <legend>{def.label}</legend>
          <p className="field__help">{control.locked ? `None available to you. ${lockNote}` : def.help}</p>
          {fromRepo && <FromRepo />}
          {control.options.map((o) => {
            const n = named?.get(o)
            // Locked (a registry secret the person may not use): offered greyed with why, though one already picked can be cleared.
            return (
              <Checkbox
                key={o}
                label={n?.name ?? o}
                note={n?.unavailable ?? (n?.description || undefined)}
                checked={list.includes(o)}
                disabled={!!n?.unavailable && !list.includes(o)}
                onChange={(e) => onChange(control.options.filter((x) => (x === o ? e.target.checked : list.includes(x))))}
              />
            )
          })}
          {ask}
          {error && <p className="notice notice--error">{error}</p>}
        </fieldset>
      )
    }
  }
}

/** One choice in place of the three GPU settings (spec §6, §12.17): what the template can use, with how many are free now. */
function GPUChoice({ offers, template, others, settings, waits, fromRepo, error, onChange }: {
  offers: GPUOffer[]
  template: { kind: WorkspaceKind; gpu_driver: string }
  /** Templates the person may use that fit some offer. */
  others: { name: string }[]
  settings: Settings
  waits: boolean
  fromRepo: boolean
  error?: string
  onChange: (v: Settings) => void
}) {
  const here = offers.filter((o) => fits(o, template))
  const asked = askedGPU(settings)
  const picked = asked && here.find((o) => offerKey(o) === offerKey(asked))
  const help = waits
    ? 'All of these are in use. The igloo waits in the queue until one is free.'
    : here.length
      ? 'The igloo has it while it runs, and gives it back when it stops.'
      : offers.length === 0
        ? 'No node has a GPU for you now.'
        : others.length
          ? `This template cannot use a GPU. For one, pick ${new Intl.ListFormat('en', { type: 'disjunction' }).format(others.map((t) => t.name))} under Basics.`
          : 'This template cannot use a GPU. Ask IT for one that can.'
  return (
    <div className="new-igloo__field" data-tour="new-igloo-gpu">
      <Select
        label="GPU"
        value={asked ? offerKey(asked) : ''}
        disabled={here.length === 0 && !asked}
        help={help}
        error={error}
        onChange={(e) => {
          const o = here.find((x) => offerKey(x) === e.target.value)
          onChange(o ? askForGPU(o, 1) : noGPU)
        }}
      >
        <option value="">None</option>
        {here.map((o) => (
          <option key={offerKey(o)} value={offerKey(o)}>
            {offerText(o)}
          </option>
        ))}
        {asked && !picked && <option value={offerKey(asked)}>{asked.model ? gpuText(asked) : choiceWord(asked.mode)} (not offered now)</option>}
      </Select>
      {picked && picked.most > 1 && (
        <Select label="How many" value={String(asked.count)} onChange={(e) => onChange(askForGPU(picked, Number(e.target.value)))}>
          {Array.from({ length: Math.max(picked.most, asked.count) }, (_, i) => (
            <option key={i}>{i + 1}</option>
          ))}
        </Select>
      )}
      {fromRepo && <FromRepo />}
    </div>
  )
}

type AIChoice = components['schemas']['AIProviderChoice']

/** The AI assistants step (spec §12.11): each provider with the domains it opens and whether it goes through the firm's gateway; the usage policy is ticked once per provider before it can be chosen. */
function AIProviders({ providers, ackText, value, error, fromRepo, onChange }: { providers: AIChoice[]; ackText: string; value: unknown; error?: string; fromRepo: boolean; onChange: (v: string[]) => void }) {
  const list = Array.isArray(value) ? value.map(String) : []
  const [acked, setAcked] = useState(() => new Set(providers.filter((p) => p.acknowledged).map((p) => p.id)))
  const [saving, setSaving] = useState('')
  const [failed, setFailed] = useState('')
  const tick = (id: string) => {
    setSaving(id)
    setFailed('')
    sendJSON<void>('POST', '/api/me/ai-acknowledgements', { provider: id }).then(
      () => {
        setSaving('')
        setAcked(new Set([...acked, id]))
      },
      () => {
        setSaving('')
        setFailed(id)
      },
    )
  }
  return (
    <fieldset className="new-igloo__field new-igloo__pick" data-tour="new-igloo-ai">
      <legend>AI providers</legend>
      <p className="field__help">The AI assistants this igloo may reach. Every other AI service stays blocked.</p>
      {fromRepo && <FromRepo />}
      {providers.map((p) => (
        <div key={p.id} className="new-igloo__ai">
          <Checkbox
            label={p.name}
            note={`${p.description ? `${p.description} ` : ''}Opens ${p.egress_domains.join(', ')}. ${p.via_gateway ? 'Goes through the firm’s AI gateway.' : 'Direct, not through the firm’s AI gateway.'}`}
            checked={list.includes(p.id)}
            disabled={!acked.has(p.id) && !list.includes(p.id)}
            onChange={(e) => onChange(providers.map((x) => x.id).filter((x) => (x === p.id ? e.target.checked : list.includes(x))))}
          />
          {p.data_terms_url && (
            <a className="new-igloo__terms" href={p.data_terms_url} target="_blank" rel="noreferrer noopener">
              {p.name} data terms
            </a>
          )}
          {!acked.has(p.id) && (
            <Checkbox
              label={ackText}
              note={saving === p.id ? 'Saving…' : failed === p.id ? 'Unable to save. Check your connection and tick it again.' : `Needed once before you choose ${p.name}.`}
              checked={saving === p.id}
              disabled={saving === p.id}
              onChange={(e) => e.target.checked && tick(p.id)}
            />
          )}
        </div>
      ))}
      {error && <p className="notice notice--error">{error}</p>}
    </fieldset>
  )
}

type RepoList = { status: 'loading' } | { status: 'error' } | { status: 'ready'; repos: Repo[]; problems: { provider: string; message: string }[] }

/** The person's repositories; read again when after changes, such as a repository just made. */
export function useRepos(after?: string) {
  const [list, setList] = useState<RepoList>({ status: 'loading' })
  const [asked, setAsked] = useState(0)
  const [refreshing, setRefreshing] = useState(false)
  useEffect(() => {
    getJSON<{ repos: Repo[]; problems: { provider: string; message: string }[] }>(reposPath(asked > 0))
      .then(
        (r) => setList({ status: 'ready', ...r }),
        // A refresh that fails keeps the list already shown.
        () => setList((had) => (had.status === 'ready' ? had : { status: 'error' })),
      )
      .finally(() => setRefreshing(false))
  }, [after, asked])
  const refresh = () => {
    setRefreshing(true)
    setAsked((n) => n + 1)
  }
  return { list, refresh, refreshing }
}

export const providerName: Record<string, string> = { github: 'GitHub', azure_devops: 'Azure DevOps' }
export const repoKey = (r: { provider: string; full_name?: string; repo?: string }) => `${r.provider} ${r.full_name ?? r.repo}`

/** The repositories to clone, each with its branch (spec §6, §10). */
export function Repositories({
  repos,
  refresh,
  refreshing,
  rows,
  onRows,
  max = maxRepos,
}: {
  repos: RepoList
  refresh: () => void
  refreshing: boolean
  rows: Row[]
  onRows: (rows: Row[]) => void
  max?: number
}) {
  if (repos.status === 'loading') return <Skeleton label="Loading your repositories" lines={2} />
  if (repos.status === 'error')
    return <p className="notice notice--error">Unable to list your repositories. Check your connection, or start from a blank workspace.</p>
  const set = (id: number, part: Partial<Clone>) => onRows(rows.map((r) => (r.id === id ? { ...r, ...part } : r)))
  return (
    <fieldset className="new-igloo__group" data-tour="new-igloo-repos">
      <legend>Repositories</legend>
      <div>
        <Button variant="ghost" loading={refreshing} onClick={refresh}>
          Refresh list
        </Button>
      </div>
      {repos.problems.map((p) => (
        <p key={p.provider} className="notice">
          {providerName[p.provider] ?? p.provider}: {p.message}
        </p>
      ))}
      {repos.repos.length === 0 ? (
        <p className="page__hint">No repositories you may clone. Start from a blank workspace instead.</p>
      ) : (
        rows.map((row, at) => (
          <RepoRow
            key={row.id}
            n={at + 1}
            row={row}
            repos={repos.repos}
            onChange={(part) => set(row.id, part)}
            onRemove={rows.length > 1 ? () => onRows(rows.filter((r) => r.id !== row.id)) : undefined}
          />
        ))
      )}
      {repos.repos.length > 0 && rows.length < max && (
        <div>
          <Button icon="plus" onClick={() => onRows([...rows, { id: Math.max(...rows.map((r) => r.id)) + 1, provider: 'github', repo: '' }])}>
            Add another repository
          </Button>
        </div>
      )}
    </fieldset>
  )
}

function RepoRow({
  n,
  row,
  repos,
  onChange,
  onRemove,
}: {
  n: number
  row: Row
  repos: Repo[]
  onChange: (part: Partial<Clone>) => void
  onRemove?: () => void
}) {
  const [branches, setBranches] = useState<string[] | 'loading' | 'error'>()
  const chosen = repos.find((r) => row.repo && repoKey(r) === repoKey(row))
  useEffect(() => {
    if (!chosen) return setBranches(undefined)
    setBranches('loading')
    const q = new URLSearchParams({ provider: chosen.provider, repo: chosen.full_name })
    let current = true
    getJSON<{ branches: string[] }>(`/api/repos/branches?${q}`).then(
      (r) => current && setBranches(r.branches),
      () => current && setBranches('error'),
    )
    return () => {
      current = false
    }
  }, [chosen?.provider, chosen?.full_name])
  const providers = [...new Set(repos.map((r) => r.provider))]
  const label = n === 1 ? 'Repository' : `Repository ${n}`
  return (
    <div className="new-igloo__repo">
      <Select
        label={label}
        value={chosen ? repoKey(chosen) : ''}
        onChange={(e) => {
          const r = repos.find((x) => repoKey(x) === e.target.value)
          onChange(r ? { provider: r.provider, repo: r.full_name, branch: undefined, ref: undefined } : { repo: '' })
        }}
        data-tour="new-igloo-repo"
      >
        <option value="">Choose a repository</option>
        {providers.map((p) => (
          <optgroup key={p} label={providerName[p] ?? p}>
            {repos
              .filter((r) => r.provider === p)
              .map((r) => (
                <option key={repoKey(r)} value={repoKey(r)}>
                  {r.full_name}
                </option>
              ))}
          </optgroup>
        ))}
      </Select>
      {chosen && (
        <Select
          label={n === 1 ? 'Branch' : `Branch ${n}`}
          value={row.branch ?? chosen.default_branch}
          disabled={!Array.isArray(branches)}
          onChange={(e) => onChange({ branch: e.target.value === chosen.default_branch ? undefined : e.target.value })}
          help={branches === 'error' ? 'Unable to list its branches; its default branch is cloned.' : undefined}
        >
          {(Array.isArray(branches) ? branches : [chosen.default_branch]).map((b) => (
            <option key={b} value={b}>
              {b === chosen.default_branch ? `${b} (default)` : b}
            </option>
          ))}
        </Select>
      )}
      {chosen && (
        <TextField
          label={n === 1 ? 'Ref (optional)' : `Ref ${n} (optional)`}
          help="A commit, tag or ref such as refs/pull/12/head, checked out after the clone."
          value={row.ref ?? ''}
          maxLength={250}
          onChange={(e) => onChange({ ref: e.target.value.trim() || undefined })}
        />
      )}
      {chosen && (
        <Checkbox
          label="Latest commit only"
          note="A shallow clone, quicker for large repositories."
          checked={row.shallow === true}
          onChange={(e) => onChange({ shallow: e.target.checked || undefined })}
        />
      )}
      {onRemove && (
        <div>
          <Button variant="ghost" onClick={onRemove} aria-label={`Remove ${label.toLowerCase()}`}>
            Remove
          </Button>
        </div>
      )}
    </div>
  )
}

/** After Create: the steps to Ready, followed live until it gets there or fails (spec §6). */
function Progress({ first, copied }: { first: Igloo; copied: boolean }) {
  const [igloo, setIgloo] = useState(first)
  const cloning = !copied && igloo.repos.length > 0
  const reached = useRef(0) // the last step reached, to mark where an error stopped it
  const p = progress(igloo.status, cloning, igloo.setup)
  const hasSteps = igloo.status === 'running' && !!igloo.setup?.steps
  const setup = useSetup(igloo.id, hasSteps)
  const look = () => getJSON<Igloo>(`/api/igloos/${igloo.id}`).then(setIgloo, () => setIgloo({ ...igloo }))
  if (p.at >= 0) reached.current = p.at
  useEffect(() => {
    if (!busy(igloo.status) && !(hasSteps && settingUp(igloo.setup))) return
    const timer = setTimeout(look, watchEvery)
    return () => clearTimeout(timer)
  }, [igloo])
  const cloned = cloneProgress(igloo.status_detail)
  return (
    <div className="new-igloo__progress" data-tour="new-igloo-progress">
      <ol className="stepper">
        {p.steps.map((step, i) => {
          const state = p.done || i < reached.current ? 'done' : i === reached.current ? (p.failed ? 'failed' : 'now') : 'later'
          return (
            <li key={step} className={`stepper__step stepper__step--${state}`} aria-current={state === 'now' ? 'step' : undefined}>
              <span className="stepper__mark" aria-hidden="true">
                {state === 'done' ? <Icon name="check" /> : state === 'failed' ? <Icon name="alert" /> : i + 1}
              </span>
              <span>
                {step}
                {state === 'done' && <span className="visually-hidden">, done</span>}
                {state === 'failed' && <span className="visually-hidden">, failed</span>}
              </span>
            </li>
          )
        })}
      </ol>
      <p role="status">
        {p.done ? `${igloo.name} is ready.` : hasSteps ? 'The igloo runs, so you can open it already.' : p.failed ? '' : `${statusLabel(igloo.status)}${igloo.status_detail ? `: ${igloo.status_detail}` : ''}…`}
      </p>
      {!p.done && !p.failed && cloned !== undefined && <progress className="reviews__bar" max={100} value={cloned} aria-label="Clone progress" />}
      {hasSteps && <SetupPanel iglooId={igloo.id} owner running setup={setup} onRetried={look} />}
      {igloo.status === 'error' && (
        <p className="notice notice--error" role="alert">
          {igloo.error || 'It stopped with an error.'} Its card on the Dashboard shows what you can do next.
        </p>
      )}
      {!p.done && !p.failed && <p className="page__hint">You can close this. It carries on, and its card on the Dashboard shows how it is going.</p>}
    </div>
  )
}
