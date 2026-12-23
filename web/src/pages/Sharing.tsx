import { useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Card, Dialog, ErrorState, Skeleton, TextArea, TextField, Time } from '../components'
import { dateFormat } from '../time'
import { PersonPicker } from './PersonPicker'
import { problemsOf, type IglooShare, type IglooShares, type ShareDraft } from './sharedView'
import { useLoad } from './useLoad'

const shortTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** Who may look at the igloo's files, for its owner (spec §12.14). Absent when their policies let them share nothing. */
export function Sharing({ igloo, name }: { igloo: string; name: string }) {
  const loaded = useLoad(() => getJSON<IglooShares>(`/api/igloos/${igloo}/shares`))
  const [adding, setAdding] = useState(false)
  const [said, setSaid] = useState('')
  if (loaded.status === 'ready' && !loaded.data.allowed && loaded.data.shares.length === 0) return null
  return (
    <Card title="Sharing" className="igloo-page__sharing" data-tour="igloo-sharing">
      {loaded.status === 'loading' && <Skeleton label="Loading who this igloo is shared with" lines={3} />}
      {loaded.status === 'error' && (
        <ErrorState title="Can’t load who this igloo is shared with" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && (
        <>
          <p className="igloo-page__muted">
            {!loaded.data.allowed
              ? 'Your policies no longer let you share an igloo, so nobody can look at this one.'
              : loaded.data.shares.length === 0
                ? 'Only you can see this igloo’s files. Let someone look at them, read only, for a few days.'
                : 'These people can look at the files in the work folder, read only.'}
          </p>
          {loaded.data.shares.length > 0 && (
            <ul className="rows" aria-label="People this igloo is shared with">
              {loaded.data.shares.map((s) => (
                <Shared
                  key={s.id}
                  igloo={igloo}
                  share={s}
                  onEnded={() => {
                    setSaid(`${s.user_name} can no longer look at ${name}.`)
                    loaded.refresh()
                  }}
                />
              ))}
            </ul>
          )}
          {said && (
            <p className="notice" role="status">
              {said}
            </p>
          )}
          {loaded.data.allowed && (
            <div>
              <Button icon="plus" onClick={() => setAdding(true)} data-tour="igloo-share">
                Share
              </Button>
            </div>
          )}
          {adding && (
            <ShareDialog
              igloo={igloo}
              name={name}
              limits={loaded.data}
              onClose={() => setAdding(false)}
              onShared={(s) => {
                setAdding(false)
                setSaid(`Shared with ${s.user_name}, who has been told.`)
                loaded.refresh()
              }}
            />
          )}
        </>
      )}
    </Card>
  )
}

function Shared({ igloo, share: s, onEnded }: { igloo: string; share: IglooShare; onEnded: () => void }) {
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState('')
  const end = () => {
    setBusy(true)
    setFailed('')
    sendJSON('DELETE', `/api/igloos/${igloo}/shares/${s.id}`).then(onEnded, (e: unknown) => {
      setBusy(false)
      if (e instanceof ApiError && e.status === 404) onEnded() // it ended by itself
      else setFailed('Unable to stop sharing. Check your connection and try again.')
    })
  }
  return (
    <li className="rows__split">
      <div className="rows__grow">
        <div className="rows__title">{s.user_name}</div>
        <div className="rows__meta">
          <span>
            Ends <Time at={s.expires_at}>{`on ${shortTime(new Date(s.expires_at))}`}</Time>
          </span>
          <span>{s.last_viewed_at ? <>Last opened a file <Time at={s.last_viewed_at}>{`on ${shortTime(new Date(s.last_viewed_at))}`}</Time></> : 'Has not opened a file yet'}</span>
        </div>
        {failed && (
          <p className="notice notice--error" role="alert">
            {failed}
          </p>
        )}
      </div>
      <Button loading={busy} onClick={end} aria-label={`Stop sharing with ${s.user_name}`}>
        Stop sharing
      </Button>
    </li>
  )
}

function ShareDialog({ igloo, name, limits, onClose, onShared }: { igloo: string; name: string; limits: IglooShares; onClose: () => void; onShared: (s: IglooShare) => void }) {
  const [draft, setDraft] = useState<ShareDraft>({ user: '', days: String(limits.default_days), message: '' })
  const [problems, setProblems] = useState<Record<string, string | undefined>>({})
  const [busy, setBusy] = useState(false)
  const set = (change: Partial<ShareDraft>) => {
    setDraft({ ...draft, ...change })
    setProblems({})
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const wrong = problemsOf(draft, limits.max_days)
    setProblems(wrong)
    if (Object.keys(wrong).length > 0) return
    setBusy(true)
    sendJSON<IglooShare>('POST', `/api/igloos/${igloo}/shares`, { user_id: draft.user, days: Number(draft.days), message: draft.message.trim() }).then(onShared, (err: unknown) => {
      setBusy(false)
      const { detail, details } = err instanceof ApiError ? err : new ApiError(0)
      const field = typeof details.field === 'string' && ['user_id', 'days', 'message'].includes(details.field) ? details.field : 'form'
      setProblems({ [field]: detail || 'Unable to share the igloo. Check your connection and try again.' })
    })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Share ${name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="share-igloo" loading={busy}>
            Share
          </Button>
        </>
      }
    >
      <form id="share-igloo" className="quota-form" onSubmit={submit} noValidate data-tour="igloo-share-form">
        <p>They can look at the files in the work folder and the last commits. They can’t change, run or download anything. Files that usually hold secrets, such as .env files, stay hidden.</p>
        <PersonPicker
          value={draft.user}
          error={problems.user_id}
          onChange={(user) => set({ user })}
          placeholder="Name"
          find={(q) => getJSON<{ people: { id: string; name: string }[] }>(`/api/igloos/${igloo}/shares/people?q=${encodeURIComponent(q)}`).then((r) => r.people)}
        />
        {limits.scope === 'same_group' && <p className="igloo-page__muted">Your policies let you share with people in your own groups.</p>}
        <TextField label="Days" type="number" inputMode="numeric" min={1} max={limits.max_days} value={draft.days} error={problems.days} help={`Up to ${limits.max_days}. You can stop sharing at any time.`} onChange={(e) => set({ days: e.target.value })} />
        <TextArea label="Message (optional)" rows={3} maxLength={500} value={draft.message} error={problems.message} onChange={(e) => set({ message: e.target.value })} />
        {problems.form && (
          <p className="notice notice--error" role="alert">
            {problems.form}
          </p>
        )}
      </form>
    </Dialog>
  )
}
