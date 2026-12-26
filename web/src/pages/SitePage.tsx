import qrcode from 'qrcode-generator'
import { useEffect, useId, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, getJSON, post, postJSON, readStream, sendJSON } from '../api/client'
import { copyText } from '../clipboard'
import { Button, Card, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge } from '../components'
import { HostDialog } from './Hosting'
import { changeText, folderText, hourly, size, sparkPath, stateOf, typeNames, type HostingLimits, type Site, type SiteDetail } from './hostingView'
import { splitLines, type LogLine } from './liveLogs'
import { useLoad } from './useLoad'
import './hosting.css'
import './igloo-page.css'
import { dateFormat } from '../time'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const clock = dateFormat({ timeStyle: 'medium' }).format

/** The owner's page for one site (spec §24.6). */
export function SitePage() {
  const { id = '' } = useParams()
  const loaded = useLoad(() => getJSON<SiteDetail>(`/api/sites/${id}`))
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        <Link to="/" className="page__back">
          Dashboard
        </Link>
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the site" lines={8} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="No such site">It may have ended, or it isn’t yours.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the site" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  return <SiteView detail={loaded.data} reload={loaded.refresh} />
}

function SiteView({ detail, reload }: { detail: SiteDetail; reload: () => void }) {
  const { site } = detail
  const navigate = useNavigate()
  const [failure, setFailure] = useState<string>()
  const [busy, setBusy] = useState<string>()
  const [warnings, setWarnings] = useState<NonNullable<Site['dlp_warnings']>>([])
  const [editing, setEditing] = useState<HostingLimits>()
  const [revoking, setRevoking] = useState(false)
  const [asking, setAsking] = useState(false)
  const state = stateOf(site.state)

  const act = async (name: string, run: () => Promise<unknown>) => {
    setBusy(name)
    setFailure(undefined)
    setWarnings([])
    try {
      await run()
      reload()
    } catch (e) {
      setFailure((e instanceof ApiError && e.detail) || 'That didn’t work. Check your connection and try again.')
    } finally {
      setBusy(undefined)
    }
  }
  const edit = () =>
    act('edit', async () => {
      const { limits } = await getJSON<{ limits: HostingLimits }>(`/api/igloos/${site.igloo_id}/sites`)
      setEditing(limits)
    })

  return (
    <main className="page site-page" data-tour="site-page">
      <Link to={`/igloos/${site.igloo_id}?tab=hosting`} className="page__back">
        The igloo’s sites
      </Link>
      <div className="igloo-page__head">
        <h1>{site.name}</h1>
        <StatusBadge tone={state.tone}>{state.label}</StatusBadge>
      </div>
      <p className="igloo-page__facts">
        {typeNames[site.type]}
        {site.port ? ` · port ${site.port}` : site.folder ? ` · ${folderText(site.folder)}` : ''}
        {site.process && ` · runs ${site.process.argv.join(' ')}`}
      </p>
      {site.state_reason && <p className="notice">{site.state_reason}</p>}
      <Address site={site} />
      <p>{site.summary}</p>
      <div className="page__actions" data-tour="site-actions">
        <Button onClick={edit} loading={busy === 'edit'}>
          Change…
        </Button>
        {site.type === 'static_snapshot' && (
          <Button
            variant="primary"
            loading={busy === 'publish'}
            disabled={detail.publish_level === 'off'}
            onClick={() =>
              detail.publish_level === 'approval'
                ? setAsking(true)
                : act('publish', async () => setWarnings((await postJSON<Site>(`/api/sites/${site.id}/publish`)).dlp_warnings ?? []))
            }
            data-tour="site-publish"
          >
            {detail.publish_level === 'approval' ? 'Ask to publish…' : 'Publish'}
          </Button>
        )}
        {site.state === 'paused' ? (
          <Button loading={busy === 'pause'} onClick={() => act('pause', () => post(`/api/sites/${site.id}/resume`))}>
            Resume
          </Button>
        ) : (
          site.state !== 'suspended' && (
            <Button loading={busy === 'pause'} onClick={() => act('pause', () => post(`/api/sites/${site.id}/pause`))}>
              Pause
            </Button>
          )
        )}
        <Button variant="danger" onClick={() => setRevoking(true)}>
          Revoke
        </Button>
      </div>
      {detail.publish_level === 'off' && <p className="page__hint">This igloo doesn’t allow downloads, so nothing new can be published from it.</p>}
      {detail.waiting && (
        <p className="notice" role="status" data-tour="site-waiting">
          {detail.waiting.files === 1 ? '1 file waits' : `${detail.waiting.files} files wait`} for approval since{' '}
          <time dateTime={detail.waiting.created_at}>{when(new Date(detail.waiting.created_at))}</time>. {detail.versions.length > 0 ? 'The live version stays until then. ' : ''}
          Asking again replaces this request. <Link to="/downloads">Your requests</Link>
        </p>
      )}
      {failure && (
        <p className="notice notice--error" role="alert">
          {failure}
        </p>
      )}
      {warnings.length > 0 && (
        <div className="notice" role="status">
          <p>Published. Iglu noted {warnings.length === 1 ? '1 possible secret' : `${warnings.length} possible secrets`} in these files. Check them before you share the site.</p>
          <ul>
            {warnings.slice(0, 20).map((w, i) => (
              <li key={i}>
                {w.file} line {w.line}: {w.rule} <code>{w.masked}</code>
              </li>
            ))}
          </ul>
        </div>
      )}
      <Traffic hours={detail.hours} />
      <div className="igloo-page__columns">
        <Viewers viewers={detail.viewers} />
        {site.type === 'static_snapshot' ? (
          <Versions site={site} versions={detail.versions} onRollback={(n) => act(`rollback-${n}`, () => post(`/api/sites/${site.id}/versions/${n}/rollback`))} busy={busy} />
        ) : (
          <Requests requests={detail.requests} />
        )}
      </div>
      {site.type === 'static_snapshot' && <Requests requests={detail.requests} />}
      {site.process && <ProcessLogs site={site} />}
      {asking && (
        <AskToPublish
          site={site}
          onClose={() => setAsking(false)}
          onAsked={() => {
            setAsking(false)
            reload()
          }}
        />
      )}
      {editing && (
        <HostDialog
          iglooId={site.igloo_id}
          limits={editing}
          site={site}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined)
            reload()
          }}
        />
      )}
      <Dialog
        open={revoking}
        onClose={() => setRevoking(false)}
        title={`Revoke ${site.name}?`}
        footer={
          <>
            <Button onClick={() => setRevoking(false)}>Cancel</Button>
            <Button
              variant="danger"
              loading={busy === 'revoke'}
              onClick={() =>
                act('revoke', async () => {
                  await sendJSON('DELETE', `/api/sites/${site.id}`)
                  navigate(`/igloos/${site.igloo_id}?tab=hosting`)
                })
              }
            >
              Revoke the site
            </Button>
          </>
        }
      >
        <p>Nobody can open it any more, and its name stays held for a while so old links can’t reach someone else’s site. This can’t be undone.</p>
      </Dialog>
    </main>
  )
}

/** The site's address, to copy or to scan from a phone on the firm network. */
function Address({ site }: { site: Site }) {
  const [copied, setCopied] = useState(false)
  const [qr, setQR] = useState(false)
  const copy = () =>
    copyText(site.address).then(
      () => setCopied(true),
      () => setCopied(false),
    )
  return (
    <section className="site-address" aria-label="Address" data-tour="site-address">
      <a href={site.address} target="_blank" rel="noreferrer" className="hosting__address">
        {site.address}
      </a>
      <Button variant="ghost" onClick={copy}>
        Copy
      </Button>
      <Button variant="ghost" aria-expanded={qr} onClick={() => setQR(!qr)}>
        QR code
      </Button>
      <span role="status" className="igloo-page__muted">
        {copied ? 'Copied.' : ''}
      </span>
      {qr && (
        <div className="site-address__qr">
          <QRCode text={site.address} />
        </div>
      )}
    </section>
  )
}

/** A QR code for text, drawn as squares. */
export function QRCode({ text }: { text: string }) {
  const code = qrcode(0, 'M')
  code.addData(text)
  code.make()
  const n = code.getModuleCount()
  const cells: string[] = []
  for (let r = 0; r < n; r++) for (let c = 0; c < n; c++) if (code.isDark(r, c)) cells.push(`M${c + 4},${r + 4}h1v1h-1z`)
  return (
    <svg className="qr" viewBox={`0 0 ${n + 8} ${n + 8}`} role="img" aria-label={`QR code for ${text}`} data-tour="site-qr">
      <rect width={n + 8} height={n + 8} fill="#fff" />
      <path d={cells.join('')} fill="#000" />
    </svg>
  )
}

/** Requests and errors per hour for the last 24 hours. */
function Traffic({ hours }: { hours: SiteDetail['hours'] }) {
  const requests = hourly(hours, 'requests')
  const errors = hourly(hours, 'errors')
  const total = (xs: number[]) => xs.reduce((a, b) => a + b, 0)
  return (
    <section className="site-traffic" aria-labelledby="traffic-title" data-tour="site-traffic">
      <h2 id="traffic-title">Last 24 hours</h2>
      <div className="site-traffic__cards">
        <Spark label="Requests" points={requests} total={total(requests)} />
        <Spark label="Errors" points={errors} total={total(errors)} tone="danger" />
      </div>
    </section>
  )
}

function Spark({ label, points, total, tone }: { label: string; points: number[]; total: number; tone?: 'danger' }) {
  return (
    <Card>
      <div className="spark">
        <span className="spark__label">{label}</span>
        <span className="spark__total">{total.toLocaleString()}</span>
        <svg viewBox="0 0 120 32" preserveAspectRatio="none" className={tone ? `spark__line spark__line--${tone}` : 'spark__line'} role="img" aria-label={`${label} per hour, last 24 hours: ${total} in all`}>
          <path d={sparkPath(points, 120, 30)} transform="translate(0 1)" />
        </svg>
      </div>
    </Card>
  )
}

function Viewers({ viewers }: { viewers: SiteDetail['viewers'] }) {
  return (
    <Card title="Viewers" data-tour="site-viewers">
      {viewers.length === 0 ? (
        <EmptyState title="Nobody has opened it yet">People appear here after they open the site.</EmptyState>
      ) : (
        <div className="table-scroll">
          <table className="site-table">
            <thead>
              <tr>
                <th scope="col">Person</th>
                <th scope="col">First seen</th>
                <th scope="col">Last seen</th>
                <th scope="col" className="num">
                  Requests
                </th>
              </tr>
            </thead>
            <tbody>
              {viewers.map((v) => (
                <tr key={v.user_id}>
                  <td>{v.name}</td>
                  <td>{when(new Date(v.first_seen))}</td>
                  <td>{when(new Date(v.last_seen))}</td>
                  <td className="num">{v.requests.toLocaleString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  )
}

function Requests({ requests }: { requests: SiteDetail['requests'] }) {
  const [all, setAll] = useState(false)
  const shown = all ? requests : requests.slice(0, 25)
  return (
    <Card title="Recent requests" data-tour="site-requests">
      <p className="igloo-page__muted">With more than one Iglu server, this shows only the requests served by the one that answered this page.</p>
      {requests.length === 0 ? (
        <EmptyState title="No requests yet">The last 200 requests show here.</EmptyState>
      ) : (
        <>
          <div className="table-scroll">
            <table className="site-table">
              <thead>
                <tr>
                  <th scope="col">Time</th>
                  <th scope="col">Request</th>
                  <th scope="col" className="num">
                    Status
                  </th>
                  <th scope="col" className="num">
                    Time taken
                  </th>
                </tr>
              </thead>
              <tbody>
                {shown.map((r, i) => (
                  <tr key={i} className={r.status >= 500 ? 'site-table__error' : undefined}>
                    <td>{clock(new Date(r.at))}</td>
                    <td className="site-table__path">
                      {r.method} {r.path}
                    </td>
                    <td className="num">{r.status}</td>
                    <td className="num">{r.ms} ms</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {!all && requests.length > shown.length && (
            <Button variant="ghost" onClick={() => setAll(true)}>
              Show all {requests.length}
            </Button>
          )}
        </>
      )}
    </Card>
  )
}

/** Publishing from an igloo whose downloads need approval (spec §24.2): say why, and the files wait for an approver. */
function AskToPublish({ site, onClose, onAsked }: { site: Site; onClose: () => void; onAsked: () => void }) {
  const reasonId = useId()
  const [reason, setReason] = useState('')
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<ApiError>()
  const ask = () => {
    setSending(true)
    setError(undefined)
    sendJSON('POST', `/api/sites/${site.id}/publish`, { justification: reason }).then(onAsked, (e: unknown) => {
      setSending(false)
      setError(e instanceof ApiError ? e : new ApiError(0))
    })
  }
  const reasonError = error?.details.field === 'justification' ? error.detail : undefined
  const blocked = Array.isArray(error?.details.blocked) ? (error.details.blocked as { file: string; reason: string }[]) : []
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Ask to publish ${site.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={sending} onClick={ask} data-tour="site-ask-publish">
            Ask to publish
          </Button>
        </>
      }
    >
      <p>
        Files leave this igloo only after an approver agrees. Iglu copies {folderText(site.folder ?? '')} now, and puts that copy online once it is approved.
      </p>
      <div className="field">
        <label className="field__label" htmlFor={reasonId}>
          Why it should be published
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
        />
        {reasonError && (
          <p id={`${reasonId}-error`} className="field__error" role="alert">
            {reasonError}
          </p>
        )}
      </div>
      {error && !reasonError && (
        <div className="notice notice--error" role="alert">
          <p>{error.detail || 'Unable to ask. Check your connection and try again.'}</p>
          {blocked.length > 1 && (
            <ul>
              {blocked.slice(0, 20).map((b) => (
                <li key={b.file}>
                  <code>{b.file}</code>: {b.reason}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </Dialog>
  )
}

function Versions({ site, versions, onRollback, busy }: { site: Site; versions: SiteDetail['versions']; onRollback: (n: number) => void; busy?: string }) {
  return (
    <Card title="Versions" data-tour="site-versions">
      {versions.length === 0 ? (
        <EmptyState title="Not published yet">Publish copies {folderText(site.folder ?? '')} into a version that stays online while the igloo sleeps.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Published versions, newest first">
          {versions.map((v) => (
            <li key={v.number} className="rows__split">
              <div>
                <span className="rows__title">
                  Version {v.number}
                  {v.live && <StatusBadge tone="running">Live</StatusBadge>}
                </span>
                <span className="rows__meta">
                  {when(new Date(v.created_at))} by {v.created_by || 'someone'} · {v.files} files, {size(v.bytes)} · {changeText(v)}
                </span>
              </div>
              {!v.live && (
                <Button loading={busy === `rollback-${v.number}`} onClick={() => onRollback(v.number)}>
                  Roll back to this
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

/** The managed process's logs, followed while the panel is open. */
function ProcessLogs({ site }: { site: Site }) {
  const [open, setOpen] = useState(false)
  const [lines, setLines] = useState<LogLine[]>([])
  const [ended, setEnded] = useState<string>()
  const stop = useRef<AbortController>(undefined)
  useEffect(() => {
    if (!open) return
    const ctl = new AbortController()
    stop.current = ctl
    setLines([])
    setEnded(undefined)
    ;(async () => {
      try {
        const res = await readStream(`/api/sites/${site.id}/logs`, ctl.signal)
        const reader = res.body!.pipeThrough(new TextDecoderStream()).getReader()
        let rest = ''
        for (;;) {
          const { value, done } = await reader.read()
          if (done) break
          const [got, left] = splitLines(rest + value)
          rest = left
          if (got.length) setLines((b) => [...b, ...got].slice(-500))
        }
        setEnded('The log stream ended.')
      } catch (e) {
        if (!ctl.signal.aborted) setEnded((e instanceof ApiError && e.detail) || 'Unable to read the logs. Check your connection and try again.')
      }
    })()
    return () => ctl.abort()
  }, [open, site.id])
  return (
    <Card title="Process logs" data-tour="site-logs">
      {!open ? (
        <Button onClick={() => setOpen(true)}>Show the process’s logs</Button>
      ) : (
        <>
          <pre className="site-logs" aria-live="off">
            {lines.length === 0 && !ended ? 'Waiting for lines…' : lines.map((l) => `${l.ts} ${l.level} ${l.msg}`).join('\n')}
          </pre>
          {ended && <p className="igloo-page__muted">{ended}</p>}
          <Button variant="ghost" onClick={() => setOpen(false)}>
            Stop following
          </Button>
        </>
      )}
    </Card>
  )
}
