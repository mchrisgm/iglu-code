import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendFile, sendJSON, type Me } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, TextArea, TextField } from '../components'
import { idFrom } from './egressSetView'
import { ObjectTabs } from './History'
import type { VersionedKind } from './historyView'
import {
  identityWarning,
  keptCatalogDraft,
  locationBody,
  locationDraft,
  protectionBody,
  protectionDraft,
  protectionRules,
  providerText,
  ruleBody,
  ruleDraft,
  sourceText,
  templateBody,
  templateDraft,
  type BranchProtection,
  type Identities,
  type LocationDraft,
  type NamePreview,
  type NamingRule,
  type ProtectionDraft,
  type RepoLocation,
  type RepoTemplate,
  type RuleDraft,
  type TemplateDraft,
} from './repoCatalogView'
import './shell.css'
import { StepUp, useKept } from './StepUp'
import { PersonPicker } from './PersonPicker'
import { useLoad } from './useLoad'
import { NoAzureDevOps, useMicrosoft } from './useMicrosoft'

const manage = 'catalog.projects.manage'

type Item = { id: string; name: string; version: number; description?: string }
type FieldsProps<D, T> = {
  draft: D
  edit: (patch: Partial<D>) => void
  failed: (field: string) => string | undefined
  existing?: T
}

/** One catalogue of Admin → Projects & repositories (spec §10.1): how its list, page and form read. */
type Catalogue<T extends Item, D extends { id: string; name: string }> = {
  kind: VersionedKind
  route: string
  api: string
  listKey: string
  plural: string
  noun: string
  tour: string
  hint: string
  empty: string
  draft: (item?: T) => D
  body: (draft: D) => object
  meta: (item: T) => ReactNode[]
  /** What the admin must know above the list, from the list's answer. */
  notice?: (answer: Record<string, unknown>) => ReactNode
  /** What names one, when that is not policies. */
  namedBy?: string
  /** What deleting one takes, where it is not policies that name it. */
  deleting?: string
  Fields: (props: FieldsProps<D, T>) => ReactNode
  View: (props: { item: T }) => ReactNode
}

function CatalogueList<T extends Item, D extends { id: string; name: string }>({ c }: { c: Catalogue<T, D> }) {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<Record<string, unknown>>(c.api))
  const items = loaded.status === 'ready' ? ((loaded.data[c.listKey] as T[] | undefined) ?? []) : []
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>{c.plural[0].toUpperCase() + c.plural.slice(1)}</h1>
        {me.permissions.includes(manage) && (
          <Link to={`${c.route}/new`} className="btn btn--primary" data-tour={`${c.tour}-new`}>
            New {c.noun}
          </Link>
        )}
      </div>
      <p className="page__hint">{c.hint}</p>
      {loaded.status === 'ready' && c.notice?.(loaded.data)}
      {loaded.status === 'loading' && <Skeleton label={`Loading ${c.plural}`} lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title={`You don’t have access to ${c.plural}`}>Reading them needs the policies.read permission.</ErrorState>
        ) : (
          <ErrorState title={`Unable to load ${c.plural}`} onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (items.length === 0 ? (
          <EmptyState title={`No ${c.plural} yet`}>{c.empty}</EmptyState>
        ) : (
          <ul className="rows" aria-label={c.plural} data-tour={`${c.tour}-list`}>
            {items.map((item) => (
              <li key={item.id}>
                <div className="rows__title">
                  <Link to={`${c.route}/${encodeURIComponent(item.id)}`}>{item.name}</Link>
                  <span className="rows__source">{item.id}</span>
                </div>
                {item.description && <p className="settings__help">{item.description}</p>}
                <div className="rows__meta">
                  {c.meta(item).map((m, i) => (
                    <span key={i}>{m}</span>
                  ))}
                </div>
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

function CataloguePage<T extends Item, D extends { id: string; name: string }>({ c }: { c: Catalogue<T, D> }) {
  const { id = 'new' } = useParams()
  return <CatalogueLoad key={id} c={c} id={id} />
}

function CatalogueLoad<T extends Item, D extends { id: string; name: string }>({ c, id }: { c: Catalogue<T, D>; id: string }) {
  const loaded = useLoad(() => (id === 'new' ? Promise.resolve(undefined) : getJSON<T>(`${c.api}/${encodeURIComponent(id)}`)))
  const back = (
    <Link to={c.route} className="page__back">
      All {c.plural}
    </Link>
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label={`Loading the ${c.noun}`} lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title={`No such ${c.noun}`}>Check the address.</ErrorState>
        ) : (
          <ErrorState title={`Unable to load the ${c.noun}`} onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <CatalogueEditor c={c} item={loaded.data} back={back} onSaved={loaded.retry} />
}

function CatalogueEditor<T extends Item, D extends { id: string; name: string }>({
  c,
  item,
  back,
  onSaved,
}: {
  c: Catalogue<T, D>
  item?: T
  back: ReactNode
  onSaved: () => void
}) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const [kept, version] = useKept((draft) => keptCatalogDraft(draft, c.draft()), item?.version)
  const canEdit = me.permissions.includes(manage)
  const [draft, setDraft] = useState<D | undefined>(() => kept ?? (item ? undefined : c.draft()))
  const [idTouched, setIdTouched] = useState(false)
  const [saving, setSaving] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const failedWith = (e: unknown) => {
    setSaving(false)
    const failure = e instanceof ApiError ? e : new ApiError(0)
    if (failure.code === 'step_up_required') setAskSignIn(true)
    else if (failure.code === 'change_proposed') {
      setDraft(undefined)
      setDeleting(false)
      setError(failure)
    } else setError(failure)
  }
  const save = () => {
    if (!draft) return
    setSaving(true)
    setError(undefined)
    const request = item
      ? sendJSON<T>('PUT', `${c.api}/${encodeURIComponent(item.id)}`, {
          ...c.body(draft),
          version,
        })
      : sendJSON<T>('POST', c.api, { ...c.body(draft), id: draft.id })
    request.then((saved) => {
      setSaving(false)
      if (!item)
        return navigate(`${c.route}/${encodeURIComponent(saved.id)}`, {
          replace: true,
        })
      setDraft(undefined)
      onSaved()
    }, failedWith)
  }
  const remove = () => {
    if (!item) return
    setSaving(true)
    setError(undefined)
    sendJSON('DELETE', `${c.api}/${encodeURIComponent(item.id)}`).then(
      () => navigate(c.route, { replace: true }),
      (e: unknown) => {
        setDeleting(false)
        failedWith(e)
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const edit = (patch: Partial<D>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field) setError(undefined)
  }
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{item ? item.name : `New ${c.noun}`}</h1>
        {item && !draft && canEdit && (
          <span className="page__actions">
            <Button variant="danger" onClick={() => setDeleting(true)} data-tour={`${c.tour}-delete`}>
              Delete
            </Button>
            <Button variant="primary" onClick={() => setDraft(c.draft(item))} data-tour={`${c.tour}-edit`}>
              Edit
            </Button>
          </span>
        )}
      </div>
      {item && <ObjectTabs kind={c.kind} id={item.id} current="details" />}
      {kept && (
        <p className="notice" role="status">
          You’re signed in again. Your changes are back: check them and save.
        </p>
      )}
      {error?.code === 'change_proposed' && (
        <p className="notice" role="status">
          Sent for approval. It applies when a second person approves it. <Link to="/admin/changes">See change requests</Link>
        </p>
      )}
      {draft ? (
        <div className="page__form" data-tour={`${c.tour}-form`}>
          <TextField
            label="Name"
            value={draft.name}
            maxLength={100}
            onChange={(e) =>
              edit({
                name: e.target.value,
                id: item || idTouched ? draft.id : idFrom(e.target.value),
              } as Partial<D>)
            }
            error={failed('name')}
            required
          />
          {!item && (
            <TextField
              label="ID"
              value={draft.id}
              maxLength={64}
              spellCheck={false}
              help={`${c.namedBy ?? 'Policies'} name it by this. It can’t be changed later.`}
              onChange={(e) => {
                setIdTouched(true)
                edit({ id: e.target.value } as Partial<D>)
              }}
              error={failed('id')}
              required
            />
          )}
          <c.Fields draft={draft} edit={edit} failed={failed} existing={item} />
        </div>
      ) : (
        item && <c.View item={item} />
      )}
      {error && !field && error.code !== 'change_proposed' && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label={`Unsaved ${c.noun}`}>
          <span>{item ? 'Unsaved changes' : `New ${c.noun}, not saved`}</span>
          <Button onClick={() => (item ? (setDraft(undefined), setError(undefined)) : navigate(c.route))}>{item ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour={`${c.tour}-save`}>
            {item ? 'Save' : 'Create'}
          </Button>
        </div>
      )}
      {item && (
        <Dialog
          open={deleting}
          onClose={() => setDeleting(false)}
          title={`Delete the ${c.noun} ${item.name}?`}
          footer={
            <>
              <Button onClick={() => setDeleting(false)}>Cancel</Button>
              <Button variant="danger" loading={saving} onClick={remove} data-tour={`${c.tour}-delete-confirm`}>
                Delete {c.noun}
              </Button>
            </>
          }
        >
          <p>{c.deleting ?? 'Policies that name it must stop first. Projects and repositories already made keep their names and settings.'}</p>
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} version={version} />
    </main>
  )
}

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="facts">
      {rows.map(([k, v]) => (
        <div key={k}>
          <dt>{k}</dt>
          <dd>{v}</dd>
        </div>
      ))}
    </dl>
  )
}

const appliesText: Record<RuleDraft['applies_to'], string> = {
  repo: 'Repositories',
  project: 'Projects',
  igloo: 'Igloos',
  site: 'Sites',
  template: 'Team templates',
}

/** The rule as it stands, rendered for a person the admin picks, so a template is checked before it is saved. */
function RulePreview({ draft }: { draft: RuleDraft }) {
  const [person, setPerson] = useState('')
  const [project, setProject] = useState('Risk Model')
  const [shown, setShown] = useState<{
    preview?: NamePreview
    problem?: string
  }>({})
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const body = JSON.stringify({
    draft: ruleBody(draft),
    sample_user: person || undefined,
    project,
    name: project,
  })
  useEffect(() => {
    clearTimeout(timer.current)
    timer.current = setTimeout(() => {
      sendJSON<NamePreview>('POST', '/api/naming/preview', JSON.parse(body)).then(
        (preview) => setShown({ preview }),
        (e: unknown) =>
          setShown({
            problem: (e instanceof ApiError && e.detail) || 'Unable to show an example right now.',
          }),
      )
    }, 300)
    return () => clearTimeout(timer.current)
  }, [body])
  const p = shown.preview
  return (
    <section aria-label="Example" className="page__form" data-tour="naming-rule-preview">
      <h2>Example</h2>
      <TextField label="Project name" value={project} maxLength={200} onChange={(e) => setProject(e.target.value)} />
      <PersonPicker label="Person whose name, group and cost centre fill the tokens" none="You" value={person} onChange={(id) => setPerson(id)} />
      <p aria-live="polite">
        {shown.problem ? (
          shown.problem
        ) : p ? (
          <>
            Gives <code>{p.name || '(empty)'}</code>
            {p.violations.length > 0 ? `, which breaks the rule: ${p.violations.map((v) => v.message).join(' ')}` : ', which passes the rule.'}
          </>
        ) : (
          'Working out an example…'
        )}
      </p>
    </section>
  )
}

const rules: Catalogue<NamingRule, RuleDraft> = {
  kind: 'naming_rule',
  route: '/admin/naming-rules',
  api: '/api/admin/naming-rules',
  listKey: 'rules',
  plural: 'naming rules',
  noun: 'naming rule',
  tour: 'naming-rule',
  hint: 'A rule makes names for new repositories, projects, igloos or sites from a template, and checks names people type. Policies choose which rules a group uses.',
  empty: 'Create a rule, then name it in a policy’s Projects section so people can make repositories.',
  draft: ruleDraft,
  body: ruleBody,
  meta: (r) => [appliesText[r.applies_to], <code key="t">{r.template}</code>, r.user_editable === 'locked' ? 'Locked' : 'Editable within the rule'],
  Fields: ({ draft, edit, failed }) => (
    <>
      <TextField
        label="Description"
        value={draft.description}
        maxLength={500}
        help="Optional."
        onChange={(e) => edit({ description: e.target.value })}
        error={failed('description')}
      />
      <Select label="Names" value={draft.applies_to} onChange={(e) => edit({ applies_to: e.target.value as RuleDraft['applies_to'] })}>
        {Object.entries(appliesText).map(([v, t]) => (
          <option key={v} value={v}>
            {t}
          </option>
        ))}
      </Select>
      <TextField
        label="Template"
        value={draft.template}
        spellCheck={false}
        help="Tokens {project} {name} {user} {group} {costcentre} {yyyy} {yy} {mm} {seq} ({seq:3} pads to 3 digits). Filters |lower |upper |kebab |snake |trunc:N |ascii, as in {project|kebab|trunc:40}."
        onChange={(e) => edit({ template: e.target.value })}
        error={failed('template')}
        required
      />
      <TextField
        label="Allowed pattern"
        value={draft.allowed_pattern}
        spellCheck={false}
        help="A regular expression. Empty allows 3 to 64 lower-case letters, digits and hyphens."
        onChange={(e) => edit({ allowed_pattern: e.target.value })}
        error={failed('allowed_pattern')}
      />
      <TextField
        label="Shortest"
        inputMode="numeric"
        value={draft.min_len}
        help="Characters. Empty means 3."
        onChange={(e) => edit({ min_len: e.target.value })}
        error={failed('min_len')}
      />
      <TextField
        label="Longest"
        inputMode="numeric"
        value={draft.max_len}
        help="Characters. Empty means 64."
        onChange={(e) => edit({ max_len: e.target.value })}
        error={failed('max_len')}
      />
      <Select label="Letter case" value={draft.case} onChange={(e) => edit({ case: e.target.value as RuleDraft['case'] })}>
        <option value="lower">Lower case only</option>
        <option value="any">Any</option>
      </Select>
      <Select
        label="Before a number added to a taken name"
        value={draft.separator}
        help="Used when the template has no {seq}."
        onChange={(e) => edit({ separator: e.target.value as RuleDraft['separator'] })}
      >
        <option value="-">Hyphen (name-2)</option>
        <option value="_">Underscore (name_2)</option>
        <option value=".">Dot (name.2)</option>
        <option value="">Nothing (name2)</option>
      </Select>
      <TextField
        label="Reserved words"
        value={draft.reserved}
        help="Separated by commas. A name equal to one is refused."
        onChange={(e) => edit({ reserved: e.target.value })}
        error={failed('reserved_words')}
      />
      <Select label="Must be unique" value={draft.uniqueness} onChange={(e) => edit({ uniqueness: e.target.value as RuleDraft['uniqueness'] })}>
        <option value="provider_org">Within the provider organisation</option>
        <option value="global">Across all of Iglu</option>
      </Select>
      <Select label="People may change the name" value={draft.user_editable} onChange={(e) => edit({ user_editable: e.target.value as RuleDraft['user_editable'] })}>
        <option value="locked">No, the rule decides</option>
        <option value="editable_within_rules">Yes, keeping the template’s fixed start and the rule</option>
      </Select>
      <RulePreview draft={draft} />
    </>
  ),
  View: ({ item: r }) => (
    <Facts
      rows={[
        ['Names', appliesText[r.applies_to]],
        ['Template', <code key="t">{r.template}</code>],
        ['Allowed pattern', r.allowed_pattern ? <code key="p">{r.allowed_pattern}</code> : 'The default'],
        ['Length', `${r.min_len ?? 3} to ${r.max_len ?? 64} characters`],
        ['Letter case', r.case === 'any' ? 'Any' : 'Lower case only'],
        ['Reserved words', r.reserved_words?.length ? r.reserved_words.join(', ') : 'None'],
        ['Unique', r.uniqueness === 'global' ? 'Across all of Iglu' : 'Within the provider organisation'],
        ['People may change it', r.user_editable === 'locked' ? 'No' : `Yes, keeping “${r.prefix}” at the start`],
        ['Version', r.version],
      ]}
    />
  ),
}

const visibilities: LocationDraft['default_visibility'][] = ['private', 'internal']
const visibilityText = { private: 'Private', internal: 'Internal' }

type Protections = { profiles: BranchProtection[]; identities: Identities }
const loadProtections = () => getJSON<Protections>('/api/admin/branch-protection-profiles')

function IdentityNotice({ has }: { has: Identities }) {
  const text = identityWarning(has, useMicrosoft())
  return text ? (
    <p className="notice" role="status" data-tour="branch-protection-identity">
      {text} <Link to="/admin/settings/source_control">Open the source control settings</Link>
    </p>
  ) : null
}

/** The branch protection a location's new repositories get, with a warning where Iglu cannot apply it. */
function ProtectionSelect({ draft, edit, error }: { draft: LocationDraft; edit: (patch: Partial<LocationDraft>) => void; error?: string }) {
  const loaded = useLoad(loadProtections)
  const chosen = draft.branch_protection_profile_id
  const profiles = loaded.status === 'ready' ? loaded.data.profiles : []
  const has = loaded.status === 'ready' ? { github: true, azure_devops: true, [draft.provider]: loaded.data.identities[draft.provider] } : undefined
  return (
    <>
      <Select
        label="Branch protection"
        value={chosen}
        disabled={loaded.status === 'loading'}
        help="Put on each new repository’s default branch once its first commit is in. Repositories already made keep what they have."
        onChange={(e) => edit({ branch_protection_profile_id: e.target.value })}
        error={error ?? (loaded.status === 'error' ? 'Unable to load the branch protection profiles. Reload the page to choose one.' : undefined)}
      >
        <option value="">None</option>
        {/* A profile that did not load, or is gone, stays chosen rather than turning into None. */}
        {chosen && !profiles.some((p) => p.id === chosen) && <option value={chosen}>{chosen}</option>}
        {profiles.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </Select>
      {chosen && has && <IdentityNotice has={has} />}
    </>
  )
}

/** Where a location is. Azure DevOps is offered only with Microsoft sign-in, or where it is chosen already. */
function LocationProvider({ value, onChange }: { value: LocationDraft['provider']; onChange: (provider: LocationDraft['provider']) => void }) {
  const microsoft = useMicrosoft()
  return (
    <Select label="Provider" value={value} onChange={(e) => onChange(e.target.value as LocationDraft['provider'])}>
      <option value="github">GitHub</option>
      {(microsoft || value === 'azure_devops') && <option value="azure_devops">Azure DevOps</option>}
    </Select>
  )
}

const locations: Catalogue<RepoLocation, LocationDraft> = {
  kind: 'repo_location',
  route: '/admin/repo-locations',
  api: '/api/admin/repo-locations',
  listKey: 'locations',
  plural: 'repository locations',
  noun: 'repository location',
  tour: 'repo-location',
  hint: 'Where new repositories are made: a GitHub organisation, or an Azure DevOps organisation and project. Policies choose which locations a group may use.',
  notice: () => <NoAzureDevOps />,
  empty: 'Add the organisation where project repositories should live.',
  draft: locationDraft,
  body: locationBody,
  meta: (l) => [providerText[l.provider], l.provider === 'azure_devops' ? `${l.org}/${l.ado_project}` : l.org, l.enabled === false ? 'Turned off' : 'In use'],
  Fields: ({ draft, edit, failed }) => (
    <>
      <TextField
        label="Description"
        value={draft.description}
        maxLength={500}
        help="Optional."
        onChange={(e) => edit({ description: e.target.value })}
        error={failed('description')}
      />
      <LocationProvider value={draft.provider} onChange={(provider) => edit({ provider })} />
      <TextField label="Organisation" value={draft.org} spellCheck={false} onChange={(e) => edit({ org: e.target.value })} error={failed('org')} required />
      {draft.provider === 'azure_devops' ? (
        <TextField label="Azure DevOps project" value={draft.ado_project} onChange={(e) => edit({ ado_project: e.target.value })} error={failed('ado_project')} required />
      ) : (
        <TextField
          label="Team added to each repository"
          value={draft.github_team_slug}
          spellCheck={false}
          help="Optional. The team’s slug, as in its address."
          onChange={(e) => edit({ github_team_slug: e.target.value })}
          error={failed('github_team_slug')}
        />
      )}
      <fieldset className="checks">
        <legend>Visibility people may choose</legend>
        {visibilities.map((v) => (
          <Checkbox
            key={v}
            label={visibilityText[v]}
            checked={draft.allowed_visibilities.includes(v)}
            onChange={(e) =>
              edit({
                allowed_visibilities: visibilities.filter((x) => (x === v ? e.target.checked : draft.allowed_visibilities.includes(x))),
              })
            }
          />
        ))}
      </fieldset>
      {failed('allowed_visibilities') && (
        <p className="notice notice--error" role="alert">
          {failed('allowed_visibilities')}
        </p>
      )}
      <Select
        label="Visibility chosen first"
        value={draft.default_visibility}
        onChange={(e) =>
          edit({
            default_visibility: e.target.value as LocationDraft['default_visibility'],
          })
        }
        error={failed('default_visibility')}
      >
        {visibilities.map((v) => (
          <option key={v} value={v}>
            {visibilityText[v]}
          </option>
        ))}
      </Select>
      <TextField
        label="Default branch"
        value={draft.default_branch}
        spellCheck={false}
        onChange={(e) => edit({ default_branch: e.target.value })}
        error={failed('default_branch')}
      />
      <ProtectionSelect draft={draft} edit={edit} error={failed('branch_protection_profile_id')} />
      <Checkbox
        label="In use"
        note="Turned off, policies still name it but no new repositories are made there."
        checked={draft.enabled}
        onChange={(e) => edit({ enabled: e.target.checked })}
      />
    </>
  ),
  View: ({ item: l }) => (
    <Facts
      rows={[
        ['Provider', providerText[l.provider]],
        ['Organisation', l.org],
        ...(l.provider === 'azure_devops'
          ? [['Azure DevOps project', l.ado_project || '—'] as [string, ReactNode]]
          : [['Team added', l.github_team_slug || 'None'] as [string, ReactNode]]),
        ['Visibility', (l.allowed_visibilities ?? []).map((v) => visibilityText[v]).join(', ') + `; ${visibilityText[l.default_visibility ?? 'private']} first`],
        ['Default branch', l.default_branch || 'main'],
        [
          'Branch protection',
          l.branch_protection_profile_id ? (
            <Link key="b" to={`/admin/branch-protection/${encodeURIComponent(l.branch_protection_profile_id)}`}>
              {l.branch_protection_profile_id}
            </Link>
          ) : (
            'None'
          ),
        ],
        ['In use', l.enabled === false ? 'No' : 'Yes'],
        ['Version', l.version],
      ]}
    />
  ),
}

/** The starter's files, sent before the template is saved: the answer's SHA-256 becomes the template's ref. */
function Upload({ onRef }: { onRef: (ref: string) => void }) {
  const [state, setState] = useState<{
    busy?: boolean
    done?: string
    problem?: string
  }>({})
  return (
    <div className="field" data-tour="repo-template-upload">
      <label className="field__label" htmlFor="starter-file">
        Starter files
      </label>
      <input
        id="starter-file"
        type="file"
        accept=".tar.gz,.tgz,application/gzip"
        aria-describedby="starter-file-help"
        disabled={state.busy}
        onChange={(e) => {
          const file = e.target.files?.[0]
          if (!file) return
          setState({ busy: true })
          sendFile<{ ref: string; bytes: number; files: number }>('/api/admin/repo-templates/archives', file, 'application/gzip').then(
            (a) => {
              onRef(a.ref)
              setState({
                done: `${a.files === 1 ? '1 file' : `${a.files} files`} uploaded and stored encrypted.`,
              })
            },
            (err: unknown) =>
              setState({
                problem:
                  err instanceof ApiError && err.status === 413
                    ? 'The file is over 20 MB. Make it smaller and try again.'
                    : (err instanceof ApiError && err.detail) || 'Unable to upload. Check your connection and try again.',
              }),
          )
        }}
      />
      <p id="starter-file-help" className="field__help">
        A .tar.gz of at most 20 MB. Write {'{{project}}'}, {'{{repo}}'}, {'{{package}}'}, {'{{owner_name}}'}, {'{{owner_email}}'} or {'{{year}}'} in files or file names to fill
        them in.
      </p>
      {state.done && <p role="status">{state.done}</p>}
      {state.problem && (
        <p className="field__error" role="alert">
          {state.problem}
        </p>
      )}
    </div>
  )
}

const templates: Catalogue<RepoTemplate, TemplateDraft> = {
  kind: 'repo_template',
  route: '/admin/repo-templates',
  api: '/api/admin/repo-templates',
  listKey: 'templates',
  plural: 'repository templates',
  noun: 'repository template',
  tour: 'repo-template',
  hint: 'Starters a new repository can begin from. The first igloo commits the files as its owner and pushes them. Policies choose which templates a group may use.',
  empty: 'The built-in starters come with Iglu. If they are missing, ask whoever runs Iglu to check the database migrations.',
  draft: templateDraft,
  body: templateBody,
  meta: (t) => [sourceText[t.source ?? 'builtin'], t.enabled === false ? 'Turned off' : 'In use'],
  Fields: ({ draft, edit, failed, existing }) => (
    <>
      <TextField
        label="Description"
        value={draft.description}
        maxLength={500}
        help="Optional. Shown when people choose a starter."
        onChange={(e) => edit({ description: e.target.value })}
        error={failed('description')}
      />
      {existing ? (
        <p className="settings__help">Source: {sourceText[draft.source]}. It can’t be changed.</p>
      ) : (
        <Select label="Source" value={draft.source} onChange={(e) => edit({ source: e.target.value as TemplateDraft['source'], ref: '' })}>
          <option value="upload">Uploaded files</option>
          <option value="template_repo">Template repository</option>
        </Select>
      )}
      {draft.source === 'upload' && <Upload onRef={(ref) => edit({ ref })} />}
      {draft.source === 'template_repo' && (
        <TextField
          label="Template repository"
          value={draft.ref}
          spellCheck={false}
          help="owner/repo on GitHub, or org/project/repo on Azure DevOps."
          onChange={(e) => edit({ ref: e.target.value })}
          error={failed('ref')}
          required
        />
      )}
      {draft.source === 'upload' && failed('ref') && (
        <p className="notice notice--error" role="alert">
          {failed('ref')}
        </p>
      )}
      {draft.source !== 'builtin' && (
        <TextField
          label="Placeholders"
          value={draft.placeholders}
          help="Optional, separated by commas: the {{names}} the files use beyond the standard ones."
          onChange={(e) => edit({ placeholders: e.target.value })}
          error={failed('placeholders')}
        />
      )}
      <TextField
        label="Igloo template to suggest"
        value={draft.suggested_igloo_template}
        spellCheck={false}
        help="Optional. The igloo template's ID, chosen first for a project from this starter."
        onChange={(e) => edit({ suggested_igloo_template: e.target.value })}
        error={failed('suggested_igloo_template')}
      />
      <Checkbox label="In use" note="Turned off, people can’t start new repositories from it." checked={draft.enabled} onChange={(e) => edit({ enabled: e.target.checked })} />
    </>
  ),
  View: ({ item: t }) => (
    <Facts
      rows={[
        ['Source', sourceText[t.source ?? 'builtin']],
        ...(t.source === 'builtin' ? [] : [[t.source === 'upload' ? 'Archive (SHA-256)' : 'Template repository', <code key="r">{t.ref || '—'}</code>] as [string, ReactNode]]),
        ['Placeholders', t.placeholders?.length ? t.placeholders.map((p) => `{{${p}}}`).join(', ') : 'The standard ones'],
        ['Igloo template suggested', t.suggested_igloo_template || 'None'],
        ['In use', t.enabled === false ? 'No' : 'Yes'],
        ['Version', t.version],
      ]}
    />
  ),
}

const protections: Catalogue<BranchProtection, ProtectionDraft> = {
  kind: 'branch_protection_profile',
  route: '/admin/branch-protection',
  api: '/api/admin/branch-protection-profiles',
  listKey: 'profiles',
  plural: 'branch protection profiles',
  noun: 'branch protection profile',
  tour: 'branch-protection',
  hint: 'What a new repository’s default branch asks for. A repository location names the profile its new repositories get, and Iglu puts it on once the first commit is in.',
  empty: 'Create a profile, then choose it on a repository location.',
  namedBy: 'Repository locations',
  deleting: 'Repository locations that name it must choose another first. Branches already protected keep their rules.',
  notice: (answer) => <IdentityNotice has={answer.identities as Identities} />,
  draft: protectionDraft,
  body: protectionBody,
  meta: protectionRules,
  Fields: ({ draft, edit, failed, existing }) => (
    <>
      {existing && <p className="settings__help">A change reaches repositories made from now on. Those already protected keep the rules they got.</p>}
      <TextField
        label="Description"
        value={draft.description}
        maxLength={500}
        help="Optional."
        onChange={(e) => edit({ description: e.target.value })}
        error={failed('description')}
      />
      <Checkbox
        label="Require pull requests"
        note="Changes reach the branch only through a pull request."
        checked={draft.require_pull_requests}
        onChange={(e) => edit({ require_pull_requests: e.target.checked })}
      />
      {draft.require_pull_requests && (
        <Select
          label="Approvals needed"
          value={draft.min_reviewers}
          help="A push to the pull request takes earlier approvals away. Azure DevOps counts to one at least: with 0, the author’s own approval is enough there."
          onChange={(e) => edit({ min_reviewers: e.target.value })}
          error={failed('min_reviewers')}
        >
          {[0, 1, 2, 3, 4, 5, 6].map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </Select>
      )}
      <Checkbox
        label="Block force pushes"
        note="Nobody rewrites the branch’s history. Azure DevOps does this only for a branch that takes pull requests."
        checked={draft.block_force_push}
        onChange={(e) => edit({ block_force_push: e.target.checked })}
      />
      <TextArea
        label="Checks that must pass"
        value={draft.checks}
        rows={3}
        spellCheck={false}
        help="Optional, one per line: the name of a GitHub job, or genre/name of an Azure DevOps pull request status. On GitHub, the firm’s code-quality workflow is the job checks."
        onChange={(e) => edit({ checks: e.target.value })}
        error={failed('required_checks')}
      />
      {failed('require_pull_requests') && (
        <p className="notice notice--error" role="alert">
          {failed('require_pull_requests')}
        </p>
      )}
    </>
  ),
  View: ({ item: p }) => (
    <Facts
      rows={[
        ['Pull requests', p.require_pull_requests ? 'Required' : 'Not required'],
        ...(p.require_pull_requests ? [['Approvals needed', p.min_reviewers] as [string, ReactNode]] : []),
        ['Force pushes', p.block_force_push ? 'Blocked' : 'Allowed'],
        ['Checks that must pass', p.required_checks?.length ? p.required_checks.join(', ') : 'None'],
        ['Version', p.version],
      ]}
    />
  ),
}

/** Admin → Branch protection (spec §10.1). */
export const BranchProtections = () => <CatalogueList c={protections} />
export const BranchProtectionPage = () => <CataloguePage c={protections} />
/** Admin → Naming rules (spec §10.1). */
export const NamingRules = () => <CatalogueList c={rules} />
export const NamingRulePage = () => <CataloguePage c={rules} />
/** Admin → Repository locations (spec §10.1). */
export const RepoLocations = () => <CatalogueList c={locations} />
export const RepoLocationPage = () => <CataloguePage c={locations} />
/** Admin → Repository templates (spec §10.1). */
export const RepoTemplates = () => <CatalogueList c={templates} />
export const RepoTemplatePage = () => <CataloguePage c={templates} />
