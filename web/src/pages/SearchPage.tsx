import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { getJSON, sendJSON } from '../api/client'
import { Button, EmptyState, ErrorState, Select, Skeleton, TextField } from '../components'
import { AskForData } from './AskForData'
import type { MySource } from './iglooDataView'
import { askFor, helpEvent, remember } from './Palette'
import { groupName, resultOptions, type SearchResult, type SearchResults, type SearchType } from './searchView'
import './search.css'

const types = Object.keys(groupName) as SearchType[]

/** All results for a search, with a filter by type and pins (spec §29.2). */
export function SearchPage() {
  const [params, setParams] = useSearchParams()
  const q = params.get('q') ?? ''
  const type = (params.get('type') ?? '') as SearchType | ''
  const [text, setText] = useState(q)
  const [found, setFound] = useState<SearchResults>()
  const [failed, setFailed] = useState(false)
  const [attempt, setAttempt] = useState(0)
  const [said, setSaid] = useState('')
  const [asking, setAsking] = useState<MySource>()
  useEffect(() => {
    if (!q.trim()) return setFound(undefined)
    let live = true
    getJSON<SearchResults>(`/api/search?q=${encodeURIComponent(q)}&limit=${type ? 50 : 10}${type ? `&type=${type}` : ''}`).then(
      (got) => live && (setFound(got), setFailed(false)),
      () => live && setFailed(true),
    )
    return () => {
      live = false
    }
  }, [q, type, attempt])
  const set = (next: { q?: string; type?: string }) => {
    const p = { q: next.q ?? q, type: next.type ?? type }
    setParams(Object.fromEntries(Object.entries(p).filter(([, v]) => v)))
  }
  const pin = (r: SearchResult) =>
    sendJSON(r.pinned ? 'DELETE' : 'PUT', '/api/search/pins', { type: r.type, id: r.id }).then(
      () => {
        setSaid(r.pinned ? `Unpinned ${r.title}.` : `Pinned ${r.title}. It shows first when you open search.`)
        setAttempt((n) => n + 1)
      },
      () => setSaid(r.pinned ? 'Couldn’t unpin it. Try again.' : 'Couldn’t pin it: you can pin 20 results. Unpin one first.'),
    )

  return (
    <main className="page">
      <h1>Search</h1>
      <form
        className="filters"
        role="search"
        onSubmit={(e) => {
          e.preventDefault()
          set({ q: text.trim() })
        }}
      >
        <TextField label="Search for" type="search" value={text} onChange={(e) => setText(e.target.value)} maxLength={200} data-tour="search-page-input" />
        <Select label="Show" value={type} onChange={(e) => set({ type: e.target.value })} data-tour="search-page-type">
          <option value="">Everything</option>
          {types.map((t) => (
            <option key={t} value={t}>
              {groupName[t]}
            </option>
          ))}
        </Select>
        <Button type="submit" variant="primary">
          Search
        </Button>
      </form>
      <p className="visually-hidden" role="status">
        {said}
      </p>
      {said && <p className="notice">{said}</p>}
      {!q.trim() ? (
        <EmptyState title="Search Iglu">Type part of a name above, or press Ctrl+K anywhere to search and act from the keyboard.</EmptyState>
      ) : failed ? (
        <ErrorState title="Can’t search" onRetry={() => setAttempt((n) => n + 1)}>
          Check your connection and try again.
        </ErrorState>
      ) : !found ? (
        <Skeleton label="Searching" />
      ) : found.groups.length === 0 ? (
        <EmptyState title={`Nothing found for “${q}”`}>Try fewer letters, another word, or Everything under Show.</EmptyState>
      ) : (
        found.groups.map((g) => (
          <section key={g.type} aria-labelledby={`search-${g.type}`} data-tour={`search-group-${g.type}`}>
            <div className="page__section-header">
              <h2 id={`search-${g.type}`}>
                {groupName[g.type]} <span className="palette__count">{g.total}</span>
              </h2>
              {g.total > g.results.length && (
                <Button variant="ghost" onClick={() => set({ type: g.type })}>
                  Show all {g.total}
                </Button>
              )}
            </div>
            <ul className="rows" aria-label={groupName[g.type]}>
              {g.results.map((r) => (
                <li key={r.id} className="rows__split">
                  <ResultLink result={r} onAsk={(slug) => askFor(slug).then((got) => (typeof got === 'string' ? setSaid(got) : setAsking(got)))} />
                  {/* A provider repository of no project is not in the index, so it cannot be pinned. */}
                  {(r.type !== 'repo' || r.link) && <Button variant="ghost" aria-pressed={r.pinned} onClick={() => pin(r)} aria-label={`${r.pinned ? 'Unpin' : 'Pin'} ${r.title}`}>
                    {r.pinned ? 'Unpin' : 'Pin'}
                  </Button>}
                </li>
              ))}
            </ul>
          </section>
        ))
      )}
      {asking && <AskForData source={asking} onClose={() => setAsking(undefined)} onDone={() => (setAsking(undefined), setSaid('Your request is sent.'))} />}
    </main>
  )
}

/** A result's main choice as a link, or a button for help and requests. */
function ResultLink({ result, onAsk }: { result: SearchResult; onAsk: (slug: string) => void }) {
  const main = resultOptions(result)[0]
  const meta = result.subtitle && <p className="rows__meta">{result.subtitle}</p>
  if (!main) return <div><p className="rows__title">{result.title}</p>{meta}</div>
  const a = main.act
  if (a.kind === 'go')
    return (
      <div>
        <Link className="rows__title" to={a.to} onClick={() => remember(main)}>
          {result.title}
        </Link>
        {meta}
      </div>
    )
  if (a.kind === 'new-igloo')
    return (
      <div>
        <Link className="rows__title" to="/" state={{ newIgloo: true, repo: a.repo }}>
          {main.label}
        </Link>
        {meta}
      </div>
    )
  if (a.kind === 'site')
    return (
      <div>
        <a className="rows__title" href={a.address} target="_blank" rel="noreferrer" onClick={() => remember(main)}>
          {main.label}
        </a>
        {meta}
      </div>
    )
  if (a.kind === 'help')
    return (
      <div>
        <button type="button" className="link-button rows__title" onClick={() => window.dispatchEvent(new CustomEvent(helpEvent, { detail: a.section }))}>
          {result.title}
        </button>
        {meta}
      </div>
    )
  if (a.kind === 'request')
    return (
      <div>
        <p className="rows__title">{result.title}</p>
        {meta}
        <Button variant="ghost" onClick={() => onAsk(a.source)}>
          Request access
        </Button>
      </div>
    )
  return (
    <div>
      <p className="rows__title">{result.title}</p>
      {meta}
    </div>
  )
}
