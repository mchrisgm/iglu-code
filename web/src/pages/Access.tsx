import { useId, useState, type FormEvent } from 'react'
import { ApiError, getJSON, post, sendJSON, type AccessRequest, type Entitlement, type SettingCategory, type SettingDefinition } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Icon, StatusBadge, TextField, Time } from '../components'
import { daysWords, locked, requestState } from './accessView'
import { decidedBy, fromWords } from './policyView'
import { SettingControl } from './SettingControl'
import { parse, toInput, type Input } from './settingsEdit'
import { showValue } from './settingsView'
import { Ticket } from './Ticket'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

type Fields = { max_days: number; fields: SettingDefinition[]; categories: SettingCategory[] }

const dateTime = dateFormat({ dateStyle: 'medium', timeStyle: 'short' })
const at = (iso: string) => <Time at={iso}>{dateTime.format(new Date(iso))}</Time>

/**
 * What you can use, with a lock on what you cannot and Request access on
 * everything you could ask for (spec §5.5), and your requests below.
 */
export function Access() {
  const load = useLoad(() => Promise.all([getJSON<{ fields: Entitlement[] }>('/api/entitlements'), getJSON<Fields>('/api/me/access-requests/fields')]))
  const [asking, setAsking] = useState<SettingDefinition>()
  const [round, setRound] = useState(0) // a new request reloads the list of requests
  if (load.status === 'loading') return null
  if (load.status === 'error') {
    // The Shell sends a signed-out person to sign in.
    if (load.error.status === 401) return null
    return (
      <section aria-labelledby="access-heading">
        <h2 id="access-heading">What you can use</h2>
        <ErrorState title="Can’t load what you can use" onRetry={load.retry}>
          Check your connection and try again.
        </ErrorState>
      </section>
    )
  }
  const [{ fields: mine }, offer] = load.data
  const value = new Map(mine.map((e) => [e.key, e]))
  return (
    <>
      <section aria-labelledby="access-heading" data-tour="profile-access">
        <h2 id="access-heading">What you can use</h2>
        <p className="page__hint">
          What your groups give you, and where each value comes from. A lock marks a feature you don’t have. Request access to ask the owners of your groups for more, for a
          few days.
        </p>
        <div>
          {offer.categories.map((category) => {
            const defs = offer.fields.filter((d) => d.category === category.id && value.has(d.key))
            if (defs.length === 0) return null
            const closed = defs.filter((d) => locked(d, value.get(d.key)?.value)).length
            return (
              <details key={category.id} className="tree">
                <summary>
                  <Icon name="chevron" className="tree__chevron" />
                  <span className="tree__name">{category.name}</span>
                  <span className="rows__source">{closed > 0 ? `${closed} locked` : 'Nothing locked'}</span>
                </summary>
                <ul className="rows" aria-label={category.name}>
                  {defs.map((d) => {
                    const e = value.get(d.key) as Entitlement
                    const isLocked = locked(d, e.value)
                    return (
                      <li key={d.key} className="rows__split">
                        <div className="rows__grow">
                          <div className="rows__title">
                            {isLocked && <Icon name="lock" aria-hidden="true" />}
                            <span>{d.label}</span>
                            {isLocked && <span className="rows__source">Locked</span>}
                          </div>
                          <p className="settings__line">
                            <strong>{showValue({ ...d, sensitive: false }, e.value)}</strong>
                          </p>
                          <div className="rows__meta">
                            <span>{fromWords(decidedBy(e))}</span>
                          </div>
                        </div>
                        <Button aria-label={`Request access to ${d.label}`} onClick={() => setAsking(d)} data-tour={`request-${d.key}`}>
                          Request access
                        </Button>
                      </li>
                    )
                  })}
                </ul>
              </details>
            )
          })}
        </div>
        {asking && (
          <RequestAccess
            key={asking.key}
            def={asking}
            current={value.get(asking.key)?.value}
            maxDays={offer.max_days}
            onClose={() => setAsking(undefined)}
            onDone={() => {
              setAsking(undefined)
              setRound((n) => n + 1)
            }}
          />
        )}
      </section>
      <MyRequests key={round} defs={offer.fields} asked={round > 0} />
    </>
  )
}

/** Asking for one field's value, why, and for how long (spec §5.5). */
export function RequestAccess({ def, current, maxDays, onClose, onDone }: { def: SettingDefinition; current: unknown; maxDays: number; onClose: () => void; onDone: () => void }) {
  const formId = useId()
  const [input, setInput] = useState<Input>(() => toInput({ ...def, sensitive: false }, current))
  const [justification, setJustification] = useState('')
  const [days, setDays] = useState(String(Math.min(7, maxDays)))
  const [asked, setAsked] = useState(false) // Send was pressed: say what is missing
  const [busy, setBusy] = useState(false)
  const [refused, setRefused] = useState<{ field?: string; detail: string }>()
  const parsed = parse(def, input)
  const n = Number(days)
  const daysProblem = Number.isInteger(n) && n >= 1 && n <= maxDays ? undefined : `Enter 1 to ${daysWords(maxDays)}.`
  const why = justification.trim()

  const send = (event: FormEvent) => {
    event.preventDefault()
    setAsked(true)
    setRefused(undefined)
    if (!('value' in parsed) || daysProblem || !why) return
    setBusy(true)
    sendJSON<AccessRequest>('POST', '/api/me/access-requests', { field: def.key, value: parsed.value, justification: why, days: n }).then(onDone, (error: unknown) => {
      setBusy(false)
      const { detail, details } = error instanceof ApiError ? error : new ApiError(0)
      setRefused({ field: typeof details.field === 'string' ? details.field : undefined, detail: detail || 'Unable to send the request. Check your connection and try again.' })
    })
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title={`Request access to ${def.label}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} data-tour="request-access-send">
            Send request
          </Button>
        </>
      }
    >
      <p className="page__hint">{def.help}</p>
      <form id={formId} className="page__form" onSubmit={send} noValidate>
        <SettingControl
          def={{ ...def, sensitive: false }}
          input={input}
          problem={(asked && 'problem' in parsed && parsed.problem) || (refused?.field === 'value' ? refused.detail : undefined)}
          onInput={setInput}
        />
        <TextField
          label="Why you need it"
          help="The owners of your groups read this when they decide."
          error={(asked && !why && 'Say why you need it.') || (refused?.field === 'justification' ? refused.detail : undefined)}
          value={justification}
          onChange={(e) => setJustification(e.target.value)}
          maxLength={1000}
          required
        />
        <TextField
          label="For how many days"
          help={`Up to ${daysWords(maxDays)}. It ends by itself.`}
          error={(asked && daysProblem) || (refused?.field === 'days' ? refused.detail : undefined)}
          value={days}
          onChange={(e) => setDays(e.target.value)}
          inputMode="numeric"
          required
        />
      </form>
      {refused && !['value', 'justification', 'days'].includes(refused.field ?? '') && (
        <p className="notice notice--error" role="alert">
          {refused.detail}
        </p>
      )}
    </Dialog>
  )
}

/** Your access requests, newest first, with Withdraw on an open one. */
function MyRequests({ defs, asked }: { defs: SettingDefinition[]; asked: boolean }) {
  const list = useLoad(() => getJSON<{ requests: AccessRequest[] }>('/api/me/access-requests'))
  const [withdrawing, setWithdrawing] = useState<string>()
  const [failed, setFailed] = useState<string>()
  const labelOf = (key: string) => defs.find((d) => d.key === key)
  const withdraw = (id: string) => {
    setWithdrawing(id)
    setFailed(undefined)
    post(`/api/me/access-requests/${id}/withdraw`).then(
      () => {
        setWithdrawing(undefined)
        list.retry()
      },
      (error: unknown) => {
        setWithdrawing(undefined)
        setFailed((error instanceof ApiError && error.detail) || 'Unable to withdraw the request. Check your connection and try again.')
      },
    )
  }
  return (
    <section aria-labelledby="requests-heading" data-tour="profile-access-requests">
      <h2 id="requests-heading">Your access requests</h2>
      {asked && (
        <p className="notice" role="status">
          Request sent. The owners of your groups decide first, then helpdesk after two business days.
        </p>
      )}
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
      {list.status === 'loading' ? null : list.status === 'error' ? (
        <ErrorState title="Can’t load your requests" onRetry={list.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : list.data.requests.length === 0 ? (
        <EmptyState title="No requests yet">When you need a locked feature, choose Request access beside it above.</EmptyState>
      ) : (
        <ul className="rows" aria-labelledby="requests-heading">
          {list.data.requests.map((r) => {
            const d = labelOf(r.field)
            const state = requestState(r)
            return (
              <li key={r.id} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <span>{d?.label ?? r.field}</span>
                    <StatusBadge tone={state.tone}>{state.word}</StatusBadge>
                  </div>
                  <p className="settings__line">
                    <strong>{`${d ? showValue({ ...d, sensitive: false }, r.value) : JSON.stringify(r.value)}, for ${daysWords(r.days)}`}</strong>
                  </p>
                  <div className="rows__meta">
                    <span>Asked {at(r.created_at)}</span>
                    {r.decided_by && <span>Decided by {r.decided_by}</span>}
                    {r.status === 'approved' && r.grant_expires_at && <span>Until {at(r.grant_expires_at)}</span>}
                  </div>
                  <p className="rows__source">{r.justification}</p>
                  {r.note && <p className="rows__source">Note: {r.note}</p>}
                  <Ticket ticket={r.ticket} />
                </div>
                {r.status === 'pending' && (
                  <Button variant="ghost" aria-label={`Withdraw the request for ${d?.label ?? r.field}`} loading={withdrawing === r.id} onClick={() => withdraw(r.id)}>
                    Withdraw
                  </Button>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
