import { useState, type ReactNode } from 'react'
import { Link, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Me } from '../api/client'
import { Button, ButtonLink, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge } from '../components'
import { diffOf, shown } from './changeView'
import { canRollBack, defaultPair, exportPath, historyPath, kinds, nameIn, type ExportKind, type ObjectVersion, type VersionedKind } from './historyView'
import './shell.css'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const at = (iso: string) => when(new Date(iso))

/** The Details and History tabs of a versioned object's page (spec §13.2), and its Export as YAML (§13.4). */
export function ObjectTabs({ kind, id, current }: { kind: VersionedKind; id: string; current: 'details' | 'history' | 'quotas' | 'budget' }) {
  const me = useOutletContext<Me>()
  const exports = kinds[kind].exports
  return (
    <div className="object-tabs">
      <nav className="tabs" aria-label={`Views of this ${kinds[kind].noun}`} data-tour="object-tabs">
        <Link to={kinds[kind].page(id)} aria-current={current === 'details' ? 'page' : undefined}>
          Details
        </Link>
        <Link to={historyPath(kind, id)} aria-current={current === 'history' ? 'page' : undefined} data-tour="object-history">
          History
        </Link>
        {kind === 'group' && (
          <>
            <Link to={`/admin/groups/${id}/quotas`} aria-current={current === 'quotas' ? 'page' : undefined} data-tour="object-quotas">
              Quotas
            </Link>
            <Link to={`/admin/groups/${id}/budget`} aria-current={current === 'budget' ? 'page' : undefined} data-tour="object-budget">
              Budget
            </Link>
          </>
        )}
      </nav>
      {exports && me.permissions.includes('config.export') && (
        <ExportLinks kind={exports} id={id} entitlements={exports === 'groups'} assignments={exports === 'roles'} />
      )}
    </div>
  )
}

/**
 * Export as YAML (spec §13.4): one object's file, as a bundle would hold it. A group's also with what its
 * members get; a role also with who it is given to.
 */
export function ExportLinks({ kind, id, entitlements, assignments }: { kind: ExportKind; id: string; entitlements?: boolean; assignments?: boolean }) {
  return (
    <div className="object-tabs__export" data-tour="export-yaml">
      <ButtonLink href={exportPath(kind, id)} download variant="ghost">
        Export as YAML
      </ButtonLink>
      {entitlements && (
        <ButtonLink href={exportPath(kind, id, { entitlements: true })} download variant="ghost">
          Export with entitlements
        </ButtonLink>
      )}
      {assignments && (
        <ButtonLink href={exportPath('role-assignments', id)} download variant="ghost">
          Assignments as YAML
        </ButtonLink>
      )}
    </div>
  )
}

export function HistoryPage({ kind }: { kind: VersionedKind }) {
  const { id = '', user = '', key = '' } = useParams()
  const object = id || user || key
  return <HistoryView key={`${kind}/${object}`} kind={kind} id={object} />
}

type Versions = { versions: ObjectVersion[] }
const base = (kind: VersionedKind, id: string) => `/api/admin/history/${kind}/${encodeURIComponent(id)}`

function HistoryView({ kind, id }: { kind: VersionedKind; id: string }) {
  const info = kinds[kind]
  const loaded = useLoad(() => getJSON<Versions>(base(kind, id)))
  const [notice, setNotice] = useState('')
  const back = (
    <Link to={info.page(id)} className="page__back">
      Back to the {info.noun}
    </Link>
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the history" lines={6} />
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to this history">{loaded.error.detail || 'Reading it needs the policies.read permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the history" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  const versions = loaded.data.versions
  return <Timeline key={versions[0]?.version ?? 0} kind={kind} id={id} versions={versions} back={back} reload={loaded.retry} notice={notice} setNotice={setNotice} />
}

function Timeline({ kind, id, versions, back, reload, notice, setNotice }: { kind: VersionedKind; id: string; versions: ObjectVersion[]; back: ReactNode; reload: () => void; notice: string; setNotice: (n: string) => void }) {
  const me = useOutletContext<Me>()
  const info = kinds[kind]
  const [pair, setPair] = useState(() => defaultPair(versions))
  const latest = versions[0]
  const from = versions.find((v) => v.version === pair.from)
  const to = versions.find((v) => v.version === pair.to)
  const named = useLoad(async () => {
    const newest = versions.find((v) => !v.deleted)
    return newest ? nameIn((await getJSON<ObjectVersion>(`${base(kind, id)}/${newest.version}`)).content) : undefined
  })
  const [rollingBack, setRollingBack] = useState<ObjectVersion>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [askSignIn, setAskSignIn] = useState(false)
  const canEdit = me.permissions.includes(info.edit)
  const name = kind === 'setting' ? id : named.status === 'ready' ? named.data : undefined

  const rollBack = async () => {
    if (!rollingBack) return
    setBusy(true)
    setError('')
    try {
      await sendJSON('POST', `${base(kind, id)}/${rollingBack.version}/rollback`)
      setNotice(`Rolled back to version ${rollingBack.version}. It applied at once and is now the latest version.`)
      setRollingBack(undefined)
      reload()
    } catch (e) {
      const failure = e instanceof ApiError ? e : new ApiError(0)
      if (failure.code === 'change_proposed' || failure.code === 'reason_required') {
        setRollingBack(undefined) // the request opened, or the author kept their draft
      } else if (failure.code === 'step_up_required') {
        setAskSignIn(true)
      } else {
        setError(failure.detail || 'Iglu could not roll it back. Try again.')
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{name ? `History of ${name}` : `History of this ${info.noun}`}</h1>
      </div>
      {latest && !latest.deleted && <ObjectTabs kind={kind} id={id} current="history" />}
      <p className="page__hint">Every applied change keeps a version that cannot be changed. Rolling back makes a new change with the old content, and it is approved like any other.</p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {versions.length === 0 ? (
        <EmptyState title="No versions yet">Iglu keeps a version from the next change on. Changes made before this release have none.</EmptyState>
      ) : (
        <>
          <ul className="rows" aria-label="Versions" data-tour="history-versions">
            {versions.map((v) => (
              <li key={v.version} className="rows__split">
                  <div>
                    <div className="rows__title">
                      Version {v.version}
                      {v === latest && !v.deleted && <StatusBadge tone="info">Current</StatusBadge>}
                      {v.deleted && <StatusBadge tone="neutral">Deleted</StatusBadge>}
                    </div>
                    <p className="rows__meta">
                      <span>{at(v.applied_at)}</span>
                      <span>{v.applied_by || 'A former account'}</span>
                      {v.change_request ? <Link to={`/admin/changes/${v.change_request}`} className="history__link">Change request</Link> : <span>Needed no approval</span>}
                    </p>
                  </div>
                  {canEdit && canRollBack(v, latest) && (
                    <div className="page__actions">
                      <Button onClick={() => setRollingBack(v)} data-tour="history-rollback">
                        Roll back to this version
                      </Button>
                    </div>
                  )}
              </li>
            ))}
          </ul>

          <h2>Compare versions</h2>
          <div className="page__form history__compare" data-tour="history-compare">
            <Select label="From" value={pair.from ?? ''} onChange={(e) => setPair({ ...pair, from: e.target.value === '' ? undefined : Number(e.target.value) })}>
              <option value="">Nothing (before it existed)</option>
              {versions.map((v) => (
                <option key={v.version} value={v.version}>
                  Version {v.version}
                  {v.deleted ? ' (deleted)' : ''}
                </option>
              ))}
            </Select>
            <Select label="To" value={pair.to ?? ''} onChange={(e) => setPair({ ...pair, to: Number(e.target.value) })}>
              {versions.map((v) => (
                <option key={v.version} value={v.version}>
                  Version {v.version}
                  {v.deleted ? ' (deleted)' : ''}
                </option>
              ))}
            </Select>
          </div>
          <Compare key={`${pair.from}-${pair.to}`} kind={kind} id={id} from={from} to={to} />
        </>
      )}

      <Dialog
        open={rollingBack !== undefined}
        onClose={() => setRollingBack(undefined)}
        title={`Roll back to version ${rollingBack?.version ?? ''}?`}
        footer={
          <>
            <Button onClick={() => setRollingBack(undefined)}>Cancel</Button>
            <Button variant="primary" onClick={rollBack} disabled={busy} data-tour="history-rollback-confirm">
              Roll back
            </Button>
          </>
        }
      >
        <p>The {info.noun} gets the content it had in version {rollingBack?.version}. If the change needs a second person, Iglu asks for a reason and sends it for approval.</p>
        {error && (
          <p className="field__error" role="alert">
            {error}
          </p>
        )}
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </main>
  )
}

/** The fields that differ between two versions. */
function Compare({ kind, id, from, to }: { kind: VersionedKind; id: string; from?: ObjectVersion; to?: ObjectVersion }) {
  const contents = useLoad(async () => {
    const one = (v?: ObjectVersion) => (v && !v.deleted ? getJSON<ObjectVersion>(`${base(kind, id)}/${v.version}`) : Promise.resolve(undefined))
    const [a, b] = await Promise.all([one(from), one(to)])
    return diffOf(a?.content, b?.content)
  })
  if (contents.status === 'loading') return <Skeleton label="Loading the versions" lines={3} />
  if (contents.status === 'error')
    return (
      <ErrorState title="Unable to load these versions" onRetry={contents.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  const rows = contents.data
  if (rows.length === 0) return <p className="page__hint">{to?.deleted ? 'This version deleted it.' : 'No field differs between these versions.'}</p>
  return (
    <ul className="rows" aria-label="Differences" data-tour="history-diff">
      {rows.map((r) => (
        <li key={r.path}>
          <div className="rows__title">
            <code>{r.path}</code>
          </div>
          <dl className="settings__values">
            <div>
              <dt>{from ? `Version ${from.version}` : 'Before'}</dt>
              <dd>{shown(r.from)}</dd>
            </div>
            <div>
              <dt>{to ? `Version ${to.version}` : 'After'}</dt>
              <dd>{shown(r.to)}</dd>
            </div>
          </dl>
        </li>
      ))}
    </ul>
  )
}
