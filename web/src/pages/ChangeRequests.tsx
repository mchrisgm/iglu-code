import { Fragment, useState, type ReactNode } from 'react'
import { Link, useLocation, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import { changeTitle, counted, diffOf, importOf, queueFrom, queuesFor, reach, shown, stepWord, type ChangeImpact, type ChangeRequest, type DiffRow, type Queue } from './changeView'
import './shell.css'
import { StepUp } from './StepUp'
import { Ticket } from './Ticket'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const when = dateFormat({
  dateStyle: 'medium',
  timeStyle: 'short',
}).format
const at = (iso: string) => when(new Date(iso))
const back = (
  <Link to="/admin/changes" className="page__back">
    All change requests
  </Link>
)
const noAccess = <ErrorState title="You don’t have access to change requests">Reading them needs the policies.read permission.</ErrorState>

const statusWords: Record<ChangeRequest['status'], string> = {
  pending: 'Waiting for approval',
  approved: 'Approved',
  applied: 'Applied',
  rejected: 'Rejected',
  withdrawn: 'Withdrawn',
  expired: 'Expired',
}

/** Status and flags, each a word with an icon. Emergency and bootstrap changes are flagged in red (spec §13.1). */
function Flags({ cr }: { cr: ChangeRequest }) {
  const tone = cr.status === 'pending' ? 'info' : cr.status === 'rejected' ? 'danger' : 'neutral'
  return (
    <>
      <StatusBadge tone={tone}>{statusWords[cr.status]}</StatusBadge>
      {cr.stale && <StatusBadge tone="danger">Stale, rebase needed</StatusBadge>}
      {cr.mode === 'emergency' && <StatusBadge tone="danger">Emergency change</StatusBadge>}
      {cr.mode === 'bootstrap' && <StatusBadge tone="danger">Bootstrap: not second-approved</StatusBadge>}
      {cr.needs_review && <StatusBadge tone="danger">Needs review</StatusBadge>}
    </>
  )
}

/** Admin → Change requests: what waits for a second person, and what applied without one (spec §13.1). */
export function ChangeRequests() {
  const me = useOutletContext<Me>()
  const { search } = useLocation()
  const approves = me.permissions.includes('changes.approve')
  const queue = queueFrom(search, approves)
  return (
    <main className="page">
      <h1>Change requests</h1>
      <p className="page__hint">Changes to policies, roles and the catalogues wait here until a second person approves them. Changes that applied without one wait for a review.</p>
      <nav className="tabs" aria-label="Change request queues" data-tour="changes-tabs">
        {queuesFor(approves).map((q) => (
          <Link key={q.queue} to={`/admin/changes?queue=${q.queue}`} aria-current={q.queue === queue ? 'page' : undefined}>
            {q.label}
          </Link>
        ))}
      </nav>
      <QueueList key={queue} queue={queue} />
    </main>
  )
}

const empty: Record<Queue, string> = {
  awaiting: 'Nothing waits for your approval',
  review: 'No change waits for a review',
  mine: 'You have no change requests',
  all: 'No change requests yet',
}

function QueueList({ queue }: { queue: Queue }) {
  const loaded = useLoad(() => getJSON<{ change_requests: ChangeRequest[] }>(`/api/admin/change-requests?queue=${queue}`))
  return (
    <>
      {loaded.status === 'loading' && <Skeleton label="Loading change requests" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load change requests" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.change_requests.length === 0 ? (
          <EmptyState title={empty[queue]}>Requests appear here as people propose changes.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Change requests" data-tour="changes-list">
            {loaded.data.change_requests.map((cr) => (
              <li key={cr.id}>
                <div className="rows__title">
                  <Link to={`/admin/changes/${cr.id}`}>{changeTitle(cr)}</Link>
                  <Flags cr={cr} />
                </div>
                <p className="settings__help">{cr.reason || 'No reason given.'}</p>
                <div className="rows__meta">
                  <span>{cr.author ? `By ${cr.author.name}` : 'By a removed account'}</span>
                  <span>{at(cr.created_at)}</span>
                  {cr.impact && <span>{reach(cr.impact)}</span>}
                </div>
              </li>
            ))}
          </ul>
        ))}
    </>
  )
}

/** Admin → Change requests → one request. */
export function ChangeRequestPage() {
  const { id = '' } = useParams()
  const loaded = useLoad(() => getJSON<ChangeRequest>(`/api/admin/change-requests/${id}`))
  // What was just done here, kept while the request loads again; a change just sent for approval arrives with one.
  const arrived = (useLocation().state as { notice?: string } | null)?.notice
  const [done, setDone] = useState(arrived)
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the change request" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such change request">Check the link.</ErrorState>
        ) : loaded.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Unable to load the change request" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return (
    <ChangeRequestView
      key={loaded.data.id}
      cr={loaded.data}
      done={done}
      onChanged={(what) => {
        setDone(what)
        loaded.retry()
      }}
    />
  )
}

type Action = 'approve' | 'reject' | 'review' | 'withdraw'

const actions: Record<
  Action,
  {
    title: string
    button: string
    done: string
    comment: 'optional' | 'required' | 'none'
  }
> = {
  approve: {
    title: 'Approve this change',
    button: 'Approve and apply',
    done: 'Approved. The change applied.',
    comment: 'optional',
  },
  reject: {
    title: 'Reject this change',
    button: 'Reject',
    done: 'Rejected. The author sees your comment.',
    comment: 'required',
  },
  review: {
    title: 'Review this change',
    button: 'Mark reviewed',
    done: 'Reviewed. To undo the change, roll it back from its history.',
    comment: 'optional',
  },
  withdraw: {
    title: 'Withdraw this change',
    button: 'Withdraw',
    done: 'Withdrawn. Nothing changed.',
    comment: 'none',
  },
}

function ChangeRequestView({ cr, done, onChanged }: { cr: ChangeRequest; done?: string; onChanged: (done: string) => void }) {
  const [acting, setActing] = useState<Action>()
  const [comment, setComment] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const open = (a: Action) => {
    setActing(a)
    setComment('')
    setError(undefined)
  }
  const act = () => {
    if (!acting) return
    setBusy(true)
    setError(undefined)
    const body = actions[acting].comment === 'none' ? undefined : { comment: comment.trim() || undefined }
    sendJSON<ChangeRequest>('POST', `/api/admin/change-requests/${cr.id}/${acting}`, body).then(
      () => {
        setBusy(false)
        setActing(undefined)
        onChanged(actions[acting].done)
      },
      (e: unknown) => {
        setBusy(false)
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') {
          setActing(undefined)
          setAskSignIn(true)
        } else setError(failure)
      },
    )
  }
  const imported = importOf(cr)
  const rows = imported ? [] : diffOf(cr.before, cr.after)
  const decides = cr.can_decide && !cr.ticket?.decides
  const action = acting && actions[acting]
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{changeTitle(cr)}</h1>
        <div className="settings__actions" data-tour="change-actions">
          {cr.can_withdraw && <Button onClick={() => open('withdraw')}>Withdraw</Button>}
          {decides && <Button onClick={() => open('reject')}>Reject</Button>}
          {decides && (
            <Button variant="primary" onClick={() => open('approve')} data-tour="change-approve">
              Approve
            </Button>
          )}
          {cr.can_review && (
            <Button variant="primary" onClick={() => open('review')} data-tour="change-review">
              Review
            </Button>
          )}
        </div>
      </div>
      <div className="rows__meta">
        <Flags cr={cr} />
      </div>
      {done && (
        <p className="notice" role="status">
          {done}
        </p>
      )}
      {cr.stale && <p className="notice notice--error">{cr.stale_reason} The author withdraws it and proposes the change again.</p>}
      <dl className="facts" data-tour="change-facts">
        <dt>Proposed by</dt>
        <dd>{cr.author?.name ?? 'A removed account'}</dd>
        <dt>When</dt>
        <dd>{at(cr.created_at)}</dd>
        <dt>Reason</dt>
        <dd>{cr.reason || 'No reason given.'}</dd>
        {cr.ticket_ref && (
          <>
            <dt>ServiceNow change</dt>
            <dd>{cr.ticket_ref}</dd>
          </>
        )}
        {cr.ticket && (
          <>
            <dt>Ticket</dt>
            <dd>
              <Ticket ticket={cr.ticket} />
            </dd>
          </>
        )}
        {cr.status === 'pending' && (
          <>
            <dt>Expires</dt>
            <dd>{at(cr.expires_at)}</dd>
          </>
        )}
        {cr.decided_by && (
          <>
            <dt>{cr.status === 'rejected' ? 'Rejected by' : 'Approved by'}</dt>
            <dd>
              {cr.decided_by.name}
              {cr.decided_at && `, ${at(cr.decided_at)}`}
              {cr.decision_comment && `: “${cr.decision_comment}”`}
            </dd>
          </>
        )}
        {cr.applied_at && (
          <>
            <dt>Applied</dt>
            <dd>{at(cr.applied_at)}</dd>
          </>
        )}
        {cr.reviewed_by && (
          <>
            <dt>Reviewed by</dt>
            <dd>
              {cr.reviewed_by.name}
              {cr.reviewed_at && `, ${at(cr.reviewed_at)}`}
              {cr.review_comment && `: “${cr.review_comment}”`}
            </dd>
          </>
        )}
      </dl>

      <h2>What changes</h2>
      {imported ? (
        <ImportSteps {...imported} />
      ) : rows.length === 0 ? (
        <p className="page__hint">{cr.after === undefined && cr.before !== undefined ? 'It deletes the object.' : 'No field differs from what is there now.'}</p>
      ) : (
        <ul className="rows" aria-label="What changes" data-tour="change-diff">
          {rows.map((r) => (
            <li key={r.path}>
              <FieldChange {...r} />
            </li>
          ))}
        </ul>
      )}

      <h2>Impact</h2>
      {cr.impact ? <Impact impact={cr.impact} /> : <p className="page__hint">This request was made before Iglu kept impact analyses.</p>}

      <Dialog
        open={action !== undefined}
        onClose={() => setActing(undefined)}
        title={action?.title ?? ''}
        footer={
          <>
            <Button onClick={() => setActing(undefined)}>Cancel</Button>
            <Button variant="primary" onClick={act} disabled={busy || (action?.comment === 'required' && comment.trim() === '')} data-tour="change-confirm">
              {action?.button ?? ''}
            </Button>
          </>
        }
      >
        {acting === 'approve' && <p>The change runs in {cr.author?.name ?? 'its author'}’s name and applies at once.</p>}
        {acting === 'withdraw' && <p>The request closes and nothing changes. You can propose it again.</p>}
        {action && action.comment !== 'none' && (
          <TextField
            label={action.comment === 'required' ? 'Comment for the author' : 'Comment (optional)'}
            value={comment}
            maxLength={1000}
            onChange={(e) => setComment(e.target.value)}
            required={action.comment === 'required'}
          />
        )}
        {error && (
          <p className="notice notice--error" role="alert">
            {error.detail || 'Unable to do that. Check your connection and try again.'}
          </p>
        )}
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </main>
  )
}

function FieldChange({ path, from, to }: DiffRow) {
  return (
    <>
      <div className="rows__title">
        <code>{path}</code>
      </div>
      <dl className="settings__values">
        <div>
          <dt>From</dt>
          <dd>{shown(from)}</dd>
        </div>
        <div>
          <dt>To</dt>
          <dd>{shown(to)}</dd>
        </div>
      </dl>
    </>
  )
}

/** An import, object by object: what happens to it, and each value it sets. */
function ImportSteps({ steps, standIns }: NonNullable<ReturnType<typeof importOf>>) {
  if (steps.length === 0) return <p className="page__hint">It changes nothing.</p>
  return (
    <>
      <ul className="rows" aria-label="What changes" data-tour="change-diff">
        {steps.map((s) => (
          <li key={s.path}>
            <div className="rows__title">
              <span>{s.name || s.path}</span>
              <StatusBadge tone={s.action === 'delete' ? 'danger' : 'neutral'}>{stepWord(s)}</StatusBadge>
            </div>
            <div className="rows__meta">
              <code>{s.path}</code>
            </div>
            {(s.changes ?? []).map((c) => (
              <FieldChange key={c.field} path={c.field} from={c.from} to={c.to} />
            ))}
          </li>
        ))}
      </ul>
      {standIns.length > 0 && (
        <>
          <h3>Stand-ins</h3>
          <p className="page__hint">The author chose these for people, groups and names the bundle holds but this Iglu does not.</p>
          <dl className="facts" data-tour="change-stand-ins">
            {standIns.map((m) => (
              <Fragment key={m.ref}>
                <dt>{m.ref}</dt>
                <dd>{m.replacement || 'Left out or kept as written'}</dd>
              </Fragment>
            ))}
          </dl>
        </>
      )}
    </>
  )
}

function Names({ label, names }: { label: string; names: ChangeImpact['people'] }) {
  if (names.count === 0) return null
  const more = names.count - names.names.length
  return (
    <>
      <dt>{label}</dt>
      <dd>
        {names.names.join(', ')}
        {more > 0 && ` and ${more} more`}
      </dd>
    </>
  )
}

/** Who and what the change reaches, worked out by trying it when it was proposed. */
function Impact({ impact }: { impact: ChangeImpact }) {
  const lines: ReactNode[] = []
  for (const f of impact.fields) {
    const parts = [
      f.gained && `${counted(f.gained, 'person gains', 'people gain')}`,
      f.lost && `${counted(f.lost, 'person loses', 'people lose')}`,
      f.changed && `${counted(f.changed, 'person sees', 'people see')} it change`,
    ].filter(Boolean)
    lines.push(
      <li key={`f-${f.key}`}>
        <div className="rows__title">
          <code>{f.key}</code>
        </div>
        <p className="settings__help">{parts.join(', ')}</p>
      </li>,
    )
  }
  for (const p of impact.permissions) {
    const parts = [p.gained && `${counted(p.gained, 'person gains', 'people gain')} it`, p.lost && `${counted(p.lost, 'person loses', 'people lose')} it`].filter(Boolean)
    lines.push(
      <li key={`p-${p.permission}`}>
        <div className="rows__title">
          <span>
            Permission <code>{p.permission}</code>
          </span>
        </div>
        <p className="settings__help">{parts.join(', ')}</p>
      </li>,
    )
  }
  return (
    <div data-tour="change-impact">
      <p className="page__hint">{reach(impact)}. Worked out by trying the change when it was proposed.</p>
      {(impact.people.count > 0 || impact.groups.count > 0 || impact.igloos.count > 0) && (
        <dl className="facts">
          <Names label="People" names={impact.people} />
          <Names label="Groups" names={impact.groups} />
          <Names label="Igloos" names={impact.igloos} />
          <Names label="Tightened at once" names={impact.tightened_now} />
          <Names label="Tightened at restart" names={impact.tightened_on_restart} />
        </dl>
      )}
      {lines.length > 0 && (
        <ul className="rows" aria-label="Entitlements and permissions that move">
          {lines}
        </ul>
      )}
    </div>
  )
}
