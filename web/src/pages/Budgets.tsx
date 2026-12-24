import { useState, type FormEvent } from 'react'
import { Link, useLocation, useParams } from 'react-router'
import { getJSON, sendJSON } from '../api/client'
import { Button, Dialog, EmptyState, ErrorState, Skeleton, StatusBadge, TextField } from '../components'
import { dateFormat } from '../time'
import { ObjectTabs } from './History'
import { stepUp } from './roleDraft'
import { StepUp } from './StepUp'
import { keptBudget, money, monthName, parseMoney, parseThresholds, spentText, type BudgetTopUp, type BudgetWork, type GroupBudget } from './usageView'
import { refusal, useChange } from './useChange'
import { useLoad } from './useLoad'
import './usage.css'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** Admin → Budgets: every team with a monthly budget and how it stands (spec §14.4). */
export function Budgets() {
  const loaded = useLoad(() => getJSON<{ budgets: GroupBudget[] }>('/api/admin/budgets'))
  return (
    <main className="page">
      <h1>Budgets</h1>
      <p className="page__hint">
        What teams may spend in a month, for the igloos billed to them and to the teams below them. Set one on a group’s Budget tab. <Link to="/admin/groups">Go to groups</Link>
      </p>
      {loaded.status === 'loading' ? (
        <Skeleton label="Loading the budgets" lines={6} />
      ) : loaded.status === 'error' ? (
        loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to budgets">{loaded.error.detail || 'It needs the budgets.manage permission.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the budgets" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )
      ) : loaded.data.budgets.length === 0 ? (
        <EmptyState title="No budgets yet">Open a group and choose Budget to say what its team may spend in a month.</EmptyState>
      ) : (
        <ul className="rows" aria-label="Budgets" data-tour="budgets">
          {loaded.data.budgets.map((b) => (
            <li key={b.group.id}>
              <div className="rows__title">
                <Link to={`/admin/groups/${b.group.id}/budget`}>{b.group.name}</Link>
                <State budget={b} />
              </div>
              <BudgetBar budget={b} />
              <p className="rows__meta">
                <span>{spentText(b)}</span>
                {b.cost_centre && <span>{b.cost_centre}</span>}
              </p>
            </li>
          ))}
        </ul>
      )}
    </main>
  )
}

function State({ budget: b }: { budget: GroupBudget }) {
  return (
    <>
      {b.used_up && <StatusBadge tone="danger">Used up</StatusBadge>}
      {b.waiting && <StatusBadge tone="info">Top-up to decide</StatusBadge>}
    </>
  )
}

/** How much is spent, with a tick at each alert level below 100%. */
function BudgetBar({ budget: b }: { budget: GroupBudget }) {
  if (b.amount === undefined) return null
  return (
    <span className="budget__bar" role="meter" aria-label={`Budget used by ${b.group.name}`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.min(100, b.percent)} aria-valuetext={spentText(b)}>
      <span className={b.used_up ? 'budget__fill budget__fill--high' : 'budget__fill'} style={{ width: `${Math.min(100, b.percent)}%` }} />
      {b.alert_thresholds
        .filter((t) => t < 100)
        .map((t) => (
          <span key={t} className="budget__tick" style={{ insetInlineStart: `${t}%` }} />
        ))}
    </span>
  )
}

/** Admin → Groups → a group → Budget: this month's spending, its limit and its top-ups (spec §14.4). */
export function GroupBudgetPage() {
  const { id = '' } = useParams()
  return <GroupBudgetView key={id} id={id} />
}

function GroupBudgetView({ id }: { id: string }) {
  const loaded = useLoad(() => getJSON<GroupBudget>(`/api/admin/budgets/${id}`))
  const { pathname } = useLocation()
  const [kept, setKept] = useState(() => keptBudget(stepUp.take(sessionStorage, pathname)))
  const [doing, setDoing] = useState(kept?.doing)
  const [notice, setNotice] = useState('')
  const back = (
    <Link to={`/admin/groups/${id}`} className="page__back">
      Back to the group
    </Link>
  )
  if (loaded.status !== 'ready') {
    return (
      <main className="page">
        {back}
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading the group’s budget" lines={6} />
        ) : loaded.error.status === 404 ? (
          <ErrorState title="There is no such group">It may have been deleted. Go back to all groups to find it.</ErrorState>
        ) : loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to this group’s budget">{loaded.error.detail || 'Reading it needs usage.read_all or budgets.manage for the group, or owning it or a group above it.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the group’s budget" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )}
      </main>
    )
  }
  const b = loaded.data
  // Loads again after a refusal too, so that opening it again starts from how the budget stands now.
  const close = () => {
    setDoing(undefined)
    setKept(undefined)
    loaded.refresh()
  }
  const done = (said: string) => {
    setNotice(said)
    close()
  }
  return (
    <main className="page">
      {back}
      <div className="page__section-header">
        <h1>{b.group.name}</h1>
        <div className="page__actions">
          {b.can_ask && b.amount !== undefined && !b.waiting && (
            <Button onClick={() => setDoing('ask')} data-tour="budget-ask">
              Ask for a top-up
            </Button>
          )}
          {b.can_manage && (
            <Button variant={b.amount === undefined ? 'primary' : 'secondary'} onClick={() => setDoing('set')} data-tour="budget-set">
              {b.amount === undefined ? 'Set a budget' : 'Change the budget'}
            </Button>
          )}
        </div>
      </div>
      <ObjectTabs kind="group" id={b.group.id} current="budget" />
      <p className="page__hint">
        Covers the igloos billed to {b.group.name} and to every group below it.{' '}
        {b.version > 0 && (
          <Link to={`/admin/groups/${b.group.id}/budget/history`} data-tour="budget-history">
            Changes to this budget
          </Link>
        )}
      </p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <section aria-labelledby="budget-month" data-tour="budget-month">
        <div className="rows__title">
          <h2 id="budget-month">{monthName(b.month)}, so far</h2>
          <State budget={b} />
        </div>
        {!b.currency && <p className="notice">No prices are set yet, so nothing counts as spent.</p>}
        <BudgetBar budget={b} />
        <dl className="facts">
          <dt>Spent</dt>
          <dd>{spentText(b)}</dd>
          {b.amount !== undefined && (
            <>
              <dt>Budget</dt>
              <dd>
                {money(b.amount, b.currency)} a month{b.topped_up > 0 && `, and ${money(b.topped_up, b.currency)} topped up this month`}
              </dd>
              <dt>Alerts at</dt>
              <dd>{b.alert_thresholds.map((t) => `${t}%`).join(', ')}, to the group’s owners and finance</dd>
            </>
          )}
          <dt>Cost centre</dt>
          <dd>{b.cost_centre || 'None on the group: its members’ own, or the firm’s default'}</dd>
          {b.updated_by && b.updated_at && (
            <>
              <dt>Last changed</dt>
              <dd>
                {when(b.updated_at)} by {b.updated_by.name}
              </dd>
            </>
          )}
        </dl>
      </section>
      {(b.top_ups?.length ?? 0) > 0 && (
        <section aria-labelledby="budget-topups" data-tour="budget-topups">
          <h2 id="budget-topups">Top-ups this month</h2>
          <ul className="rows" aria-label="Top-ups">
            {b.top_ups!.map((t) => (
              <TopUp key={t.id} topUp={t} budget={b} onClose={close} onDone={done} />
            ))}
          </ul>
        </section>
      )}
      {doing === 'set' && <SetBudget budget={b} kept={kept} onClose={close} onDone={done} />}
      {doing === 'ask' && <AskTopUp budget={b} kept={kept} onClose={close} onDone={done} />}
    </main>
  )
}

const states = { pending: ['info', 'Waiting'], approved: ['success', 'Approved'], rejected: ['neutral', 'Rejected'] } as const

function TopUp({ topUp: t, budget: b, onClose, onDone }: { topUp: BudgetTopUp; budget: GroupBudget; onClose: () => void; onDone: (said: string) => void }) {
  const [deciding, setDeciding] = useState<'approve' | 'reject'>()
  const [tone, word] = states[t.status]
  return (
    <li className="rows__split">
      <div className="rows__grow">
        <div className="rows__title">
          <span>{money(t.amount, b.currency)}</span>
          <StatusBadge tone={tone}>{word}</StatusBadge>
        </div>
        <span className="rows__long">{t.reason}</span>
        <div className="rows__meta">
          <span>
            Asked {when(t.requested_at)} by {t.requested_by?.name ?? 'a deleted account'}
          </span>
          {t.decided_at && (
            <span>
              {word} {when(t.decided_at)} by {t.decided_by?.name ?? 'a deleted account'}
              {t.note && `: ${t.note}`}
            </span>
          )}
          {t.status === 'pending' && t.mine && <span>Someone else decides it.</span>}
        </div>
      </div>
      {t.status === 'pending' && b.can_manage && !t.mine && (
        <div className="page__actions">
          <Button variant="ghost" onClick={() => setDeciding('reject')} data-tour="budget-reject">
            Reject
          </Button>
          <Button onClick={() => setDeciding('approve')} data-tour="budget-approve">
            Approve
          </Button>
        </div>
      )}
      {deciding && <Decide topUp={t} budget={b} decision={deciding} onClose={() => (setDeciding(undefined), onClose())} onDone={(said) => (setDeciding(undefined), onDone(said))} />}
    </li>
  )
}

function Decide({ topUp, budget, decision, onClose, onDone }: { topUp: BudgetTopUp; budget: GroupBudget; decision: 'approve' | 'reject'; onClose: () => void; onDone: (said: string) => void }) {
  const [note, setNote] = useState('')
  const amount = money(topUp.amount, budget.currency)
  const change = useChange(() => onDone(decision === 'approve' ? `Approved. ${budget.group.name} has ${amount} more this month.` : 'Rejected.'), onClose)
  const send = (e: FormEvent) => {
    e.preventDefault()
    change.run(() => sendJSON('POST', `/api/admin/budgets/${budget.group.id}/top-ups/${topUp.id}/decision`, { approve: decision === 'approve', note: note.trim() }))
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={decision === 'approve' ? `Approve ${amount}` : `Reject ${amount}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant={decision === 'approve' ? 'primary' : 'danger'} type="submit" form="decide-topup" loading={change.busy} data-tour="budget-decide">
            {decision === 'approve' ? 'Approve top-up' : 'Reject top-up'}
          </Button>
        </>
      }
    >
      <form id="decide-topup" onSubmit={send} className="quota-form">
        <p>
          {decision === 'approve'
            ? `${budget.group.name} may spend ${amount} more in ${monthName(budget.month)}. The budget for later months stays as it is.`
            : `The budget stays as it is, and ${topUp.requested_by?.name ?? 'whoever asked'} is told.`}
        </p>
        <TextField label="Note (optional)" value={note} maxLength={500} onChange={(e) => setNote(e.target.value)} />
        {change.error && (
          <p className="notice notice--error" role="alert">
            {refusal(change.error)}
          </p>
        )}
      </form>
      <StepUp open={change.askSignIn} onClose={change.closeSignIn} />
    </Dialog>
  )
}

function SetBudget({ budget: b, kept, onClose, onDone }: { budget: GroupBudget; kept?: BudgetWork; onClose: () => void; onDone: (said: string) => void }) {
  const [amount, setAmount] = useState(kept?.first ?? (b.amount === undefined ? '' : String(b.amount)))
  const [alerts, setAlerts] = useState(kept?.second ?? b.alert_thresholds.join(', '))
  const version = kept?.version ?? b.version // as they saw it before signing in again, so that somebody else's change is not undone
  const change = useChange(() => onDone('Budget saved.'), onClose)
  const parsed = parseMoney(amount)
  const levels = parseThresholds(alerts)
  const wrong = parsed === undefined || parsed === 0
  const ready = !wrong && levels !== undefined && (parsed !== null || b.amount !== undefined)
  const save = (e: FormEvent) => {
    e.preventDefault()
    if (ready) change.run(() => sendJSON('PUT', `/api/admin/budgets/${b.group.id}`, { version, amount: parsed ?? undefined, alert_thresholds: levels }))
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Budget for ${b.group.name}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="set-budget" loading={change.busy} disabled={!ready} data-tour="budget-save">
            Save
          </Button>
        </>
      }
    >
      <form id="set-budget" onSubmit={save} className="quota-form">
        <TextField
          label={`Budget a month${b.currency && ` (${b.currency})`}`}
          inputMode="decimal"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
          error={wrong ? 'An amount above 0, such as 800 or 800.50' : undefined}
          help={b.amount === undefined ? undefined : 'Empty takes the budget away.'}
        />
        <TextField
          label="Alert at (percent)"
          inputMode="numeric"
          value={alerts}
          onChange={(e) => setAlerts(e.target.value)}
          error={levels === undefined ? 'Whole numbers from 1 to 200, with commas between' : undefined}
          help="The group’s owners and finance are told as spending passes each. Empty for 50, 80 and 100."
        />
        <p className="page__hint">Changes go through change approval. Whether a used-up budget stops new starts is in each policy, under Usage &amp; billing.</p>
        {change.error && (
          <p className="notice notice--error" role="alert">
            {change.error.code === 'stale' ? 'Someone changed this budget since you opened it. Close this and open it again to see theirs.' : refusal(change.error)}
          </p>
        )}
      </form>
      <StepUp open={change.askSignIn} onClose={change.closeSignIn} draft={{ doing: 'set', first: amount, second: alerts, version } satisfies BudgetWork} />
    </Dialog>
  )
}

function AskTopUp({ budget: b, kept, onClose, onDone }: { budget: GroupBudget; kept?: BudgetWork; onClose: () => void; onDone: (said: string) => void }) {
  const [amount, setAmount] = useState(kept?.first ?? '')
  const [reason, setReason] = useState(kept?.second ?? '')
  const change = useChange(() => onDone('Asked. Finance has been told, and you hear when it is decided.'), onClose)
  const parsed = parseMoney(amount)
  const ready = !!parsed && !!reason.trim()
  const send = (e: FormEvent) => {
    e.preventDefault()
    if (ready) change.run(() => sendJSON('POST', `/api/admin/budgets/${b.group.id}/top-ups`, { amount: parsed, reason: reason.trim() }))
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title="Ask for a top-up"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="ask-topup" loading={change.busy} disabled={!ready} data-tour="budget-ask-send">
            Send
          </Button>
        </>
      }
    >
      <form id="ask-topup" onSubmit={send} className="quota-form">
        <p>More to spend in {monthName(b.month)} only. Someone else who manages budgets decides.</p>
        <TextField label={`Amount${b.currency && ` (${b.currency})`}`} inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} error={parsed === undefined || parsed === 0 ? 'An amount above 0, such as 200' : undefined} />
        <TextField label="Reason" value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} placeholder="Year-end risk runs" />
        {change.error && (
          <p className="notice notice--error" role="alert">
            {refusal(change.error)}
          </p>
        )}
      </form>
      <StepUp open={change.askSignIn} onClose={change.closeSignIn} draft={{ doing: 'ask', first: amount, second: reason } satisfies BudgetWork} />
    </Dialog>
  )
}
