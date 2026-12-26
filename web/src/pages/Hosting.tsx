import { useEffect, useId, useMemo, useState } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, ButtonLink, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import {
  allowedExposures,
  draftOf,
  exposureNames,
  formOf,
  keptAwakeNote,
  latestEnd,
  line,
  stateOf,
  linkTarget,
  suggestName,
  summary,
  typeNames,
  type Candidate,
  type DetectedPort,
  type Form,
  type HostingLimits,
  type HostingLink,
  type Site,
  type SiteNameCheck,
  folderText,
} from './hostingView'
import { useLoad } from './useLoad'
import './hosting.css'
import { SwitchedOff, useAtHome } from './atHome'
import { Locked } from './Locked'
import { Nudge } from './Nudge'
import { siteStart, type IglooSetup } from './repoSetupView'

type Sites = { sites: Site[]; limits: HostingLimits }

/** The igloo page's Hosting tab (spec §24.6): detected servers, hosting a folder, and the igloo's sites. */
export function HostingTab({ iglooId, running, setup, open, onOpened }: { iglooId: string; running: boolean; setup?: IglooSetup; open?: HostingLink; onOpened?: () => void }) {
  const atHome = useAtHome()
  const loaded = useLoad(() => getJSON<Sites>(`/api/igloos/${iglooId}/sites`))
  const [dialog, setDialog] = useState<{ start?: Partial<Form>; site?: Site }>()
  const [refused, setRefused] = useState('')
  // An editor's deep link (spec §12.20): name a port, or change a site. A port already hosted opens its site.
  useEffect(() => {
    if (!open || loaded.status !== 'ready') return
    const target = linkTarget(open, loaded.data.sites, loaded.data.limits)
    if (typeof target === 'string') {
      setRefused(target)
      onOpened?.()
    } else setDialog(target)
  }, [open, loaded.status])
  const close = () => {
    setDialog(undefined)
    onOpened?.()
  }
  if (loaded.status === 'loading') return <Skeleton label="Loading the igloo’s sites" lines={6} />
  if (loaded.status === 'error') {
    return (
      <ErrorState title="Unable to load the igloo’s sites" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  }
  const { sites, limits } = loaded.data
  if (!limits.enabled) {
    return (
      <EmptyState title={atHome ? 'Websites are switched off' : 'Hosting isn’t part of your access'}>
        {atHome ? <SwitchedOff feature="Websites" /> : 'Your policies don’t let you host sites from igloos. Ask your admin if you need to share an app.'}
      </EmptyState>
    )
  }
  const full = limits.sites >= limits.max_sites
  // A site its repository suggests stays a suggestion until something is hosted at its port.
  const suggestions = setup?.sites.filter((x) => !sites.some((s) => s.port === x.port)) ?? []
  const folderType = limits.types.includes('static_live') ? 'static_live' : limits.types.includes('static_snapshot') ? 'static_snapshot' : undefined
  return (
    <div className="hosting" data-tour="igloo-hosting">
      <Nudge feature="hosting" tutorial="host-web-app" />
      {refused && (
        <p className="notice notice--error" role="alert">
          {refused}
        </p>
      )}
      {!limits.zone && <p className="notice">Hosting has no web zone yet, so sites can’t get an address. {atHome ? 'Set one under Home settings → Advanced → Settings.' : 'An admin sets one in Settings → Hosting & web names.'}</p>}
      {limits.types.includes('live_port') && <Detected key={String(running)} iglooId={iglooId} running={running} sites={sites} full={full} onName={(p) => setDialog({ start: { type: 'live_port', port: String(p.port), name: suggestName(p) } })} />}
      {limits.types.includes('live_port') && setup && suggestions.length > 0 && (
        <section aria-labelledby="suggested-sites-title" className="hosting__section" data-tour="hosting-suggested">
          <h2 id="suggested-sites-title">Suggested by {setup.repo}</h2>
          <ul className="rows" aria-label="Suggested sites">
            {suggestions.map((s) => (
              <li key={s.port} className="rows__split">
                <div>
                  <span className="rows__title">{s.label}</span>
                  <span className="rows__meta">
                    Port {s.port}
                    {s.start && (
                      <>
                        , served by <code>{line(s.start)}</code>
                      </>
                    )}
                  </span>
                </div>
                <Button onClick={() => setDialog({ start: siteStart(s, setup, limits.managed_processes) })} disabled={full}>
                  Host it…
                  <span className="visually-hidden"> {s.label}</span>
                </Button>
              </li>
            ))}
          </ul>
        </section>
      )}
      <section aria-labelledby="sites-title" className="hosting__section" data-tour="hosting-sites">
        <div className="igloo-page__section-head">
          <h2 id="sites-title">Sites</h2>
          {folderType && (
            <Button onClick={() => setDialog({ start: { type: folderType } })} disabled={full} data-tour="hosting-folder">
              Host a folder
            </Button>
          )}
        </div>
        <p className="igloo-page__muted">
          {limits.sites} of {limits.max_sites} sites you may have.{' '}
          {atHome ? 'Only you can open them.' : `Sites here follow this igloo’s rules: shown to ${exposureNames[limits.max_exposure].replace(/^\w/, (c) => c.toLowerCase())} at most. ${limits.exposure_why ?? ''}`}
        </p>
        <Locked tutorials={limits.locked_tutorials ?? []} />
        {sites.length === 0 ? (
          <EmptyState title="No sites yet">Name a server running in the igloo, or host a folder, to {atHome ? 'open it at an address of its own' : 'share it on the firm network under a web name'}.</EmptyState>
        ) : (
          <ul className="rows" aria-label="This igloo’s sites">
            {sites.map((s) => (
              <li key={s.id} className="rows__split">
                <div>
                  <div className="rows__title">
                    <Link to={`/sites/${s.id}`}>{s.name}</Link>
                    <StatusBadge tone={stateOf(s.state).tone}>{stateOf(s.state).label}</StatusBadge>
                  </div>
                  <span className="rows__meta">
                    {typeNames[s.type]}
                    {s.port ? ` · port ${s.port}` : s.folder ? ` · ${folderText(s.folder)}` : ''} · {s.summary}
                  </span>
                </div>
                <a href={s.address} target="_blank" rel="noreferrer" className="hosting__address">
                  {s.address}
                </a>
              </li>
            ))}
          </ul>
        )}
      </section>
      {dialog && <HostDialog iglooId={iglooId} limits={limits} start={dialog.start} site={dialog.site} onClose={close} onSaved={() => {
            close()
            loaded.retry()
          }} />}
    </div>
  )
}

/** The servers listening in the running igloo, with a private preview and a way to name each (spec §24.6). */
function Detected({ iglooId, running, sites, full, onName }: { iglooId: string; running: boolean; sites: Site[]; full: boolean; onName: (p: DetectedPort) => void }) {
  const loaded = useLoad(() => (running ? getJSON<{ ports: DetectedPort[] }>(`/api/igloos/${iglooId}/ports`) : Promise.resolve(undefined)))
  let body
  if (!running) body = <EmptyState title="Not running">Start the igloo to see the servers running in it.</EmptyState>
  else if (loaded.status === 'loading') body = <Skeleton label="Looking for servers" lines={3} />
  else if (loaded.status === 'error')
    body = (
      <ErrorState title="Can’t list the servers" onRetry={loaded.retry}>
        {loaded.error.detail || 'The igloo didn’t answer. Try again in a moment.'}
      </ErrorState>
    )
  else if (!loaded.data?.ports.length) body = <EmptyState title="Nothing is listening">Start your app in the igloo, then look again.</EmptyState>
  else
    body = (
      <ul className="rows" aria-label="Detected servers">
        {loaded.data.ports.map((p) => {
          const hosted = sites.find((s) => s.port === p.port)
          return (
            <li key={p.port} className="rows__split">
              <div>
                <span className="rows__title">
                  {p.port} · {p.process || 'unknown'}
                </span>
                {p.bound_to_localhost && <span className="rows__meta">Listens on localhost only; Iglu relays it.</span>}
              </div>
              <div className="page__actions">
                <ButtonLink href={`/api/igloos/${iglooId}/open?port=${p.port}`} target="_blank" rel="noreferrer" variant="ghost">
                  Preview
                </ButtonLink>
                {hosted ? (
                  <Link to={`/sites/${hosted.id}`}>Hosted as {hosted.name}</Link>
                ) : (
                  <Button onClick={() => onName(p)} disabled={full}>
                    Name it…
                  </Button>
                )}
              </div>
            </li>
          )
        })}
      </ul>
    )
  return (
    <section aria-labelledby="detected-title" className="hosting__section" data-tour="hosting-detected">
      <div className="igloo-page__section-head">
        <h2 id="detected-title">Detected servers</h2>
        {running && (
          <Button variant="ghost" onClick={loaded.retry}>
            Look again
          </Button>
        )}
      </div>
      {body}
    </section>
  )
}

/** Fields a refusal's code points at, so its message shows by the field. */
const fieldOf: Record<string, keyof Form> = {
  name: 'name',
  port: 'port',
  folder: 'folder',
  process: 'command',
  exposure: 'exposure',
  audience: 'users',
  expiry: 'expires',
  health_path: 'healthPath',
  index_file: 'indexFile',
}

/** The host dialog (spec §24.6): a new site from start, or a change to site. */
export function HostDialog({ iglooId, limits, start = {}, site, onClose, onSaved }: { iglooId: string; limits: HostingLimits; start?: Partial<Form>; site?: Site; onClose: () => void; onSaved: (s: Site) => void }) {
  const [f, setF] = useState(() => {
    const form = formOf(limits, start, site)
    return site ? form : { ...form, ...withEnd(limits, form, form.exposure) }
  })
  const [groupNames, setGroupNames] = useState<string[]>([])
  const [failure, setFailure] = useState<ApiError>()
  const [saving, setSaving] = useState(false)
  const envId = useId()
  const set = (patch: Partial<Form>) => setF((old) => ({ ...old, ...patch }))
  const check = useNameCheck(f.name, site?.id)
  const latest = latestEnd(limits, f.exposure)
  const errorAt = (field: keyof Form) => (failure && fieldOf[failure.code] === field ? failure.detail : undefined)
  const live = f.type !== 'static_snapshot'

  const save = async () => {
    setSaving(true)
    setFailure(undefined)
    try {
      const saved = await sendJSON<Site>(site ? 'PATCH' : 'POST', site ? `/api/sites/${site.id}` : `/api/igloos/${iglooId}/sites`, draftOf(f))
      onSaved(saved)
    } catch (e) {
      setFailure(e instanceof ApiError ? e : new ApiError(0))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog
      open
      size="large"
      onClose={onClose}
      title={site ? `Change ${site.name}` : 'Host a site'}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={saving} onClick={save} disabled={check?.available === false} data-tour="host-save">
            {site ? 'Save changes' : 'Host it'}
          </Button>
        </>
      }
    >
      <div className="host-form" data-tour="host-dialog">
        <Select label="What to host" value={f.type} onChange={(e) => set({ type: e.target.value })} disabled={!!site}>
          {limits.types.map((t) => (
            <option key={t} value={t}>
              {typeNames[t]}
            </option>
          ))}
        </Select>
        {f.type === 'live_port' ? (
          <>
            <TextField label="Port" inputMode="numeric" value={f.port} onChange={(e) => set({ port: e.target.value.replace(/\D/g, '') })} error={errorAt('port')} help={`Allowed: ${limits.ports.join(', ') || 'none'}.`} />
            {limits.managed_processes && (
              <TextField
                label="Start command (optional)"
                value={f.command}
                onChange={(e) => set({ command: e.target.value })}
                error={errorAt('command')}
                help="Iglu keeps it running and restarts it if it stops, such as streamlit run app.py. Leave it empty if you start the app yourself."
              />
            )}
            {limits.managed_processes && f.command.trim() !== '' && (
              <>
                <TextField label="Working folder (optional)" value={f.workdir} onChange={(e) => set({ workdir: e.target.value })} help="Inside the work folder, such as dashboards/fx." />
                <div className="field">
                  <label className="field__label" htmlFor={envId}>
                    Environment variables (optional)
                  </label>
                  <textarea id={envId} className="field__input field__input--area" rows={3} spellCheck={false} value={f.env} aria-describedby={`${envId}-note`} onChange={(e) => set({ env: e.target.value })} />
                  <p id={`${envId}-note`} className="field__help">
                    One NAME=value on each line. Don’t put secrets here.
                  </p>
                </div>
              </>
            )}
          </>
        ) : (
          <>
          <TextField
            label="Folder"
            value={f.folder}
            onChange={(e) => set({ folder: e.target.value })}
            error={errorAt('folder')}
            help={f.type === 'static_snapshot' ? 'Inside the work folder, such as reports/q3. Publish copies it; the copy stays online while the igloo sleeps.' : 'Inside the work folder, such as reports/q3. It is served as it changes.'}
          />
          <TextField label="Index file" value={f.indexFile} onChange={(e) => set({ indexFile: e.target.value })} error={errorAt('indexFile')} help="Answers for a folder." />
          <Checkbox label="Single-page app" checked={f.spaFallback} onChange={(e) => set({ spaFallback: e.target.checked })} note="A missing page answers with the index file instead of “not found”." />
          </>
        )}
        <TextField
          label="Name"
          value={f.name}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => set({ name: e.target.value.toLowerCase() })}
          error={errorAt('name') ?? (check && !check.available ? check.problem : undefined)}
          help={check?.available ? (check.address ? `Its address: ${check.address}` : 'This name is free.') : '3 to 40 lowercase letters, digits and hyphens.'}
          data-tour="host-name"
        />
        <Select label="Who can open it" value={f.exposure} onChange={(e) => set(withEnd(limits, f, e.target.value))} error={errorAt('exposure')} help={limits.exposure_why}>
          {allowedExposures(limits).map((x) => (
            <option key={x} value={x}>
              {exposureNames[x]}
            </option>
          ))}
        </Select>
        {f.exposure === 'private' && limits.in_project && (
          <Checkbox label="Include project collaborators" checked={f.collaborators} onChange={(e) => set({ collaborators: e.target.checked })} note="People in this igloo’s project can open it too." />
        )}
        {f.exposure === 'iglu_users' && (
          <AudiencePicker iglooId={iglooId} users={f.users} groups={f.groups} error={errorAt('users')} onChange={(users, groups) => set({ users, groups })} onGroupNames={setGroupNames} />
        )}
        <TextField
          label="Ends on"
          type="date"
          value={f.expires}
          max={latest || undefined}
          onChange={(e) => set({ expires: e.target.value })}
          error={errorAt('expires')}
          help={latest ? `Shown to ${exposureNames[f.exposure].replace(/^\w/, (c) => c.toLowerCase())}, a site lasts ${limits.max_days[f.exposure]} days at most. Empty ends it then.` : 'Optional. Empty keeps it until you end it.'}
        />
        {live && (
          <TextField label="Health check path" value={f.healthPath} onChange={(e) => set({ healthPath: e.target.value })} error={errorAt('healthPath')} help="Iglu asks it regularly; three failures in a row mark the site down." />
        )}
        <fieldset className="host-form__options">
          <legend>Options</legend>
          {live && limits.keep_awake !== 'off' && (
            <Checkbox label="Keep the igloo awake" checked={f.keepAwake} onChange={(e) => set({ keepAwake: e.target.checked })} note={keptAwakeNote(limits)} />
          )}
          {live && limits.wake_on_request && (
            <Checkbox label="Wake on request" checked={f.wakeOnRequest} onChange={(e) => set({ wakeOnRequest: e.target.checked })} note="A visit starts the sleeping igloo; viewers wait on a page that retries." />
          )}
          <Checkbox
            label="Pass viewer identity to the app"
            checked={f.passIdentity}
            onChange={(e) => set({ passIdentity: e.target.checked })}
            note="Sends an X-Iglu-Viewer header with the viewer’s sign-in name and display name."
          />
          <Checkbox label="Allow embedding in Iglu pages" checked={f.allowEmbed} onChange={(e) => set({ allowEmbed: e.target.checked })} note="Otherwise no page may put this site in a frame." />
        </fieldset>
        {!(f.type === 'live_port') && limits.csp_sources.length > 0 && (
          <fieldset className="host-form__options">
            <legend>Other places the pages may load from</legend>
            {limits.csp_sources.map((s) => (
              <Checkbox key={s} label={s} checked={f.csp.includes(s)} onChange={(e) => set({ csp: e.target.checked ? [...f.csp, s] : f.csp.filter((x) => x !== s) })} />
            ))}
          </fieldset>
        )}
        <p className="host-form__summary" aria-live="polite" data-tour="host-summary">
          {summary(f, groupNames)}
        </p>
        {failure && !fieldOf[failure.code] && (
          <p className="notice notice--error" role="alert">
            {failure.detail || 'Unable to save the site. Check your connection and try again.'}
          </p>
        )}
      </div>
    </Dialog>
  )
}

/** A new exposure, with the end brought within that exposure's longest share, so the form shows the end the site will get. */
function withEnd(limits: HostingLimits, f: Form, exposure: string): Partial<Form> {
  const latest = latestEnd(limits, exposure)
  return { exposure, expires: latest && (!f.expires || f.expires > latest) ? latest : f.expires }
}

/** Checks a name as it is typed, a moment after typing stops (spec §24.4). */
function useNameCheck(name: string, site?: string): SiteNameCheck | undefined {
  const [check, setCheck] = useState<SiteNameCheck>()
  useEffect(() => {
    setCheck(undefined)
    if (name.length < 3) return
    let current = true
    const timer = setTimeout(() => {
      getJSON<SiteNameCheck>(`/api/site-names/${encodeURIComponent(name)}${site ? `?site=${site}` : ''}`).then(
        (c) => current && setCheck(c),
        () => undefined, // the save says what is wrong
      )
    }, 300)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [name, site])
  return check
}

/** Chooses the people and groups an iglu_users site is shown to, among those the owner's policies allow (spec §24.3). */
function AudiencePicker({
  iglooId,
  users,
  groups,
  error,
  onChange,
  onGroupNames,
}: {
  iglooId: string
  users: string[]
  groups: string[]
  error?: string
  onChange: (users: string[], groups: string[]) => void
  onGroupNames: (names: string[]) => void
}) {
  const [q, setQ] = useState('')
  const [found, setFound] = useState<Candidate[]>([])
  const [failed, setFailed] = useState(false)
  const [known, setKnown] = useState<Record<string, Candidate>>({})
  const chosen = useMemo(() => [...groups, ...users], [groups, users])
  useEffect(() => {
    let current = true
    const timer = setTimeout(() => {
      const named = chosen.filter((id) => !known[id]).join(',')
      getJSON<{ candidates: Candidate[] }>(`/api/igloos/${iglooId}/sites/audience?q=${encodeURIComponent(q)}${named ? `&named=${named}` : ''}`).then(
        ({ candidates }) => {
          if (!current) return
          setFound(candidates.filter((c) => c.name.toLowerCase().includes(q.toLowerCase())))
          setKnown((k) => Object.fromEntries([...Object.entries(k), ...candidates.map((c) => [c.id, c])]))
          setFailed(false)
        },
        () => current && setFailed(true),
      )
    }, 250)
    return () => {
      current = false
      clearTimeout(timer)
    }
    // known only fills names in; asking again when it changes would loop.
  }, [q, iglooId, chosen])
  useEffect(() => onGroupNames(groups.map((g) => known[g]?.name).filter((n): n is string => !!n)), [groups, known, onGroupNames])
  const toggle = (c: Candidate) => {
    const list = c.kind === 'group' ? groups : users
    const next = list.includes(c.id) ? list.filter((id) => id !== c.id) : [...list, c.id]
    if (c.kind === 'group') onChange(users, next)
    else onChange(next, groups)
  }
  return (
    <div className="audience" data-tour="host-audience">
      {chosen.length > 0 && (
        <ul className="audience__chosen" aria-label="Chosen">
          {chosen.map((id) => {
            const c = known[id]
            return (
              <li key={id}>
                <span>{c ? `${c.name}${c.kind === 'group' ? ' (group)' : ''}` : 'Someone'}</span>
                <Button variant="ghost" icon="close" aria-label={`Remove ${c?.name ?? 'this choice'}`} onClick={() => c && toggle(c)} />
              </li>
            )
          })}
        </ul>
      )}
      <TextField label="Find people or groups" value={q} onChange={(e) => setQ(e.target.value)} error={error} help={failed ? 'Unable to search right now. Try again in a moment.' : undefined} />
      {found.length > 0 && (
        <ul className="audience__found" aria-label="People and groups you may choose">
          {found
            .filter((c) => !chosen.includes(c.id))
            .slice(0, 8)
            .map((c) => (
              <li key={c.id}>
                <Button variant="ghost" icon="plus" onClick={() => toggle(c)}>
                  {c.kind === 'group' ? `${c.name} (group)` : c.name}
                </Button>
              </li>
            ))}
        </ul>
      )}
    </div>
  )
}
