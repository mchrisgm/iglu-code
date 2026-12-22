import { useState } from 'react'
import { Link, useOutletContext, useSearchParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Group, type Me } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { exposureNames, exposures, stateOf, typeNames, type AdminSite, type HeldSiteName } from './hostingView'
import { StepUp } from './StepUp'
import { useLoad } from './useLoad'
import './hosting.css'
import './igloo-page.css'
import { dateFormat } from '../time'

const day = dateFormat({ dateStyle: 'medium' }).format

const filters = [
  { id: '', label: 'All' },
  { id: 'firm', label: 'Shown to the firm' },
  { id: 'expiring', label: 'Expiring' },
  { id: 'down', label: 'Down' },
  { id: 'keep_awake', label: 'Kept awake' },
  { id: 'sensitive_data', label: 'Sensitive data' },
]

/** Admin → Hosting (spec §24.8): every site, with the actions that only ever narrow, and the held names. */
export function AdminHosting() {
  const me = useOutletContext<Me>()
  const [params, setParams] = useSearchParams()
  const names = params.get('view') === 'names'
  return (
    <main className="page page--wide" data-tour="admin-hosting">
      <h1>Hosting</h1>
      <p className="page__hint">Sites people host from their igloos, on the firm network only. A site never goes beyond its igloo’s rules; from here you can only narrow, suspend or end one.</p>
      {me.permissions.includes('hosting.names.manage') && (
        <nav className="tabs" aria-label="Hosting views">
          <Link to="/admin/hosting" aria-current={names ? undefined : 'page'}>
            Sites
          </Link>
          <Link to="/admin/hosting?view=names" aria-current={names ? 'page' : undefined} data-tour="hosting-names-tab">
            Names
          </Link>
        </nav>
      )}
      {names ? <Names /> : <AllSites key={params.get('filter') ?? ''} me={me} filter={params.get('filter') ?? ''} setFilter={(f) => setParams(f ? { filter: f } : {})} />}
    </main>
  )
}

/** A site action and the site it is for; the live console drawer opens revoke and inspect with the fields it has. */
export type Action = { kind: 'narrow' | 'suspend' | 'unsuspend' | 'revoke' | 'inspect'; site: Pick<AdminSite, 'id' | 'name' | 'exposure' | 'expires_at'> }

function AllSites({ me, filter, setFilter }: { me: Me; filter: string; setFilter: (f: string) => void }) {
  const loaded = useLoad(() => getJSON<{ sites: AdminSite[] }>(`/api/admin/sites${filter ? `?filter=${filter}` : ''}`))
  const [action, setAction] = useState<Action>()
  const may = (p: string) => me.permissions.includes(p)
  return (
    <>
      <div className="segmented" role="group" aria-label="Show" data-tour="hosting-filters">
        {filters.map((f) => (
          <button key={f.id} type="button" aria-pressed={filter === f.id} onClick={() => setFilter(f.id)}>
            {f.label}
          </button>
        ))}
      </div>
      {loaded.status === 'loading' && <Skeleton label="Loading the sites" lines={6} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to hosting">Reading every site needs the hosting.read_all permission.</ErrorState>
        ) : (
          <ErrorState title="Unable to load the sites" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {loaded.status === 'ready' &&
        (loaded.data.sites.length === 0 ? (
          <EmptyState title={filter ? 'No sites match' : 'No sites yet'}>{filter ? 'Try another filter.' : 'Sites appear here once people host them from their igloos.'}</EmptyState>
        ) : (
          <ul className="rows" aria-label="Sites" data-tour="hosting-admin-list">
            {loaded.data.sites.map((s) => (
              <li key={s.id} className="rows__split">
                <div>
                  <div className="rows__title">
                    <a href={s.address} target="_blank" rel="noreferrer">
                      {s.name}
                    </a>
                    <StatusBadge tone={stateOf(s.state).tone}>{stateOf(s.state).label}</StatusBadge>
                    {s.keep_awake && <StatusBadge tone="info">Kept awake</StatusBadge>}
                  </div>
                  <span className="rows__meta">
                    {s.owner_name} · {s.igloo_name}{s.project_name && ` · project ${s.project_name}`} · {typeNames[s.type]} · {exposureNames[s.effective_exposure]} · {s.viewers_7d} {s.viewers_7d === 1 ? 'viewer' : 'viewers'} in 7 days
                    {` · created ${day(new Date(s.created_at))}`}
                    {s.expires_at && ` · ends ${day(new Date(s.expires_at))}`}
                  </span>
                  <span className="rows__meta">{s.address}</span>
                  {s.exposure_why && <span className="rows__meta">{s.exposure_why}</span>}
                </div>
                <div className="page__actions">
                  {may('hosting.inspect') && (
                    <Button variant="ghost" onClick={() => setAction({ kind: 'inspect', site: s })}>
                      Inspect…
                    </Button>
                  )}
                  {may('hosting.revoke_any') && (
                    <>
                      <Button variant="ghost" onClick={() => setAction({ kind: 'narrow', site: s })} disabled={s.exposure === 'private' && !s.expires_at}>
                        Narrow…
                      </Button>
                      {s.state === 'suspended' ? (
                        <Button onClick={() => setAction({ kind: 'unsuspend', site: s })}>Lift suspension</Button>
                      ) : (
                        <Button onClick={() => setAction({ kind: 'suspend', site: s })}>Suspend…</Button>
                      )}
                      <Button variant="danger" onClick={() => setAction({ kind: 'revoke', site: s })}>
                        Revoke…
                      </Button>
                    </>
                  )}
                </div>
              </li>
            ))}
          </ul>
        ))}
      {action && (
        <ActionDialog
          action={action}
          onClose={() => setAction(undefined)}
          onDone={() => {
            setAction(undefined)
            loaded.retry()
          }}
        />
      )}
    </>
  )
}

const titles: Record<Action['kind'], string> = {
  narrow: 'Narrow',
  suspend: 'Suspend',
  unsuspend: 'Lift the suspension of',
  revoke: 'Revoke',
  inspect: 'Inspect',
}

/** Asks for the reason every admin action carries, and what the action needs besides. */
export function ActionDialog({ action, onClose, onDone }: { action: Action; onClose: () => void; onDone: () => void }) {
  const { kind, site } = action
  const [reason, setReason] = useState('')
  const [exposure, setExposure] = useState(site.exposure)
  const [end, setEnd] = useState('')
  const [secret, setSecret] = useState(false)
  const [failure, setFailure] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [askSignIn, setAskSignIn] = useState(false)
  const lower = exposures.slice(0, exposures.indexOf(site.exposure as (typeof exposures)[number]) + 1)
  const go = async () => {
    setBusy(true)
    setFailure(undefined)
    try {
      const base = `/api/admin/sites/${site.id}`
      if (kind === 'narrow') {
        await sendJSON('PATCH', base, { reason, ...(exposure !== site.exposure && { exposure }), ...(end && { expires_at: new Date(`${end}T23:59:00`).toISOString() }) })
      } else if (kind === 'inspect') {
        const { url } = await sendJSON<{ url: string }>('POST', `${base}/inspect`, { reason, security_investigation: secret })
        window.open(url, '_blank', 'noopener')
      } else if (kind === 'unsuspend') {
        await sendJSON('POST', `${base}/unsuspend`)
      } else {
        await sendJSON('POST', `${base}/${kind}`, { reason })
      }
      onDone()
    } catch (e) {
      if (e instanceof ApiError && e.code === 'step_up_required') setAskSignIn(true)
      else setFailure((e instanceof ApiError && e.detail) || 'That didn’t work. Check your connection and try again.')
    } finally {
      setBusy(false)
    }
  }
  const needsReason = kind !== 'unsuspend'
  return (
    <>
      <Dialog
        open
        onClose={onClose}
        title={`${titles[kind]} ${site.name}`}
        footer={
          <>
            <Button onClick={onClose}>Cancel</Button>
            <Button variant={kind === 'revoke' ? 'danger' : 'primary'} loading={busy} disabled={needsReason && !reason.trim()} onClick={go} data-tour="hosting-action-confirm">
              {kind === 'inspect' ? 'Open the site' : `${titles[kind]} the site`}
            </Button>
          </>
        }
      >
        <div className="host-form">
          {kind === 'narrow' && (
            <>
              <Select label="Who can open it" value={exposure} onChange={(e) => setExposure(e.target.value)} help="Only a narrower audience than now.">
                {lower.map((x) => (
                  <option key={x} value={x}>
                    {exposureNames[x]}
                  </option>
                ))}
              </Select>
              <TextField
                label="Ends on"
                type="date"
                value={end}
                max={site.expires_at?.slice(0, 10)}
                onChange={(e) => setEnd(e.target.value)}
                help={site.expires_at ? `Now ends ${day(new Date(site.expires_at))}. Only an earlier end.` : 'Optional. It has no end now.'}
              />
            </>
          )}
          {kind === 'revoke' && <p>Nobody can open it any more and its name goes on cooldown. Its owner is told why. This can’t be undone.</p>}
          {kind === 'suspend' && <p>Viewers see a suspended page and open connections close. Its owner can’t resume it; only an admin can lift this.</p>}
          {kind === 'unsuspend' && <p>The site comes back unless its igloo is quarantined or its owner’s policies no longer allow it.</p>}
          {kind === 'inspect' && (
            <>
              <p>This opens the site with your own sign-in, beyond who it is shared with. It is recorded with your reason, and its owner is told.</p>
              <Checkbox label="Security investigation" checked={secret} onChange={(e) => setSecret(e.target.checked)} note="Don’t tell the owner. Use it only for an investigation." />
            </>
          )}
          {needsReason && <TextField label="Reason" value={reason} onChange={(e) => setReason(e.target.value)} help="Recorded in the audit log and, unless a security investigation, told to the owner." maxLength={500} />}
          {failure && (
            <p className="notice notice--error" role="alert">
              {failure}
            </p>
          )}
        </div>
      </Dialog>
      <StepUp open={askSignIn} onClose={() => setAskSignIn(false)} />
    </>
  )
}

const kinds: Record<string, string> = { reserved: 'Reserved', redirect: 'Redirects after a rename', cooldown: 'Cooldown after a site ended' }

/** Names admins hold, old names redirecting, and ended sites' names on cooldown (spec §24.4). */
function Names() {
  const loaded = useLoad(() => getJSON<{ names: HeldSiteName[]; builtin: string[] }>('/api/admin/site-names'))
  const groups = useLoad(() => getJSON<{ groups: Group[] }>('/api/admin/groups'))
  const [name, setName] = useState('')
  const [group, setGroup] = useState('')
  const [reason, setReason] = useState('')
  const [failure, setFailure] = useState<string>()
  const [busy, setBusy] = useState<string>()
  const run = async (what: string, call: () => Promise<unknown>) => {
    setBusy(what)
    setFailure(undefined)
    try {
      await call()
      loaded.retry()
      if (what === 'reserve') setName('')
    } catch (e) {
      setFailure((e instanceof ApiError && e.detail) || 'That didn’t work. Check your connection and try again.')
    } finally {
      setBusy(undefined)
    }
  }
  return (
    <section className="hosting__section" aria-label="Names" data-tour="hosting-names">
      <form
        className="host-form host-form--inline"
        onSubmit={(e) => {
          e.preventDefault()
          run('reserve', () => sendJSON('POST', '/api/admin/site-names', { name, reason, ...(group && { group }) }))
        }}
      >
        <TextField label="Name" value={name} onChange={(e) => setName(e.target.value.toLowerCase())} spellCheck={false} />
        <Select label="For" value={group} onChange={(e) => setGroup(e.target.value)} help="A group's members may still use it.">
          <option value="">Nobody</option>
          {groups.status === 'ready' &&
            groups.data.groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
        </Select>
        <TextField label="Reason" value={reason} onChange={(e) => setReason(e.target.value)} />
        <Button type="submit" variant="primary" loading={busy === 'reserve'} disabled={name.length < 3}>
          Reserve
        </Button>
      </form>
      {failure && (
        <p className="notice notice--error" role="alert">
          {failure}
        </p>
      )}
      {loaded.status === 'loading' && <Skeleton label="Loading the names" lines={5} />}
      {loaded.status === 'error' && (
        <ErrorState title="Unable to load the names" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      )}
      {loaded.status === 'ready' && (
        <>
          {loaded.data.names.length === 0 ? (
            <EmptyState title="No names held">Reserved names, old names redirecting after a rename, and ended sites’ names on cooldown show here.</EmptyState>
          ) : (
            <ul className="rows" aria-label="Held names">
              {loaded.data.names.map((n) => (
                <li key={n.name} className="rows__split">
                  <div>
                    <span className="rows__title">
                      {n.name}
                      <StatusBadge tone={n.kind === 'reserved' ? 'info' : 'neutral'}>{kinds[n.kind] ?? n.kind}</StatusBadge>
                    </span>
                    <span className="rows__meta">
                      {[n.group_name && `For ${n.group_name}`, n.reason, n.until && `until ${day(new Date(n.until))}`].filter(Boolean).join(' · ')}
                    </span>
                  </div>
                  <Button variant="ghost" loading={busy === n.name} onClick={() => run(n.name, () => sendJSON('DELETE', `/api/admin/site-names/${n.name}`))}>
                    Release
                  </Button>
                </li>
              ))}
            </ul>
          )}
          <p className="igloo-page__muted">Always reserved: {loaded.data.builtin.join(', ')}.</p>
        </>
      )}
    </section>
  )
}
