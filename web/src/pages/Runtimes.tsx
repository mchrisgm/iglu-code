import { useState } from 'react'
import { Link, useOutletContext } from 'react-router'
import { ApiError, getJSON, sendJSON, type AvailableRuntime, type Me, type RuntimeStatus, type RuntimeVersion } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import { historyPath } from './historyView'
import './shell.css'
import { buildsOf, byLang, changeLabel, changesFrom, daysToEOL, eolSoon, isPublished, langName, offeredChecksum, offerName, readChecksum, statusLabel, statusTone, waitingFor } from './runtimeView'
import { RuntimeImport } from './RuntimeImport'
import { RuntimeRollouts } from './RuntimeRollouts'
import { StepUp } from './StepUp'
import { findings, serious } from './templateView'
import { useLoad } from './useLoad'
import { dateFormat, dayText } from '../time'

const manage = 'settings.manage'
const day = dateFormat({ dateStyle: 'medium' }).format
const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n} ${plural.select(n) === 'one' ? one : other}`

const effect: Record<RuntimeStatus, string> = {
  current: 'Igloos are offered it, and it is the version policies point to as current.',
  supported: 'Igloos are offered it alongside the current version.',
  deprecated: 'Igloos that have it are warned with its end-of-life date. It is no longer offered for new installs.',
  blocked: 'It is no longer offered. Its igloos’ owners are notified, and after the grace period those igloos switch to the nearest allowed version at their next start.',
}

/** What a change does, with the build that it publishes besides (spec §12.22). */
const effectOf = (v: RuntimeVersion, to: RuntimeStatus) => {
  const waits = to === 'current' || to === 'supported' ? waitingFor(v) : undefined
  if (isPublished(v) && to === v.status) return `${waits} igloos are offered it too.`
  return waits ? `${effect[to]} Its build for ${waits} igloos is published with this.` : effect[to]
}

type Change = { version: RuntimeVersion; to: RuntimeStatus }
type Updates = { available: AvailableRuntime[]; problems: { lang: string; message: string }[] }

const failed = (e: unknown) => (e instanceof ApiError ? e : new ApiError(0))

/** Admin → Runtimes: the language and tool versions igloos can install, and new ones upstream (spec §12.22). */
export function Runtimes() {
  const me = useOutletContext<Me>()
  const loaded = useLoad(() => getJSON<{ runtimes: RuntimeVersion[] }>('/api/admin/runtimes'))
  const canManage = me.permissions.includes(manage)
  const [askSignIn, setAskSignIn] = useState(false)

  const [published, setPublished] = useState(0)
  const [change, setChange] = useState<Change>()
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string>()
  const save = () => {
    if (!change) return
    const { version: v, to } = change
    setSaving(true)
    setError(undefined)
    sendJSON('PUT', `/api/admin/runtimes/${encodeURIComponent(v.lang)}/${encodeURIComponent(v.version)}/status`, { status: to }).then(
      () => {
        setSaving(false)
        setChange(undefined)
        setPublished((n) => n + 1)
        loaded.retry()
      },
      (e: unknown) => {
        setSaving(false)
        const failure = failed(e)
        if (failure.code === 'step_up_required') {
          setChange(undefined)
          setAskSignIn(true)
        } else setError(failure.detail || 'Unable to change the status. Check your connection and try again.')
      },
    )
  }

  const [updates, setUpdates] = useState<Updates>()
  const [checking, setChecking] = useState(false)
  const [checkError, setCheckError] = useState<string>()
  const check = () => {
    setChecking(true)
    setCheckError(undefined)
    sendJSON<Updates>('POST', '/api/admin/runtimes/updates').then(
      (u) => {
        setChecking(false)
        setUpdates(u)
      },
      (e: unknown) => {
        setChecking(false)
        const failure = failed(e)
        if (failure.code === 'step_up_required') setAskSignIn(true)
        else setCheckError(failure.detail || 'Unable to check for updates. Check your connection and try again.')
      },
    )
  }

  const [offer, setOffer] = useState<AvailableRuntime>()
  const [checksum, setChecksum] = useState('')
  const [importing, setImporting] = useState(false)
  const [importError, setImportError] = useState<string>()
  const [checksumError, setChecksumError] = useState<string>()
  const startImport = (a: AvailableRuntime) => {
    const given = offeredChecksum(a)
    setOffer(a)
    setChecksum(given.sha256 ?? given.sha512 ?? '')
    setImportError(undefined)
    setChecksumError(undefined)
  }
  const runImport = () => {
    if (!offer) return
    const sum = readChecksum(checksum)
    if (!sum) {
      setChecksumError('Paste a SHA-256 (64 hexadecimal characters) or a SHA-512 (128).')
      return
    }
    setChecksumError(undefined)
    setImporting(true)
    setImportError(undefined)
    const body = { lang: offer.lang, platform: offer.platform, version: offer.version, url: offer.url, ...sum, signature_url: offer.signature_url, eol_date: offer.eol_date }
    sendJSON('POST', '/api/admin/runtimes/import', body).then(
      () => {
        setImporting(false)
        setUpdates((u) => u && { ...u, available: u.available.filter((a) => a !== offer) })
        setOffer(undefined)
        loaded.retry()
      },
      (e: unknown) => {
        setImporting(false)
        const failure = failed(e)
        if (failure.code === 'step_up_required') {
          setOffer(undefined)
          setAskSignIn(true)
        } else setImportError(failure.detail || 'Unable to import. Check your connection and try again.')
      },
    )
  }

  const now = new Date()
  return (
    <main className="page">
      <h1>Runtimes</h1>
      <p className="page__hint">
        The language and tool versions igloos can install. An imported version is offered to igloos once it is published as current or supported. Policies choose from these with runtimes.allowed.
      </p>
      {me.permissions.includes('igloos.read_all') && (
        <p className="page__actions">
          <Link to="/admin/runtimes/report" className="btn btn--secondary" data-tour="runtimes-report">
            Report
          </Link>
        </p>
      )}
      {canManage && (
        <section className="runtimes__updates" aria-labelledby="runtime-updates" data-tour="runtimes-updates">
          <div className="runtimes__head">
            <h2 id="runtime-updates">New versions upstream</h2>
            <div className="page__actions">
              <Button variant="secondary" loading={checking} onClick={check}>
                Check for updates
              </Button>
              <RuntimeImport onDone={loaded.retry} onStepUp={() => setAskSignIn(true)} />
            </div>
          </div>
          {checkError && (
            <p className="notice notice--error" role="alert">
              {checkError}
            </p>
          )}
          {!updates && !checkError && <p className="settings__help">Reads the upstream release indexes through the hosts in runtimes.download_hosts. Nothing changes until you import.</p>}
          {updates && updates.problems.length > 0 && (
            <div className="notice" role="status">
              <p>Some indexes could not be read; the others are listed.</p>
              <ul className="runtimes__problems">
                {updates.problems.map((p) => (
                  <li key={p.lang}>{`${langName(p.lang)}: ${p.message}`}</li>
                ))}
              </ul>
            </div>
          )}
          {updates &&
            (updates.available.length === 0 ? (
              <p className="settings__help">The catalogue has every supported version upstream offers.</p>
            ) : (
              <ul className="rows" aria-label="New versions upstream">
                {updates.available.map((a) => (
                  <li key={offerName(a)} className="templates__version">
                    <div className="rows__title">
                      <strong>{offerName(a)}</strong>
                    </div>
                    <div className="rows__meta">
                      <span>{a.eol_date ? `Supported until ${dayText(a.eol_date)}` : 'End of life not published'}</span>
                      <span>{a.signature_url ? 'Signed upstream' : 'Not signed upstream'}</span>
                      <span>{a.sha256 || a.sha512 ? 'Checksum published' : 'No checksum published'}</span>
                      <a href={a.notes_url} target="_blank" rel="noreferrer">
                        Release notes
                      </a>
                    </div>
                    <div className="page__actions">
                      <Button aria-label={`Import ${offerName(a)}`} onClick={() => startImport(a)}>
                        Import
                      </Button>
                    </div>
                  </li>
                ))}
              </ul>
            ))}
        </section>
      )}
      <RuntimeRollouts key={published} canManage={canManage} onStepUp={() => setAskSignIn(true)} />
      {loaded.status === 'loading' && <Skeleton label="Loading runtimes" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to runtimes">Reading them needs the policies.read permission.</ErrorState>
        ) : (
          <ErrorState title="Unable to load runtimes" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.runtimes.length === 0 ? (
          <EmptyState title="No runtimes yet">{canManage ? 'Check for updates above, then import the versions igloos should have.' : 'An admin imports them from upstream.'}</EmptyState>
        ) : (
          byLang(loaded.data.runtimes).map((g) => (
            <section key={g.lang} className="templates__group" aria-labelledby={`runtime-${g.lang}`} data-tour="runtimes-group">
              <h2 id={`runtime-${g.lang}`}>{langName(g.lang)}</h2>
              {g.kind === 'tool' && <p className="rows__meta">Tool</p>}
              <ul className="rows" aria-label={`Versions of ${langName(g.lang)}`} data-tour="runtimes-versions">
                {g.versions.map((v) => {
                  const days = daysToEOL(v.eol_date, now)
                  const name = `${langName(v.lang)} ${v.version}`
                  return (
                    <li key={v.version} className="templates__version">
                      <div className="rows__title">
                        <strong>{v.version}</strong>
                        {isPublished(v) ? (
                          <StatusBadge tone={statusTone[v.status]}>{statusLabel[v.status]}</StatusBadge>
                        ) : (
                          <StatusBadge tone="neutral">Not published</StatusBadge>
                        )}
                      </div>
                      <div className="rows__meta">
                        <span>{counted(v.igloos, 'igloo', 'igloos')}</span>
                        {v.eol_date ? (
                          <span className={eolSoon(days) ? 'runtimes__eol--soon' : undefined}>
                            {days !== undefined && days < 0 ? `Ended ${dayText(v.eol_date)}` : `Supported until ${dayText(v.eol_date)}`}
                            {eolSoon(days) && days !== undefined && days >= 0 && ` (${counted(days, 'day', 'days')} left)`}
                          </span>
                        ) : (
                          <span>End of life not published</span>
                        )}
                        {v.blocked_at && <span>Blocked since {day(new Date(v.blocked_at))}</span>}
                        <Link to={historyPath('runtime_version', `${v.lang}@${v.version}`)}>History</Link>
                      </div>
                      {buildsOf(v).map((b) => (
                        <p key={b.system ?? ''} className={serious(b) ? 'templates__findings templates__findings--serious' : 'templates__findings'}>
                          {b.system && <strong>{`${b.system}: `}</strong>}
                          {findings(b)}
                          <span className="settings__help">
                            {b.scanned_at && b.vulnerabilities && ` Scanned ${day(new Date(b.scanned_at))} with ${b.vulnerabilities.scanner}.`}
                            {b.signature_ok ? ' Signature checked.' : ' No upstream signature.'}
                            {b.system && b.system === waitingFor(v) && ' Not published.'}
                          </span>
                        </p>
                      ))}
                      {v.notes && <p className="settings__help">{v.notes}</p>}
                      {canManage && (
                        <div className="page__actions" data-tour="runtimes-actions">
                          {changesFrom(v).map((to) => (
                            <Button
                              key={to}
                              variant={to === 'blocked' ? 'danger' : 'secondary'}
                              aria-label={`${changeLabel(v, to)} ${name}`}
                              onClick={() => {
                                setError(undefined)
                                setChange({ version: v, to })
                              }}
                            >
                              {changeLabel(v, to)}
                            </Button>
                          ))}
                        </div>
                      )}
                    </li>
                  )
                })}
              </ul>
            </section>
          ))
        ))}
      {change && (
        <Dialog
          open
          onClose={() => setChange(undefined)}
          title={`${changeLabel(change.version, change.to)} ${langName(change.version.lang)} ${change.version.version}?`}
          footer={
            <>
              <Button onClick={() => setChange(undefined)}>Cancel</Button>
              <Button variant={change.to === 'blocked' ? 'danger' : 'primary'} loading={saving} onClick={save}>
                {changeLabel(change.version, change.to)}
              </Button>
            </>
          }
        >
          <p>{effectOf(change.version, change.to)}</p>
          {change.version.igloos > 0 && <p>{`${counted(change.version.igloos, 'igloo has', 'igloos have')} it installed.`}</p>}
          {error && (
            <p className="notice notice--error" role="alert">
              {error}
            </p>
          )}
        </Dialog>
      )}
      {offer && (
        <Dialog
          open
          onClose={() => setOffer(undefined)}
          title={`Import ${offerName(offer)}?`}
          footer={
            <>
              <Button onClick={() => setOffer(undefined)}>Cancel</Button>
              <Button variant="primary" loading={importing} onClick={runImport}>
                Import
              </Button>
            </>
          }
        >
          <p>Iglu downloads it, checks the checksum{offer.signature_url ? ' and upstream’s signature' : ''}, scans it and adds it unpublished. Large builds take a few minutes.</p>
          <p className="runtimes__url">{offer.url}</p>
          <TextField
            label="Published checksum"
            value={checksum}
            onChange={(e) => {
              setChecksum(e.target.value)
              setChecksumError(undefined)
            }}
            spellCheck={false}
            autoComplete="off"
            error={checksumError}
            help={
              offeredChecksum(offer).sha256 || offeredChecksum(offer).sha512
                ? 'As upstream publishes it. Change it only to one from a source you trust more.'
                : 'Upstream publishes none. Paste the SHA-256 from a source you trust, such as the firm’s Artifactory.'
            }
          />
          {importError && (
            <p className="notice notice--error" role="alert">
              {importError}
            </p>
          )}
        </Dialog>
      )}
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </main>
  )
}
