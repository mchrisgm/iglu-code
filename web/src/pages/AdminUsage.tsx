import { useState, type FormEvent } from 'react'
import { Link, useLocation, useOutletContext, useSearchParams } from 'react-router'
import { getJSON, sendJSON, type Me } from '../api/client'
import { Button, ButtonLink, Dialog, EmptyState, ErrorState, Select, Skeleton, StatusBadge, TextField } from '../components'
import { dateFormat, dayOf, fromWall } from '../time'
import { stepUp } from './roleDraft'
import { StepUp } from './StepUp'
import { Report } from './Usage'
import { draftOfRates, formOfRates, keptRates, monthName, priceText, prices, rateState, statementPath, type RatesForm, type UsageRates } from './usageView'
import { refusal, useChange } from './useChange'
import { useLoad } from './useLoad'
import './usage.css'

const when = dateFormat({ dateStyle: 'medium', timeStyle: 'short' }).format

/** Admin → Usage & chargeback: cost by cost centre, team, person, igloo, template or month, its files and the month's statement (spec §14.5). */
export function AdminUsage() {
  const [params] = useSearchParams()
  const now = dayOf(new Date()).slice(0, 7)
  const period = params.get('period') ?? now
  const month = /^\d{4}-\d{2}$/.test(period) ? period : now
  const centre = params.get('cost_centre') ?? undefined
  return (
    <main className="page">
      <div className="page__section-header">
        <h1>Usage and chargeback</h1>
        <div className="page__actions">
          <ButtonLink href={statementPath(month, centre)} download data-tour="usage-statement">
            Statement for {monthName(month)}
          </ButtonLink>
        </div>
      </div>
      <p className="page__hint">
        What igloos cost the teams they are billed to, at the rates in force each hour. A statement is a file with a page for each cost centre, to open and print. <Link to="/admin/usage/rates">See the rates</Link>
      </p>
      <Report scope="all" month={now} />
    </main>
  )
}

/** Admin → Usage & chargeback → Rates: what usage costs, by the date it starts to (spec §14.3). */
export function UsageRatesPage() {
  const me = useOutletContext<Me>()
  const may = me.permissions.includes('rates.propose')
  const loaded = useLoad(() => getJSON<{ rates: UsageRates[] }>('/api/admin/usage-rates'))
  const { pathname } = useLocation()
  const [kept, setKept] = useState(() => keptRates(stepUp.take(sessionStorage, pathname)))
  const [adding, setAdding] = useState(!!kept)
  const [removing, setRemoving] = useState<UsageRates>()
  const [notice, setNotice] = useState('')
  const rates = loaded.status === 'ready' ? loaded.data.rates : []
  const closeNew = () => {
    setAdding(false)
    setKept(undefined)
  }
  const done = (said: string) => {
    closeNew()
    setRemoving(undefined)
    setNotice(said)
    loaded.refresh()
  }
  const add = may && loaded.status === 'ready' && (
    <Button variant="primary" icon="plus" onClick={() => setAdding(true)} data-tour="rates-add">
      Set new rates
    </Button>
  )
  return (
    <main className="page">
      <Link to="/admin/usage" className="page__back">
        Back to usage and chargeback
      </Link>
      <div className="page__section-header">
        <h1>Rates</h1>
        {rates.length > 0 && add}
      </div>
      <p className="page__hint">What usage costs. Rates never change once they are in force: new ones take over from an hour you choose, and what earlier hours cost stays as it was.</p>
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {loaded.status === 'loading' ? (
        <Skeleton label="Loading the rates" lines={6} />
      ) : loaded.status === 'error' ? (
        loaded.error.status === 403 ? (
          <ErrorState title="You don’t have access to the rates">{loaded.error.detail || 'Reading them needs usage.read_all or rates.propose.'}</ErrorState>
        ) : (
          <ErrorState title="Unable to load the rates" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        )
      ) : rates.length === 0 ? (
        <EmptyState title="No rates yet" action={add || undefined}>
          Until there are, Iglu measures what igloos use and gives it no price.
        </EmptyState>
      ) : (
        <ul className="rows" aria-label="Rates" data-tour="rates">
          {rates.map((r) => {
            const state = rateState(r, new Date())
            return (
              <li key={r.id}>
                <div className="page__section-header">
                  <div className="rows__title">
                    <span>From {when(new Date(r.effective_from))}</span>
                    <StatusBadge tone={state === 'In force' ? 'running' : state === 'To come' ? 'info' : 'neutral'}>{state}</StatusBadge>
                  </div>
                  <div className="page__actions">
                    <Link to={`/admin/usage/rates/${r.id}/history`}>History</Link>
                    {may && state === 'To come' && (
                      <Button variant="ghost" onClick={() => setRemoving(r)} data-tour="rates-remove">
                        Remove
                      </Button>
                    )}
                  </div>
                </div>
                <p className="rows__meta">
                  <span>{r.currency}</span>
                  <span>{r.basis === 'used' ? 'Running time is charged for cores and memory in use' : 'Running time is charged for cores and memory given'}</span>
                  {r.created_by && <span>Set by {r.created_by.name}</span>}
                </p>
                <dl className="facts">
                  {priceText(r).map((p) => (
                    <div key={p.label} className="rates__fact">
                      <dt>{p.label}</dt>
                      <dd>{p.price}</dd>
                    </div>
                  ))}
                </dl>
              </li>
            )
          })}
        </ul>
      )}
      {adding && loaded.status === 'ready' && <NewRates from={rates.find((r) => r.in_force) ?? rates[0]} kept={kept} onClose={closeNew} onDone={done} />}
      {removing && <RemoveRates rates={removing} onClose={() => setRemoving(undefined)} onDone={done} />}
    </main>
  )
}

function NewRates({ from, kept, onClose, onDone }: { from?: UsageRates; kept?: RatesForm; onClose: () => void; onDone: (said: string) => void }) {
  const [form, setForm] = useState<RatesForm>(() => kept ?? formOfRates(from))
  const set = (change: Partial<RatesForm>) => setForm({ ...form, ...change })
  const { draft, wrong } = draftOfRates(form, fromWall)
  const change = useChange(() => onDone('Rates set.'), onClose)
  const field = change.error?.details.field
  const save = (e: FormEvent) => {
    e.preventDefault()
    if (draft) change.run(() => sendJSON('POST', '/api/admin/usage-rates', draft))
  }
  const problem = (field: string) => wrong[field] ?? (change.error?.details.field === field ? change.error.detail : undefined)
  return (
    <Dialog
      open
      size="large"
      onClose={onClose}
      title="Set new rates"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="new-rates" loading={change.busy} disabled={!draft} data-tour="rates-save">
            Set rates
          </Button>
        </>
      }
    >
      <form id="new-rates" onSubmit={save} className="quota-form">
        <p className="page__hint">{from ? 'These start as the rates in force. ' : ''}Leave a price empty for free. Changes go through change approval.</p>
        <div className="rates__prices">
          <TextField label="From" type="datetime-local" step={3600} value={form.from} onChange={(e) => set({ from: e.target.value })} error={problem('effective_from')} help="On the hour. Empty for the next full hour." />
          <TextField label="Currency" value={form.currency} maxLength={3} onChange={(e) => set({ currency: e.target.value.toUpperCase() })} error={problem('currency')} help="A new one has to start on the first of a month." />
          <Select label="Charge running time for" value={form.basis} onChange={(e) => set({ basis: e.target.value as RatesForm['basis'] })}>
            <option value="allocated">Cores and memory given</option>
            <option value="used">Cores and memory in use</option>
          </Select>
        </div>
        <div className="rates__prices">
          {prices.map((p) => (
            <TextField key={p.key} label={p.label} inputMode="decimal" value={form.prices[p.key] ?? ''} onChange={(e) => set({ prices: { ...form.prices, [p.key]: e.target.value } })} error={problem(p.key)} />
          ))}
        </div>
        <NamedPrices legend="Each AI request, by provider" item="Provider" rows={form.ai} onRows={(ai) => set({ ai })} error={problem('per_ai_request')} />
        <NamedPrices legend="Each GPU, per hour, by model" item="Model" rows={form.gpu} onRows={(gpu) => set({ gpu })} error={problem('per_gpu_hour')} />
        {change.error && !field && (
          <p className="notice notice--error" role="alert">
            {refusal(change.error)}
          </p>
        )}
      </form>
      <StepUp open={change.askSignIn} onClose={change.closeSignIn} draft={form} />
    </Dialog>
  )
}

type Row = { name: string; price: string }

/** Prices by name, for what has no fixed list. */
function NamedPrices({ legend, item, rows, onRows, error }: { legend: string; item: string; rows: Row[]; onRows: (r: Row[]) => void; error?: string }) {
  const change = (at: number, over: Partial<Row>) => onRows(rows.map((r, i) => (i === at ? { ...r, ...over } : r)))
  return (
    <fieldset className="rates__named">
      <legend>{legend}</legend>
      {rows.map((r, i) => (
        <div key={i} role="group" aria-label={`${item} ${i + 1}`}>
          <TextField label={item} value={r.name} maxLength={100} onChange={(e) => change(i, { name: e.target.value })} />
          <TextField label="Price" inputMode="decimal" value={r.price} onChange={(e) => change(i, { price: e.target.value })} />
          <Button variant="ghost" onClick={() => onRows(rows.filter((_, j) => j !== i))} aria-label={`Remove ${r.name || `this ${item.toLowerCase()}`}`}>
            Remove
          </Button>
        </div>
      ))}
      <span>
        <Button variant="ghost" icon="plus" onClick={() => onRows([...rows, { name: '', price: '' }])}>
          Add a {item.toLowerCase()}
        </Button>
      </span>
      {error && (
        <p className="field__error" role="alert">
          {error}
        </p>
      )}
    </fieldset>
  )
}

function RemoveRates({ rates, onClose, onDone }: { rates: UsageRates; onClose: () => void; onDone: (said: string) => void }) {
  const change = useChange(() => onDone('Rates removed.'), onClose)
  return (
    <Dialog
      open
      onClose={onClose}
      title="Remove these rates"
      footer={
        <>
          <Button onClick={onClose}>Keep them</Button>
          <Button variant="danger" onClick={() => change.run(() => sendJSON('DELETE', `/api/admin/usage-rates/${rates.id}`))} loading={change.busy} data-tour="rates-remove-confirm">
            Remove rates
          </Button>
        </>
      }
    >
      <p>The rates from {when(new Date(rates.effective_from))} never take over, and those before them stay in force.</p>
      {change.error && (
        <p className="notice notice--error" role="alert">
          {refusal(change.error)}
        </p>
      )}
      <StepUp open={change.askSignIn} onClose={change.closeSignIn} />
    </Dialog>
  )
}
