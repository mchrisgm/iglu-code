import { useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'
import { getJSON } from '../api/client'
import { ButtonLink, EmptyState, ErrorState, Select, Skeleton } from '../components'
import {
  breakdown,
  budgetLine,
  dimensions,
  drill,
  exportPath,
  money,
  monthName,
  monthsBack,
  monthSpan,
  parts,
  perMonth,
  periods,
  reportPath,
  rowName,
  shortMoney,
  shortMonth,
  spanOf,
  usedText,
  type Dimension,
  type MonthCost,
  type MyUsage,
  type UsageCost,
  type UsageQuery,
  type UsageReport,
  type UsageRow,
} from './usageView'
import { useLoad } from './useLoad'
import './usage.css'

/** Usage: what your igloos cost this month and in the six before it (spec §14.5), and for a team's owner, the team's. */
export function MyUsagePage() {
  const [params] = useSearchParams()
  const teams = params.has('teams')
  const loaded = useLoad(async () => {
    const mine = await getJSON<MyUsage>('/api/me/usage')
    const months = monthsBack(mine.month, 6)
    const report = await getJSON<UsageReport>(reportPath({ scope: 'mine', from: `${months[0]}-01`, to: monthSpan(mine.month).to }, 'month'))
    return { mine, months: perMonth(report.rows, months), scopes: report.scopes }
  })
  return (
    <main className="page">
      <h1>Usage</h1>
      {loaded.status === 'loading' ? (
        <Skeleton label="Loading your usage" lines={8} />
      ) : loaded.status === 'error' ? (
        <ErrorState title="Unable to load your usage" onRetry={loaded.retry}>
          Check your connection and try again.
        </ErrorState>
      ) : (
        <>
          {loaded.data.scopes.includes('groups') && (
            <nav className="tabs" aria-label="Whose usage" data-tour="usage-tabs">
              <Link to="/usage" aria-current={teams ? undefined : 'page'}>
                Mine
              </Link>
              <Link to="/usage?teams" aria-current={teams ? 'page' : undefined}>
                My teams
              </Link>
            </nav>
          )}
          {teams ? <Report scope="groups" month={loaded.data.mine.month} /> : <Mine mine={loaded.data.mine} months={loaded.data.months} />}
        </>
      )}
    </main>
  )
}

function Mine({ mine, months }: { mine: MyUsage; months: MonthCost[] }) {
  const [month, setMonth] = useState(mine.month)
  const picked = months.find((m) => m.month === month) ?? months[months.length - 1]
  return (
    <>
      <p className="page__hint">What your igloos used, and what that costs the team they are billed to.</p>
      {mine.budgets.map((b) => (
        <p key={b.group.id} className={b.blocks_starts ? 'notice notice--error' : 'notice'} data-tour="usage-budget">
          {budgetLine(b)}
        </p>
      ))}
      {!picked.currency && <p className="notice">{monthName(picked.month)} has no prices, so this shows only what was used.</p>}
      <MonthBars months={months} picked={month} onPick={setMonth} />
      <MonthDetail key={month} month={picked} />
    </>
  )
}

/** A column for each month, each a button that shows that month below. */
function MonthBars({ months, picked, onPick }: { months: MonthCost[]; picked: string; onPick: (month: string) => void }) {
  const top = Math.max(...months.map((m) => m.cost.total)) || 1
  return (
    <section aria-labelledby="usage-months">
      <h2 id="usage-months">By month</h2>
      <ul className="months" data-tour="usage-months">
        {months.map((m) => (
          <li key={m.month}>
            <button type="button" aria-pressed={m.month === picked} aria-label={`${monthName(m.month)}: ${money(m.cost.total, m.currency)}`} onClick={() => onPick(m.month)}>
              <span className="months__value">{shortMoney(m.cost.total, m.currency)}</span>
              <span className="months__plot">
                <span className="months__bar" style={{ height: `${(m.cost.total / top) * 100}%` }} />
              </span>
              <span className="months__name">{shortMonth(m.month)}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}

function MonthDetail({ month }: { month: MonthCost }) {
  const loaded = useLoad(() => getJSON<UsageReport>(reportPath({ scope: 'mine', ...monthSpan(month.month) }, 'igloo')))
  return (
    <>
      <section aria-labelledby="usage-breakdown" data-tour="usage-breakdown">
        <h2 id="usage-breakdown">
          {monthName(month.month)}: {money(month.cost.total, month.currency)}
        </h2>
        <CostBars cost={month.cost} currency={month.currency} />
      </section>
      <section aria-labelledby="usage-igloos" data-tour="usage-igloos">
        <h2 id="usage-igloos">By igloo</h2>
        {loaded.status === 'loading' ? (
          <Skeleton label="Loading your igloos’ usage" lines={4} />
        ) : loaded.status === 'error' ? (
          <ErrorState title="Unable to load your igloos’ usage" onRetry={loaded.retry}>
            Check your connection and try again.
          </ErrorState>
        ) : loaded.data.rows.length === 0 ? (
          <EmptyState title={`No igloos in ${monthName(month.month)}`}>An igloo you make appears here within a minute.</EmptyState>
        ) : (
          <UsageRows by="igloo" rows={loaded.data.rows} label="Usage by igloo" />
        )}
      </section>
    </>
  )
}

/** What a cost is made of: a bar each, the dearest first, on one scale. */
function CostBars({ cost, currency }: { cost: UsageCost; currency: string }) {
  const items = breakdown(cost)
  if (items.length === 0) return <p className="page__hint">Nothing was charged for.</p>
  return (
    <ul className="costs" aria-label="Cost by what is charged for">
      {items.map((p) => (
        <li key={p.key}>
          <span className="costs__label">{p.label}</span>
          <span className="costs__value">{money(p.amount, currency)}</span>
          <span className="costs__plot" aria-hidden="true">
            <span style={{ width: `${(p.amount / items[0].amount) * 100}%` }} />
          </span>
        </li>
      ))}
    </ul>
  )
}

/** A report's rows: a name, a cost with its bar, and what was used. `to` gives a row's own report. */
function UsageRows({ by, rows, label, to }: { by: string; rows: UsageRow[]; label: string; to?: (r: UsageRow) => { search: string; state: unknown } | undefined }) {
  const top = Math.max(...rows.map((r) => r.cost.total)) || 1
  return (
    <ul className="rows" aria-label={label}>
      {rows.map((r) => {
        const link = to?.(r)
        const name = rowName(by, r)
        return (
          <li key={`${r.key} ${r.currency}`} className="usage-row">
            <div className="usage-row__head">
              {link ? (
                <Link to={{ search: link.search }} state={link.state} className="rows__long">
                  {name}
                </Link>
              ) : (
                <span className="rows__long">{name}</span>
              )}
              <strong>{money(r.cost.total, r.currency)}</strong>
            </div>
            {r.currency && (
              <span className="costs__plot" aria-hidden="true">
                <span style={{ width: `${(r.cost.total / top) * 100}%` }} />
              </span>
            )}
            <div className="rows__meta">
              {by !== 'igloo' && r.igloos > 0 && <span>{r.igloos === 1 ? '1 igloo' : `${r.igloos} igloos`}</span>}
              {usedText(r.used).map((t) => (
                <span key={t}>{t}</span>
              ))}
            </div>
          </li>
        )
      })}
    </ul>
  )
}

const filters = ['cost_centre', 'group', 'user', 'template', 'igloo'] as const
const filterWords: Record<(typeof filters)[number], string> = { cost_centre: 'Cost centre', group: 'Team', user: 'Person', template: 'Template', igloo: 'Igloo' }

/**
 * Usage added up by one thing for a period, where opening a row adds up what
 * is in it (spec §14.5). What it shows is in the address, so a link shares it.
 */
export function Report({ scope, month }: { scope: 'groups' | 'all'; month: string }) {
  const [params, setParams] = useSearchParams()
  const { state } = useLocation()
  // Names of what it is narrowed to, from the rows opened; a link opened cold has only the ids.
  const names = (state as { names?: Record<string, string> } | null)?.names ?? {}
  const offered = dimensions.filter((d) => scope === 'all' || d.by !== 'cost_centre')
  const by = offered.find((d) => d.by === params.get('by'))?.by ?? offered[0].by
  const period = params.get('period') ?? month
  const query: UsageQuery = { scope, ...spanOf(period, month), ...Object.fromEntries(filters.map((f) => [f, params.get(f) ?? undefined])) }
  const set = (change: Record<string, string | undefined>) => {
    // The address, not `params`: that one still holds a filter changed just before, until the page is drawn again.
    const next = new URLSearchParams(window.location.search)
    for (const [k, v] of Object.entries(change)) v === undefined ? next.delete(k) : next.set(k, v)
    setParams(next, { state: { names } })
  }
  const on = filters.filter((f) => params.get(f))
  return (
    <>
      <div className="usage-filters" data-tour="usage-filters">
        <Select label="Period" value={period} onChange={(e) => set({ period: e.target.value })}>
          {periods(month).map((p) => (
            <option key={p.value} value={p.value}>
              {p.label}
            </option>
          ))}
        </Select>
        <Select label="Add up by" value={by} onChange={(e) => set({ by: e.target.value })}>
          {offered.map((d) => (
            <option key={d.by} value={d.by}>
              {d.label}
            </option>
          ))}
        </Select>
      </div>
      {on.length > 0 && (
        <ul className="usage-chips" aria-label="Narrowed to">
          {on.map((f) => {
            const name = names[f] ?? (f === 'cost_centre' || f === 'template' ? params.get(f) : undefined)
            const what = name ? `${filterWords[f]} ${name}` : `One ${filterWords[f].toLowerCase()}`
            return (
              <li key={f}>
                <button type="button" onClick={() => set({ [f]: undefined })} aria-label={`Show all, not only ${what}`}>
                  {what} <span aria-hidden="true">×</span>
                </button>
              </li>
            )
          })}
        </ul>
      )}
      <Rows key={reportPath(query, by)} query={query} by={by} to={(r) => {
        const search = drill(params, by, r.key)
        return search === undefined ? undefined : { search, state: { names: { ...names, [by]: rowName(by, r) } } }
      }} />
    </>
  )
}

function Rows({ query, by, to }: { query: UsageQuery; by: Dimension; to: (r: UsageRow) => { search: string; state: unknown } | undefined }) {
  const loaded = useLoad(() => getJSON<UsageReport>(reportPath(query, by)))
  if (loaded.status === 'loading') return <Skeleton label="Loading the report" lines={8} />
  if (loaded.status === 'error')
    return loaded.error.status === 403 ? (
      <ErrorState title="You don’t have access to this report">{loaded.error.detail || 'It needs the usage.read_all permission.'}</ErrorState>
    ) : (
      <ErrorState title="Unable to load the report" onRetry={loaded.retry}>
        {loaded.error.status === 400 ? loaded.error.detail : 'Check your connection and try again.'}
      </ErrorState>
    )
  const { rows } = loaded.data
  if (rows.length === 0) return <EmptyState title="Nothing used in this period">Pick another period, or remove what the report is narrowed to.</EmptyState>
  return (
    <>
      {totals(rows).map((t) => (
        <section key={t.currency} aria-label={t.currency ? `Total in ${t.currency}` : 'Total without a price'} data-tour="usage-total">
          <h2>Total: {money(t.cost.total, t.currency)}</h2>
          {t.currency ? <CostBars cost={t.cost} currency={t.currency} /> : <p className="page__hint">Used before the first rates, so it has no price.</p>}
        </section>
      ))}
      <section aria-labelledby="usage-rows" data-tour="usage-rows">
        <div className="page__section-header">
          <h2 id="usage-rows">By {dimensions.find((d) => d.by === by)!.label.toLowerCase()}</h2>
          <div className="page__actions" data-tour="usage-export">
            <ButtonLink href={exportPath(query, 'month')} download variant="ghost">
              CSV by month
            </ButtonLink>
            <ButtonLink href={exportPath(query, 'hour')} download variant="ghost">
              CSV by hour
            </ButtonLink>
          </div>
        </div>
        <UsageRows by={by} rows={rows} label="Usage" to={to} />
      </section>
    </>
  )
}

/** The rows' costs added up, a total for each currency. */
function totals(rows: UsageRow[]) {
  const all = new Map<string, UsageCost>()
  for (const { currency, cost } of rows) {
    const sum = all.get(currency)
    if (!sum) all.set(currency, { ...cost })
    else for (const key of [...parts.map((p) => p.key), 'total'] as const) sum[key] += cost[key]
  }
  return [...all].map(([currency, cost]) => ({ currency, cost }))
}
