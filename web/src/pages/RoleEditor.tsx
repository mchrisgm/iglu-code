import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me, type PermissionCategory, type Role, type RoleImpact } from '../api/client'
import { Button, Checkbox, ErrorState, Skeleton, TextField } from '../components'
import { cannotInherit, changedDraft, graph, impactSentence, inherited, stepUp, type Graph } from './roleDraft'
import { useLeaveGuard } from './useLeaveGuard'
import { summary } from './roleView'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'

type Draft = { name: string; description: string; parents: string[]; permissions: string[] }

const isDraft = (value: unknown): value is Draft => {
  const d = value as Partial<Draft> | null
  const strings = (list: unknown) => Array.isArray(list) && list.every((item) => typeof item === 'string')
  return typeof d?.name === 'string' && typeof d.description === 'string' && strings(d.parents) && strings(d.permissions)
}

const toggled = (list: string[], item: string, on: boolean) => (on ? [...list, item] : list.filter((other) => other !== item))

/** Admin → Roles & admins → New role, or Edit: one page for both (spec §4.1). */
export function RoleEditorPage() {
  const { id } = useParams()
  const me = useOutletContext<Me>()
  if (!me.permissions.includes('roles.manage')) {
    return (
      <main className="page">
        <Link to="/admin/roles" className="page__back">
          All roles
        </Link>
        <ErrorState title="You can’t change roles">Creating and changing roles needs the roles.manage permission.</ErrorState>
      </main>
    )
  }
  return <Loader key={id ?? 'new'} id={id} />
}

function Loader({ id }: { id?: string }) {
  const loaded = useLoad(() =>
    Promise.all([getJSON<{ roles: Role[] }>('/api/admin/roles'), getJSON<{ categories: PermissionCategory[] }>('/api/admin/permissions')]),
  )
  const back = (
    <Link to={id ? `/admin/roles/${id}` : '/admin/roles'} className="page__back">
      {id ? 'Back to the role' : 'All roles'}
    </Link>
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the role editor" lines={8} />
        ) : (
          <ErrorState title="Unable to load the role editor" onRetry={loaded.retry}>
            {loaded.error.status === 403 ? loaded.error.detail : 'Check your connection and try again.'}
          </ErrorState>
        )}
      </main>
    )
  }
  const [{ roles }, { categories }] = loaded.data
  const role = roles.find((r) => r.id === id)
  if (id && (!role || role.builtin)) {
    return (
      <main className="page">
        {back}
        <ErrorState title={role ? 'Built-in roles cannot be changed' : 'No such role'}>
          {role ? 'Make a custom role that inherits from it instead.' : 'It may have been deleted, or the link may be wrong.'}
        </ErrorState>
      </main>
    )
  }
  return <Editor roles={roles} categories={categories} role={role} back={back} />
}

function Editor({ roles, categories, role, back }: { roles: Role[]; categories: PermissionCategory[]; role?: Role; back: React.ReactNode }) {
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const held = new Set(useOutletContext<Me>().permissions)
  // Work kept across a sign-in for step-up comes back once.
  const [restored] = useState(() => {
    const kept = stepUp.take(sessionStorage, pathname)
    return isDraft(kept) ? kept : undefined
  })
  const saved = { name: role?.name ?? '', description: role?.description ?? '', parents: role?.parents.map((p) => p.id) ?? [], permissions: role?.permissions ?? [] }
  const [draft, setDraft] = useState<Draft>(() => restored ?? saved)
  const guard = useLeaveGuard(changedDraft(saved, draft))
  const [saving, setSaving] = useState(false)
  const [nameError, setNameError] = useState<string>()
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)

  const fromParents = inherited(roles, draft.parents)
  const blocked = cannotInherit(roles, role?.id)
  const gives = new Set([...draft.permissions, ...fromParents.keys()])
  const inheritedOnly = [...fromParents.keys()].filter((p) => !draft.permissions.includes(p)).length
  const impact = useImpact(role, draft)

  const save = (event: FormEvent) => {
    event.preventDefault()
    setSaving(true)
    setNameError(undefined)
    setFailed(undefined)
    const sent = role ? sendJSON<Role>('PATCH', `/api/admin/roles/${role.id}`, { version: role.version, ...draft }) : sendJSON<Role>('POST', '/api/admin/roles', draft)
    sent.then(
      (made) => {
        guard.release()
        navigate(`/admin/roles/${made.id}`)
      },
      (error: unknown) => {
        setSaving(false)
        const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
        if (code === 'step_up_required') setAskSignIn(true)
        else if (code === 'conflict') setNameError(detail)
        else setFailed(detail || 'Unable to save the role. Check your connection and try again.')
      },
    )
  }

  return (
    <main className="page">
      {back}
      <h1>{role ? <>Edit <code>{role.name}</code></> : 'New role'}</h1>
      {restored && (
        <p className="notice" role="status">
          You’re signed in again. Your changes are still here: save to finish.
        </p>
      )}
      <form className="page__form" onSubmit={save} noValidate>
        <section aria-labelledby="about-heading">
          <h2 id="about-heading">About</h2>
          <TextField
            label="Name"
            help="2 to 63 lower-case letters, digits and underscores, starting with a letter. For example team_lead."
            error={nameError}
            value={draft.name}
            onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
            maxLength={63}
            required
            data-tour="role-name"
          />
          <TextField
            label="Description"
            help="What the role is for, in a sentence."
            value={draft.description}
            onChange={(e) => setDraft({ ...draft, description: e.target.value })}
            maxLength={500}
          />
        </section>

        <section aria-labelledby="parents-heading" data-tour="role-parents">
          <h2 id="parents-heading">Inherits from</h2>
          <p className="page__hint">The role gives everything these roles give, and everything they inherit.</p>
          <div className="checks" role="group" aria-labelledby="parents-heading">
            {roles
              .filter((r) => r.id !== role?.id)
              .map((r) => (
                <Checkbox
                  key={r.id}
                  label={<code>{r.name}</code>}
                  note={blocked.has(r.id) ? 'Inherits from this role, so it cannot be a parent.' : summary(r)}
                  disabled={blocked.has(r.id)}
                  checked={draft.parents.includes(r.id)}
                  onChange={(e) => setDraft({ ...draft, parents: toggled(draft.parents, r.id, e.target.checked) })}
                />
              ))}
          </div>
          <GraphView graph={graph(roles, draft.name, draft.parents)} />
        </section>

        <section aria-labelledby="own-heading" data-tour="role-checklist">
          <h2 id="own-heading">Permissions</h2>
          <p className="page__hint">Tick what the role gives itself. What it already inherits is marked.</p>
          {categories.map((category) => (
            <fieldset key={category.name} className="checks">
              <legend>{category.name}</legend>
              {category.permissions.map((p) => {
                const from = fromParents.get(p.name)
                const says = p.description.charAt(0).toUpperCase() + p.description.slice(1)
                return (
                  <Checkbox
                    key={p.name}
                    label={<code>{p.name}</code>}
                    // A hint only: the server decides, and names what is missing on save.
                    note={`${says}.${from ? ` Inherited from ${from.join(', ')}.` : ''}${held.has(p.name) ? '' : ' You do not hold it, so you cannot save a role that gives it.'}`}
                    checked={draft.permissions.includes(p.name)}
                    onChange={(e) => setDraft({ ...draft, permissions: toggled(draft.permissions, p.name, e.target.checked) })}
                  />
                )
              })}
            </fieldset>
          ))}
        </section>

        <section aria-labelledby="save-heading">
          <h2 id="save-heading">Before you save</h2>
          <dl className="facts">
            <dt>Gives</dt>
            <dd data-tour="role-gives">
              {gives.size === 0 ? 'No permissions' : `${gives.size} ${gives.size === 1 ? 'permission' : 'permissions'}${inheritedOnly ? `, ${inheritedOnly} inherited` : ''}`}
            </dd>
            {role && (
              <>
                <dt>Impact</dt>
                <dd data-tour="role-impact" aria-live="polite">
                  {impact}
                </dd>
              </>
            )}
          </dl>
          {failed && (
            <p className="notice notice--error" role="alert">
              {failed}
            </p>
          )}
          <div className="page__actions">
            <Button type="submit" variant="primary" loading={saving} data-tour="role-save">
              {role ? 'Save changes' : 'Create role'}
            </Button>
            <Link to={role ? `/admin/roles/${role.id}` : '/admin/roles'} className="btn btn--secondary">
              Cancel
            </Link>
          </div>
        </section>
      </form>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
      {guard.dialog}
    </main>
  )
}

/** Asks the server what saving the draft would do, a moment after the last change. */
function useImpact(role: Role | undefined, draft: Draft): string {
  const [text, setText] = useState('Working out who this reaches…')
  const query = new URLSearchParams([...draft.permissions.map((p) => ['permissions', p]), ...draft.parents.map((p) => ['parents', p])]).toString()
  useEffect(() => {
    if (!role) return
    let current = true
    const timer = setTimeout(() => {
      getJSON<RoleImpact>(`/api/admin/roles/${role.id}/impact?${query}`).then(
        (impact) => current && setText(impactSentence(impact)),
        (error: unknown) => current && setText((error instanceof ApiError && error.status === 422 && error.detail) || 'Unable to work out the impact right now. You can still save.'),
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [role, query])
  return text
}

const box = { width: 136, height: 32, gapX: 16, gapY: 36 }
const short = (name: string) => (name.length > 17 ? `${name.slice(0, 16)}…` : name)

/** The inheritance graph (spec §4.1): the role at the bottom, what it inherits from above it. */
function GraphView({ graph: g }: { graph: Graph }) {
  const titleId = useId()
  const width = g.columns * (box.width + box.gapX) - box.gapX
  const height = g.levels * (box.height + box.gapY) - box.gapY
  const perLevel = new Map<number, number>()
  for (const node of g.nodes) perLevel.set(node.level, (perLevel.get(node.level) ?? 0) + 1)
  const at = new Map(
    g.nodes.map((node) => {
      const row = perLevel.get(node.level)! * (box.width + box.gapX) - box.gapX
      return [node.id, { x: (width - row) / 2 + node.column * (box.width + box.gapX), y: (g.levels - 1 - node.level) * (box.height + box.gapY) }]
    }),
  )
  return (
    // Wide graphs scroll inside their own frame, which the keyboard must be able to reach.
    <div className="graph" tabIndex={0} role="group" aria-label="Inheritance graph" data-tour="role-graph">
      <svg width={width + 2} height={height + 2} viewBox={`-1 -1 ${width + 2} ${height + 2}`} role="img" aria-labelledby={titleId}>
        <title id={titleId}>{g.label}</title>
        {g.edges.map((edge) => {
          const from = at.get(edge.from)!
          const to = at.get(edge.to)!
          return <line key={`${edge.from}>${edge.to}`} className="graph__edge" x1={from.x + box.width / 2} y1={from.y} x2={to.x + box.width / 2} y2={to.y + box.height} />
        })}
        {g.nodes.map((node) => {
          const { x, y } = at.get(node.id)!
          return (
            <g key={node.id} className={node.id === '' ? 'graph__node graph__node--self' : 'graph__node'}>
              <rect x={x} y={y} width={box.width} height={box.height} rx={6} />
              <text x={x + box.width / 2} y={y + box.height / 2} textAnchor="middle" dominantBaseline="central">
                {short(node.name)}
              </text>
            </g>
          )
        })}
      </svg>
    </div>
  )
}
