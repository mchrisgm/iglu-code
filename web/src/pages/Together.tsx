import { useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON } from '../api/client'
import { Button, Dialog, ErrorState, Select, Skeleton, StatusBadge, TextArea, Time } from '../components'
import { dateFormat } from '../time'
import { guestBadge, guestText, invitedText, lengths, lengthText, listed, problemsOf, roleHelp, roleName, usualLength, waits, type CollabGuest, type CollabRole, type CollabSession, type IglooCollab, type InviteDraft } from './collabView'
import { Locked } from './Locked'
import { PersonPicker } from './PersonPicker'
import { Ticket } from './Ticket'
import { useWatched } from './useWatched'

const clock = dateFormat({ timeStyle: 'short' }).format
const wordsOf = (e: unknown, fallback: string) => (e instanceof ApiError && e.detail) || fallback

/** Who works or watches in the igloo with its owner, for the owner (spec §12.19). Absent when their policies let them invite nobody. */
export function Together({ igloo, name, running, windows }: { igloo: string; name: string; running: boolean; windows: boolean }) {
  const { data, error, reload } = useWatched<IglooCollab>(`/api/igloos/${igloo}/collab-sessions`, (c) => (c.session ? 5000 : 60_000))
  const [dialog, setDialog] = useState<'invite' | 'end'>()
  const [said, setSaid] = useState('')
  const [failed, setFailed] = useState('')
  const [busy, setBusy] = useState('')
  if (error?.status === 404) return null
  if (data?.mode === 'off' && !data.session && data.requests.length === 0) return null
  const session = data?.session
  const guests = session?.guests ?? []
  const run = (what: string, doing: Promise<unknown>, done: string) => {
    setBusy(what)
    setFailed('')
    setSaid('')
    doing
      .then(
        () => setSaid(done),
        (e: unknown) => {
          // Gone already: what is shown next says so.
          if (!(e instanceof ApiError && e.status === 404)) setFailed(wordsOf(e, 'That did not work. Check your connection and try again.'))
        },
      )
      .finally(() => {
        setBusy('')
        setDialog(undefined)
        reload()
      })
  }
  const may = data?.mode !== 'off' && data?.locked_tutorials.length === 0 && running
  return (
    <section className="igloo-page__usage" aria-labelledby="together-title" data-tour="igloo-together">
      <div className="igloo-page__section-head">
        <h2 id="together-title">Working together</h2>
        {(may || session) && (
          <div className="page__actions">
            {may && (
              <Button icon="plus" onClick={() => setDialog('invite')} data-tour="igloo-invite">
                Invite to session
              </Button>
            )}
            {session && (
              <Button onClick={() => setDialog('end')} data-tour="igloo-end-session">
                End session
              </Button>
            )}
          </div>
        )}
      </div>
      {!data &&
        (error ? (
          <ErrorState title="Can’t load who works in this igloo" onRetry={reload}>
            Check your connection and try again.
          </ErrorState>
        ) : (
          <Skeleton label="Loading who works in this igloo" lines={2} />
        ))}
      {data && (
        <>
          <p className="igloo-page__muted">
            {session
              ? `Open since ${clock(new Date(session.started_at))}. It ends when everyone’s time is over, when you end it, or when the igloo stops.`
              : !running
                ? 'You can invite colleagues into this igloo while it is running.'
                : data.mode === 'pair'
                  ? 'Invite colleagues to watch, or to work in this igloo with you, for a while.'
                  : 'Invite colleagues to watch what you do in this igloo, for a while.'}
          </p>
          {data.mode !== 'off' && <Locked tutorials={data.locked_tutorials} />}
          {session && (
            <ul className="rows" aria-label="People in this session">
              {guests.map((g) => (
                <Guest key={g.user_id} guest={g} pairs={data.mode === 'pair'} busy={busy === g.user_id} run={run} session={session} />
              ))}
            </ul>
          )}
          {data.requests.length > 0 && (
            <ul className="rows" aria-label="Invitations outside your groups">
              {data.requests.map((r) => (
                <li key={r.id} className="rows__split">
                  <div className="rows__grow">
                    <div className="rows__title">
                      {r.name}
                      <StatusBadge tone={r.status === 'approved' ? 'success' : 'neutral'}>{r.status === 'approved' ? 'Approved' : 'Waits for approval'}</StatusBadge>
                    </div>
                    <div className="rows__meta">
                      <span>{roleName[r.role]}</span>
                      <span>{lengthText(r.minutes)}</span>
                      <span>{r.reason}</span>
                    </div>
                    <Ticket ticket={r.ticket} />
                    {r.status === 'approved' && <p className="igloo-page__muted">You can invite them for a week from the approval.</p>}
                  </div>
                  {r.status === 'pending' && (
                    <Button loading={busy === r.id} aria-label={`Take back the invitation of ${r.name}`} onClick={() => run(r.id, sendJSON('DELETE', `/api/igloos/${igloo}/collab-requests/${r.id}`), `The invitation of ${r.name} is taken back.`)}>
                      Take back
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          )}
          {said && (
            <p className="notice" role="status">
              {said}
            </p>
          )}
          {failed && (
            <p className="notice notice--error" role="alert">
              {failed}
            </p>
          )}
          {dialog === 'invite' && (
            <InviteDialog
              igloo={igloo}
              name={name}
              limits={data}
              windows={windows}
              onClose={() => setDialog(undefined)}
              onInvited={(text) => {
                setDialog(undefined)
                setFailed('')
                setSaid(text)
                reload()
              }}
            />
          )}
          {dialog === 'end' && session && (
            <Dialog
              open
              onClose={() => setDialog(undefined)}
              title={`End the session in ${name}`}
              footer={
                <>
                  <Button onClick={() => setDialog(undefined)}>Cancel</Button>
                  <Button variant="danger" loading={busy === 'end'} onClick={() => run('end', sendJSON('POST', `/api/collab-sessions/${session.id}/end`), 'The session is over. Only you are in this igloo now.')}>
                    End session
                  </Button>
                </>
              }
            >
              <p>{`This closes the igloo at once for ${listed(guests.map((g) => g.name)) || 'your guests'}. What they changed in your files stays.`}</p>
            </Dialog>
          )}
        </>
      )}
    </section>
  )
}

type GuestProps = { guest: CollabGuest; session: CollabSession; pairs: boolean; busy: boolean; run: (what: string, doing: Promise<unknown>, done: string) => void }

function Guest({ guest: g, session, pairs, busy, run }: GuestProps) {
  const at = `/api/collab-sessions/${session.id}/participants/${g.user_id}`
  const other: CollabRole = g.invited_role === 'pair' ? 'watch' : 'pair'
  const badge = guestBadge(g)
  return (
    <li className="rows__split">
      <div className="rows__grow">
        <div className="rows__title">
          {g.name}
          <StatusBadge tone={badge.tone}>{badge.label}</StatusBadge>
        </div>
        <div className="rows__meta">
          <span>{guestText(g)}</span>
          <span>
            Ends <Time at={g.ends_at}>at {clock(new Date(g.ends_at))}</Time>
          </span>
        </div>
      </div>
      <div className="page__actions">
        {(other === 'watch' || pairs) && (
          <Button loading={busy} aria-label={`Change ${g.name} to ${other}`} onClick={() => run(g.user_id, sendJSON('PUT', at, { role: other }), other === 'watch' ? `${g.name} can only watch now.` : `${g.name} can work in the igloo now.`)}>
            {`Change to ${other}`}
          </Button>
        )}
        <Button loading={busy} aria-label={`Remove ${g.name}`} onClick={() => run(g.user_id, sendJSON('DELETE', at), `${g.name} is out of the session.`)}>
          Remove
        </Button>
      </div>
    </li>
  )
}

function InviteDialog({ igloo, name, limits, windows, onClose, onInvited }: { igloo: string; name: string; limits: IglooCollab; windows: boolean; onClose: () => void; onInvited: (text: string) => void }) {
  const [draft, setDraft] = useState<InviteDraft>({ people: [], role: limits.mode === 'pair' ? 'pair' : 'watch', minutes: usualLength(limits.max_minutes), reason: '' })
  const [found, setFound] = useState<Record<string, InviteDraft['people'][number]>>({})
  const [picked, setPicked] = useState('')
  const [problems, setProblems] = useState<Record<string, string | undefined>>({})
  const [busy, setBusy] = useState(false)
  const set = (change: Partial<InviteDraft>) => {
    setDraft({ ...draft, ...change })
    setProblems({})
  }
  // The person picked counts without "Add", which is only for one more.
  const more = found[picked]
  const all = { ...draft, people: more && !draft.people.some((p) => p.id === picked) ? [...draft.people, more] : draft.people }
  const waiting = waits(all, limits.approval)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const wrong = problemsOf(all, limits.approval)
    setProblems(wrong)
    if (Object.keys(wrong).length > 0) return
    setBusy(true)
    const body = { user_ids: all.people.map((p) => p.id), role: all.role, minutes: all.minutes, ...(waiting && { reason: all.reason.trim() }) }
    sendJSON('POST', `/api/igloos/${igloo}/collab-sessions`, body).then(
      () => onInvited(invitedText(all, limits.approval)),
      (err: unknown) => {
        setBusy(false)
        const { detail, details } = err instanceof ApiError ? err : new ApiError(0)
        const field = typeof details.field === 'string' && ['user_ids', 'role', 'minutes', 'reason'].includes(details.field) ? details.field : 'form'
        setProblems({ [field]: detail || 'Unable to invite them. Check your connection and try again.' })
      },
    )
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Invite to a session in ${name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="invite-to-igloo" loading={busy}>
            Invite
          </Button>
        </>
      }
    >
      <form id="invite-to-igloo" className="quota-form" onSubmit={submit} noValidate data-tour="igloo-invite-form">
        <p>
          They open this igloo as themselves, under its rules: no other network, data or downloads. {windows ? 'They see everything you show on the desktop.' : `Files that usually hold secrets, such as .env files, stay hidden from them${draft.role === 'pair' && limits.terminals ? ', but a terminal shows everything you can see' : ''}.`}
        </p>
        <PersonPicker
          value={picked}
          currentName={more?.name}
          error={problems.user_ids}
          placeholder="Name"
          find={(q) =>
            getJSON<{ people: InviteDraft['people'] }>(`/api/igloos/${igloo}/collab-sessions/people?q=${encodeURIComponent(q)}`).then(({ people }) => {
              setFound((all) => ({ ...all, ...Object.fromEntries(people.map((p) => [p.id, p])) }))
              return people.map((p) => (p.outside && limits.approval ? { ...p, name: `${p.name} (needs approval)` } : p))
            })
          }
          onChange={(id) => {
            setPicked(id)
            setProblems({})
          }}
        />
        <div>
          <Button
            icon="plus"
            disabled={!more || all.people.length >= limits.max_guests}
            onClick={() => {
              set({ people: all.people })
              setPicked('')
            }}
          >
            Add another person
          </Button>
        </div>
        {draft.people.length > 0 && (
          <ul className="rows" aria-label="People to invite">
            {draft.people.map((p) => (
              <li key={p.id} className="rows__split">
                <div className="rows__title">{p.name}</div>
                <Button variant="ghost" type="button" aria-label={`Leave out ${p.name}`} onClick={() => set({ people: draft.people.filter((o) => o.id !== p.id) })}>
                  Leave out
                </Button>
              </li>
            ))}
          </ul>
        )}
        {limits.audience === 'same_group' && <p className="igloo-page__muted">Your policies let you invite people from your own groups.</p>}
        <Select label="They may" value={draft.role} error={problems.role} help={roleHelp(draft.role, limits.terminals, windows)} onChange={(e) => set({ role: e.target.value as CollabRole })}>
          <option value="watch">Watch</option>
          {limits.mode === 'pair' && <option value="pair">Pair: work in the igloo with you</option>}
        </Select>
        <Select label="For" value={draft.minutes} error={problems.minutes} help="You can take anyone out, or end the session, at any time." onChange={(e) => set({ minutes: Number(e.target.value) })}>
          {lengths(limits.max_minutes).map((m) => (
            <option key={m} value={m}>
              {lengthText(m)}
            </option>
          ))}
        </Select>
        {waiting && (
          <TextArea label="Reason" rows={3} maxLength={500} value={draft.reason} error={problems.reason} help={`${listed(all.people.filter((p) => p.outside).map((p) => p.name))}: in none of your groups, so a ticket decides.`} onChange={(e) => set({ reason: e.target.value })} />
        )}
        {problems.form && (
          <p className="notice notice--error" role="alert">
            {problems.form}
          </p>
        )}
      </form>
    </Dialog>
  )
}
