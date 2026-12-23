import { useState, type FormEvent } from 'react'
import { Link, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Barrier, type BarrierCrossing, type BarrierEvent, type BarrierSuspension, type Group, type Me, type NamedRef } from '../api/client'
import { Button, ButtonLink, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import {
  attempt,
  crossingBadge,
  crossingWords,
  draftOf,
  draftProblems,
  modeHelp,
  modeWords,
  sideNames,
  suspendedPeople,
  suspensionTitle,
  type BarrierDraft,
} from './barrierView'
import { FindPerson } from './GiveRole'
import { ObjectTabs } from './History'
import './shell.css'
import { StepUp } from './StepUp'
import { Ticket } from './Ticket'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const manage = 'barriers.manage'
const approve = 'barriers.cross_approve'
const day = dateFormat({ dateStyle: 'medium' }).format
const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const back = (
  <Link to="/admin/barriers" className="page__back">
    Barriers & crossings
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to information barriers">It needs the barriers.manage or barriers.cross_approve permission.</ErrorState>
const failed = (e: unknown, fallback: string) => (e instanceof ApiError && e.detail ? e.detail : fallback)

/** Admin → Barriers & crossings (spec §5.9): each barrier, the crossings register and the attempts barriers stopped. */
export function Barriers() {
  const me = useOutletContext<Me>()
  const canManage = me.permissions.includes(manage)
  const canApprove = me.permissions.includes(approve)
  if (!canManage && !canApprove) return <main className="page">{noAccess}</main>
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Barriers & crossings</h1>
        {canManage && (
          <Link to="/admin/barriers/new" className="btn btn--primary" data-tour="barriers-new">
            New barrier
          </Link>
        )}
      </div>
      <p className="page__hint">
        A barrier keeps two sides of groups apart: people on opposite sides cannot open each other’s igloos, find each other or route requests to each other.
        A wall crossing lets two people work together for up to 30 days.
      </p>
      {canManage && <BarrierList />}
      {canApprove && <CrossingsRegister />}
      {canManage && <Attempts />}
    </main>
  )
}

function BarrierList() {
  const loaded = useLoad(() => getJSON<{ barriers: Barrier[] }>('/api/admin/barriers'))
  return (
    <section aria-labelledby="barriers-heading" data-tour="barriers-list">
      <h2 id="barriers-heading">Barriers</h2>
      {loaded.status === 'loading' && <Skeleton label="Loading barriers" lines={3} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load barriers" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.barriers.length === 0 ? (
          <EmptyState title="No barriers yet">Create one to keep two sides of the firm apart, such as research and trading.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Barriers">
            {loaded.data.barriers.map((b) => (
              <li key={b.id}>
                <div className="rows__title">
                  <Link to={`/admin/barriers/${b.id}`}>{b.name}</Link>
                  {!b.enabled && <StatusBadge tone="neutral">Off</StatusBadge>}
                </div>
                <div className="rows__meta">
                  <span className="rows__wrap">
                    {sideNames(b.side_a)} | {sideNames(b.side_b)}
                  </span>
                  <span>{modeWords[b.mode]}</span>
                </div>
              </li>
            ))}
          </ul>
        ))}
    </section>
  )
}

/** The crossings register: every crossing, with approve, reject and revoke for whoever may decide. */
function CrossingsRegister({ barrier }: { barrier?: string }) {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ crossings: BarrierCrossing[] }>('/api/admin/barrier-crossings'))
  const [deciding, setDeciding] = useState<{ crossing: BarrierCrossing; decision: 'approve' | 'reject' | 'revoke' }>()
  const all = loaded.status === 'ready' ? loaded.data.crossings.filter((c) => !barrier || c.barrier.id === barrier) : []
  return (
    <section aria-labelledby="crossings-heading" data-tour="crossings-register">
      <div className="page__section-header">
        <h2 id="crossings-heading">{barrier ? 'Crossings of this barrier' : 'Crossings register'}</h2>
        {!barrier && me.permissions.includes(approve) && (
          <ButtonLink href="/api/admin/barrier-crossings/export" download data-tour="crossings-export">
            Download register (CSV)
          </ButtonLink>
        )}
      </div>
      {loaded.status === 'loading' && <Skeleton label="Loading crossings" lines={3} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <p className="page__hint">The register needs the barriers.cross_approve permission.</p>
        ) : (
          <ErrorState title="Unable to load crossings" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (all.length === 0 ? (
          <EmptyState title="No crossings yet">People ask for one from their Profile when they need to work with someone across a barrier.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Crossings">
            {all.map((c) => (
              <CrossingRow key={c.id} crossing={c} decide={me.permissions.includes(approve) ? (decision) => setDeciding({ crossing: c, decision }) : undefined} />
            ))}
          </ul>
        ))}
      {deciding && (
        <Decide
          {...deciding}
          onClose={() => setDeciding(undefined)}
          onDone={() => {
            setDeciding(undefined)
            loaded.retry()
          }}
        />
      )}
    </section>
  )
}

/** One crossing as a row: who with whom, why, its badge and when it ends. */
export function CrossingRow({ crossing: c, decide }: { crossing: BarrierCrossing; decide?: (decision: 'approve' | 'reject' | 'revoke') => void }) {
  const badge = crossingBadge(c)
  return (
    <li data-tour="crossing-row">
      <div className="rows__title">
        <span className="rows__wrap">{crossingWords(c)}</span>
        <StatusBadge tone={badge.tone}>{badge.words}</StatusBadge>
      </div>
      <div className="rows__meta">
        <span>{c.barrier.name}</span>
        <span>{c.status === 'approved' && c.expires_at ? `Until ${day(new Date(c.expires_at))}` : c.days === 1 ? '1 day' : `${c.days} days`}</span>
        {c.decided_by && <span>Decided by {c.decided_by.name}</span>}
      </div>
      <p className="rows__wrap">{c.reason}</p>
      {c.note && <p className="rows__wrap page__hint">Note: {c.note}</p>}
      <Ticket ticket={c.ticket} />
      {decide && ((c.status === 'pending' && !c.ticket?.decides) || c.status === 'approved') && (
        <div className="settings__actions">
          {c.status === 'pending' && (
            <>
              <Button onClick={() => decide('reject')}>Reject</Button>
              <Button variant="primary" onClick={() => decide('approve')} data-tour="crossing-approve">
                Approve
              </Button>
            </>
          )}
          {c.status === 'approved' && <Button onClick={() => decide('revoke')}>Revoke</Button>}
        </div>
      )}
    </li>
  )
}

const decisionWords = { approve: 'Approve', reject: 'Reject', revoke: 'Revoke' }

function Decide({ crossing, decision, onClose, onDone }: { crossing: BarrierCrossing; decision: 'approve' | 'reject' | 'revoke'; onClose: () => void; onDone: () => void }) {
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const send = () => {
    setBusy(true)
    setError(undefined)
    sendJSON('POST', `/api/admin/barrier-crossings/${crossing.id}/${decision}`, { note }).then(onDone, (e: unknown) => {
      setBusy(false)
      if (e instanceof ApiError && e.code === 'step_up_required') setAskSignIn(true)
      else setError(failed(e, 'Unable to save the decision. Check your connection and try again.'))
    })
  }
  return (
    <>
      <Dialog
        open={!askSignIn}
        onClose={onClose}
        title={`${decisionWords[decision]} the crossing of ${crossingWords(crossing)}`}
        footer={
          <>
            <Button onClick={onClose}>Cancel</Button>
            <Button variant={decision === 'approve' ? 'primary' : 'danger'} loading={busy} onClick={send} data-tour="crossing-decide">
              {decisionWords[decision]}
            </Button>
          </>
        }
      >
        <p>
          {decision === 'approve'
            ? `${crossing.resource ? `${crossing.user.name} can reach that ${crossing.resource.kind}, and nothing else,` : 'They can work together'} across ${crossing.barrier.name} for ${crossing.days === 1 ? '1 day' : `${crossing.days} days`} from now.`
            : decision === 'reject'
              ? 'The barrier stays closed between them.'
              : 'The barrier closes between them at once.'}
        </p>
        <TextField label="Note" value={note} maxLength={1000} help="Optional. Both of them see it." onChange={(e) => setNote(e.target.value)} />
        {error && (
          <p className="notice notice--error" role="alert">
            {error}
          </p>
        )}
      </Dialog>
      <StepUp open={askSignIn} onClose={onClose} />
    </>
  )
}

/** The attempts barriers stopped in the last 30 days. */
function Attempts({ barrier }: { barrier?: string }) {
  const loaded = useLoad(() => getJSON<{ events: BarrierEvent[] }>(`/api/admin/barrier-events${barrier ? `?barrier=${barrier}` : ''}`))
  return (
    <section aria-labelledby="attempts-heading" data-tour="barrier-attempts">
      <h2 id="attempts-heading">Stopped attempts, last 30 days</h2>
      {loaded.status === 'loading' && <Skeleton label="Loading stopped attempts" lines={3} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load stopped attempts" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.events.length === 0 ? (
          <EmptyState title="Nothing stopped">No one has run into a barrier in the last 30 days.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Stopped attempts">
            {loaded.data.events.map((e) => (
              <li key={e.id}>
                <div className="rows__title">
                  <span className="rows__wrap">{attempt(e)}</span>
                </div>
                <div className="rows__meta">
                  {!barrier && <span>{e.barrier.name}</span>}
                  <span>{when(new Date(e.at))}</span>
                </div>
              </li>
            ))}
          </ul>
        ))}
    </section>
  )
}

/** Admin → Barriers & crossings → one barrier, or a new one. */
export function BarrierPage() {
  const { id = 'new' } = useParams()
  return <BarrierLoader key={id} id={id} />
}

function BarrierLoader({ id }: { id: string }) {
  const loaded = useLoad(() => (id === 'new' ? Promise.resolve(undefined) : getJSON<Barrier>(`/api/admin/barriers/${id}`)))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the barrier" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such barrier">It may have been made in another environment.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the barrier" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <BarrierView barrier={loaded.data} onSaved={loaded.retry} />
}

function BarrierView({ barrier, onSaved }: { barrier?: Barrier; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const [draft, setDraft] = useState<BarrierDraft | undefined>(() => (barrier ? undefined : draftOf(undefined, me)))
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{barrier ? barrier.name : 'New barrier'}</h1>
        {barrier && !draft && me.permissions.includes(manage) && (
          <Button variant="primary" onClick={() => setDraft(draftOf(barrier, me))} data-tour="barrier-edit">
            Edit
          </Button>
        )}
      </div>
      {barrier && <ObjectTabs kind="barrier" id={barrier.id} current="details" />}
      {draft ? (
        <BarrierEditor barrier={barrier} draft={draft} setDraft={setDraft} onSaved={onSaved} />
      ) : (
        barrier && (
          <>
            <dl className="facts">
              <dt>Mode</dt>
              <dd>{modeWords[barrier.mode]}</dd>
              <dt>In force</dt>
              <dd>{barrier.enabled ? 'Yes' : 'No, switched off'}</dd>
              <dt>Owner</dt>
              <dd>{barrier.owner?.name ?? 'Nobody'}</dd>
              <dt>Version</dt>
              <dd>{barrier.version}</dd>
            </dl>
            {barrier.description && <p>{barrier.description}</p>}
            <Members barrier={barrier} />
            <Suspended barrier={barrier.id} />
            <CrossingsRegister barrier={barrier.id} />
            <Attempts barrier={barrier.id} />
          </>
        )
      )}
    </main>
  )
}

/** What people shared before the barrier stood in the way, and whom it now keeps out. */
function Suspended({ barrier }: { barrier: string }) {
  const loaded = useLoad(() => getJSON<{ suspended: BarrierSuspension[] }>(`/api/admin/barriers/${barrier}/suspended`))
  return (
    <section aria-labelledby="suspended-heading" data-tour="barrier-suspended">
      <h2 id="suspended-heading">Cut off by this barrier</h2>
      {loaded.status === 'loading' && <Skeleton label="Loading what the barrier cuts off" lines={3} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load what the barrier cuts off" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.suspended.length === 0 ? (
          <EmptyState title="Nothing cut off">No site, project or data source shared before now crosses this barrier.</EmptyState>
        ) : (
          <>
            <p className="page__hint">These were shared before the barrier stood in the way. Their owners have been told.</p>
            <ul className="rows" aria-label="Cut off by this barrier">
              {loaded.data.suspended.map((s) => (
                <li key={`${s.kind} ${s.id}`}>
                  <div className="rows__title">
                    <span className="rows__wrap">{suspensionTitle(s)}</span>
                  </div>
                  <div className="rows__meta">
                    <span className="rows__wrap">Kept from {suspendedPeople(s.people)}</span>
                    <span>Since {day(new Date(s.since))}</span>
                  </div>
                </li>
              ))}
            </ul>
          </>
        ))}
    </section>
  )
}

/** The people on each side, and those on both, who can share with neither. */
function Members({ barrier }: { barrier: Barrier }) {
  const loaded = useLoad(() => getJSON<{ side_a: NamedRef[]; side_b: NamedRef[]; both: NamedRef[] }>(`/api/admin/barriers/${barrier.id}/members`))
  const list = (label: string, people: NamedRef[]) => (
    <div>
      <h3>{label}</h3>
      {people.length === 0 ? (
        <p className="page__hint">Nobody yet.</p>
      ) : (
        <ul className="rows" aria-label={label}>
          {people.map((p) => (
            <li key={p.id}>{p.name}</li>
          ))}
        </ul>
      )}
    </div>
  )
  return (
    <section aria-labelledby="members-heading" data-tour="barrier-members">
      <h2 id="members-heading">Members per side</h2>
      {loaded.status === 'loading' && <Skeleton label="Loading members" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load members" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && (
        <>
          {loaded.data.both.length > 0 && (
            <p className="notice notice--error" role="status">
              {loaded.data.both.map((p) => p.name).join(', ')} {loaded.data.both.length === 1 ? 'is' : 'are'} on both sides and can share with neither until their
              groups change.
            </p>
          )}
          <div className="barrier__sides">
            {list(`Side A: ${sideNames(barrier.side_a)}`, loaded.data.side_a)}
            {list(`Side B: ${sideNames(barrier.side_b)}`, loaded.data.side_b)}
          </div>
        </>
      )}
    </section>
  )
}

function BarrierEditor({
  barrier,
  draft,
  setDraft,
  onSaved,
}: {
  barrier?: Barrier
  draft: BarrierDraft
  setDraft: (d: BarrierDraft | undefined) => void
  onSaved: () => void
}) {
  const navigate = useNavigate()
  const groups = useLoad(() => getJSON<{ groups: Group[] }>('/api/admin/groups'))
  const [owner, setOwner] = useState(barrier?.owner?.name ?? 'You')
  const [problems, setProblems] = useState<ReturnType<typeof draftProblems>>({})
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const edit = (patch: Partial<BarrierDraft>) => setDraft({ ...draft, ...patch })
  const save = (e?: FormEvent) => {
    e?.preventDefault()
    const p = draftProblems(draft)
    setProblems(p)
    if (Object.keys(p).length > 0) return
    setSaving(true)
    setError(undefined)
    const request = barrier
      ? sendJSON<Barrier>('PATCH', `/api/admin/barriers/${barrier.id}`, { ...draft, version: barrier.version })
      : sendJSON<Barrier>('POST', '/api/admin/barriers', draft)
    request.then(
      (saved) => {
        setSaving(false)
        if (!barrier) return navigate(`/admin/barriers/${saved.id}`, { replace: true })
        setDraft(undefined)
        onSaved()
      },
      (e: unknown) => {
        setSaving(false)
        if (e instanceof ApiError && e.code === 'step_up_required') setAskSignIn(true)
        else setError(failed(e, 'Unable to save. Check your connection and try again.'))
      },
    )
  }
  const side = (key: 'side_a' | 'side_b', legend: string) =>
    groups.status === 'ready' && (
      <fieldset className="checks" aria-describedby={problems[key] ? `${key}-error` : undefined} data-tour={`barrier-${key}`}>
        <legend>{legend}</legend>
        {problems[key] && (
          <p id={`${key}-error`} className="field__error">
            {problems[key]}
          </p>
        )}
        {groups.data.groups
          .filter((g) => !g.builtin)
          .map((g) => (
            <Checkbox
              key={g.id}
              label={g.name}
              checked={draft[key].includes(g.id)}
              onChange={(e) => edit({ [key]: e.target.checked ? [...draft[key], g.id] : draft[key].filter((id) => id !== g.id) })}
            />
          ))}
      </fieldset>
    )
  return (
    <form className="page__form" onSubmit={save} noValidate data-tour="barrier-form">
      <TextField label="Name" value={draft.name} maxLength={100} error={problems.name} onChange={(e) => edit({ name: e.target.value })} required />
      <TextField label="Description" value={draft.description} maxLength={1000} help="Optional. Why these teams are kept apart." onChange={(e) => edit({ description: e.target.value })} />
      <Select label="Mode" value={draft.mode} help={modeHelp[draft.mode]} onChange={(e) => edit({ mode: e.target.value as BarrierDraft['mode'] })}>
        <option value="crossing_required">{modeWords.crossing_required}</option>
        <option value="block">{modeWords.block}</option>
      </Select>
      <p className="page__hint">Owner: {owner}</p>
      <FindPerson
        label="Change the owner"
        tour="barrier-owner"
        onChoose={(p) => {
          edit({ owner: p.id })
          setOwner(p.name)
        }}
      />
      <Checkbox label="In force" checked={draft.enabled} onChange={(e) => edit({ enabled: e.target.checked })} />
      {groups.status === 'loading' && <Skeleton label="Loading groups" lines={4} />}
      {groups.status === 'error' && (
        <ErrorState title="Unable to load groups" onRetry={groups.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {side('side_a', 'Side A')}
      {side('side_b', 'Side B')}
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      <div className="savebar" role="region" aria-label="Unsaved barrier">
        <span>{barrier ? 'Unsaved changes' : 'New barrier, not saved'}</span>
        <Button onClick={() => (barrier ? setDraft(undefined) : navigate('/admin/barriers'))}>{barrier ? 'Discard' : 'Cancel'}</Button>
        <Button type="submit" variant="primary" loading={saving} data-tour="barrier-save">
          {barrier ? 'Save barrier' : 'Create barrier'}
        </Button>
      </div>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </form>
  )
}
