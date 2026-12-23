import { useEffect, useId, useState } from 'react'
import { Link, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, ButtonLink, Checkbox, EmptyState, ErrorState, Skeleton, StatusBadge, Time } from '../components'
import { bytesText } from './iglooPageView'
import { exportText, filesText, linkReady, maxFiles, statusNames, statusTone, toggled, within, type DownloadExport, type DownloadPreview, type DownloadRequest, type ManifestFile } from './downloadsView'
import { Ticket } from './Ticket'
import { useLoad } from './useLoad'
import './dashboard.css'
import './downloads.css'
import { dateFormat } from '../time'

type Folder = components['schemas']['IglooFolder']
type Blocked = { file: string; reason: string }

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** Reads the requests again while one of them is being packed (spec §25.3). */
function usePacking(requests: DownloadRequest[], refresh: () => void) {
  const packing = requests.some((r) => r.status === 'preparing')
  useEffect(() => {
    if (!packing) return
    const timer = setInterval(refresh, 2000)
    return () => clearInterval(timer)
  }, [packing])
}

const failure = (e: unknown) => (e instanceof ApiError && e.detail) || 'Check your connection and try again.'

/**
 * The igloo page's Downloads tab (spec §16.2): the only way files leave an
 * igloo whose downloads need approval. Browse the work folder, choose up to
 * 20 files, say why, and ask.
 */
export function DownloadsTab({ iglooId, running, level }: { iglooId: string; running: boolean; level: string }) {
  const mine = useLoad(() => getJSON<{ requests: DownloadRequest[] }>('/api/downloads'))
  usePacking(mine.status === 'ready' ? mine.data.requests : [], mine.refresh)
  if (level === 'off') {
    return <EmptyState title="Downloads are off for this igloo">Your policies don’t let files leave this igloo. Ask your admin if you need a file out.</EmptyState>
  }
  const here = mine.status === 'ready' ? mine.data.requests.filter((r) => r.igloo_id === iglooId) : []
  return (
    <div className="downloads" data-tour="igloo-downloads">
      <p className="page__hint">
        {level === 'approval'
          ? 'Files leave this igloo only through here, after an approver agrees. Choose up to 20 files from the work folder and say why you need them.'
          : 'Choose up to 20 files from the work folder. Blocked file types and very large files can’t leave; anything that looks like a secret is noted.'}
      </p>
      {running ? (
        <Ask iglooId={iglooId} level={level} onAsked={mine.retry} />
      ) : (
        <p className="notice" data-tour="downloads-not-running">
          Start the igloo to choose files. Your requests stay below.
        </p>
      )}
      <section aria-labelledby="downloads-mine" className="downloads__section">
        <div className="page__section-header">
          <h2 id="downloads-mine">Your requests from this igloo</h2>
          <Link to="/downloads" data-tour="downloads-all-link">
            All your downloads
          </Link>
        </div>
        {mine.status === 'loading' && <Skeleton label="Loading your requests" lines={3} />}
        {mine.status === 'error' && (
          <ErrorState title="Unable to load your requests" onRetry={mine.retry}>
            {failure(mine.error)}
          </ErrorState>
        )}
        {mine.status === 'ready' && (here.length === 0 ? <p className="igloo-page__muted">None yet.</p> : <Requests requests={here} />)}
      </section>
    </div>
  )
}

function Ask({ iglooId, level, onAsked }: { iglooId: string; level: string; onAsked: () => void }) {
  const reasonId = useId()
  const [folder, setFolder] = useState('.')
  const [chosen, setChosen] = useState<string[]>([])
  const [reason, setReason] = useState('')
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<ApiError>()
  const [done, setDone] = useState<DownloadRequest>()
  const parts = folder === '.' ? [] : folder.split('/')
  const ask = () => {
    setSending(true)
    setError(undefined)
    setDone(undefined)
    sendJSON<DownloadRequest>('POST', `/api/igloos/${iglooId}/downloads`, { paths: chosen, justification: reason }).then(
      (r) => {
        setSending(false)
        setDone(r)
        setChosen([])
        setReason('')
        onAsked()
      },
      (e: unknown) => {
        setSending(false)
        setError(e instanceof ApiError ? e : new ApiError(0))
      },
    )
  }
  const blocked = Array.isArray(error?.details.blocked) ? (error.details.blocked as Blocked[]) : []
  const reasonError = error?.details.field === 'justification' ? error.detail : undefined
  return (
    <section aria-labelledby="downloads-choose" className="downloads__section" data-tour="downloads-choose">
      <h2 id="downloads-choose">Choose files</h2>
      <nav aria-label="Folder" className="downloads__crumbs">
        <Button variant="ghost" onClick={() => setFolder('.')} aria-current={parts.length === 0 ? 'location' : undefined}>
          work
        </Button>
        {parts.map((p, i) => (
          <Button key={i} variant="ghost" onClick={() => setFolder(parts.slice(0, i + 1).join('/'))} aria-current={i === parts.length - 1 ? 'location' : undefined}>
            {p}
          </Button>
        ))}
      </nav>
      <Listing key={folder} iglooId={iglooId} folder={folder} chosen={chosen} onOpen={setFolder} onChoose={(p, on) => setChosen(toggled(chosen, p, on))} />
      <p className="downloads__chosen" aria-live="polite">
        {chosen.length === 0 ? 'No files chosen.' : `${chosen.length} of ${maxFiles} files chosen: ${chosen.join(', ')}`}
        {chosen.length > 0 && (
          <Button variant="ghost" onClick={() => setChosen([])}>
            Clear
          </Button>
        )}
      </p>
      <div className="field">
        <label className="field__label" htmlFor={reasonId}>
          {level === 'approval' ? 'Why you need them' : 'Why you need them (optional)'}
        </label>
        <textarea
          id={reasonId}
          className="field__input field__input--area"
          rows={3}
          maxLength={2000}
          value={reason}
          aria-invalid={reasonError ? true : undefined}
          aria-describedby={reasonError ? `${reasonId}-error` : undefined}
          onChange={(e) => setReason(e.target.value)}
          data-tour="downloads-reason"
        />
        {reasonError && (
          <p id={`${reasonId}-error`} className="field__error" role="alert">
            {reasonError}
          </p>
        )}
      </div>
      <Button variant="primary" loading={sending} disabled={chosen.length === 0} onClick={ask} data-tour="downloads-ask">
        {level === 'approval' ? 'Ask to download' : 'Check and download'}
      </Button>
      {done && <Asked request={done} />}
      {error && !reasonError && (
        <div className="notice notice--error" role="alert">
          <p>{error.detail || 'Unable to ask. Check your connection and try again.'}</p>
          {blocked.length > 1 && (
            <ul>
              {blocked.map((b) => (
                <li key={b.file + b.reason}>
                  <code>{b.file}</code>: {b.reason}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </section>
  )
}

function Asked({ request }: { request: DownloadRequest }) {
  if (request.status === 'approved') {
    return (
      <p className="notice" role="status">
        Ready. {request.findings.length > 0 && `Iglu noted ${request.findings.length} possible secret(s); check before you share the files. `}
        <a href={`/api/downloads/${request.id}/file`} download data-tour="downloads-ready-link">
          Download now
        </a>
      </p>
    )
  }
  return (
    <p className="notice" role="status">
      Sent to your approvers. You’ll get a notice when they decide{request.approvals_needed > 1 ? '; two of them need to approve' : ''}.
    </p>
  )
}

function Listing({ iglooId, folder, chosen, onOpen, onChoose }: { iglooId: string; folder: string; chosen: string[]; onOpen: (p: string) => void; onChoose: (p: string, on: boolean) => void }) {
  const loaded = useLoad(() => getJSON<Folder>(`/api/igloos/${iglooId}/downloads/files?path=${encodeURIComponent(folder)}`))
  if (loaded.status === 'loading') return <Skeleton label="Reading the folder" lines={5} />
  if (loaded.status === 'error')
    return (
      <ErrorState title="Unable to read the folder" onRetry={loaded.retry}>
        {failure(loaded.error)}
      </ErrorState>
    )
  if (loaded.data.entries.length === 0) return <p className="notice">This folder is empty.</p>
  const full = chosen.length >= maxFiles
  return (
    <>
      <ul className="rows downloads__files" aria-label={`Contents of ${folder === '.' ? 'the work folder' : folder}`} data-tour="downloads-files">
        {loaded.data.entries.map((e) => {
          const p = within(folder, e.name)
          return (
            <li key={e.name}>
              {e.kind === 'dir' ? (
                <Button variant="ghost" onClick={() => onOpen(p)}>{p === '@drives' ? 'Network drives/' : `${e.name}/`}</Button>
              ) : e.kind === 'file' ? (
                <Checkbox
                  label={e.name}
                  note={bytesText(e.size)}
                  checked={chosen.includes(p)}
                  disabled={full && !chosen.includes(p)}
                  onChange={(ev) => onChoose(p, ev.target.checked)}
                />
              ) : (
                <span className="igloo-page__muted">
                  {e.name} ({e.kind === 'link' ? 'a link, which can’t be downloaded' : 'not a file'})
                </span>
              )}
            </li>
          )
        })}
      </ul>
      {loaded.data.truncated && <p className="notice">Only the first 2,000 entries are shown.</p>}
    </>
  )
}

/** A person's requests, newest first, with the link while it works. */
function Requests({ requests, withIgloo }: { requests: DownloadRequest[]; withIgloo?: boolean }) {
  const now = new Date()
  return (
    <ul className="rows" aria-label="Download requests" data-tour="downloads-requests">
      {requests.map((r) => (
        <li key={r.id} className="rows__split">
          <div className="rows__grow">
            <div className="rows__title">
              <span>{filesText(r)}</span>
              <StatusBadge tone={statusTone(r.status)}>{statusNames[r.status]}</StatusBadge>
              {r.auto_approved && <span className="rows__source">approved by the rules</span>}
            </div>
            <div className="rows__meta">
              {withIgloo && r.kind === 'files' && <span>From {r.igloo_name}</span>}
              {r.status === 'preparing' ? <span>{bytesText(r.total_bytes)} packed so far</span> : r.status !== 'failed' && <span>{bytesText(r.total_bytes)}</span>}
              {r.export && r.status !== 'preparing' && r.status !== 'failed' && <span>{exportText(r.export)}</span>}
              <span>
                Asked <Time at={r.created_at}>{when(new Date(r.created_at))}</Time>
              </span>
              {r.status === 'approved' && r.link_expires_at && linkReady(r, now) && (
                <span>
                  Link works until <Time at={r.link_expires_at}>{when(new Date(r.link_expires_at))}</Time>, {r.uses_left === 1 ? 'once' : `${r.uses_left} times`}
                </span>
              )}
              {r.findings.length > 0 && <span>{r.findings.length} possible secret(s) noted</span>}
            </div>
            {r.export?.problem && <p className="settings__help">{r.export.problem}</p>}
            {r.export && r.export.left_out > 0 && <LeftOut made={r.export} />}
            <Ticket ticket={r.ticket} />
          </div>
          {linkReady(r, now) && (
            <ButtonLink href={`/api/downloads/${r.id}/file`} download variant="primary">
              Download
            </ButtonLink>
          )}
        </li>
      ))}
    </ul>
  )
}

/** The files that Iglu kept out of an export, and why. */
function LeftOut({ made }: { made: DownloadExport }) {
  const more = made.left_out - made.left_out_first.length
  return (
    <details data-tour="downloads-left-out">
      <summary>{made.left_out === 1 ? '1 file was left out' : `${made.left_out.toLocaleString('en')} files were left out`}</summary>
      <ul className="finish__repos">
        {made.left_out_first.map((f) => (
          <li key={f.path}>
            <code>{f.path}</code>: {f.left_out}
          </li>
        ))}
        {more > 0 && <li>{more.toLocaleString('en')} more</li>}
      </ul>
    </details>
  )
}

/** My downloads: every request a person made, from any igloo. */
export function MyDownloads() {
  const loaded = useLoad(() => getJSON<{ requests: DownloadRequest[] }>('/api/downloads'))
  usePacking(loaded.status === 'ready' ? loaded.data.requests : [], loaded.refresh)
  return (
    <main className="page">
      <h1>Downloads</h1>
      <p className="page__hint">Files you asked to take out of igloos. Ask for some on an igloo’s Downloads tab, or for its whole work folder with Export. A link works for a short time and a set number of times, and only while you’re signed in.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading your downloads" lines={5} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load your downloads" onRetry={loaded.retry}>
          {failure(loaded.error)}
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.requests.length === 0 ? (
          <EmptyState title="No downloads yet">Open one of your igloos and choose files on its Downloads tab.</EmptyState>
        ) : (
          <Requests requests={loaded.data.requests} withIgloo />
        ))}
    </main>
  )
}

/** My approvals for downloads: what this person may decide, waiting first. */
export function DownloadApprovals() {
  const loaded = useLoad(() => getJSON<{ requests: DownloadRequest[] }>('/api/approvals/downloads'))
  return (
    <main className="page">
      <Link to="/approvals" className="page__back">
        My approvals
      </Link>
      <h1>Download approvals</h1>
      <p className="page__hint">People ask here to take files or the whole work folder out of their igloos, to publish them as a site, or to duplicate an igloo. Look at what is asked and why, then approve or reject. You can’t decide your own.</p>
      {loaded.status === 'loading' && <Skeleton label="Loading download approvals" lines={5} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load download approvals" onRetry={loaded.retry}>
          {failure(loaded.error)}
        </ErrorState>
      )}
      {loaded.status === 'ready' &&
        (loaded.data.requests.length === 0 ? (
          <EmptyState title="Nothing to decide">When someone you approve for asks to download files, their request appears here.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Download requests to decide" data-tour="download-approvals">
            {loaded.data.requests.map((r) => (
              <li key={r.id}>
                <div className="rows__title">
                  <Link to={`/approvals/downloads/${r.id}`}>
                    {r.requester_name}: {filesText(r)}
                  </Link>
                  <StatusBadge tone={statusTone(r.status)}>{statusNames[r.status]}</StatusBadge>
                  {r.decided_by_me && r.status === 'pending' && <span className="rows__source">you approved; waiting for a second approver</span>}
                </div>
                <div className="rows__meta">
                  {r.kind !== 'duplicate' && (
                    <>
                      {r.kind === 'files' && <span>From {r.igloo_name}</span>}
                      <span>{bytesText(r.total_bytes)}</span>
                    </>
                  )}
                  {r.findings.length > 0 && <span className="downloads__warn">{r.findings.length} possible secret(s)</span>}
                  <span>
                    Asked <Time at={r.created_at}>{when(new Date(r.created_at))}</Time>
                  </span>
                </div>
                <Ticket ticket={r.ticket} />
              </li>
            ))}
          </ul>
        ))}
    </main>
  )
}

/** One download request for an approver: everything step 6 of spec §16.2 shows, and the decision. */
export function DownloadApprovalPage() {
  const { id = '' } = useParams()
  const loaded = useLoad(() => getJSON<DownloadRequest>(`/api/downloads/${id}`))
  const back = (
    <Link to="/approvals/downloads" className="page__back">
      All download approvals
    </Link>
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the request" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such download request">It may not be yours to decide. Check the address.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the request" onRetry={loaded.retry}>
            {failure(loaded.error)}
          </ErrorState>
        )}
      </main>
    )
  }
  const r = loaded.data
  const copies = r.kind === 'duplicate'
  return (
    <main className="page downloads">
      {back}
      <div className="page__section-header">
        <h1>
          {r.requester_name} asks {copies ? `to duplicate ${r.igloo_name}` : r.export ? `to export the work folder of ${r.igloo_name}` : r.site ? `to publish ${r.site.name}` : `for ${r.file_count === 1 ? '1 file' : `${r.file_count} files`}`}
        </h1>
        <StatusBadge tone={statusTone(r.status)}>{statusNames[r.status]}</StatusBadge>
      </div>
      <p className="rows__meta">
        {!copies && (
          <>
            <span>From {r.igloo_name}</span>
            <span>{bytesText(r.total_bytes)}</span>
          </>
        )}
        <span>
          Asked <Time at={r.created_at}>{when(new Date(r.created_at))}</Time>
        </span>
        {r.status === 'pending' && (
          <span>
            Expires <Time at={r.expires_at}>{when(new Date(r.expires_at))}</Time>
          </span>
        )}
        {r.approvals_needed > 1 && <span>Two approvers needed</span>}
      </p>
      <Ticket ticket={r.ticket} />
      {r.site && r.status === 'pending' && (
        <p className="notice" data-tour="download-site">
          Approving puts {r.file_count === 1 ? 'this file' : `these ${r.file_count} files`} online at once as the site {r.site.name}. {r.site.summary}
        </p>
      )}
      {copies && r.status === 'pending' && (
        <p className="notice" data-tour="download-duplicate">
          Approving lets {r.requester_name} make one copy of this igloo within 7 days. The copy has all its files and stays {r.requester_name}’s. It gets no data sources unless their access allows them, and it counts against their limits.
        </p>
      )}
      <section aria-labelledby="dl-why" className="downloads__section">
        <h2 id="dl-why">Why</h2>
        <p className="downloads__why">{r.justification || 'No reason given.'}</p>
      </section>
      {r.export ? <Manifest id={r.id} made={r.export} /> : !copies && <Files request={r} />}
      {!copies && <section aria-labelledby="dl-checks" className="downloads__section" data-tour="download-findings">
        <h2 id="dl-checks">What the checks found</h2>
        {r.findings.length === 0 ? (
          <p className="igloo-page__muted">Nothing that looks like a secret or a firm pattern.</p>
        ) : (
          <div className="table-scroll" tabIndex={0} role="region" aria-label="Possible secrets">
            <table className="downloads__table">
              <caption className="visually-hidden">Possible secrets, with the matched text masked</caption>
              <thead>
                <tr>
                  <th scope="col">File</th>
                  <th scope="col">Rule</th>
                  <th scope="col" className="num">
                    Line
                  </th>
                  <th scope="col">Match</th>
                </tr>
              </thead>
              <tbody>
                {r.findings.map((f, i) => (
                  <tr key={i}>
                    <td>
                      <code>{f.file}</code>
                    </td>
                    <td>{f.rule}</td>
                    <td className="num">{f.line}</td>
                    <td>
                      <code>{f.masked}</code>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {r.findings.length >= 500 && <p className="downloads__warn">These are the first 500. There may be more.</p>}
          </div>
        )}
      </section>}
      {r.decisions && r.decisions.length > 0 && (
        <section aria-labelledby="dl-decisions" className="downloads__section">
          <h2 id="dl-decisions">Decisions</h2>
          <ul className="rows">
            {r.decisions.map((d, i) => (
              <li key={i}>
                <div className="rows__title">
                  {d.approver_name} {d.approve ? 'approved' : 'rejected'}
                  <span className="rows__source">
                    <Time at={d.decided_at}>{when(new Date(d.decided_at))}</Time>
                  </span>
                </div>
                {d.comment && <p className="settings__help">{d.comment}</p>}
              </li>
            ))}
          </ul>
        </section>
      )}
      {r.status === 'pending' && !r.ticket?.decides && <DecisionForm id={r.id} onDone={loaded.retry} />}
    </main>
  )
}

/** What an export holds, instead of a preview (spec §25.3). */
function Manifest({ id, made }: { id: string; made: DownloadExport }) {
  const [leftOut, setLeftOut] = useState(false)
  return (
    <section aria-labelledby="dl-files" className="downloads__section" data-tour="download-manifest">
      <h2 id="dl-files">Files</h2>
      <p>
        {exportText(made)}. Unpacked they take {bytesText(made.bytes)}.
      </p>
      {made.left_out > 0 && (
        <Checkbox
          label="Show only what was left out"
          note={made.left_out === 1 ? 'Iglu left 1 file out of the export.' : `Iglu left ${made.left_out.toLocaleString('en')} files out of the export.`}
          checked={leftOut}
          onChange={(e) => setLeftOut(e.target.checked)}
        />
      )}
      <ManifestFiles key={String(leftOut)} id={id} leftOut={leftOut} />
    </section>
  )
}

function ManifestFiles({ id, leftOut }: { id: string; leftOut: boolean }) {
  const [files, setFiles] = useState<ManifestFile[]>([])
  const [next, setNext] = useState<number>()
  const [state, setState] = useState<'loading' | 'ready' | ApiError>('loading')
  const load = (after = 0) => {
    setState('loading')
    getJSON<{ files: ManifestFile[]; next?: number }>(`/api/downloads/${id}/manifest?after=${after}${leftOut ? '&left_out=true' : ''}`).then(
      (page) => {
        setFiles((before) => (after === 0 ? page.files : [...before, ...page.files]))
        setNext(page.next)
        setState('ready')
      },
      (e: unknown) => setState(e instanceof ApiError ? e : new ApiError(0)),
    )
  }
  useEffect(() => load(), [])
  if (state instanceof ApiError)
    return state.status === 410 ? (
      <p className="igloo-page__muted">{state.detail}</p>
    ) : (
      <ErrorState title="Unable to load the list of files" onRetry={() => load(files.length > 0 ? next : 0)}>
        {failure(state)}
      </ErrorState>
    )
  if (state === 'loading' && files.length === 0) return <Skeleton label="Loading the list of files" lines={6} />
  return (
    <>
      <div className="table-scroll downloads__files" tabIndex={0} role="region" aria-label="Files in the export">
        <table className="downloads__table">
          <caption className="visually-hidden">The files, their sizes, SHA-256 hashes, where links point and what was left out</caption>
          <thead>
            <tr>
              <th scope="col">Path</th>
              <th scope="col" className="num">
                Size
              </th>
              <th scope="col">SHA-256</th>
            </tr>
          </thead>
          <tbody>
            {files.map((f) => (
              <tr key={f.path}>
                <td>
                  <code>{f.path}</code>
                </td>
                <td className="num">{bytesText(f.size)}</td>
                <td className="downloads__hash">
                  {f.link !== undefined ? (
                    <>
                      Link to <code>{f.link}</code>
                    </>
                  ) : f.sha256 ? (
                    <code title={f.sha256}>{f.sha256.slice(0, 16)}…</code>
                  ) : (
                    <span className="downloads__warn">Left out: {f.left_out}</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {next !== undefined && (
        <Button variant="ghost" loading={state === 'loading'} onClick={() => load(next)} data-tour="download-manifest-more">
          Show more files
        </Button>
      )}
    </>
  )
}

function Files({ request }: { request: DownloadRequest }) {
  const [open, setOpen] = useState(0)
  // A site may hold 5,000 files.
  const [all, setAll] = useState(false)
  return (
    <section aria-labelledby="dl-files" className="downloads__section" data-tour="download-files">
      <h2 id="dl-files">Files</h2>
      <div className="table-scroll" tabIndex={0} role="region" aria-label="Files asked for">
        <table className="downloads__table">
          <caption className="visually-hidden">The files, their sizes, types and SHA-256 hashes</caption>
          <thead>
            <tr>
              <th scope="col">Path</th>
              <th scope="col" className="num">
                Size
              </th>
              <th scope="col">Type</th>
              <th scope="col">SHA-256</th>
              <th scope="col">
                <span className="visually-hidden">Preview</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {(all ? request.files : request.files.slice(0, 100)).map((f, i) => (
              <tr key={f.path}>
                <td>
                  <code>{f.path}</code>
                </td>
                <td className="num">{bytesText(f.size)}</td>
                <td>{f.mime.split(';')[0]}</td>
                <td className="downloads__hash">
                  <code title={f.sha256}>{f.sha256.slice(0, 16)}…</code>
                </td>
                <td>
                  <Button variant="ghost" onClick={() => setOpen(i)} aria-pressed={open === i} aria-label={`Preview ${f.path}`}>
                    Preview
                  </Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {!all && request.files.length > 100 && (
        <Button variant="ghost" onClick={() => setAll(true)} data-tour="download-all-files">
          Show all {request.files.length} files
        </Button>
      )}
      <Preview key={open} id={request.id} n={open} path={request.files[open]?.path ?? ''} />
    </section>
  )
}

function Preview({ id, n, path }: { id: string; n: number; path: string }) {
  const loaded = useLoad(() => getJSON<DownloadPreview>(`/api/downloads/${id}/files/${n}/preview`))
  if (loaded.status === 'loading') return <Skeleton label={`Loading a preview of ${path}`} lines={6} />
  if (loaded.status === 'error')
    return (
      <ErrorState title={`Unable to preview ${path}`} onRetry={loaded.retry}>
        {failure(loaded.error)}
      </ErrorState>
    )
  const p = loaded.data
  return (
    <figure className="filepreview downloads__preview" data-tour="download-preview">
      <figcaption>
        Preview of <code>{path}</code>
        {p.truncated && ' (the start only)'}
      </figcaption>
      {p.kind === 'text' && (
        <pre tabIndex={0} aria-label={`Start of ${path}`}>
          {(p.lines ?? []).join('\n')}
        </pre>
      )}
      {p.kind === 'table' && (
        <div className="table-scroll" tabIndex={0} role="region" aria-label={`First rows of ${path}`}>
          <table className="downloads__table downloads__table--sheet">
            <tbody>
              {(p.rows ?? []).map((row, i) => (
                <tr key={i}>
                  {row.map((cell, j) => (
                    <td key={j}>{cell}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {p.kind === 'image' && p.thumbnail && <img src={p.thumbnail} alt={`Thumbnail of ${path}`} className="downloads__thumb" />}
      {p.kind === 'pdf' && <p>{p.pages === 1 ? '1 page' : `${p.pages} pages`}. PDFs show their page count only.</p>}
      {p.kind === 'none' && <p>{p.note ?? 'No preview for this kind of file.'}</p>}
    </figure>
  )
}

function DecisionForm({ id, onDone }: { id: string; onDone: () => void }) {
  const commentId = useId()
  const [comment, setComment] = useState('')
  const [sending, setSending] = useState<'approve' | 'reject'>()
  const [error, setError] = useState<ApiError>()
  const decide = (approve: boolean) => {
    setSending(approve ? 'approve' : 'reject')
    setError(undefined)
    sendJSON<DownloadRequest>('POST', `/api/downloads/${id}/decision`, { approve, comment }).then(
      () => {
        setSending(undefined)
        onDone()
      },
      (e: unknown) => {
        setSending(undefined)
        setError(e instanceof ApiError ? e : new ApiError(0))
      },
    )
  }
  const commentError = error?.details.field === 'comment' ? error.detail : undefined
  return (
    <section aria-labelledby="dl-decide" className="downloads__section" data-tour="download-decide">
      <h2 id="dl-decide">Your decision</h2>
      <div className="field">
        <label className="field__label" htmlFor={commentId}>
          Comment
        </label>
        <textarea
          id={commentId}
          className="field__input field__input--area"
          rows={3}
          maxLength={2000}
          value={comment}
          aria-invalid={commentError ? true : undefined}
          aria-describedby={`${commentId}-help${commentError ? ` ${commentId}-error` : ''}`}
          onChange={(e) => setComment(e.target.value)}
        />
        <p id={`${commentId}-help`} className="field__help">
          Needed to reject, so the person knows what to change. The requester sees it.
        </p>
        {commentError && (
          <p id={`${commentId}-error`} className="field__error" role="alert">
            {commentError}
          </p>
        )}
      </div>
      <div className="settings__actions">
        <Button variant="primary" loading={sending === 'approve'} disabled={sending !== undefined} onClick={() => decide(true)} data-tour="download-approve">
          Approve
        </Button>
        <Button loading={sending === 'reject'} disabled={sending !== undefined} onClick={() => decide(false)} data-tour="download-reject">
          Reject
        </Button>
      </div>
      {error && !commentError && (
        <p className="notice notice--error" role="alert">
          {error.detail || 'Unable to save your decision. Check your connection and try again.'}
        </p>
      )}
    </section>
  )
}
