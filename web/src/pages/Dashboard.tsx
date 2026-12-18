import { useEffect, useRef, useState } from 'react'
import { useOutletContext } from 'react-router'
import { ApiError, deleteJSON, getJSON, postJSON, type Me } from '../api/client'
import { Button, Card, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import { NewIgloo } from './NewIgloo'
import { actions, busy, lifetimeText, repoText, sizeText, statusLabel, statusTone, type Igloo } from './iglooView'
import './dashboard.css'

/** How often the cards refresh while an igloo is on its way somewhere. */
const watchEvery = 3000

const when = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format

/** The signed-in person's igloos as cards, kept current while any is busy (spec §29). */
export function Dashboard() {
  const me = useOutletContext<Me>()
  const [igloos, setIgloos] = useState<Igloo[]>()
  const [failed, setFailed] = useState(false)
  const [said, setSaid] = useState('')
  const [making, setMaking] = useState(false)
  const known = useRef(new Map<string, Igloo['status']>())

  const load = () =>
    getJSON<{ igloos: Igloo[] }>('/api/igloos').then(
      ({ igloos }) => {
        // Say each status change once, for people who cannot see the badge change.
        const changes = igloos.filter((i) => known.current.has(i.id) && known.current.get(i.id) !== i.status)
        if (changes.length > 0) setSaid(changes.map((i) => `${i.name} is ${statusLabel(i.status).toLowerCase()}.`).join(' '))
        known.current = new Map(igloos.map((i) => [i.id, i.status]))
        setIgloos(igloos)
        setFailed(false)
      },
      () => setFailed(true),
    )

  useEffect(() => {
    load()
  }, [])
  const watching = igloos?.some((i) => busy(i.status)) ?? false
  useEffect(() => {
    if (!watching) return
    const timer = setInterval(load, watchEvery)
    return () => clearInterval(timer)
  }, [watching])

  const changed = (one: Igloo) => {
    known.current.set(one.id, one.status)
    setIgloos((all) => all?.map((i) => (i.id === one.id ? one : i)))
  }

  const newButton = (
    <Button variant="primary" icon="plus" onClick={() => setMaking(true)} data-tour="new-igloo">
      New igloo
    </Button>
  )

  return (
    <main className="page">
      <div className="dashboard__head">
        <h1>Dashboard</h1>
        {igloos && igloos.length > 0 && newButton}
      </div>
      <p className="visually-hidden" role="status">
        {said}
      </p>
      {!igloos ? (
        failed ? (
          <ErrorState title="Can’t load your igloos" onRetry={load}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <Skeleton label="Loading your igloos" />
        )
      ) : igloos.length === 0 ? (
        <EmptyState title="No igloos yet" action={newButton}>
          You’re signed in as {me.display_name}. An igloo is your own workspace, with your repositories and tools in it.
        </EmptyState>
      ) : (
        <ul className="igloos" aria-label="Your igloos" data-tour="igloo-cards">
          {igloos.map((i) => (
            <li key={i.id}>
              <IglooCard igloo={i} onChanged={changed} />
            </li>
          ))}
        </ul>
      )}
      {making && <NewIgloo taken={igloos?.map((i) => i.name) ?? []} onClose={() => setMaking(false)} onCreated={() => load()} />}
    </main>
  )
}

function IglooCard({ igloo, onChanged }: { igloo: Igloo; onChanged: (i: Igloo) => void }) {
  const [doing, setDoing] = useState<'start' | 'stop'>()
  const [problem, setProblem] = useState('')
  const [deleting, setDeleting] = useState(false)
  const can = actions(igloo.status)
  const size = sizeText(igloo.settings)

  const act = (what: 'start' | 'stop') => {
    setDoing(what)
    setProblem('')
    postJSON<Igloo>(`/api/igloos/${igloo.id}/${what}`).then(
      (i) => {
        setDoing(undefined)
        onChanged(i)
      },
      (e: ApiError) => {
        setDoing(undefined)
        setProblem(e.detail || `Unable to ${what} ${igloo.name}. Check your connection and try again.`)
      },
    )
  }

  return (
    <Card
      className="igloo"
      title={igloo.name}
      aside={<StatusBadge tone={statusTone(igloo.status)}>{statusLabel(igloo.status)}</StatusBadge>}
      data-tour="igloo-card"
    >
      {igloo.description && <p className="igloo__description">{igloo.description}</p>}
      <dl className="igloo__facts">
        <dt>Template</dt>
        <dd>
          {igloo.template_id} {igloo.template_version}
        </dd>
        <dt>Repositories</dt>
        <dd>{repoText(igloo.repos)}</dd>
        {size && (
          <>
            <dt>Size</dt>
            <dd>{size}</dd>
          </>
        )}
        <dt>Lifetime</dt>
        <dd title={`Made ${when(new Date(igloo.created_at))}`}>{lifetimeText(igloo.created_at, igloo.settings, new Date())}</dd>
      </dl>
      {(igloo.status_detail || igloo.error) && (
        <p className={igloo.error ? 'notice notice--error' : 'igloo__detail'}>{igloo.error || `${igloo.status_detail}…`}</p>
      )}
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
      <div className="igloo__actions">
        {can.start && (
          <Button variant="primary" icon="play" loading={doing === 'start'} onClick={() => act('start')} data-tour="igloo-start">
            Start
          </Button>
        )}
        {can.stop && (
          <Button icon="stop" loading={doing === 'stop'} onClick={() => act('stop')} data-tour="igloo-stop">
            Stop
          </Button>
        )}
        {can.remove && (
          <Button variant="ghost" onClick={() => setDeleting(true)} data-tour="igloo-delete">
            Delete
          </Button>
        )}
      </div>
      {deleting && (
        <DeleteIgloo
          igloo={igloo}
          onClose={() => setDeleting(false)}
          onDeleted={(i) => {
            setDeleting(false)
            onChanged(i) // deleting: the card goes when the next refresh no longer lists it
          }}
        />
      )}
    </Card>
  )
}

/** Deleting cannot be undone, so the person types the igloo's name (spec §12.6). */
function DeleteIgloo({ igloo, onClose, onDeleted }: { igloo: Igloo; onClose: () => void; onDeleted: (i: Igloo) => void }) {
  const [typed, setTyped] = useState('')
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const remove = () => {
    setSending(true)
    setProblem('')
    deleteJSON<Igloo>(`/api/igloos/${igloo.id}?confirm=${encodeURIComponent(typed)}`).then(onDeleted, (e: ApiError) => {
      setSending(false)
      setProblem(e.detail || 'Unable to delete it. Check your connection and try again.')
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Delete ${igloo.name}?`}
      footer={
        <>
          <Button onClick={onClose}>Keep it</Button>
          <Button variant="danger" loading={sending} disabled={typed !== igloo.name} onClick={remove} data-tour="igloo-delete-confirm">
            Delete igloo
          </Button>
        </>
      }
    >
      <p>Its container, disk and every save point are deleted. Work not pushed to a repository is lost, and this cannot be undone.</p>
      <TextField label={`Type ${igloo.name} to confirm`} value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" spellCheck={false} />
      {problem && (
        <p className="notice notice--error" role="alert">
          {problem}
        </p>
      )}
    </Dialog>
  )
}
