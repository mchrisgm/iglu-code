import { useId, useState, type FormEvent } from 'react'
import { ApiError, getJSON, sendJSON, type GroupDetail } from '../api/client'
import { Button, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { byGroup, decidable, costWords, trainingWords, decisionWords, dueWords, filtered, givesWords, howWords, inactive, noFilter, progress, removalWords, type Filter, type ReviewItem } from './reviewView'
import './shell.css'
import { useLoad } from './useLoad'
import { timeZone } from '../time'

type Mine = { items: ReviewItem[]; removes_at_once: boolean }

const date = (iso?: string) => (iso ? new Date(iso).toLocaleDateString(undefined, { timeZone: timeZone(), dateStyle: 'medium' }) : 'Never')

type Asking = { kind: 'remove'; items: ReviewItem[] } | { kind: 'delegate'; item: ReviewItem }

/**
 * My reviews (spec §13.3): the access this person is asked to keep or remove,
 * by group, with what each person did lately and what the group gives them.
 */
export function Reviews() {
  const load = useLoad(() => getJSON<Mine>('/api/reviews/mine'))
  return (
    <main className="page">
      <h1>Access reviews</h1>
      <p className="page__hint">
        Confirm that each person still needs their access. {load.status === 'ready' && removalWords(load.data.removes_at_once).hint} Anything you leave undecided follows the
        review’s rule.
      </p>
      {load.status === 'loading' ? (
        <Skeleton label="Loading your reviews" lines={6} />
      ) : load.status === 'error' ? (
        <ErrorState title="Can’t load your reviews" onRetry={load.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : load.data.items.length === 0 ? (
        <EmptyState title="Nothing to review">When an access review asks you to confirm people’s access, it appears here.</EmptyState>
      ) : (
        <ReviewList initial={load.data.items} atOnce={load.data.removes_at_once} />
      )}
    </main>
  )
}

function ReviewList({ initial, atOnce }: { initial: ReviewItem[]; atOnce: boolean }) {
  // Reloaded in place after each decision, so the filters, the notice and the scroll stay.
  const [items, setItems] = useState(initial)
  const [filter, setFilter] = useState<Filter>(noFilter)
  const [chosen, setChosen] = useState<string[]>([])
  const [asking, setAsking] = useState<Asking>()
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState<{ text: string; error?: boolean }>()
  const reviews = progress(items)
  const shown = filtered(items, filter)
  const picked = items.filter((i) => chosen.includes(i.id))

  const decide = async (list: ReviewItem[], body: { decision: 'keep' | 'remove' | 'delegate'; reason?: string; delegate_to?: string }) => {
    setBusy(true)
    setNotice(undefined)
    const failed: string[] = []
    for (const i of list) {
      await sendJSON('POST', `/api/reviews/items/${i.id}/decide`, body).catch((error: unknown) => {
        failed.push(`${i.user_name ?? 'An item'}: ${error instanceof ApiError && error.detail ? error.detail : 'not sent'}`)
      })
    }
    setBusy(false)
    setAsking(undefined)
    setChosen([])
    const done = list.length - failed.length
    const verb = body.decision === 'keep' ? 'Kept' : body.decision === 'remove' ? 'Marked for removal' : 'Delegated'
    setNotice(
      failed.length
        ? { text: `${done} of ${list.length} saved. ${failed.join('. ')}`, error: true }
        : { text: `${verb}: ${list.length === 1 ? (list[0].user_name ?? '1 item') : `${list.length} items`}.` },
    )
    await getJSON<{ items: ReviewItem[] }>('/api/reviews/mine').then(
      (r) => setItems(r.items),
      () => setNotice({ text: 'Saved, but the list could not be reloaded. Reload the page to see it.', error: true }),
    )
  }

  return (
    <>
      <ul className="rows" aria-label="Your open reviews" data-tour="reviews-progress">
        {reviews.map((r) => (
          <li key={r.id} className="rows__split">
            <div className="rows__grow">
              <div className="rows__title">
                <span>{r.name}</span>
                <StatusBadge tone={r.decided === r.total ? 'neutral' : 'info'}>{r.decided === r.total ? 'All decided' : dueWords(r.due)}</StatusBadge>
              </div>
              <div className="rows__meta">
                <span>
                  {r.decided} of {r.total} decided
                </span>
                <span>Due {date(r.due)}</span>
              </div>
            </div>
            <progress className="reviews__bar" max={r.total} value={r.decided} aria-label={`${r.name}: ${r.decided} of ${r.total} decided`} />
          </li>
        ))}
      </ul>

      <div className="filters reviews__filters" role="search" data-tour="reviews-filters">
        {reviews.length > 1 && (
          <Select label="Review" value={filter.review} onChange={(e) => setFilter({ ...filter, review: e.target.value })}>
            <option value="">All reviews</option>
            {reviews.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </Select>
        )}
        <Checkbox label="Inactive 60+ days" checked={filter.inactiveOnly} onChange={(e) => setFilter({ ...filter, inactiveOnly: e.target.checked })} />
        <Checkbox label="Not decided yet" checked={filter.undecidedOnly} onChange={(e) => setFilter({ ...filter, undecidedOnly: e.target.checked })} />
      </div>

      {notice && (
        <p className={notice.error ? 'notice notice--error' : 'notice'} role={notice.error ? 'alert' : 'status'}>
          {notice.text}
        </p>
      )}

      {picked.length > 0 && (
        <div className="reviews__bulk" role="group" aria-label="With the chosen items" data-tour="reviews-bulk">
          <span>{picked.length} chosen</span>
          <Button loading={busy} onClick={() => void decide(picked, { decision: 'keep' })}>
            Keep all
          </Button>
          <Button variant="danger" onClick={() => setAsking({ kind: 'remove', items: picked })}>
            Remove all
          </Button>
          <Button variant="ghost" onClick={() => setChosen([])}>
            Clear
          </Button>
        </div>
      )}

      {shown.length === 0 ? (
        <EmptyState title="Nothing matches">Clear a filter to see the rest of your items.</EmptyState>
      ) : (
        byGroup(shown).map((g) => (
          <section key={g.key} className="reviews__group" aria-labelledby={`group-${g.key}`}>
            <h2 id={`group-${g.key}`}>{g.title}</h2>
            <ul className="rows" aria-label={`Access in ${g.title}`}>
              {g.items.map((i) => (
                <Row
                  key={i.id}
                  item={i}
                  busy={busy}
                  chosen={chosen.includes(i.id)}
                  onChoose={(on) => setChosen(on ? [...chosen, i.id] : chosen.filter((id) => id !== i.id))}
                  onKeep={() => void decide([i], { decision: 'keep' })}
                  onRemove={() => setAsking({ kind: 'remove', items: [i] })}
                  onDelegate={() => setAsking({ kind: 'delegate', item: i })}
                />
              ))}
            </ul>
          </section>
        ))
      )}

      {asking?.kind === 'remove' && (
        <RemoveDialog items={asking.items} atOnce={atOnce} busy={busy} onClose={() => setAsking(undefined)} onRemove={(reason) => void decide(asking.items, { decision: 'remove', reason })} />
      )}
      {asking?.kind === 'delegate' && (
        <DelegateDialog item={asking.item} busy={busy} onClose={() => setAsking(undefined)} onDelegate={(to) => void decide([asking.item], { decision: 'delegate', delegate_to: to })} />
      )}
    </>
  )
}

type RowProps = {
  item: ReviewItem
  busy: boolean
  chosen: boolean
  onChoose: (on: boolean) => void
  onKeep: () => void
  onRemove: () => void
  onDelegate: () => void
}

function Row({ item: i, busy, chosen, onChoose, onKeep, onRemove, onDelegate }: RowProps) {
  const who = i.user_name ?? i.group_name ?? 'This access'
  const policies = i.group_policies ?? []
  return (
    <li className="rows__split" data-tour="review-item">
      <div className="rows__grow">
        <div className="rows__title">
          {decidable(i) && !i.applied_at ? <Checkbox label={who} checked={chosen} onChange={(e) => onChoose(e.target.checked)} /> : <span>{who}</span>}
          {inactive(i) && <StatusBadge tone="danger">Inactive 60+ days</StatusBadge>}
          {decidable(i) && i.decision && <StatusBadge tone={i.decision === 'keep' ? 'neutral' : 'danger'}>{decisionWords(i)}</StatusBadge>}
        </div>
        <p className="rows__source">{howWords(i)}</p>
        {i.subject_type === 'external_member' && <p className="rows__source">Fix it with the sign-in provider: Iglu cannot remove them.</p>}
        <div className="rows__meta">
          <span>Last sign-in {date(i.last_login_at)}</span>
          <span>Last igloo use {date(i.last_igloo_activity_at)}</span>
          {costWords(i) && <span data-tour="review-item-cost">{costWords(i)}</span>}
          {trainingWords(i) && <span data-tour="review-item-training">{trainingWords(i)}</span>}
          {policies.length > 0 && <span>Gives {policies.map((p) => `${p.name} v${p.version}`).join(', ')}</span>}
          {i.decision && i.reason && <span>“{i.reason}”</span>}
        </div>
        {givesWords(i).length > 0 && (
          <details data-tour="review-item-gives">
            <summary>What this group changes ({givesWords(i).length})</summary>
            <ul>
              {givesWords(i).map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          </details>
        )}
      </div>
      {decidable(i) && !i.applied_at && (
        <div className="page__actions">
          <Button aria-label={`Keep ${who}`} disabled={busy || i.decision === 'keep'} onClick={onKeep}>
            Keep
          </Button>
          <Button aria-label={`Remove ${who}`} variant="danger" disabled={busy} onClick={onRemove}>
            Remove
          </Button>
          {i.group_id && i.subject_type === 'membership' && (
            <Button aria-label={`Delegate ${who}`} variant="ghost" disabled={busy} onClick={onDelegate}>
              Delegate
            </Button>
          )}
        </div>
      )}
    </li>
  )
}

function RemoveDialog({ items, atOnce, busy, onClose, onRemove }: { items: ReviewItem[]; atOnce: boolean; busy: boolean; onClose: () => void; onRemove: (reason: string) => void }) {
  const formId = useId()
  const [reason, setReason] = useState('')
  const [error, setError] = useState<string>()
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!reason.trim()) return setError('Say why, so the person and the auditors know.')
    onRemove(reason.trim())
  }
  const template = items.length === 1 && items[0].subject_type === 'team_template' && items[0].template_detail
  const title = template ? `Remove the team template ${template}?` : items.length === 1 ? `Remove ${items[0].user_name ?? 'this access'}?` : `Remove ${items.length} people’s access?`
  return (
    <Dialog
      open
      onClose={onClose}
      title={title}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="danger" loading={busy} data-tour="review-remove-confirm">
            Remove
          </Button>
        </>
      }
    >
      <p>{removalWords(atOnce).dialog}</p>
      {items.some((i) => i.subject_type === 'team_template') && <p>Removing a team template deletes all of its versions. Igloos made from it stay.</p>}
      <form id={formId} className="page__form" onSubmit={submit} noValidate>
        <TextField label="Reason" value={reason} error={error} onChange={(e) => setReason(e.target.value)} maxLength={1000} required />
      </form>
    </Dialog>
  )
}

/** Hands a group's item to another owner of the group. */
function DelegateDialog({ item, busy, onClose, onDelegate }: { item: ReviewItem; busy: boolean; onClose: () => void; onDelegate: (to: string) => void }) {
  const formId = useId()
  const group = useLoad(() => getJSON<GroupDetail>(`/api/admin/groups/${item.group_id}`))
  const [to, setTo] = useState('')
  const owners = group.status === 'ready' ? group.data.owners.filter((o) => o.id !== item.reviewer_id && o.id !== item.user_id) : []
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Delegate ${item.user_name ?? 'this item'}?`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} disabled={!to}>
            Delegate
          </Button>
        </>
      }
    >
      {group.status === 'loading' ? (
        <Skeleton label="Loading the group’s owners" lines={1} />
      ) : group.status === 'error' ? (
        <p className="notice notice--error">Unable to load the group’s owners. Close this and try again.</p>
      ) : owners.length === 0 ? (
        <p className="notice">{item.group_name} has no other owner to delegate to.</p>
      ) : (
        <form
          id={formId}
          className="page__form"
          onSubmit={(e) => {
            e.preventDefault()
            if (to) onDelegate(to)
          }}
        >
          <Select label="Another owner of the group" value={to} onChange={(e) => setTo(e.target.value)}>
            <option value="">Choose an owner</option>
            {owners.map((o) => (
              <option key={o.id} value={o.id}>
                {o.name}
              </option>
            ))}
          </Select>
        </form>
      )}
    </Dialog>
  )
}
