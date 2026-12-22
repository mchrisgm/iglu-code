import { useId, useState, type FormEvent } from 'react'
import { Link, useOutletContext, useParams } from 'react-router'
import { ApiError, getJSON, sendJSON, type Group, type Me, type Person } from '../api/client'
import { Button, ButtonLink, Checkbox, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { FindPerson } from './GiveRole'
import { ExportLinks } from './History'
import { cadenceWords, costWords, decisionWords, trainingWords, draftFrom, draftProblems, howWords, ruleWords, statusWords, type AccessReview, type ReviewItem } from './reviewView'
import './shell.css'
import { useLoad } from './useLoad'
import { timeZone } from '../time'

const date = (iso?: string) => (iso ? new Date(iso).toLocaleDateString(undefined, { timeZone: timeZone(), dateStyle: 'medium' }) : '')
const noAccess = <ErrorState title="You don’t have access to access reviews">Running them needs the reviews.manage permission.</ErrorState>
const tone = (r: AccessReview) => (r.status === 'open' ? 'info' : 'neutral')

/** Admin → Access reviews (spec §13.3): every campaign with its progress, and a new one. */
export function AccessReviews() {
  const load = useLoad(() => getJSON<{ reviews: AccessReview[] }>('/api/admin/access-reviews'))
  const [creating, setCreating] = useState(false)
  const [made, setMade] = useState<AccessReview>()
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Access reviews</h1>
        {load.status === 'ready' && (
          <Button variant="primary" onClick={() => setCreating(true)} data-tour="access-reviews-new">
            New review
          </Button>
        )}
      </div>
      <p className="page__hint">
        Ask group owners, managers or named people to confirm each person’s access by a due date. Removals take effect when a review closes; unanswered items follow its rule.
      </p>
      {made && (
        <p className="notice" role="status">
          {made.status === 'open' ? `${made.name} has started with ${made.items} items.` : `${made.name} is scheduled for ${date(made.start_at)}.`}
        </p>
      )}
      {load.status === 'loading' && <Skeleton label="Loading access reviews" lines={5} />}
      {load.status === 'error' &&
        (load.error.status === 403 ? (
          noAccess
        ) : (
          <ErrorState title="Can’t load access reviews" onRetry={load.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {load.status === 'ready' &&
        (load.data.reviews.length === 0 ? (
          <EmptyState title="No access reviews yet">Start one to have owners confirm who still needs access.</EmptyState>
        ) : (
          <ul className="rows" aria-label="Access reviews" data-tour="access-reviews-list">
            {load.data.reviews.map((r) => (
              <li key={r.id} className="rows__split">
                <div className="rows__grow">
                  <div className="rows__title">
                    <Link to={`/admin/access-reviews/${r.id}`}>{r.name}</Link>
                    <StatusBadge tone={tone(r)}>{statusWords[r.status]}</StatusBadge>
                  </div>
                  <div className="rows__meta">
                    <span>
                      {date(r.start_at)} to {date(r.due_at)}
                    </span>
                    <span>{cadenceWords[r.cadence]}</span>
                    <span>{ruleWords[r.reviewer_rule]}</span>
                    {r.status !== 'scheduled' && (
                      <span>
                        {r.decided} of {r.items} decided, {r.removed} removed
                      </span>
                    )}
                  </div>
                </div>
              </li>
            ))}
          </ul>
        ))}
      {creating && (
        <NewReview
          onClose={() => setCreating(false)}
          onMade={(r) => {
            setCreating(false)
            setMade(r)
            load.retry()
          }}
        />
      )}
    </main>
  )
}

const today = () => new Date().toISOString().slice(0, 10)
const inDays = (n: number) => new Date(Date.now() + n * 86_400_000).toISOString().slice(0, 10)

function NewReview({ onClose, onMade }: { onClose: () => void; onMade: (r: AccessReview) => void }) {
  const formId = useId()
  const groups = useLoad(() => getJSON<{ groups: Group[] }>('/api/admin/groups'))
  const [form, setForm] = useState({
    name: '',
    scope: 'groups' as 'all' | 'groups',
    groups: [] as string[],
    rule: 'group_owners' as AccessReview['reviewer_rule'],
    reviewers: [] as string[],
    cadence: 'quarterly' as AccessReview['cadence'],
    start: today(),
    due: inDays(14),
    auto: 'keep' as AccessReview['auto_action_on_no_response'],
  })
  const [people, setPeople] = useState<Person[]>([])
  const [problems, setProblems] = useState<ReturnType<typeof draftProblems>>({})
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string>()
  const set = (part: Partial<typeof form>) => setForm({ ...form, ...part })

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const p = draftProblems(form)
    setProblems(p)
    if (Object.keys(p).length > 0) return
    setBusy(true)
    setFailed(undefined)
    sendJSON<AccessReview>('POST', '/api/admin/access-reviews', draftFrom(form)).then(onMade, (error: unknown) => {
      setBusy(false)
      setFailed(error instanceof ApiError && error.detail ? error.detail : 'Unable to start the review. Check your connection and try again.')
    })
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title="New access review"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} data-tour="access-review-create">
            {form.start <= today() ? 'Start review' : 'Schedule review'}
          </Button>
        </>
      }
    >
      <form id={formId} className="page__form" onSubmit={submit} noValidate>
        <TextField label="Name" value={form.name} error={problems.name} onChange={(e) => set({ name: e.target.value })} maxLength={200} required />
        <Select
          label="What it reviews"
          value={form.scope}
          onChange={(e) => set({ scope: e.target.value as 'all' | 'groups' })}
          help={form.scope === 'all' ? 'Every group’s members, user overrides, temporary access and admin roles.' : 'The people added by hand to the groups you choose.'}
        >
          <option value="groups">Some groups</option>
          <option value="all">Everything</option>
        </Select>
        {form.scope === 'groups' &&
          (groups.status === 'loading' ? (
            <Skeleton label="Loading groups" lines={2} />
          ) : groups.status === 'error' ? (
            <p className="notice notice--error">Unable to load the groups. Close this and try again.</p>
          ) : (
            <fieldset className="checks" aria-describedby={problems.groups ? 'review-groups-error' : undefined}>
              <legend>Groups</legend>
              {problems.groups && (
                <p id="review-groups-error" className="field__error">
                  {problems.groups}
                </p>
              )}
              {groups.data.groups
                .filter((g) => !g.builtin)
                .map((g) => (
                  <Checkbox
                    key={g.id}
                    label={g.name}
                    checked={form.groups.includes(g.id)}
                    onChange={(e) => set({ groups: e.target.checked ? [...form.groups, g.id] : form.groups.filter((id) => id !== g.id) })}
                  />
                ))}
            </fieldset>
          ))}
        <Select label="Who reviews" value={form.rule} onChange={(e) => set({ rule: e.target.value as AccessReview['reviewer_rule'] })} help="Nobody reviews their own access; such items go to another reviewer or the helpdesk.">
          {Object.entries(ruleWords).map(([value, words]) => (
            <option key={value} value={value}>
              {words}
            </option>
          ))}
        </Select>
        {form.rule === 'named_users' && (
          <div className="page__form">
            {people.length > 0 && (
              <ul className="rows" aria-label="Reviewers">
                {people.map((p) => (
                  <li key={p.id} className="rows__split">
                    <span>{p.name}</span>
                    <Button
                      variant="ghost"
                      aria-label={`Take ${p.name} off`}
                      onClick={() => {
                        setPeople(people.filter((q) => q.id !== p.id))
                        set({ reviewers: form.reviewers.filter((id) => id !== p.id) })
                      }}
                    >
                      Take off
                    </Button>
                  </li>
                ))}
              </ul>
            )}
            <FindPerson
              label="Add a reviewer"
              tour="access-review-reviewer"
              error={problems.reviewers}
              onChoose={(p) => {
                if (form.reviewers.includes(p.id)) return
                setPeople([...people, p])
                set({ reviewers: [...form.reviewers, p.id] })
              }}
            />
          </div>
        )}
        <Select label="How often" value={form.cadence} onChange={(e) => set({ cadence: e.target.value as AccessReview['cadence'] })} help="A repeating review schedules its next run when it starts.">
          {Object.entries(cadenceWords).map(([value, words]) => (
            <option key={value} value={value}>
              {words}
            </option>
          ))}
        </Select>
        <TextField label="Starts" type="date" value={form.start} error={problems.start} onChange={(e) => set({ start: e.target.value })} required />
        <TextField label="Due" type="date" value={form.due} error={problems.due} onChange={(e) => set({ due: e.target.value })} required />
        <Select label="If nobody answers" value={form.auto} onChange={(e) => set({ auto: e.target.value as AccessReview['auto_action_on_no_response'] })}>
          <option value="keep">Keep the access</option>
          <option value="remove">Remove the access</option>
        </Select>
      </form>
      {failed && (
        <p className="notice notice--error" role="alert">
          {failed}
        </p>
      )}
    </Dialog>
  )
}

/** One access review: its settings, progress and every item with its decision. */
export function AccessReviewPage() {
  const { id = '' } = useParams()
  const load = useLoad(() => getJSON<{ review: AccessReview; items: ReviewItem[] }>(`/api/admin/access-reviews/${id}`))
  return (
    <main className="page">
      <Link to="/admin/access-reviews" className="page__back">
        All access reviews
      </Link>
      {load.status === 'loading' && <Skeleton label="Loading the access review" lines={6} />}
      {load.status === 'error' &&
        (load.error.status === 403 ? (
          noAccess
        ) : load.error.status === 404 ? (
          <ErrorState title="No such access review">It may have been made in another environment. Go back to the list.</ErrorState>
        ) : (
          <ErrorState title="Can’t load the access review" onRetry={load.retry}>
            Check your connection and try again.
          </ErrorState>
        ))}
      {load.status === 'ready' && <ReviewDetail review={load.data.review} items={load.data.items} />}
    </main>
  )
}

function ReviewDetail({ review: r, items }: { review: AccessReview; items: ReviewItem[] }) {
  const me = useOutletContext<Me>()
  return (
    <>
      <h1>{r.name}</h1>
      {me.permissions.includes('config.export') && <ExportLinks kind="access-reviews" id={r.id} />}
      <div className="rows__meta" data-tour="access-review-summary">
        <StatusBadge tone={tone(r)}>{statusWords[r.status]}</StatusBadge>
        <span>
          {date(r.start_at)} to {date(r.due_at)}
        </span>
        <span>{cadenceWords[r.cadence]}</span>
        <span>{ruleWords[r.reviewer_rule]}</span>
        <span>{r.auto_action_on_no_response === 'keep' ? 'Unanswered: kept' : 'Unanswered: removed'}</span>
        <span>{r.group_ids ? `${r.group_ids.length} group${r.group_ids.length === 1 ? '' : 's'}` : 'Everything'}</span>
      </div>
      {r.status !== 'scheduled' && (
        <>
          <p>
            {r.decided} of {r.items} decided, {r.removed} removed.
          </p>
          <div className="reviews__report" data-tour="access-review-report">
            <ButtonLink href={`/api/admin/access-reviews/${r.id}/report?format=csv`} download>
              Report (CSV)
            </ButtonLink>
            <ButtonLink href={`/api/admin/access-reviews/${r.id}/report?format=html`} download>
              Report to print
            </ButtonLink>
          </div>
        </>
      )}
      {items.length === 0 ? (
        <EmptyState title={r.status === 'scheduled' ? 'Not started yet' : 'Nothing to review'}>
          {r.status === 'scheduled' ? `The items are listed when the review starts on ${date(r.start_at)}.` : 'Nobody had access in its scope when it started.'}
        </EmptyState>
      ) : (
        <ul className="rows" aria-label="Items" data-tour="access-review-items">
          {items.map((i) => (
            <li key={i.id}>
              <div className="rows__title">
                <span>{i.user_name ?? i.group_name ?? 'Access'}</span>
                <StatusBadge tone={i.decision === 'remove' ? 'danger' : i.decision === 'keep' ? 'neutral' : 'info'}>{decisionWords(i)}</StatusBadge>
              </div>
              <p className="rows__source">{howWords(i)}</p>
              <div className="rows__meta">
                <span>Reviewer: {i.reviewer_name || (i.reviewer_pool === 'roles.assign' ? 'Any admin' : i.reviewer_pool ? 'The helpdesk' : 'None')}</span>
                {i.decider_name && i.decider_name !== i.reviewer_name && <span>Decided by {i.decider_name}</span>}
                {costWords(i) && <span>{costWords(i)}</span>}
                {trainingWords(i) && <span>{trainingWords(i)}</span>}
                {i.reason && <span>“{i.reason}”</span>}
              </div>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}
