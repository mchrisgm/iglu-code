import { useState } from 'react'
import { Link, Navigate, useNavigate, useParams } from 'react-router'
import { ApiError, sendJSON } from '../api/client'
import { Button, ButtonLink, EmptyState, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { dateFormat } from '../time'
import { listed, opening, roleName, yourPart, type CollabSession } from './collabView'
import { useWatched } from './useWatched'
import './shared.css'

const clock = dateFormat({ timeStyle: 'short' }).format

const back = (
  <Link to="/shared" className="page__back">
    Shared with me
  </Link>
)

/** A session in someone else's igloo, for a guest (spec §12.19): join, open what there is, leave. */
export function SessionPage() {
  const { id = '' } = useParams()
  return <Session key={id} id={id} />
}

function Session({ id }: { id: string }) {
  const navigate = useNavigate()
  const at = `/api/collab-sessions/${encodeURIComponent(id)}`
  const { data: x, error, reload } = useWatched<CollabSession>(at, () => 5000)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState('')
  if (error?.status === 404 || error?.status === 400)
    return (
      <main className="page">
        {back}
        <h1>This session is over</h1>
        <EmptyState title="There is nothing to join here">Your time was over, the owner ended the session or took you out, or the igloo stopped. Ask the owner to invite you again.</EmptyState>
      </main>
    )
  if (!x)
    return (
      <main className="page">
        {back}
        <h1>Session</h1>
        {error ? (
          <ErrorState title="Unable to open the session" onRetry={reload}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <Skeleton label="Opening the session" lines={5} />
        )}
      </main>
    )
  if (x.mine) return <Navigate to={`/igloos/${x.igloo_id}`} replace />
  const { you } = x
  const out = !you || you.blocked || you.role === 'off'
  const others = x.guests.filter((g) => g.user_id !== you?.user_id)
  const run = (doing: Promise<unknown>, then: () => void) => {
    setBusy(true)
    setFailed('')
    doing.then(then, (e: unknown) => {
      if (e instanceof ApiError && e.status === 404) return reload()
      setFailed((e instanceof ApiError && e.detail) || 'That did not work. Check your connection and try again.')
    }).finally(() => setBusy(false))
  }
  const leave = () => run(sendJSON('DELETE', `${at}/participants/${you?.user_id}`), () => (you?.joined ? reload() : navigate('/shared')))
  return (
    <main className="page" data-tour="session-page">
      {back}
      <header className="shared__head">
        <h1>{x.igloo_name}</h1>
        {you && !out && <StatusBadge tone={you.joined ? 'running' : 'neutral'}>{you.joined ? `You are in: ${roleName[you.role as 'watch' | 'pair'].toLowerCase()}` : 'Invited'}</StatusBadge>}
      </header>
      <p className="shared__facts">
        {x.owner.name} invited you into this igloo. {!out && <>{yourPart(x)} Your time ends <Time at={you.ends_at}>at {clock(new Date(you.ends_at))}</Time>.</>}
      </p>
      {out ? (
        <p className="notice">{yourPart(x)}</p>
      ) : you.joined ? (
        <>
          <div className="page__actions" data-tour="session-apps">
            {(x.apps ?? []).map((app, i) => {
              const { text, to } = opening(app, x)
              return (
                <ButtonLink key={app} variant={i === 0 ? 'primary' : 'secondary'} href={to} target="_blank" rel="noopener noreferrer">
                  {text}
                </ButtonLink>
              )
            })}
          </div>
          <p className="shared__facts">
            {x.apps?.includes('vscode') && `VS Code shows ${x.owner.name}’s files while they have it open too. `}
            {x.apps?.includes('desktop') && `The desktop shows while ${x.owner.name} has it open too. `}
            {you.role === 'pair' && !x.apps?.includes('desktop') ? 'What you change is saved in the owner’s igloo at once. ' : ''}You can take nothing out of the igloo.
          </p>
          <div>
            <Button loading={busy} onClick={leave} data-tour="session-leave">
              Leave session
            </Button>
          </div>
        </>
      ) : (
        <div className="page__actions">
          <Button variant="primary" loading={busy} onClick={() => run(sendJSON('POST', `${at}/join`), reload)} data-tour="session-join">
            Join session
          </Button>
          <Button loading={busy} onClick={leave}>
            Turn down
          </Button>
        </div>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      {!out && (
        <p className="shared__facts" data-tour="session-people">
          {others.length === 0 ? 'No other guest is in the session.' : `Also here: ${listed(others.map((g) => `${g.name} (${g.role})`))}.`}
        </p>
      )}
    </main>
  )
}
