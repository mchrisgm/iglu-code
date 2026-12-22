import { useState } from 'react'
import { Link } from 'react-router'
import { getJSON, type AIProvider, type AIUsage as Use } from '../api/client'
import { EmptyState, ErrorState, Select, Skeleton } from '../components'
import { usageTotals } from './aiProviderView'
import { bytesText } from './iglooPageView'
import './shell.css'
import { useLoad } from './useLoad'
import { dateFormat } from '../time'

const day = dateFormat({ dateStyle: 'medium' }).format
const plural = new Intl.PluralRules('en')
const counted = (n: number, one: string, other: string) => `${n.toLocaleString()} ${plural.select(n) === 'one' ? one : other}`
const periods = [7, 30, 90, 365]
const shown = 200

/** Admin → AI providers → Usage: requests and bytes per provider, igloo and day (spec §12.11). */
export function AIUsage() {
  const [days, setDays] = useState(30)
  return (
    <main className="page">
      <Link to="/admin/ai-providers" className="page__back">
        All AI providers
      </Link>
      <h1>AI usage</h1>
      <p className="page__hint">
        How much each igloo used each AI provider, from the connections the egress proxy let through. Never what they carried. Covers the people your role reaches; days are in UTC.
      </p>
      <Select label="Period" value={days} onChange={(e) => setDays(Number(e.target.value))} data-tour="ai-usage-period">
        {periods.map((d) => (
          <option key={d} value={d}>{`Last ${d} days`}</option>
        ))}
      </Select>
      <UsageView key={days} days={days} />
    </main>
  )
}

function UsageView({ days }: { days: number }) {
  const loaded = useLoad(() =>
    Promise.all([getJSON<{ usage: Use[] }>(`/api/admin/ai-providers/usage?days=${days}`), getJSON<{ providers: AIProvider[] }>('/api/admin/ai-providers').catch(() => ({ providers: [] }))]).then(
      ([u, p]) => ({ usage: u.usage, names: new Map(p.providers.map((x) => [x.id, x.name])) }),
    ),
  )
  if (loaded.status === 'loading') return <Skeleton label="Loading AI usage" lines={6} />
  if (loaded.status === 'error')
    return loaded.error.status === 403 ? (
      <ErrorState title="You don’t have access to AI usage">It needs the igloos.read_all permission.</ErrorState>
    ) : (
      <ErrorState title="Unable to load AI usage" onRetry={loaded.retry}>
        Check your connection and try again.
      </ErrorState>
    )
  const { usage, names } = loaded.data
  const name = (id: string) => names.get(id) ?? id
  if (usage.length === 0)
    return <EmptyState title="No AI use in this period">Igloos list here once they reach a provider they chose.</EmptyState>
  return (
    <>
      <section className="templates__group" aria-labelledby="ai-usage-totals" data-tour="ai-usage-totals">
        <h2 id="ai-usage-totals">By provider</h2>
        <ul className="rows" aria-label="Usage by provider">
          {usageTotals(usage).map((t) => (
            <li key={t.provider}>
              <div className="rows__title">
                <strong>{name(t.provider)}</strong>
                <span className="rows__source">{t.provider}</span>
              </div>
              <div className="rows__meta">
                <span>{counted(t.requests, 'request', 'requests')}</span>
                <span>{`${bytesText(t.bytesUp)} sent, ${bytesText(t.bytesDown)} received`}</span>
                <span>{counted(t.igloos, 'igloo', 'igloos')}</span>
              </div>
            </li>
          ))}
        </ul>
      </section>
      <section className="templates__group" aria-labelledby="ai-usage-days" data-tour="ai-usage-days">
        <h2 id="ai-usage-days">By igloo and day</h2>
        {usage.length > shown && <p className="settings__help">{`The latest ${shown} of ${usage.length.toLocaleString()} rows.`}</p>}
        <ul className="rows" aria-label="Usage by igloo and day">
          {usage.slice(0, shown).map((u) => (
            <li key={`${u.provider} ${u.igloo_id} ${u.day}`}>
              <div className="rows__title">
                <strong>{u.igloo_name || 'Deleted igloo'}</strong>
                <span className="rows__source">{name(u.provider)}</span>
              </div>
              <div className="rows__meta">
                <span>{day(new Date(`${u.day}T00:00:00`))}</span>
                <span>{u.owner_name || 'Deleted account'}</span>
                <span>{counted(u.requests, 'request', 'requests')}</span>
                <span>{`${bytesText(u.bytes_up)} sent, ${bytesText(u.bytes_down)} received`}</span>
              </div>
            </li>
          ))}
        </ul>
      </section>
    </>
  )
}
