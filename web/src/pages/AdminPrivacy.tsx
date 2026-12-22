import { Fragment, useEffect, useState } from 'react'
import { ApiError, getJSON, sendJSON, type AdminUser } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import { erasureText, periodText, purgeSummary, type Erasure, type ErasureCheck, type PurgeRun, type RetentionPeriod } from './privacyView'
import { CommandRequest } from './CommandRequest'
import { PersonalDataExport } from './PersonalDataExport'
import { useLoad } from './useLoad'
import { usersPath } from './userView'
import { timeZone } from '../time'

/** Admin → Privacy (spec §21.1): subject access exports, erasure, and the nightly purge's reports. */
export function AdminPrivacy() {
  const [person, setPerson] = useState<AdminUser>()
  const [erasing, setErasing] = useState<AdminUser>()
  const [changed, setChanged] = useState(0)
  const [exports, setExports] = useState(0)
  return (
    <main className="page">
      <h1>Privacy</h1>
      <p className="page__hint">Answer subject access and erasure requests, and check what the nightly purge removed. This is tooling, not legal advice.</p>
      <section aria-labelledby="person-heading" data-tour="privacy-person">
        <h2 id="person-heading">A person’s data</h2>
        <FindPerson chosen={person} onChoose={setPerson} />
        {person && (
          <div className="page__actions">
            <PersonalDataExport key={person.id} path={`/api/admin/users/${person.id}/personal-data`} onDone={() => setExports((n) => n + 1)} data-tour="privacy-export">
              Export personal data
            </PersonalDataExport>
            <Button variant="danger" onClick={() => setErasing(person)} data-tour="privacy-erase">
              Erase…
            </Button>
          </div>
        )}
        {person && <CommandRequest key={person.id} person={person} exports={exports} />}
      </section>
      <Erasures key={changed} />
      <Purges />
      {erasing && (
        <EraseDialog
          person={erasing}
          onClose={() => setErasing(undefined)}
          onDone={() => {
            setErasing(undefined)
            setPerson(undefined)
            setChanged((n) => n + 1)
          }}
        />
      )}
    </main>
  )
}

/** Search everyone, suspended people too: erasure requests often follow a departure. */
function FindPerson({ chosen, onChoose }: { chosen?: AdminUser; onChoose: (u: AdminUser) => void }) {
  const [q, setQ] = useState('')
  const [people, setPeople] = useState<AdminUser[]>()
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    if (!q.trim()) {
      setPeople(undefined)
      return
    }
    let current = true
    const timer = setTimeout(() => {
      getJSON<{ users: AdminUser[] }>(usersPath(q, '')).then(
        (found) => {
          if (!current) return
          setPeople(found.users)
          setFailed(false)
        },
        () => current && setFailed(true),
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [q])
  return (
    <>
      <TextField
        label="Find a person"
        type="search"
        placeholder="Name or sign-in name"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        autoComplete="off"
        spellCheck={false}
        maxLength={100}
        data-tour="privacy-search"
      />
      {failed && (
        <p className="notice notice--error" role="alert">
          Unable to search. Check your connection and try again.
        </p>
      )}
      {people && people.length === 0 && <p className="page__hint">Nobody matches “{q.trim()}”.</p>}
      {people && people.length > 0 && (
        <ul className="rows" aria-label="People found">
          {people.slice(0, 10).map((p) => (
            <li key={p.id}>
              <div className="rows__title">
                <span>{p.name}</span>
                {p.status === 'suspended' && <StatusBadge tone="neutral">Suspended</StatusBadge>}
                <Button variant={chosen?.id === p.id ? 'primary' : 'secondary'} aria-pressed={chosen?.id === p.id} onClick={() => onChoose(p)}>
                  {chosen?.id === p.id ? 'Chosen' : 'Choose'}
                </Button>
              </div>
              <div className="rows__meta">{p.accounts.map((a) => a.login).join(', ') || 'No sign-in accounts'}</div>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}

/** Lists blockers first; with none, one confirmed click suspends, deletes igloos and erases. */
function EraseDialog({ person, onClose, onDone }: { person: AdminUser; onClose: () => void; onDone: () => void }) {
  const check = useLoad(() => getJSON<ErasureCheck>(`/api/admin/users/${person.id}/erasure`))
  const [sure, setSure] = useState(false)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const [result, setResult] = useState<Erasure>()
  const erase = () => {
    setBusy(true)
    setFailed(undefined)
    sendJSON<Erasure>('POST', `/api/admin/users/${person.id}/erasure`).then(setResult, (error: unknown) => {
      setBusy(false)
      const e = error instanceof ApiError ? error : new ApiError(0)
      setFailed(e.code === 'blocked' ? 'Something now stops this erasure. Close this and look again.' : e.detail || 'Unable to erase. Check your connection and try again.')
    })
  }
  const blockers = check.status === 'ready' ? check.data.blockers : []
  const earlier = check.status === 'ready' ? check.data.erasure : undefined
  return (
    <Dialog
      open
      onClose={result ? onDone : onClose}
      title={`Erase ${person.name}`}
      footer={
        result ? (
          <Button variant="primary" onClick={onDone}>
            Done
          </Button>
        ) : (
          <>
            <Button onClick={onClose}>Cancel</Button>
            <Button variant="danger" loading={busy} disabled={!sure || blockers.length > 0 || check.status !== 'ready'} onClick={erase} data-tour="privacy-erase-submit">
              Erase
            </Button>
          </>
        )
      }
    >
      {check.status === 'loading' && <Skeleton label="Checking what stops the erasure" lines={3} />}
      {check.status === 'error' && (
        <ErrorState title="Unable to check" onRetry={check.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {result && (
        <p role="status" data-tour="privacy-erase-result">
          {erasureText(result)}. {result.finished_at ? 'The certificate of erasure is in the audit log.' : ''}
        </p>
      )}
      {!result && check.status === 'ready' && blockers.length > 0 && (
        <>
          <p>Deal with each of these first, then erase again:</p>
          <ul className="rows" data-tour="privacy-blockers">
            {blockers.map((b) => (
              <li key={b.code + (b.name ?? '')}>
                <div className="rows__title">{b.name || b.code.replaceAll('_', ' ')}</div>
                <div className="rows__meta">{b.message}</div>
              </li>
            ))}
          </ul>
        </>
      )}
      {!result && check.status === 'ready' && blockers.length === 0 && (
        <>
          {earlier && <p className="page__hint">{erasureText(earlier)}.</p>}
          <p>
            Iglu suspends {person.name}, deletes their igloos, then deletes their account and personal records and destroys their data key, so the audit
            log shows them as a former user. The audit log and usage counts are kept without their name. This cannot be undone.
          </p>
          <Checkbox label="I have checked this request and want to erase this person" checked={sure} onChange={(e) => setSure(e.target.checked)} />
        </>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}

function Erasures() {
  const loaded = useLoad(() => getJSON<{ erasures: Erasure[] }>('/api/admin/privacy/erasures'))
  return (
    <section aria-labelledby="erasures-heading" data-tour="privacy-erasures">
      <h2 id="erasures-heading">Erasures</h2>
      {loaded.status === 'loading' && <Skeleton label="Loading erasures" lines={3} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load erasures" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.erasures.length === 0 ? (
          <EmptyState title="No erasures yet">Erasure requests and their certificates appear here.</EmptyState>
        ) : (
          <ul className="rows">
            {loaded.data.erasures.map((e) => (
              <li key={e.user_id}>
                <div className="rows__title">
                  <span>Former user #{e.user_id.slice(0, 8)}</span>
                  <StatusBadge tone={e.finished_at ? 'info' : 'running'}>{e.finished_at ? 'Erased' : 'In progress'}</StatusBadge>
                </div>
                <div className="rows__meta">
                  Asked {new Date(e.requested_at).toLocaleString('en-GB', { timeZone: timeZone() })} · {erasureText(e)}
                </div>
              </li>
            ))}
          </ul>
        ))}
    </section>
  )
}

function Purges() {
  const loaded = useLoad(() => getJSON<{ runs: PurgeRun[]; retention: RetentionPeriod[] }>('/api/admin/privacy/purges'))
  return (
    <section aria-labelledby="purges-heading" data-tour="privacy-purges">
      <h2 id="purges-heading">Nightly purge</h2>
      <p className="settings__help">
        Each night Iglu deletes or pseudonymises data past these periods, skipping anything under legal hold. Change them in Settings → Privacy &amp;
        records.
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading purge reports" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load purge reports" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && (
        <>
          <dl className="facts">
            {loaded.data.retention.map((p) => (
              <Fragment key={p.key}>
                <dt>{p.label}</dt>
                <dd>{periodText(p)}</dd>
              </Fragment>
            ))}
          </dl>
          {loaded.data.runs.length === 0 ? (
            <EmptyState title="No purge has run yet">The first report appears after tonight’s run.</EmptyState>
          ) : (
            <ul className="rows" aria-label="Purge reports">
              {loaded.data.runs.map((r) => (
                <li key={r.day}>
                  <div className="rows__title">
                    <span>{r.day}</span>
                    <StatusBadge tone={r.finished_at ? 'info' : 'running'}>{r.finished_at ? 'Done' : 'Running'}</StatusBadge>
                  </div>
                  <div className="rows__meta">{purgeSummary(r.report)}</div>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  )
}
