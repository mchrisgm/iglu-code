import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react'
import { Link, useNavigate } from 'react-router'
import { ApiError, getJSON, newKey, postJSON, sendJSON, type Me } from '../api/client'
import { copyText } from '../clipboard'
import { Dialog, Icon } from '../components'
import { AskForData } from './AskForData'
import type { MySource } from './iglooDataView'
import type { Igloo } from './iglooView'
import { reportEvent } from './problemView'
import { countText, groupName, matches, resultOptions, staticOptions, type Option, type SearchResults } from './searchView'
import { emitTutorialEvent } from './tutorialBus'
import './search.css'

/** Asks the help panel to open at a section (spec §29.1, §29.2). */
export const helpEvent = 'iglu:help'

/** Remembers a chosen result for the palette's Recent list; a failure is not worth a word. */
export const remember = (o: Option) =>
  o.result && sendJSON('POST', '/api/search/recent', { type: o.result.type, id: o.result.id }).catch(() => undefined)

/**
 * The header search box and the command palette it opens, also on Ctrl+K or
 * Cmd+K (spec §29.2): grouped, permission-filtered results and actions, each
 * reached with the arrow keys and run with Enter.
 */
export function Palette({ me }: { me: Me }) {
  const [open, setOpen] = useState(false)
  const [asking, setAsking] = useState<MySource>()
  const [said, setSaid] = useState('')
  const navigate = useNavigate()
  useEffect(() => {
    const key = (e: globalThis.KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setOpen(true)
      }
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  }, [])
  useEffect(() => {
    if (open) emitTutorialEvent({ event: 'palette.opened' })
  }, [open])

  const run = async (o: Option) => {
    setOpen(false)
    remember(o)
    const a = o.act
    switch (a.kind) {
      case 'go':
        return navigate(a.to)
      case 'site':
        return window.open(a.address, '_blank', 'noopener')
      case 'help':
        return window.dispatchEvent(new CustomEvent(helpEvent, { detail: a.section }))
      case 'new-igloo':
        return navigate('/', { state: { newIgloo: true, repo: a.repo } })
      case 'copy':
        return copyText(a.text).then(
          () => setSaid(`Copied ${a.text}.`),
          () => setSaid('Couldn’t copy the name.'),
        )
      case 'start':
        return postJSON<Igloo>(`/api/igloos/${a.igloo}/start`).then(
          (i) => {
            setSaid(`Starting ${i.name}.`)
            navigate(`/igloos/${i.id}`)
          },
          (e: unknown) => setSaid(e instanceof ApiError && e.detail ? e.detail : 'Couldn’t start the igloo. Try again from its page.'),
        )
      case 'request':
        return askFor(a.source).then((got) => (typeof got === 'string' ? setSaid(got) : setAsking(got)))
      case 'finish-all':
        return setSaid(await finishAll())
      case 'report-problem':
        return window.dispatchEvent(new CustomEvent(reportEvent))
    }
  }

  return (
    <>
      <button type="button" className="search-box" aria-label="Search" aria-keyshortcuts="Control+K Meta+K" onClick={() => setOpen(true)} data-tour="search-box">
        <Icon name="search" />
        <span className="search-box__text">Search</span>
        <kbd className="search-box__keys" aria-hidden="true">
          Ctrl K
        </kbd>
      </button>
      {/* aria-live rather than role="status": it sits on every page, beside each page's own status. */}
      <p className="visually-hidden" aria-live="polite">
        {said}
      </p>
      {open && <PaletteDialog me={me} onClose={() => setOpen(false)} onRun={run} />}
      {asking && <AskForData source={asking} onClose={() => setAsking(undefined)} onDone={() => (setAsking(undefined), setSaid('Your request is sent.'))} />}
    </>
  )
}

/** The source to ask for access to, or why there is nothing to ask. */
export const askFor = (slug: string): Promise<MySource | string> =>
  getJSON<{ sources: MySource[] }>('/api/me/data-sources').then(
    ({ sources }) => {
      const source = sources.find((s) => s.slug === slug)
      if (!source) return 'That data source is no longer offered to you.'
      if (source.grant) return `You already have access to ${source.name}.`
      if (source.pending_request) return `Your request for ${source.name} is waiting for a decision.`
      return source
    },
    () => 'Couldn’t load your data sources. Try again.',
  )

/** Finishes each running igloo, leaving any with unsaved work to its own card's Finish, which shows what would be lost. */
async function finishAll(): Promise<string> {
  try {
    const { igloos } = await getJSON<{ igloos: Igloo[] }>('/api/igloos')
    const running = igloos.filter((i) => i.status === 'running')
    if (running.length === 0) return 'None of your igloos is running.'
    const left: string[] = []
    for (const i of running) {
      await sendJSON('POST', `/api/igloos/${i.id}/finish`, {}, { 'Idempotency-Key': newKey() }).catch(() => left.push(i.name))
    }
    const done = running.length - left.length
    return `Finishing ${done} of ${running.length}.${left.length ? ` Finish ${left.join(', ')} from its card: it needs a decision first.` : ''}`
  } catch {
    return 'Couldn’t load your igloos. Try again.'
  }
}

function PaletteDialog({ me, onClose, onRun }: { me: Me; onClose: () => void; onRun: (o: Option) => void }) {
  const [q, setQ] = useState('')
  const [found, setFound] = useState<SearchResults>()
  const [failed, setFailed] = useState(false)
  const [active, setActive] = useState(0)
  const listId = useId()
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => input.current?.focus(), [])
  useEffect(() => {
    let live = true
    const timer = setTimeout(
      () =>
        getJSON<SearchResults>(`/api/search?q=${encodeURIComponent(q.trim())}`).then(
          (got) => live && (setFound(got), setFailed(false)),
          () => live && setFailed(true),
        ),
      q.trim() ? 150 : 0,
    )
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [q])
  useEffect(() => setActive(0), [found])

  const typed = q.trim()
  const groups: { name: string; total?: number; options: Option[] }[] = []
  const actions = staticOptions(me).filter((o) => typed && matches(o.label, typed))
  if (actions.length) groups.push({ name: 'Actions', options: actions })
  if (!typed && found?.starting.length) {
    const pinned = found.starting.filter((r) => r.pinned)
    const recent = found.starting.filter((r) => !r.pinned)
    if (pinned.length) groups.push({ name: 'Pinned', options: pinned.flatMap(resultOptions) })
    if (recent.length) groups.push({ name: 'Recent', options: recent.flatMap(resultOptions) })
  }
  if (typed) for (const g of found?.groups ?? []) groups.push({ name: groupName[g.type], total: g.total, options: g.results.flatMap(resultOptions) })
  const all = groups.flatMap((g) => g.options)
  const current = all[Math.min(active, all.length - 1)]

  const keys = (e: KeyboardEvent<HTMLInputElement>) => {
    const move = { ArrowDown: 1, ArrowUp: -1 }[e.key]
    if (move && all.length) {
      e.preventDefault()
      setActive((a) => (a + move + all.length) % all.length)
    } else if (e.key === 'Home' && e.ctrlKey) setActive(0)
    else if (e.key === 'End' && e.ctrlKey) setActive(all.length - 1)
    // A search field clears itself on Escape and keeps the dialog open; close instead.
    else if (e.key === 'Escape') {
      e.preventDefault()
      onClose()
    } else if (e.key === 'Enter' && current) {
      e.preventDefault()
      onRun(current)
    }
  }
  const optionId = (o: Option) => `${listId}-${o.key}`

  return (
    <Dialog open title="Search Iglu" onClose={onClose}>
      <div className="palette" data-tour="palette">
        <input
          ref={input}
          className="palette__input"
          type="search"
          role="combobox"
          aria-label="Search igloos, people, help and actions"
          aria-expanded={all.length > 0}
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={current ? optionId(current) : undefined}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onKeyDown={keys}
          maxLength={200}
          data-tour="palette-input"
        />
        <p className="visually-hidden" role="status">
          {typed && found ? countText(all.length) : ''}
        </p>
        {failed && <p className="notice notice--error">Search isn’t answering. Check your connection and keep typing to try again.</p>}
        <div id={listId} role="listbox" aria-label="Results" className="palette__list">
          {groups.map((g) => (
            <div key={g.name} role="group" aria-label={g.name} className="palette__group">
              <p className="palette__heading" aria-hidden="true">
                {g.name}
                {g.total !== undefined && <span className="palette__count">{g.total}</span>}
              </p>
              {g.options.map((o) => (
                <div
                  key={o.key}
                  id={optionId(o)}
                  role="option"
                  aria-selected={o === current}
                  className="palette__option"
                  onMouseMove={() => setActive(all.indexOf(o))}
                  onClick={() => onRun(o)}
                >
                  <span className="palette__label">{o.label}</span>
                  {o.detail && <span className="palette__detail">{o.detail}</span>}
                </div>
              ))}
            </div>
          ))}
        </div>
        {typed && found && all.length === 0 && <p className="palette__empty">Nothing found for “{typed}”. Try fewer letters or another word.</p>}
        {!typed && found && found.starting.length === 0 && <p className="palette__empty">Type to search your igloos, sites, data, people, help and actions.</p>}
        {typed && (
          <Link className="palette__all" to={`/search?q=${encodeURIComponent(typed)}`} onClick={onClose} data-tour="palette-all">
            Show all results
          </Link>
        )}
      </div>
    </Dialog>
  )
}
