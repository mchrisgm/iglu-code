import { useId, useState } from 'react'
import { Link, useLocation, useNavigate, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me } from '../api/client'
import { Button, EmptyState, ErrorState, Skeleton, TextField } from '../components'
import { idFrom } from './egressSetView'
import { durationText, keptPattern, patternDraft, rateText, tryPattern, type DLPPattern, type DownloadGroupStats, type PatternDraft } from './downloadsView'
import { ObjectTabs } from './History'
import { stepUp } from './roleDraft'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import './downloads.css'
import './shell.css'
import { dateFormat } from '../time'

const manage = 'catalog.dlp.manage'
const path = '/api/admin/dlp-patterns'
const day = dateFormat({ dateStyle: 'medium' }).format
const back = (
  <Link to="/admin/downloads" className="page__back">
    Downloads
  </Link>
)

/** Admin → Downloads: how download approval is going per group (spec §16.3), and the DLP pattern library (§16.1). */
export function AdminDownloads() {
  const me = useOutletContext<Me>()
  return (
    <main className="page downloads">
      <h1>Downloads</h1>
      <p className="page__hint">Policies set whether files may leave igloos, who approves and what is scanned. Here: how requests are going, and the firm’s own patterns the scan can look for.</p>
      {me.permissions.includes('igloos.read_all') && <Report />}
      <Patterns canEdit={me.permissions.includes(manage)} />
    </main>
  )
}

function Report() {
  const loaded = useLoad(() => getJSON<{ since: string; rows: DownloadGroupStats[] }>('/api/admin/downloads/report'))
  return (
    <section aria-labelledby="dl-report" className="downloads__section" data-tour="downloads-report">
      <h2 id="dl-report">Requests by group{loaded.status === 'ready' && `, since ${day(new Date(loaded.data.since))}`}</h2>
      {loaded.status === 'loading' && <Skeleton label="Loading the report" lines={4} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the report" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.rows.length === 0 ? (
          <EmptyState title="No download requests">No one asked to download files in the last 90 days, in the groups your role reaches.</EmptyState>
        ) : (
          <div className="table-scroll" tabIndex={0} role="region" aria-label="Requests by group">
            <table className="downloads__table">
              <caption className="visually-hidden">Download requests per group in the last 90 days</caption>
              <thead>
                <tr>
                  <th scope="col">Group</th>
                  <th scope="col" className="num">
                    Requests
                  </th>
                  <th scope="col" className="num">
                    Approved
                  </th>
                  <th scope="col" className="num">
                    Rejected
                  </th>
                  <th scope="col" className="num">
                    Expired
                  </th>
                  <th scope="col" className="num">
                    Approval rate
                  </th>
                  <th scope="col" className="num">
                    Median time to approve
                  </th>
                </tr>
              </thead>
              <tbody>
                {loaded.data.rows.map((r) => (
                  <tr key={r.group_id ?? 'none'}>
                    <td>{r.group_id ? r.group_name : 'No group (firm default)'}</td>
                    <td className="num">{r.requests}</td>
                    <td className="num">
                      {r.approved}
                      {r.auto_approved > 0 && <span className="settings__help"> ({r.auto_approved} by the rules)</span>}
                    </td>
                    <td className="num">{r.rejected}</td>
                    <td className="num">{r.expired}</td>
                    <td className="num">{rateText(r)}</td>
                    <td className="num">{r.median_approval_seconds > 0 ? durationText(r.median_approval_seconds) : '–'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ))}
    </section>
  )
}

function Patterns({ canEdit }: { canEdit: boolean }) {
  const loaded = useLoad(() => getJSON<{ patterns: DLPPattern[] }>(path))
  return (
    <section aria-labelledby="dl-patterns" className="downloads__section" data-tour="dlp-patterns">
      <div className="page__section-header">
        <h2 id="dl-patterns">DLP pattern library</h2>
        {canEdit && (
          <Link to="/admin/downloads/patterns/new" className="btn btn--primary" data-tour="dlp-pattern-new">
            New pattern
          </Link>
        )}
      </div>
      <p className="settings__help">
        Named regular expressions the download scan runs on text files when a policy sets the scan to secrets and patterns and names them. Matches are shown to approvers masked.
      </p>
      {loaded.status === 'loading' && <Skeleton label="Loading the DLP pattern library" lines={4} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to the DLP pattern library">Reading it needs the policies.read permission.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the DLP pattern library" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.patterns.length === 0 ? (
          <EmptyState title="No DLP patterns">Add the firm’s own identifiers, such as client ids, so the scan can find them.</EmptyState>
        ) : (
          <ul className="rows" aria-label="DLP patterns">
            {loaded.data.patterns.map((p) => (
              <li key={p.id}>
                <div className="rows__title">
                  <Link to={`/admin/downloads/patterns/${p.id}`}>{p.name}</Link>
                  <span className="rows__source">{p.id}</span>
                </div>
                {p.description && <p className="settings__help">{p.description}</p>}
                <p className="rows__meta">
                  <code>{p.regex}</code>
                </p>
              </li>
            ))}
          </ul>
        ))}
    </section>
  )
}

/** Admin → Downloads → one DLP pattern, or a new one. */
export function DLPPatternPage() {
  const { id = 'new' } = useParams()
  return <PatternView key={id} id={id} />
}

function PatternView({ id }: { id: string }) {
  const loaded = useLoad(() => (id === 'new' ? Promise.resolve(undefined) : getJSON<DLPPattern>(`${path}/${encodeURIComponent(id)}`)))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the DLP pattern" lines={6} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such DLP pattern">Check the address.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the DLP pattern" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <PatternEditor pattern={loaded.data} onSaved={loaded.retry} />
}

function PatternEditor({ pattern, onSaved }: { pattern?: DLPPattern; onSaved: () => void }) {
  const me = useOutletContext<Me>()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const sampleId = useId()
  const [kept] = useState(() => keptPattern(stepUp.take(sessionStorage, pathname)))
  const [draft, setDraft] = useState<PatternDraft | undefined>(() => kept ?? (pattern ? undefined : patternDraft()))
  const [idTouched, setIdTouched] = useState(false)
  const [sample, setSample] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [askSignIn, setAskSignIn] = useState(false)
  const canEdit = me.permissions.includes(manage)
  const save = () => {
    if (!draft) return
    setSaving(true)
    setError(undefined)
    const body = { name: draft.name, description: draft.description, regex: draft.regex }
    const request = pattern
      ? sendJSON<DLPPattern>('PATCH', `${path}/${encodeURIComponent(pattern.id)}`, { ...body, version: pattern.version })
      : sendJSON<DLPPattern>('POST', path, { ...body, id: draft.id })
    request.then(
      (saved) => {
        setSaving(false)
        if (!pattern) return navigate(`/admin/downloads/patterns/${saved.id}`, { replace: true })
        setDraft(undefined)
        onSaved()
      },
      (e: unknown) => {
        setSaving(false)
        const failure = e instanceof ApiError ? e : new ApiError(0)
        if (failure.code === 'step_up_required') setAskSignIn(true)
        else {
          if (failure.code === 'change_proposed') setDraft(undefined)
          setError(failure)
        }
      },
    )
  }
  const field = typeof error?.details.field === 'string' ? error.details.field : ''
  const edit = (patch: Partial<PatternDraft>) => {
    if (draft) setDraft({ ...draft, ...patch })
    if (field) setError(undefined)
  }
  const failed = (name: string) => (field === name ? error?.detail : undefined)
  const tried = draft && sample ? tryPattern(draft.regex, sample) : undefined
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{pattern ? pattern.name : 'New DLP pattern'}</h1>
        {pattern && !draft && canEdit && (
          <Button variant="primary" onClick={() => setDraft(patternDraft(pattern))} data-tour="dlp-pattern-edit">
            Edit
          </Button>
        )}
      </div>
      {pattern && <ObjectTabs kind="dlp_pattern" id={pattern.id} current="details" />}
      {kept && <p className="notice" role="status">You’re signed in again. Your changes are back: check them and save.</p>}
      {error?.code === 'change_proposed' && (
        <p className="notice" role="status">
          Sent for approval. It applies when a second person approves it. <Link to="/admin/changes">See change requests</Link>
        </p>
      )}
      {draft ? (
        <div className="page__form" data-tour="dlp-pattern-form">
          <TextField
            label="Name"
            value={draft.name}
            maxLength={100}
            onChange={(e) => edit({ name: e.target.value, id: pattern || idTouched ? draft.id : idFrom(e.target.value) })}
            error={failed('name')}
            required
          />
          {!pattern && (
            <TextField
              label="ID"
              value={draft.id}
              maxLength={64}
              spellCheck={false}
              help="Policies name the pattern by it. It can’t be changed later."
              onChange={(e) => {
                setIdTouched(true)
                edit({ id: e.target.value })
              }}
              error={failed('id')}
              required
            />
          )}
          <TextField label="Description" value={draft.description} maxLength={500} help="Optional. Say what it finds." onChange={(e) => edit({ description: e.target.value })} error={failed('description')} />
          <TextField
            label="Regular expression"
            value={draft.regex}
            maxLength={2000}
            spellCheck={false}
            className="field--mono"
            help="Go (RE2) syntax, which never backtracks, so no expression can slow a scan down. Use \b for word edges."
            onChange={(e) => edit({ regex: e.target.value })}
            error={failed('regex')}
            required
          />
          <div className="field">
            <label className="field__label" htmlFor={sampleId}>
              Try it on a line
            </label>
            <input id={sampleId} className="field__input" value={sample} spellCheck={false} onChange={(e) => setSample(e.target.value)} aria-describedby={`${sampleId}-result`} />
            <p id={`${sampleId}-result`} className="field__help" aria-live="polite">
              {!sample ? 'Paste a line that should match. Checked in your browser, which reads most RE2 expressions the same way.' : tried === undefined ? 'Your browser can’t read this expression; saving checks it for real.' : tried ? 'Matches.' : 'No match.'}
            </p>
          </div>
        </div>
      ) : (
        pattern && (
          <>
            {pattern.description && <p className="page__hint">{pattern.description}</p>}
            <p className="rows__meta">
              <span className="rows__source">{pattern.id}</span>
              <span>Version {pattern.version}</span>
            </p>
            <figure className="filepreview">
              <pre tabIndex={0} aria-label="The regular expression">
                {pattern.regex}
              </pre>
            </figure>
          </>
        )
      )}
      {error && !field && error.code !== 'change_proposed' && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save. Check your connection and try again.'}
        </p>
      )}
      {draft && (
        <div className="savebar" role="region" aria-label="Unsaved DLP pattern">
          <span>{pattern ? 'Unsaved changes' : 'New pattern, not saved'}</span>
          <Button onClick={() => (pattern ? (setDraft(undefined), setError(undefined)) : navigate('/admin/downloads'))}>{pattern ? 'Discard' : 'Cancel'}</Button>
          <Button variant="primary" loading={saving} onClick={save} data-tour="dlp-pattern-save">
            {pattern ? 'Save pattern' : 'Create pattern'}
          </Button>
        </div>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} draft={draft} />
    </main>
  )
}
