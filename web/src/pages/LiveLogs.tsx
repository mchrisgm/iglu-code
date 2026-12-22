import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { ApiError, getJSON } from '../api/client'
import { Button, Checkbox, Select, TextField } from '../components'
import {
  highlight,
  jumpTime,
  levels,
  logSources,
  merge,
  sourceOf,
  toJSONLines,
  topicOf,
  visibleLines,
  type Buffered,
  type LogFilters,
  type LogLine,
  type LogSource,
} from './liveLogs'
import type { LogChannel, Transport } from './useLive'

type Page = { lines: LogLine[]; next_until?: string; next_before?: number }
/** Where each source's next older page starts; null once there is none. */
type Cursors = Partial<Record<LogSource, string | null>>

const pageSize = 200
const pollEvery = 5000
// Intl's format is a bound getter, so it can be kept on its own.
const clockText = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' }).format
const dayText = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' }).format
const sourceLabel = Object.fromEntries(logSources.map((s) => [s.key, s.label])) as Record<LogSource, string>

const tag = (source: LogSource, lines: LogLine[]): Buffered[] => lines.map((l) => ({ ...l, source }))

/** One page of a source, newest first: before a time or cursor, or the newest. */
async function fetchPage(source: LogSource, from?: string, igloo?: string): Promise<{ lines: Buffered[]; next: string | null }> {
  const s = logSources.find((x) => x.key === source)!
  const [path, fixed] = s.path.split('?')
  const q = new URLSearchParams(fixed)
  q.set('limit', String(pageSize))
  if (igloo) q.set('igloo', igloo)
  if (from) q.set(s.byNumber && /^\d+$/.test(from) ? 'before' : 'until', from)
  const page = await getJSON<Page>(`${path}?${q}`)
  const next = s.byNumber ? (page.next_before !== undefined ? String(page.next_before) : null) : (page.next_until ?? null)
  return { lines: tag(source, page.lines), next }
}

/**
 * The console's live logs (spec §19.5): pick and combine sources, follow or
 * pause, filter by level, search with highlighting, jump to a time, wrap, and
 * copy or download the buffer with audit.export. With an igloo, only its lines.
 */
export function LiveLogs({ logs, transport, permissions, igloo }: { logs: LogChannel; transport: Transport; permissions: string[]; igloo?: string }) {
  const heading = useId()
  const offered = useMemo(() => logSources.filter((s) => permissions.includes(s.needs)), [permissions])
  const canExport = permissions.includes('audit.export')
  const [chosen, setChosen] = useState<LogSource[]>(() => offered.slice(0, 1).map((s) => s.key))
  const [lines, setLines] = useState<Buffered[]>([])
  const [pending, setPending] = useState<Buffered[]>([])
  const [paused, setPaused] = useState(false)
  const [jumped, setJumped] = useState<string>()
  const [jumpAt, setJumpAt] = useState('')
  const [filters, setFilters] = useState<LogFilters>({ level: 'DEBUG', q: '' })
  const [wrap, setWrap] = useState(false)
  const [cursors, setCursors] = useState<Cursors>({})
  const [refused, setRefused] = useState<LogSource[]>([])
  const [skipped, setSkipped] = useState(0)
  const [failure, setFailure] = useState<string>()
  const [loading, setLoading] = useState(false)
  const [copied, setCopied] = useState(false)
  const loaded = useRef(new Set<LogSource>())
  const pausedRef = useRef(paused)
  pausedRef.current = paused
  const box = useRef<HTMLDivElement>(null)

  const load = useCallback(async (sources: LogSource[], from?: Partial<Record<LogSource, string>>) => {
    if (sources.length === 0) return
    setLoading(true)
    try {
      const pages = await Promise.all(sources.map((s) => fetchPage(s, from?.[s], igloo)))
      setLines((b) => merge(b, pages.flatMap((p) => p.lines)))
      setCursors((c) => ({ ...c, ...Object.fromEntries(sources.map((s, i) => [s, pages[i].next])) }))
      setFailure(undefined)
    } catch (e) {
      const err = e instanceof ApiError ? e : new ApiError(0)
      setFailure(err.detail || 'The log history cannot be read right now.')
    } finally {
      setLoading(false)
    }
  }, [igloo])

  // Follow the chosen sources on the console's connection.
  useEffect(() => logs.follow(chosen.map((s) => topicOf(s, igloo))), [logs, chosen, igloo])

  useEffect(
    () =>
      logs.listen((news) => {
        if ('refused' in news) {
          const s = sourceOf(news.refused, igloo)
          if (s) setRefused((r) => (r.includes(s) ? r : [...r, s]))
          return
        }
        const s = sourceOf(news.batch.topic, igloo)
        if (!s) return
        const got = tag(s, news.batch.lines ?? [])
        if (news.batch.skipped) setSkipped((n) => n + news.batch.skipped)
        if (pausedRef.current) setPending((p) => [...p, ...got])
        else setLines((b) => merge(b, got))
      }),
    [logs, igloo],
  )

  // A newly chosen source starts with its newest page (unless looking at an earlier time).
  useEffect(() => {
    const fresh = chosen.filter((s) => !loaded.current.has(s))
    fresh.forEach((s) => loaded.current.add(s))
    if (!jumped) void load(fresh)
  }, [chosen, jumped, load])

  // Without a WebSocket or stream, the newest page is read again every 5 seconds.
  useEffect(() => {
    if (transport !== 'polling' || paused || chosen.length === 0) return
    const t = setInterval(() => void load(chosen), pollEvery)
    return () => clearInterval(t)
  }, [transport, paused, chosen, load])

  const shown = useMemo(() => visibleLines(lines, chosen, filters), [lines, chosen, filters])

  // While following, keep the newest line in view.
  useLayoutEffect(() => {
    if (!paused && box.current) box.current.scrollTop = box.current.scrollHeight
  }, [shown, paused])

  if (offered.length === 0) {
    if (igloo) return null
    return (
      <section aria-labelledby={heading} className="live-logs" data-tour="live-logs">
        <h2 id={heading}>Logs</h2>
        <p className="live__muted">Reading logs needs ops.logs.read or audit.read for the whole organisation.</p>
      </section>
    )
  }

  const toggle = (s: LogSource, on: boolean) => {
    setChosen((c) => (on ? [...c, s] : c.filter((x) => x !== s)))
    if (!on) loaded.current.delete(s)
  }
  const follow = () => {
    setPaused(false)
    if (jumped) {
      setJumped(undefined)
      setLines([])
      setCursors({})
      chosen.forEach((s) => loaded.current.add(s))
      void load(chosen)
    } else setLines((b) => merge(b, pending))
    setPending([])
  }
  const jump = () => {
    const t = jumpTime(jumpAt)
    if (!t) return
    setPaused(true)
    setJumped(t)
    setLines([])
    setPending([])
    setCursors({})
    void load(chosen, Object.fromEntries(chosen.map((s) => [s, t])))
  }
  const older = () => {
    const from = Object.fromEntries(chosen.flatMap((s) => (cursors[s] ? [[s, cursors[s]!]] : [])))
    void load(Object.keys(from) as LogSource[], from)
  }
  const hasOlder = chosen.some((s) => cursors[s])
  const copy = () => {
    void navigator.clipboard.writeText(toJSONLines(shown)).then(() => {
      setCopied(true)
      setTimeout(() => setCopied(false), 2000)
    })
  }
  const download = () => {
    const url = URL.createObjectURL(new Blob([toJSONLines(shown)], { type: 'application/x-ndjson' }))
    const a = document.createElement('a')
    a.href = url
    a.download = `iglu-logs-${new Date().toISOString().replace(/[:.]/g, '-')}.jsonl`
    a.click()
    URL.revokeObjectURL(url)
  }

  const state = jumped
    ? `Showing lines before ${dayText(new Date(jumped))}`
    : paused
      ? pending.length === 1
        ? 'Paused · 1 new line'
        : `Paused · ${pending.length} new lines`
      : transport === 'polling'
        ? 'Following, read every 5 seconds'
        : 'Following'

  return (
    <section aria-labelledby={heading} className="live-logs" data-tour={igloo ? 'live-igloo-logs' : 'live-logs'}>
      {igloo ? <h3 id={heading}>Logs about the igloo</h3> : <h2 id={heading}>Logs</h2>}
      <div className="filters live-logs__controls" data-tour="live-logs-controls">
        <fieldset className="live-logs__sources">
          <legend>Sources</legend>
          {offered.map((s) => (
            <Checkbox key={s.key} label={s.label} checked={chosen.includes(s.key)} onChange={(e) => toggle(s.key, e.target.checked)} />
          ))}
        </fieldset>
        <Select label="Level" value={filters.level} onChange={(e) => setFilters({ ...filters, level: e.target.value })}>
          {levels.map((l) => (
            <option key={l} value={l}>
              {l === 'DEBUG' ? 'All' : `${l} and above`}
            </option>
          ))}
        </Select>
        <TextField label="Search" type="search" value={filters.q} onChange={(e) => setFilters({ ...filters, q: e.target.value })} autoComplete="off" spellCheck={false} maxLength={200} />
        <form
          className="live-logs__jump"
          onSubmit={(e) => {
            e.preventDefault()
            jump()
          }}
        >
          <TextField label="Jump to" type="datetime-local" step={1} value={jumpAt} onChange={(e) => setJumpAt(e.target.value)} />
          <Button type="submit" disabled={!jumpTime(jumpAt) || chosen.length === 0}>
            Go
          </Button>
        </form>
      </div>
      <div className="live-logs__bar">
        <p className="live-logs__state" role="status">
          {state} · {shown.length === 1 ? '1 line' : `${shown.length} lines`}
        </p>
        <div className="live-logs__actions">
          {paused || jumped ? (
            <Button variant="primary" onClick={follow}>
              Follow
            </Button>
          ) : (
            <Button onClick={() => setPaused(true)}>Pause</Button>
          )}
          <Button aria-pressed={wrap} onClick={() => setWrap(!wrap)}>
            Wrap lines
          </Button>
          <Button onClick={older} disabled={!hasOlder} loading={loading}>
            Load older
          </Button>
          {canExport && (
            <>
              <Button onClick={copy} disabled={shown.length === 0}>
                {copied ? 'Copied' : 'Copy'}
              </Button>
              <Button onClick={download} disabled={shown.length === 0}>
                Download
              </Button>
            </>
          )}
        </div>
      </div>
      {refused.length > 0 && (
        <p className="notice notice--error" role="alert">
          Your role no longer lets you follow {refused.map((s) => sourceLabel[s]).join(' or ')} logs.
        </p>
      )}
      {failure && (
        <p className="notice notice--error" role="alert">
          {failure}
        </p>
      )}
      {skipped > 0 && (
        <p className="live__muted">
          {skipped === 1 ? '1 line' : `${skipped} lines`} arrived too fast to show live. Jump to their time to read them.
        </p>
      )}
      <div ref={box} className={`live-logs__box${wrap ? ' live-logs__box--wrap' : ''}`} role="log" aria-label="Log lines" aria-live="off" tabIndex={0}>
        {shown.length === 0 ? (
          <p className="live__muted live-logs__empty">
            {chosen.length === 0 ? 'Choose a source to read its logs.' : lines.length === 0 ? (loading ? 'Reading the logs…' : 'No lines yet.') : 'No lines match the level and search.'}
          </p>
        ) : (
          <ol className="live-logs__lines">
            {shown.map((l) => (
              <li key={`${l.source}:${l.seq}:${l.ts}:${l.msg}`} className={`live-logs__line live-logs__line--${l.level.toLowerCase()}`}>
                <time dateTime={l.ts} title={dayText(new Date(l.ts))}>
                  {clockText(new Date(l.ts))}
                </time>
                <span className="live-logs__level">{l.level}</span>
                {chosen.length > 1 && <span className="live-logs__source">{sourceLabel[l.source]}</span>}
                <span className="live-logs__msg">
                  {highlight(l.msg, filters.q).map((p, i) => (p.match ? <mark key={i}>{p.text}</mark> : p.text))}
                </span>
              </li>
            ))}
          </ol>
        )}
      </div>
    </section>
  )
}
