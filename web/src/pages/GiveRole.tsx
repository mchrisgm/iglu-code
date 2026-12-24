import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link, useLocation, useNavigate, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type Group, type Me, type NamedRef, type PermissionCategory, type Person, type Role, type RoleAssignment } from '../api/client'
import { Button, Checkbox, ErrorState, Icon, Select, Skeleton, TextField } from '../components'
import { costCentres, ignoredWhenScoped, missingToGive, who } from './assignmentView'
import { OidcGroupField } from './OidcGroup'
import { providerName } from './profileCopy'
import { stepUp } from './roleDraft'
import './shell.css'
import { StepUp } from './StepUp'
import { useGroups } from './useGroups'
import { useLoad } from './useLoad'
import { endOfDay } from '../time'

type Draft = {
  roleId: string
  kind: 'user' | 'iglu_group' | 'entra_group' | 'oidc_group'
  person?: Person
  /** The Entra group's object ID, or the OpenID Connect group's name in tokens, as typed or chosen. */
  groupId: string
  /** The name of an OpenID Connect group chosen from the SCIM directory. */
  groupName?: string
  /** The Iglu group's id, as chosen. */
  igluGroup: string
  scope: 'global' | 'groups' | 'cost_centres'
  scopeGroups: string[]
  /** The groups below the scope's groups count too. */
  below: boolean
  centres: string
  ends: string
  reason: string
  /** Just-in-time: off until its holder activates it, for at most `hours` (empty: the limit set by the admins). */
  eligible: boolean
  hours: string
}

const empty: Draft = {
  roleId: '',
  kind: 'user',
  groupId: '',
  igluGroup: '',
  scope: 'global',
  scopeGroups: [],
  below: false,
  centres: '',
  ends: '',
  reason: '',
  eligible: false,
  hours: '',
}

const toggled = (list: string[], item: string, on: boolean) => (on ? [...list, item] : list.filter((other) => other !== item))

const isDraft = (value: unknown): value is Draft => {
  const d = value as Partial<Draft> | null
  const person = d?.person as Partial<Person> | undefined
  return (
    [d?.roleId, d?.groupId, d?.igluGroup, d?.centres, d?.ends, d?.reason, d?.hours].every((v) => typeof v === 'string') &&
    (d?.kind === 'user' || d?.kind === 'iglu_group' || d?.kind === 'entra_group' || d?.kind === 'oidc_group') &&
    (d.scope === 'global' || d.scope === 'groups' || d.scope === 'cost_centres') &&
    Array.isArray(d.scopeGroups) &&
    d.scopeGroups.every((v) => typeof v === 'string') &&
    typeof d.below === 'boolean' &&
    typeof d.eligible === 'boolean' &&
    (d.groupName === undefined || typeof d.groupName === 'string') &&
    (person === undefined || [person.id, person.name, person.login].every((v) => typeof v === 'string'))
  )
}

const back = (
  <Link to="/admin/assignments" className="page__back">
    All assignments
  </Link>
)

/** Admin → Roles & admins → Assignments → Give a role (spec §4.1). */
export function GiveRolePage() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() =>
    Promise.all([getJSON<{ roles: Role[] }>('/api/admin/roles'), getJSON<{ categories: PermissionCategory[] }>('/api/admin/permissions')]),
  )
  if (!me.permissions.includes('roles.assign')) {
    return (
      <main className="page">
        {back}
        <ErrorState title="You can’t give roles">Giving and removing roles needs the roles.assign permission.</ErrorState>
      </main>
    )
  }
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading roles" lines={8} />
        ) : (
          <ErrorState title="Unable to load roles" onRetry={loaded.retry}>
            {loaded.error.status === 403 ? loaded.error.detail : 'Check your connection and try again.'}
          </ErrorState>
        )}
      </main>
    )
  }
  return <Form roles={loaded.data[0].roles} categories={loaded.data[1].categories} />
}

function Form({ roles, categories }: { roles: Role[]; categories: PermissionCategory[] }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  // Work kept across a sign-in for step-up comes back once.
  const [restored] = useState(() => {
    const kept = stepUp.take(sessionStorage, pathname)
    return isDraft(kept) ? kept : undefined
  })
  const [draft, setDraft] = useState<Draft>(restored ?? empty)
  const [asked, setAsked] = useState(false) // Give role was pressed: say what is missing
  const [saving, setSaving] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const set = (change: Partial<Draft>) => setDraft((d) => ({ ...d, ...change }))

  // Everyone holds every person, so it is neither a holder nor a scope.
  const groups = useGroups(me).groups?.filter((g) => !g.builtin)
  const role = roles.find((r) => r.id === draft.roleId)
  const centres = costCentres(draft.centres)
  const scoped = draft.scope !== 'global'
  const ignored = scoped ? ignoredWhenScoped(role, categories) : []
  // A hint only: the server decides, for the scope asked for.
  const unheld = missingToGive(role, me.permissions, scoped, categories)
  const principal = { user: draft.person?.id, iglu_group: draft.igluGroup, entra_group: draft.groupId.trim(), oidc_group: draft.groupId.trim() }[draft.kind]
  const scopeOK = draft.scope === 'global' || (draft.scope === 'groups' ? draft.scopeGroups.length > 0 : centres.length > 0)
  const typedHours = draft.eligible ? draft.hours.trim() : ''
  const hoursOK = typedHours === '' || (/^\d{1,2}$/.test(typedHours) && Number(typedHours) >= 1 && Number(typedHours) <= 24)
  const complete = role && principal && scopeOK && hoursOK
  const idle = (draft.kind === 'entra_group' && me.company_provider !== 'microsoft') || (draft.kind === 'oidc_group' && me.company_provider !== 'oidc')

  const give = (event: FormEvent) => {
    event.preventDefault()
    setAsked(true)
    setFailed(undefined)
    if (!complete) return
    setSaving(true)
    sendJSON<RoleAssignment>('POST', '/api/admin/role-assignments', {
      role_id: role.id,
      principal_type: draft.kind,
      principal_id: principal,
      scope:
        draft.scope === 'groups'
          ? { type: 'groups', group_ids: draft.scopeGroups, include_descendants: draft.below }
          : draft.scope === 'cost_centres'
            ? { type: 'cost_centres', values: centres }
            : { type: 'global' },
      expires_at: endOfDay(draft.ends),
      reason: draft.reason.trim() || undefined,
      eligible: draft.eligible || undefined,
      max_activation_hours: typedHours ? Number(typedHours) : undefined,
    }).then(
      (made) => navigate('/admin/assignments', { state: { notice: `${made.role.name} given to ${who(made)}.` } }),
      (error: unknown) => {
        setSaving(false)
        const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
        if (code === 'step_up_required') setAskSignIn(true)
        else setFailed(detail || 'Unable to give the role. Check your connection and try again.')
      },
    )
  }

  return (
    <main className="page">
      {back}
      <h1>Give a role</h1>
      {restored && (
        <p className="notice" role="status">
          You’re signed in again. Your changes are still here: give the role to finish.
        </p>
      )}
      <form className="page__form" onSubmit={give} noValidate>
        <section aria-labelledby="what-heading">
          <h2 id="what-heading">Role</h2>
          <Select
            label="Role"
            help={role?.description || 'You can give a role only if you hold everything it gives.'}
            error={
              asked && !role
                ? 'Choose a role.'
                : unheld.length > 0
                  ? `You cannot give this role, because you do not hold ${unheld.slice(0, 3).join(', ')}${unheld.length > 3 ? ` and ${unheld.length - 3} more` : ''}.`
                  : undefined
            }
            value={draft.roleId}
            onChange={(e) => set({ roleId: e.target.value })}
            required
            data-tour="assignment-role"
          >
            <option value="">Choose a role</option>
            {roles.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </Select>
        </section>

        <section aria-labelledby="who-heading">
          <h2 id="who-heading">Who gets it</h2>
          <Select label="Give it to" value={draft.kind} onChange={(e) => set({ kind: e.target.value as Draft['kind'], groupId: '', groupName: undefined })} data-tour="assignment-kind">
            <option value="user">A person</option>
            <option value="iglu_group">An Iglu group</option>
            {(me.microsoft || draft.kind === 'entra_group') && <option value="entra_group">An Entra group</option>}
            <option value="oidc_group">An OpenID Connect group</option>
          </Select>
          {idle && (
            <p className="notice" data-tour="assignment-not-in-use">
              You can give this now, but it does nothing yet. Roles come only from the groups of the company sign-in, which is {providerName[me.company_provider]}.
            </p>
          )}
          {draft.kind === 'iglu_group' ? (
            <GroupChoice groups={groups} error={asked && !principal ? 'Choose a group.' : undefined} value={draft.igluGroup} onChange={(igluGroup) => set({ igluGroup })} />
          ) : draft.kind === 'entra_group' ? (
            <TextField
              label="Group object ID"
              help="The Object ID of the group in Microsoft Entra. Its members get the role when they next sign in."
              error={asked && !principal ? 'Enter the group’s object ID.' : undefined}
              value={draft.groupId}
              onChange={(e) => set({ groupId: e.target.value })}
              autoComplete="off"
              spellCheck={false}
              maxLength={100}
            />
          ) : draft.kind === 'oidc_group' ? (
            <OidcGroupField
              help="Exactly as the provider sends it in tokens; capital letters count. Use the group’s ID if the provider can send it: someone could make a new group with the name of one that was deleted, and its members would get this role."
              missing={asked && !principal ? 'Enter the group’s ID or name, or choose it from the list.' : undefined}
              value={{ ref: draft.groupId, name: draft.groupName }}
              onChange={({ ref, name }) => set({ groupId: ref, groupName: name })}
            />
          ) : draft.person ? (
            <ul className="rows" aria-label="Person chosen">
              <li className="rows__split" data-tour="assignment-person">
                <div>
                  <span>{draft.person.name}</span>
                  <span className="rows__source">{draft.person.login}</span>
                </div>
                <Button onClick={() => set({ person: undefined })}>Change person</Button>
              </li>
            </ul>
          ) : (
            <FindPerson error={asked ? 'Search for a person and choose them.' : undefined} onChoose={(person) => set({ person })} />
          )}
        </section>

        <section aria-labelledby="scope-heading">
          <h2 id="scope-heading">Where and how long</h2>
          <Select
            label="Where it counts"
            help="For part of the organisation, the role counts only for those people, their igloos and, for groups, the groups themselves."
            value={draft.scope}
            onChange={(e) => set({ scope: e.target.value as Draft['scope'] })}
            data-tour="assignment-scope"
          >
            <option value="global">The whole organisation</option>
            <option value="groups">Some groups</option>
            <option value="cost_centres">Some cost centres</option>
          </Select>
          {draft.scope === 'groups' && (
            <ScopeGroups
              groups={groups}
              chosen={draft.scopeGroups}
              error={asked && draft.scopeGroups.length === 0 ? 'Choose at least one group.' : undefined}
              onChange={(scopeGroups) => set({ scopeGroups })}
            />
          )}
          {draft.scope === 'groups' && (
            <Checkbox
              label="Include the groups below"
              note="The groups nested under those chosen, and their people, count too."
              checked={draft.below}
              onChange={(e) => set({ below: e.target.checked })}
            />
          )}
          {draft.scope === 'cost_centres' && (
            <TextField
              label="Cost centres"
              help="Separate them with commas. For example CC-100, CC-200."
              error={asked && centres.length === 0 ? 'Enter at least one cost centre.' : undefined}
              value={draft.centres}
              onChange={(e) => set({ centres: e.target.value })}
              autoComplete="off"
              spellCheck={false}
            />
          )}
          {ignored.length > 0 && (
            <p className="notice" data-tour="assignment-scope-warning">
              Limited to part of the organisation, {role?.name} does not give {ignored.join(', ')}. {ignored.length === 1 ? 'That permission counts' : 'Those permissions count'} only for the whole
              organisation.
            </p>
          )}
          <Checkbox
            label="Only when activated"
            note="Just-in-time: the role is off until they activate it from their Profile, with a reason, for a few hours at a time."
            checked={draft.eligible}
            onChange={(e) => set({ eligible: e.target.checked })}
            data-tour="assignment-eligible"
          />
          {draft.eligible && (
            <TextField
              label="Longest activation, in hours"
              help="Optional. Leave it empty for the longest time Admin Settings allow."
              error={asked && !hoursOK ? 'Enter a whole number of hours from 1 to 24, or leave it empty.' : undefined}
              value={draft.hours}
              onChange={(e) => set({ hours: e.target.value })}
              inputMode="numeric"
              autoComplete="off"
              maxLength={2}
            />
          )}
          <TextField
            label="End date"
            type="date"
            help="Optional. The role stops at the end of this day. Leave it empty for no end date."
            value={draft.ends}
            onChange={(e) => set({ ends: e.target.value })}
          />
          <TextField
            label="Reason"
            help="Optional. Shown with the assignment and in the audit log."
            value={draft.reason}
            onChange={(e) => set({ reason: e.target.value })}
            maxLength={500}
          />
        </section>

        <section aria-label="Finish">
          {failed && (
            <p className="notice notice--error" role="alert">
              {failed}
            </p>
          )}
          <div className="page__actions">
            <Button type="submit" variant="primary" loading={saving} data-tour="assignment-save">
              Give role
            </Button>
            <Link to="/admin/assignments" className="btn btn--secondary">
              Cancel
            </Link>
          </div>
        </section>
      </form>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}

/** The Iglu group a role is given to. */
function GroupChoice({ groups, value, error, onChange }: { groups?: Group[]; value: string; error?: string; onChange: (id: string) => void }) {
  if (!groups) return <Skeleton label="Loading groups" lines={1} />
  if (groups.length === 0) return <p className="notice">There are no groups you can see. Groups are made in Admin → Groups.</p>
  return (
    <Select
      label="Group"
      help="Its members get the role, and so do the members of the groups below it. Membership through a GitHub team does not count."
      error={error}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      data-tour="assignment-group"
    >
      <option value="">Choose a group</option>
      {groups.map((g) => (
        <option key={g.id} value={g.id}>
          {g.name}
        </option>
      ))}
    </Select>
  )
}

/** The groups a role counts for. */
export function ScopeGroups({ groups, chosen, error, onChange, legend = 'Groups it counts for' }: { groups?: NamedRef[]; chosen: string[]; error?: string; onChange: (ids: string[]) => void; legend?: string }) {
  const errorId = useId()
  if (!groups) return <Skeleton label="Loading groups" lines={2} />
  if (groups.length === 0) return <p className="notice">There are no groups you can see. Choose another scope.</p>
  return (
    <fieldset className="checks" aria-describedby={error ? errorId : undefined} data-tour="assignment-scope-groups">
      <legend>{legend}</legend>
      {error && (
        <p id={errorId} className="field__error">
          <Icon name="alert" />
          {error}
        </p>
      )}
      {groups.map((g) => (
        <Checkbox key={g.id} label={g.name} checked={chosen.includes(g.id)} onChange={(e) => onChange(toggled(chosen, g.id, e.target.checked))} />
      ))}
    </fieldset>
  )
}

const findHelp = 'Type at least 2 letters of their name or sign-in name. Only people who have signed in with a company account are found.'

/** Finds a person by name or sign-in name, a moment after typing stops. */
export function FindPerson({
  label = 'Person',
  help = findHelp,
  tour = 'assignment-person-search',
  error,
  onChoose,
}: {
  label?: string
  help?: string
  tour?: string
  error?: string
  onChoose: (person: Person) => void
}) {
  const [q, setQ] = useState('')
  const [found, setFound] = useState<{ q: string; people?: Person[] }>()
  const typed = q.trim()
  useEffect(() => {
    if (typed.length < 2) return
    let current = true
    const timer = setTimeout(() => {
      getJSON<{ people: Person[] }>(`/api/admin/role-assignments/people?q=${encodeURIComponent(typed)}`).then(
        ({ people }) => current && setFound({ q: typed, people }),
        () => current && setFound({ q: typed }),
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [typed])
  const result = typed.length >= 2 && found?.q === typed ? found : undefined
  return (
    <>
      <TextField
        label={label}
        type="search"
        help={help}
        error={error}
        value={q}
        onChange={(e) => setQ(e.target.value)}
        autoComplete="off"
        spellCheck={false}
        maxLength={100}
        data-tour={tour}
      />
      <div aria-live="polite">
        {result && !result.people && <p className="notice notice--error">Unable to search right now. Check your connection and try again.</p>}
        {result?.people?.length === 0 && <p className="notice">Nobody found for “{typed}”. They may not have signed in yet.</p>}
        {result?.people && result.people.length > 0 && (
          <ul className="rows" aria-label="People found">
            {result.people.map((person) => (
              <li key={person.id} className="rows__split">
                <div>
                  <span>{person.name}</span>
                  <span className="rows__source">{person.login}</span>
                </div>
                <Button aria-label={`Choose ${person.name}`} onClick={() => onChoose(person)}>
                  Choose
                </Button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </>
  )
}
