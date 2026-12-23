import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Dialog, ErrorState, Skeleton, StatusBadge, TextArea, Time } from '../components'
import { dateFormat } from '../time'
import type { Igloo } from './iglooView'
import { PersonPicker } from './PersonPicker'
import { Unsaved, useUnsaved } from './SavePoints'
import { StepUp } from './StepUp'
import { Ticket } from './Ticket'
import { changesOf, offerLine, repoWord, settingLine, stopText, type TransferCheck, type TransferChoices, type TransferOffer } from './iglooTransferView'
import { useLoad } from './useLoad'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

type Person = { id: string; name: string }

type Props = {
  igloo: Pick<Igloo, 'id' | 'name' | 'status'>
  /** The owner's name, when the igloo is someone else's. */
  owner?: string
  onClose: () => void
  /** An offer was made or withdrawn. */
  onChanged?: () => void
}

/** Offers an igloo to someone else (spec §25.2): its owner with a message, an admin with a reason. */
export function Transfer({ igloo, owner, onClose, onChanged }: Props) {
  const loaded = useLoad(() => getJSON<TransferChoices>(`/api/igloos/${igloo.id}/transfer`))
  const [offered, setOffered] = useState<TransferOffer>()
  const [signIn, setSignIn] = useState(false)
  const choices = loaded.status === 'ready' ? loaded.data : undefined
  const filling = !offered && choices?.may
  return (
    <>
      <Dialog open onClose={onClose} title={`Transfer ${igloo.name}`} footer={filling ? undefined : <Button onClick={onClose}>Close</Button>}>
        {loaded.status === 'loading' && <Skeleton label="Checking whether it can be transferred" lines={3} />}
        {loaded.status === 'error' && (
          <ErrorState title={`Can’t transfer ${igloo.name} now`} onRetry={loaded.retry}>
            {loaded.error.detail || 'Check your connection and try again.'}
          </ErrorState>
        )}
        {offered && (
          <p className="notice" role="status">
            Offered to {offered.to.name}, who has until {when(new Date(offered.expires_at))} to accept. {owner ? `${owner} keeps it until then, and has been told.` : 'You keep it until then.'}
          </p>
        )}
        {filling && (
          <OfferForm
            igloo={igloo}
            owner={owner}
            admin={choices.as_admin}
            onCancel={onClose}
            onStepUp={() => setSignIn(true)}
            onOffered={(o) => {
              setOffered(o)
              onChanged?.()
            }}
          />
        )}
        {choices && !choices.may && !offered && (
          <div className="new-igloo__group">
            <p className="notice" data-tour="transfer-refused">
              {choices.why}
              {choices.offer?.status === 'open' && ` The offer ends on ${when(new Date(choices.offer.expires_at))}.`}
            </p>
            {choices.offer?.may_withdraw && (
              <Withdraw
                offer={choices.offer}
                onDone={() => {
                  onChanged?.()
                  loaded.retry()
                }}
              />
            )}
          </div>
        )}
      </Dialog>
      {signIn && <StepUp open onClose={() => setSignIn(false)} />}
    </>
  )
}

type FormProps = {
  igloo: Props['igloo']
  owner?: string
  admin: boolean
  onCancel: () => void
  onStepUp: () => void
  onOffered: (o: TransferOffer) => void
}

function OfferForm({ igloo, owner, admin, onCancel, onStepUp, onOffered }: FormProps) {
  const [to, setTo] = useState<Person>()
  const [check, setCheck] = useState<TransferCheck | 'failed'>()
  const [message, setMessage] = useState('')
  const [sending, setSending] = useState(false)
  const [problem, setProblem] = useState('')
  const [unsaved] = useUnsaved(igloo)
  const [again, setAgain] = useState(0)
  useEffect(() => {
    setCheck(undefined)
    if (!to) return
    let current = true
    getJSON<TransferChoices>(`/api/igloos/${igloo.id}/transfer?to=${to.id}`).then(
      (c) => current && setCheck(c.check ?? 'failed'),
      () => current && setCheck('failed'),
    )
    return () => {
      current = false
    }
  }, [to?.id, again])
  const offer = (e: FormEvent) => {
    e.preventDefault()
    if (!to) return
    setSending(true)
    setProblem('')
    const text = message.trim()
    const sent = admin
      ? sendJSON<TransferOffer>('POST', `/api/admin/igloos/${igloo.id}/transfer`, { to: to.id, reason: text })
      : sendJSON<TransferOffer>('POST', `/api/igloos/${igloo.id}/transfer`, { to: to.id, message: text })
    sent.then(onOffered, (err: ApiError) => {
      setSending(false)
      if (err.code === 'step_up_required') return onStepUp()
      setProblem(err.detail || 'Unable to offer the igloo. Check your connection and try again.')
    })
  }
  const ready = typeof check === 'object' && check.ok && (!admin || message.trim() !== '')
  return (
    <form className="new-igloo__group" onSubmit={offer} data-tour="transfer-form">
      <p>
        {owner ? `${owner}’s igloo goes to someone else once they accept.` : 'The igloo goes to someone else once they accept, and you lose access to it.'} Everything on its disk goes along, its home folder included.
      </p>
      <Unsaved repos={unsaved} advice={`It goes along with the igloo, and ${owner ?? 'you'} can’t get at it afterwards.${owner ? '' : ' Push what you want to keep.'}`} />
      <PersonPicker
        label="New owner"
        placeholder="At least 2 letters of a name"
        none="Choose a person"
        value={to?.id ?? ''}
        currentName={to?.name}
        onChange={(id, name) => {
          setProblem('')
          setTo(id ? { id, name } : undefined)
        }}
        find={(q) => (q.trim().length < 2 ? Promise.resolve([]) : getJSON<{ people: Person[] }>(`/api/igloos/${igloo.id}/transfer/people?q=${encodeURIComponent(q.trim())}`).then((r) => r.people))}
      />
      {to && !check && <Skeleton label={`Checking what ${to.name} can have`} lines={3} />}
      {check === 'failed' && (
        <ErrorState title="Can’t check this transfer" onRetry={() => setAgain((n) => n + 1)}>
          Check your connection and try again.
        </ErrorState>
      )}
      {to && typeof check === 'object' && <Checked check={check} igloo={igloo.name} to={to.name} />}
      <TextArea
        label={admin ? 'Reason' : 'Message (optional)'}
        help={admin ? (owner ? `The new owner and ${owner} read it.` : 'The new owner reads it.') : undefined}
        rows={2}
        value={message}
        maxLength={admin ? 500 : 2000}
        required={admin}
        onChange={(e) => setMessage(e.target.value)}
      />
      <Problem text={problem} />
      <div className="page__actions">
        <Button type="button" onClick={onCancel}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" loading={sending} disabled={!ready}>
          Offer igloo
        </Button>
      </div>
    </form>
  )
}

/** What Iglu found out before a transfer, the same for both sides (spec §25.2). `to` is absent for the recipient. */
function Checked({ check, igloo, to }: { check: TransferCheck; igloo: string; to?: string }) {
  if (!check.ok && check.repos.length === 0 && check.settings.length === 0) return <p className="notice notice--error">{stopText(check, !to)}</p>
  const lost = check.repos.some((r) => r.access !== 'yes')
  return (
    <section className="new-igloo__group" aria-label={to ? `What changes for ${to}` : 'What changes'} data-tour="transfer-check">
      {!check.ok && <p className="notice notice--error">{stopText(check, !to)}</p>}
      {check.repos.length > 0 && (
        <div className="new-igloo__group">
          <h3>Repositories</h3>
          <ul className="rows" aria-label="Repositories">
            {check.repos.map((r) => (
              <li key={`${r.provider} ${r.repo}`}>
                <div className="rows__title">
                  <span className="rows__wrap">{r.repo}</span>
                  <StatusBadge tone={repoWord(r.access).tone}>{repoWord(r.access).word}</StatusBadge>
                </div>
              </li>
            ))}
          </ul>
          {lost && (
            <p className="page__hint">
              {to ? `${to} keeps` : 'You keep'} the files of every repository, but can fetch and push only with access of {to ? 'their' : 'your'} own.
              {check.repos.some((r) => r.access === 'unknown') && ` Iglu can’t tell while ${to ? 'their' : 'your'} account is not connected or the provider does not answer.`}
            </p>
          )}
        </div>
      )}
      <div>
        <h3>What does not go along</h3>
        <ul className="finish__repos">
          {changesOf(check, igloo, to).map((line) => (
            <li key={line}>{line}</li>
          ))}
          <li>Its shares end and its secrets are removed. {to ? `${to} chooses their` : 'You choose your'} own.</li>
        </ul>
      </div>
      {check.settings.length > 0 && (
        // A few are worth reading at once; the rest of a long list waits behind its count.
        <details open={check.settings.length <= 4}>
          <summary>
            {check.settings.length === 1 ? '1 setting changes' : `${check.settings.length} settings change`} to what {to ? `${to} may have` : 'you may have'}
          </summary>
          <ul className="finish__repos">
            {check.settings.map((s) => (
              <li key={s.key}>
                {s.label}: {settingLine(s)}
              </li>
            ))}
          </ul>
        </details>
      )}
    </section>
  )
}

/** One offer, from its notice, My approvals or the Dashboard: the recipient answers it, the others see how it stands. */
export function OfferDialog({ id, me, onClose, onChanged }: { id: string; me: string; onClose: () => void; onChanged: () => void }) {
  const loaded = useLoad(() => getJSON<TransferOffer>(`/api/transfers/${id}`))
  const [doing, setDoing] = useState<'accept' | 'decline'>()
  const [problem, setProblem] = useState('')
  const offer = loaded.status === 'ready' ? loaded.data : undefined
  const moving = offer?.status === 'handing_over'
  useEffect(() => {
    if (!moving) return
    const timer = setInterval(loaded.refresh, 2000)
    return () => clearInterval(timer)
  }, [moving])
  // The Dashboard's lists follow once the igloo has arrived, or stayed where it was.
  const was = useRef(offer?.status)
  useEffect(() => {
    if (was.current === 'handing_over' && offer && offer.status !== 'handing_over') onChanged()
    was.current = offer?.status
  }, [offer?.status])

  const answer = (what: 'accept' | 'decline') => {
    setDoing(what)
    setProblem('')
    sendJSON('POST', `/api/transfers/${id}/${what}`).then(
      () => {
        setDoing(undefined)
        loaded.refresh()
        onChanged()
      },
      (err: ApiError) => {
        setDoing(undefined)
        setProblem(err.detail || `Unable to ${what} the igloo. Check your connection and try again.`)
        if (err.status === 409) loaded.refresh() // the check says what is in the way
      },
    )
  }
  const mine = offer?.to.id === me
  const asked = mine && offer?.status === 'open'
  return (
    <Dialog
      open
      onClose={onClose}
      title={offer ? `Transfer of ${offer.igloo_name}` : 'Transfer'}
      footer={
        asked ? (
          <>
            <Button loading={doing === 'decline'} disabled={doing === 'accept'} onClick={() => answer('decline')} data-tour="transfer-decline">
              Decline
            </Button>
            {!offer.ticket?.decides && (
              <Button variant="primary" loading={doing === 'accept'} disabled={!offer.check?.ok || doing === 'decline'} onClick={() => answer('accept')} data-tour="transfer-accept">
                Accept igloo
              </Button>
            )}
          </>
        ) : (
          <Button onClick={onClose}>Close</Button>
        )
      }
    >
      {loaded.status === 'loading' && <Skeleton label="Loading the offer" lines={4} />}
      {loaded.status === 'error' &&
        (loaded.error.status === 404 ? (
          <p className="notice">This offer is no longer there. Offers that are closed are kept for 30 days.</p>
        ) : (
          <ErrorState title="Can’t load the offer" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {offer && (
        <div className="new-igloo__group" data-tour="transfer-offer">
          <p role="status">
            {offerLine(offer, me)}
            {moving && ' Iglu saves and stops it first, which can take a few minutes. You can close this.'}
          </p>
          {offer.message && <p className="rows__source">“{offer.message}”</p>}
          <Ticket ticket={offer.ticket} />
          {offer.status === 'open' && (
            <p className="page__hint">
              Ends <Time at={offer.expires_at}>{`on ${when(new Date(offer.expires_at))}`}</Time>.
            </p>
          )}
          {offer.problem && offer.status === 'open' && <p className="notice notice--error">The last try did not work: {offer.problem}</p>}
          {asked && !offer.ticket?.decides && <p>If you accept, Iglu saves and stops the igloo and makes it yours. It then counts against your limits, and its files are yours to look after, its home folder included.</p>}
          {offer.check && <Checked check={offer.check} igloo={offer.igloo_name} to={mine ? undefined : offer.to.name} />}
          {mine && offer.status === 'accepted' && (
            <p>
              Attach data sources and choose secrets on <Link to={`/igloos/${offer.igloo_id}`}>its page</Link>, then start it.
            </p>
          )}
          {offer.may_withdraw && !mine && (
            <Withdraw
              offer={offer}
              onDone={() => {
                loaded.refresh()
                onChanged()
              }}
            />
          )}
          <Problem text={problem} />
        </div>
      )}
    </Dialog>
  )
}

function Withdraw({ offer, onDone }: { offer: TransferOffer; onDone: () => void }) {
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const withdraw = () => {
    setBusy(true)
    setProblem('')
    sendJSON('POST', `/api/transfers/${offer.id}/withdraw`).then(onDone, (err: ApiError) => {
      setBusy(false)
      setProblem(err.detail || 'Unable to withdraw the offer. Check your connection and try again.')
    })
  }
  return (
    <>
      <div>
        <Button loading={busy} onClick={withdraw} data-tour="transfer-withdraw">
          Withdraw the offer
        </Button>
      </div>
      <Problem text={problem} />
    </>
  )
}

/** The open offers someone is part of, on their Dashboard; nothing while there are none. `turn` changes when an offer may have. */
export function Offers({ me, turn, onOpen, onArrived }: { me: string; turn: number; onOpen: (id: string) => void; onArrived: () => void }) {
  const [offers, setOffers] = useState<TransferOffer[]>([])
  const moving = offers.some((o) => o.status === 'handing_over')
  const load = () => getJSON<{ offers: TransferOffer[] }>('/api/transfers').then((r) => setOffers(r.offers), () => undefined) // the next turn tries again
  useEffect(() => {
    load()
    const timer = setInterval(load, moving ? 3000 : 30_000)
    return () => clearInterval(timer)
  }, [turn, moving])
  const was = useRef(moving)
  useEffect(() => {
    if (was.current && !moving) onArrived()
    was.current = moving
  }, [moving])
  if (offers.length === 0) return null
  return (
    <ul className="rows" aria-label="Igloo transfers" data-tour="dashboard-transfers">
      {offers.map((o) => (
        <li key={o.id} className="rows__split">
          <div className="rows__grow">{offerLine(o, me)}</div>
          <Button onClick={() => onOpen(o.id)} aria-label={`${o.to.id === me && o.status === 'open' ? 'Answer' : 'See'} the offer of ${o.igloo_name}`}>
            {o.to.id === me && o.status === 'open' ? 'Answer' : 'See the offer'}
          </Button>
        </li>
      ))}
    </ul>
  )
}

const Problem = ({ text }: { text: string }) =>
  text ? (
    <p className="notice notice--error" role="alert">
      {text}
    </p>
  ) : null
