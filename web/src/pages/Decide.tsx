import { useId, useState, type FormEvent } from 'react'
import { useLocation, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me, type PendingAccessRequest, type SettingDefinition } from '../api/client'
import type { components } from '../api/schema'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField, Time } from '../components'
import { daysWords, decidesRequests, isDecision, type Decision } from './accessView'
import { contextLines, modeText } from './iglooDataView'
import { stepUp } from './roleDraft'
import { showValue } from './settingsView'
import { StepUp } from './StepUp'
import { Ticket } from './Ticket'
import { useLoad } from './useLoad'
import { Nudge } from './Nudge'
import { MyProblems } from './Problems'
import { dateFormat } from '../time'

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })

type DataRequest = components['schemas']['DataAccessRequest']
type DataRequests = { mine: DataRequest[]; to_decide: DataRequest[] }
/** A decision on a data request is kept across a step-up sign-in like one on a setting, marked as data. */
type Deciding = Decision & { data?: boolean }

/**
 * The access requests this person may decide now (spec §5.5): those of the
 * members of the groups they own, and for helpdesk those that waited two
 * business days or that no one else can decide. Their own never appear.
 */
export function Decide() {
  const { pathname } = useLocation()
  const me = useOutletContext<Me | undefined>()
  const decides = !me || decidesRequests(me)
  const load = useLoad(() =>
    Promise.all([
      getJSON<{ requests: PendingAccessRequest[] }>('/api/access-requests'),
      getJSON<{ fields: SettingDefinition[] }>('/api/me/access-requests/fields'),
      getJSON<DataRequests>('/api/data-access-requests'),
    ]),
  )
  // A decision kept across a sign-in for step-up comes back once.
  const [deciding, setDeciding] = useState<Deciding | undefined>(() => {
    const kept = stepUp.take(sessionStorage, pathname)
    return isDecision(kept) ? kept : undefined
  })
  const [restored] = useState(deciding !== undefined)
  const [done, setDone] = useState<{ status: string }>()
  const finish = (r: { status: string }) => {
    setDeciding(undefined)
    setDone(r)
    load.retry()
  }

  return (
    <main className="page">
      <h1>Access requests</h1>
      <Nudge feature="approvals" tutorial="decide-access-requests" />
      <p className="page__hint">
        {decides
          ? 'Requests from people in the groups you own, and for helpdesk, those the owners left for two business days. Approving gives the person the value at once, for the days they asked; it ends by itself.'
          : 'Requests for data waiting for your decision, and your own.'}
      </p>
      {done && (
        <p className="notice" role="status">
          {done.status === 'approved' ? 'Approved. The person has it now.' : done.status === 'pending' ? 'Approved. It waits for the other approval it needs.' : 'Denied. The person sees your note.'}
        </p>
      )}
      {load.status === 'loading' ? (
        <Skeleton label="Loading access requests" />
      ) : load.status === 'error' ? (
        <ErrorState title="Can’t load the access requests" onRetry={load.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : (
        <>
          {decides && (
            <Queue
              requests={load.data[0].requests}
              defs={load.data[1].fields}
              deciding={deciding?.data ? undefined : deciding}
              restored={restored}
              onDecide={setDeciding}
              onDone={finish}
            />
          )}
          <DataQueue
            requests={load.data[2].to_decide}
            deciding={deciding?.data ? deciding : undefined}
            restored={restored}
            onDecide={(d) => setDeciding(d && { ...d, data: true })}
            onDone={finish}
          />
          <MyDataRequests requests={load.data[2].mine} onWithdrawn={load.retry} />
        </>
      )}
      <MyProblems />
    </main>
  )
}

type QueueProps = {
  requests: PendingAccessRequest[]
  defs: SettingDefinition[]
  deciding?: Decision
  restored: boolean
  onDecide: (d: Decision | undefined) => void
  onDone: (r: { status: string }) => void
}

const askFor = (r: DataRequest) => `${r.requester.name} asks for ${modeText(r.mode).toLowerCase()} access to ${r.source_name}`

/** Data requests waiting for this person (spec §8.4): as an owner of the source, or as the requester's manager. */
function DataQueue({ requests, deciding, restored, onDecide, onDone }: Omit<QueueProps, 'defs' | 'requests'> & { requests: DataRequest[] }) {
  if (requests.length === 0) return null
  const open = deciding && requests.find((r) => r.id === deciding.id)
  return (
    <section aria-labelledby="data-requests-title">
      <h2 id="data-requests-title">Data requests</h2>
      <ul className="rows" aria-label="Data requests to decide" data-tour="data-requests-queue">
        {requests.map((r) => (
          <li key={r.id} className="rows__split">
            <div className="rows__grow">
              <div className="rows__title">
                <span>{askFor(r)}</span>
                {r.approval === 'owner_and_manager' && <StatusBadge tone="info">Owner and manager</StatusBadge>}
              </div>
              <p className="settings__line">
                <strong>{`For ${daysWords(r.days)}`}</strong>
                {r.subpaths.length > 0 && ` · ${r.subpaths.join(', ')}`}
              </p>
              <p className="rows__source">{r.justification}</p>
              {r.context &&
                contextLines(r.context).map((line) => (
                  <p key={line} className="settings__line">
                    {line}
                  </p>
                ))}
              <div className="rows__meta">
                <span>
                  Asked <Time at={r.created_at}>{dateTime.format(new Date(r.created_at))}</Time>
                  {r.rule && `, under ${r.rule.policy}`}
                </span>
              </div>
              <Ticket ticket={r.ticket} />
            </div>
            {!r.ticket?.decides && (
              <div className="settings__actions">
                <Button aria-label={`Approve ${r.requester.name}’s request for ${r.source_name}`} onClick={() => onDecide({ id: r.id, approve: true, note: '' })}>
                  Approve
                </Button>
                <Button aria-label={`Deny ${r.requester.name}’s request for ${r.source_name}`} onClick={() => onDecide({ id: r.id, approve: false, note: '' })}>
                  Deny
                </Button>
              </div>
            )}
          </li>
        ))}
      </ul>
      {deciding && open && (
        <DecideDialog
          key={open.id}
          path={`/api/data-access-requests/${open.id}/decision`}
          who={open.requester.name}
          consequence={
            deciding.approve
              ? `${open.requester.name} may use ${open.source_name} (${modeText(open.mode).toLowerCase()}) for ${daysWords(open.days)} once every approval it needs is in. It ends by itself.`
              : `${open.requester.name} does not get ${open.source_name}, and sees that you denied it.`
          }
          start={deciding}
          restored={restored}
          onClose={() => onDecide(undefined)}
          onDone={onDone}
        />
      )}
    </section>
  )
}

const statusWords: Record<DataRequest['status'], string> = { pending: 'Waiting', approved: 'Approved', denied: 'Denied', withdrawn: 'Withdrawn' }

/** The person's own data requests, newest first, with a way to withdraw one still open. */
function MyDataRequests({ requests, onWithdrawn }: { requests: DataRequest[]; onWithdrawn: () => void }) {
  const [busy, setBusy] = useState('')
  const [failed, setFailed] = useState('')
  if (requests.length === 0) return null
  const withdraw = (r: DataRequest) => {
    setBusy(r.id)
    setFailed('')
    sendJSON('DELETE', `/api/data-access-requests/${r.id}`).then(onWithdrawn, () => {
      setBusy('')
      setFailed(`Unable to withdraw the request for ${r.source_name}. Check your connection and try again.`)
    })
  }
  return (
    <section aria-labelledby="my-data-requests-title">
      <h2 id="my-data-requests-title">Your data requests</h2>
      <ul className="rows" aria-label="Your data requests" data-tour="my-data-requests">
        {requests.map((r) => (
          <li key={r.id} className="rows__split">
            <div className="rows__grow">
              <div className="rows__title">
                <span>{`${modeText(r.mode)} access to ${r.source_name}`}</span>
                <StatusBadge tone={r.status === 'approved' ? 'running' : r.status === 'denied' ? 'danger' : 'neutral'}>{statusWords[r.status]}</StatusBadge>
              </div>
              <p className="rows__source">{r.note || r.justification}</p>
              <div className="rows__meta">
                <span>
                  Asked <Time at={r.created_at}>{dateTime.format(new Date(r.created_at))}</Time>
                </span>
              </div>
              <Ticket ticket={r.ticket} />
            </div>
            {r.status === 'pending' && (
              <div className="settings__actions">
                <Button loading={busy === r.id} aria-label={`Withdraw the request for ${r.source_name}`} onClick={() => withdraw(r)}>
                  Withdraw
                </Button>
              </div>
            )}
          </li>
        ))}
      </ul>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </section>
  )
}

function Queue({ requests, defs, deciding, restored, onDecide, onDone }: QueueProps) {
  const defOf = (key: string) => defs.find((d) => d.key === key)
  const valueOf = (r: PendingAccessRequest) => {
    const d = defOf(r.field)
    return d ? showValue({ ...d, sensitive: false }, r.value) : JSON.stringify(r.value)
  }
  if (requests.length === 0) return <EmptyState title="Nothing to decide">When someone in a group you own asks for access, their request appears here.</EmptyState>
  const open = deciding && requests.find((r) => r.id === deciding.id)
  return (
    <>
      <ul className="rows" aria-label="Requests to decide" data-tour="access-requests-queue">
        {requests.map((r) => {
          const label = defOf(r.field)?.label ?? r.field
          return (
            <li key={r.id} className="rows__split">
              <div className="rows__grow">
                <div className="rows__title">
                  <span>
                    {r.user} asks for {label}
                  </span>
                  {r.escalated && <StatusBadge tone="info">With helpdesk</StatusBadge>}
                </div>
                <p className="settings__line">
                  <strong>{`${valueOf(r)}, for ${daysWords(r.days)}`}</strong>
                </p>
                <p className="rows__source">{r.justification}</p>
                <div className="rows__meta">
                  <span>
                    Asked <Time at={r.created_at}>{dateTime.format(new Date(r.created_at))}</Time>
                  </span>
                </div>
                <Ticket ticket={r.ticket} />
              </div>
              {!r.ticket?.decides && (
                <div className="settings__actions">
                  <Button aria-label={`Approve ${r.user}’s request for ${label}`} onClick={() => onDecide({ id: r.id, approve: true, note: '' })}>
                    Approve
                  </Button>
                  <Button aria-label={`Deny ${r.user}’s request for ${label}`} onClick={() => onDecide({ id: r.id, approve: false, note: '' })}>
                    Deny
                  </Button>
                </div>
              )}
            </li>
          )
        })}
      </ul>
      {deciding && open && (
        <DecideDialog
          key={open.id}
          path={`/api/access-requests/${open.id}/decision`}
          who={open.user}
          consequence={
            deciding.approve
              ? `${open.user} gets ${defOf(open.field)?.label ?? open.field}: ${valueOf(open)} at once, for ${daysWords(open.days)}. It ends by itself.`
              : `${open.user} keeps what they have, and sees that you denied it.`
          }
          start={deciding}
          restored={restored}
          onClose={() => onDecide(undefined)}
          onDone={onDone}
        />
      )}
    </>
  )
}

type DialogProps = { path: string; who: string; consequence: string; start: Deciding; restored: boolean; onClose: () => void; onDone: (r: { status: string }) => void }

/** Approving or denying, with a note the person sees. */
function DecideDialog({ path, who, consequence, start, restored, onClose, onDone }: DialogProps) {
  const formId = useId()
  const [note, setNote] = useState(start.note)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [askSignIn, setAskSignIn] = useState(false)
  const draft: Deciding = { ...start, note }

  const decide = (event: FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setFailed(undefined)
    sendJSON<{ status: string }>('POST', path, { approve: start.approve, note: note.trim() }).then(onDone, (error: unknown) => {
      setBusy(false)
      const { code, detail } = error instanceof ApiError ? error : new ApiError(0)
      if (code === 'step_up_required') setAskSignIn(true)
      else setFailed(detail || 'Unable to send the decision. Check your connection and try again.')
    })
  }

  if (askSignIn) return <StepUp open onClose={onClose} draft={draft} />
  const verb = start.approve ? 'Approve' : 'Deny'
  return (
    <Dialog
      open
      onClose={onClose}
      title={`${verb} ${who}’s request?`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant={start.approve ? 'primary' : 'danger'} loading={busy} data-tour="decide-access-confirm">
            {`${verb} request`}
          </Button>
        </>
      }
    >
      {restored && (
        <p className="notice" role="status">
          You’re signed in again. {verb} the request to finish.
        </p>
      )}
      <p>{consequence}</p>
      <form id={formId} className="page__form" onSubmit={decide} noValidate>
        <TextField label="Note" help="Optional. The person sees it with your decision." value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} />
      </form>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}
