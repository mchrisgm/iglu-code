import { useEffect, useId, useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import type { components } from '../api/schema'
import { Button, Checkbox, StatusBadge, TextField, Time } from '../components'
import { FileViewer } from './FileViewer'
import './live.css'
import { PersonPicker } from './PersonPicker'
import { dateFormat } from '../time'

export type Quarantined = components['schemas']['QuarantinedIgloo']
type Bundle = components['schemas']['ForensicBundle']

const shortTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format
const failure = (e: unknown) => (e instanceof ApiError && e.detail) || 'That did not work. Check your connection and try again.'

/** Admin → Operations: quarantined igloos and their release, hold, quota and destroy controls (spec §15.2). */
export function QuarantineSection({ igloos, permissions, stopByDefault, reload }: { igloos: Quarantined[]; permissions: string[]; stopByDefault: boolean; reload: () => void }) {
  const security = permissions.includes('igloos.quarantine')
  return (
    <>
      <section aria-labelledby="ops-quarantine">
        <h2 id="ops-quarantine">Quarantine</h2>
        <p className="page__hint">A quarantined igloo has no network but Iglu’s agent, no secrets and a legal hold. Its owner can’t open, start, delete or share it.</p>
        {igloos.length === 0 ? (
          <p className="notice">No igloo is quarantined. Quarantine one from its row in the live console, or all of a person’s below.</p>
        ) : (
          <ul className="rows" aria-label="Quarantined igloos" data-tour="ops-quarantined">
            {igloos.map((q) => (
              <QuarantinedRow key={q.igloo_id} q={q} security={security} legal={permissions.includes('igloos.legal_hold')} forensics={permissions.includes('forensics.export')} reload={reload} />
            ))}
          </ul>
        )}
      </section>
      <section aria-labelledby="ops-quarantine-person">
        <h2 id="ops-quarantine-person">Quarantine a person’s igloos</h2>
        <QuarantinePerson stopByDefault={stopByDefault} done={reload} />
      </section>
    </>
  )
}

/** Asks why, then quarantines one igloo: from its row in the live console, or from an alert about it (spec §15.2, §17.4). */
export function QuarantineForm({ igloo, owner, onCancel, onStepUp, onDone }: { igloo: { id: string; name: string }; owner: string; onCancel: () => void; onStepUp: () => void; onDone: (said: string) => void }) {
  const headingId = useId()
  const [reason, setReason] = useState('')
  const [stop, setStop] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  // The box starts as quarantine.stop_by_default says; unticked if that can't be read.
  useEffect(() => {
    getJSON<{ stop_by_default: boolean }>('/api/admin/quarantine').then((d) => setStop(d.stop_by_default), () => {})
  }, [])
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    sendJSON<{ problems?: string[] }>('POST', `/api/admin/igloos/${igloo.id}/quarantine`, { reason: reason.trim(), stop }).then(
      (q) => onDone(`${igloo.name} is quarantined.${q.problems?.length ? ` Some steps need a look: ${q.problems.join('; ')}.` : ''} Operations lists it with its release and hold controls.`),
      (e: unknown) => {
        setBusy(false)
        const { code, detail } = e instanceof ApiError ? e : new ApiError(0)
        if (code === 'step_up_required') onStepUp()
        else setError(detail || `Unable to quarantine ${igloo.name}. Check your connection and try again.`)
      },
    )
  }
  return (
    <form className="live-drawer__confirm" aria-labelledby={headingId} onSubmit={submit}>
      <h3 id={headingId}>Quarantine {igloo.name}?</h3>
      <p>
        Its network is cut to everything but Iglu’s agent, its secrets are removed and a forensic save point is taken. It is put on legal hold, and {owner} sees that it is under review and can’t open, start, delete or share it. Only
        security or an admin can release it. This is recorded in the audit log.
      </p>
      <TextField label="Reason" value={reason} maxLength={500} required onChange={(e) => setReason(e.target.value)} autoComplete="off" />
      <Checkbox label="Also stop it and take a second save point once it has stopped" checked={stop} onChange={(e) => setStop(e.target.checked)} />
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      <div className="page__actions">
        <Button type="button" onClick={onCancel}>
          Cancel
        </Button>
        <Button variant="danger" type="submit" loading={busy} disabled={!reason.trim()}>
          Quarantine
        </Button>
      </div>
    </form>
  )
}

type Doing = 'release' | 'destroy' | 'hold' | 'export' | 'retry' | 'stop' | undefined

const doingText = { release: 'Release', destroy: 'Destroy', hold: 'Put on legal hold', export: 'Write the forensic bundle', retry: 'Try the failed steps again', stop: 'Stop its container' }

function QuarantinedRow({ q, security, legal, forensics, reload }: { q: Quarantined; security: boolean; legal: boolean; forensics: boolean; reload: () => void }) {
  const [doing, setDoing] = useState<Doing>()
  const [reason, setReason] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [viewing, setViewing] = useState(false)
  const open = (d: Doing) => {
    setDoing(d)
    setReason('')
    setConfirm('')
    setError('')
  }
  const send = (method: 'POST' | 'PUT' | 'DELETE', path: string, body?: unknown) =>
    sendJSON(method, `/api/admin/igloos/${q.igloo_id}/${path}`, body).then(() => {
      setDoing(undefined)
      setNotice('')
      reload()
    }, (e) => {
      // A hold removal goes to a second admin; the client has already opened its request.
      if (e instanceof ApiError && e.code === 'change_proposed') setNotice('Sent for approval. The hold comes off when a second admin approves it.')
      else setError(failure(e))
    })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (doing === 'release') send('POST', 'release', { reason: reason.trim() })
    if (doing === 'destroy') send('POST', 'destroy', { reason: reason.trim(), confirm: confirm.trim() })
    if (doing === 'hold') send('PUT', 'legal-hold', { reason: reason.trim() })
    // Quarantining it again runs the steps that failed.
    // With stop it also stops a container left running.
    if (doing === 'retry' || doing === 'stop')
      sendJSON('POST', `/api/admin/igloos/${q.igloo_id}/quarantine`, { reason: reason.trim(), stop: doing === 'stop' }).then(() => {
        setDoing(undefined)
        reload()
      }, (e) => setError(failure(e)))
    if (doing === 'export')
      sendJSON<Bundle>('POST', `/api/admin/igloos/${q.igloo_id}/forensic-export`, { reason: reason.trim() }).then((b) => {
        setDoing(undefined)
        setNotice(`Written on the Iglu host: ${b.file} (SHA-256 ${b.sha256}).${b.not_included.length ? ` Not included: ${b.not_included.map((m) => `${m.what} (${m.why})`).join('; ')}.` : ''}`)
      }, (e) => setError(failure(e)))
  }
  return (
    <li className="rows__split" data-tour="ops-quarantined-row">
      <div className="rows__grow">
        <div className="rows__title">
          <span>
            {q.name} · {q.owner_name}
          </span>
          {q.legal_hold && <StatusBadge tone="danger">Legal hold</StatusBadge>}
          {q.quota_excluded && <StatusBadge tone="neutral">Not counted toward quota</StatusBadge>}
        </div>
        <div className="rows__meta">
          <span>
            Since <Time at={q.at}>{shortTime(new Date(q.at))}</Time>
          </span>
          <span>Reason: {q.reason}</span>
          <span>{q.snapshots.length ? `Forensic save points: ${q.snapshots.join(', ')}` : 'No forensic save point'}</span>
          <span>{q.secrets_cleared ? 'Secrets removed' : 'Secrets not removed'}</span>
        </div>
        {(q.problems ?? []).length > 0 && <p className="notice notice--error">Steps that need a look: {q.problems?.join('; ')}</p>}
        {notice && (
          <p className="notice" role="status">
            {notice}
          </p>
        )}
        {doing && (
          <form className="page__form" onSubmit={submit} aria-label={`${doingText[doing]} ${q.name}`}>
            <p>
              {
                {
                  release: `${q.name} becomes saved, never running, and gets a new agent token. Its forensic save points are kept.`,
                  destroy: `${q.name} and its disk are deleted for good. Type its name to confirm.`,
                  hold: `${q.name} can’t be deleted, and its save points are kept, until a second admin approves removing the hold.`,
                  stop: `${q.name}’s container shuts down and a second forensic save point is taken. What is only in memory is lost. It stays quarantined.`,
                  retry: `Iglu cuts ${q.name}’s network, revokes its agent token and removes its secrets again, whichever of these failed.`,
                  export: `A signed bundle of ${q.name}’s settings, save points, events, audit events and egress is written on the Iglu host, not downloaded. The export is audited.`,
                }[doing]
              }
            </p>
            <TextField label="Reason" required maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} />
            {doing === 'destroy' && <TextField label={`Type ${q.name}`} required value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" />}
            {error && (
              <p className="notice notice--error" role="alert">
                {error}
              </p>
            )}
            <div className="page__actions">
              <Button type="button" onClick={() => open(undefined)}>
                Cancel
              </Button>
              <Button type="submit" variant={doing === 'destroy' ? 'danger' : 'primary'} disabled={!reason.trim() || (doing === 'destroy' && confirm.trim() !== q.name)}>
                {doingText[doing]}
              </Button>
            </div>
          </form>
        )}
        {!doing && error && (
          <p className="notice notice--error" role="alert">
            {error}
          </p>
        )}
      </div>
      {(security || forensics) && !doing && (
        <div className="page__actions" role="group" aria-label={`Actions for ${q.name}`}>
          {security && (q.problems ?? []).length > 0 && (
            <Button onClick={() => open('retry')} data-tour="ops-quarantine-retry">
              Try again
            </Button>
          )}
          {security && q.was === 'running' && !q.snapshots.some((n) => n.endsWith('-stopped')) && (
            <Button onClick={() => open('stop')} data-tour="ops-quarantine-stop">
              Stop container
            </Button>
          )}
          {security && (
            <Button onClick={() => open('release')} data-tour="ops-release">
              Release
            </Button>
          )}
          {forensics && (
            <Button variant="ghost" onClick={() => setViewing(true)} data-tour="ops-view-files">
              Files
            </Button>
          )}
          {forensics && (
            <Button variant="ghost" onClick={() => open('export')} data-tour="ops-forensic-export">
              Forensic bundle
            </Button>
          )}
          {security && (
            <Button variant="ghost" onClick={() => send('PUT', 'quota-exclusion', { excluded: !q.quota_excluded })}>
              {q.quota_excluded ? 'Count toward quota' : 'Exclude from quota'}
            </Button>
          )}
          {legal && q.legal_hold && (
            <Button variant="ghost" onClick={() => send('DELETE', 'legal-hold')} data-tour="ops-remove-hold">
              Remove legal hold
            </Button>
          )}
          {legal && !q.legal_hold && (
            <Button variant="ghost" onClick={() => open('hold')}>
              Put on legal hold
            </Button>
          )}
          {security && !q.legal_hold && (
            <Button variant="danger" onClick={() => open('destroy')}>
              Destroy
            </Button>
          )}
        </div>
      )}
      {viewing && <FileViewer igloo={q.igloo_id} name={q.name} onClose={() => setViewing(false)} />}
    </li>
  )
}

function QuarantinePerson({ stopByDefault, done }: { stopByDefault: boolean; done: () => void }) {
  const [person, setPerson] = useState({ id: '', name: '' })
  const [reason, setReason] = useState('')
  const [stop, setStop] = useState(stopByDefault)
  const [error, setError] = useState('')
  const [result, setResult] = useState('')
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setError('')
    sendJSON<{ quarantined: Quarantined[]; failed: { name: string; error: string }[] }>('POST', `/api/admin/users/${person.id}/quarantine`, { reason: reason.trim(), stop }).then((r) => {
      const failed = r.failed.map((f) => `${f.name}: ${f.error}`).join('; ')
      setResult(`${r.quarantined.length} of ${person.name}’s igloos quarantined.${failed ? ` Not quarantined: ${failed}.` : ''}`)
      setReason('')
      done()
    }, (e) => setError(failure(e)))
  }
  return (
    <form className="page__form" onSubmit={submit} aria-label="Quarantine a person’s igloos" data-tour="ops-quarantine-person">
      <PersonPicker value={person.id} currentName={person.name} onChange={(id, name) => setPerson({ id, name })} />
      <TextField label="Reason" required maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} />
      <Checkbox label="Also stop each one and take a second save point once it has stopped" checked={stop} onChange={(e) => setStop(e.target.checked)} />
      {error && (
        <p className="notice notice--error" role="alert">
          {error}
        </p>
      )}
      {result && (
        <p className="notice" role="status">
          {result}
        </p>
      )}
      <div className="page__actions">
        <Button type="submit" variant="danger" disabled={!person.id || !reason.trim()}>
          Quarantine every igloo
        </Button>
      </div>
    </form>
  )
}
