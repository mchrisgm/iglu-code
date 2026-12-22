import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { getJSON } from '../api/client'
import { budgetLine, money, type MyUsage } from './usageView'

/** The Dashboard's "This month so far" (spec §14.5), and a team budget that is nearly or wholly used. */
export function MonthSoFar() {
  const [mine, setMine] = useState<MyUsage>()
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    getJSON<MyUsage>('/api/me/usage').then(setMine, () => setFailed(true))
  }, [])
  if (failed)
    return (
      <p className="rows__meta">
        <span>Unable to load this month’s usage.</span> <Link to="/usage">Open Usage</Link>
      </p>
    )
  if (!mine) return null
  return (
    <>
      {mine.budgets
        .filter((b) => b.state !== 'ok')
        .map((b) => (
          <p key={b.group.id} className={b.blocks_starts ? 'notice notice--error' : 'notice'} data-tour="dashboard-budget">
            {budgetLine(b)}
          </p>
        ))}
      {mine.currency && (
        <p className="rows__meta" data-tour="dashboard-usage">
          <Link to="/usage">This month so far: {money(mine.cost.total, mine.currency)}</Link>
        </p>
      )}
    </>
  )
}
